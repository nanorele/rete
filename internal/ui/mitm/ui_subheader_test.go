package mitm

import (
	"image"
	"testing"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/unit"
)

func TestAudit09_SubHeaderFitsMinimumWindow(t *testing.T) {
	const w = 319
	rig := newUIRig(t, image.Pt(w, 328))
	rig.pinFont()
	rig.frames(3)
	ls := rig.labels()
	for _, seg := range []string{"Intercept", "History", "WebSockets"} {
		l := mustLabel(t, ls, seg)
		need := textWidth(rig.host.Theme, unit.Sp(12), seg, true)
		if l.bounds.Min.X+need > w {
			t.Errorf("segment %q runs past the right edge: x=%d needs %dpx of %d", seg, l.bounds.Min.X, need, w)
		}
	}
	if _, ok := findLabel(ls, "Bind:"); !ok {
		t.Error("Bind address is not reachable at the minimum window width")
	}
	f, ok := findLabel(ls, "filter flows…")
	if !ok {
		t.Fatal("filter box is not on screen")
	}
	if f.bounds.Min.X+60 > w {
		t.Errorf("filter box starts at x=%d of %d: it runs off the right edge", f.bounds.Min.X, w)
	}
}

func TestUILayout_ViewSwitcherButtons(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	seedFlows(rig.s)
	rig.frames(2)

	rig.s.SegInterc.Click()
	rig.frames(2)
	if rig.s.View != ViewIntercept {
		t.Errorf("View = %q, want %q", rig.s.View, ViewIntercept)
	}
	rig.s.SegWS.Click()
	rig.frames(2)
	if rig.s.View != ViewWebSockets {
		t.Errorf("View = %q, want %q", rig.s.View, ViewWebSockets)
	}
	rig.s.SegHistory.Click()
	rig.frames(2)
	if rig.s.View != ViewHistory {
		t.Errorf("View = %q, want %q", rig.s.View, ViewHistory)
	}
}

func TestB11_FilterBoxFocusesFromItsIconAndPadding(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	hint := mustLabel(t, rig.labels(), "filter flows…")
	rig.click(float32(hint.bounds.Min.X-12), float32(hint.bounds.Min.Y+4))
	if !rig.gtx().Focused(&rig.s.Filter) {
		t.Error("clicking the magnifier zone of the filter box does not focus the filter")
	}
}

func TestP4N6_FilterClearButtonIsAFullHeightTarget(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	hint := mustLabel(t, rig.labels(), "filter flows…")
	right := hint.bounds.Max.X + 6
	rig.s.Filter.SetText("api")
	rig.frames(2)
	x, y := float32(right-3), float32(hint.bounds.Min.Y-3)
	rig.move(x, y)
	rig.frames(1)
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("cursor %v in the corner of the filter box next to its clear button, want the hand", got)
	}
	rig.click(x, y)
	if got := rig.s.Filter.Text(); got != "" {
		t.Errorf("a click 3px from the right edge of the filter box did not clear it (%q): the clear button is a 14dp target", got)
	}
}
