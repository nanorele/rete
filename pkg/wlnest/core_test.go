//go:build linux

package wlnest

import (
	"image"
	"testing"
	"time"
)

func sceneOf(t *testing.T, s *Server) Scene {
	t.Helper()
	done := make(chan Scene, 1)
	go func() { done <- s.Scene() }()
	select {
	case sc := <-done:
		return sc
	case <-time.After(3 * time.Second):
		t.Fatal("Scene did not return: the server is stuck")
		return Scene{}
	}
}

func serves(t *testing.T, s *Server) {
	t.Helper()
	c := dial(t, s)
	if !c.sync() {
		t.Fatal("the server no longer answers a new client")
	}
}

func TestSubsurfaceOfItselfIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, sub := c.surface(g), c.id()
	c.send(g.subcompositor, 1, sub, surf, surf)
	c.send(sub, 5)
	c.show(g, surf, 16, 16)
	c.mustDrop("a surface that is its own subsurface parent")
	sceneOf(t, s)
	serves(t, s)
}

func TestSubsurfaceCycleIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	sa, _, _ := c.toplevel(g, 64, 64)
	sb, subB, subA := c.surface(g), c.id(), c.id()
	c.send(g.subcompositor, 1, subB, sb, sa)
	c.send(subB, 5)
	c.show(g, sb, 16, 16)
	c.send(g.subcompositor, 1, subA, sa, sb)
	c.send(subA, 5)
	c.send(sa, 6)
	c.mustDrop("a subsurface cycle")
	sceneOf(t, s)
	serves(t, s)
}

func TestSubsurfaceRoleOnAWindowIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	top, _, _ := c.toplevel(g, 64, 64)
	other, sub := c.surface(g), c.id()
	c.send(g.subcompositor, 1, sub, top, other)
	c.mustDrop("a window surface turned into a subsurface")
	sceneOf(t, s)
}

func TestBufferSizeIsLimited(t *testing.T) {
	for _, dim := range [][2]int{{maxBufferSide + 1, 1}, {1, maxBufferSide + 1}, {0, 4}, {4, -4}} {
		s := startServer(t)
		c := dial(t, s)
		g := c.globals()
		pool := c.id()
		c.send(g.shm, 0, pool, wlFD(memfd(t, 4096)), 4096)
		c.send(pool, 0, c.id(), 0, dim[0], dim[1], dim[0]*4, uint32(1))
		if !c.dropped(3 * time.Second) {
			t.Errorf("a buffer of %dx%d was accepted", dim[0], dim[1])
		}
	}
}

func TestRequestToAnUnknownObjectDropsTheClient(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	c.globals()
	c.send(4000, 1, uint32(1))
	c.mustDrop("a request to an object that does not exist")
	serves(t, s)
}

func TestDestroyedSurfaceDeletesItsPendingFrameCallbacks(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, pending, cached, sub, child := c.surface(g), c.id(), c.id(), c.id(), c.surface(g)
	c.send(surf, 3, pending)
	c.send(surf, 0)
	c.send(g.subcompositor, 1, sub, child, c.surface(g))
	c.send(child, 3, cached)
	c.send(child, 6)
	c.send(child, 0)
	if !c.sync() {
		t.Fatal("destroying a surface dropped the client")
	}
	deleted := map[uint32]bool{}
	for _, e := range c.events {
		if e.obj == 1 && e.op == 1 && len(e.body) >= 4 {
			deleted[order.Uint32(e.body)] = true
		}
	}
	if !deleted[pending] {
		t.Error("a frame callback requested but not committed was not deleted with its surface")
	}
	if !deleted[cached] {
		t.Error("a frame callback of a cached subsurface commit was not deleted with its surface")
	}
	sceneOf(t, s)
}

func TestSubsurfacePositionWaitsForTheParentCommit(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	top, _, _ := c.toplevel(g, 64, 64)
	child, sub := c.surface(g), c.id()
	c.send(g.subcompositor, 1, sub, child, top)
	c.send(sub, 5)
	c.show(g, child, 8, 8)
	c.send(sub, 1, 10, 20)
	c.send(top, 6)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	at := func() image.Point {
		sc := sceneOf(t, s)
		for _, l := range sc.Layers {
			if l.Img.Bounds().Dx() == 8 {
				return l.Pos
			}
		}
		t.Fatal("the subsurface is not in the scene")
		return image.Point{}
	}
	if got := at(); got != image.Pt(10, 20) {
		t.Fatalf("subsurface at %v, want (10,20)", got)
	}
	c.send(sub, 1, 30, 40)
	if !c.sync() {
		t.Fatal("set_position dropped the client")
	}
	if got := at(); got != image.Pt(10, 20) {
		t.Fatalf("subsurface moved to %v before its parent was committed", got)
	}
	c.send(top, 6)
	if !c.sync() {
		t.Fatal("commit dropped the client")
	}
	if got := at(); got != image.Pt(30, 40) {
		t.Fatalf("subsurface at %v after the parent commit, want (30,40)", got)
	}
}

func TestPasteFromAPageWithoutFocusIsRefused(t *testing.T) {
	s := startServer(t)
	c, _, dev := pasteClient(t, s)
	fd := askPaste(t, c, lastOffer(t, c, dev))
	if got, done := pasted(t, fd, 3*time.Second); !done || got != "" {
		t.Fatalf("a page without focus pasted %q (finished %v)", got, done)
	}
	if s.PasteExpected() {
		t.Fatal("a page without focus made the host clipboard be read")
	}
}

func TestRegionAddAndSubtract(t *testing.T) {
	r := &region{ops: []rectOp{
		{r: image.Rect(0, 0, 100, 100), add: true},
		{r: image.Rect(40, 40, 60, 60)},
	}}
	for _, c := range []struct {
		p    image.Point
		want bool
	}{
		{image.Pt(10, 10), true},
		{image.Pt(50, 50), false},
		{image.Pt(99, 99), true},
		{image.Pt(100, 100), false},
	} {
		if got := r.contains(c.p); got != c.want {
			t.Errorf("contains(%v) = %v, want %v", c.p, got, c.want)
		}
	}
}

func TestSurfaceCovers(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	cases := []struct {
		name string
		sf   surface
		want bool
	}{
		{"no buffer", surface{solid: true}, false},
		{"opaque format", surface{img: img, solid: true}, true},
		{"translucent", surface{img: img}, false},
		{"opaque region over all", surface{img: img, opaque: &region{ops: []rectOp{{r: image.Rect(0, 0, 40, 30), add: true}}}}, true},
		{"opaque region over a part", surface{img: img, opaque: &region{ops: []rectOp{{r: image.Rect(0, 0, 20, 30), add: true}}}}, false},
		{"opaque region with a hole", surface{img: img, opaque: &region{ops: []rectOp{{r: image.Rect(0, 0, 40, 30), add: true}, {r: image.Rect(5, 5, 9, 9)}}}}, false},
		{"scaled buffer", surface{img: img, scale: 2, opaque: &region{ops: []rectOp{{r: image.Rect(0, 0, 20, 15), add: true}}}}, true},
	}
	for _, c := range cases {
		if got := c.sf.covers(); got != c.want {
			t.Errorf("%s: covers() = %v, want %v", c.name, got, c.want)
		}
	}
}

func benchRead(b *testing.B, w, h int, format uint32) {
	pool := &shmPool{fd: -1, data: make([]byte, w*h*4)}
	for i := range pool.data {
		pool.data[i] = byte(i)
	}
	buf := &buffer{pool: pool, w: w, h: h, stride: w * 4, format: format}
	b.SetBytes(int64(w * h * 4))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if buf.read() == nil {
			b.Fatal("the buffer was not read")
		}
	}
}

func BenchmarkBufferRead1080p(b *testing.B) { benchRead(b, 1920, 1080, 1) }

func BenchmarkBufferRead4K(b *testing.B) { benchRead(b, 3840, 2160, 1) }

func BenchmarkBufferRead4KAlpha(b *testing.B) { benchRead(b, 3840, 2160, 0) }

func TestBufferReadConvertsPixels(t *testing.T) {
	pool := &shmPool{fd: -1, data: []byte{0x10, 0x20, 0x30, 0x40, 0x01, 0x02, 0x03, 0x04, 0, 0, 0, 0, 0, 0, 0, 0}}
	argb := &buffer{pool: pool, w: 2, h: 1, stride: 8, format: 0}
	img := argb.read()
	if img == nil {
		t.Fatal("the buffer was not read")
	}
	if got, want := img.Pix[:8], []byte{0x30, 0x20, 0x10, 0x40, 0x03, 0x02, 0x01, 0x04}; string(got) != string(want) {
		t.Fatalf("ARGB pixels = %x, want %x", got, want)
	}
	xrgb := &buffer{pool: pool, w: 2, h: 2, stride: 8, format: 1}
	img = xrgb.read()
	if img == nil {
		t.Fatal("the buffer was not read")
	}
	if got, want := img.Pix[:8], []byte{0x30, 0x20, 0x10, 0xff, 0x03, 0x02, 0x01, 0xff}; string(got) != string(want) {
		t.Fatalf("XRGB pixels = %x, want %x", got, want)
	}
	if img.Pix[11] != 0xff || img.Pix[15] != 0xff {
		t.Fatal("XRGB pixels of the second row are not opaque")
	}
}

func TestSwapChannelsMatchesTheSlowPath(t *testing.T) {
	src := make([]byte, 4*37+3)
	for i := range src {
		src[i] = byte(i*7 + 3)
	}
	for _, alpha := range []uint32{0, 0xff000000} {
		for off := 0; off < 8; off++ {
			in := src[off:]
			n := len(in) &^ 3
			want := make([]byte, n)
			for x := 0; x < n; x += 4 {
				want[x], want[x+1], want[x+2], want[x+3] = in[x+2], in[x+1], in[x], in[x+3]
				if alpha != 0 {
					want[x+3] = 0xff
				}
			}
			got := make([]byte, n)
			swapChannels(got, in, alpha)
			if string(got) != string(want) {
				t.Fatalf("alpha %#x, offset %d: converted pixels differ", alpha, off)
			}
		}
	}
}
