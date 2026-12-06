package har

import (
	"image"
	"testing"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func TestColumnSetIsChosenFromTheWidthsTheTableReallyUses(t *testing.T) {
	for _, sp := range []float32{1, 1.5, 2} {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: sp},
			Constraints: layout.Exact(image.Pt(4000, 600)),
		}
		for contentW := 200; contentW <= 2400; contentW += 40 {
			s := &Section{}
			tbl, kinds := s.tableFor(gtx, contentW)
			fixed := 0
			for _, c := range columnsFor(kinds) {
				fixed += widgets.TableColPx(gtx, c.Width)
			}
			if len(kinds) == len(tableKindsTiny) {
				continue
			}
			if fixed+tableFlexMin > contentW {
				t.Fatalf("text scale %.1f, table %dpx wide: %d columns were chosen whose fixed widths need %dpx, leaving the name column under %ddp", sp, contentW, len(kinds), fixed, tableFlexMin)
			}
			_ = tbl
		}
	}
}
