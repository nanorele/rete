//go:build linux

package wlnest

import (
	"image"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

const (
	ButtonLeft    = 0x110
	ButtonRight   = 0x111
	ButtonMiddle  = 0x112
	ButtonBack    = 0x113
	ButtonForward = 0x114
)

func bindSeat(c *client, id, version uint32) {
	c.add(id, seatObj{version: version})
	c.ev(id, 0).u(3).end()
	if version >= 2 {
		c.ev(id, 1).str("seat0").end()
	}
}

type seatObj struct{ version uint32 }

type pointerRef struct {
	id      uint32
	version uint32
}

func (o seatObj) request(c *client, id uint32, op uint16, r *reader) {
	s := c.s
	switch op {
	case 0:
		pid := r.u32()
		if !c.add(pid, pointerObj{}) {
			return
		}
		c.pointers = append(c.pointers, pointerRef{id: pid, version: o.version})
	case 1:
		kid := r.u32()
		if !c.add(kid, keyboardObj{}) {
			return
		}
		c.keyboards = append(c.keyboards, kid)
		if s.keymap != nil {
			c.sendKeymap(kid)
		}
		if o.version >= 4 {
			c.ev(kid, 5).i(25).i(500).end()
		}
		if s.keyFocus != nil && s.keyFocus.c == c {
			c.ev(kid, 1).u(s.nextSerial()).u(s.keyFocus.id).arr(nil).end()
			c.ev(kid, 4).u(s.nextSerial()).u(s.mods[0]).u(s.mods[1]).u(s.mods[2]).u(s.mods[3]).end()
		}
	case 2:
		c.add(r.u32(), simpleObj{destroyOp: 0})
	case 3:
		c.remove(id)
	}
}

type pointerObj struct{}

func (pointerObj) request(c *client, id uint32, op uint16, r *reader) {
	s := c.s
	switch op {
	case 0:
		r.u32()
		sf, _ := c.objs[r.u32()].(*surface)
		hot := image.Pt(r.i32(), r.i32())
		if s.pointerFocus == nil || s.pointerFocus.c != c {
			return
		}
		if sf != nil {
			if sf.role != roleNone && sf.role != roleCursor {
				c.fail("surface ", u32s(sf.id), " already has a role")
				return
			}
			sf.role = roleCursor
		}
		s.cursor, s.cursorHot, s.cursorSet = sf, hot, true
		s.dirty()
	case 1:
		for i, p := range c.pointers {
			if p.id == id {
				c.pointers = append(c.pointers[:i:i], c.pointers[i+1:]...)
				break
			}
		}
		c.remove(id)
	}
}

type keyboardObj struct{}

func (keyboardObj) request(c *client, id uint32, op uint16, _ *reader) {
	if op == 0 {
		c.keyboards = drop(c.keyboards, id)
		c.remove(id)
	}
}

func drop(list []uint32, id uint32) []uint32 {
	for i, cur := range list {
		if cur == id {
			return append(list[:i:i], list[i+1:]...)
		}
	}
	return list
}

func (c *client) sendKeymap(kid uint32) {
	s := c.s
	fd, err := unix.MemfdCreate("rete-keymap", unix.MFD_CLOEXEC)
	if err != nil {
		return
	}
	data := append(append([]byte(nil), s.keymap...), 0)
	if _, err := unix.Write(fd, data); err != nil {
		_ = unix.Close(fd)
		return
	}
	c.ev(kid, 0).u(s.keymapFormat).fd(fd).u(uint32(len(data))).end()
}

func (s *Server) Keymap(format uint32, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(data) > 0 && data[len(data)-1] == 0 {
		data = data[:len(data)-1]
	}
	s.keymapFormat = format
	s.keymap = append([]byte(nil), data...)
	for _, c := range s.clients {
		for _, kid := range c.keyboards {
			c.sendKeymap(kid)
		}
		c.flush()
	}
}

const (
	shiftMask   = 1
	controlMask = 4
)

func (s *Server) Modifiers(depressed, latched, locked, group uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	gained := depressed &^ s.mods[0]
	s.applyMods([4]uint32{depressed, latched, locked, group})
	if gained&(shiftMask|controlMask) != 0 {
		s.renewSelection()
	}
}

func (s *Server) applyMods(m [4]uint32) {
	s.mods = m
	if f := s.keyFocus; f != nil {
		for _, kid := range f.c.keyboards {
			f.c.ev(kid, 4).u(s.nextSerial()).u(m[0]).u(m[1]).u(m[2]).u(m[3]).end()
		}
		f.c.flush()
	}
}

func (s *Server) Key(keycode uint32, pressed bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keyFocus == nil || !s.routeKeys {
		return false
	}
	return s.key(keycode, pressed)
}

func (s *Server) key(keycode uint32, pressed bool) bool {
	f := s.keyFocus
	at := slices.Index(s.held, keycode)
	switch {
	case pressed && at < 0:
		s.held = append(s.held, keycode)
	case !pressed && at < 0:
		return false
	case !pressed:
		s.held = slices.Delete(s.held, at, at+1)
	}
	s.sendKey(f, keycode, pressed)
	f.c.flush()
	return true
}

func (s *Server) sendKey(f *surface, keycode uint32, pressed bool) {
	state := uint32(0)
	if pressed {
		state = 1
	}
	for _, kid := range f.c.keyboards {
		f.c.ev(kid, 3).u(s.nextSerial()).u(s.now()).u(keycode).u(state).end()
	}
}

func (s *Server) releaseKeys() {
	held := s.held
	s.held = nil
	f := s.keyFocus
	if f == nil {
		return
	}
	for _, keycode := range held {
		s.sendKey(f, keycode, false)
	}
	f.c.flush()
}

func (s *Server) KeyboardFocus(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.routeKeys == on {
		return
	}
	s.routeKeys = on
	if on {
		s.renewSelection()
		return
	}
	s.releaseKeys()
	s.dismissPopups()
	for _, c := range s.clients {
		c.flush()
	}
}

func (s *Server) syncKeyFocus() {
	var want *surface
	for i := len(s.tops) - 1; i >= 0 && want == nil; i-- {
		if sf := s.tops[i].xs.surf; sf != nil && sf.img != nil {
			want = sf
		}
	}
	if want == s.keyFocus {
		return
	}
	s.releaseKeys()
	if old := s.keyFocus; old != nil {
		for _, kid := range old.c.keyboards {
			old.c.ev(kid, 2).u(s.nextSerial()).u(old.id).end()
		}
		old.c.flush()
	}
	s.keyFocus = want
	if want == nil {
		s.dismissPopups()
		for _, c := range s.clients {
			c.flush()
		}
		return
	}
	c := want.c
	c.offerSelection()
	for _, kid := range c.keyboards {
		c.ev(kid, 1).u(s.nextSerial()).u(want.id).arr(nil).end()
		c.ev(kid, 4).u(s.nextSerial()).u(s.mods[0]).u(s.mods[1]).u(s.mods[2]).u(s.mods[3]).end()
	}
	c.flush()
}

func (s *Server) pointerEvent(sf *surface, op uint16, build func(m *msg) *msg) {
	c := sf.c
	for _, p := range c.pointers {
		if (op == 6 || op == 7) && p.version < 5 {
			continue
		}
		build(c.ev(p.id, op)).end()
	}
}

func (s *Server) pointerFrame(sf *surface) {
	c := sf.c
	for _, p := range c.pointers {
		if p.version >= 5 {
			c.ev(p.id, 5).end()
		}
	}
	c.flush()
}

func (s *Server) setPointerFocus(sf *surface, local [2]float64) {
	if old := s.pointerFocus; old != nil && old != sf {
		s.pointerEvent(old, 1, func(m *msg) *msg { return m.u(s.nextSerial()).u(old.id) })
		s.pointerFrame(old)
		s.cursor, s.cursorSet = nil, false
	}
	if sf != nil && s.pointerFocus != sf {
		s.pointerFocus = sf
		s.pointerEvent(sf, 0, func(m *msg) *msg { return m.u(s.nextSerial()).u(sf.id).fixed(local[0]).fixed(local[1]) })
		return
	}
	s.pointerFocus = sf
}

func (s *Server) pointerAt() image.Point {
	return image.Pt(int(s.pointerPos[0]), int(s.pointerPos[1]))
}

func (s *Server) PointerMotion(x, y float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, y = x/float64(s.scale), y/float64(s.scale)
	s.pointerPos = [2]float64{x, y}
	if s.drag != nil {
		s.dragMove()
		return
	}
	if t := s.moving; t != nil {
		size, bounds := t.xs.extent(), s.logical()
		pos := s.pointerAt().Sub(s.moveFrom)
		pos.X = max(min(pos.X, bounds.X-40), 40-size.X)
		pos.Y = max(min(pos.Y, bounds.Y-24), 0)
		if pos != t.pos {
			t.pos = pos
			s.dirty()
		}
		return
	}
	target, local := s.pick(x, y)
	if s.pointerDown > 0 && s.pointerFocus != nil {
		target = s.pointerFocus
		o := s.surfacePos(target)
		local = [2]float64{x - float64(o.X), y - float64(o.Y)}
	}
	s.setPointerFocus(target, local)
	if target == nil {
		return
	}
	s.pointerEvent(target, 2, func(m *msg) *msg { return m.u(s.now()).fixed(local[0]).fixed(local[1]) })
	s.pointerFrame(target)
}

func (s *Server) PointerLeave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pointerDown = 0
	s.moving = nil
	if s.drag != nil {
		s.endDrag(false)
	}
	s.setPointerFocus(nil, [2]float64{})
}

func (s *Server) PointerButton(button uint32, pressed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drag != nil {
		if !pressed {
			s.pointerDown = 0
			s.endDrag(true)
		}
		return
	}
	f := s.pointerFocus
	if f == nil {
		return
	}
	state := uint32(0)
	if pressed {
		state = 1
		s.pointerDown++
	} else if s.pointerDown > 0 {
		s.pointerDown--
	}
	if s.pointerDown == 0 {
		s.moving = nil
	}
	if pressed && s.keyFocus != nil && s.keyFocus.c == f.c {
		s.renewSelection()
	}
	s.pointerEvent(f, 3, func(m *msg) *msg { return m.u(s.nextSerial()).u(s.now()).u(button).u(state) })
	s.pointerFrame(f)
}

func (s *Server) PointerAxis(dx, dy float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.axis(0, dx, dy)
}

func (s *Server) PointerScroll(dx, dy float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.axis(1, dx, dy) {
		return
	}
	s.scrolling++
	gen := s.scrolling
	time.AfterFunc(scrollRest, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		f := s.pointerFocus
		if s.scrolling != gen || f == nil {
			return
		}
		now := s.now()
		s.pointerEvent(f, 7, func(m *msg) *msg { return m.u(now).u(0) })
		s.pointerEvent(f, 7, func(m *msg) *msg { return m.u(now).u(1) })
		s.pointerFrame(f)
	})
}

func (s *Server) axis(source uint32, dx, dy float64) bool {
	f := s.pointerFocus
	if f == nil || (dx == 0 && dy == 0) {
		return false
	}
	now := s.now()
	s.pointerEvent(f, 6, func(m *msg) *msg { return m.u(source) })
	if dy != 0 {
		s.pointerEvent(f, 4, func(m *msg) *msg { return m.u(now).u(0).fixed(dy) })
	}
	if dx != 0 {
		s.pointerEvent(f, 4, func(m *msg) *msg { return m.u(now).u(1).fixed(dx) })
	}
	s.pointerFrame(f)
	return true
}
