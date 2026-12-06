package explorer

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"testing"
	"time"

	"rete/internal/browser"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/widget"
)

func TestMain(m *testing.M) {
	if os.Getenv("RETE_LIVE_BROWSER") == "" {
		startBrowser = func(context.Context, browser.Profile, *browser.NetLog, browser.Events, browser.NativeHost, browser.Options) (*browser.Session, error) {
			return nil, errors.New("browsers are not started by unit tests")
		}
	}
	os.Exit(m.Run())
}

const p5SideW = 260

func (rg *rig) appFrame(exec func(gtx layout.Context)) {
	gtx := rg.gtx(image.Pt(p5SideW+1000, 700))
	if exec != nil {
		exec(gtx)
	}
	side := gtx
	side.Constraints = layout.Exact(image.Pt(p5SideW, 700))
	rg.s.LayoutSidebar(side, rg.host)
	off := op.Offset(image.Pt(p5SideW, 0)).Push(gtx.Ops)
	body := gtx
	body.Constraints = layout.Exact(image.Pt(1000, 700))
	rg.s.Layout(body, rg.host)
	off.Pop()
	rg.s.EndFrame(rg.s.MenuOpen())
	rg.r.Frame(gtx.Ops)
}

func (rg *rig) focused(tag any) bool {
	return rg.r.Source().Focused(tag)
}

func (rg *rig) focus(tag any) {
	rg.appFrame(func(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: tag}) })
	rg.appFrame(nil)
}

func (rg *rig) typeText(ed *widget.Editor, txt string) {
	rg.r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: ed.Len()}, Text: txt})
	rg.appFrame(nil)
}

func (rg *rig) pressKey(name key.Name, mods key.Modifiers) {
	rg.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rg.appFrame(nil)
	rg.appFrame(nil)
}

func countFrames(t *testing.T) *int {
	t.Helper()
	n := new(int)
	frameAsked = func() { *n++ }
	t.Cleanup(func() { frameAsked = nil })
	return n
}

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
		f.ed.SetText("https://3400.api.green-api.com/")
		rg.focus(f.ed)
		if !rg.focused(f.ed) {
			t.Fatalf("%s: the field did not take the keyboard", f.name)
		}
		f.ed.SetCaret(31, 31)
		rg.appFrame(nil)
		rg.pressKey(key.NameLeftArrow, key.ModShortcut)
		if s, _ := f.ed.Selection(); s != 27 {
			t.Errorf("%s: Ctrl+Left from the end put the caret at %d, want 27 (start of \"com/\")", f.name, s)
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

func TestP5AddressBarFollowsThePageAfterSubmit(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	rg.s.NewTab("https://example.com/start")
	tab := rg.s.activeTab()
	rg.appFrame(nil)
	rg.appFrame(nil)
	if got := rg.s.URL.Text(); got != "https://example.com/start" {
		t.Fatalf("address bar = %q", got)
	}
	rg.focus(&rg.s.URL)
	rg.typeText(&rg.s.URL, "example.org/next")
	rg.pressKey(key.NameReturn, 0)
	if tab.URL != "https://example.org/next" {
		t.Fatalf("Enter did not navigate: tab url %q, bar %q", tab.URL, rg.s.URL.Text())
	}
	rg.s.applyInfo(tab, browser.PageInfo{URL: "https://example.org/landing", Title: "Landing"})
	rg.appFrame(nil)
	rg.appFrame(nil)
	if got := rg.s.URL.Text(); got != "https://example.org/landing" {
		t.Errorf("address bar = %q after the page moved to https://example.org/landing: it keeps what was typed for as long as it holds the keyboard", got)
	}
	rg.focus(&rg.s.URL)
	if !rg.focused(&rg.s.URL) {
		t.Fatalf("the address bar did not take the keyboard")
	}
	rg.s.applyInfo(tab, browser.PageInfo{URL: "https://example.org/clicked-link", Title: "Link"})
	rg.appFrame(nil)
	rg.appFrame(nil)
	if got := rg.s.URL.Text(); got != "https://example.org/clicked-link" {
		t.Errorf("address bar = %q after a link was followed in the page: a bar that holds the keyboard with nothing typed into it must follow the page", got)
	}
}

func TestP5AddressBarKeepsAnEditInProgressAndEscRestores(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	rg.s.NewTab("https://example.com/start")
	tab := rg.s.activeTab()
	rg.appFrame(nil)
	rg.appFrame(nil)
	rg.focus(&rg.s.URL)
	rg.typeText(&rg.s.URL, "half typed")
	rg.s.applyInfo(tab, browser.PageInfo{URL: "https://example.com/redirected"})
	rg.appFrame(nil)
	rg.appFrame(nil)
	if got := rg.s.URL.Text(); got != "half typed" {
		t.Fatalf("an address being typed was replaced by the page: %q", got)
	}
	rg.pressKey(key.NameEscape, 0)
	if got := rg.s.URL.Text(); got != "https://example.com/redirected" {
		t.Errorf("Esc left %q in the address bar, want the address of the page", got)
	}
}

func TestP5ResultsReachTheSidebarInTheFrameTheyArrive(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	ran := false
	rg.s.post(func() { ran = true })
	gtx := rg.gtx(image.Pt(p5SideW, 700))
	rg.s.LayoutSidebar(gtx, rg.host)
	if !ran {
		t.Errorf("a result posted from a goroutine is applied only after the sidebar was drawn: the sidebar shows it one frame late, and no frame is due")
	}
}

func TestP5ResultsAreAppliedWhileTheSectionIsHidden(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	ran := 0
	for i := 0; i < 50; i++ {
		rg.s.post(func() { ran++ })
	}
	rg.s.EndFrame(false)
	if ran != 50 {
		t.Errorf("%d of 50 posted results applied on a frame that does not show the Explorer: they pile up until it is shown again", ran)
	}
}

func (rg *rig) rightClickTab(i int) {
	r := rg.s.stripRects[i]
	pos := f32.Pt(float32(p5SideW+4+(r.Min.X+r.Max.X)/2), float32((r.Min.Y+r.Max.Y)/2))
	rg.r.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: pos},
	)
	rg.appFrame(nil)
	rg.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	rg.appFrame(nil)
}

func p5Tabs(rg *rig, urls ...string) []*Tab {
	for _, u := range urls {
		rg.s.NewTab(u)
	}
	rg.appFrame(nil)
	rg.appFrame(nil)
	return append([]*Tab(nil), rg.s.Tabs...)
}

func TestP5TabMenuActsOnTheTabItWasOpenedFor(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	tabs := p5Tabs(rg, "https://a.example/", "https://b.example/", "https://c.example/", "https://d.example/")
	rg.rightClickTab(2)
	if !rg.s.ctxOpen {
		t.Fatalf("a right click on a tab did not open its menu")
	}
	rg.s.closeTab(0)
	rg.appFrame(nil)
	rg.s.CtxClose.Click()
	rg.appFrame(nil)
	if len(rg.s.Tabs) != 2 || rg.s.Tabs[0] != tabs[1] || rg.s.Tabs[1] != tabs[3] {
		var left []string
		for _, tb := range rg.s.Tabs {
			left = append(left, tb.URL)
		}
		t.Errorf("Close in the menu of c.example left %v, want b.example and d.example: another tab went away while the menu was open and the menu lost its tab", left)
	}
}

func TestP5TabMenuActionShowsInTheSameFrame(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	p5Tabs(rg, "https://a.example/", "https://b.example/", "https://c.example/")
	rg.rightClickTab(1)
	rg.s.CtxClose.Click()
	rg.appFrame(nil)
	if len(rg.s.Tabs) != 2 {
		t.Fatalf("tabs = %d", len(rg.s.Tabs))
	}
	if got := len(rg.s.stripRects); got != len(rg.s.Tabs) {
		t.Errorf("the strip drew %d tabs in the frame that closed one of 3: the closed tab stays on screen until something else causes a frame", got)
	}
}

func TestP5ChangesMadeAfterTheirWidgetsWereDrawnAskForAFrame(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	first := rg.s.SelectedID
	rg.s.addProfile()
	second := rg.s.SelectedID
	rg.s.newTabFor(first, "https://a.example/")
	rg.s.newTabFor(second, "https://b.example/")
	rg.s.NetOpen = true
	for i := 0; i < 40; i++ {
		rg.appFrame(nil)
	}
	asked := countFrames(t)

	rg.s.Tabs[0].TabBtn.Click()
	rg.appFrame(nil)
	if rg.s.SelectedID != first {
		t.Fatalf("clicking a tab did not select its profile")
	}
	if *asked == 0 {
		t.Errorf("a tab click changed the selected profile after the sidebar was drawn and asked for no frame: the sidebar keeps the old selection")
	}

	*asked = 0
	rg.s.NetHideBtn.Click()
	rg.appFrame(nil)
	if rg.s.NetOpen {
		t.Fatalf("the close button of the network panel did nothing")
	}
	if *asked == 0 {
		t.Errorf("closing the network panel asked for no frame: the panel was already drawn and stays on screen")
	}

	*asked = 0
	for len(rg.s.Tabs) > 0 {
		rg.s.closeTab(0)
	}
	rg.appFrame(nil)
	*asked = 0
	rg.s.EmptyNewBtn.Click()
	rg.appFrame(nil)
	if len(rg.s.Tabs) != 1 {
		t.Fatalf("the New tab button of the empty page opened %d tabs", len(rg.s.Tabs))
	}
	if *asked == 0 {
		t.Errorf("New tab on the empty page asked for no frame: the strip above it was drawn without the tab")
	}
}

func TestP5EnginesThatAreNotInstalledAreDisabledMenuEntries(t *testing.T) {
	for _, def := range theme.Registry {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			var s Section
			items := s.engineItems(browser.EngineChrome, func(k browser.EngineKind) bool { return k != browser.EngineFirefox })
			if len(items) != len(browser.AllEngines) {
				t.Fatalf("items = %d", len(items))
			}
			for i, it := range items {
				missing := browser.AllEngines[i] == browser.EngineFirefox
				if it.Disabled != missing {
					t.Errorf("%s: Disabled = %v, want %v: an engine that is not installed is drawn weak but still takes the pointer and the click", it.Label, it.Disabled, missing)
				}
				if it.LabelCol.A == 0 {
					continue
				}
				for name, bg := range map[string]color.NRGBA{"menu": theme.BgMenu, "hovered row": theme.BgHover} {
					if got := theme.ContrastRatio(it.LabelCol, bg); got < inkDisabled.min {
						t.Errorf("%s on the %s: contrast %.2f < %.1f", it.Label, name, got, inkDisabled.min)
					}
				}
			}
		})
	}
}

func TestP5ProfileChipOpensNoEmptyMenu(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	rg.s.deleteProfile(rg.s.SelectedID)
	rg.appFrame(nil)
	if len(rg.s.Profiles) != 0 {
		t.Fatalf("profiles = %d", len(rg.s.Profiles))
	}
	rg.s.ProfileBtn.Click()
	rg.appFrame(nil)
	if rg.s.MenuOpen() {
		t.Errorf("the profile chip opened a menu with no entries: an empty popup, and a backdrop that takes the next click")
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

func TestP5AnOlderSaveNeverOverwritesANewerOne(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	prof := rg.s.Profiles[0].Data
	older := browser.State{Profiles: []browser.Profile{prof}, Tabs: []browser.TabState{{ProfileID: prof.ID, URL: "https://old.example/"}}}
	newer := browser.State{Profiles: []browser.Profile{prof}, Tabs: []browser.TabState{{ProfileID: prof.ID, URL: "https://new.example/"}}}
	rg.s.writeState(newer, 8)
	rg.s.writeState(older, 7)
	got := browser.LoadState()
	if len(got.Tabs) != 1 || got.Tabs[0].URL != "https://new.example/" {
		t.Errorf("state on disk = %+v: a background save that finished late replaced the state saved after it", got.Tabs)
	}
}

func TestP5StateIsSavedWhileTheContentIsNotOnScreen(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	rg.s.flushSave(true)
	rg.s.Profiles[0].Data.Name = "Renamed"
	rg.s.markDirty()
	rg.s.dirtyAt = time.Now().Add(-2 * saveDebounce)
	gtx := rg.gtx(image.Pt(p5SideW, 700))
	rg.s.LayoutSidebar(gtx, rg.host)
	rg.s.EndFrame(false)
	rg.r.Frame(gtx.Ops)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if st := browser.LoadState(); len(st.Profiles) == 1 && st.Profiles[0].Name == "Renamed" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a profile renamed in the sidebar while the content area shows something else is not saved until the Explorer is shown again or the application exits")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestP5AnIdleExplorerAsksForNoFrames(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	rg.s.addProfile()
	p5Tabs(rg, "https://a.example/", "https://b.example/")
	rg.s.NetOpen = true
	rg.s.proxyOpen = true
	for i := 0; i < 60; i++ {
		rg.appFrame(nil)
	}
	asked := countFrames(t)
	for i := 0; i < 30; i++ {
		rg.appFrame(nil)
	}
	if *asked != 0 {
		t.Errorf("%d frames asked for over 30 frames with nothing happening: the section keeps the window redrawing", *asked)
	}
}

func TestP5NewTabCellIsInertWithoutAProfile(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	over := func() bool {
		pos := f32.Pt(float32(p5SideW+4+18), 18)
		rg.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(pos.X+400, pos.Y+300)})
		rg.appFrame(nil)
		rg.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos})
		rg.appFrame(nil)
		rg.appFrame(nil)
		return rg.s.AddTabBtn.Hovered()
	}
	if !over() {
		t.Fatalf("precondition: the pointer is not over the new tab cell")
	}
	rg.s.deleteProfile(rg.s.SelectedID)
	rg.appFrame(nil)
	if over() {
		t.Errorf("with no profile to open a tab in, the new tab cell still answers the pointer: it looks like a button and a click on it does nothing")
	}
}
