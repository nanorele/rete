package netlimit

import (
	"image"
	"testing"

	netlim "rete/internal/netlimit"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
)

func TestAuditBodyScrollsToStartButton(t *testing.T) {
	rg := newRig(t, image.Pt(360, 220))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.bodies(2)
	rg.move(180, 100)
	rg.body()
	for range 6 {
		rg.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(180, 100), Source: pointer.Mouse, Scroll: f32.Pt(0, 300)})
		rg.body()
	}
	reached := false
	for y := float32(12); y < 216 && !reached; y += 4 {
		rg.move(180, y)
		rg.bodies(2)
		reached = rg.s.startBtn.Hovered()
	}
	if !reached {
		t.Error("in a 220px tall sidebar the Start limiting button must be reachable by scrolling")
	}
}

func TestAuditLimitRowStacksWhenNarrow(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.bodies(2)
	row := func(w int) layout.Dimensions {
		gtx := rg.gtx()
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 800)}
		return rg.s.limitRow(gtx, &rg.s.inEd, &rg.s.inUnit, "Download")
	}
	wide, narrow := row(340), row(120)
	if narrow.Size.Y <= wide.Size.Y {
		t.Errorf("in a 120px row the unit chips must drop below the input so it keeps its width, heights wide=%d narrow=%d", wide.Size.Y, narrow.Size.Y)
	}
}

func TestAuditTrafficNumbersStackWhenNarrow(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.sections(2)
	card := func(w int) layout.Dimensions {
		gtx := rg.gtx()
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 2000)}
		return rg.s.graphCard(gtx)
	}
	wide, narrow := card(872), card(300)
	if narrow.Size.Y <= wide.Size.Y {
		t.Errorf("in a 300px card the numbers must move under the graph instead of being clipped, heights wide=%d narrow=%d", wide.Size.Y, narrow.Size.Y)
	}
}

func TestAuditDisabledStartButtonIgnoresClicks(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = false
	rg.bodies(2)
	rg.s.startBtn.Click()
	rg.bodies(2)
	if got := rg.s.getErr(); got != "" {
		t.Errorf("a disabled Start limiting button must not act on clicks, got error %q", got)
	}
}

func TestAuditPickerHoverUsesMeasuredRowHeight(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "a.exe"}, {PID: 2, Name: "b.exe"}})
	rg.bodies(2)
	if rg.s.procRowH <= 0 {
		t.Fatal("the picker must record the real row height for hover hit-testing")
	}
}

func TestAuditUnitChipsFitNarrowRow(t *testing.T) {
	const w = 108
	rg := newRig(t, image.Pt(w, 800))
	rg.bodies(2)
	want := len(units) - 1
	if rg.s.inUnit.idx == want {
		rg.s.inUnit.idx = 0
	}
	for y := float32(40); y < 220 && rg.s.inUnit.idx != want; y += 5 {
		for x := float32(w - 34); x < w-6 && rg.s.inUnit.idx != want; x += 6 {
			rg.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
			rg.body()
			rg.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
			rg.bodies(2)
		}
	}
	if rg.s.inUnit.idx != want {
		t.Fatalf("in a %dpx sidebar body the last unit chip must stay reachable (it was clipped away)", w)
	}
}
