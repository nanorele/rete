package har

import (
	"image/color"
	"testing"

	"rete/internal/ui/theme"
)

func TestP5M3_PagesInfoAndToolbarColoursAreReadableOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	for _, def := range theme.Registry {
		theme.Apply(def.Palette)
		check := func(what string, fg, bg color.NRGBA, min float32) {
			t.Helper()
			bg.A = 255
			if got := theme.ContrastRatio(fg, bg); got < min {
				t.Errorf("%s: %s has contrast %.2f < %.1f (fg %v on %v)", def.ID, what, got, min, fg, bg)
			}
		}
		check("title of the selected page", selectedPageTitle(), theme.Composite(theme.AccentDim, theme.Bg), minTextContrast)
		check("info section heading", infoHeading(), theme.Bg, minTextContrast)
		check("toolbar HAR icon", toolbarMark(), theme.BgDark, 3)
		check("toolbar error text", toolbarErrorText(), theme.BgDark, minTextContrast)
	}
}

func TestP5M2_TrimKeepsTheInspectorAndScrollOfTheSurvivingSelection(t *testing.T) {
	rig := newLiveRig(60)
	rig.s.SelReq = 37
	rig.s.InspTab = 1
	rig.frame()
	rig.s.ReqList.Position.First = 30
	rig.s.ReqList.Position.Offset = 0
	rig.s.ReqList.Position.BeforeEnd = true
	rig.frame()
	rig.frame()
	if got := rig.s.ReqViewer.Text(); got != `{"i":37}` {
		t.Fatalf("precondition: viewer shows %q", got)
	}
	gen := rig.s.ReqViewer.TextGen()
	first := rig.s.ReqList.Position.First

	rig.doc.Entries = append(rig.doc.Entries[:0:0], rig.doc.Entries[3:]...)
	rig.s.SyncLive(rig.doc, true, 3, nil)
	rig.frame()
	rig.frame()
	if rig.s.SelReq != 34 {
		t.Fatalf("selection after a trim of 3 = %d, want 34", rig.s.SelReq)
	}
	if got := rig.s.ReqViewer.Text(); got != `{"i":37}` {
		t.Errorf("after the trim the inspector shows %q, want the body of the request that stayed selected", got)
	}
	if rig.s.ReqViewer.TextGen() != gen {
		t.Error("trimming old requests reloaded the body of the selected request: its scroll position, text selection and search are lost on every trim")
	}
	if got := rig.s.ReqList.Position.First; got != first-3 {
		t.Errorf("after 3 requests were trimmed the list shows row %d first, want %d: the list jumped away from the rows the user was reading", got, first-3)
	}

	rig.doc.Entries = append(rig.doc.Entries[:0:0], rig.doc.Entries[2:]...)
	rig.doc.Entries[32].Response.Content.Text = `{"late":true}`
	rig.s.SyncLive(rig.doc, true, 2, nil)
	rig.frame()
	rig.frame()
	if got := rig.s.ReqViewer.Text(); got != `{"late":true}` {
		t.Errorf("a response that arrived together with a trim is not shown: viewer has %q", got)
	}

	rig.s.SyncLive(rig.doc, true, -1, nil)
	rig.frame()
	if rig.s.SelReq != -1 {
		t.Errorf("a reloaded journal kept selection %d", rig.s.SelReq)
	}
}
