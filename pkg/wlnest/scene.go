//go:build linux

package wlnest

import "image"

type Layer struct {
	Img   *image.RGBA
	Pos   image.Point
	Scale float32
	Gen   uint64
	Key   uint64
}

type Scene struct {
	Layers     []Layer
	Cursor     *Layer
	HideCursor bool
	Gen        uint64
}

func (s *Server) surfacePos(sf *surface) image.Point {
	pos := image.Point{}
	for cur := sf; cur != nil; {
		if cur.sub != nil && cur.sub.parent != nil {
			pos = pos.Add(cur.sub.pos)
			cur = cur.sub.parent
			continue
		}
		if cur.xdg != nil {
			pos = pos.Add(cur.xdg.surfaceOrigin())
		}
		break
	}
	return pos
}

func (s *Server) roots() []*surface {
	var out []*surface
	if t := s.toplevel; t != nil && t.xs.surf != nil {
		out = append(out, t.xs.surf)
	}
	for _, t := range s.tops {
		if t != s.toplevel && t.xs.surf != nil {
			out = append(out, t.xs.surf)
		}
	}
	for _, p := range s.popups {
		if p.xs.surf != nil {
			out = append(out, p.xs.surf)
		}
	}
	return out
}

func (s *Server) walk(sf *surface, origin image.Point, visit func(sf *surface, pos image.Point)) {
	for _, child := range sf.below {
		if child.sub != nil {
			s.walk(child, origin.Add(child.sub.pos), visit)
		}
	}
	visit(sf, origin)
	for _, child := range sf.above {
		if child.sub != nil {
			s.walk(child, origin.Add(child.sub.pos), visit)
		}
	}
}

func (s *Server) Scene() Scene {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presented()
	sc := Scene{Gen: s.gen}
	type placed struct {
		sf   *surface
		pos  image.Point
		rect image.Rectangle
	}
	var all []placed
	for _, root := range s.roots() {
		if root.img == nil {
			continue
		}
		s.walk(root, root.xdg.surfaceOrigin(), func(sf *surface, pos image.Point) {
			if sf.img == nil {
				return
			}
			all = append(all, placed{sf: sf, pos: pos, rect: image.Rectangle{Max: sf.extent()}.Add(pos)})
		})
	}
	for i, p := range all {
		hidden := false
		for _, top := range all[i+1:] {
			if p.rect.In(top.rect) && top.sf.covers() {
				hidden = true
				break
			}
		}
		if !hidden {
			sc.Layers = append(sc.Layers, s.layer(p.sf, p.pos.Mul(s.scale)))
		}
	}
	if d := s.drag; d != nil && d.icon != nil && d.icon.img != nil {
		at := image.Pt(int(s.pointerPos[0]*float64(s.scale)), int(s.pointerPos[1]*float64(s.scale)))
		sc.Layers = append(sc.Layers, s.layer(d.icon, at.Add(d.icon.shift.Mul(s.scale))))
	}
	if s.pointerFocus != nil && s.cursorSet {
		if cur := s.cursor; cur != nil && cur.img != nil {
			at := image.Pt(int(s.pointerPos[0]*float64(s.scale)), int(s.pointerPos[1]*float64(s.scale)))
			l := s.layer(cur, at.Sub(s.cursorHot.Mul(s.scale)))
			sc.Cursor = &l
		}
		sc.HideCursor = true
	}
	return sc
}

func (s *Server) layer(sf *surface, pos image.Point) Layer {
	return Layer{Img: sf.img, Pos: pos, Scale: float32(s.scale) / float32(max(sf.scale, 1)), Gen: sf.gen, Key: uint64(sf.c.num)<<32 | uint64(sf.id)}
}

func (s *Server) logical() image.Point {
	return image.Pt(max(s.size.X/s.scale, 1), max(s.size.Y/s.scale, 1))
}

func (s *Server) pick(x, y float64) (*surface, [2]float64) {
	roots := s.roots()
	p := image.Pt(int(x), int(y))
	for i := len(roots) - 1; i >= 0; i-- {
		root := roots[i]
		if root.img == nil {
			continue
		}
		var hit *surface
		var at image.Point
		s.walk(root, root.xdg.surfaceOrigin(), func(sf *surface, pos image.Point) {
			if sf.img == nil {
				return
			}
			local := p.Sub(pos)
			if !local.In(image.Rectangle{Max: sf.extent()}) {
				return
			}
			if sf.input != nil && !sf.input.contains(local) {
				return
			}
			hit, at = sf, pos
		})
		if hit != nil {
			return hit, [2]float64{x - float64(at.X), y - float64(at.Y)}
		}
	}
	return nil, [2]float64{}
}

func (s *Server) Resize(size image.Point) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if size.X <= 0 || size.Y <= 0 || size == s.size {
		return
	}
	s.size = size
	s.reconfigure()
}

func (s *Server) SetScale(scale int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	scale = max(scale, 1)
	if scale == s.scale {
		return
	}
	s.scale = scale
	for _, c := range s.clients {
		for _, out := range c.outputs {
			c.describeOutput(out)
		}
	}
	s.reconfigure()
}

func (s *Server) reconfigure() {
	if t := s.toplevel; t != nil && t.xs.sent {
		t.configure()
	}
	for _, t := range s.tops {
		if t != s.toplevel && t.placed {
			t.fitted = false
			t.settle()
		}
	}
	for _, c := range s.clients {
		c.flush()
	}
}

func (s *Server) SetVisible(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hidden == !on {
		return
	}
	s.hidden = !on
	if on {
		s.presented()
		s.dirty()
		return
	}
	s.routeKeys = false
	s.releaseKeys()
	s.pointerDown = 0
	s.moving = nil
	if s.drag != nil {
		s.endDrag(false)
	}
	s.setPointerFocus(nil, [2]float64{})
	s.dismissPopups()
	for _, c := range s.clients {
		c.flush()
	}
}

func (s *Server) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.toplevel
	return t != nil && t.xs.surf != nil && t.xs.surf.img != nil
}

func (s *Server) Title() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.toplevel == nil {
		return ""
	}
	return s.toplevel.title
}

func (s *Server) CloseToplevels() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tops {
		c := t.xs.c
		if c.dead {
			continue
		}
		c.ev(t.id, 1).end()
		c.flush()
	}
}

func (s *Server) DismissPopups() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dismissPopups()
	for _, c := range s.clients {
		c.flush()
	}
}
