package browser

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"rete/internal/persist"
)

// TestLiveTabs puts a real browser through what a person does with it: many
// tabs on different sites, switching between them, going back and forth,
// reloading, closing tabs in the middle, the browser's own settings and
// extension pages, and opening everything again. The browser must survive
// all of it, hosted and never on the desktop. Runs only when
// RETE_LIVE_BROWSER names the engine.
func TestLiveTabs(t *testing.T) {
	kind := EngineKind(os.Getenv("RETE_LIVE_BROWSER"))
	if kind == "" {
		t.Skip("set RETE_LIVE_BROWSER=chrome|edge|firefox to run")
	}
	if _, ok := Find(kind); !ok {
		t.Skipf("%s is not installed", kind)
	}
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	prof := NewProfile("tabs", 0)
	prof.Engine = kind
	log := NewNetLog(JournalPath(prof.ID))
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
		{"https://www.wikipedia.org/", "wikipedia.org"},
		{"https://www.iana.org/", "iana.org"},
		{"https://developer.mozilla.org/en-US/", "developer.mozilla.org"},
		{"https://github.com/", "github.com"},
		{"https://www.w3.org/", "w3.org"},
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

	// Switching, back and forth and quickly.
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

	// Navigation inside a tab: somewhere else, back, forward, reload.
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

	// Tabs closed from the middle and from the ends, while others load.
	loading, err := sess.Open(context.Background(), "https://www.wikipedia.org/wiki/Special:Random")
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

	// The browser's own pages.
	settings := map[EngineKind]string{EngineChrome: "chrome://settings/", EngineEdge: "edge://settings/", EngineFirefox: "about:preferences"}[kind]
	for _, own := range []string{settings, kind.ExtensionsURL()} {
		p, err := sess.Open(context.Background(), own)
		if err != nil {
			t.Fatalf("open %s: %v", own, err)
		}
		waitFor(t, own+" to show", func() bool { return strings.HasPrefix(p.Info().URL, strings.TrimSuffix(own, "/")) && !p.Info().Loading })
		time.Sleep(700 * time.Millisecond)
		alive("with " + own + " open")
		// Away from it and back to a site in the same tab.
		if err := sess.Navigate(p, "https://example.com/?after"); err != nil {
			t.Fatalf("navigate away from %s: %v", own, err)
		}
		waitFor(t, "a site after "+own, loaded(p, "example.com"))
		closePage(p)
	}
	alive("after the browser's own pages")

	// A page that opens tabs and windows of its own.
	opener := rest[0]
	evalInPage(t, sess, opener, "window.open('https://example.com/?a', '_blank'); 1")
	evalInPage(t, sess, opener, "window.open('https://example.org/?b', '_blank', 'width=400,height=300'); 1")
	time.Sleep(3 * time.Second)
	alive("after a page opened tabs")

	// Everything closed, then the browser used again.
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
	if EmbedSupported && (onScreen != 0 || taskbar != 0) {
		t.Errorf("a browser window of its own was on the desktop in %d and in the taskbar in %d of %d samples: %v", onScreen, taskbar, samples, watch.notes)
	}
	log.Close()
	t.Logf("%d requests recorded, %d window samples", log.Len(), samples)
}
