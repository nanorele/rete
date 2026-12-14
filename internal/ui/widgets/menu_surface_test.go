package widgets

import (
	"image"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestGioListCost(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	th := newTestTheme()
	for _, rows := range []int{100, 1000, 10000} {
		txt := uniqueStrings(rows, "GET /v1/resource/%d")
		var lst widget.List
		lst.Axis = layout.Vertical
		var r input.Router
		ops := new(op.Ops)
		now := time.Unix(1700000000, 0)
		sz := image.Pt(600, 700)

		frame := func() {
			ops.Reset()
			gtx := layout.Context{
				Ops:         ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(sz),
				Source:      r.Source(),
				Now:         now,
			}
			material.List(th, &lst).Layout(gtx, rows, func(gtx layout.Context, i int) layout.Dimensions {
				return material.Label(th, unit.Sp(12), txt[i]).Layout(gtx)
			})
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
		t.Logf("material.List rows=%6d  %8.1f KB/frame", rows, float64(b.TotalAlloc-a.TotalAlloc)/float64(frames)/1024)
	}
}

func uniqueStrings(n int, format string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = strings.Replace(format, "%d", strconv.Itoa(i), 1)
	}
	return out
}

func benchGtx(r *input.Router, ops *op.Ops, sz image.Point, now time.Time) layout.Context {
	return layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Source:      r.Source(),
		Now:         now,
	}
}

func TestGioXListCost(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	th := newTestTheme()
	os.Stdout.WriteString("\n=== component.VScrollList vs material.List ===\n")
	for _, rows := range []int{100, 10000} {
		txt := uniqueStrings(rows, "GET /v1/resource/%d")
		for _, mode := range []string{"material.List", "VScrollList"} {
			var lst widget.List
			lst.Axis = layout.Vertical
			var r input.Router
			ops := new(op.Ops)
			now := time.Unix(1700000000, 0)
			sz := image.Pt(600, 700)

			frame := func() {
				ops.Reset()
				gtx := benchGtx(&r, ops, sz, now)
				el := func(gtx layout.Context, i int) layout.Dimensions {
					return material.Label(th, unit.Sp(12), txt[i]).Layout(gtx)
				}
				if mode == "VScrollList" {
					component.VScrollList(gtx, th, &lst, rows, el)
				} else {
					material.List(th, &lst).Layout(gtx, rows, el)
				}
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
			t.Logf("rows=%6d %-14s %8.1f KB/frame", rows, mode, float64(b.TotalAlloc-a.TotalAlloc)/frames/1024)
		}
	}
}
