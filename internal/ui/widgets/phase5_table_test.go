package widgets

import (
	"image"
	"testing"

	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func tableCellWidths(tbl *Table, m unit.Metric, rowW int) []int {
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: m, Constraints: layout.Exact(image.Pt(rowW, 40))}
	out := make([]int, len(tbl.Columns()))
	tbl.Row(gtx, func(i int) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			out[i] = gtx.Constraints.Max.X
			return layout.Dimensions{}
		}
	})
	return out
}

func TestTableFixedColumnsFollowTheTextSize(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	cols := func() []TableColumn {
		return []TableColumn{
			{Title: "Method", Width: unit.Dp(56), Align: text.Start},
			{Title: "Status", Width: unit.Dp(48), Align: text.Start},
			{Title: "File", Width: 0, Align: text.Start},
			{Title: "Size", Width: unit.Dp(64), Align: text.End},
		}
	}
	natural := func(m unit.Metric, s string) int {
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: m, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
		lbl := material.Label(th, unit.Sp(11), s)
		lbl.MaxLines = 1
		return lbl.Layout(gtx).Size.X
	}
	base := unit.Metric{PxPerDp: 1, PxPerSp: 1}
	baseW := tableCellWidths(NewTable(cols()), base, 2000)
	samples := map[int]string{}
	for i, candidates := range map[int][]string{0: {"OPTIONS", "DELETE", "PATCH", "GET"}, 1: {"(failed)", "200", "404"}, 3: {"1023.9 kB", "12.5 MB", "640 B"}} {
		for _, c := range candidates {
			if natural(base, c) <= baseW[i] {
				samples[i] = c
				break
			}
		}
		if samples[i] == "" {
			t.Fatalf("setup: nothing fits column %d (%dpx) at the base text size", i, baseW[i])
		}
	}
	for _, scale := range []float32{1.3, 1.6, 2} {
		m := unit.Metric{PxPerDp: 1, PxPerSp: scale}
		tbl := NewTable(cols())
		got := tableCellWidths(tbl, m, 2000)
		for i, s := range samples {
			if need := natural(m, s); need > got[i] {
				t.Errorf("text scale %.1f: column %q is %dpx wide but %q needs %dpx: the value is cut with an ellipsis", scale, tbl.Columns()[i].Title, got[i], s, need)
			}
		}
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: m, Constraints: layout.Exact(image.Pt(2000, 40))}
		if hd := tbl.Header(gtx, th); hd.Size.X != 2000 {
			t.Errorf("text scale %.1f: header width %d", scale, hd.Size.X)
		}
		if again := tableCellWidths(tbl, base, 2000); again[0] != baseW[0] || again[3] != baseW[3] {
			t.Errorf("back at the base text size the columns must return to %v, got %v", baseW, again)
		}
		if px := TableColPx(layout.Context{Metric: m}, unit.Dp(56)); px < int(56*scale) {
			t.Errorf("TableColPx(56dp) at text scale %.1f = %d", scale, px)
		}
	}
	small := tableCellWidths(NewTable(cols()), unit.Metric{PxPerDp: 1, PxPerSp: 0.8}, 2000)
	for i := range small {
		if i != 2 && small[i] != baseW[i] {
			t.Errorf("a smaller text size must not shrink column %d: %d -> %d", i, baseW[i], small[i])
		}
	}
	hi := tableCellWidths(NewTable(cols()), unit.Metric{PxPerDp: 2, PxPerSp: 2}, 4000)
	for i := range hi {
		if i != 2 && hi[i] != 2*baseW[i] {
			t.Errorf("display scaling alone must keep the dp widths: column %d is %d, want %d", i, hi[i], 2*baseW[i])
		}
	}
}
