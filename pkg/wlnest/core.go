//go:build linux

package wlnest

import (
	"image"
	"runtime/debug"
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"
)

func bindCompositor(c *client, id, _ uint32) { c.add(id, compositorObj{}) }

type compositorObj struct{}

func (compositorObj) request(c *client, _ uint32, op uint16, r *reader) {
	switch op {
	case 0:
		id := r.u32()
		c.add(id, &surface{c: c, id: id, scale: 1})
	case 1:
		c.add(r.u32(), &region{})
	}
}

type rectOp struct {
	r   image.Rectangle
	add bool
}

type region struct{ ops []rectOp }

func (g *region) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		c.remove(id)
	case 1, 2:
		x, y, w, h := r.i32(), r.i32(), r.i32(), r.i32()
		g.ops = append(g.ops, rectOp{r: image.Rect(x, y, x+w, y+h), add: op == 1})
	}
}

func (g *region) contains(p image.Point) bool {
	in := false
	for _, o := range g.ops {
		if p.In(o.r) {
			in = o.add
		}
	}
	return in
}

func (g *region) clone() *region {
	return &region{ops: append([]rectOp(nil), g.ops...)}
}

type surfState struct {
	bufferSet bool
	buf       *buffer
	frames    []uint32
	inputSet  bool
	input     *region
	opaqueSet bool
	opaque    *region
	scale     int
	shift     image.Point
}

type roleKind int

const (
	roleNone roleKind = iota
	roleXdg
	roleSub
	roleCursor
)

type surface struct {
	c  *client
	id uint32

	pending surfState
	cached  *surfState

	img    *image.RGBA
	gen    uint64
	scale  int
	input  *region
	opaque *region
	solid  bool
	shift  image.Point
	frames []uint32

	role    roleKind
	xdg     *xdgSurface
	sub     *subsurface
	above   []*surface
	below   []*surface
	entered bool
}

func (sf *surface) request(c *client, id uint32, op uint16, r *reader) {
	s := c.s
	switch op {
	case 0:
		sf.destroy()
		c.remove(id)
	case 1:
		bufID := r.u32()
		sf.pending.bufferSet = true
		sf.pending.buf = nil
		if b, ok := c.objs[bufID].(*buffer); ok {
			sf.pending.buf = b
		}
		sf.pending.shift = image.Pt(r.i32(), r.i32())
	case 3:
		cb := r.u32()
		if c.add(cb, callbackObj{}) {
			sf.pending.frames = append(sf.pending.frames, cb)
		}
	case 4:
		sf.pending.opaqueSet = true
		sf.pending.opaque = nil
		if g, ok := c.objs[r.u32()].(*region); ok {
			sf.pending.opaque = g.clone()
		}
	case 5:
		sf.pending.inputSet = true
		sf.pending.input = nil
		if g, ok := c.objs[r.u32()].(*region); ok {
			sf.pending.input = g.clone()
		}
	case 6:
		st := sf.pending
		sf.pending = surfState{}
		if sf.sub != nil && sf.sub.synced() {
			sf.cache(st)
			return
		}
		visible := st.bufferSet || st.opaqueSet || len(sf.above)+len(sf.below) > 0
		sf.apply(st)
		if visible {
			s.dirty()
		}
	case 8:
		sf.pending.scale = r.i32()
	}
}

func (sf *surface) cache(st surfState) {
	if sf.cached == nil {
		sf.cached = &surfState{}
	}
	cur := sf.cached
	if st.bufferSet {
		if cur.bufferSet && cur.buf != nil && cur.buf != st.buf {
			cur.buf.release(sf.c)
		}
		cur.bufferSet, cur.buf = true, st.buf
		cur.shift = cur.shift.Add(st.shift)
	}
	cur.frames = append(cur.frames, st.frames...)
	if st.inputSet {
		cur.inputSet, cur.input = true, st.input
	}
	if st.opaqueSet {
		cur.opaqueSet, cur.opaque = true, st.opaque
	}
	if st.scale > 0 {
		cur.scale = st.scale
	}
}

func (sf *surface) apply(st surfState) {
	var img *image.RGBA
	if st.bufferSet && st.buf != nil {
		img = st.buf.readUnlocked(sf.c.s)
	}
	if st.scale > 0 {
		sf.scale = st.scale
	}
	if st.bufferSet {
		sf.shift = sf.shift.Add(st.shift)
		if st.buf == nil {
			sf.img = nil
		} else {
			if img != nil {
				sf.img = img
				sf.solid = st.buf.format == 1
				sf.gen++
			}
			st.buf.release(sf.c)
		}
	}
	if st.inputSet {
		sf.input = st.input
	}
	if st.opaqueSet {
		sf.opaque = st.opaque
	}
	sf.frames = append(sf.frames, st.frames...)
	for _, child := range sf.children() {
		if sub := child.sub; sub != nil && sub.moved {
			sub.pos, sub.moved = sub.next, false
		}
	}
	if sf.img != nil && !sf.entered {
		sf.entered = true
		for _, out := range sf.c.outputs {
			sf.c.ev(sf.id, 0).u(out).end()
		}
	}
	if sf.xdg != nil {
		sf.xdg.committed()
		if sf.xdg.toplevel != nil {
			sf.c.s.syncKeyFocus()
		}
	}
	for _, child := range sf.children() {
		if child.cached != nil && child.sub != nil && child.sub.synced() {
			cs := *child.cached
			child.cached = nil
			child.apply(cs)
		}
	}
}

func (sf *surface) extent() image.Point {
	if sf.img == nil {
		return image.Point{}
	}
	size := sf.img.Bounds().Size()
	if sf.scale > 1 {
		size = size.Div(sf.scale)
	}
	return size
}

func (sf *surface) covers() bool {
	if sf.img == nil {
		return false
	}
	if sf.solid {
		return true
	}
	if sf.opaque == nil {
		return false
	}
	whole := image.Rectangle{Max: sf.extent()}
	full := false
	for _, o := range sf.opaque.ops {
		switch {
		case o.add && whole.In(o.r):
			full = true
		case !o.add && o.r.Overlaps(whole):
			full = false
		}
	}
	return full
}

func (sf *surface) children() []*surface {
	out := make([]*surface, 0, len(sf.below)+len(sf.above))
	out = append(out, sf.below...)
	return append(out, sf.above...)
}

func (sf *surface) destroy() {
	s := sf.c.s
	frames := append(sf.frames, sf.pending.frames...)
	if sf.cached != nil {
		frames = append(frames, sf.cached.frames...)
		sf.cached = nil
	}
	for _, id := range frames {
		sf.c.remove(id)
	}
	sf.frames, sf.pending = nil, surfState{}
	if sf.sub != nil {
		sf.sub.detach()
	}
	for _, child := range sf.children() {
		if child.sub != nil {
			child.sub.parent = nil
		}
	}
	sf.above, sf.below = nil, nil
	if sf.xdg != nil {
		sf.xdg.unmap()
	}
	s.forget(sf)
	sf.img = nil
	s.dirty()
}

func (sf *surface) gone(*client) {
	sf.c.s.forget(sf)
	if sf.xdg != nil {
		sf.xdg.unmap()
	}
}

func (s *Server) forget(sf *surface) {
	if s.pointerFocus == sf {
		s.pointerFocus = nil
		s.pointerDown = 0
	}
	if s.keyFocus == sf {
		s.keyFocus, s.held = nil, nil
	}
	if s.cursor == sf {
		s.cursor = nil
	}
	if d := s.drag; d != nil {
		if d.icon == sf {
			d.icon = nil
		}
		if d.target == sf {
			d.target, d.offer = nil, nil
		}
	}
}

func bindSubcompositor(c *client, id, _ uint32) { c.add(id, subcompositorObj{}) }

type subcompositorObj struct{}

func (subcompositorObj) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		c.remove(id)
	case 1:
		subID := r.u32()
		sf, _ := c.objs[r.u32()].(*surface)
		parent, _ := c.objs[r.u32()].(*surface)
		switch {
		case sf == nil || parent == nil:
			c.fail("subsurface ", u32s(subID), " of a surface that does not exist")
			return
		case sf.role != roleNone || sf.sub != nil || sf.xdg != nil:
			c.fail("surface ", u32s(sf.id), " already has a role")
			return
		case parent.descends(sf):
			c.fail("surface ", u32s(sf.id), " cannot be its own ancestor")
			return
		}
		sub := &subsurface{surf: sf, parent: parent, sync: true}
		if !c.add(subID, sub) {
			return
		}
		sf.role, sf.sub = roleSub, sub
		parent.above = append(parent.above, sf)
	}
}

func (sf *surface) descends(from *surface) bool {
	for cur := sf; cur != nil; {
		if cur == from {
			return true
		}
		if cur.sub == nil {
			return false
		}
		cur = cur.sub.parent
	}
	return false
}

type subsurface struct {
	surf   *surface
	parent *surface
	pos    image.Point
	next   image.Point
	moved  bool
	sync   bool
}

func (sub *subsurface) synced() bool {
	for cur := sub; cur != nil; {
		if cur.sync {
			return true
		}
		if cur.parent == nil || cur.parent.sub == nil {
			return false
		}
		cur = cur.parent.sub
	}
	return false
}

func (sub *subsurface) detach() {
	if sub.parent == nil || sub.surf == nil {
		return
	}
	p := sub.parent
	p.above = without(p.above, sub.surf)
	p.below = without(p.below, sub.surf)
	sub.parent = nil
}

func without(list []*surface, sf *surface) []*surface {
	for i, cur := range list {
		if cur == sf {
			return append(list[:i:i], list[i+1:]...)
		}
	}
	return list
}

func (sub *subsurface) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		sub.detach()
		if sub.surf != nil {
			sub.surf.sub = nil
			sub.surf.role = roleNone
		}
		c.remove(id)
		c.s.dirty()
	case 1:
		sub.next, sub.moved = image.Pt(r.i32(), r.i32()), true
	case 2, 3:
		sibling, _ := c.objs[r.u32()].(*surface)
		sub.restack(sibling, op == 2)
		c.s.dirty()
	case 4:
		sub.sync = true
	case 5:
		sub.sync = false
		if sf := sub.surf; sf != nil && sf.cached != nil && !sub.synced() {
			cs := *sf.cached
			sf.cached = nil
			sf.apply(cs)
			c.s.dirty()
		}
	}
}

func (sub *subsurface) restack(sibling *surface, above bool) {
	p, sf := sub.parent, sub.surf
	if p == nil || sf == nil || sibling == nil || sibling == sf {
		return
	}
	p.above = without(p.above, sf)
	p.below = without(p.below, sf)
	insert := func(list []*surface, at int) []*surface {
		list = append(list, nil)
		copy(list[at+1:], list[at:])
		list[at] = sf
		return list
	}
	if sibling == p {
		if above {
			p.above = insert(p.above, 0)
		} else {
			p.below = append(p.below, sf)
		}
		return
	}
	for i, cur := range p.above {
		if cur == sibling {
			if above {
				p.above = insert(p.above, i+1)
			} else {
				p.above = insert(p.above, i)
			}
			return
		}
	}
	for i, cur := range p.below {
		if cur == sibling {
			if above {
				p.below = insert(p.below, i+1)
			} else {
				p.below = insert(p.below, i)
			}
			return
		}
	}
	p.above = append(p.above, sf)
}

func bindShm(c *client, id, _ uint32) {
	c.add(id, shmObj{})
	c.ev(id, 0).u(0).end()
	c.ev(id, 0).u(1).end()
}

type shmObj struct{}

func (shmObj) request(c *client, _ uint32, op uint16, r *reader) {
	if op != 0 {
		return
	}
	id := r.u32()
	fd := r.fd()
	size := r.i32()
	pool := &shmPool{fd: fd}
	switch {
	case fd < 0:
		c.fail("shm pool ", u32s(id), " without a file descriptor")
	case size <= 0 || size > maxPoolBytes:
		c.fail("shm pool ", u32s(id), " of ", strconv.Itoa(size), " bytes")
	case !c.add(id, pool):
	default:
		pool.remap(size)
		return
	}
	if fd >= 0 {
		_ = unix.Close(fd)
	}
}

type shmPool struct {
	fd      int
	data    []byte
	refs    int
	dropped bool
}

func (p *shmPool) remap(size int) {
	if p.data != nil {
		_ = unix.Munmap(p.data)
		p.data = nil
	}
	if p.fd < 0 || size <= 0 {
		return
	}
	data, err := unix.Mmap(p.fd, 0, size, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		logLine("wlnest: cannot map a shm pool of ", strconv.Itoa(size), " bytes: ", err.Error())
		return
	}
	p.data = data
}

func (p *shmPool) unref() {
	if !p.dropped || p.refs > 0 {
		return
	}
	if p.data != nil {
		_ = unix.Munmap(p.data)
		p.data = nil
	}
	if p.fd >= 0 {
		_ = unix.Close(p.fd)
		p.fd = -1
	}
}

func (p *shmPool) gone(*client) {
	p.dropped = true
	p.refs = 0
	p.unref()
}

func (p *shmPool) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		bufID := r.u32()
		b := &buffer{id: bufID, pool: p, off: r.i32(), w: r.i32(), h: r.i32(), stride: r.i32(), format: r.u32()}
		if !b.valid() {
			c.fail("buffer ", u32s(bufID), " of ", strconv.Itoa(b.w), "x", strconv.Itoa(b.h), ", stride ", strconv.Itoa(b.stride), ", format ", u32s(b.format), " at ", strconv.Itoa(b.off), " in a pool of ", strconv.Itoa(len(p.data)), " bytes")
			return
		}
		if c.add(bufID, b) {
			p.refs++
		}
	case 1:
		p.dropped = true
		c.remove(id)
		p.unref()
	case 2:
		size := r.i32()
		if size < len(p.data) || size > maxPoolBytes {
			c.fail("shm pool ", u32s(id), " resized from ", strconv.Itoa(len(p.data)), " to ", strconv.Itoa(size), " bytes")
			return
		}
		p.remap(size)
	}
}

func (b *buffer) valid() bool {
	if b.w <= 0 || b.h <= 0 || b.w > maxBufferSide || b.h > maxBufferSide || b.w*b.h > maxBufferPixels {
		return false
	}
	if b.format > 1 || b.off < 0 || b.stride < b.w*4 {
		return false
	}
	return b.pool != nil && int64(b.off)+int64(b.stride)*int64(b.h) <= int64(len(b.pool.data))
}

type buffer struct {
	id     uint32
	pool   *shmPool
	off    int
	w, h   int
	stride int
	format uint32
	dead   bool
}

func (b *buffer) request(c *client, id uint32, op uint16, _ *reader) {
	if op != 0 {
		return
	}
	b.dead = true
	c.remove(id)
	if b.pool != nil {
		b.pool.refs--
		b.pool.unref()
	}
}

func (b *buffer) release(c *client) {
	if !b.dead {
		c.ev(b.id, 0).end()
	}
}

func (b *buffer) read() (img *image.RGBA) {
	old := debug.SetPanicOnFault(true)
	defer func() {
		debug.SetPanicOnFault(old)
		if recover() != nil {
			img = nil
		}
	}()
	p := b.pool
	if !b.valid() || p.data == nil {
		return nil
	}
	img = image.NewRGBA(image.Rect(0, 0, b.w, b.h))
	alpha := uint32(0)
	if b.format == 1 {
		alpha = 0xff000000
	}
	for y := 0; y < b.h; y++ {
		src := p.data[b.off+y*b.stride : b.off+y*b.stride+b.w*4]
		dst := img.Pix[y*img.Stride : y*img.Stride+b.w*4]
		swapChannels(dst, src, alpha)
	}
	return img
}

var littleEndian = func() bool {
	probe := uint16(1)
	return *(*byte)(unsafe.Pointer(&probe)) == 1
}()

func swapChannels(dst, src []byte, alpha uint32) {
	n := min(len(src), len(dst)) &^ 3
	i := 0
	if n >= 8 && littleEndian && uintptr(unsafe.Pointer(unsafe.SliceData(src)))%8 == 0 && uintptr(unsafe.Pointer(unsafe.SliceData(dst)))%8 == 0 {
		words := n / 8
		in := unsafe.Slice((*uint64)(unsafe.Pointer(unsafe.SliceData(src))), words)
		out := unsafe.Slice((*uint64)(unsafe.Pointer(unsafe.SliceData(dst))), words)
		fill := uint64(alpha)<<32 | uint64(alpha)
		for k, v := range in {
			out[k] = v&0xff00ff00ff00ff00 | v>>16&0x000000ff000000ff | v&0x000000ff000000ff<<16 | fill
		}
		i = words * 8
	}
	for ; i+4 <= n; i += 4 {
		v := order.Uint32(src[i:])
		order.PutUint32(dst[i:], v&0xff00ff00|v>>16&0xff|v&0xff<<16|alpha)
	}
}

func (b *buffer) readUnlocked(s *Server) *image.RGBA {
	s.mu.Unlock()
	defer s.mu.Lock()
	return b.read()
}

func bindOutput(c *client, id, version uint32) {
	c.add(id, simpleObj{destroyOp: 0})
	c.outputs = append(c.outputs, id)
	c.outputVersion = version
	c.describeOutput(id)
}

func (c *client) describeOutput(id uint32) {
	size := c.s.size
	c.ev(id, 0).i(0).i(0).i(size.X * 254 / 960).i(size.Y * 254 / 960).i(0).str("Rete").str("embedded").i(0).end()
	c.ev(id, 1).u(3).i(size.X).i(size.Y).i(60000).end()
	if c.outputVersion >= 2 {
		c.ev(id, 3).i(c.s.scale).end()
		c.ev(id, 2).end()
	}
}
