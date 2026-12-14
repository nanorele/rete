package widgets

import (
	"image"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestGioXTableCost(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	th := newTestTheme()
	cols := []component.TableColumn{
		{Title: "Method", Width: 60},
		{Title: "URL"},
		{Title: "Status", Width: 60},
		{Title: "Size", Width: 80},
	}
	os.Stdout.WriteString("\n=== component.ColumnTable in VScrollList ===\n")
	perFrame := map[int]float64{}
	for _, rows := range []int{100, 1000, 10000} {
		txt := uniqueStrings(rows, "/v1/resource/%d")
		tbl := component.NewColumnTable(cols)
		var lst widget.List
		lst.Axis = layout.Vertical
		var r input.Router
		ops := new(op.Ops)
		now := time.Unix(1700000000, 0)
		sz := image.Pt(700, 700)

		frame := func() {
			ops.Reset()
			gtx := benchGtx(&r, ops, sz, now)
			layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return tbl.Header(gtx, th, component.TableColors{})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return component.VScrollList(gtx, th, &lst, rows, func(gtx layout.Context, i int) layout.Dimensions {
						return tbl.Row(gtx, func(c int) layout.Widget {
							return material.Label(th, unit.Sp(12), txt[i]).Layout
						})
					})
				}),
			)
			r.Frame(ops)
			now = now.Add(16 * time.Millisecond)
		}
		for i := 0; i < 8; i++ {
			frame()
		}
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		const frames = 40
		for i := 0; i < frames; i++ {
			frame()
		}
		runtime.ReadMemStats(&b)
		perFrame[rows] = float64(b.TotalAlloc-a.TotalAlloc) / frames / 1024
		t.Logf("rows=%6d ColumnTable %8.1f KB/frame", rows, perFrame[rows])
	}
	if base := perFrame[100]; perFrame[10000] > 2*base+8 {
		t.Errorf("frame cost scales with rows: %.1f KB/frame at 100 rows vs %.1f at 10000",
			base, perFrame[10000])
	}
}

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
