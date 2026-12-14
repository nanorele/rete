//go:build linux

package wlnest

import (
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var textMimes = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}

func isTextMime(m string) bool {
	for _, t := range textMimes {
		if strings.EqualFold(m, t) {
			return true
		}
	}
	return false
}

func bindDataDeviceManager(c *client, id, version uint32) {
	if c.add(id, dataManagerObj{}) {
		c.dataVersion = version
	}
}

type dataManagerObj struct{}

func (dataManagerObj) request(c *client, _ uint32, op uint16, r *reader) {
	switch op {
	case 0:
		id := r.u32()
		c.add(id, &dataSource{c: c, id: id})
	case 1:
		id := r.u32()
		if c.add(id, dataDeviceObj{}) {
			c.dataDevices = append(c.dataDevices, id)
		}
	}
}

type dataSource struct {
	c       *client
	id      uint32
	mimes   []string
	actions uint32
}

func (d *dataSource) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		d.mimes = append(d.mimes, r.str())
	case 1:
		d.gone(c)
		c.remove(id)
	case 2:
		d.actions = r.u32()
	}
}

func (d *dataSource) gone(c *client) {
	s := c.s
	if s.selection == d {
		s.selection = nil
	}
	if drag := s.drag; drag != nil && drag.src == d {
		drag.src = nil
		s.endDrag(false)
	}
}

type dragState struct {
	c        *client
	dev      uint32
	src      *dataSource
	icon     *surface
	target   *surface
	offer    *dataOffer
	accepted bool
	action   uint32
}

func (s *Server) startDrag(c *client, dev uint32, src *dataSource, icon *surface) {
	if s.drag != nil {
		s.endDrag(false)
	}
	s.setPointerFocus(nil, [2]float64{})
	s.drag = &dragState{c: c, dev: dev, src: src, icon: icon}
	s.dragMove()
	s.dirty()
}

func (s *Server) dragMove() {
	d := s.drag
	c := d.c
	target, local := s.pick(s.pointerPos[0], s.pointerPos[1])
	if target != nil && target.c != c {
		target = nil
	}
	if target == d.target {
		if target != nil {
			c.ev(d.dev, 3).u(s.now()).fixed(local[0]).fixed(local[1]).end()
			c.flush()
		}
		return
	}
	if d.target != nil {
		c.ev(d.dev, 2).end()
	}
	d.target, d.offer, d.accepted, d.action = target, nil, false, 0
	if target != nil {
		offerID := uint32(0)
		if d.src != nil {
			d.offer = &dataOffer{src: d.src, drag: d}
			offerID, _ = c.addOwn(d.offer)
			c.ev(d.dev, 0).u(offerID).end()
			for _, m := range d.src.mimes {
				c.ev(offerID, 0).str(m).end()
			}
			if c.dataVersion >= 3 {
				c.ev(offerID, 1).u(d.src.actions).end()
			}
		}
		c.ev(d.dev, 1).u(s.nextSerial()).u(target.id).fixed(local[0]).fixed(local[1]).u(offerID).end()
		c.ev(d.dev, 3).u(s.now()).fixed(local[0]).fixed(local[1]).end()
	}
	c.flush()
}

func (s *Server) endDrag(drop bool) {
	d := s.drag
	if d == nil {
		return
	}
	s.drag = nil
	c := d.c
	if !c.dead {
		performed := drop && d.target != nil && d.src != nil && d.accepted && d.action != 0
		switch {
		case performed:
			d.offer.dropped = true
			if c.dataVersion >= 3 {
				c.ev(d.src.id, 3).end()
			}
			c.ev(d.dev, 4).end()
		default:
			if d.target != nil {
				c.ev(d.dev, 2).end()
			}
			if d.src != nil {
				c.ev(d.src.id, 2).end()
			}
		}
		c.flush()
	}
	target, local := s.pick(s.pointerPos[0], s.pointerPos[1])
	s.setPointerFocus(target, local)
	if target != nil {
		s.pointerFrame(target)
	}
	s.dirty()
}

type dataDeviceObj struct{}

func (dataDeviceObj) request(c *client, id uint32, op uint16, r *reader) {
	s := c.s
	switch op {
	case 0:
		src, _ := c.objs[r.u32()].(*dataSource)
		r.u32()
		icon, _ := c.objs[r.u32()].(*surface)
		if s.pointerDown == 0 || s.pointerFocus == nil || s.pointerFocus.c != c {
			if src != nil {
				c.ev(src.id, 2).end()
			}
			return
		}
		if icon != nil {
			if icon.role != roleNone && icon.role != roleCursor {
				c.fail("surface ", u32s(icon.id), " already has a role")
				return
			}
			icon.role = roleCursor
		}
		s.startDrag(c, id, src, icon)
	case 1:
		src, _ := c.objs[r.u32()].(*dataSource)
		if old := s.selection; old != nil && old != src {
			old.c.ev(old.id, 2).end()
		}
		s.selection = src
		if src != nil {
			s.copiedAt = time.Now()
			src.read()
		}
	case 2:
		c.dataDevices = drop(c.dataDevices, id)
		c.remove(id)
	}
}

func (d *dataSource) read() {
	mime := ""
	for _, want := range textMimes {
		for _, got := range d.mimes {
			if strings.EqualFold(want, got) {
				mime = got
				break
			}
		}
		if mime != "" {
			break
		}
	}
	if mime == "" {
		return
	}
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		return
	}
	rd := timedFile(p[0], "selection")
	if rd == nil {
		_ = unix.Close(p[1])
		return
	}
	s := d.c.s
	patience := s.patience
	d.c.ev(d.id, 1).str(mime).fd(p[1]).end()
	go func() {
		defer rd.Close()
		if rd.SetReadDeadline(time.Now().Add(patience)) != nil {
			return
		}
		data, err := io.ReadAll(io.LimitReader(rd, maxClipboardBytes))
		if err != nil {
			return
		}
		s.mu.Lock()
		current := s.selection == d
		if current {
			s.clipboard, s.hasClipboard = string(data), true
		}
		fn := s.onCopy
		s.mu.Unlock()
		if current && fn != nil {
			fn(string(data))
		}
	}()
}

func timedFile(fd int, name string) *os.File {
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil
	}
	return os.NewFile(uintptr(fd), name)
}

type dataOffer struct {
	src     *dataSource
	drag    *dragState
	dropped bool
}

func (o *dataOffer) live() bool {
	return o.src != nil && !o.src.c.dead && o.src.c.objs[o.src.id] == object(o.src)
}

func (o *dataOffer) request(c *client, id uint32, op uint16, r *reader) {
	s := c.s
	switch op {
	case 0:
		r.u32()
		mime := r.str()
		if o.live() && s.drag == o.drag && o.drag != nil {
			o.drag.accepted = mime != ""
			c.ev(o.src.id, 0).nstr(mime).end()
		}
	case 3:
		if o.live() && o.dropped {
			o.dropped = false
			c.ev(o.src.id, 4).end()
		}
	case 4:
		wanted, preferred := r.u32(), r.u32()
		if !o.live() {
			return
		}
		common := o.src.actions & wanted
		action := uint32(0)
		switch {
		case preferred != 0 && common&preferred != 0:
			action = preferred
		case common != 0:
			action = common & -common
		}
		if o.drag != nil && s.drag == o.drag {
			o.drag.action = action
		}
		c.ev(id, 2).u(action).end()
		c.ev(o.src.id, 5).u(action).end()
	case 1:
		mime := r.str()
		fd := r.fd()
		if fd < 0 {
			return
		}
		if o.drag != nil {
			if o.live() {
				c.ev(o.src.id, 1).str(mime).fd(fd).end()
			} else {
				_ = unix.Close(fd)
			}
			return
		}
		w := timedFile(fd, "offer")
		if w == nil {
			return
		}
		if !isTextMime(mime) || !s.routeKeys || s.keyFocus == nil || s.keyFocus.c != c || len(s.pastes) >= maxPendingPastes {
			_ = w.Close()
			return
		}
		s.pastes = append(s.pastes, w)
		if len(s.pastes) == 1 {
			s.pasteGen++
			gen := s.pasteGen
			time.AfterFunc(s.patience, func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.pasteGen == gen {
					s.servePastes("")
				}
			})
		}
		s.askHost()
	case 2:
		c.remove(id)
	}
}

func (c *client) offerSelection() {
	s := c.s
	if s.selection != nil && s.selection.c == c {
		return
	}
	for _, dev := range c.dataDevices {
		id, ok := c.addOwn(&dataOffer{})
		if !ok {
			return
		}
		c.ev(dev, 0).u(id).end()
		for _, m := range textMimes {
			c.ev(id, 0).str(m).end()
		}
		c.ev(dev, 5).u(id).end()
	}
}

func (s *Server) renewSelection() {
	f := s.keyFocus
	if f == nil || !s.routeKeys {
		return
	}
	if sel := s.selection; sel != nil && sel.c == f.c {
		if time.Since(s.copiedAt) >= freshCopy {
			s.askHost()
		}
		return
	}
	f.c.offerSelection()
	f.c.flush()
}

func (s *Server) askHost() {
	if s.wantHost {
		return
	}
	s.wantHost = true
	s.dirty()
}

func (s *Server) servePastes(text string) {
	files := s.pastes
	s.pastes = nil
	s.pasteGen++
	patience := s.patience
	for _, w := range files {
		go func() {
			defer w.Close()
			if text == "" || w.SetWriteDeadline(time.Now().Add(patience)) != nil {
				return
			}
			_, _ = io.WriteString(w, text)
		}()
	}
}

func (s *Server) PasteExpected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := s.wantHost
	s.wantHost = false
	return want
}

func (s *Server) SetClipboard(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.servePastes(text)
	if !s.hasClipboard {
		s.clipboard, s.hasClipboard = text, true
		return
	}
	if s.clipboard == text {
		return
	}
	if s.selection != nil && time.Since(s.copiedAt) < freshCopy {
		return
	}
	s.clipboard = text
	old := s.selection
	if old == nil {
		return
	}
	old.c.ev(old.id, 2).end()
	old.c.flush()
	s.selection = nil
	if f := s.keyFocus; f != nil {
		f.c.offerSelection()
		f.c.flush()
	}
}
