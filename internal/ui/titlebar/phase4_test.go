package titlebar

import (
	"image"
	"testing"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func TestTextButtonsGrowWithTheUITextSize(t *testing.T) {
	th := shapedTheme()
	for _, sp := range []float32{1, 20.0 / 14, 2} {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: sp},
			Constraints: layout.Exact(image.Pt(1280, 30)),
		}
		for _, label := range []string{"Settings", "Report Bug"} {
			text := widgets.MeasureTextWidth(gtx, th, unit.Sp(12), font.Font{}, label)
			got := textBtnWidth(gtx, th, label)
			if need := text + 16 + 6; got < need {
				t.Errorf("PxPerSp %.2f: the %q button is %dpx wide, icon + label need %dpx: the label is cut", sp, label, got, need)
			}
			if sp == 1 && got != 100 {
				t.Errorf("at the default text size the %q button must stay 100dp wide, got %d", label, got)
			}
		}
	}
}
