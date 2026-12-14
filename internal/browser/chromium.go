package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rete/internal/browser/netlog"
	"rete/internal/browser/prefs"
	"rete/internal/browser/rpc"
	"rete/pkg/errs"
	"rete/pkg/har"
	"rete/pkg/urlbar"
)

const (
	chromiumPortFile  = "DevToolsActivePort"
	offscreenPosition = "-32000,-32000"
	offscreenLimit    = -30000
	maxPostDataSize   = 1 << 20
	bodyFetchers      = 8
)

type chromiumDriver struct {
	s   *Session
	rpc *rpc.Conn
	rec *netlog.Recorder
	sem chan struct{}

	mu       sync.Mutex
	targets  map[string]*cdpTarget
	spare    []*Page
	creating int
	held     []*Page
	await    map[string]chan *Page
	initial  map[string]bool
	initDone chan struct{}
	window   int
	extras   map[string]*cdpExchange

	launcherID    string
	launcherSID   string
	launcherReady chan struct{}
	context       string
	parkNext      bool
	parked        map[string]bool
	tabbed        map[int]bool
	windows       map[int]bool
	frames        map[string]uintptr
	pending       map[string]*Page
	own           chan *Page
	locMu         sync.Mutex
	eager         atomic.Int64
	host          frameHost
	findMarked    func(ctx context.Context) (uintptr, int, error)
}

type frameHost interface {
	Add(hwnd uintptr) bool
	Show(hwnd uintptr) bool
	Park(hwnd uintptr) bool
	Drop(hwnd uintptr)
}

type cdpTarget struct {
	id        string
	kind      string
	session   string
	page      *Page
	undecided bool
	buffer    []rpc.Event
	held      *cdpPaused
	paused    chan cdpPaused
}

type cdpPaused struct {
	id       string
	url      string
	referrer string
}

type cdpTargetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	OpenerID string `json:"openerId"`
	Subtype  string `json:"subtype"`
	Context  string `json:"browserContextId"`
}

type cdpHeaders map[string]string

func (h *cdpHeaders) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := make(cdpHeaders, len(raw))
	for k, v := range raw {
		var s string
		if json.Unmarshal(v, &s) != nil {
			s = string(v)
		}
		out[k] = s
	}
	*h = out
	return nil
}

type cdpResponse struct {
	URL               string     `json:"url"`
	Status            int        `json:"status"`
	StatusText        string     `json:"statusText"`
	Headers           cdpHeaders `json:"headers"`
	MimeType          string     `json:"mimeType"`
	RemoteIPAddress   string     `json:"remoteIPAddress"`
	Protocol          string     `json:"protocol"`
	EncodedDataLength float64    `json:"encodedDataLength"`
}

type cdpExtraResponse struct {
	headers map[string]string
	status  int
}

const maxExchanges = 4096

type cdpHop struct {
	id      uint64
	headers []har.Header
	extra   cdpHeaders
}

type cdpAwaited struct {
	id   uint64
	sure bool
}

type cdpExchange struct {
	hop       *cdpHop
	reqExtra  []cdpHeaders
	reqWait   []*cdpHop
	respExtra []cdpExtraResponse
	respWait  []cdpAwaited
	done      bool
}

func (x *cdpExchange) forgetRequestWait(h *cdpHop) {
	for i, w := range x.reqWait {
		if w == h {
			x.reqWait = append(x.reqWait[:i], x.reqWait[i+1:]...)
			return
		}
	}
}

func (x *cdpExchange) takeResponse(id uint64, has *bool) *cdpExtraResponse {
	if has != nil && !*has {
		return nil
	}
	if len(x.respExtra) > 0 {
		extra := x.respExtra[0]
		x.respExtra = x.respExtra[1:]
		return &extra
	}
	if id != 0 {
		x.respWait = append(x.respWait, cdpAwaited{id: id, sure: has != nil})
	}
	return nil
}

func (d *chromiumDriver) exchangeLocked(key string) *cdpExchange {
	x := d.extras[key]
	if x == nil {
		if len(d.extras) >= maxExchanges {
			clear(d.extras)
		}
		x = &cdpExchange{}
		d.extras[key] = x
	}
	return x
}

func (d *chromiumDriver) exchangeEnded(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.extras[key]
	if x == nil {
		return
	}
	kept := x.respWait[:0]
	for _, w := range x.respWait {
		if w.sure {
			kept = append(kept, w)
		}
	}
	x.respWait, x.reqWait, x.reqExtra, x.respExtra, x.hop, x.done = kept, nil, nil, nil, nil, true
	if len(kept) == 0 {
		delete(d.extras, key)
	}
}

func newChromiumDriver(s *Session) *chromiumDriver {
	return &chromiumDriver{
		s:        s,
		rec:      netlog.NewRecorder(s.log),
		sem:      make(chan struct{}, bodyFetchers),
		targets:  make(map[string]*cdpTarget),
		initial:  make(map[string]bool),
		await:    make(map[string]chan *Page),
		initDone: make(chan struct{}),
		extras:   make(map[string]*cdpExchange),

		launcherReady: make(chan struct{}),
		parked:        make(map[string]bool),
		tabbed:        make(map[int]bool),
		windows:       make(map[int]bool),
		frames:        make(map[string]uintptr),
		pending:       make(map[string]*Page),
	}
}

func (d *chromiumDriver) prepare() ([]string, error) {
	_ = os.Remove(filepath.Join(d.s.dir, chromiumPortFile))
	args, err := chromiumArgs(d.s, "--remote-debugging-port=0")
	if err != nil {
		return nil, err
	}
	if !d.hosted() {
		return append(args, urlbar.Blank), nil
	}
	return append(args, "--window-position="+offscreenPosition, "--window-size=1280,800", "--app="+launcherURL), nil
}

func chromiumArgs(s *Session, extra ...string) ([]string, error) {
	args := []string{
		"--user-data-dir=" + s.dir,
	}
	args = append(args, extra...)
	args = append(args,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-mode",
		"--hide-crash-restore-bubble",
		"--disable-features=CalculateNativeWinOcclusion",
		"--proxy-server=http://"+s.fwd.Addr(),
	)
	if s.fwd.Isolated() {
		args = append(args, "--proxy-bypass-list=<-loopback>")
	}
	if err := prefs.WriteChromium(s.dir, s.Profile); err != nil {
		return nil, err
	}
	return args, nil
}

func (d *chromiumDriver) endpoint(ctx context.Context) (string, error) {
	path := filepath.Join(d.s.dir, chromiumPortFile)
	for {
		if data, err := os.ReadFile(path); err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) >= 2 {
				if port, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil && port > 0 {
					return "ws://127.0.0.1:" + strconv.Itoa(port) + strings.TrimSpace(lines[1]), nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", errors.New("the browser did not open its debugging port")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (d *chromiumDriver) start(ctx context.Context) error {
	if d.hosted() {
		go d.claimLoop()
	}
	url, err := d.endpoint(ctx)
	if err != nil {
		return err
	}
	conn, err := rpc.Dial(ctx, url, d.onEvent)
	if err != nil {
		return errs.Wrap("connect to the browser", err)
	}
	d.rpc = conn
	go func() {
		<-conn.Done()
		d.s.connectionLost()
	}()
	if err := conn.Call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		return err
	}
	if d.hosted() {
		return d.startHosted(ctx)
	}
	var existing struct {
		TargetInfos []cdpTargetInfo `json:"targetInfos"`
	}
	if err := conn.Call(ctx, "", "Target.getTargets", nil, &existing); err != nil {
		return err
	}
	d.mu.Lock()
	for _, t := range existing.TargetInfos {
		if t.Type == "page" && t.Subtype == "" && !internalTarget(t.URL) {
			d.initial[t.TargetID] = true
		}
	}
	if len(d.initial) == 0 {
		close(d.initDone)
	}
	d.mu.Unlock()
	if err := conn.Call(ctx, "", "Target.setAutoAttach", map[string]any{
		"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true,
	}, nil); err != nil {
		return err
	}
	select {
	case <-d.initDone:
	case <-ctx.Done():
		return errors.New("the browser did not report its first window")
	}
	d.mu.Lock()
	var first *Page
	if len(d.spare) > 0 {
		first = d.spare[0]
	}
	d.mu.Unlock()
	if first != nil {
		if id, err := d.windowOf(ctx, first.ID); err == nil {
			d.mu.Lock()
			d.window = id
			d.mu.Unlock()
		}
	}
	return nil
}

func (d *chromiumDriver) windowOf(ctx context.Context, targetID string) (int, error) {
	var res struct {
		WindowID int `json:"windowId"`
	}
	err := d.rpc.Call(ctx, "", "Browser.getWindowForTarget", map[string]any{"targetId": targetID}, &res)
	return res.WindowID, err
}

func (d *chromiumDriver) classify(p *Page) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	id, err := d.windowOf(ctx, p.ID)
	cancel()
	d.mu.Lock()
	main := d.window
	d.mu.Unlock()
	if err == nil && main != 0 && id != main {
		d.s.removePage(p.ID)
		d.surface(id)
		return
	}
	d.s.pageOpened(p)
}

func (d *chromiumDriver) surface(windowID int) {
	if d.s.view == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	var cur struct {
		Bounds struct {
			Left int `json:"left"`
			Top  int `json:"top"`
		} `json:"bounds"`
	}
	if d.rpc.Call(ctx, "", "Browser.getWindowBounds", map[string]any{"windowId": windowID}, &cur) != nil {
		return
	}
	if cur.Bounds.Left > offscreenLimit && cur.Bounds.Top > offscreenLimit {
		return
	}
	left, top := d.s.view.PopupOrigin()
	_ = d.rpc.Call(ctx, "", "Browser.setWindowBounds", map[string]any{
		"windowId": windowID,
		"bounds":   map[string]any{"left": left, "top": top},
	}, nil)
}

func (d *chromiumDriver) open(ctx context.Context) (*Page, error) {
	if d.hosted() {
		return d.openHosted(ctx)
	}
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
	d.creating++
	d.mu.Unlock()

	var res struct {
		TargetID string `json:"targetId"`
	}
	err := d.rpc.Call(ctx, "", "Target.createTarget", map[string]any{"url": urlbar.Blank}, &res)

	d.mu.Lock()
	d.creating--
	held := d.held
	d.held = nil
	var own *Page
	for _, p := range held {
		if p.Info().Closed {
			continue
		}
		if err == nil && p.ID == res.TargetID {
			own = p
			continue
		}
		go d.classify(p)
	}
	var ch chan *Page
	if err == nil && own == nil {
		ch = make(chan *Page, 1)
		d.await[res.TargetID] = ch
	}
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if own != nil {
		return own, nil
	}
	select {
	case p := <-ch:
		return p, nil
	case <-ctx.Done():
		d.mu.Lock()
		delete(d.await, res.TargetID)
		d.mu.Unlock()
		return nil, errors.New("the browser did not open a new tab")
	case <-d.s.done:
		return nil, ErrSessionClosed
	}
}

func (d *chromiumDriver) activate(ctx context.Context, p *Page) error {
	if d.hosted() {
		d.mu.Lock()
		frame := d.frames[p.ID]
		d.mu.Unlock()
		if frame == 0 || !d.wins().Show(frame) {
			return errors.New("the page has no window")
		}
		return nil
	}
	return d.rpc.Call(ctx, "", "Target.activateTarget", map[string]any{"targetId": p.ID}, nil)
}

func (d *chromiumDriver) showing(ctx context.Context, p *Page) (bool, error) {
	if d.hosted() {
		return true, nil
	}
	var res struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	err := d.rpc.Call(ctx, p.native, "Runtime.evaluate", map[string]any{
		"expression": "document.visibilityState", "returnByValue": true,
	}, &res)
	return res.Result.Value == "visible", err
}

func (d *chromiumDriver) navigate(ctx context.Context, p *Page, url string) error {
	var res struct {
		ErrorText string `json:"errorText"`
	}
	return d.rpc.Call(ctx, p.native, "Page.navigate", map[string]any{"url": url}, &res)
}

func (d *chromiumDriver) reload(ctx context.Context, p *Page) error {
	return d.rpc.Call(ctx, p.native, "Page.reload", nil, nil)
}

func (d *chromiumDriver) stop(ctx context.Context, p *Page) error {
	return d.rpc.Call(ctx, p.native, "Page.stopLoading", nil, nil)
}

type cdpHistory struct {
	CurrentIndex int `json:"currentIndex"`
	Entries      []struct {
		ID  int    `json:"id"`
		URL string `json:"url"`
	} `json:"entries"`
}

func (d *chromiumDriver) history(ctx context.Context, p *Page) (cdpHistory, error) {
	var h cdpHistory
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		h = cdpHistory{}
		err = d.rpc.Call(ctx, p.native, "Page.getNavigationHistory", nil, &h)
		var rerr *rpc.Error
		if err == nil || !errors.As(err, &rerr) {
			return h, err
		}
		select {
		case <-ctx.Done():
			return h, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	return h, err
}

func (d *chromiumDriver) traverse(ctx context.Context, p *Page, delta int) error {
	h, err := d.history(ctx, p)
	if err != nil {
		return err
	}
	i := h.CurrentIndex + delta
	if i < 0 || i >= len(h.Entries) || urlbar.IsBlank(h.Entries[i].URL) {
		return nil
	}
	return d.rpc.Call(ctx, p.native, "Page.navigateToHistoryEntry", map[string]any{"entryId": h.Entries[i].ID}, nil)
}

func (d *chromiumDriver) closePage(ctx context.Context, p *Page) error {
	return d.rpc.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": p.ID}, nil)
}

func (d *chromiumDriver) shutdown(ctx context.Context) {
	if d.rpc != nil {
		_ = d.rpc.Call(ctx, "", "Browser.close", nil, nil)
	}
}

func (d *chromiumDriver) disconnect() {
	if d.rpc != nil {
		d.rpc.Close()
	}
	d.rec.Drop()
}

func (d *chromiumDriver) refreshHistory(p *Page) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	h, err := d.history(ctx, p)
	cur := h.CurrentIndex
	if err != nil || cur < 0 || cur >= len(h.Entries) {
		return
	}
	p.mu.Lock()
	fresh := p.fresh
	if fresh && !urlbar.IsBlank(h.Entries[cur].URL) {
		p.fresh = false
	}
	p.mu.Unlock()
	back := cur > 0 && !urlbar.IsBlank(h.Entries[cur-1].URL)
	fwd := cur < len(h.Entries)-1
	if fresh && cur == 1 && len(h.Entries) == 2 && urlbar.IsBlank(h.Entries[0].URL) {
		_ = d.rpc.Call(ctx, p.native, "Page.resetNavigationHistory", nil, nil)
	}
	if p.update(func(i *PageInfo) { i.CanBack, i.CanForward = back, fwd }) {
		d.s.pageChanged(p)
	}
}

func (d *chromiumDriver) refreshTitle(p *Page) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	var res struct {
		TargetInfo cdpTargetInfo `json:"targetInfo"`
	}
	if d.rpc.Call(ctx, "", "Target.getTargetInfo", map[string]any{"targetId": p.ID}, &res) != nil || res.TargetInfo.TargetID != p.ID {
		return
	}
	if p.update(func(i *PageInfo) { i.Title = res.TargetInfo.Title }) {
		d.s.pageChanged(p)
	}
}

func (d *chromiumDriver) target(session string) *cdpTarget {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.targets[session]
}

func reqKey(session, requestID string) string { return session + "|" + requestID }

func (d *chromiumDriver) onEvent(ev rpc.Event) {
	if ev.Session != "" && d.hold(ev) {
		return
	}
	d.dispatch(ev)
}

func (d *chromiumDriver) dispatch(ev rpc.Event) {
	switch ev.Method {
	case "Target.attachedToTarget":
		d.onAttached(ev)
	case "Target.targetCreated":
		var p struct {
			TargetInfo cdpTargetInfo `json:"targetInfo"`
		}
		if d.hosted() && json.Unmarshal(ev.Params, &p) == nil && p.TargetInfo.Type == "page" {
			d.expectWindow()
		}
	case "Fetch.requestPaused":
		d.onPaused(ev)
	case "Target.detachedFromTarget":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			d.mu.Lock()
			delete(d.targets, p.SessionID)
			for key := range d.extras {
				if strings.HasPrefix(key, p.SessionID+"|") {
					delete(d.extras, key)
				}
			}
			d.mu.Unlock()
		}
	case "Target.targetInfoChanged":
		var p struct {
			TargetInfo cdpTargetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(ev.Params, &p) != nil {
			return
		}
		if pg := d.s.page(p.TargetInfo.TargetID); pg != nil {
			if pg.update(func(i *PageInfo) { i.URL, i.Title = p.TargetInfo.URL, p.TargetInfo.Title }) {
				d.s.pageChanged(pg)
			}
			return
		}
		d.mu.Lock()
		held := d.pending[p.TargetInfo.TargetID]
		d.mu.Unlock()
		if held != nil {
			held.update(func(i *PageInfo) { i.URL, i.Title = p.TargetInfo.URL, p.TargetInfo.Title })
		}
	case "Target.targetDestroyed":
		var p struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(ev.Params, &p) == nil {
			d.forget(p.TargetID)
			d.s.pageClosed(p.TargetID)
		}
	case "Page.frameStartedLoading", "Page.frameStoppedLoading":
		var p struct {
			FrameID string `json:"frameId"`
		}
		t := d.target(ev.Session)
		if t == nil || t.kind != "page" || t.page == nil || json.Unmarshal(ev.Params, &p) != nil || p.FrameID != t.id {
			return
		}
		loading := ev.Method == "Page.frameStartedLoading"
		if t.page.update(func(i *PageInfo) { i.Loading = loading }) {
			d.s.pageChanged(t.page)
		}
		if !loading {
			go d.refreshTitle(t.page)
		}
	case "Page.frameNavigated":
		var p struct {
			Frame struct {
				ID       string `json:"id"`
				ParentID string `json:"parentId"`
				URL      string `json:"url"`
			} `json:"frame"`
		}
		t := d.target(ev.Session)
		if t == nil || t.kind != "page" || t.page == nil || json.Unmarshal(ev.Params, &p) != nil || p.Frame.ParentID != "" {
			return
		}
		if t.page.update(func(i *PageInfo) { i.URL = p.Frame.URL }) {
			d.s.pageChanged(t.page)
		}
		go d.refreshHistory(t.page)
	case "Page.navigatedWithinDocument":
		var p struct {
			FrameID string `json:"frameId"`
			URL     string `json:"url"`
		}
		t := d.target(ev.Session)
		if t == nil || t.kind != "page" || t.page == nil || json.Unmarshal(ev.Params, &p) != nil || p.FrameID != t.id {
			return
		}
		if t.page.update(func(i *PageInfo) { i.URL = p.URL }) {
			d.s.pageChanged(t.page)
		}
		go d.refreshHistory(t.page)
	case "Network.requestWillBeSent":
		d.onRequest(ev)
	case "Network.requestWillBeSentExtraInfo":
		d.onRequestExtra(ev)
	case "Network.responseReceived":
		d.onResponse(ev)
	case "Network.responseReceivedExtraInfo":
		d.onResponseExtra(ev)
	case "Network.dataReceived":
		d.onData(ev)
	case "Network.loadingFinished":
		d.onFinished(ev)
	case "Network.loadingFailed":
		d.onFailed(ev)
	case "Network.webSocketCreated", "Network.webSocketWillSendHandshakeRequest",
		"Network.webSocketHandshakeResponseReceived", "Network.webSocketFrameSent",
		"Network.webSocketFrameReceived", "Network.webSocketClosed":
		d.onWebSocket(ev)
	}
}

func internalTarget(url string) bool {
	for _, p := range []string{"chrome-extension://", "devtools://", "chrome-untrusted://", "chrome://omnibox", "edge://omnibox"} {
		if strings.HasPrefix(url, p) {
			return true
		}
	}
	return false
}

func (d *chromiumDriver) onAttached(ev rpc.Event) {
	var p struct {
		SessionID  string        `json:"sessionId"`
		TargetInfo cdpTargetInfo `json:"targetInfo"`
	}
	if json.Unmarshal(ev.Params, &p) != nil || p.SessionID == "" {
		return
	}
	info := p.TargetInfo
	sid := p.SessionID
	t := &cdpTarget{id: info.TargetID, kind: info.Type, session: sid}
	if parent := d.target(ev.Session); parent != nil {
		t.page = parent.page
	}
	role := d.roleOf(info)
	record := !internalTarget(info.URL) && role == rolePage
	switch info.Type {
	case "page", "iframe":
		if record {
			d.rpc.Post(sid, "Network.enable", map[string]any{"maxPostDataSize": maxPostDataSize})
		}
		d.rpc.Post(sid, "Page.enable", nil)
		d.rpc.Post(sid, "Target.setAutoAttach", map[string]any{
			"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true,
		})
		if media := d.schemeParams(); media != nil && role == rolePage {
			d.rpc.Post(sid, "Emulation.setEmulatedMedia", media)
		}
	case "worker", "shared_worker", "service_worker":
		if record {
			d.rpc.Post(sid, "Network.enable", map[string]any{"maxPostDataSize": maxPostDataSize})
		}
	}

	var page *Page
	if info.Type == "page" && info.Subtype == "" && record && d.s.page(info.TargetID) == nil {
		page = &Page{ID: info.TargetID, native: sid, opener: info.OpenerID, fresh: true}
		page.info.URL, page.info.Title = info.URL, info.Title
		t.page = page
	}
	foreign := false
	if d.hosted() {
		foreign = d.attachedHosted(t, page, info, role)
	} else {
		if page != nil {
			d.s.addPage(page)
		}
		d.mu.Lock()
		d.targets[sid] = t
		if page != nil {
			switch {
			case d.initial[info.TargetID]:
				d.spare = append(d.spare, page)
			case d.await[info.TargetID] != nil:
				d.await[info.TargetID] <- page
				delete(d.await, info.TargetID)
			case d.creating > 0 && info.OpenerID == "":
				d.held = append(d.held, page)
			default:
				foreign = true
			}
		}
		if d.initial[info.TargetID] {
			delete(d.initial, info.TargetID)
			if len(d.initial) == 0 {
				close(d.initDone)
			}
		}
		d.mu.Unlock()
	}

	d.rpc.Post(sid, "Runtime.runIfWaitingForDebugger", nil)
	if !foreign {
		return
	}
	if d.hosted() {
		go d.adopt(t, page, info)
	} else {
		go d.classify(page)
	}
}

func (d *chromiumDriver) ownerPage(session string) string {
	if t := d.target(session); t != nil && t.page != nil {
		return t.page.ID
	}
	return ""
}

func wallTime(sec float64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(0, int64(sec*1e9)).UTC().Format(time.RFC3339Nano)
}

func applyResponse(e *har.Entry, r *cdpResponse, extra *cdpExtraResponse) {
	e.Response.Status = r.Status
	e.Response.StatusText = r.StatusText
	e.Response.HTTPVersion = r.Protocol
	e.Response.Headers = har.SortedHeaders(r.Headers)
	e.Response.Content.MimeType = r.MimeType
	e.ServerIPAddress = r.RemoteIPAddress
	if e.Request.HTTPVersion == "" {
		e.Request.HTTPVersion = r.Protocol
	}
	if extra == nil {
		return
	}
	if len(extra.headers) > 0 {
		e.Response.Headers = har.SortedHeaders(extra.headers)
	}
	if extra.status > 0 {
		e.Response.Status = extra.status
	}
}

func applyRequestHeaders(e *har.Entry, headers []har.Header) {
	e.Request.Headers = headers
	if mime := har.HeaderValue(headers, "Content-Type"); mime != "" || e.Request.PostData.Text == "" {
		e.Request.PostData.MimeType = mime
	}
}

func (d *chromiumDriver) onRequest(ev rpc.Event) {
	var p struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL         string     `json:"url"`
			URLFragment string     `json:"urlFragment"`
			Method      string     `json:"method"`
			Headers     cdpHeaders `json:"headers"`
			PostData    *string    `json:"postData"`
			HasPostData bool       `json:"hasPostData"`
		} `json:"request"`
		WallTime             float64      `json:"wallTime"`
		RedirectResponse     *cdpResponse `json:"redirectResponse"`
		RedirectHasExtraInfo *bool        `json:"redirectHasExtraInfo"`
	}
	if json.Unmarshal(ev.Params, &p) != nil || p.RequestID == "" {
		return
	}
	key := reqKey(ev.Session, p.RequestID)
	announced := har.SortedHeaders(p.Request.Headers)
	headers := map[string]string(p.Request.Headers)
	var redirected *cdpExtraResponse
	var restore *cdpHop
	d.mu.Lock()
	x := d.exchangeLocked(key)
	if p.RedirectResponse != nil {
		prev := x.hop
		if prev != nil && p.RedirectHasExtraInfo != nil && !*p.RedirectHasExtraInfo {
			x.forgetRequestWait(prev)
			if prev.extra != nil {
				x.reqExtra = append([]cdpHeaders{prev.extra}, x.reqExtra...)
				prev.extra, restore = nil, prev
			}
		}
		var id uint64
		if prev != nil {
			id = prev.id
		}
		redirected = x.takeResponse(id, p.RedirectHasExtraInfo)
		x.hop = nil
	}
	var extra cdpHeaders
	if len(x.reqExtra) > 0 {
		extra, x.reqExtra = x.reqExtra[0], x.reqExtra[1:]
		headers = extra
	}
	d.mu.Unlock()
	if restore != nil {
		d.rec.Amend(restore.id, func(e *har.Entry) { applyRequestHeaders(e, restore.headers) })
	}
	if p.RedirectResponse != nil {
		next := p.Request.URL
		d.rec.End(key, func(e *har.Entry) {
			applyResponse(e, p.RedirectResponse, redirected)
			e.Response.RedirectURL = next
			e.Response.BodySize = int64(p.RedirectResponse.EncodedDataLength)
		})
	}
	e := har.Entry{
		StartedDateTime: wallTime(p.WallTime),
		PageRef:         d.ownerPage(ev.Session),
		Request: har.Request{
			Method:      p.Request.Method,
			URL:         p.Request.URL + p.Request.URLFragment,
			Headers:     har.SortedHeaders(headers),
			QueryString: har.QueryOf(p.Request.URL),
		},
	}
	e.Request.PostData.MimeType = har.HeaderValue(e.Request.Headers, "Content-Type")
	if p.Request.PostData != nil {
		e.Request.PostData.Text = *p.Request.PostData
		e.Request.BodySize = int64(len(*p.Request.PostData))
	}
	d.rec.Begin(key, e)
	if id := d.rec.Ref(key); id != 0 {
		hop := &cdpHop{id: id, headers: announced, extra: extra}
		d.mu.Lock()
		x = d.exchangeLocked(key)
		x.hop = hop
		if extra == nil {
			x.reqWait = append(x.reqWait, hop)
		}
		d.mu.Unlock()
	}
	if p.Request.HasPostData && p.Request.PostData == nil && d.rec.Has(key) {
		session, id := ev.Session, p.RequestID
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
			defer cancel()
			var res struct {
				PostData string `json:"postData"`
			}
			if d.rpc.Call(ctx, session, "Network.getRequestPostData", map[string]any{"requestId": id}, &res) != nil {
				return
			}
			if len(res.PostData) > maxPostDataSize {
				res.PostData = res.PostData[:maxPostDataSize]
			}
			d.rec.Update(key, func(e *har.Entry) {
				e.Request.PostData.Text = res.PostData
				e.Request.BodySize = int64(len(res.PostData))
			})
		}()
	}
}

func (d *chromiumDriver) onRequestExtra(ev rpc.Event) {
	var p struct {
		RequestID string     `json:"requestId"`
		Headers   cdpHeaders `json:"headers"`
	}
	if json.Unmarshal(ev.Params, &p) != nil || p.RequestID == "" {
		return
	}
	if p.Headers == nil {
		p.Headers = cdpHeaders{}
	}
	key := reqKey(ev.Session, p.RequestID)
	var hop *cdpHop
	d.mu.Lock()
	x := d.exchangeLocked(key)
	if len(x.reqWait) > 0 {
		hop, x.reqWait = x.reqWait[0], x.reqWait[1:]
		hop.extra = p.Headers
	} else {
		x.reqExtra = append(x.reqExtra, p.Headers)
	}
	d.mu.Unlock()
	if hop == nil || len(p.Headers) == 0 {
		return
	}
	d.rec.Amend(hop.id, func(e *har.Entry) {
		e.Request.Headers = har.SortedHeaders(p.Headers)
		if e.Request.PostData.MimeType == "" {
			e.Request.PostData.MimeType = har.HeaderValue(e.Request.Headers, "Content-Type")
		}
	})
}

func (d *chromiumDriver) onResponse(ev rpc.Event) {
	var p struct {
		RequestID    string      `json:"requestId"`
		Response     cdpResponse `json:"response"`
		HasExtraInfo *bool       `json:"hasExtraInfo"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return
	}
	key := reqKey(ev.Session, p.RequestID)
	d.mu.Lock()
	x := d.exchangeLocked(key)
	var id uint64
	if x.hop != nil {
		id = x.hop.id
		if p.HasExtraInfo != nil && !*p.HasExtraInfo {
			x.forgetRequestWait(x.hop)
		}
	}
	extra := x.takeResponse(id, p.HasExtraInfo)
	d.mu.Unlock()
	d.rec.Update(key, func(e *har.Entry) { applyResponse(e, &p.Response, extra) })
}

func (d *chromiumDriver) onResponseExtra(ev rpc.Event) {
	var p struct {
		RequestID  string     `json:"requestId"`
		Headers    cdpHeaders `json:"headers"`
		StatusCode int        `json:"statusCode"`
	}
	if json.Unmarshal(ev.Params, &p) != nil || p.RequestID == "" {
		return
	}
	key := reqKey(ev.Session, p.RequestID)
	var id uint64
	d.mu.Lock()
	x := d.exchangeLocked(key)
	if len(x.respWait) > 0 {
		id, x.respWait = x.respWait[0].id, x.respWait[1:]
		if x.done && len(x.respWait) == 0 {
			delete(d.extras, key)
		}
	} else if x.done {
		delete(d.extras, key)
	} else {
		x.respExtra = append(x.respExtra, cdpExtraResponse{headers: p.Headers, status: p.StatusCode})
	}
	d.mu.Unlock()
	if id == 0 || len(p.Headers) == 0 {
		return
	}
	d.rec.Amend(id, func(e *har.Entry) { e.Response.Headers = har.SortedHeaders(p.Headers) })
}

func (d *chromiumDriver) onData(ev rpc.Event) {
	var p struct {
		RequestID  string  `json:"requestId"`
		DataLength float64 `json:"dataLength"`
	}
	if json.Unmarshal(ev.Params, &p) != nil || p.DataLength <= 0 {
		return
	}
	d.rec.Grow(reqKey(ev.Session, p.RequestID), int64(p.DataLength))
}

func (d *chromiumDriver) onFinished(ev rpc.Event) {
	var p struct {
		RequestID         string  `json:"requestId"`
		EncodedDataLength float64 `json:"encodedDataLength"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return
	}
	key := reqKey(ev.Session, p.RequestID)
	d.exchangeEnded(key)
	if !d.rec.Has(key) {
		return
	}
	session, id, size := ev.Session, p.RequestID, int64(p.EncodedDataLength)
	unpacked := d.rec.Received(key)
	go func() {
		var res struct {
			Body          string `json:"body"`
			Base64Encoded bool   `json:"base64Encoded"`
		}
		got := false
		if size <= netlog.MaxBodyBytes && unpacked <= netlog.MaxBodyBytes {
			d.sem <- struct{}{}
			ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
			got = d.rpc.Call(ctx, session, "Network.getResponseBody", map[string]any{"requestId": id}, &res) == nil
			cancel()
			<-d.sem
		}
		d.rec.End(key, func(e *har.Entry) {
			e.Response.BodySize = size
			if got {
				har.SetBodyEncoded(e, res.Body, res.Base64Encoded, netlog.MaxBodyBytes)
			} else if e.Response.Content.Size == 0 {
				e.Response.Content.Size = max(size, unpacked)
			}
		})
	}()
}

func (d *chromiumDriver) onFailed(ev rpc.Event) {
	var p struct {
		RequestID string `json:"requestId"`
		ErrorText string `json:"errorText"`
		Canceled  bool   `json:"canceled"`
	}
	if json.Unmarshal(ev.Params, &p) != nil {
		return
	}
	d.exchangeEnded(reqKey(ev.Session, p.RequestID))
	d.rec.End(reqKey(ev.Session, p.RequestID), func(e *har.Entry) {
		if e.Response.Status == 0 {
			e.Response.StatusText = p.ErrorText
			if p.Canceled && p.ErrorText == "" {
				e.Response.StatusText = "canceled"
			}
		}
	})
}

func (d *chromiumDriver) onWebSocket(ev rpc.Event) {
	var p struct {
		RequestID string  `json:"requestId"`
		URL       string  `json:"url"`
		WallTime  float64 `json:"wallTime"`
		Request   struct {
			Headers cdpHeaders `json:"headers"`
		} `json:"request"`
		Response struct {
			Status      int        `json:"status"`
			StatusText  string     `json:"statusText"`
			Headers     cdpHeaders `json:"headers"`
			Opcode      float64    `json:"opcode"`
			PayloadData string     `json:"payloadData"`
		} `json:"response"`
	}
	if json.Unmarshal(ev.Params, &p) != nil || p.RequestID == "" {
		return
	}
	key := reqKey(ev.Session, "ws:"+p.RequestID)
	switch ev.Method {
	case "Network.webSocketCreated":
		d.rec.Begin(key, har.Entry{
			PageRef: d.ownerPage(ev.Session),
			Request: har.Request{Method: "GET", URL: p.URL, QueryString: har.QueryOf(p.URL)},
		})
	case "Network.webSocketWillSendHandshakeRequest":
		d.rec.Update(key, func(e *har.Entry) {
			e.Request.Headers = har.SortedHeaders(p.Request.Headers)
			if ts := wallTime(p.WallTime); ts != "" {
				e.StartedDateTime = ts
			}
		})
	case "Network.webSocketHandshakeResponseReceived":
		d.rec.Update(key, func(e *har.Entry) {
			e.Response.Status = p.Response.Status
			e.Response.StatusText = p.Response.StatusText
			e.Response.Headers = har.SortedHeaders(p.Response.Headers)
		})
	case "Network.webSocketFrameSent":
		d.rec.WSFrame(key, true, int(p.Response.Opcode), p.Response.PayloadData)
	case "Network.webSocketFrameReceived":
		d.rec.WSFrame(key, false, int(p.Response.Opcode), p.Response.PayloadData)
	case "Network.webSocketClosed":
		d.rec.End(key, nil)
	}
}
