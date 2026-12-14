package browser

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/internal/browser/embed"
	"rete/internal/browser/rpc/rpctest"
	"rete/pkg/har"
	"rete/pkg/urlbar"
)

type firefoxRig struct {
	f    *rpctest.Browser
	s    *Session
	d    *firefoxDriver
	rec  *recordedEvents
	page *Page
}

const testContext = "CTX-1"

func newFirefoxRig(t *testing.T, reply func(c rpctest.Call) (any, string)) *firefoxRig {
	t.Helper()
	r := &firefoxRig{f: rpctest.New(t, true), rec: &recordedEvents{}}
	r.f.SetReply(func(c rpctest.Call) (any, string) {
		if reply != nil {
			if res, fail := reply(c); res != nil || fail != "" {
				return res, fail
			}
		}
		switch c.Method {
		case "browsingContext.getTree":
			return map[string]any{"contexts": []any{map[string]any{"context": testContext, "url": urlbar.Blank, "parent": nil, "clientWindow": "WIN-1"}}}, ""
		case "network.addDataCollector":
			return map[string]any{"collector": "COL"}, ""
		}
		if reply != nil {
			return reply(c)
		}
		return nil, ""
	})
	r.s = newTestSession(t, r.rec)
	r.d = newFirefoxDriver(r.s)
	r.s.drv = r.d
	args, err := r.d.prepare()
	if err != nil {
		t.Fatal(err)
	}
	if args[0] != "-profile" || args[1] != r.s.dir {
		t.Fatalf("args = %v", args)
	}
	port := `{"ws_host":"127.0.0.1","ws_port":` + strings.TrimPrefix(r.f.Addr(), "127.0.0.1:") + `}`
	if err := os.WriteFile(filepath.Join(r.s.dir, firefoxPortFile), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.d.start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(r.d.disconnect)
	p, err := r.d.open(context.Background())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	r.page = p
	return r
}

func TestFirefoxProfileIsPreparedForEmbedding(t *testing.T) {
	r := newFirefoxRig(t, nil)
	css, err := os.ReadFile(filepath.Join(r.s.dir, "chrome", "userChrome.css"))
	if embed.Supported {
		if err != nil || !strings.Contains(string(css), "#navigator-toolbox") {
			t.Fatalf("userChrome.css = %q, %v", css, err)
		}
	} else if err == nil {
		t.Fatalf("userChrome.css hides the browser toolbar although the window is not embedded: %q", css)
	}
	prefs, err := os.ReadFile(filepath.Join(r.s.dir, "user.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`user_pref("toolkit.legacyUserProfileCustomizations.stylesheets", true);`,
		`user_pref("network.proxy.type", 1);`,
		`user_pref("network.proxy.http", "127.0.0.1");`,
		`user_pref("browser.link.open_newwindow", 3);`,
	} {
		if !strings.Contains(string(prefs), want) {
			t.Errorf("user.js lacks %s", want)
		}
	}
	port := r.s.fwd.Addr()[strings.LastIndexByte(r.s.fwd.Addr(), ':')+1:]
	if !strings.Contains(string(prefs), `user_pref("network.proxy.ssl_port", `+port+`);`) {
		t.Errorf("user.js does not point at the forwarder port %s", port)
	}
}

func TestFirefoxStartRegistersTheFirstWindowBeforeSubscribing(t *testing.T) {
	r := newFirefoxRig(t, nil)
	if r.page.ID != testContext {
		t.Fatalf("first page = %q", r.page.ID)
	}
	tree, sub := -1, -1
	for i, c := range r.f.Calls() {
		switch c.Method {
		case "browsingContext.getTree":
			tree = i
		case "session.subscribe":
			sub = i
		}
	}
	if tree < 0 || sub < 0 || tree > sub {
		t.Fatalf("getTree at %d, subscribe at %d: the first window must be known before events replay it", tree, sub)
	}
	r.f.Emit("", "browsingContext.contextCreated", map[string]any{"context": testContext, "url": urlbar.Blank, "parent": nil})
	r.f.Emit("", "browsingContext.load", map[string]any{"context": testContext, "url": "https://example.com/", "navigation": "N1"})
	eventually(t, "the load event", func() bool { return r.page.Info().URL == "https://example.com/" })
	r.rec.mu.Lock()
	defer r.rec.mu.Unlock()
	if len(r.rec.opened) != 0 {
		t.Errorf("the first window was reported as a popup")
	}
}

func TestFirefoxOpenCreatesATabWhateverTheEventOrder(t *testing.T) {
	var r *firefoxRig
	r = newFirefoxRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "browsingContext.create" {
			r.f.Write(map[string]any{"type": "event", "method": "browsingContext.contextCreated",
				"params": map[string]any{"context": "CTX-2", "url": urlbar.Blank, "parent": nil, "originalOpener": nil, "clientWindow": "WIN-1"}})
			return map[string]any{"context": "CTX-2"}, ""
		}
		return nil, ""
	})
	p, err := r.d.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "CTX-2" || r.s.page("CTX-2") != p {
		t.Fatalf("page = %+v", p)
	}
	for _, c := range r.f.Calls() {
		if c.Method == "browsingContext.create" && !strings.Contains(string(c.Params), `"type":"tab"`) {
			t.Errorf("create params = %s: a page must be a tab of the hosted window, never a new window", c.Params)
		}
	}
	r.rec.mu.Lock()
	defer r.rec.mu.Unlock()
	if len(r.rec.opened) != 0 {
		t.Errorf("a window asked for by open was reported as a popup")
	}
}

func TestFirefoxRecordsRequestWithBody(t *testing.T) {
	r := newFirefoxRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "network.getData" {
			if strings.Contains(string(c.Params), `"request"`) && strings.Contains(string(c.Params), `"dataType":"request"`) {
				return map[string]any{"bytes": map[string]any{"type": "string", "value": "a=1"}}, ""
			}
			return map[string]any{"bytes": map[string]any{"type": "string", "value": "<h1>hi</h1>"}}, ""
		}
		return nil, ""
	})
	const url = "https://example.com/form?x=1"
	req := map[string]any{"request": "REQ-1", "url": url, "method": "POST", "bodySize": 3,
		"headers": []any{map[string]any{"name": "Content-Type", "value": map[string]any{"type": "string", "value": "application/x-www-form-urlencoded"}}}}
	resp := map[string]any{"url": url, "protocol": "http/1.1", "status": 200, "statusText": "OK", "mimeType": "text/html", "bytesReceived": 240,
		"content": map[string]any{"size": 11},
		"headers": []any{map[string]any{"name": "Server", "value": map[string]any{"type": "string", "value": "test"}}}}
	r.f.Emit("", "network.beforeRequestSent", map[string]any{"context": testContext, "redirectCount": 0, "timestamp": 1796551200500, "request": req})
	r.f.Emit("", "network.responseStarted", map[string]any{"context": testContext, "redirectCount": 0, "request": req, "response": resp})
	r.f.Emit("", "network.responseCompleted", map[string]any{"context": testContext, "redirectCount": 0, "request": req, "response": resp})
	var e har.Entry
	eventually(t, "the body", func() bool {
		es := r.s.log.Snapshot().Entries
		if len(es) != 1 || es[0].Response.Content.Text == "" {
			return false
		}
		e = es[0]
		return true
	})
	if e.Request.Method != "POST" || e.Request.URL != url || e.Request.PostData.Text != "a=1" || e.Request.PostData.MimeType != "application/x-www-form-urlencoded" {
		t.Errorf("request = %+v", e.Request)
	}
	if e.Response.Status != 200 || e.Response.HTTPVersion != "http/1.1" || e.Response.Content.Text != "<h1>hi</h1>" || e.Response.BodySize != 240 {
		t.Errorf("response = %+v", e.Response)
	}
	if har.HeaderValue(e.Response.Headers, "server") != "test" || e.PageRef != testContext {
		t.Errorf("headers = %+v, pageref = %q", e.Response.Headers, e.PageRef)
	}
	if !strings.HasPrefix(e.StartedDateTime, "2026-12-06T") {
		t.Errorf("started = %q", e.StartedDateTime)
	}
}

func TestFirefoxRedirectHopsAndErrors(t *testing.T) {
	r := newFirefoxRig(t, nil)
	hop := func(n int, url string) map[string]any {
		return map[string]any{"context": testContext, "redirectCount": n, "request": map[string]any{"request": "REQ", "url": url, "method": "GET"}}
	}
	first := hop(0, "http://example.com/")
	r.f.Emit("", "network.beforeRequestSent", first)
	first["response"] = map[string]any{"status": 301, "statusText": "Moved", "headers": []any{
		map[string]any{"name": "Location", "value": map[string]any{"type": "string", "value": "https://example.com/"}}}}
	r.f.Emit("", "network.responseCompleted", first)
	second := hop(1, "https://example.com/")
	r.f.Emit("", "network.beforeRequestSent", second)
	second["errorText"] = "NS_ERROR_CONNECTION_REFUSED"
	r.f.Emit("", "network.fetchError", second)
	eventually(t, "both hops", func() bool {
		es := r.s.log.Snapshot().Entries
		return len(es) == 2 && es[0].Response.Status == 301 && es[1].Response.StatusText != ""
	})
	es := r.s.log.Snapshot().Entries
	if es[0].Response.RedirectURL != "https://example.com/" {
		t.Errorf("redirect = %+v", es[0].Response)
	}
	if es[1].Response.Status != 0 || es[1].Response.StatusText != "NS_ERROR_CONNECTION_REFUSED" {
		t.Errorf("failed hop = %+v", es[1].Response)
	}
}

func TestFirefoxSupersededNavigationDoesNotClearLoading(t *testing.T) {
	r := newFirefoxRig(t, nil)
	nav := func(method, id, url string) {
		r.f.Emit("", "browsingContext."+method, map[string]any{"context": testContext, "navigation": id, "url": url})
	}
	nav("navigationStarted", "N1", "https://example.com/a")
	nav("navigationStarted", "N2", "https://example.com/b")
	nav("navigationAborted", "N1", "https://example.com/a")
	nav("navigationCommitted", "N2", "https://example.com/b")
	eventually(t, "the second navigation to commit", func() bool { return r.page.Info().URL == "https://example.com/b" })
	if !r.page.Info().Loading {
		t.Fatalf("the page stopped loading because an older navigation ended")
	}
	nav("load", "N2", "https://example.com/b")
	eventually(t, "the load", func() bool { return !r.page.Info().Loading })

	r.f.Emit("", "browsingContext.contextDestroyed", map[string]any{"context": testContext, "parent": nil})
	eventually(t, "the page to close", func() bool { return r.rec.closedCount() == 1 })
}

func TestFirefoxTabsOpenedByThePageAreReportedButFramesAreNot(t *testing.T) {
	r := newFirefoxRig(t, nil)
	opener := testContext
	r.f.Emit("", "browsingContext.contextCreated", map[string]any{"context": "TAB", "url": urlbar.Blank, "parent": nil, "originalOpener": opener, "clientWindow": "WIN-1"})
	r.f.Emit("", "browsingContext.contextCreated", map[string]any{"context": "FRAME", "url": urlbar.Blank, "parent": testContext, "clientWindow": "WIN-1"})
	eventually(t, "the new tab to be reported", func() bool {
		r.rec.mu.Lock()
		defer r.rec.mu.Unlock()
		return len(r.rec.opened) == 1
	})
	r.f.Emit("", "browsingContext.load", map[string]any{"context": "TAB", "url": "https://example.com/new", "navigation": "N"})
	eventually(t, "events to drain", func() bool { return r.s.page("TAB") != nil && r.s.page("TAB").Info().URL == "https://example.com/new" })
	r.rec.mu.Lock()
	opened := r.rec.opened
	r.rec.mu.Unlock()
	if len(opened) != 1 || opened[0].ID != "TAB" || opened[0].Opener() != testContext {
		t.Fatalf("opened = %+v", opened)
	}
	if r.s.page("FRAME") != nil {
		t.Fatalf("a frame became a tab")
	}
}

func strayWindowRig(t *testing.T, address string) (*firefoxRig, func(method string) []string) {
	t.Helper()
	r := newFirefoxRig(t, func(c rpctest.Call) (any, string) {
		switch c.Method {
		case "browsingContext.getTree":
			if strings.Contains(string(c.Params), `"OTHER"`) {
				return map[string]any{"contexts": []any{map[string]any{"context": "OTHER", "url": address, "parent": nil, "clientWindow": "WIN-2"}}}, ""
			}
		case "browsingContext.create":
			return map[string]any{"context": "FOLDED"}, ""
		}
		return nil, ""
	})
	calls := func(method string) (out []string) {
		for _, c := range r.f.Calls() {
			if c.Method == method {
				out = append(out, string(c.Params))
			}
		}
		return out
	}
	r.f.Emit("", "browsingContext.contextCreated", map[string]any{"context": "OTHER", "url": urlbar.Blank, "parent": nil, "originalOpener": nil, "clientWindow": "WIN-2"})
	eventually(t, "the window to be closed", func() bool {
		for _, params := range calls("browsingContext.close") {
			if strings.Contains(params, `"OTHER"`) {
				return true
			}
		}
		return false
	})
	return r, calls
}

func openedPages(r *firefoxRig) []*Page {
	r.rec.mu.Lock()
	defer r.rec.mu.Unlock()
	return append([]*Page(nil), r.rec.opened...)
}

func TestFirefoxWindowOpenedByTheBrowserBecomesATab(t *testing.T) {
	r, calls := strayWindowRig(t, "https://example.com/in-a-window")
	eventually(t, "the tab that replaces the window", func() bool { return len(openedPages(r)) == 1 })
	if got := openedPages(r)[0].ID; got != "FOLDED" {
		t.Fatalf("the reported tab is %q, want the one created in the main window", got)
	}
	if r.s.page("OTHER") != nil {
		t.Fatal("the page of the other window is kept as a tab")
	}
	navigated := false
	for _, params := range calls("browsingContext.navigate") {
		if strings.Contains(params, `"FOLDED"`) && strings.Contains(params, "https://example.com/in-a-window") {
			navigated = true
		}
	}
	if !navigated {
		t.Fatalf("the tab was not pointed at the address of the window: %v", calls("browsingContext.navigate"))
	}
}

func TestFirefoxEmptyWindowOpenedByTheBrowserBecomesABlankTab(t *testing.T) {
	for _, address := range []string{urlbar.Blank, "about:home", "about:newtab"} {
		r, calls := strayWindowRig(t, address)
		eventually(t, "the tab that replaces the window", func() bool { return len(openedPages(r)) == 1 })
		if got := calls("browsingContext.navigate"); len(got) != 0 {
			t.Fatalf("%s: the blank tab was navigated: %v", address, got)
		}
	}
}

func TestFirefoxPrivateWindowIsClosedWithoutATab(t *testing.T) {
	r, calls := strayWindowRig(t, "about:privatebrowsing")
	r.f.Emit("", "browsingContext.contextCreated", map[string]any{"context": "MARK", "url": urlbar.Blank, "parent": nil, "originalOpener": testContext, "clientWindow": "WIN-1"})
	eventually(t, "a later tab to be reported", func() bool { return len(openedPages(r)) == 1 })
	if got := openedPages(r)[0].ID; got != "MARK" {
		t.Fatalf("a private window turned into the ordinary tab %q", got)
	}
	if got := calls("browsingContext.create"); len(got) != 0 {
		t.Fatalf("a tab was created for a private window: %v", got)
	}
}

func TestFirefoxActivateAndShowing(t *testing.T) {
	state := "hidden"
	r := newFirefoxRig(t, func(c rpctest.Call) (any, string) {
		if c.Method == "script.evaluate" {
			return map[string]any{"type": "success", "result": map[string]any{"type": "string", "value": state}}, ""
		}
		return nil, ""
	})
	if on, err := r.d.showing(context.Background(), r.page); err != nil || on {
		t.Fatalf("showing = %v, %v for a hidden tab", on, err)
	}
	state = "visible"
	if on, err := r.d.showing(context.Background(), r.page); err != nil || !on {
		t.Fatalf("showing = %v, %v for a visible tab", on, err)
	}
	if err := r.d.activate(context.Background(), r.page); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range r.f.Calls() {
		found = found || c.Method == "browsingContext.activate"
	}
	if !found {
		t.Fatalf("activation was not sent to the browser")
	}
}

func TestFirefoxOwnPagesAreToldFromTheWeb(t *testing.T) {
	for _, u := range []string{"about:addons", "about:config", "ABOUT:preferences"} {
		if !internalURL(u) {
			t.Errorf("%s is not seen as a page of the browser", u)
		}
	}
	for _, u := range []string{"about:blank", "", "https://example.com/about:addons", "http://about/"} {
		if internalURL(u) {
			t.Errorf("%s is seen as a page of the browser", u)
		}
	}
	if firefoxScheme(SchemeDark) != 0 || firefoxScheme(SchemeLight) != 1 || firefoxScheme(SchemeAuto) != 2 {
		t.Errorf("colour schemes map to the wrong setting values")
	}
}

func createdContext(id, window string) map[string]any {
	return map[string]any{"type": "event", "method": "browsingContext.contextCreated",
		"params": map[string]any{"context": id, "url": urlbar.Blank, "parent": nil, "originalOpener": nil, "clientWindow": window}}
}

func TestFirefoxConcurrentCreateAnnouncesOnce(t *testing.T) {
	var r *firefoxRig
	var mu sync.Mutex
	n := 1
	r = newFirefoxRig(t, func(c rpctest.Call) (any, string) {
		if c.Method != "browsingContext.create" {
			return nil, ""
		}
		mu.Lock()
		n++
		id := "CTX-" + strconv.Itoa(n)
		first := n == 2
		mu.Unlock()
		if first {
			time.Sleep(150 * time.Millisecond)
		}
		r.f.Write(createdContext(id, "WIN-1"))
		if !first {
			time.Sleep(50 * time.Millisecond)
		}
		return map[string]any{"context": id}, ""
	})
	var wg sync.WaitGroup
	pages := make([]*Page, 2)
	for i := range pages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := r.d.create(context.Background(), i == 1)
			if err != nil {
				t.Error(err)
			}
			pages[i] = p
		}()
	}
	wg.Wait()
	time.Sleep(100 * time.Millisecond)
	if pages[0] == nil || pages[1] == nil || pages[0] == pages[1] {
		t.Fatalf("created pages = %v", pages)
	}
	if got := openedPages(r); len(got) != 0 {
		t.Fatalf("a tab asked for by the application was also reported as opened by the browser: %q", got[0].ID)
	}
}

func TestFirefoxTabOpenedDuringCreateIsStillAnnounced(t *testing.T) {
	var r *firefoxRig
	r = newFirefoxRig(t, func(c rpctest.Call) (any, string) {
		if c.Method != "browsingContext.create" {
			return nil, ""
		}
		r.f.Write(createdContext("THEIRS", "WIN-1"))
		r.f.Write(createdContext("OURS", "WIN-1"))
		time.Sleep(50 * time.Millisecond)
		return map[string]any{"context": "OURS"}, ""
	})
	p, err := r.d.open(context.Background())
	if err != nil || p.ID != "OURS" {
		t.Fatalf("open = %v, %v", p, err)
	}
	eventually(t, "the tab the person opened meanwhile to be reported", func() bool { return len(openedPages(r)) == 1 })
	time.Sleep(50 * time.Millisecond)
	if got := openedPages(r); len(got) != 1 || got[0].ID != "THEIRS" {
		t.Fatalf("reported tabs = %v", got)
	}
}

func TestFirefoxOpenSkipsDestroyedSpare(t *testing.T) {
	var r *firefoxRig
	var mu sync.Mutex
	n := 1
	r = newFirefoxRig(t, func(c rpctest.Call) (any, string) {
		if c.Method != "browsingContext.create" {
			return nil, ""
		}
		mu.Lock()
		defer mu.Unlock()
		n++
		return map[string]any{"context": "CTX-" + strconv.Itoa(n)}, ""
	})
	if err := r.d.closePage(context.Background(), r.page); err != nil {
		t.Fatal(err)
	}
	r.d.mu.Lock()
	spare := len(r.d.spare)
	r.d.mu.Unlock()
	if spare != 1 || r.s.page("CTX-2") == nil {
		t.Fatalf("closing the last tab kept %d spare tabs", spare)
	}
	r.f.Emit("", "browsingContext.contextDestroyed", map[string]any{"context": "CTX-2", "parent": nil})
	eventually(t, "the spare tab to be closed", func() bool { return r.s.page("CTX-2") == nil })
	p, err := r.d.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p.Info().Closed || p.ID != "CTX-3" {
		t.Fatalf("open handed out %q (closed=%v), want a new tab instead of the one that was closed in the browser", p.ID, p.Info().Closed)
	}
}
