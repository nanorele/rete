package varpopup

import (
	"image"
	"testing"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/gpu/headless"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func (rg *rig) p4Frame(sp float32) *op.Ops {
	gtx := rg.gtx()
	gtx.Metric.PxPerSp = sp
	rg.s.Layout(gtx, rg.host)
	rg.r.Frame(gtx.Ops)
	return gtx.Ops
}

func (rg *rig) p4Move(sp, x, y float32) *op.Ops {
	rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rg.p4Frame(sp)
	return rg.p4Frame(sp)
}

func (rg *rig) p4Span(sp float32, c *widget.Clickable, vertical bool, fixed float32, from, to int) (first, last int) {
	first, last = -1, -1
	for v := from; v < to; v++ {
		x, y := float32(v), fixed
		if vertical {
			x, y = fixed, float32(v)
		}
		rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
		rg.p4Frame(sp)
		if c.Hovered() {
			if first < 0 {
				first = v
			}
			last = v
		}
	}
	return first, last
}

func p4Open(t *testing.T, sp float32) *rig {
	t.Helper()
	rg := newRig(t, twoEnvs(), "e1", image.Pt(500, 420))
	rg.host.ChipHovered = func() bool { return true }
	rg.s.OpenAt("token", "dev-tok", nil, struct{ Start, End int }{Start: 1, End: 5}, f32.Pt(20, 40), "e1")
	rg.p4Frame(sp)
	rg.p4Frame(sp)
	return rg
}

func TestP4EnvSelectorFitsItsLabelAtLargeTextSizes(t *testing.T) {
	for _, sp := range []float32{1, 20.0 / 14, 2} {
		rg := p4Open(t, sp)
		rect := rg.s.lastRect
		first, last := rg.p4Span(sp, &rg.s.EnvBtn, true, float32(rect.Min.X+100), rect.Min.Y, rect.Max.Y)
		if first < 0 {
			t.Fatalf("PxPerSp %.2f: the environment selector was not found in the popup", sp)
		}
		h := last - first + 1
		gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: sp}, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
		lbl := material.Label(rg.host.Theme, unit.Sp(12), "Dev").Layout(gtx).Size
		if h < lbl.Y {
			t.Errorf("PxPerSp %.2f: the environment selector is %dpx tall, its label needs %dpx", sp, h, lbl.Y)
		}
		if sp == 1 && h != 26 {
			t.Errorf("at the default text size the selector must stay 26dp tall, got %d", h)
		}
	}
}

func TestP4EnvSelectorShowsHover(t *testing.T) {
	rg := p4Open(t, 1)
	rect := rg.s.lastRect
	first, last := rg.p4Span(1, &rg.s.EnvBtn, true, float32(rect.Min.X+100), rect.Min.Y, rect.Max.Y)
	if first < 0 {
		t.Fatal("setup: the environment selector was not found")
	}
	mid := (first + last) / 2
	sample := image.Pt(rect.Min.X+200, mid)

	win, err := headless.NewWindow(rg.sz.X, rg.sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()
	shot := func(ops *op.Ops) image.Image {
		if err := win.Frame(ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: win.Size()})
		if err := win.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	idleOps := rg.p4Move(1, float32(rect.Min.X+100), float32(rect.Min.Y+4))
	if rg.s.EnvBtn.Hovered() {
		t.Fatal("setup: the pointer must be off the selector")
	}
	idle := shot(idleOps).At(sample.X, sample.Y)
	hotOps := rg.p4Move(1, float32(rect.Min.X+100), float32(mid))
	if !rg.s.EnvBtn.Hovered() {
		t.Fatal("setup: the selector must be hovered")
	}
	hot := shot(hotOps).At(sample.X, sample.Y)
	if idle == hot {
		t.Errorf("the environment selector must show hover feedback, fill stayed %v", idle)
	}
	if got := rg.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the environment selector must show the hand cursor, got %v", got)
	}
}

func TestP4EnvListRowsReachTheRightEdge(t *testing.T) {
	rg := p4Open(t, 1)
	rg.s.EnvMenuOpen = true
	rg.p4Frame(1)
	rg.p4Frame(1)
	rect := rg.s.lastRect
	rowY := -1
	for y := rect.Min.Y; y < rect.Max.Y && rowY < 0; y++ {
		rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(rect.Min.X+100), float32(y)), Source: pointer.Mouse})
		rg.p4Frame(1)
		if rg.s.EnvClicks[1].Hovered() {
			rowY = y + 3
		}
	}
	if rowY < 0 {
		t.Fatal("setup: the first environment row was not found")
	}
	first, last := rg.p4Span(1, &rg.s.EnvClicks[1], false, float32(rowY), rect.Min.X, rect.Max.X)
	left := first - rect.Min.X
	right := rect.Max.X - 1 - last
	if left != right {
		t.Errorf("rows of a list that does not scroll must have equal side margins: left %dpx, right %dpx", left, right)
	}
}
