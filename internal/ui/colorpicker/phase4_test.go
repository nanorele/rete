package colorpicker

import (
	"image"
	"testing"

	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func p4Theme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return th
}

func TestP4CloseButtonFitsItsLabelAtLargeTextSizes(t *testing.T) {
	for _, sp := range []float32{20.0 / 14, 2} {
		rig := newCPRig(t)
		rig.th = p4Theme()
		rig.metric = unit.Metric{PxPerDp: 1, PxPerSp: sp}
		d := rig.frames(2)

		gtx := layout.Context{Ops: new(op.Ops), Metric: rig.metric, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
		if got := Size(gtx); got != d.Size {
			t.Errorf("PxPerSp %.2f: Size() = %v but the card renders as %v", sp, got, d.Size)
		}
		lbl := material.Label(rig.th, unit.Sp(11), "Close").Layout(gtx).Size

		rowH := d.Size.Y - (cpRowY + cpInnerPad)
		if rowH < lbl.Y {
			t.Errorf("PxPerSp %.2f: the Close row is %dpx tall, its label needs %dpx", sp, rowH, lbl.Y)
		}
		y := float32(cpRowY) + float32(rowH)/2
		first, last := -1, -1
		for x := 0; x < cpWidth; x++ {
			rig.hover(float32(x), y)
			if rig.p.CloseBtn.Hovered() {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		if first < 0 {
			t.Fatalf("PxPerSp %.2f: the Close button was not found in its row", sp)
		}
		if w := last - first + 1; w < lbl.X {
			t.Errorf("PxPerSp %.2f: the Close button is %dpx wide, its label needs %dpx", sp, w, lbl.X)
		}
		if last >= cpWidth-cpInnerPad {
			t.Errorf("PxPerSp %.2f: the Close button must stay inside the card padding, right edge %d", sp, last)
		}
	}
}

func TestP4CloseButtonShowsHandCursor(t *testing.T) {
	rig := newCPRig(t)
	rig.frames(2)
	rig.hover(float32(cpCloseMin+cpCloseW/2), float32(cpRowY+cpPreviewH/2))
	rig.frame()
	if !rig.p.CloseBtn.Hovered() {
		t.Fatal("setup: the Close button must be hovered")
	}
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the Close button must show the hand cursor, got %v", got)
	}
}

func TestP4DefaultGeometryUnchanged(t *testing.T) {
	rig := newCPRig(t)
	rig.th = p4Theme()
	d := rig.frames(2)
	if want := image.Pt(cpWidth, cpRowY+cpPreviewH+cpInnerPad); d.Size != want {
		t.Errorf("at the default text size the card must stay %v, got %v", want, d.Size)
	}
	rig.hover(float32(cpCloseMin-1), float32(cpRowY+cpPreviewH/2))
	if rig.p.CloseBtn.Hovered() {
		t.Error("at the default text size the Close button must stay 64dp wide")
	}
	rig.hover(float32(cpCloseMin), float32(cpRowY+cpPreviewH/2))
	if !rig.p.CloseBtn.Hovered() {
		t.Error("at the default text size the Close button must start at its usual left edge")
	}
}
