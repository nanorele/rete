package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"rete/internal/browser/embed"
	"rete/internal/browser/netlog"
	"rete/internal/browser/prefs"
	"rete/internal/browser/rpc"
	"rete/internal/persist"
	"rete/pkg/errs"
	"rete/pkg/har"
	"rete/pkg/urlbar"
)

const firefoxPortFile = "WebDriverBiDiServer.json"

type firefoxDriver struct {
	s   *Session
	rpc *rpc.Conn
	rec *netlog.Recorder
	sem chan struct{}

	mu        sync.Mutex
	spare     []*Page
	creating  int
	held      []bidiContext
	window    string
	collector string
	bodies    bool
	system    string
}

func newFirefoxDriver(s *Session) *firefoxDriver {
	return &firefoxDriver{
		s:   s,
		rec: netlog.NewRecorder(s.log),
		sem: make(chan struct{}, bodyFetchers),
	}
}

var firefoxEnv = []string{"MOZ_REMOTE_ALLOW_SYSTEM_ACCESS=1"}

const firefoxUserChrome = `/* Written by Rete: the page is hosted inside the Explorer tab, which
   provides its own tab strip and address bar. */
:root { --chrome-content-separator-color: transparent !important; }
#navigator-toolbox { visibility: collapse !important; border: none !important; min-height: 0 !important; max-height: 0 !important; }
#sidebar-box, #sidebar-splitter, #sidebar-main { display: none !important; }
`

const firefoxPlainChrome = `#navigator-toolbox:not(:has(.tabbrowser-tab ~ .tabbrowser-tab)) #TabsToolbar { visibility: collapse !important; }
`

func (d *firefoxDriver) prepare() ([]string, error) {
	if err := writeFirefoxProfile(d.s, false); err != nil {
		return nil, err
	}
	return []string{"-profile", d.s.dir, "-no-remote", "-new-instance", "--remote-debugging-port", "0", urlbar.Blank}, nil
}

func writeFirefoxProfile(s *Session, plain bool) error {
	dir := s.dir
	_ = os.Remove(filepath.Join(dir, firefoxPortFile))
	if err := os.MkdirAll(filepath.Join(dir, "chrome"), persist.PrivateDir); err != nil {
		return err
	}
	userChrome := filepath.Join(dir, "chrome", "userChrome.css")
	if embed.Supported || s.view != nil {
		css := firefoxUserChrome
		if plain {
			css = firefoxPlainChrome
			if tabStripMirrored {
				css = ""
			}
		}
		if err := os.WriteFile(userChrome, []byte(css), persist.PrivateFile); err != nil {
			return err
		}
	} else {
		_ = os.Remove(userChrome)
	}
	port := s.fwd.Port()
	list := []prefs.FirefoxPref{
		{Name: "toolkit.legacyUserProfileCustomizations.stylesheets", Value: true},
		{Name: "browser.shell.checkDefaultBrowser", Value: false},
		{Name: "browser.aboutwelcome.enabled", Value: false},
		{Name: "browser.startup.homepage_override.mstone", Value: "ignore"},
		{Name: "browser.startup.page", Value: 0},
		{Name: "browser.startup.homepage", Value: urlbar.Blank},
		{Name: "browser.newtabpage.enabled", Value: false},
		{Name: "browser.tabs.inTitlebar", Value: titlebarPref(s.view)},
		{Name: "browser.tabs.warnOnClose", Value: false},
		{Name: "browser.warnOnQuit", Value: false},
		{Name: "browser.sessionstore.resume_from_crash", Value: false},
		{Name: "browser.link.open_newwindow", Value: 3},
		{Name: "browser.link.open_newwindow.restriction", Value: 0},
		{Name: "datareporting.policy.dataSubmissionEnabled", Value: false},
		{Name: "datareporting.policy.dataSubmissionPolicyBypassNotification", Value: true},
		{Name: "toolkit.telemetry.reportingpolicy.firstRun", Value: false},
		{Name: "remote.prefs.recommended", Value: false},
		{Name: "network.proxy.type", Value: 1},
		{Name: "network.proxy.http", Value: "127.0.0.1"},
		{Name: "network.proxy.http_port", Value: port},
		{Name: "network.proxy.ssl", Value: "127.0.0.1"},
		{Name: "network.proxy.ssl_port", Value: port},
		{Name: "network.proxy.share_proxy_settings", Value: true},
		{Name: "network.proxy.no_proxies_on", Value: ""},
		{Name: "signon.management.page.breach-alerts.enabled", Value: false},
		{Name: "layout.css.prefers-color-scheme.content-override", Value: firefoxScheme(s.scheme())},
		{Name: "extensions.autoDisableScopes", Value: 0},
		{Name: "extensions.startupScanScopes", Value: 1},
		{Name: "extensions.webextensions.background-delayed-startup", Value: false},
		{Name: "toolkit.startup.max_resumed_crashes", Value: -1},
		{Name: "toolkit.startup.recent_crashes", Value: 0},
	}
	for name, value := range prefs.FirefoxQuiet {
		list = append(list, prefs.FirefoxPref{Name: name, Value: value})
	}
	if plain {
		list = append(list, prefs.FirefoxPref{Name: "browser.link.open_newwindow.override.external", Value: 1})
	}
	list = append(list, prefs.FirefoxGuards(s.Profile, s.fwd.Isolated())...)
	if plain {
		list = append(list, prefs.FirefoxPref{Name: "network.proxy.allow_hijacking_localhost", Value: true})
	}
	prefs.SeedBlocker(s.dir, s.Profile, s.fwd.Addr())
	var b strings.Builder
	b.WriteString("// Written by Rete on every launch. Edits are overwritten.\n")
	for _, p := range list {
		v, _ := json.Marshal(p.Value)
		b.WriteString("user_pref(" + strconv.Quote(p.Name) + ", " + string(v) + ");\n")
	}
	return os.WriteFile(filepath.Join(dir, "user.js"), []byte(b.String()), persist.PrivateFile)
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
	var conn *rpc.Conn
	for {
		url, err := d.endpoint(ctx)
		if err != nil {
			return err
		}
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		conn, err = rpc.Dial(attempt, url, d.onEvent)
		cancel()
		if err == nil {
			break
		}
		logLine(d.s.tag(), ": connection attempt failed: ", errText(err))
		select {
		case <-ctx.Done():
			return errs.Wrap("connect to the browser", err)
		case <-d.s.done:
			return ErrSessionClosed
		case <-time.After(250 * time.Millisecond):
		}
	}
	d.rpc = conn
	go func() {
		<-conn.Done()
		d.s.connectionLost()
	}()
	caps := map[string]any{"capabilities": map[string]any{"alwaysMatch": map[string]any{
		"unhandledPromptBehavior": map[string]any{"default": "ignore"},
	}}}
	if err := conn.Call(ctx, "", "session.new", caps, nil); err != nil {
		logLine(d.s.tag(), ": session.new failed: ", errText(err))
		return err
	}
	var tree struct {
		Contexts []bidiContext `json:"contexts"`
	}
	for {
		if err := conn.Call(ctx, "", "browsingContext.getTree", map[string]any{"maxDepth": 0}, &tree); err != nil {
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
	if err := conn.Call(ctx, "", "session.subscribe", map[string]any{"events": events}, nil); err != nil {
		if err := conn.Call(ctx, "", "session.subscribe", map[string]any{"events": []string{"network", "browsingContext"}}, nil); err != nil {
			return err
		}
	}
	var col struct {
		Collector string `json:"collector"`
	}
	for _, types := range [][]string{{"request", "response"}, {"response"}} {
		if conn.Call(ctx, "", "network.addDataCollector", map[string]any{
			"dataTypes": types, "maxEncodedDataSize": netlog.MaxBodyBytes,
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
	for len(d.spare) > 0 {
		p := d.spare[0]
		d.spare = d.spare[1:]
		if p.Info().Closed {
			continue
		}
		d.mu.Unlock()
		return p, nil
	}
	d.mu.Unlock()
	return d.create(ctx, false)
}

func (d *firefoxDriver) create(ctx context.Context, background bool) (*Page, error) {
	d.mu.Lock()
	d.creating++
	d.mu.Unlock()
	var res struct {
		Context string `json:"context"`
	}
	if !background {
		d.s.view.KeepActive()
	}
	err := d.rpc.Call(ctx, "", "browsingContext.create", map[string]any{"type": "tab", "background": background}, &res)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.creating--
	own := bidiContext{Context: res.Context, URL: urlbar.Blank}
	for i, c := range d.held {
		if err == nil && c.Context == res.Context {
			own = c
			d.held = append(d.held[:i], d.held[i+1:]...)
			break
		}
	}
	if d.creating == 0 {
		others := d.held
		d.held = nil
		for _, c := range others {
			d.admitLocked(c)
		}
	}
	if err != nil {
		return nil, err
	}
	if p := d.s.page(res.Context); p != nil {
		return p, nil
	}
	return d.newPage(own), nil
}

func (d *firefoxDriver) admitLocked(c bidiContext) {
	if d.s.page(c.Context) != nil {
		return
	}
	if d.window != "" && c.ClientWindow != "" && c.ClientWindow != d.window {
		go d.fold(c)
		return
	}
	go d.s.pageOpened(d.newPage(c))
}

const foldTimeout = 8 * time.Second

func (d *firefoxDriver) fold(c bidiContext) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	address := c.URL
	for try := 0; try < 6 && urlbar.IsBlank(address); try++ {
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
		logLine(d.s.tag(), ": a window the browser opened on its own could not be closed: ", errText(err))
		return
	}
	lower := strings.ToLower(address)
	if strings.HasPrefix(lower, "about:privatebrowsing") {
		logLine(d.s.tag(), ": a private window the browser opened on its own was closed")
		return
	}
	d.s.view.Focus()
	cctx, stop := context.WithTimeout(ctx, foldTimeout)
	p, err := d.create(cctx, false)
	stop()
	if err != nil {
		logLine(d.s.tag(), ": a window the browser opened on its own was closed, a tab in its place failed: ", errText(err))
		return
	}
	if !urlbar.IsBlank(address) && lower != "about:home" && lower != "about:newtab" {
		if err := d.navigate(ctx, p, address); err != nil {
			logLine(d.s.tag(), ": the tab that replaced a window could not be pointed at its address: ", errText(err))
		}
	}
	logLine(d.s.tag(), ": a window the browser opened on its own was turned into a tab")
	d.s.pageOpened(p)
}

func (d *firefoxDriver) activate(ctx context.Context, p *Page) error {
	d.s.view.KeepActive()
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
	var rerr *rpc.Error
	if errors.As(err, &rerr) {
		return nil
	}
	return err
}

func (d *firefoxDriver) closePage(ctx context.Context, p *Page) error {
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

func firefoxScheme(c ColorScheme) int {
	switch c {
	case SchemeDark:
		return 0
	case SchemeLight:
		return 1
	}
	return 2
}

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
		return "", errors.New("the browser refused the request: " + res.Exception.Text)
	}
	var out string
	_ = json.Unmarshal(res.Result.Value, &out)
	return out, nil
}

func (d *firefoxDriver) applyScheme(ctx context.Context) error {
	_, err := d.systemEval(ctx, `Services.prefs.setIntPref("layout.css.prefers-color-scheme.content-override", `+strconv.Itoa(firefoxScheme(d.s.scheme()))+`)`)
	return err
}

func internalURL(url string) bool {
	return strings.HasPrefix(strings.ToLower(url), "about:") && !urlbar.IsBlank(url)
}

func (d *firefoxDriver) navigateInternal(ctx context.Context, p *Page, url string) error {
	id, _ := json.Marshal(p.ID)
	target, _ := json.Marshal(url)
	script := `(() => {
  const id = ` + string(id) + `;
  let context = null;
  for (const [file, name] of [["NavigableManager", "NavigableManager"], ["TabManager", "TabManager"]]) {
    try {
      const manager = ChromeUtils.importESModule("chrome://remote/content/shared/" + file + ".sys.mjs")[name];
      context = context || manager.getBrowsingContextById(id);
    } catch (e) {}
  }
  const browser = context && context.top.embedderElement;
  if (!browser) { return "gone"; }
  browser.fixupAndLoadURIString(` + string(target) + `, { triggeringPrincipal: Services.scriptSecurityManager.getSystemPrincipal() });
  return "ok";
})()`
	out, err := d.systemEval(ctx, script)
	if err != nil {
		return err
	}
	if out != "ok" {
		return errors.New("the tab is gone")
	}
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
	d.rec.Drop()
}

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

func (d *firefoxDriver) onEvent(ev rpc.Event) {
	switch ev.Method {
	case "browsingContext.contextCreated":
		var c bidiContext
		if json.Unmarshal(ev.Params, &c) != nil || c.Parent != nil || c.Context == "" {
			return
		}
		d.mu.Lock()
		if d.creating > 0 && c.OriginalOpener == nil && d.s.page(c.Context) == nil {
			d.held = append(d.held, c)
		} else {
			d.admitLocked(c)
		}
		d.mu.Unlock()
	case "browsingContext.contextDestroyed":
		var c bidiContext
		if json.Unmarshal(ev.Params, &c) == nil && c.Parent == nil {
			d.mu.Lock()
			d.spare = withoutPage(d.spare, c.Context)
			d.held = slices.DeleteFunc(d.held, func(h bidiContext) bool { return h.Context == c.Context })
			d.mu.Unlock()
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
				QueryString: har.QueryOf(n.Request.URL),
				BodySize:    n.Request.BodySize,
			},
		}
		if n.Timestamp > 0 {
			e.StartedDateTime = time.UnixMilli(n.Timestamp).UTC().Format(time.RFC3339Nano)
		}
		e.Request.PostData.MimeType = har.HeaderValue(e.Request.Headers, "Content-Type")
		d.rec.Begin(n.key(), e)
	case "network.responseStarted":
		var n bidiNetEvent
		if json.Unmarshal(ev.Params, &n) != nil {
			return
		}
		d.rec.Update(n.key(), func(e *har.Entry) { applyBidiResponse(e, &n) })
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
		d.rec.End(n.key(), func(e *har.Entry) {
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
		e.Response.RedirectURL = har.HeaderValue(e.Response.Headers, "Location")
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
	if !d.rec.Has(key) {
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
		if !redirect && ev.Response.Content.Size <= netlog.MaxBodyBytes {
			body, gotBody = d.fetchData("response", ev.Request.Request)
		}
		if wantReq && ev.Request.BodySize <= maxPostDataSize {
			post, gotPost = d.fetchData("request", ev.Request.Request)
		}
		d.rec.End(key, func(e *har.Entry) {
			applyBidiResponse(e, &ev)
			if gotBody {
				har.SetBodyEncoded(e, body.Value, body.Type == "base64", netlog.MaxBodyBytes)
			}
			if gotPost && post.Type != "base64" {
				e.Request.PostData.Text = post.Value
			}
		})
	}()
}

func titlebarPref(v *embed.View) int {
	if v.Drawn() {
		return 1
	}
	return 0
}
