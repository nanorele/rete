//go:build linux

package wlnest

import (
	"image"
	"testing"
)

func TestSecondXdgSurfaceOnASurfaceIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, _, _ := c.toplevel(g, 64, 64)
	second := c.id()
	c.send(g.wm, 2, second, surf)
	c.send(second, 0)
	c.mustDrop("a second xdg_surface on one wl_surface")
	if sc := sceneOf(t, s); len(sc.Layers) != 0 {
		t.Fatalf("%d layers left after the client was dropped", len(sc.Layers))
	}
	serves(t, s)
}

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
