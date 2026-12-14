package binview

import (
	"image"
	"testing"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func TestAudit09_ChipBarFitsNarrowPane(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	natural := func(txt string) int {
		gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
		return widgets.MonoLabel(th, unit.Sp(11), txt).Layout(gtx).Size.X
	}
	for _, w := range []int{400, 250, 200} {
		var r input.Router
		var p Picker
		gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(w, 40)), Source: r.Source()}
		Bar(gtx, th, &p, "1.2M")
		r.Frame(gtx.Ops)
		found := map[string]image.Rectangle{}
		for _, n := range r.AppendSemantics(nil) {
			if n.Desc.Label != "" {
				found[n.Desc.Label] = n.Desc.Bounds
			}
		}
		for m := Mode(0); m < modeCount; m++ {
			b, ok := found[m.Label()]
			if !ok {
				t.Errorf("width %d: chip %q is not laid out", w, m.Label())
				continue
			}
			need := natural(m.Label())
			if b.Dx() < need || b.Min.X+need > w {
				t.Errorf("width %d: chip %q has %dpx at x=%d, needs %dpx", w, m.Label(), b.Dx(), b.Min.X, need)
			}
		}
	}
}
