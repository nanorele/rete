package explorer

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/browser"
	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/netlog"
	"rete/internal/browser/profile"
	"rete/internal/ui/theme"
	"rete/pkg/forward"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
)

func TestLayoutUsesOnlyReadableColors(t *testing.T) {
	for _, def := range auditedThemes() {
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			var bad []string
			seen := map[string]bool{}
			total := 0
			inkAudit = func(role ink, fg, bg color.NRGBA) {
				total++
				if got := theme.ContrastRatio(fg, bg); got < role.min {
					msg := role.name + ": contrast " + strconv.FormatFloat(float64(got), 'f', 2, 32) + " < " + strconv.FormatFloat(float64(role.min), 'f', 1, 32) + " (fg " + nrgbaText(fg) + " on " + nrgbaText(bg) + ")"
					if !seen[msg] {
						seen[msg] = true
						bad = append(bad, msg)
					}
				}
			}
			defer func() { inkAudit = nil }()

			rg := newRig(t)
			rg.frame()
			first := rg.s.SelectedID
			rg.s.addProfile()
			second := rg.s.SelectedID
			rg.s.profile(second).Data.Proxy = forward.Proxy{Enabled: true, Scheme: forward.SchemeSOCKS5, Host: "proxy.example", Port: 1080}
			rg.s.profile(second).Data.Color = "#F5A623"
			rg.s.newTabFor(first, "https://example.com/")
			rg.s.newTabFor(second, "https://example.org/")
			rg.s.newTabFor(second, "")
			rg.s.Tabs[0].errText = "Chrome is not installed on this computer."
			rg.s.NetOpen = true
			rg.frame()

			for _, p := range []f32.Point{{X: 60, Y: 18}, {X: 170, Y: 18}, {X: 300, Y: 50}, {X: 20, Y: 50}} {
				rg.r.Queue(pointer.Event{Kind: pointer.Move, Position: p, Source: pointer.Mouse})
				rg.frame()
			}
			for i := range rg.s.Tabs {
				rg.s.setActive(i)
				rg.s.profileMenu = true
				rg.s.ctxOpen, rg.s.ctxIdx, rg.s.ctxPos = true, i, image.Pt(40, 20)
				rg.frame()
				rg.s.CloseMenus()
				rg.frame()
			}
			rg.s.proxyOpen = true
			rg.s.HostEd.SetText("another.example")
			rg.frame()
			rg.s.proxyNote, rg.s.proxyNoteErr = "Enter the proxy host and port.", true
			rg.frame()
			rg.s.check = proxyCheck{text: "Proxy works: tunnel opened in 120ms."}
			rg.frame()
			rg.s.check = proxyCheck{text: "Proxy check failed.", failed: true}
			rg.frame()
			for _, v := range []struct {
				engine engine.Kind
				open   bool
			}{{engine.Firefox, false}, {engine.Chrome, true}} {
				p := rg.s.profile(second)
				p.Data.Engine, p.Data.Open = v.engine, v.open
				for _, unfolded := range []bool{false, true} {
					rg.s.proxyOpen = unfolded
					for row := 0; row < 52; row += 3 {
						rg.s.FormList.Position = layout.Position{First: row}
						rg.frame()
					}
				}
				rg.s.FormList.Position = layout.Position{}
				rg.s.engineMenu = true
				rg.frame()
				rg.s.CloseMenus()
			}
			for len(rg.s.Tabs) > 0 {
				rg.s.closeTab(0)
			}
			rg.frame()
			rg.s.deleteProfile(first)
			rg.s.deleteProfile(second)
			rg.frame()

			if total < 300 {
				t.Errorf("only %d colours were audited: the layout is not going through the contrast layer", total)
			}
			for _, msg := range bad {
				t.Error(msg)
			}
		})
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("RETE_LIVE_BROWSER") == "" {
		startBrowser = func(context.Context, profile.Profile, *netlog.Log, browser.Events, embed.Host, browser.Options) (*browser.Session, error) {
			return nil, errors.New("browsers are not started by unit tests")
		}
	}
	os.Exit(m.Run())
}

const p5SideW = 260

func countFrames(t *testing.T) *int {
	t.Helper()
	n := new(int)
	frameAsked = func() { *n++ }
	t.Cleanup(func() { frameAsked = nil })
	return n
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

func TestP5AnOlderSaveNeverOverwritesANewerOne(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	prof := rg.s.Profiles[0].Data
	older := profile.State{Profiles: []profile.Profile{prof}, Tabs: []profile.TabState{{ProfileID: prof.ID, URL: "https://old.example/"}}}
	newer := profile.State{Profiles: []profile.Profile{prof}, Tabs: []profile.TabState{{ProfileID: prof.ID, URL: "https://new.example/"}}}
	rg.s.writeState(newer, 8)
	rg.s.writeState(older, 7)
	got := profile.LoadState()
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
		if st := profile.LoadState(); len(st.Profiles) == 1 && st.Profiles[0].Name == "Renamed" {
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
		pos := f32.Pt(float32(p5SideW+rg.s.stripX+18), 18)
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

type p5Opened struct {
	url   string
	typed bool
}

type p5Opener struct {
	mu    sync.Mutex
	calls []p5Opened
}

func (o *p5Opener) last(t *testing.T, rg *rig, url string) p5Opened {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		rg.appFrame(nil)
		o.mu.Lock()
		for i := len(o.calls) - 1; i >= 0; i-- {
			if o.calls[i].url == url {
				c := o.calls[i]
				o.mu.Unlock()
				return c
			}
		}
		n := len(o.calls)
		o.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("no page was opened at %s (%d pages opened)", url, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func p5TrustRig(t *testing.T) (*rig, *p5Opener) {
	t.Helper()
	rg := newRig(t)
	rg.host.Native.Handle = 1
	rg.host.Native.Run = func(f func()) { f() }
	o := &p5Opener{}
	prev := openTabPage
	openTabPage = func(_ *Section, _ *runtime, _ profile.Profile, _ embed.Host, _ int64, target string, typed bool) (*browser.Session, *browser.Page, error) {
		o.mu.Lock()
		o.calls = append(o.calls, p5Opened{target, typed})
		o.mu.Unlock()
		return nil, nil, errors.New("no browser in unit tests")
	}
	t.Cleanup(func() { openTabPage = prev })
	rg.appFrame(nil)
	if _, ok := engine.Find(rg.s.Profiles[0].Data.Engine); !ok {
		t.Skip("no supported browser is installed: a tab stops at that before it asks for a page")
	}
	return rg, o
}

func TestP5OnlyAnAddressThePersonTypedIsOpenedAsTheirs(t *testing.T) {
	rg, o := p5TrustRig(t)

	rg.focus(&rg.s.URL)
	rg.typeText(&rg.s.URL, "http://192.168.1.1/")
	rg.pressKey(key.NameReturn, 0)
	tab := rg.s.activeTab()
	if tab == nil || tab.URL != "http://192.168.1.1/" {
		t.Fatalf("tab = %+v", tab)
	}
	if c := o.last(t, rg, "http://192.168.1.1/"); !c.typed {
		t.Errorf("an address typed into the address bar was opened as one a page chose: a local address the person asked for would be blocked")
	}

	rg.s.applyInfo(tab, browser.PageInfo{URL: "http://192.168.1.1/"})
	rg.s.restartProfile(tab.ProfileID, nil)
	if c := o.last(t, rg, "http://192.168.1.1/"); !c.typed {
		t.Errorf("the typed address stopped being the person's own when its browser was restarted")
	}

	rg.s.applyInfo(tab, browser.PageInfo{URL: "http://10.0.0.5/admin"})
	rg.s.restartProfile(tab.ProfileID, nil)
	tab.errText, tab.retries, tab.retryAt = "", 0, time.Time{}
	if c := o.last(t, rg, "http://10.0.0.5/admin"); c.typed {
		t.Errorf("an address the page moved itself to was reopened as if the person had typed it: an isolated profile would let it reach the local network")
	}
}

func TestP5TypedAddressSurvivesTheBrowserSpellingItOut(t *testing.T) {
	rg, o := p5TrustRig(t)
	rg.focus(&rg.s.URL)
	rg.typeText(&rg.s.URL, "192.168.1.1")
	rg.pressKey(key.NameReturn, 0)
	tab := rg.s.activeTab()
	if tab == nil || tab.URL != "http://192.168.1.1" {
		t.Fatalf("tab = %+v", tab)
	}
	o.last(t, rg, "http://192.168.1.1")
	rg.s.applyInfo(tab, browser.PageInfo{URL: "http://192.168.1.1/"})
	rg.s.restartProfile(tab.ProfileID, nil)
	tab.errText, tab.retries, tab.retryAt = "", 0, time.Time{}
	if c := o.last(t, rg, "http://192.168.1.1/"); !c.typed {
		t.Errorf("the browser reporting the typed address with its trailing slash made it a page's own choice")
	}
}

func TestP5RestoredDuplicatedAndBrowserOpenedTabsAreNotThePersonsOwn(t *testing.T) {
	rg, o := p5TrustRig(t)
	prof := rg.s.Profiles[0].Data

	rg.s.Tabs = append(rg.s.Tabs, &Tab{ProfileID: prof.ID, URL: "http://10.255.0.10/restored"})
	rg.s.setActive(len(rg.s.Tabs) - 1)
	rg.s.flushSave(true)
	again := &Section{}
	t.Cleanup(again.Close)
	again.ensure(rg.host)
	if len(again.Tabs) != 1 || again.Tabs[0].URL != "http://10.255.0.10/restored" {
		t.Fatalf("restored tabs = %+v", again.Tabs)
	}
	rg.s = again
	if c := o.last(t, rg, "http://10.255.0.10/restored"); c.typed {
		t.Errorf("a tab restored from the saved state was opened as an address the person typed")
	}

	rg.rightClickTab(0)
	if !rg.s.ctxOpen {
		t.Fatalf("the tab menu did not open")
	}
	rg.s.CtxDup.Click()
	rg.appFrame(nil)
	if len(rg.s.Tabs) != 2 || rg.s.Active != 1 {
		t.Fatalf("Duplicate left %d tabs, active %d", len(rg.s.Tabs), rg.s.Active)
	}
	rg.s.Tabs[1].URL = "http://10.255.0.10/duplicate"
	if c := o.last(t, rg, "http://10.255.0.10/duplicate"); c.typed {
		t.Errorf("a duplicated tab was opened as an address the person typed")
	}

	rt := rg.s.runtime(prof.ID)
	rt.mu.Lock()
	rt.sess = new(browser.Session)
	rt.mu.Unlock()
	page := &browser.Page{ID: "popup"}
	rg.s.onPageOpened(rt, page)
	popup := rg.s.tabByPage(page)
	if popup == nil {
		t.Fatalf("a tab the browser opened did not appear")
	}
	rg.s.applyInfo(popup, browser.PageInfo{URL: "http://10.255.0.10/popup"})
	rt.mu.Lock()
	rt.sess = nil
	rt.mu.Unlock()
	rg.s.unbind(popup)
	if c := o.last(t, rg, "http://10.255.0.10/popup"); c.typed {
		t.Errorf("a tab the browser opened by itself was reopened as an address the person typed")
	}
}

func TestP5ATypedAddressStaysThePersonsOwnAcrossARestart(t *testing.T) {
	rg, o := p5TrustRig(t)
	prof := rg.s.Profiles[0].Data

	rg.s.Tabs = append(rg.s.Tabs,
		&Tab{ProfileID: prof.ID, URL: "http://10.255.0.20/typed", typed: true},
		&Tab{ProfileID: prof.ID, URL: "http://10.255.0.21/page"},
	)
	rg.s.setActive(0)
	rg.s.flushSave(true)
	again := &Section{}
	t.Cleanup(again.Close)
	again.ensure(rg.host)
	if len(again.Tabs) != 2 {
		t.Fatalf("restored tabs = %+v", again.Tabs)
	}
	rg.s = again
	rg.s.setActive(0)
	if c := o.last(t, rg, "http://10.255.0.20/typed"); !c.typed {
		t.Errorf("an address the person typed came back from the saved state as a page's own choice: it would show the blocked page after every restart")
	}
	rg.s.setActive(1)
	if c := o.last(t, rg, "http://10.255.0.21/page"); c.typed {
		t.Errorf("an address a page chose came back from the saved state as typed by the person")
	}
}

func TestWindowTabsShareTheStrip(t *testing.T) {
	rg := newRig(t)
	rg.appFrame(nil)
	tabs := p5Tabs(rg, "https://a.example/", "https://b.example/")
	rg.s.applyTabs(tabs[1], []browser.WindowTab{{Title: "One"}, {Title: "Two", Active: true}, {Title: ""}})
	rg.appFrame(nil)

	if got := len(rg.s.cells); got != 4 {
		t.Fatalf("cells = %d, want 4: one for the plain tab and one for each of the 3 browser tabs", got)
	}
	var span int
	for _, c := range rg.s.cells {
		if c.tab == 1 {
			span += c.r.Dx()
		}
	}
	if got := rg.s.stripRects[1].Dx(); got != span {
		t.Errorf("the strip rect of the browser tab is %dpx wide, its cells %dpx", got, span)
	}
	if got := rg.s.cellLabel(rg.s.cells[3]); got != "New tab" {
		t.Errorf("an untitled browser tab is labelled %q", got)
	}

	rg.rightClickTab(1)
	if !rg.s.ctxOpen || rg.s.ctxIdx != 1 {
		t.Fatalf("a right click on the browser tabs opened the menu for tab %d (open %v), want 1", rg.s.ctxIdx, rg.s.ctxOpen)
	}
	rg.s.ctxOpen = false

	if tb, sub := rg.s.cellAt(rg.s.cells[2].r.Min); tb != 1 || sub != 1 {
		t.Errorf("cellAt the second browser tab = (%d, %d), want (1, 1)", tb, sub)
	}

	rg.s.closeWindowTab(1, 0)
	rg.appFrame(nil)
	if len(rg.s.Tabs) != 1 || rg.s.Tabs[0] != tabs[0] {
		t.Errorf("closing a browser tab of a tab with no browser left %d tabs: the tab itself has to go", len(rg.s.Tabs))
	}
	if got := len(rg.s.cells); got != 1 {
		t.Errorf("cells = %d after the browser tabs went away", got)
	}
}

func nrgbaText(c color.NRGBA) string {
	return "{" + strconv.Itoa(int(c.R)) + " " + strconv.Itoa(int(c.G)) + " " + strconv.Itoa(int(c.B)) + " " + strconv.Itoa(int(c.A)) + "}"
}

type fakeBrowsers struct {
	mu      sync.Mutex
	stopFor time.Duration
	stops   map[*browser.Session]int
	dead    map[*browser.Session]bool
	proxies map[*browser.Session][]forward.Proxy
	schemes map[*browser.Session][]browser.ColorScheme
	navs    []string
}

func fakeSessions(t *testing.T) *fakeBrowsers {
	t.Helper()
	f := &fakeBrowsers{
		stops:   map[*browser.Session]int{},
		dead:    map[*browser.Session]bool{},
		proxies: map[*browser.Session][]forward.Proxy{},
		schemes: map[*browser.Session][]browser.ColorScheme{},
	}
	start, open := startBrowser, openTabPage
	stop, live, proxy, scheme, nav := stopBrowser, browserAlive, setBrowserProxy, setBrowserScheme, navigatePage
	t.Cleanup(func() {
		startBrowser, openTabPage = start, open
		stopBrowser, browserAlive, setBrowserProxy, setBrowserScheme, navigatePage = stop, live, proxy, scheme, nav
	})
	wait := &f.stopFor
	stopBrowser = func(sess *browser.Session) {
		time.Sleep(*wait)
		f.mu.Lock()
		f.stops[sess]++
		f.dead[sess] = true
		f.mu.Unlock()
	}
	browserAlive = func(sess *browser.Session) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return !f.dead[sess]
	}
	setBrowserProxy = func(sess *browser.Session, px forward.Proxy) {
		f.mu.Lock()
		f.proxies[sess] = append(f.proxies[sess], px)
		f.mu.Unlock()
	}
	setBrowserScheme = func(sess *browser.Session, c browser.ColorScheme) {
		f.mu.Lock()
		f.schemes[sess] = append(f.schemes[sess], c)
		f.mu.Unlock()
	}
	navigatePage = func(_ *browser.Session, _ *browser.Page, target string) error {
		f.mu.Lock()
		f.navs = append(f.navs, target)
		f.mu.Unlock()
		return nil
	}
	return f
}

func (f *fakeBrowsers) kill(sess *browser.Session) {
	f.mu.Lock()
	f.dead[sess] = true
	f.mu.Unlock()
}

func (f *fakeBrowsers) stopped(sess *browser.Session) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stops[sess]
}

func (f *fakeBrowsers) lastProxy(sess *browser.Session) (forward.Proxy, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.proxies[sess]
	if len(list) == 0 {
		return forward.Proxy{}, false
	}
	return list[len(list)-1], true
}

func (f *fakeBrowsers) lastScheme(sess *browser.Session) (browser.ColorScheme, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.schemes[sess]
	if len(list) == 0 {
		return 0, false
	}
	return list[len(list)-1], true
}

func (f *fakeBrowsers) navigated() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.navs...)
}

func hostedRig(t *testing.T) *rig {
	t.Helper()
	rg := newRig(t)
	rg.host.Native.Handle = 1
	rg.host.Native.Run = func(f func()) { f() }
	rg.appFrame(nil)
	if _, ok := engine.Find(rg.s.Profiles[0].Data.Engine); !ok {
		t.Skip("no supported browser is installed: a tab stops at that before it asks for a page")
	}
	return rg
}

func settles(cond func() bool) bool {
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
	return true
}

func holdSession(rt *runtime, sess *browser.Session) {
	rt.mu.Lock()
	rt.sess = sess
	rt.mu.Unlock()
}

func TestCloseWaitsForAStopInProgressAndItsCleanup(t *testing.T) {
	fake := fakeSessions(t)
	fake.stopFor = 150 * time.Millisecond
	rg := newRig(t)
	rg.frame()
	first := rg.s.SelectedID
	rg.s.addProfile()
	second := rg.s.SelectedID
	rg.s.addProfile()
	third := rg.s.SelectedID

	var cleared, late atomic.Bool
	holdSession(rg.s.runtime(first), new(browser.Session))
	rg.s.restartProfile(first, func() { cleared.Store(true) })

	dir := profile.DirOf(second)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	holdSession(rg.s.runtime(second), new(browser.Session))
	rg.s.deleteProfile(second)

	if rg.s.runtimes[third] != nil {
		t.Fatalf("precondition: the third profile already has a runtime")
	}
	rg.s.restartProfile(third, func() {
		time.Sleep(150 * time.Millisecond)
		late.Store(true)
	})

	rg.s.Close()
	_, statErr := os.Stat(dir)
	gotCleared, gotLate, gotRemoved := cleared.Load(), late.Load(), os.IsNotExist(statErr)
	settles(func() bool {
		_, err := os.Stat(dir)
		return cleared.Load() && late.Load() && os.IsNotExist(err)
	})
	if !gotCleared {
		t.Errorf("Close returned while a browser was still being stopped: the data that was to be cleared after it stays on disk when the process exits")
	}
	if !gotRemoved {
		t.Errorf("Close returned before the data of a deleted profile was removed: the profile is gone from the saved state and its folder is orphaned")
	}
	if !gotLate {
		t.Errorf("Close returned while the cleanup of a profile without a running browser was still going")
	}
}

func TestCloseStopsABrowserThatIsStillStarting(t *testing.T) {
	fake := fakeSessions(t)
	sess := new(browser.Session)
	started, release := make(chan struct{}), make(chan struct{})
	startBrowser = func(context.Context, profile.Profile, *netlog.Log, browser.Events, embed.Host, browser.Options) (*browser.Session, error) {
		close(started)
		<-release
		return sess, nil
	}
	rg := newRig(t)
	rg.frame()
	prof := rg.s.selected().Data
	rt := rg.s.runtime(prof.ID)
	result := make(chan error, 1)
	go func() {
		_, err := rg.s.startSession(rt, prof, embed.Host{}, rt.epoch.Load(), "", false)
		result <- err
	}()
	<-started
	closed := make(chan struct{})
	go func() {
		rg.s.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Errorf("Close returned while a browser was still starting: the process exits and the browser is cut off in the middle of its start")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatalf("Close did not return after the browser had started")
	}
	if err := <-result; !errors.Is(err, errSuperseded) {
		t.Errorf("the start that Close interrupted returned %v, want it superseded", err)
	}
	if n := fake.stopped(sess); n != 1 {
		t.Errorf("the browser that finished starting during Close was stopped %d times, want 1", n)
	}
	if rt.session() != nil {
		t.Errorf("a session is still registered after Close")
	}
}

func TestCloseGivesUpOnAHungBrowserButStillRunsTheCleanup(t *testing.T) {
	fakeSessions(t)
	hang := make(chan struct{})
	stopBrowser = func(*browser.Session) { <-hang }
	limit := closeTimeout
	closeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { closeTimeout = limit })
	rg := newRig(t)
	rg.frame()
	id := rg.s.SelectedID
	holdSession(rg.s.runtime(id), new(browser.Session))
	var cleared atomic.Bool
	rg.s.restartProfile(id, func() { cleared.Store(true) })
	began := time.Now()
	rg.s.Close()
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("Close waited %v for a browser that does not stop, the limit was %v", took, closeTimeout)
	}
	if !cleared.Load() {
		t.Errorf("Close gave up on a browser that does not stop and left the data that was to be cleared")
	}
	close(hang)
}

func TestATabIsNotBoundToASessionThatEndedMeanwhile(t *testing.T) {
	fake := fakeSessions(t)
	sess := new(browser.Session)
	page := &browser.Page{ID: "page"}
	var calls atomic.Int32
	openTabPage = func(s *Section, rt *runtime, _ profile.Profile, _ embed.Host, _ int64, _ string, _ bool) (*browser.Session, *browser.Page, error) {
		if calls.Add(1) > 1 {
			return nil, nil, errors.New("the browser is gone")
		}
		fake.kill(sess)
		s.post(func() { s.onPageClosed(page) })
		s.post(func() { s.onExited(rt, errors.New("exited")) })
		return sess, page, nil
	}
	rg := hostedRig(t)
	rg.s.NewTab("https://example.com/")
	tab := rg.s.activeTab()
	rg.appFrame(nil)
	if !settles(func() bool {
		rg.s.drain()
		return calls.Load() > 0 && !tab.opening
	}) {
		t.Fatalf("the tab never got the result of its attempt")
	}
	if tab.page != nil {
		t.Fatalf("the tab was bound to a page of a browser that had already exited: no event will ever free it, it stays blank for good")
	}
	if tab.errText == "" {
		t.Errorf("a tab whose browser exited before the page reached it shows no error")
	}
}

func TestRestoredActiveTabSurvivesDroppedDuplicates(t *testing.T) {
	plain := profile.New("Plain", 0)
	plain.Engine, plain.Plain = engine.Firefox, true
	other := profile.New("Other", 1)
	tabs := []profile.TabState{
		{ProfileID: plain.ID, URL: "https://a.example.test/"},
		{ProfileID: plain.ID, URL: "https://b.example.test/"},
		{ProfileID: other.ID, URL: "https://c.example.test/"},
		{ProfileID: other.ID, URL: "https://d.example.test/"},
	}
	for _, c := range []struct {
		active int
		want   string
	}{
		{2, "https://c.example.test/"},
		{3, "https://d.example.test/"},
		{1, "https://a.example.test/"},
		{0, "https://a.example.test/"},
	} {
		rg := newRig(t)
		if err := profile.SaveState(profile.State{Profiles: []profile.Profile{plain, other}, Tabs: tabs, ActiveTab: c.active, SelectedID: other.ID}); err != nil {
			t.Fatal(err)
		}
		rg.s.ensure(rg.host)
		if len(rg.s.Tabs) != 3 {
			t.Fatalf("restored %d tabs, want 3: the second tab of a profile without automation is dropped", len(rg.s.Tabs))
		}
		if got := rg.s.activeTab().URL; got != c.want {
			t.Errorf("saved active tab %d (%s) came back as %s", c.active, tabs[c.active].URL, got)
		}
	}
}

func TestStaleWindowTabIndexDoesNotCloseTheWholeTab(t *testing.T) {
	fakeSessions(t)
	rg := newRig(t)
	rg.appFrame(nil)
	tabs := p5Tabs(rg, "https://a.example/", "https://b.example/")
	tabs[1].sess, tabs[1].page = new(browser.Session), &browser.Page{ID: "window"}
	rg.s.applyTabs(tabs[1], []browser.WindowTab{{Title: "One"}, {Title: "Two", Active: true}, {Title: "Three"}})
	rg.s.closeWindowTab(1, 3)
	rg.s.closeWindowTab(1, -1)
	if len(rg.s.Tabs) != 2 || len(tabs[1].wins) != 3 {
		t.Fatalf("an index past the tabs of a browser window closed something: %d tabs left, %d window tabs", len(rg.s.Tabs), len(tabs[1].wins))
	}
	rg.s.closeWindowTab(1, 2)
	if len(rg.s.Tabs) != 2 || len(tabs[1].wins) != 2 {
		t.Fatalf("closing one tab of a browser window left %d tabs and %d window tabs", len(rg.s.Tabs), len(tabs[1].wins))
	}
	rg.s.applyTabs(tabs[1], []browser.WindowTab{{Title: "One", Active: true}})
	rg.s.closeWindowTab(1, 0)
	if len(rg.s.Tabs) != 1 || rg.s.Tabs[0] != tabs[0] {
		t.Errorf("closing the only tab of a browser window left %d tabs: the window itself has to go", len(rg.s.Tabs))
	}
}

func TestStopBrowsersStopsEverySessionBeforeItReturnsAndKeepsTheSectionUsable(t *testing.T) {
	fake := fakeSessions(t)
	fake.stopFor = 60 * time.Millisecond
	rg := newRig(t)
	rg.frame()
	first := rg.s.SelectedID
	rg.s.addProfile()
	second := rg.s.SelectedID
	rg.s.newTabFor(first, "https://example.com/")
	rg.s.newTabFor(second, "https://example.org/")

	sessA, sessB := new(browser.Session), new(browser.Session)
	holdSession(rg.s.runtime(first), sessA)
	holdSession(rg.s.runtime(second), sessB)
	for _, tb := range rg.s.Tabs {
		tb.sess = sessA
		if tb.ProfileID == second {
			tb.sess = sessB
		}
		tb.page = new(browser.Page)
	}

	rg.s.StopBrowsers()

	if fake.stopped(sessA) != 1 || fake.stopped(sessB) != 1 {
		t.Fatalf("StopBrowsers returned with browsers still running: stops = %d and %d, want 1 and 1", fake.stopped(sessA), fake.stopped(sessB))
	}
	for i, tb := range rg.s.Tabs {
		if tb.page != nil || tb.sess != nil || tb.errText != "" {
			t.Errorf("tab %d stays bound to a stopped browser or shows an error: page=%v err=%q", i, tb.page != nil, tb.errText)
		}
	}
	if len(rg.s.Tabs) != 2 {
		t.Errorf("StopBrowsers dropped tabs: %d left", len(rg.s.Tabs))
	}
	if rg.s.runtime(first).session() != nil || rg.s.runtime(second).session() != nil {
		t.Error("a runtime still holds its stopped session")
	}

	next := new(browser.Session)
	startBrowser = func(context.Context, profile.Profile, *netlog.Log, browser.Events, embed.Host, browser.Options) (*browser.Session, error) {
		return next, nil
	}
	rt := rg.s.runtime(first)
	sess, err := rg.s.startSession(rt, rg.s.profile(first).Data, embed.Host{}, rt.epoch.Load(), "", false)
	if err != nil || sess != next {
		t.Errorf("a browser cannot be started again after StopBrowsers: sess=%v err=%v", sess == next, err)
	}

	rg.s.StopBrowsers()
	if fake.stopped(next) != 1 {
		t.Errorf("a second StopBrowsers left the restarted browser running")
	}
	if fake.stopped(sessA) != 1 || fake.stopped(sessB) != 1 {
		t.Errorf("an already stopped browser was stopped again: %d and %d", fake.stopped(sessA), fake.stopped(sessB))
	}
}

func TestStopBrowsersBeforeTheSectionIsLoadedDoesNothing(t *testing.T) {
	s := &Section{}
	s.StopBrowsers()
	if s.loaded || len(s.runtimes) != 0 {
		t.Error("StopBrowsers must not load or populate an unused section")
	}
}
