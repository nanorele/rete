package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDesktop stands in for the windows of a hosted browser.
type fakeDesktop struct {
	mu     sync.Mutex
	added  []uintptr
	shown  []uintptr
	parked []uintptr
	gone   []uintptr
}

func (f *fakeDesktop) add(h uintptr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, h)
	return true
}

func (f *fakeDesktop) show(h uintptr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shown = append(f.shown, h)
	return true
}

func (f *fakeDesktop) park(h uintptr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.parked = append(f.parked, h)
	return true
}

func (f *fakeDesktop) drop(h uintptr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gone = append(f.gone, h)
}

func (f *fakeDesktop) front() uintptr {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.shown) == 0 {
		return 0
	}
	return f.shown[len(f.shown)-1]
}

const (
	hostLauncher        = "LAUNCHER"
	hostLauncherSession = "S-LAUNCHER"
	hostTabbedWindow    = 7
	hostContext         = "CTX"
)

// hostedRig is a driver for a hosted browser attached to a fake endpoint:
// the launcher is in place and the browser answers a request for a new
// window the way a real one does, by announcing a page opened by the
// launcher.
type hostedRig struct {
	t    *testing.T
	f    *fakeBrowser
	s    *Session
	d    *chromiumDriver
	rec  *recordedEvents
	desk *fakeDesktop

	mu      sync.Mutex
	windows map[string]int
	insets  map[int]int
	marked  int
	opened  int
	gate    chan struct{}
}

func newHostedRig(t *testing.T) *hostedRig {
	t.Helper()
	r := &hostedRig{
		t: t, f: newFakeBrowser(t, false), rec: &recordedEvents{}, desk: &fakeDesktop{},
		windows: map[string]int{hostLauncher: 1}, insets: map[int]int{},
	}
	r.s = newTestSession(t, r.rec)
	r.s.view = &View{}
	r.d = newChromiumDriver(r.s)
	r.s.drv = r.d
	r.d.host = r.desk
	r.d.launcherID, r.d.context = hostLauncher, hostContext
	r.d.tabbed[hostTabbedWindow] = true
	r.d.findMarked = func(ctx context.Context) (uintptr, int, error) {
		r.mu.Lock()
		gate, win := r.gate, r.marked
		inset, ok := r.insets[win]
		r.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return 0, 0, ctx.Err()
			}
		}
		if !ok {
			inset = 31
		}
		return uintptr(0x1000 + win), inset, nil
	}
	r.f.reply = func(c fakeCall) (any, string) {
		var p struct {
			TargetID string `json:"targetId"`
			WindowID int    `json:"windowId"`
			Bounds   struct {
				Width int `json:"width"`
			} `json:"bounds"`
		}
		_ = json.Unmarshal(c.Params, &p)
		switch c.Method {
		case "Runtime.evaluate":
			if c.Session == hostLauncherSession {
				r.mu.Lock()
				r.opened++
				id := fmt.Sprintf("OWN-%d", r.opened)
				r.windows[id] = 100 + r.opened
				r.mu.Unlock()
				go r.attach(id, hostLauncher, "")
			}
		case "Browser.getWindowForTarget":
			r.mu.Lock()
			win, ok := r.windows[p.TargetID]
			r.mu.Unlock()
			if !ok {
				return nil, "No web contents for the given target id"
			}
			return map[string]any{"windowId": win}, ""
		case "Browser.setWindowBounds":
			if p.Bounds.Width == markerWidth {
				r.mu.Lock()
				r.marked = p.WindowID
				r.mu.Unlock()
			}
		case "Browser.getWindowBounds":
			return map[string]any{"bounds": map[string]any{"left": -32000, "top": -32000, "width": 1280, "height": 800}}, ""
		}
		return nil, ""
	}
	r.d.rpc = dialFake(t, r.f, r.d.onEvent)
	r.f.emit("", "Target.attachedToTarget", map[string]any{
		"sessionId":  hostLauncherSession,
		"targetInfo": map[string]any{"targetId": hostLauncher, "type": "page", "url": launcherURL, "browserContextId": hostContext},
	})
	select {
	case <-r.d.launcherReady:
	case <-time.After(5 * time.Second):
		t.Fatal("the launcher was not recognized")
	}
	return r
}

func sessionOf(target string) string { return "S-" + target }

func (r *hostedRig) attach(target, opener, url string) {
	r.f.emit("", "Target.attachedToTarget", map[string]any{
		"sessionId": sessionOf(target),
		"targetInfo": map[string]any{
			"targetId": target, "type": "page", "url": url, "openerId": opener, "browserContextId": hostContext,
		},
	})
}

func (r *hostedRig) open() *Page {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := r.d.open(ctx)
	if err != nil {
		r.t.Fatalf("open: %v", err)
	}
	return p
}

func (r *hostedRig) calls(session, method string) []json.RawMessage {
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	var out []json.RawMessage
	for _, c := range r.f.calls {
		if c.Session == session && c.Method == method {
			out = append(out, c.Params)
		}
	}
	return out
}

func (r *hostedRig) openedPages() []*Page {
	r.rec.mu.Lock()
	defer r.rec.mu.Unlock()
	return append([]*Page(nil), r.rec.opened...)
}

func (r *hostedRig) documentRequest(target, url string) {
	r.f.emit(sessionOf(target), "Network.requestWillBeSent", map[string]any{
		"requestId": "DOC-" + target, "wallTime": 1700000000.5,
		"request": map[string]any{"url": url, "method": "GET", "headers": map[string]any{"Referer": "https://opener.test/"}},
	})
	r.f.emit(sessionOf(target), "Fetch.requestPaused", map[string]any{
		"requestId": "PAUSED-" + target,
		"request":   map[string]any{"url": url, "method": "GET", "headers": map[string]any{"Referer": "https://opener.test/"}},
	})
}

func TestHostedBrowserStartsWithALauncherOutsideTheDesktop(t *testing.T) {
	r := newHostedRig(t)
	args, err := r.d.prepare()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"--window-position=" + offscreenPosition: false, "--app=" + launcherURL: false}
	for _, a := range args {
		if _, ok := want[a]; ok {
			want[a] = true
		}
		if a == BlankURL {
			t.Errorf("a hosted browser was started with an ordinary window: %v", args)
		}
	}
	for a, found := range want {
		if !found {
			t.Errorf("a hosted browser must be started with %s: %v", a, args)
		}
	}
}

func TestHostedPageGetsAWindowOfItsOwn(t *testing.T) {
	r := newHostedRig(t)
	first := r.open()
	if first.ID != "OWN-1" {
		t.Fatalf("page = %q", first.ID)
	}
	if first.Opener() != "" {
		t.Errorf("the launcher shows as the opener of a page: %q", first.Opener())
	}
	if r.s.page(first.ID) == nil {
		t.Errorf("the page was not registered with the session")
	}
	if got := r.desk.front(); got != 0x1000+101 {
		t.Errorf("window in front = %#x, want the new page's", got)
	}
	second := r.open()
	if got := r.desk.front(); got != 0x1000+102 {
		t.Errorf("window in front = %#x after a second page was opened", got)
	}
	if err := r.d.activate(context.Background(), first); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if got := r.desk.front(); got != 0x1000+101 {
		t.Errorf("window in front = %#x after going back to the first page", got)
	}
	if len(r.calls("", "Target.activateTarget")) != 0 || len(r.calls("", "Target.createTarget")) != 0 {
		t.Errorf("a hosted browser must not be asked for tabs")
	}
	// A page that goes away gives its window back.
	r.f.emit("", "Target.targetDestroyed", map[string]any{"targetId": second.ID})
	eventually(t, "the closed page's window to be dropped", func() bool {
		r.desk.mu.Lock()
		defer r.desk.mu.Unlock()
		return len(r.desk.gone) == 1 && r.desk.gone[0] == 0x1000+102
	})
	if err := r.d.activate(context.Background(), second); err == nil {
		t.Errorf("a closed page was activated")
	}
}

func TestHostedPopupIsTakenInWithEverythingItDid(t *testing.T) {
	r := newHostedRig(t)
	page := r.open()
	// The popup's window is found only after it has started loading.
	gate := make(chan struct{})
	r.mu.Lock()
	r.gate = gate
	r.windows["POPUP"] = 300
	r.mu.Unlock()
	r.attach("POPUP", page.ID, "")
	eventually(t, "the popup's document request to be stopped at the gate", func() bool {
		return len(r.calls(sessionOf("POPUP"), "Fetch.enable")) == 1 && len(r.calls(sessionOf("POPUP"), "Runtime.runIfWaitingForDebugger")) == 1
	})
	r.documentRequest("POPUP", "https://popup.test/")
	r.f.emit("", "Target.targetInfoChanged", map[string]any{
		"targetInfo": map[string]any{"targetId": "POPUP", "type": "page", "url": "https://popup.test/", "title": "Popup"},
	})
	time.Sleep(50 * time.Millisecond)
	if len(r.openedPages()) != 0 || r.s.page("POPUP") != nil {
		t.Fatalf("the popup was announced before it had a place")
	}
	if n := len(r.s.log.Snapshot().Entries); n != 0 {
		t.Fatalf("%d requests of a page nobody knows yet are in the journal", n)
	}
	close(gate)
	eventually(t, "the popup to be announced", func() bool { return len(r.openedPages()) == 1 })
	popup := r.openedPages()[0]
	if popup.ID != "POPUP" || popup.Opener() != page.ID {
		t.Errorf("popup = %q opened by %q", popup.ID, popup.Opener())
	}
	if info := popup.Info(); info.URL != "https://popup.test/" || info.Title != "Popup" {
		t.Errorf("popup info = %+v: what it reported while it was held back is lost", info)
	}
	if got := r.desk.front(); got != 0x1000+300 {
		t.Errorf("window in front = %#x, want the popup's", got)
	}
	eventually(t, "the popup's document request to be let go", func() bool {
		return len(r.calls(sessionOf("POPUP"), "Fetch.continueRequest")) == 1 && len(r.calls(sessionOf("POPUP"), "Fetch.disable")) == 1
	})
	if len(r.calls("", "Target.closeTarget")) != 0 {
		t.Errorf("a popup window was closed instead of hosted")
	}
	entries := r.s.log.Snapshot().Entries
	if len(entries) != 1 || entries[0].Request.URL != "https://popup.test/" || entries[0].PageRef != "POPUP" {
		t.Fatalf("journal = %+v, want the popup's document request", entries)
	}
}

func TestHostedTabIsOpenedAgainInAWindowOfItsOwn(t *testing.T) {
	r := newHostedRig(t)
	page := r.open()
	r.mu.Lock()
	r.windows["TAB"] = hostTabbedWindow
	r.mu.Unlock()
	r.attach("TAB", page.ID, "")
	eventually(t, "the tab's document request to be stopped", func() bool {
		return len(r.calls(sessionOf("TAB"), "Fetch.enable")) == 1
	})
	r.documentRequest("TAB", "https://linked.test/article")
	eventually(t, "the address to be opened in a new window", func() bool { return len(r.openedPages()) == 1 })
	fresh := r.openedPages()[0]
	if fresh.ID != "OWN-2" || fresh.Opener() != page.ID {
		t.Errorf("reopened page = %q opened by %q, want OWN-2 opened by %q", fresh.ID, fresh.Opener(), page.ID)
	}
	closed := r.calls("", "Target.closeTarget")
	if len(closed) != 1 || !strings.Contains(string(closed[0]), `"TAB"`) {
		t.Errorf("closed targets = %s, want the tab", closed)
	}
	nav := r.calls(sessionOf("OWN-2"), "Page.navigate")
	if len(nav) != 1 {
		t.Fatalf("navigations of the new window = %s", nav)
	}
	var params struct {
		URL      string `json:"url"`
		Referrer string `json:"referrer"`
	}
	_ = json.Unmarshal(nav[0], &params)
	if params.URL != "https://linked.test/article" || params.Referrer != "https://opener.test/" {
		t.Errorf("navigated to %+v, want the tab's address with its referrer", params)
	}
	if len(r.calls(sessionOf("TAB"), "Fetch.continueRequest")) != 0 {
		t.Errorf("the tab's document was requested before it was closed: the address would be loaded twice")
	}
	if r.s.page("TAB") != nil {
		t.Errorf("the tab is registered as a page")
	}
	for _, e := range r.s.log.Snapshot().Entries {
		t.Errorf("a request of the discarded tab is in the journal: %s", e.Request.URL)
	}
	if got := r.desk.front(); got != 0x1000+102 {
		t.Errorf("window in front = %#x, want the reopened page's", got)
	}
}

func TestHostedNewTabPageBecomesABlankPage(t *testing.T) {
	r := newHostedRig(t)
	r.open()
	r.mu.Lock()
	r.windows["NTP"] = hostTabbedWindow
	r.mu.Unlock()
	r.attach("NTP", "", "chrome://newtab/")
	eventually(t, "a blank page to take the place of the new tab page", func() bool { return len(r.openedPages()) == 1 })
	if n := len(r.calls(sessionOf("OWN-2"), "Page.navigate")); n != 0 {
		t.Errorf("the browser's own new tab page was loaded into the application")
	}
}

func TestHostedOrdinaryWindowIsToldByWhatItHasAboveThePage(t *testing.T) {
	r := newHostedRig(t)
	page := r.open()
	// A window nobody has seen before, with a tab strip and a toolbar.
	r.mu.Lock()
	r.windows["WIN"] = 500
	r.insets[500] = 87
	r.mu.Unlock()
	r.attach("WIN", page.ID, "")
	eventually(t, "the tab's document request to be stopped", func() bool {
		return len(r.calls(sessionOf("WIN"), "Fetch.enable")) == 1
	})
	r.documentRequest("WIN", "https://linked.test/window")
	eventually(t, "the address to be opened in a window of the right kind", func() bool { return len(r.openedPages()) == 1 })
	if got := r.openedPages()[0].ID; got != "OWN-2" {
		t.Errorf("announced page = %q, want a new window", got)
	}
	r.desk.mu.Lock()
	for _, h := range r.desk.added {
		if h == 0x1000+500 {
			t.Errorf("a window with a tab strip was put on display")
		}
	}
	r.desk.mu.Unlock()
	r.d.mu.Lock()
	known := r.d.tabbed[500]
	r.d.mu.Unlock()
	if !known {
		t.Errorf("the window is not remembered as an ordinary one")
	}
	// Its marker width is given back, or the next window looked for would
	// be mistaken for it.
	restored := false
	for _, raw := range r.calls("", "Browser.setWindowBounds") {
		restored = restored || strings.Contains(string(raw), `"width":1280`) && strings.Contains(string(raw), `"windowId":500`)
	}
	if !restored {
		t.Errorf("the ordinary window kept the marker width")
	}
}

func TestHostedForeignWindowIsBroughtOntoTheDesktop(t *testing.T) {
	r := newHostedRig(t)
	r.open()
	r.mu.Lock()
	r.windows["PRIVATE"] = 900
	r.mu.Unlock()
	r.f.emit("", "Target.attachedToTarget", map[string]any{
		"sessionId":  sessionOf("PRIVATE"),
		"targetInfo": map[string]any{"targetId": "PRIVATE", "type": "page", "url": "https://private.test/", "browserContextId": "OTHER"},
	})
	eventually(t, "the private window to be moved onto the desktop", func() bool {
		for _, raw := range r.calls("", "Browser.setWindowBounds") {
			var p struct {
				WindowID int `json:"windowId"`
				Bounds   struct {
					Left *int `json:"left"`
					Top  *int `json:"top"`
				} `json:"bounds"`
			}
			_ = json.Unmarshal(raw, &p)
			if p.WindowID == 900 && p.Bounds.Left != nil && *p.Bounds.Left > offscreenLimit && p.Bounds.Top != nil && *p.Bounds.Top > offscreenLimit {
				return true
			}
		}
		return false
	})
	if r.s.page("PRIVATE") != nil || len(r.openedPages()) != 0 {
		t.Errorf("a page of another browsing context became a page of the profile")
	}
	if len(r.calls(sessionOf("PRIVATE"), "Network.enable")) != 0 {
		t.Errorf("requests of another browsing context are recorded")
	}
}

func TestBrowserInItsOwnWindowStartsOrdinarily(t *testing.T) {
	r := newChromiumRig(t, nil)
	args, err := r.d.prepare()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range args {
		if strings.HasPrefix(a, "--window-position") || strings.HasPrefix(a, "--app") {
			t.Errorf("a browser running in its own window was given %s", a)
		}
	}
	if args[len(args)-1] != BlankURL {
		t.Errorf("the browser does not start on the blank page: %v", args)
	}
}
