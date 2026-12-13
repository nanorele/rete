package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"rete/internal/har"
)

const firefoxPortFile = "WebDriverBiDiServer.json"

// firefoxDriver drives Firefox over WebDriver BiDi. Firefox has no chromeless
// window mode, so the profile carries a userChrome.css that collapses the
// toolbars and leaves only the page. Pages are tabs of the one window, and
// the profile is set up so that links and popups open tabs as well.
type firefoxDriver struct {
	s   *Session
	rpc *rpcConn
	rec *recorder
	sem chan struct{}

	mu        sync.Mutex
	spare     []*Page
	creating  bool
	window    string
	collector string
	bodies    bool
	// system is the browsing context of the browser's own window.
	system string
}

func newFirefoxDriver(s *Session) *firefoxDriver {
	return &firefoxDriver{
		s:   s,
		rec: newRecorder(s.log),
		sem: make(chan struct{}, bodyFetchers),
	}
}

// firefoxEnv is what Firefox is started with besides its arguments. System
// access lets the session reach the browser's own settings, which is how the
// colour scheme of pages is changed while it runs.
var firefoxEnv = []string{"MOZ_REMOTE_ALLOW_SYSTEM_ACCESS=1"}

const firefoxUserChrome = `/* Written by Rete: the page is hosted inside the Explorer tab, which
   provides its own tab strip and address bar. */
:root { --chrome-content-separator-color: transparent !important; }
#navigator-toolbox { visibility: collapse !important; border: none !important; min-height: 0 !important; max-height: 0 !important; }
#sidebar-box, #sidebar-splitter, #sidebar-main { display: none !important; }
`

func (d *firefoxDriver) prepare() ([]string, error) {
	dir := d.s.dir
	_ = os.Remove(filepath.Join(dir, firefoxPortFile))
	if err := os.MkdirAll(filepath.Join(dir, "chrome"), privateDir); err != nil {
		return nil, err
	}
	userChrome := filepath.Join(dir, "chrome", "userChrome.css")
	if EmbedSupported || d.s.view != nil {
		if err := os.WriteFile(userChrome, []byte(firefoxUserChrome), privateFile); err != nil {
			return nil, err
		}
	} else {
		_ = os.Remove(userChrome)
	}
	port := d.s.fwd.Port()
	type pref = struct {
		name  string
		value any
	}
	prefs := []pref{
		{"toolkit.legacyUserProfileCustomizations.stylesheets", true},
		{"browser.shell.checkDefaultBrowser", false},
		{"browser.aboutwelcome.enabled", false},
		{"browser.startup.homepage_override.mstone", "ignore"},
		{"browser.startup.page", 0},
		{"browser.startup.homepage", BlankURL},
		{"browser.newtabpage.enabled", false},
		{"browser.tabs.inTitlebar", titlebarPref(d.s.view)},
		{"browser.tabs.warnOnClose", false},
		{"browser.warnOnQuit", false},
		{"browser.sessionstore.resume_from_crash", false},
		{"browser.link.open_newwindow", 3},
		{"browser.link.open_newwindow.restriction", 0},
		{"datareporting.policy.dataSubmissionEnabled", false},
		{"datareporting.policy.dataSubmissionPolicyBypassNotification", true},
		{"toolkit.telemetry.reportingpolicy.firstRun", false},
		{"remote.prefs.recommended", false},
		{"network.proxy.type", 1},
		{"network.proxy.http", "127.0.0.1"},
		{"network.proxy.http_port", port},
		{"network.proxy.ssl", "127.0.0.1"},
		{"network.proxy.ssl_port", port},
		{"network.proxy.share_proxy_settings", true},
		{"network.proxy.no_proxies_on", ""},
		{"signon.management.page.breach-alerts.enabled", false},
		{"layout.css.prefers-color-scheme.content-override", firefoxScheme(d.s.scheme())},
		// Extensions placed in the profile by the application are enabled
		// without asking: nobody else writes there.
		{"extensions.autoDisableScopes", 0},
		{"extensions.startupScanScopes", 1},
		// Extensions start with the browser instead of after its window was
		// first drawn: a content blocker is there for the first request,
		// and a window that is hosted may not be drawn for a while.
		{"extensions.webextensions.background-delayed-startup", false},
		// Firefox counts the runs that ended before it considered itself
		// started, and after a few restarts itself in Troubleshoot Mode:
		// the process that was launched exits and another one takes over,
		// which cannot be hosted. Short runs are ordinary here (a setting
		// changed twice, the application closed right after it opened), so
		// the count is cleared and the reaction to it switched off.
		{"toolkit.startup.max_resumed_crashes", -1},
		{"toolkit.startup.recent_crashes", 0},
	}
	for name, value := range firefoxQuiet {
		prefs = append(prefs, pref{name, value})
	}
	prefs = append(prefs, firefoxGuards(d.s.Profile, d.s.fwd.Isolated())...)
	seedBlocker(d.s)
	var b strings.Builder
	b.WriteString("// Written by Rete on every launch. Edits are overwritten.\n")
	for _, p := range prefs {
		v, _ := json.Marshal(p.value)
		fmt.Fprintf(&b, "user_pref(%q, %s);\n", p.name, v)
	}
	if err := os.WriteFile(filepath.Join(dir, "user.js"), []byte(b.String()), privateFile); err != nil {
		return nil, err
	}
	return []string{"-profile", dir, "-no-remote", "-new-instance", "--remote-debugging-port", "0", BlankURL}, nil
}

func (d *firefoxDriver) endpoint(ctx context.Context) (string, error) {
	path := filepath.Join(d.s.dir, firefoxPortFile)
	for {
		if data, err := os.ReadFile(path); err == nil {
			var info struct {
				Host string `json:"ws_host"`
				Port int    `json:"ws_port"`
			}
			if json.Unmarshal(data, &info) == nil && info.Port > 0 {
				if info.Host == "" {
					info.Host = "127.0.0.1"
				}
				return "ws://" + net.JoinHostPort(info.Host, strconv.Itoa(info.Port)) + "/session", nil
			}
		}
		select {
		case <-ctx.Done():
			return "", errors.New("the browser did not open its remote control port")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

type bidiContext struct {
	Context        string  `json:"context"`
	URL            string  `json:"url"`
	Parent         *string `json:"parent"`
	OriginalOpener *string `json:"originalOpener"`
	ClientWindow   string  `json:"clientWindow"`
}

func (d *firefoxDriver) start(ctx context.Context) error {
	// The address is read again after a failed attempt: a browser that
	// restarts itself on the way up announces one, goes away, and its
	// successor announces another.
	var rpc *rpcConn
	for {
		url, err := d.endpoint(ctx)
		if err != nil {
			return err
		}
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		rpc, err = dialRPC(attempt, url, d.onEvent)
		cancel()
		if err == nil {
			break
		}
		Logf("%s: connection attempt failed: %v", d.s.tag(), err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("connect to the browser: %w", err)
		case <-d.s.done:
			return ErrSessionClosed
		case <-time.After(250 * time.Millisecond):
		}
	}
	d.rpc = rpc
	go func() {
		<-rpc.Done()
		d.s.connectionLost()
	}()
	// Dialogs opened by a page must stay on screen for the person to answer:
	// the default for a remote session is to dismiss them.
	caps := map[string]any{"capabilities": map[string]any{"alwaysMatch": map[string]any{
		"unhandledPromptBehavior": map[string]any{"default": "ignore"},
	}}}
	if err := rpc.Call(ctx, "", "session.new", caps, nil); err != nil {
		Logf("%s: session.new failed: %v", d.s.tag(), err)
		return err
	}
	// The windows the browser came up with are registered before subscribing:
	// subscribing replays a contextCreated event for each of them, and those
	// must find the page already known instead of looking like popups.
	var tree struct {
		Contexts []bidiContext `json:"contexts"`
	}
	// The browser answers before its window has a tab when it comes up
	// slowly, as it does on a large profile or right after it cleared its
	// caches. A tab asked for at that moment is never created, so the one
	// the browser starts with is waited for.
	for {
		if err := rpc.Call(ctx, "", "browsingContext.getTree", map[string]any{"maxDepth": 0}, &tree); err != nil {
			return err
		}
		if len(tree.Contexts) > 0 {
			break
		}
		select {
		case <-ctx.Done():
			return errors.New("the browser did not open its first tab")
		case <-d.s.done:
			return ErrSessionClosed
		case <-time.After(100 * time.Millisecond):
		}
	}
	d.mu.Lock()
	for _, c := range tree.Contexts {
		if d.s.page(c.Context) != nil {
			continue
		}
		if d.window == "" {
			d.window = c.ClientWindow
		}
		p := d.newPage(c)
		d.spare = append(d.spare, p)
	}
	d.mu.Unlock()
	events := []string{
		"network.beforeRequestSent", "network.responseStarted", "network.responseCompleted", "network.fetchError",
		"browsingContext.contextCreated", "browsingContext.contextDestroyed",
		"browsingContext.navigationStarted", "browsingContext.navigationCommitted",
		"browsingContext.fragmentNavigated", "browsingContext.historyUpdated",
		"browsingContext.domContentLoaded", "browsingContext.load",
		"browsingContext.navigationFailed", "browsingContext.navigationAborted",
	}
	if err := rpc.Call(ctx, "", "session.subscribe", map[string]any{"events": events}, nil); err != nil {
		if err := rpc.Call(ctx, "", "session.subscribe", map[string]any{"events": []string{"network", "browsingContext"}}, nil); err != nil {
			return err
		}
	}
	var col struct {
		Collector string `json:"collector"`
	}
	for _, types := range [][]string{{"request", "response"}, {"response"}} {
		if rpc.Call(ctx, "", "network.addDataCollector", map[string]any{
			"dataTypes": types, "maxEncodedDataSize": MaxBodyBytes,
		}, &col) == nil && col.Collector != "" {
			d.mu.Lock()
			d.collector = col.Collector
			d.bodies = len(types) == 2
			d.mu.Unlock()
			break
		}
	}
	return nil
}

func (d *firefoxDriver) newPage(c bidiContext) *Page {
	p := &Page{ID: c.Context}
	p.info.URL = c.URL
	p.info.CanBack, p.info.CanForward = true, true
	if c.OriginalOpener != nil {
		p.opener = *c.OriginalOpener
	}
	d.s.addPage(p)
	return p
}

func (d *firefoxDriver) open(ctx context.Context) (*Page, error) {
	d.mu.Lock()
	if len(d.spare) > 0 {
		p := d.spare[0]
		d.spare = d.spare[1:]
		d.mu.Unlock()
		return p, nil
	}
	d.mu.Unlock()
	return d.create(ctx, false)
}

// create opens a blank tab, in front of the others or behind them.
func (d *firefoxDriver) create(ctx context.Context, background bool) (*Page, error) {
	d.mu.Lock()
	d.creating = true
	d.mu.Unlock()
	var res struct {
		Context string `json:"context"`
	}
	if !background {
		d.s.view.keepActive()
	}
	err := d.rpc.Call(ctx, "", "browsingContext.create", map[string]any{"type": "tab", "background": background}, &res)
	// The event announcing the new context races with the reply. Whichever
	// side takes the lock first registers the page; the other one finds it.
	d.mu.Lock()
	defer d.mu.Unlock()
	d.creating = false
	if err != nil {
		return nil, err
	}
	if p := d.s.page(res.Context); p != nil {
		return p, nil
	}
	return d.newPage(bidiContext{Context: res.Context, URL: BlankURL}), nil
}

const foldTimeout = 8 * time.Second

func (d *firefoxDriver) fold(c bidiContext) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	address := c.URL
	for try := 0; try < 6 && IsBlank(address); try++ {
		select {
		case <-d.s.done:
			return
		case <-time.After(50 * time.Millisecond):
		}
		var tree struct {
			Contexts []bidiContext `json:"contexts"`
		}
		if err := d.rpc.Call(ctx, "", "browsingContext.getTree", map[string]any{"root": c.Context, "maxDepth": 0}, &tree); err != nil {
			break
		}
		for _, cur := range tree.Contexts {
			if cur.Context == c.Context {
				address = cur.URL
			}
		}
	}
	if err := d.rpc.Call(ctx, "", "browsingContext.close", map[string]any{"context": c.Context}, nil); err != nil {
		Logf("%s: a window the browser opened on its own could not be closed: %v", d.s.tag(), err)
		return
	}
	lower := strings.ToLower(address)
	if strings.HasPrefix(lower, "about:privatebrowsing") {
		Logf("%s: a private window the browser opened on its own was closed", d.s.tag())
		return
	}
	d.s.view.Focus()
	cctx, stop := context.WithTimeout(ctx, foldTimeout)
	p, err := d.create(cctx, false)
	stop()
	if err != nil {
		Logf("%s: a window the browser opened on its own was closed, a tab in its place failed: %v", d.s.tag(), err)
		return
	}
	if !IsBlank(address) && lower != "about:home" && lower != "about:newtab" {
		if err := d.navigate(ctx, p, address); err != nil {
			Logf("%s: the tab that replaced a window could not be pointed at its address: %v", d.s.tag(), err)
		}
	}
	Logf("%s: a window the browser opened on its own was turned into a tab", d.s.tag())
	d.s.pageOpened(p)
}

func (d *firefoxDriver) activate(ctx context.Context, p *Page) error {
	d.s.view.keepActive()
	return d.rpc.Call(ctx, "", "browsingContext.activate", map[string]any{"context": p.ID}, nil)
}

func (d *firefoxDriver) showing(ctx context.Context, p *Page) (bool, error) {
	var res struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	err := d.rpc.Call(ctx, "", "script.evaluate", map[string]any{
		"expression": "document.visibilityState", "target": map[string]any{"context": p.ID}, "awaitPromise": false,
	}, &res)
	return res.Result.Value == "visible", err
}

func (d *firefoxDriver) navigate(ctx context.Context, p *Page, url string) error {
	if internalURL(url) {
		return d.navigateInternal(ctx, p, url)
	}
	return d.rpc.Call(ctx, "", "browsingContext.navigate", map[string]any{"context": p.ID, "url": url, "wait": "none"}, nil)
}

func (d *firefoxDriver) reload(ctx context.Context, p *Page) error {
	return d.rpc.Call(ctx, "", "browsingContext.reload", map[string]any{"context": p.ID, "wait": "none"}, nil)
}

func (d *firefoxDriver) stop(ctx context.Context, p *Page) error {
	return d.rpc.Call(ctx, "", "script.evaluate", map[string]any{
		"expression": "window.stop()", "target": map[string]any{"context": p.ID}, "awaitPromise": false,
	}, nil)
}

func (d *firefoxDriver) traverse(ctx context.Context, p *Page, delta int) error {
	err := d.rpc.Call(ctx, "", "browsingContext.traverseHistory", map[string]any{"context": p.ID, "delta": delta}, nil)
	var rerr *rpcError
	if errors.As(err, &rerr) {
		return nil
	}
	return err
}

func (d *firefoxDriver) closePage(ctx context.Context, p *Page) error {
	// The browser's window lives as long as it has a tab, and the browser
	// does not close the last one. A blank tab takes its place first, kept
	// for the next page that is asked for.
	d.mu.Lock()
	for i, sp := range d.spare {
		if sp == p {
			d.spare = append(d.spare[:i], d.spare[i+1:]...)
			break
		}
	}
	last := len(d.spare) == 0 && d.s.pageCount() <= 1
	d.mu.Unlock()
	if last {
		if blank, err := d.create(ctx, true); err == nil {
			d.mu.Lock()
			d.spare = append(d.spare, blank)
			d.mu.Unlock()
		}
	}
	return d.rpc.Call(ctx, "", "browsingContext.close", map[string]any{"context": p.ID}, nil)
}

// firefoxScheme is the value of the setting that overrides the colour scheme
// pages see.
func firefoxScheme(c ColorScheme) int {
	switch c {
	case SchemeDark:
		return 0
	case SchemeLight:
		return 1
	}
	return 2
}

// systemEval runs a script on the browser's own, privileged side: in the
// window that holds the tabs. That is where its settings and its internal
// pages are within reach.
func (d *firefoxDriver) systemEval(ctx context.Context, script string) (string, error) {
	d.mu.Lock()
	system := d.system
	d.mu.Unlock()
	if system == "" {
		var tree struct {
			Contexts []bidiContext `json:"contexts"`
		}
		if err := d.rpc.Call(ctx, "", "browsingContext.getTree", map[string]any{"maxDepth": 0, "moz:scope": "chrome"}, &tree); err != nil {
			return "", err
		}
		if len(tree.Contexts) == 0 {
			return "", errors.New("the browser gave no access to its own side")
		}
		system = tree.Contexts[0].Context
		d.mu.Lock()
		d.system = system
		d.mu.Unlock()
	}
	var res struct {
		Type   string `json:"type"`
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	err := d.rpc.Call(ctx, "", "script.evaluate", map[string]any{
		"expression": script, "target": map[string]any{"context": system}, "awaitPromise": false,
	}, &res)
	if err != nil {
		d.mu.Lock()
		d.system = ""
		d.mu.Unlock()
		return "", err
	}
	if res.Type == "exception" {
		return "", fmt.Errorf("the browser refused the request: %s", res.Exception.Text)
	}
	var out string
	_ = json.Unmarshal(res.Result.Value, &out)
	return out, nil
}

// applyScheme changes the setting in the running browser. There is no
// command for it: it is done from the browser's own side.
func (d *firefoxDriver) applyScheme(ctx context.Context) error {
	_, err := d.systemEval(ctx, fmt.Sprintf(`Services.prefs.setIntPref("layout.css.prefers-color-scheme.content-override", %d)`, firefoxScheme(d.s.scheme())))
	return err
}

// internalURL reports whether a URL is one of the browser's own pages, such
// as the extensions manager. Those cannot be navigated to from outside.
func internalURL(url string) bool {
	return strings.HasPrefix(strings.ToLower(url), "about:") && !IsBlank(url)
}

// navigateInternal loads one of the browser's own pages into the tab of a
// page, the way the browser itself would.
func (d *firefoxDriver) navigateInternal(ctx context.Context, p *Page, url string) error {
	id, _ := json.Marshal(p.ID)
	target, _ := json.Marshal(url)
	script := fmt.Sprintf(`(() => {
  const id = %s;
  let context = null;
  for (const [file, name] of [["NavigableManager", "NavigableManager"], ["TabManager", "TabManager"]]) {
    try {
      const manager = ChromeUtils.importESModule("chrome://remote/content/shared/" + file + ".sys.mjs")[name];
      context = context || manager.getBrowsingContextById(id);
    } catch (e) {}
  }
  const browser = context && context.top.embedderElement;
  if (!browser) { return "gone"; }
  browser.fixupAndLoadURIString(%s, { triggeringPrincipal: Services.scriptSecurityManager.getSystemPrincipal() });
  return "ok";
})()`, id, target)
	out, err := d.systemEval(ctx, script)
	if err != nil {
		return err
	}
	if out != "ok" {
		return errors.New("the tab is gone")
	}
	// The browser reports little about its own pages: what is known is
	// filled in here.
	if p.update(func(i *PageInfo) { i.URL, i.Title, i.Loading = url, strings.TrimPrefix(url, "about:"), false }) {
		d.s.pageChanged(p)
	}
	return nil
}

func (d *firefoxDriver) shutdown(ctx context.Context) {
	if d.rpc != nil {
		_ = d.rpc.Call(ctx, "", "browser.close", nil, nil)
	}
}

func (d *firefoxDriver) disconnect() {
	if d.rpc != nil {
		d.rpc.Close()
	}
	d.rec.drop()
}

// settle finishes a navigation the browser never reported the end of. A page
// brought back from the back/forward cache is announced as a navigation that
// starts and then nothing more: without this the tab would keep its previous
// address and stay "loading" for good. The page itself is asked where it is,
// a few times, for as long as that navigation is the latest and still open.
func (d *firefoxDriver) settle(p *Page, navigation string) {
	for _, wait := range []time.Duration{400 * time.Millisecond, 800 * time.Millisecond, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		select {
		case <-d.s.done:
			return
		case <-time.After(wait):
		}
		p.mu.Lock()
		current := p.native == navigation && p.info.Loading && !p.info.Closed
		p.mu.Unlock()
		if !current {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		var res struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		err := d.rpc.Call(ctx, "", "script.evaluate", map[string]any{
			"expression": "JSON.stringify([document.readyState, location.href, document.title])",
			"target":     map[string]any{"context": p.ID}, "awaitPromise": false,
		}, &res)
		cancel()
		var state []string
		if err != nil || json.Unmarshal([]byte(res.Result.Value), &state) != nil || len(state) != 3 || state[0] != "complete" {
			continue
		}
		p.mu.Lock()
		current = p.native == navigation
		p.mu.Unlock()
		if !current {
			return
		}
		if p.update(func(i *PageInfo) { i.URL, i.Title, i.Loading = state[1], state[2], false }) {
			d.s.pageChanged(p)
		}
		return
	}
}

func (d *firefoxDriver) refreshTitle(p *Page) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	var res struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if d.rpc.Call(ctx, "", "script.evaluate", map[string]any{
		"expression": "document.title", "target": map[string]any{"context": p.ID}, "awaitPromise": false,
	}, &res) != nil {
		return
	}
	if p.update(func(i *PageInfo) { i.Title = res.Result.Value }) {
		d.s.pageChanged(p)
	}
}

type bidiValue struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type bidiHeader struct {
	Name  string    `json:"name"`
	Value bidiValue `json:"value"`
}

func bidiHeaders(in []bidiHeader) []har.Header {
	if len(in) == 0 {
		return nil
	}
	out := make([]har.Header, len(in))
	for i, h := range in {
		out[i] = har.Header{Name: h.Name, Value: h.Value.Value}
	}
	return out
}

type bidiNetEvent struct {
	Context       string `json:"context"`
	RedirectCount int    `json:"redirectCount"`
	Timestamp     int64  `json:"timestamp"`
	ErrorText     string `json:"errorText"`
	Request       struct {
		Request  string       `json:"request"`
		URL      string       `json:"url"`
		Method   string       `json:"method"`
		Headers  []bidiHeader `json:"headers"`
		BodySize int64        `json:"bodySize"`
	} `json:"request"`
	Response struct {
		URL           string       `json:"url"`
		Protocol      string       `json:"protocol"`
		Status        int          `json:"status"`
		StatusText    string       `json:"statusText"`
		Headers       []bidiHeader `json:"headers"`
		MimeType      string       `json:"mimeType"`
		BytesReceived int64        `json:"bytesReceived"`
		Content       struct {
			Size int64 `json:"size"`
		} `json:"content"`
	} `json:"response"`
}

func (e *bidiNetEvent) key() string {
	return e.Request.Request + "#" + strconv.Itoa(e.RedirectCount)
}

func (d *firefoxDriver) onEvent(ev rpcEvent) {
	switch ev.Method {
	case "browsingContext.contextCreated":
		var c bidiContext
		if json.Unmarshal(ev.Params, &c) != nil || c.Parent != nil || c.Context == "" {
			return
		}
		d.mu.Lock()
		if d.s.page(c.Context) != nil {
			d.mu.Unlock()
			return
		}
		own := d.creating && c.OriginalOpener == nil
		if !own && d.window != "" && c.ClientWindow != "" && c.ClientWindow != d.window {
			d.mu.Unlock()
			go d.fold(c)
			return
		}
		p := d.newPage(c)
		d.mu.Unlock()
		if !own {
			go d.s.pageOpened(p)
		}
	case "browsingContext.contextDestroyed":
		var c bidiContext
		if json.Unmarshal(ev.Params, &c) == nil && c.Parent == nil {
			d.s.pageClosed(c.Context)
		}
	case "browsingContext.navigationStarted", "browsingContext.navigationCommitted",
		"browsingContext.fragmentNavigated", "browsingContext.historyUpdated",
		"browsingContext.domContentLoaded", "browsingContext.load",
		"browsingContext.navigationFailed", "browsingContext.navigationAborted":
		var n struct {
			Context    string `json:"context"`
			URL        string `json:"url"`
			Navigation string `json:"navigation"`
		}
		if json.Unmarshal(ev.Params, &n) != nil {
			return
		}
		p := d.s.page(n.Context)
		if p == nil {
			return
		}
		kind := strings.TrimPrefix(ev.Method, "browsingContext.")
		// A navigation that was superseded still reports its end. Only the
		// latest one may clear the loading state or set the address.
		p.mu.Lock()
		if kind == "navigationStarted" {
			p.native = n.Navigation
		}
		stale := n.Navigation != "" && p.native != "" && n.Navigation != p.native
		p.mu.Unlock()
		if stale {
			return
		}
		changed := p.update(func(i *PageInfo) {
			switch kind {
			case "navigationStarted":
				i.Loading = true
			case "load", "navigationFailed", "navigationAborted":
				i.Loading = false
			}
			if n.URL != "" && kind != "navigationStarted" && kind != "navigationFailed" && kind != "navigationAborted" {
				i.URL = n.URL
			}
		})
		if changed {
			d.s.pageChanged(p)
		}
		if kind == "domContentLoaded" || kind == "load" || kind == "historyUpdated" {
			go d.refreshTitle(p)
		}
		if kind == "navigationStarted" {
			go d.settle(p, n.Navigation)
		}
	case "network.beforeRequestSent":
		var n bidiNetEvent
		if json.Unmarshal(ev.Params, &n) != nil || n.Request.Request == "" {
			return
		}
		e := har.Entry{
			PageRef: n.Context,
			Request: har.Request{
				Method:      n.Request.Method,
				URL:         n.Request.URL,
				Headers:     bidiHeaders(n.Request.Headers),
				QueryString: queryOf(n.Request.URL),
				BodySize:    n.Request.BodySize,
			},
		}
		if n.Timestamp > 0 {
			e.StartedDateTime = time.UnixMilli(n.Timestamp).UTC().Format(time.RFC3339Nano)
		}
		e.Request.PostData.MimeType = headerValue(e.Request.Headers, "Content-Type")
		d.rec.begin(n.key(), e)
	case "network.responseStarted":
		var n bidiNetEvent
		if json.Unmarshal(ev.Params, &n) != nil {
			return
		}
		d.rec.update(n.key(), func(e *har.Entry) { applyBidiResponse(e, &n) })
	case "network.responseCompleted":
		var n bidiNetEvent
		if json.Unmarshal(ev.Params, &n) != nil {
			return
		}
		d.onCompleted(&n)
	case "network.fetchError":
		var n bidiNetEvent
		if json.Unmarshal(ev.Params, &n) != nil {
			return
		}
		d.rec.end(n.key(), func(e *har.Entry) {
			if e.Response.Status == 0 {
				e.Response.StatusText = n.ErrorText
			}
		})
	}
}

func applyBidiResponse(e *har.Entry, n *bidiNetEvent) {
	e.Response.Status = n.Response.Status
	e.Response.StatusText = n.Response.StatusText
	e.Response.HTTPVersion = n.Response.Protocol
	e.Response.Headers = bidiHeaders(n.Response.Headers)
	e.Response.Content.MimeType = n.Response.MimeType
	e.Response.Content.Size = n.Response.Content.Size
	e.Response.BodySize = n.Response.BytesReceived
	if e.Request.HTTPVersion == "" {
		e.Request.HTTPVersion = n.Response.Protocol
	}
	if n.Response.Status >= 300 && n.Response.Status < 400 {
		e.Response.RedirectURL = headerValue(e.Response.Headers, "Location")
	}
}

func (d *firefoxDriver) fetchData(kind, request string) (bidiValue, bool) {
	d.mu.Lock()
	collector := d.collector
	d.mu.Unlock()
	if collector == "" {
		return bidiValue{}, false
	}
	d.sem <- struct{}{}
	defer func() { <-d.sem }()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	var res struct {
		Bytes bidiValue `json:"bytes"`
	}
	if d.rpc.Call(ctx, "", "network.getData", map[string]any{
		"dataType": kind, "request": request, "collector": collector, "disown": true,
	}, &res) != nil {
		return bidiValue{}, false
	}
	return res.Bytes, true
}

func (d *firefoxDriver) onCompleted(n *bidiNetEvent) {
	key := n.key()
	if !d.rec.has(key) {
		return
	}
	d.mu.Lock()
	wantReq := d.bodies && n.Request.BodySize > 0
	d.mu.Unlock()
	redirect := n.Response.Status >= 300 && n.Response.Status < 400
	ev := *n
	go func() {
		var body, post bidiValue
		gotBody, gotPost := false, false
		if !redirect && ev.Response.Content.Size <= MaxBodyBytes {
			body, gotBody = d.fetchData("response", ev.Request.Request)
		}
		if wantReq && ev.Request.BodySize <= maxPostDataSize {
			post, gotPost = d.fetchData("request", ev.Request.Request)
		}
		d.rec.end(key, func(e *har.Entry) {
			applyBidiResponse(e, &ev)
			if gotBody {
				setBodyEncoded(e, body.Value, body.Type == "base64")
			}
			if gotPost && post.Type != "base64" {
				e.Request.PostData.Text = post.Value
			}
		})
	}()
}

func titlebarPref(v *View) int {
	if v.drawn() {
		return 1
	}
	return 0
}
