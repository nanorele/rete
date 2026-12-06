package browser

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/persist"
)

// TestLiveSession drives a real installed browser end to end, hosted in a
// window that is never shown. It launches real browser processes, so it only
// runs when RETE_LIVE_BROWSER names the engine to use (chrome, edge or
// firefox).
//
// Besides the session itself it checks the property the hosting exists for:
// from launch to exit, no browser window of its own ever becomes visible.
func TestLiveSession(t *testing.T) {
	kind := EngineKind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	// The profile starts behind an authenticating proxy: everything the
	// browser loads has to come through it.
	upstream := newHTTPUpstream(t, "eva", "s3cret")
	prof := NewProfile("live", 0)
	prof.Engine = kind
	prof.Proxy = upstream.proxy(t)
	log := NewNetLog(JournalPath(prof.ID))
	host := newTestHost(t)
	// Every process started from here on descends from this one, the browser
	// included, so watching our own process tree covers the browser from the
	// instant it is launched.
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
	if EmbedSupported {
		if sess.View() == nil {
			t.Fatalf("the browser was not hosted")
		}
		if !sess.View().caughtUnseen() {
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

	viaProxy := upstream.tunnels.Load()
	if viaProxy == 0 {
		t.Fatalf("the page loaded without going through the profile's proxy")
	}

	// A page that goes off screen for a while is told so, and told again
	// when it is back: a browser left to believe it is on screen comes back
	// with stale content.
	if v := sess.View(); v != nil {
		const state = "document.visibilityState"
		// The application places the view on every frame, which is also
		// what measures the browser's frame around the page.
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
			// Firefox does not tell a page that its window was hidden.
			time.Sleep(500 * time.Millisecond)
			t.Logf("off screen, the page counts as %s", evalString(t, sess, page, state))
		}
		v.SetVisible(true)
		waitFor(t, "the page to learn it is back", shown("visible"))
		// Covered for a moment, by a menu, it carries on as it was.
		v.SetVisible(false)
		time.Sleep(300 * time.Millisecond)
		if got := evalString(t, sess, page, state); got != "visible" {
			t.Errorf("a page that is only covered was told it is %s", got)
		}
		v.SetVisible(true)
	}

	// Pages are told the colour scheme the application is in, whatever the
	// system setting is, and follow when it changes.
	const darkQuery = "String(matchMedia('(prefers-color-scheme: dark)').matches)"
	if got := evalString(t, sess, page, darkQuery); got != "true" {
		t.Errorf("prefers-color-scheme: dark = %s after a dark start", got)
	}
	sess.SetColorScheme(SchemeLight)
	waitFor(t, "the page to switch to the light scheme", func() bool {
		return evalString(t, sess, page, darkQuery) == "false"
	})

	// An isolated profile denies the devices of the computer to every site
	// without asking.
	for _, name := range []string{"geolocation", "camera", "microphone", "notifications"} {
		state := evalString(t, sess, page, "navigator.permissions.query({name:'"+name+"'}).then(s => s.state, e => 'error: ' + e.message)")
		switch {
		case strings.HasPrefix(state, "error"):
			// Not every browser lets a page ask about every permission.
			t.Logf("permission %s cannot be queried: %s", name, state)
		case state != "denied":
			t.Errorf("permission %s = %q in an isolated profile, want denied", name, state)
		}
	}
	if kind == EngineFirefox {
		// A Firefox profile comes with a content blocker.
		const tracker = "fetch('https://www.googletagmanager.com/gtm.js?id=GTM-RETE', {mode:'no-cors'}).then(() => 'loaded', () => 'blocked')"
		waitFor(t, "the content blocker to stop a tracker request", func() bool {
			return evalString(t, sess, page, tracker) == "blocked"
		})
	}
	// Nor can a site reach a server on the computer itself.
	var probes atomic.Int64
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write([]byte("<title>local</title>local"))
	}))
	defer local.Close()
	// The page gets an answer either way, from the forwarder if not from
	// the server: what counts is whether the server was asked.
	_ = evalString(t, sess, page, "fetch('"+local.URL+"/probe', {mode:'no-cors'}).then(() => 'answered', e => 'failed: ' + e.message)")
	_ = evalString(t, sess, page, "fetch('"+strings.Replace(local.URL, "127.0.0.1", "localhost", 1)+"/probe', {mode:'no-cors'}).then(() => 'answered', e => 'failed: ' + e.message)")
	if n := probes.Load(); n != 0 {
		t.Errorf("a public page reached a server on this computer (%d requests)", n)
	}

	// A tab the page opens on its own is reported, with a link back to its
	// opener, and lives in the same hosted window.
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
	// It was requested once, not once per window it passed through.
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

	// A popup window keeps its connection to the page that opened it: it is
	// hosted as it is.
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

	// What the person types into the address bar is theirs to reach, a
	// server on this computer included.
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

	// The browser's own page for managing extensions opens like any other.
	ext, err := sess.Open(context.Background(), kind.ExtensionsURL())
	if err != nil {
		t.Fatalf("open the extensions page: %v", err)
	}
	waitFor(t, "the extensions page to load", func() bool {
		i := ext.Info()
		return (strings.Contains(i.URL, "extensions") || strings.Contains(i.URL, "addons")) && !i.Loading
	})
	if d, ok := sess.drv.(*firefoxDriver); ok {
		// Firefox reports little about its own pages: ask it what the tab
		// shows.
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
	// Tabs are switched inside the one hosted window.
	if err := sess.Activate(page); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if v := sess.View(); v != nil && kind.Chromium() {
		// A page brought back in front knows it is on display again, and
		// the one it replaced that it is not.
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

	// Switching the profile to a direct connection takes effect on the
	// running browser: nothing more goes through the proxy.
	sess.SetProxy(Proxy{})
	// Connections that were being set up through the proxy at that instant
	// are aborted; give the proxy a moment to notice before counting.
	time.Sleep(300 * time.Millisecond)
	viaProxy = upstream.tunnels.Load()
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

	if got := upstream.tunnels.Load(); got != viaProxy {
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
	// Counted once the browser is gone: a request may still finish while it
	// is shutting down.
	n := log.Len()
	samples, onScreen, taskbar := watch.finish()
	if EmbedSupported {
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

	reloaded := NewNetLog(JournalPath(prof.ID))
	reloaded.Load()
	if got := reloaded.Len(); got == 0 || got > n {
		t.Fatalf("journal reloaded %d entries, had %d in memory", got, n)
	}
	t.Logf("journal: %d entries in memory, %d persisted", n, reloaded.Len())
}

// evalInPage runs a script in a page as if the person had triggered it, which
// is what lets it open a window past the popup blocker.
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

// evalString runs a script in a page and returns its value, which must be a
// string or a promise of one.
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
