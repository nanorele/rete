package browser

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/netlog"
	"rete/internal/browser/profile"
	"rete/internal/persist"
	"rete/pkg/forward"
	"rete/pkg/forward/forwardtest"
)

func TestLiveTabs(t *testing.T) {
	kind := engine.Kind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := engine.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	prof := profile.New("tabs", 0)
	prof.Engine = kind
	log := netlog.New(profile.JournalPath(prof.ID))
	host := newTestHost(t)
	watch := watchFrames(os.Getpid, host.Handle)
	exited := make(chan error, 1)
	sess, err := Start(context.Background(), prof, log, Events{
		Exited: func(err error) { exited <- err },
	}, host, Options{Scheme: SchemeLight})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sess.Stop()
	alive := func(step string) {
		t.Helper()
		select {
		case err := <-exited:
			t.Fatalf("the browser went away %s: %v", step, err)
		default:
		}
		if !sess.Alive() {
			t.Fatalf("the browser is not alive %s", step)
		}
	}

	sites := []struct{ url, mark string }{
		{"https://example.com/", "example.com"},
		{"https://example.org/", "example.org"},
		{"https://example.net/", "example.net"},
		{"https://www.example.com/", "www.example.com"},
		{"https://www.example.org/", "www.example.org"},
		{"https://www.example.net/", "www.example.net"},
	}
	loaded := func(p *Page, mark string) func() bool {
		return func() bool {
			i := p.Info()
			return strings.Contains(i.URL, mark) && !i.Loading && i.Title != ""
		}
	}
	open := func(url, mark string) *Page {
		t.Helper()
		p, err := sess.Open(context.Background(), url)
		if err != nil {
			t.Fatalf("open %s: %v", url, err)
		}
		waitFor(t, url+" to load", loaded(p, mark))
		alive("after opening " + url)
		return p
	}
	closePage := func(p *Page) {
		t.Helper()
		if err := sess.ClosePage(p); err != nil {
			t.Fatalf("close %s: %v", p.Info().URL, err)
		}
		waitFor(t, "a tab to close", func() bool { return p.Info().Closed })
	}

	var pages []*Page
	for _, s := range sites {
		pages = append(pages, open(s.url, s.mark))
	}
	t.Logf("%d tabs open", len(pages))
	for _, p := range pages {
		if strings.TrimSpace(p.Info().Title) == "" {
			t.Errorf("tab %s has no title", p.Info().URL)
		}
	}

	for round := 0; round < 3; round++ {
		for i := range pages {
			p := pages[(i*5+round)%len(pages)]
			if err := sess.Activate(p); err != nil {
				t.Fatalf("activate %s: %v", p.Info().URL, err)
			}
			if round == 0 {
				time.Sleep(150 * time.Millisecond)
			}
		}
	}
	alive("after switching tabs")
	for i, p := range pages {
		if got := evalString(t, sess, p, "document.readyState + ' ' + location.host"); !strings.Contains(got, sites[i].mark) {
			t.Errorf("tab %d answers %q, want a page of %s", i, got, sites[i].mark)
		}
	}

	first := pages[0]
	if err := sess.Navigate(first, "https://example.org/?next"); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	waitFor(t, "navigation", loaded(first, "example.org"))
	if err := sess.Back(first); err != nil {
		t.Fatalf("back: %v", err)
	}
	for i := 0; i < 100 && !loaded(first, "example.com")(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if !loaded(first, "example.com")() {
		t.Logf("the tab did not follow going back: %+v; the page says %s", first.Info(), evalString(t, sess, first, "JSON.stringify([document.readyState, location.href, history.length])"))
	}
	waitFor(t, "back", loaded(first, "example.com"))
	if err := sess.Forward(first); err != nil {
		t.Fatalf("forward: %v", err)
	}
	waitFor(t, "forward", loaded(first, "example.org"))
	before := log.Len()
	if err := sess.Reload(first); err != nil {
		t.Fatalf("reload: %v", err)
	}
	waitFor(t, "reload", func() bool { return log.Len() > before && !first.Info().Loading })
	alive("after navigating")

	loading, err := sess.Open(context.Background(), "https://example.net/random")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	closePage(pages[2])
	closePage(pages[0])
	closePage(loading)
	closePage(pages[len(pages)-1])
	alive("after closing tabs")
	rest := []*Page{pages[1], pages[3], pages[4]}
	for _, p := range rest {
		if p.Info().Closed {
			t.Fatalf("closing other tabs closed %s", p.Info().URL)
		}
		if err := sess.Activate(p); err != nil {
			t.Fatalf("activate a remaining tab: %v", err)
		}
	}

	settings := map[engine.Kind]string{engine.Chrome: "chrome://settings/", engine.Edge: "edge://settings/", engine.Firefox: "about:preferences"}[kind]
	for _, own := range []string{settings, kind.ExtensionsURL()} {
		p, err := sess.Open(context.Background(), own)
		if err != nil {
			t.Fatalf("open %s: %v", own, err)
		}
		waitFor(t, own+" to show", func() bool { return strings.HasPrefix(p.Info().URL, strings.TrimSuffix(own, "/")) && !p.Info().Loading })
		time.Sleep(700 * time.Millisecond)
		alive("with " + own + " open")
		if err := sess.Navigate(p, "https://example.com/?after"); err != nil {
			t.Fatalf("navigate away from %s: %v", own, err)
		}
		waitFor(t, "a site after "+own, loaded(p, "example.com"))
		closePage(p)
	}
	alive("after the browser's own pages")

	opener := rest[0]
	evalInPage(t, sess, opener, "window.open('https://example.com/?a', '_blank'); 1")
	evalInPage(t, sess, opener, "window.open('https://example.org/?b', '_blank', 'width=400,height=300'); 1")
	time.Sleep(3 * time.Second)
	alive("after a page opened tabs")

	sess.mu.Lock()
	var all []*Page
	for _, p := range sess.pages {
		all = append(all, p)
	}
	sess.mu.Unlock()
	t.Logf("%d tabs before closing all", len(all))
	for _, p := range all {
		if err := sess.ClosePage(p); err != nil {
			t.Errorf("close %s: %v", p.Info().URL, err)
		}
	}
	waitFor(t, "every tab to close", func() bool {
		for _, p := range all {
			if !p.Info().Closed {
				return false
			}
		}
		return true
	})
	alive("with no tabs left")
	again := open("https://example.com/?again", "example.com")
	if got := evalString(t, sess, again, "document.title"); got == "" || strings.HasPrefix(got, "error") {
		t.Errorf("the page opened after everything was closed does not answer: %q", got)
	}

	sess.Stop()
	samples, onScreen, taskbar := watch.finish()
	if embed.Supported && (onScreen != 0 || taskbar != 0) {
		t.Errorf("a browser window of its own was on the desktop in %d and in the taskbar in %d of %d samples: %v", onScreen, taskbar, samples, watch.notes)
	}
	log.Close()
	t.Logf("%d requests recorded, %d window samples", log.Len(), samples)
}

func TestLiveSession(t *testing.T) {
	kind := engine.Kind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := engine.Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	upstream := forwardtest.NewHTTPUpstream(t, "user", "s3cret")
	prof := profile.New("live", 0)
	prof.Engine = kind
	prof.Proxy = forward.Proxy{Enabled: true, Scheme: forward.SchemeHTTP, Host: upstream.Host(), Port: upstream.Port(), User: upstream.User, Pass: upstream.Pass}
	log := netlog.New(profile.JournalPath(prof.ID))
	host := newTestHost(t)
	watch := watchFrames(os.Getpid, host.Handle)

	changed := make(chan *Page, 256)
	opened := make(chan *Page, 8)
	sess, err := Start(context.Background(), prof, log, Events{
		PageChanged: func(p *Page) {
			select {
			case changed <- p:
			default:
			}
		},
		PageOpened: func(p *Page) { opened <- p },
	}, host, Options{Scheme: SchemeDark})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if embed.Supported {
		if sess.View() == nil {
			t.Fatalf("the browser was not hosted")
		}
		if !sess.View().CaughtUnseen() {
			t.Errorf("the browser window was already on the desktop when it was taken over")
		}
	}
	stopped := false
	defer func() {
		if !stopped {
			sess.Stop()
		}
	}()

	page, err := sess.Open(context.Background(), "https://example.com/")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	waitFor(t, "page to load example.com", func() bool {
		i := page.Info()
		return strings.Contains(i.URL, "example.com") && !i.Loading && i.Title != ""
	})
	t.Logf("page: %+v", page.Info())

	waitFor(t, "document request with a body in the journal", func() bool {
		for _, e := range log.Snapshot().Entries {
			if e.Request.URL == "https://example.com/" && e.Response.Status == 200 && strings.Contains(e.Response.Content.Text, "Example Domain") {
				return true
			}
		}
		return false
	})

	viaProxy := upstream.Tunnels.Load()
	if viaProxy == 0 {
		t.Fatalf("the page loaded without going through the profile's proxy")
	}

	if v := sess.View(); v != nil {
		const state = "document.visibilityState"
		place := func() { v.SetBounds(image.Rect(0, 0, 1000, 700)) }
		shown := func(want string) func() bool {
			return func() bool {
				place()
				return evalString(t, sess, page, state) == want
			}
		}
		v.SetVisible(true)
		waitFor(t, "the page to be on display", func() bool { return shown("visible")() && v.Ready() })
		v.Rest()
		if kind.Chromium() {
			waitFor(t, "the page to learn it is off screen", func() bool { return evalString(t, sess, page, state) == "hidden" })
		} else {
			time.Sleep(500 * time.Millisecond)
			t.Logf("off screen, the page counts as %s", evalString(t, sess, page, state))
		}
		v.SetVisible(true)
		waitFor(t, "the page to learn it is back", shown("visible"))
		v.SetVisible(false)
		time.Sleep(300 * time.Millisecond)
		if got := evalString(t, sess, page, state); got != "visible" {
			t.Errorf("a page that is only covered was told it is %s", got)
		}
		v.SetVisible(true)
	}

	const darkQuery = "String(matchMedia('(prefers-color-scheme: dark)').matches)"
	if got := evalString(t, sess, page, darkQuery); got != "true" {
		t.Errorf("prefers-color-scheme: dark = %s after a dark start", got)
	}
	sess.SetColorScheme(SchemeLight)
	waitFor(t, "the page to switch to the light scheme", func() bool {
		return evalString(t, sess, page, darkQuery) == "false"
	})

	for _, name := range []string{"geolocation", "camera", "microphone", "notifications"} {
		state := evalString(t, sess, page, "navigator.permissions.query({name:'"+name+"'}).then(s => s.state, e => 'error: ' + e.message)")
		switch {
		case strings.HasPrefix(state, "error"):
			t.Logf("permission %s cannot be queried: %s", name, state)
		case state != "denied":
			t.Errorf("permission %s = %q in an isolated profile, want denied", name, state)
		}
	}
	if kind == engine.Firefox {
		if trackerURL := os.Getenv("RETE_LIVE_TRACKER_URL"); trackerURL != "" {
			tracker := "fetch(" + strconv.Quote(trackerURL) + ", {mode:'no-cors'}).then(() => 'loaded', () => 'blocked')"
			waitFor(t, "the content blocker to stop a tracker request", func() bool {
				return evalString(t, sess, page, tracker) == "blocked"
			})
		}
	}
	var probes atomic.Int64
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write([]byte("<title>local</title>local"))
	}))
	defer local.Close()
	_ = evalString(t, sess, page, "fetch('"+local.URL+"/probe', {mode:'no-cors'}).then(() => 'answered', e => 'failed: ' + e.message)")
	_ = evalString(t, sess, page, "fetch('"+strings.Replace(local.URL, "127.0.0.1", "localhost", 1)+"/probe', {mode:'no-cors'}).then(() => 'answered', e => 'failed: ' + e.message)")
	if n := probes.Load(); n != 0 {
		t.Errorf("a public page reached a server on this computer (%d requests)", n)
	}

	evalInPage(t, sess, page, "window.open('https://example.org/?popup', '_blank'); 1")
	var popup *Page
	select {
	case popup = <-opened:
	case <-time.After(20 * time.Second):
		t.Fatalf("the popup was not reported")
	}
	if popup.Opener() != page.ID {
		t.Errorf("popup opener = %q, want %q", popup.Opener(), page.ID)
	}
	waitFor(t, "popup to load", func() bool {
		return strings.Contains(popup.Info().URL, "?popup") && !popup.Info().Loading
	})
	if err := sess.ClosePage(popup); err != nil {
		t.Fatalf("close popup: %v", err)
	}
	waitFor(t, "popup to close", func() bool { return popup.Info().Closed })
	docs := 0
	for _, e := range log.Snapshot().Entries {
		if strings.Contains(e.Request.URL, "?popup") {
			docs++
			if e.Response.Status != 200 {
				t.Errorf("request for the new tab's document ended as %d %q", e.Response.Status, e.Response.StatusText)
			}
		}
	}
	if docs != 1 {
		t.Errorf("the new tab's document was requested %d times", docs)
	}

	evalInPage(t, sess, page, "window.open('https://example.com/?window', '_blank', 'width=420,height=320'); 1")
	var win *Page
	select {
	case win = <-opened:
	case <-time.After(20 * time.Second):
		t.Fatalf("the popup window was not reported")
	}
	waitFor(t, "popup window to load", func() bool {
		return strings.Contains(win.Info().URL, "?window") && !win.Info().Loading
	})
	if win.Opener() != page.ID {
		t.Errorf("popup window opener = %q, want %q", win.Opener(), page.ID)
	}
	if got := evalString(t, sess, win, "String(window.opener !== null && window.opener.location.href)"); !strings.Contains(got, "example.com") {
		t.Errorf("the popup window lost its opener: %s", got)
	}
	if err := sess.ClosePage(win); err != nil {
		t.Fatalf("close popup window: %v", err)
	}
	waitFor(t, "popup window to close", func() bool { return win.Info().Closed })

	if err := sess.Navigate(page, local.URL+"/typed"); err != nil {
		t.Fatalf("navigate to the local server: %v", err)
	}
	waitFor(t, "the local page to load", func() bool { return page.Info().Title == "local" })
	if probes.Load() == 0 {
		t.Errorf("the local server was never asked")
	}
	if err := sess.Navigate(page, "https://example.com/"); err != nil {
		t.Fatalf("navigate back: %v", err)
	}
	waitFor(t, "example.com again", func() bool {
		return strings.Contains(page.Info().URL, "example.com") && !page.Info().Loading
	})

	ext, err := sess.Open(context.Background(), kind.ExtensionsURL())
	if err != nil {
		t.Fatalf("open the extensions page: %v", err)
	}
	waitFor(t, "the extensions page to load", func() bool {
		i := ext.Info()
		return (strings.Contains(i.URL, "extensions") || strings.Contains(i.URL, "addons")) && !i.Loading
	})
	if d, ok := sess.drv.(*firefoxDriver); ok {
		waitFor(t, "the tab to show the extensions page", func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
			defer cancel()
			spec, _ := d.systemEval(ctx, "gBrowser.selectedBrowser.currentURI.spec")
			return spec == "about:addons"
		})
	}
	if err := sess.ClosePage(ext); err != nil {
		t.Fatalf("close the extensions page: %v", err)
	}
	waitFor(t, "the extensions page to close", func() bool { return ext.Info().Closed })

	second, err := sess.Open(context.Background(), "https://example.org/")
	if err != nil {
		t.Fatalf("open second: %v", err)
	}
	if second.ID == page.ID {
		t.Fatalf("second window reused the first page")
	}
	if err := sess.Activate(page); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if v := sess.View(); v != nil && kind.Chromium() {
		v.SetVisible(true)
		for _, c := range []struct {
			p    *Page
			want string
		}{{page, "visible"}, {second, "hidden"}} {
			waitFor(t, "a page to be "+c.want+" after a tab switch", func() bool {
				v.SetBounds(image.Rect(0, 0, 1000, 700))
				return evalString(t, sess, c.p, "document.visibilityState") == c.want
			})
		}
	}
	if err := sess.Activate(second); err != nil {
		t.Fatalf("activate: %v", err)
	}
	waitFor(t, "second page to load", func() bool {
		return strings.Contains(second.Info().URL, "example.org") && !second.Info().Loading
	})

	sess.SetProxy(forward.Proxy{})
	time.Sleep(300 * time.Millisecond)
	viaProxy = upstream.Tunnels.Load()
	before := log.Len()
	if err := sess.Reload(page); err != nil {
		t.Fatalf("reload: %v", err)
	}
	waitFor(t, "reload to add requests without dropping old ones", func() bool { return log.Len() > before })

	if err := sess.Navigate(page, "https://example.org/?second"); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	waitFor(t, "navigation", func() bool { return strings.Contains(page.Info().URL, "?second") && !page.Info().Loading })
	if kind.Chromium() {
		waitFor(t, "history to allow going back", func() bool { return page.Info().CanBack })
	}
	if err := sess.Back(page); err != nil {
		t.Fatalf("back: %v", err)
	}
	waitFor(t, "back to example.com", func() bool { return strings.Contains(page.Info().URL, "example.com") })

	if got := upstream.Tunnels.Load(); got != viaProxy {
		t.Errorf("%d connections still went through the proxy after it was switched off", got-viaProxy)
	}
	if err := sess.ClosePage(second); err != nil {
		t.Fatalf("close page: %v", err)
	}
	waitFor(t, "second page to close", func() bool { return second.Info().Closed })

	select {
	case p := <-opened:
		t.Errorf("a window opened by the test was reported as a popup: %+v", p.Info())
	default:
	}

	sess.Stop()
	stopped = true
	n := log.Len()
	samples, onScreen, taskbar := watch.finish()
	if embed.Supported {
		if samples < 100 {
			t.Errorf("only %d samples were taken: the check proves nothing", samples)
		}
		if onScreen != 0 || taskbar != 0 {
			t.Errorf("a browser window of its own was on the desktop in %d and in the taskbar in %d of %d samples: %v", onScreen, taskbar, samples, watch.notes)
		} else {
			t.Logf("no browser window of its own was on the desktop or in the taskbar in %d samples", samples)
		}
	}
	if sess.Alive() {
		t.Fatalf("session still alive after Stop")
	}
	log.Close()

	reloaded := netlog.New(profile.JournalPath(prof.ID))
	reloaded.Load()
	if got := reloaded.Len(); got == 0 || got > n {
		t.Fatalf("journal reloaded %d entries, had %d in memory", got, n)
	}
	t.Logf("journal: %d entries in memory, %d persisted", n, reloaded.Len())
}

func evalInPage(t *testing.T, sess *Session, p *Page, script string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	var err error
	switch d := sess.drv.(type) {
	case *chromiumDriver:
		err = d.rpc.Call(ctx, p.native, "Runtime.evaluate", map[string]any{"expression": script, "userGesture": true}, nil)
	case *firefoxDriver:
		err = d.rpc.Call(ctx, "", "script.evaluate", map[string]any{
			"expression": script, "target": map[string]any{"context": p.ID}, "awaitPromise": false, "userActivation": true,
		}, nil)
	}
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
}

func evalString(t *testing.T, sess *Session, p *Page, script string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	var value json.RawMessage
	var err error
	switch d := sess.drv.(type) {
	case *chromiumDriver:
		var res struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
		}
		err = d.rpc.Call(ctx, p.native, "Runtime.evaluate", map[string]any{
			"expression": script, "awaitPromise": true, "returnByValue": true,
		}, &res)
		value = res.Result.Value
	case *firefoxDriver:
		var res struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
		}
		err = d.rpc.Call(ctx, "", "script.evaluate", map[string]any{
			"expression": script, "target": map[string]any{"context": p.ID}, "awaitPromise": true,
		}, &res)
		value = res.Result.Value
	}
	if err != nil {
		return "error: " + err.Error()
	}
	var out string
	if json.Unmarshal(value, &out) != nil {
		return string(value)
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestReopeningAnAddressDoesNotMakeItThePersonsOwn(t *testing.T) {
	r := newChromiumRig(t, nil)
	r.s.fwd.Isolate()
	r.d.mu.Lock()
	r.d.spare = append(r.d.spare, r.page, r.page)
	r.d.mu.Unlock()
	g, _ := r.s.fwd.Watch()

	if _, err := r.s.Reopen(context.Background(), "http://192.168.1.1/setup"); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	eventually(t, "the navigation", func() bool { return r.f.Called(testSession, "Page.navigate") })
	if g.IsTrusted("192.168.1.1") {
		t.Fatalf("an address a page left in a tab became trusted by restoring the tab: any page of the profile may now reach it")
	}
	if _, err := r.s.Open(context.Background(), "http://192.168.1.1/setup"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !g.IsTrusted("192.168.1.1") {
		t.Fatalf("an address the person typed is not theirs to reach")
	}
}

func TestPageIsReportedAsOpenedOnlyOnce(t *testing.T) {
	r := newChromiumRig(t, nil)
	popup := &Page{ID: "POPUP"}
	r.s.addPage(popup)
	r.s.pageOpened(popup)
	r.s.pageOpened(popup)
	r.d.mu.Lock()
	r.d.spare = append(r.d.spare, r.page)
	r.d.mu.Unlock()
	handed, err := r.s.Open(context.Background(), "")
	if err != nil || handed != r.page {
		t.Fatalf("Open = %v, %v", handed, err)
	}
	r.s.pageOpened(handed)
	r.rec.mu.Lock()
	defer r.rec.mu.Unlock()
	if len(r.rec.opened) != 1 || r.rec.opened[0] != popup {
		t.Fatalf("pages reported as opened by the browser = %d, want the popup once and never a page the application asked for", len(r.rec.opened))
	}
}

func newTestSession(t *testing.T, rec *recordedEvents) *Session {
	t.Helper()
	fwd, err := forward.Start(forward.Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fwd.Close)
	s := &Session{
		log:   netlog.New(""),
		fwd:   fwd,
		dir:   t.TempDir(),
		done:  make(chan struct{}),
		pages: make(map[string]*Page),
	}
	if rec != nil {
		s.events = rec.events()
	}
	return s
}

func TestConfigDirOfTheTestRunIsNotThePersonsOwn(t *testing.T) {
	if os.Getenv("RETE_LIVE_BROWSER") != "" {
		t.Skip("live runs isolate their data themselves")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Clean(os.TempDir())
	if !strings.HasPrefix(strings.ToLower(filepath.Clean(dir)), strings.ToLower(tmp)) {
		t.Fatalf("tests of this package write their diagnostic log and profiles under %s: it must be a temporary directory", dir)
	}
}
