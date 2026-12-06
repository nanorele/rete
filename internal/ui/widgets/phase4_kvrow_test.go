package widgets

import (
	"image"
	"testing"
	"time"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type p4KV struct {
	th         *material.Theme
	r          input.Router
	now        time.Time
	metric     unit.Metric
	key, value widget.Editor
	del        widget.Clickable
	keyW       float32
	drag       gesture.Drag
	lastX      float32
	belowMin   bool
	hover      Hover
	fade       Fade
	line       []KVRowLine
}

func newP4KV(sp float32) *p4KV {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	k := &p4KV{th: th, now: time.Unix(1700000000, 0), metric: unit.Metric{PxPerDp: 1, PxPerSp: sp}}
	k.key.SetText("Key")
	k.value.SetText("Value")
	return k
}

func (k *p4KV) frame() layout.Dimensions {
	k.now = k.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      k.metric,
		Constraints: layout.Constraints{Max: image.Pt(400, 400)},
		Source:      k.r.Source(),
		Now:         k.now,
	}
	d := KVRow(gtx, k.th, &k.key, &k.value, &k.del, &k.keyW, &k.drag, &k.lastX, &k.belowMin, 80, nil, &k.hover, &k.fade, k.line...)
	k.r.Frame(gtx.Ops)
	return d
}

func (k *p4KV) move(x, y float32) {
	k.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Source: pointer.Mouse})
	k.frame()
}

func (k *p4KV) lineHeight() int {
	gtx := layout.Context{Ops: new(op.Ops), Metric: k.metric}
	h, _ := LineMetrics(gtx, k.th, unit.Sp(11))
	return h
}

func TestP4KVRowHeightFollowsTextSize(t *testing.T) {
	for _, sp := range []float32{1, 20.0 / 14, 2} {
		k := newP4KV(sp)
		k.frame()
		d := k.frame()
		lineH := k.lineHeight()
		if need := 6 + lineH; d.Size.Y < need {
			t.Errorf("PxPerSp %.2f: the row is %dpx tall, the text line ends at %dpx (6dp padding + %dpx line)", sp, d.Size.Y, need, lineH)
		}
		gtx := layout.Context{Ops: new(op.Ops), Metric: k.metric}
		if got := KVRowHeight(gtx, k.th); got != d.Size.Y {
			t.Errorf("PxPerSp %.2f: KVRowHeight = %d, the row renders %dpx tall", sp, got, d.Size.Y)
		}
		if sp == 1 && d.Size.Y != 26 {
			t.Errorf("at the default text size the row must stay 26dp tall, got %d", d.Size.Y)
		}
	}
}

func TestP4KVRowValueCellKeepsItsWidthOnHover(t *testing.T) {
	k := newP4KV(1)
	k.frame()
	k.frame()
	if got := k.fade.Value(); got != 0 {
		t.Fatalf("setup: the delete button must start hidden, reveal %v", got)
	}
	k.move(399, 13)
	if k.del.Hovered() {
		t.Error("the delete column must not be clickable while the button is still hidden")
	}
	for i := 0; i < 2; i++ {
		k.move(395, 13)
	}
	if r := k.fade.Value(); r >= 0.5 {
		t.Fatalf("setup: after two frames the reveal must still be under 50%%, got %v", r)
	}
	if k.del.Hovered() {
		t.Error("the delete button must not be clickable below 50% reveal")
	}
	for i := 0; i < 20; i++ {
		k.move(395, 13)
	}
	if !k.del.Hovered() {
		t.Fatal("a fully revealed delete button must be hoverable")
	}
	if got := k.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the delete button must show the hand cursor, got %v", got)
	}
	k.move(377, 13)
	if k.del.Hovered() {
		t.Error("the 2dp spacer left of the delete button belongs to the row, not to the button")
	}
	k.move(374, 13)
	if got := k.r.Cursor(); got != pointer.CursorText {
		t.Errorf("x=374 must still be the Value cell (the delete column is always reserved), cursor %v", got)
	}
}

func TestP4KVRowDividerGrabCoversTheExtendedLine(t *testing.T) {
	k := newP4KV(1)
	k.line = []KVRowLine{{Extend: 4}}
	k.frame()
	d := k.frame()
	x := float32(80 + kvDividerHitDp/2)
	for _, y := range []float32{1, float32(d.Size.Y) - 1, float32(d.Size.Y) + 3} {
		k.move(x, y)
		if got := k.r.Cursor(); got != pointer.CursorColResize {
			t.Errorf("the divider at y=%v must show the column-resize cursor, got %v", y, got)
		}
	}
	k.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, float32(d.Size.Y)+2), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	k.frame()
	k.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x+40, float32(d.Size.Y)+2), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	k.frame()
	k.frame()
	if k.keyW < 110 {
		t.Errorf("a drag started in the strip between two rows must resize the key column, width %v", k.keyW)
	}
}
