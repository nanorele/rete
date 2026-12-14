package explorer

import (
	"image"
	"testing"
	"time"

	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/widget"
)

func TestP5WordJumpUsesTheAppRulesInEveryField(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	rg.s.NetOpen = true
	rg.s.proxyOpen = true
	rg.appFrame(nil)
	fields := []struct {
		name string
		ed   *widget.Editor
	}{
		{"address bar", &rg.s.URL},
		{"request filter", &rg.s.Filter},
		{"profile name", &rg.s.NameEd},
		{"proxy host", &rg.s.HostEd},
	}
	for _, f := range fields {
		f.ed.SetText("https://3400.api.stub-api.example/")
		rg.focus(f.ed)
		if !rg.focused(f.ed) {
			t.Fatalf("%s: the field did not take the keyboard", f.name)
		}
		f.ed.SetCaret(34, 34)
		rg.appFrame(nil)
		rg.pressKey(key.NameLeftArrow, key.ModShortcut)
		if s, _ := f.ed.Selection(); s != 26 {
			t.Errorf("%s: Ctrl+Left from the end put the caret at %d, want 26 (start of \"example/\")", f.name, s)
		}
	}
}

func TestP5FilterStaysUsableAfterAnExportNote(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	rg.s.NetOpen = true
	rg.appFrame(nil)
	rg.focus(&rg.s.Filter)
	if !rg.focused(&rg.s.Filter) {
		t.Fatalf("precondition: the filter field cannot be focused")
	}
	rg.s.netNote = "Exported 3 requests"
	rg.appFrame(nil)
	rg.appFrame(nil)
	if !rg.focused(&rg.s.Filter) {
		t.Fatalf("the filter field is gone once an export note is shown: nothing brings it back")
	}
	for i := 0; i < 600; i++ {
		rg.appFrame(nil)
	}
	if rg.s.netNote != "" {
		t.Errorf("the export note %q is still shown after %v", rg.s.netNote, 600*16*time.Millisecond)
	}
	rg.s.setNetNote("Export failed: disk full", true)
	for i := 0; i < 600; i++ {
		rg.appFrame(nil)
	}
	if rg.s.netNote == "" {
		t.Errorf("a failed export stopped being reported on its own")
	}
	if !rg.focused(&rg.s.Filter) {
		t.Errorf("the filter field is gone while a failed export is reported")
	}
}

func TestP5SegmentedRowGrowsWithTheTextSize(t *testing.T) {
	rg := newRig(t)
	var clicks [3]widget.Clickable
	for _, scale := range []float32{1, 2} {
		gtx := rg.gtx(image.Pt(240, 400))
		gtx.Metric.PxPerSp = scale
		gtx.Constraints.Min = image.Point{}
		d := segmented(gtx, rg.host.Theme, clicks[:], schemeLabels, 0, nil)
		lineH, _ := widgets.LineMetrics(gtx, rg.host.Theme, 11)
		if d.Size.Y < lineH+4 {
			t.Errorf("text scale %v: the row is %dpx tall for a %dpx line of text: the labels are cut", scale, d.Size.Y, lineH)
		}
		if scale == 1 && d.Size.Y != 26 {
			t.Errorf("the row is %dpx tall at the default text size, want 26", d.Size.Y)
		}
	}
}
