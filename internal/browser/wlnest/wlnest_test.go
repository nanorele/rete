//go:build linux

package wlnest

import (
	"image"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestPositionerPlacesBelowAnchor(t *testing.T) {
	p := &positioner{size: image.Pt(100, 50), anchor: image.Rect(10, 10, 30, 30), edge: 2, gravity: 2}
	got := p.place(image.Rect(0, 0, 400, 300))
	if want := image.Rect(-30, 30, 70, 80); got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPositionerSlidesIntoBounds(t *testing.T) {
	p := &positioner{size: image.Pt(100, 50), anchor: image.Rect(10, 10, 30, 30), edge: 2, gravity: 2, constraint: 1}
	got := p.place(image.Rect(0, 0, 400, 300))
	if want := image.Rect(0, 30, 100, 80); got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPositionerFlipsWhenItDoesNotFit(t *testing.T) {
	p := &positioner{size: image.Pt(100, 120), anchor: image.Rect(200, 250, 220, 270), edge: 6, gravity: 8, constraint: 8}
	got := p.place(image.Rect(0, 0, 400, 300))
	if got.Max.Y > 300 || got.Min.Y < 0 {
		t.Fatalf("popup left the bounds: %v", got)
	}
	if got.Max.Y != 250 {
		t.Fatalf("popup was not flipped above the anchor: %v", got)
	}
}

func TestPositionerShrinksAPopupThatCannotFit(t *testing.T) {
	p := &positioner{size: image.Pt(100, 500), anchor: image.Rect(10, 100, 30, 120), edge: 2, gravity: 2, constraint: 2 | 8 | 32}
	got := p.place(image.Rect(0, 0, 400, 300))
	if want := image.Rect(-30, 0, 70, 300); got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
	p.constraint = 0
	if got := p.place(image.Rect(0, 0, 400, 300)); got.Dy() != 500 {
		t.Fatalf("an unconstrained popup was resized: %v", got)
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

func TestMessageRoundTrip(t *testing.T) {
	c := &client{}
	c.ev(7, 3).u(42).i(-5).fixed(1.5).str("text").arr([]byte{1, 2, 3}).end()
	b := c.out
	if id, op, size := order.Uint32(b), order.Uint16(b[4:]), int(order.Uint16(b[6:])); id != 7 || op != 3 || size != len(b) {
		t.Fatalf("header: id %d op %d size %d of %d", id, op, size, len(b))
	}
	if len(b)%4 != 0 {
		t.Fatalf("message of %d bytes is not padded", len(b))
	}
	r := &reader{c: c, b: b[8:]}
	if v := r.u32(); v != 42 {
		t.Errorf("u32 = %d", v)
	}
	if v := r.i32(); v != -5 {
		t.Errorf("i32 = %d", v)
	}
	if v := r.fixed(); v != 1.5 {
		t.Errorf("fixed = %v", v)
	}
	if v := r.str(); v != "text" {
		t.Errorf("str = %q", v)
	}
	if v := r.bytes(); len(v) != 3 || v[2] != 3 {
		t.Errorf("bytes = %v", v)
	}
	if r.bad {
		t.Error("reader flagged a well-formed message")
	}
	r.u32()
	if !r.bad {
		t.Error("reading past the end was not flagged")
	}
}

func TestServerIDsStartAtBase(t *testing.T) {
	c := &client{next: serverIDBase}
	if a, b := c.newID(), c.newID(); a != serverIDBase || b != serverIDBase+1 {
		t.Fatalf("got %#x, %#x", a, b)
	}
}

func TestListenSweepsStaleSockets(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	stale := filepath.Join(dir, "rete-2147483646-0")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	other := filepath.Join(dir, "rete-notes-1")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Listen(image.Pt(100, 100))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, s.Display())
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("no socket at %s: %v", path, err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Errorf("stale socket was kept: %v", err)
	}
	if _, err := os.Lstat(other); err != nil {
		t.Errorf("an unrelated file was removed: %v", err)
	}
	s.Close()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("socket was left behind after Close: %v", err)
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
