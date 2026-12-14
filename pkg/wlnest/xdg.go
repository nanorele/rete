//go:build linux

package wlnest

import "image"

func bindWmBase(c *client, id, _ uint32) { c.add(id, wmBaseObj{}) }

type wmBaseObj struct{}

func (wmBaseObj) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		c.remove(id)
	case 1:
		c.add(r.u32(), &positioner{})
	case 2:
		xid := r.u32()
		sf, _ := c.objs[r.u32()].(*surface)
		switch {
		case sf == nil:
			c.fail("xdg_surface ", u32s(xid), " of a surface that does not exist")
			return
		case sf.role != roleNone || sf.xdg != nil || sf.sub != nil:
			c.fail("surface ", u32s(sf.id), " already has a role")
			return
		}
		xs := &xdgSurface{c: c, id: xid, surf: sf}
		if c.add(xid, xs) {
			sf.role, sf.xdg = roleXdg, xs
		}
	}
}

type positioner struct {
	size       image.Point
	anchor     image.Rectangle
	edge       uint32
	gravity    uint32
	constraint uint32
	offset     image.Point
}

func (p *positioner) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		c.remove(id)
	case 1:
		p.size = image.Pt(r.i32(), r.i32())
	case 2:
		x, y, w, h := r.i32(), r.i32(), r.i32(), r.i32()
		p.anchor = image.Rect(x, y, x+w, y+h)
	case 3:
		p.edge = r.u32()
	case 4:
		p.gravity = r.u32()
	case 5:
		p.constraint = r.u32()
	case 6:
		p.offset = image.Pt(r.i32(), r.i32())
	}
}

func edgeX(e uint32) int {
	switch e {
	case 3, 5, 6:
		return -1
	case 4, 7, 8:
		return 1
	}
	return 0
}

func edgeY(e uint32) int {
	switch e {
	case 1, 5, 7:
		return -1
	case 2, 6, 8:
		return 1
	}
	return 0
}

func (p *positioner) place(bounds image.Rectangle) image.Rectangle {
	axis := func(lo, hi, size, anchorDir, gravityDir, offset, bLo, bHi int, flip, slide, resize bool) (int, int) {
		calc := func(ad, gd, off int) int {
			at := (lo + hi) / 2
			if ad < 0 {
				at = lo
			} else if ad > 0 {
				at = hi
			}
			pos := at - size/2
			if gd < 0 {
				pos = at - size
			} else if gd > 0 {
				pos = at
			}
			return pos + off
		}
		pos := calc(anchorDir, gravityDir, offset)
		fits := func(v int) bool { return v >= bLo && v+size <= bHi }
		if !fits(pos) && flip {
			if alt := calc(-anchorDir, -gravityDir, -offset); fits(alt) {
				return alt, size
			}
		}
		if !fits(pos) && slide {
			if pos+size > bHi {
				pos = bHi - size
			}
			if pos < bLo {
				pos = bLo
			}
		}
		if !fits(pos) && resize {
			if pos < bLo {
				size -= bLo - pos
				pos = bLo
			}
			if pos+size > bHi {
				size = bHi - pos
			}
			size = max(size, 1)
		}
		return pos, size
	}
	x, w := axis(p.anchor.Min.X, p.anchor.Max.X, p.size.X, edgeX(p.edge), edgeX(p.gravity), p.offset.X, bounds.Min.X, bounds.Max.X, p.constraint&4 != 0, p.constraint&1 != 0, p.constraint&16 != 0)
	y, h := axis(p.anchor.Min.Y, p.anchor.Max.Y, p.size.Y, edgeY(p.edge), edgeY(p.gravity), p.offset.Y, bounds.Min.Y, bounds.Max.Y, p.constraint&8 != 0, p.constraint&2 != 0, p.constraint&32 != 0)
	return image.Rect(x, y, x+w, y+h)
}

type xdgSurface struct {
	c    *client
	id   uint32
	surf *surface

	toplevel *xdgToplevel
	popup    *xdgPopup
	geom     image.Rectangle
	geomSet  bool
	sent     bool
}

func (xs *xdgSurface) request(c *client, id uint32, op uint16, r *reader) {
	s := c.s
	switch op {
	case 0:
		xs.unmap()
		if xs.surf != nil {
			xs.surf.xdg = nil
			xs.surf.role = roleNone
		}
		c.remove(id)
	case 1:
		tid := r.u32()
		if xs.toplevel != nil || xs.popup != nil {
			c.fail("xdg_surface ", u32s(id), " already has a role")
			return
		}
		t := &xdgToplevel{xs: xs, id: tid}
		if !c.add(tid, t) {
			return
		}
		xs.toplevel = t
		s.tops = append(s.tops, t)
		if s.toplevel == nil {
			s.toplevel = t
		}
	case 2:
		pid := r.u32()
		parent, _ := c.objs[r.u32()].(*xdgSurface)
		pos, _ := c.objs[r.u32()].(*positioner)
		switch {
		case xs.toplevel != nil || xs.popup != nil:
			c.fail("xdg_surface ", u32s(id), " already has a role")
			return
		case parent.under(xs):
			c.fail("popup ", u32s(pid), " cannot be its own ancestor")
			return
		}
		p := &xdgPopup{xs: xs, id: pid, parent: parent}
		if !c.add(pid, p) {
			return
		}
		xs.popup = p
		if pos != nil {
			origin := image.Point{}
			if parent != nil {
				origin = parent.origin()
			}
			bounds := image.Rectangle{Max: s.logical()}.Sub(origin)
			p.rect = pos.place(bounds)
		}
		s.popups = append(s.popups, p)
	case 3:
		x, y, w, h := r.i32(), r.i32(), r.i32(), r.i32()
		xs.geom, xs.geomSet = image.Rect(x, y, x+w, y+h), true
	}
}

func (xs *xdgSurface) under(other *xdgSurface) bool {
	for cur := xs; cur != nil; {
		if cur == other {
			return true
		}
		if cur.popup == nil {
			return false
		}
		cur = cur.popup.parent
	}
	return false
}

func (xs *xdgSurface) origin() image.Point {
	if xs.popup != nil {
		base := image.Point{}
		if xs.popup.parent != nil {
			base = xs.popup.parent.origin()
		}
		return base.Add(xs.popup.rect.Min)
	}
	if t := xs.toplevel; t != nil && t != xs.c.s.toplevel {
		return t.pos
	}
	return image.Point{}
}

func (xs *xdgSurface) extent() image.Point {
	if xs.geomSet {
		return xs.geom.Size()
	}
	if xs.surf != nil {
		return xs.surf.extent()
	}
	return image.Point{}
}

func (xs *xdgSurface) surfaceOrigin() image.Point {
	o := xs.origin()
	if xs.geomSet {
		o = o.Sub(xs.geom.Min)
	}
	return o
}

func (xs *xdgSurface) committed() {
	if xs.sent {
		if t := xs.toplevel; t != nil && t != xs.c.s.toplevel {
			t.settle()
		}
		return
	}
	switch {
	case xs.toplevel != nil:
		xs.sent = true
		xs.toplevel.configure()
	case xs.popup != nil:
		xs.sent = true
		p := xs.popup
		xs.c.ev(p.id, 0).i(p.rect.Min.X).i(p.rect.Min.Y).i(p.rect.Dx()).i(p.rect.Dy()).end()
		xs.c.ev(xs.id, 0).u(xs.c.s.nextSerial()).end()
	}
}

func (xs *xdgSurface) unmap() {
	s := xs.c.s
	if t := xs.toplevel; t != nil {
		for i, cur := range s.tops {
			if cur == t {
				s.tops = append(s.tops[:i], s.tops[i+1:]...)
				break
			}
		}
		if s.moving == t {
			s.moving = nil
		}
		if s.toplevel == t {
			s.toplevel = nil
			s.promote()
		}
		defer s.syncKeyFocus()
	}
	if xs.popup != nil {
		for i, p := range s.popups {
			if p == xs.popup {
				s.popups = append(s.popups[:i], s.popups[i+1:]...)
				break
			}
		}
	}
	s.dirty()
}

func (s *Server) promote() {
	n := len(s.tops)
	if n == 0 {
		return
	}
	next := s.tops[n-1]
	s.toplevel = next
	next.pos, next.placed, next.fitted, next.moved = image.Point{}, false, false, false
	if next.xs.sent {
		next.configure()
	}
}

type xdgToplevel struct {
	xs         *xdgSurface
	id         uint32
	title      string
	appID      string
	fullscreen bool
	pos        image.Point
	placed     bool
	fitted     bool
	moved      bool
}

func (t *xdgToplevel) configure() {
	c := t.xs.c
	s := c.s
	if t != s.toplevel {
		t.configureSize(image.Point{})
		return
	}
	list := []uint32{1, 4, 5, 6, 7, 8}
	if t.fullscreen {
		list = []uint32{2, 4}
	}
	states := make([]byte, 0, 24)
	for _, st := range list {
		states = order.AppendUint32(states, st)
	}
	size := s.logical()
	c.ev(t.id, 0).i(size.X).i(size.Y).arr(states).end()
	c.ev(t.xs.id, 0).u(s.nextSerial()).end()
}

func (t *xdgToplevel) configureSize(size image.Point) {
	c := t.xs.c
	c.ev(t.id, 0).i(size.X).i(size.Y).arr(order.AppendUint32(nil, 4)).end()
	c.ev(t.xs.id, 0).u(c.s.nextSerial()).end()
}

func (t *xdgToplevel) settle() {
	s := t.xs.c.s
	size := t.xs.extent()
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	bounds := s.logical()
	if !t.fitted && (size.X > bounds.X || size.Y > bounds.Y) {
		t.fitted = true
		t.configureSize(image.Pt(min(size.X, bounds.X), min(size.Y, bounds.Y)))
	}
	if !t.placed || !t.moved {
		t.placed = true
		t.pos = image.Pt(max(0, (bounds.X-size.X)/2), max(0, (bounds.Y-size.Y)/2))
	}
}

func (t *xdgToplevel) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		t.xs.unmap()
		t.xs.toplevel = nil
		t.xs.sent = false
		c.remove(id)
	case 2:
		t.title = r.str()
	case 3:
		t.appID = r.str()
	case 5:
		s := c.s
		if t != s.toplevel && s.pointerDown > 0 {
			s.moving = t
			s.moveFrom = s.pointerAt().Sub(t.pos)
			t.moved = true
		}
	case 11:
		if t == c.s.toplevel && !t.fullscreen {
			t.fullscreen = true
			t.configure()
		}
	case 12:
		if t == c.s.toplevel && t.fullscreen {
			t.fullscreen = false
			t.configure()
		}
	}
}

type xdgPopup struct {
	xs     *xdgSurface
	id     uint32
	parent *xdgSurface
	rect   image.Rectangle
	grab   bool
}

func (p *xdgPopup) request(c *client, id uint32, op uint16, _ *reader) {
	switch op {
	case 0:
		p.xs.unmap()
		p.xs.popup = nil
		p.xs.sent = false
		c.remove(id)
	case 1:
		p.grab = true
	}
}

func (s *Server) dismissPopups() {
	for i := len(s.popups) - 1; i >= 0; i-- {
		p := s.popups[i]
		p.xs.c.ev(p.id, 1).end()
	}
}
