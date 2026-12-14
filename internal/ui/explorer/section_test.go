package explorer

import (
	"errors"
	"image"
	"io"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/browser"
	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/profile"
	"rete/internal/persist"
	"rete/internal/ui/theme"
	"rete/pkg/forward"
	"rete/pkg/urlbar"

	xexplorer "github.com/nanorele/gio-x/explorer"
	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type rig struct {
	t    *testing.T
	s    *Section
	host *Host
	r    input.Router
	now  time.Time
	asks []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	th := material.NewTheme()
	th.Palette.Fg, th.Palette.Bg = theme.Fg, theme.Bg
	th.Palette.ContrastBg, th.Palette.ContrastFg = theme.Accent, theme.AccentFg
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	rg := &rig{t: t, s: &Section{}, now: time.Unix(1700000000, 0)}
	rg.host = &Host{
		Theme:  th,
		Window: new(app.Window),
		Origin: image.Pt(281, 30),
		Confirm: func(title, _ string, do func()) {
			rg.asks = append(rg.asks, title)
			do()
		},
	}
	t.Cleanup(rg.s.Close)
	return rg
}

func (rg *rig) gtx(sz image.Point) layout.Context {
	rg.now = rg.now.Add(16 * time.Millisecond)
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Source:      rg.r.Source(),
		Now:         rg.now,
	}
}

func (rg *rig) frame() {
	gtx := rg.gtx(image.Pt(1000, 700))
	rg.s.Layout(gtx, rg.host)
	side := gtx
	side.Constraints = layout.Exact(image.Pt(260, 700))
	rg.s.LayoutSidebar(side, rg.host)
	rg.s.EndFrame(rg.s.MenuOpen())
	rg.r.Frame(gtx.Ops)
}

func TestFirstRunHasADefaultProfileAndNoTabs(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	if len(rg.s.Profiles) != 1 || rg.s.Profiles[0].Data.Name != "Default" || rg.s.Profiles[0].Data.ID == "" {
		t.Fatalf("profiles = %+v", rg.s.Profiles)
	}
	if rg.s.SelectedID != rg.s.Profiles[0].Data.ID || len(rg.s.Tabs) != 0 || rg.s.activeTab() != nil {
		t.Fatalf("selected %q, tabs %d", rg.s.SelectedID, len(rg.s.Tabs))
	}
	if rg.s.MenuOpen() {
		t.Fatalf("a menu is open on first run")
	}
}

func TestTabsFollowTheirProfileAndSurviveARestart(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	first := rg.s.SelectedID
	rg.s.addProfile()
	second := rg.s.SelectedID
	if second == first || len(rg.s.Profiles) != 2 || rg.s.Profiles[1].Data.Name != "Profile 2" {
		t.Fatalf("profiles = %+v", rg.s.Profiles)
	}
	if rg.s.Profiles[1].Data.Color == rg.s.Profiles[0].Data.Color {
		t.Errorf("a new profile reused the color of the first one")
	}

	rg.s.NewTab("https://b.example/")
	rg.s.newTabFor(first, "https://a.example/")
	rg.s.NewTab("")
	if len(rg.s.Tabs) != 3 || rg.s.Active != 2 {
		t.Fatalf("tabs = %d, active = %d", len(rg.s.Tabs), rg.s.Active)
	}
	if rg.s.Tabs[0].ProfileID != second || rg.s.Tabs[1].ProfileID != first || rg.s.Tabs[2].ProfileID != first {
		t.Fatalf("a tab opened in the wrong profile: %q %q %q", rg.s.Tabs[0].ProfileID, rg.s.Tabs[1].ProfileID, rg.s.Tabs[2].ProfileID)
	}
	if rg.s.SelectedID != first {
		t.Fatalf("selection did not follow the active tab")
	}
	rg.s.setActive(0)
	if rg.s.SelectedID != second {
		t.Fatalf("activating a tab did not select its profile")
	}
	rg.s.NetOpen = true
	rg.frame()
	rg.s.Close()

	again := &Section{}
	t.Cleanup(again.Close)
	again.ensure(rg.host)
	if len(again.Profiles) != 2 || len(again.Tabs) != 3 || again.Active != 0 || again.SelectedID != second || !again.NetOpen {
		t.Fatalf("restored: profiles %d tabs %d active %d selected %q net %v", len(again.Profiles), len(again.Tabs), again.Active, again.SelectedID, again.NetOpen)
	}
	if again.Tabs[0].URL != "https://b.example/" || again.Tabs[2].URL != urlbar.Blank {
		t.Fatalf("restored tabs = %+v", again.Tabs)
	}
}

func TestCloseTabKeepsASensibleActiveTab(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	for _, u := range []string{"https://a.example/", "https://b.example/", "https://c.example/", "https://d.example/"} {
		rg.s.NewTab(u)
	}
	tabs := append([]*Tab(nil), rg.s.Tabs...)
	rg.s.setActive(2)

	rg.s.closeTab(0)
	if rg.s.activeTab() != tabs[2] {
		t.Fatalf("active tab changed when an earlier tab closed")
	}
	rg.s.closeTab(rg.s.Active)
	if got := rg.s.activeTab(); got != tabs[1] && got != tabs[3] {
		t.Fatalf("active after closing the active tab = %+v", got)
	}
	rg.s.setActive(len(rg.s.Tabs) - 1)
	rg.s.closeTab(rg.s.Active)
	if rg.s.activeTab() != tabs[1] || len(rg.s.Tabs) != 1 {
		t.Fatalf("active after closing the last tab = %+v", rg.s.activeTab())
	}
	rg.s.CloseActiveTab()
	rg.s.CloseActiveTab()
	rg.s.closeTab(5)
	if len(rg.s.Tabs) != 0 || rg.s.activeTab() != nil {
		t.Fatalf("tabs left: %d", len(rg.s.Tabs))
	}
	if !tabs[0].closed || !tabs[3].closed {
		t.Errorf("closed tabs are not marked closed: late results could revive them")
	}
	rg.frame()
}

func TestSwitchingATabToAnotherProfile(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	first := rg.s.SelectedID
	rg.s.addProfile()
	second := rg.s.SelectedID
	rg.s.newTabFor(first, "https://example.com/account")
	tab := rg.s.activeTab()
	gen := tab.gen

	rg.s.switchProfile(tab, second)
	if tab.ProfileID != second || rg.s.SelectedID != second || tab.URL != "https://example.com/account" {
		t.Fatalf("tab = %+v", tab)
	}
	if tab.gen == gen {
		t.Errorf("the tab kept its page generation: a page still opening in the old profile would be bound to it")
	}
	rg.s.switchProfile(tab, "no-such-profile")
	if tab.ProfileID != second {
		t.Fatalf("a tab was moved to a profile that does not exist")
	}
	rg.s.switchProfile(nil, first)
	if rg.s.SelectedID != first {
		t.Fatalf("picking a profile with no tab open did not select it")
	}
}

func TestDeleteProfileRemovesItsTabsAndData(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	first := rg.s.SelectedID
	rg.s.addProfile()
	second := rg.s.SelectedID
	rg.s.newTabFor(first, "https://a.example/")
	rg.s.newTabFor(second, "https://b.example/")
	rg.s.newTabFor(second, "https://c.example/")

	dir := profile.DirOf(second)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rg.s.runtime(second)
	rg.s.deleteProfile(second)
	if len(rg.s.Profiles) != 1 || rg.s.profile(second) != nil || rg.s.SelectedID != first {
		t.Fatalf("profiles = %d, selected = %q", len(rg.s.Profiles), rg.s.SelectedID)
	}
	if len(rg.s.Tabs) != 1 || rg.s.Tabs[0].ProfileID != first || rg.s.activeTab() != rg.s.Tabs[0] {
		t.Fatalf("tabs = %+v", rg.s.Tabs)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the data of a deleted profile is still on disk")
		}
		time.Sleep(10 * time.Millisecond)
	}
	rg.frame()

	rg.s.deleteProfile(first)
	rg.frame()
	if len(rg.s.Profiles) != 0 || len(rg.s.Tabs) != 0 || rg.s.SelectedID != "" {
		t.Fatalf("state after deleting every profile: %d profiles, %d tabs", len(rg.s.Profiles), len(rg.s.Tabs))
	}
	rg.s.NewTab("https://example.com/")
	if len(rg.s.Tabs) != 0 {
		t.Fatalf("a tab was opened without a profile")
	}
	rg.frame()
}

func TestTabsOfAMissingEngineExplainThemselves(t *testing.T) {
	rg := newRig(t)
	rg.host.Native.Handle = 1
	rg.host.Native.Run = func(f func()) { f() }
	rg.frame()
	rg.s.Profiles[0].Data.Engine = "netscape"
	rg.s.NewTab("https://example.com/")
	rg.frame()
	tab := rg.s.activeTab()
	if tab.opening || tab.page != nil || !strings.Contains(tab.errText, "not installed") {
		t.Fatalf("tab = opening %v, err %q", tab.opening, tab.errText)
	}
	rg.s.deleteProfile(tab.ProfileID)
	orphan := &Tab{ProfileID: "gone", URL: "https://example.com/"}
	rg.s.openTab(orphan)
	if !strings.Contains(orphan.errText, "deleted") {
		t.Fatalf("orphan tab error = %q", orphan.errText)
	}
}

func TestPageInfoUpdatesTheTab(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	rg.s.NewTab("https://example.com/start")
	tab := rg.s.activeTab()
	rg.s.applyInfo(tab, browser.PageInfo{URL: "https://example.com/next", Title: "Next", Loading: true})
	if tab.URL != "https://example.com/next" || tab.Title != "Next" || !tab.info.Loading || tab.label() != "Next" {
		t.Fatalf("tab = %+v", tab)
	}
	rg.s.applyInfo(tab, browser.PageInfo{URL: urlbar.Blank, Title: "about:blank"})
	if tab.URL != "https://example.com/next" || tab.Title != "" {
		t.Fatalf("blank page overwrote the tab: url %q title %q", tab.URL, tab.Title)
	}
	if tab.label() != "example.com" {
		t.Fatalf("label = %q", tab.label())
	}
	if l := (&Tab{URL: urlbar.Blank}).label(); l != "New tab" {
		t.Fatalf("blank tab label = %q", l)
	}
}

func TestNavigateNormalizesAndOpensATabWhenThereIsNone(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	rg.s.navigate(nil, "example.com/docs")
	tab := rg.s.activeTab()
	if tab == nil || tab.URL != "https://example.com/docs" {
		t.Fatalf("tab = %+v", tab)
	}
	tab.errText = "failed before"
	rg.s.navigate(tab, "what is a har file")
	if !strings.HasPrefix(tab.URL, urlbar.SearchURL) || tab.errText != "" {
		t.Fatalf("url %q err %q", tab.URL, tab.errText)
	}
	rg.frame()
}

func TestTabRowsWrap(t *testing.T) {
	cases := []struct {
		widths []int
		max    int
		want   [][]int
	}{
		{nil, 500, [][]int{{-1}}},
		{[]int{100, 100}, 500, [][]int{{0, 1, -1}}},
		{[]int{200, 200, 200}, 500, [][]int{{0, 1}, {2, -1}}},
		{[]int{250, 250}, 500, [][]int{{0, 1}, {-1}}},
		{[]int{600}, 500, [][]int{{0}, {-1}}},
	}
	for _, c := range cases {
		if got := tabRows(c.widths, 36, c.max); !reflect.DeepEqual(got, c.want) {
			t.Errorf("tabRows(%v, 36, %d) = %v, want %v", c.widths, c.max, got, c.want)
		}
	}
}

func TestProxyFormParsesAndValidates(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	p := rg.s.selected()
	if rg.s.proxyDirty(p) {
		t.Fatalf("an untouched form of a profile without a proxy is dirty")
	}

	rg.s.ProxySwitch.Value = true
	rg.s.HostEd.SetText("socks5://user:s3cret@proxy.example:1080")
	if !rg.s.proxyDirty(p) {
		t.Fatalf("editing the form did not mark it dirty")
	}
	rg.s.applyProxy(p)
	want := forward.Proxy{Enabled: true, Scheme: forward.SchemeSOCKS5, Host: "proxy.example", Port: 1080, User: "user", Pass: "s3cret"}
	if p.Data.Proxy != want {
		t.Fatalf("proxy = %+v, want %+v", p.Data.Proxy, want)
	}
	if rg.s.HostEd.Text() != "proxy.example" || rg.s.PortEd.Text() != "1080" || rg.s.UserEd.Text() != "user" || rg.s.schemeSel != 2 {
		t.Fatalf("the form was not rewritten from the parsed proxy: host %q port %q scheme %d", rg.s.HostEd.Text(), rg.s.PortEd.Text(), rg.s.schemeSel)
	}
	if rg.s.proxyNoteErr || rg.s.proxyDirty(p) {
		t.Fatalf("note %q err %v dirty %v", rg.s.proxyNote, rg.s.proxyNoteErr, rg.s.proxyDirty(p))
	}

	rg.s.PortEd.SetText("99999")
	rg.s.applyProxy(p)
	if !rg.s.proxyNoteErr || p.Data.Proxy != want {
		t.Fatalf("bad port: note %q, proxy %+v", rg.s.proxyNote, p.Data.Proxy)
	}
	rg.s.PortEd.SetText("")
	rg.s.applyProxy(p)
	if !rg.s.proxyNoteErr || p.Data.Proxy != want {
		t.Fatalf("enabled proxy without a port was accepted: %+v", p.Data.Proxy)
	}

	rg.s.PortEd.SetText("1080")
	rg.s.ProxySwitch.Value = false
	rg.s.applyProxy(p)
	if p.Data.Proxy.Enabled || p.Data.Proxy.Active() || p.Data.Proxy.Host != "proxy.example" {
		t.Fatalf("proxy after switching off = %+v", p.Data.Proxy)
	}
	rg.frame()

	rg.s.addProfile()
	rg.frame()
	if rg.s.HostEd.Text() != "" || rg.s.NameEd.Text() != "Profile 2" {
		t.Fatalf("form shows host %q name %q for a new profile", rg.s.HostEd.Text(), rg.s.NameEd.Text())
	}
}

func TestEndFrameWithoutAPageDoesNothing(t *testing.T) {
	var s Section
	s.EndFrame(true)
	rg := newRig(t)
	rg.frame()
	rg.s.NewTab("https://example.com/")
	rg.s.ctxOpen = true
	if !rg.s.MenuOpen() {
		t.Fatal("MenuOpen() = false with the tab menu open")
	}
	for i := 0; i < 4; i++ {
		rg.frame()
	}
	rg.s.CloseMenus()
	if rg.s.MenuOpen() || rg.s.blockStep != 0 {
		t.Fatalf("menus still open, block step %d", rg.s.blockStep)
	}
	rg.s.HandleSearchShortcut(rg.gtx(image.Pt(1000, 700)))
	rg.s.Reload()
	rg.s.FocusAddress()
	rg.frame()
}

func TestLayoutAtSmallSizes(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	for i := 0; i < 12; i++ {
		rg.s.NewTab("https://example.com/a-rather-long-path/" + strings.Repeat("x", i))
	}
	rg.s.NetOpen = true
	for _, sz := range []image.Point{{1400, 900}, {640, 480}, {300, 200}, {120, 60}, {0, 0}} {
		gtx := rg.gtx(sz)
		rg.s.Layout(gtx, rg.host)
		side := gtx
		side.Constraints = layout.Exact(image.Pt(min(sz.X, 260), sz.Y))
		rg.s.LayoutSidebar(side, rg.host)
		rg.s.EndFrame(false)
		rg.r.Frame(gtx.Ops)
		if r := rg.s.viewRect; r.Dx() < 0 || r.Dy() < 0 {
			t.Fatalf("page area at %v = %v", sz, r)
		}
	}
	if got := rg.s.viewRect.Min; got.X != rg.host.Origin.X {
		t.Fatalf("page area starts at x=%d, want the content origin %d", got.X, rg.host.Origin.X)
	}
}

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

func (rg *rig) rightClickTab(i int) {
	r := rg.s.stripRects[i]
	pos := f32.Pt(float32(p5SideW+rg.s.stripX+(r.Min.X+r.Max.X)/2), float32((r.Min.Y+r.Max.Y)/2))
	rg.r.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: pos},
	)
	rg.appFrame(nil)
	rg.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	rg.appFrame(nil)
}

func TestAnAddressTypedWhileStartingIsOpenedAfterTheStart(t *testing.T) {
	fake := fakeSessions(t)
	sess := new(browser.Session)
	page := &browser.Page{ID: "page"}
	release := make(chan struct{})
	opened := make(chan string, 8)
	openTabPage = func(_ *Section, rt *runtime, _ profile.Profile, _ embed.Host, _ int64, target string, _ bool) (*browser.Session, *browser.Page, error) {
		opened <- target
		<-release
		holdSession(rt, sess)
		return sess, page, nil
	}
	rg := hostedRig(t)
	rg.s.NewTab("https://example.com/")
	tab := rg.s.activeTab()
	rg.appFrame(nil)
	if !tab.opening {
		t.Fatalf("precondition: the tab is not waiting for its browser")
	}
	rg.s.navigate(tab, "https://www.example.test/other")
	close(release)
	if !settles(func() bool {
		rg.s.drain()
		return tab.page != nil
	}) {
		t.Fatalf("the tab never got its page")
	}
	if got := <-opened; got != "https://example.com/" || len(opened) != 0 {
		t.Fatalf("the start opened %q and %d more pages, want one page at the first address", got, len(opened))
	}
	if !settles(func() bool { return len(fake.navigated()) > 0 }) {
		t.Fatalf("the address typed while the browser was starting was never opened: the page stays at %s", "https://example.com/")
	}
	if got := fake.navigated(); len(got) != 1 || got[0] != "https://www.example.test/other" {
		t.Errorf("navigations after the start = %v, want one to the typed address", got)
	}
	if tab.URL != "https://www.example.test/other" || !tab.typed {
		t.Errorf("the tab shows %q (typed %v) after the start, want the typed address", tab.URL, tab.typed)
	}
}

func TestSwitchingATabToAPlainProfileReusesItsWindow(t *testing.T) {
	fakeSessions(t)
	rg := newRig(t)
	rg.frame()
	first := rg.s.SelectedID
	rg.s.addProfile()
	second := rg.s.SelectedID
	plain := rg.s.profile(second)
	plain.Data.Engine, plain.Data.Plain = engine.Firefox, true
	window := rg.s.newTabFor(second, "https://a.example.test/")
	moved := rg.s.newTabFor(first, "https://b.example.test/")
	if len(rg.s.Tabs) != 2 || rg.s.activeTab() != moved {
		t.Fatalf("precondition: %d tabs", len(rg.s.Tabs))
	}

	rg.s.switchProfile(moved, second)
	count := 0
	for _, tb := range rg.s.Tabs {
		if tb.ProfileID == second {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%d tabs belong to a profile that runs as an ordinary browser, want 1: the second one can never get a page", count)
	}
	if len(rg.s.Tabs) != 1 || rg.s.activeTab() != window || rg.s.SelectedID != second {
		t.Fatalf("after the switch: %d tabs, the window tab active %v, selected %q", len(rg.s.Tabs), rg.s.activeTab() == window, rg.s.SelectedID)
	}
	if !moved.closed {
		t.Errorf("the moved tab is not marked closed")
	}
	if window.URL != "https://b.example.test/" {
		t.Errorf("the window of the profile was not sent to the address of the moved tab: %q", window.URL)
	}
}

func TestTryAgainRestoresAutomaticRetries(t *testing.T) {
	fakeSessions(t)
	var calls atomic.Int32
	openTabPage = func(*Section, *runtime, profile.Profile, embed.Host, int64, string, bool) (*browser.Session, *browser.Page, error) {
		calls.Add(1)
		return nil, nil, errors.New("the browser did not answer")
	}
	rg := hostedRig(t)
	rg.s.NewTab("https://example.com/")
	tab := rg.s.activeTab()
	attempts := func(trigger func()) int32 {
		before := calls.Load()
		trigger()
		if !settles(func() bool {
			rg.appFrame(nil)
			tab.retryAt = time.Time{}
			return tab.errText != ""
		}) {
			t.Fatalf("the tab never gave up (%d attempts)", calls.Load()-before)
		}
		return calls.Load() - before
	}
	if n := attempts(func() {}); n != openRetries+1 {
		t.Fatalf("the first open made %d attempts, want %d", n, openRetries+1)
	}
	again := func() {
		rg.s.RetryBtn.Click()
		rg.appFrame(nil)
		if tab.errText != "" {
			t.Fatalf("Try again left the error on the tab: %q", tab.errText)
		}
	}
	if n := attempts(again); n != openRetries+1 {
		t.Errorf("Try again made %d attempts, want the same %d as the first open", n, openRetries+1)
	}
	if n := attempts(func() { rg.s.reload(tab) }); n != openRetries+1 {
		t.Errorf("Reload of a failed tab made %d attempts, want %d", n, openRetries+1)
	}
	if n := attempts(func() { rg.s.navigate(tab, "https://example.org/") }); n != openRetries+1 {
		t.Errorf("a new address in a failed tab made %d attempts, want %d", n, openRetries+1)
	}
}

type refusedFile struct{ err error }

func (f refusedFile) Write([]byte) (int, error) { return 0, f.err }

func (f refusedFile) Close() error { return nil }

func TestExportShowsWhyTheFileCouldNotBeCreated(t *testing.T) {
	rg := newRig(t)
	rg.frame()
	rt := rg.s.runtime(rg.s.SelectedID)
	export := func(w io.WriteCloser, err error) (string, bool) {
		t.Helper()
		rg.s.setNetNote("stale", false)
		rg.host.CreateFile = func(string) (io.WriteCloser, error) { return w, err }
		rg.s.exportHAR(rt)
		if !settles(func() bool {
			rg.s.drain()
			return !rg.s.exporting.Load() && rg.s.netNote != "stale"
		}) {
			t.Fatalf("the export never reported back")
		}
		return rg.s.netNote, rg.s.netNoteErr
	}
	if note, failed := export(nil, errors.New("access denied")); note != "Export failed: access denied" || !failed {
		t.Errorf("a file that could not be created left the note %q (error %v), want the reason", note, failed)
	}
	if note, failed := export(nil, xexplorer.ErrUserDecline); note != "" || failed {
		t.Errorf("a cancelled dialog left the note %q (error %v), want none", note, failed)
	}
	if note, failed := export(nil, nil); note == "" || !failed {
		t.Errorf("an export with no file dialog available left the note %q (error %v), want an explanation", note, failed)
	}
	if note, failed := export(refusedFile{errors.New("disk full")}, nil); note != "Export failed: disk full" || !failed {
		t.Errorf("a failed write left the note %q (error %v)", note, failed)
	}
}
