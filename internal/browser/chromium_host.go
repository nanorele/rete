package browser

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"rete/internal/browser/embed"
	"rete/internal/browser/rpc"
	"rete/pkg/urlbar"
)

const (
	launcherURL  = "data:text/html,<title>Rete</title>"
	openPopup    = "window.open('about:blank','_blank','popup,noopener');1"
	markerWidth  = 600
	defaultWidth = 1280
	tabbedInset  = 56
	pausedWait   = 1500 * time.Millisecond
)

type pageRole int

const (
	rolePage pageRole = iota
	roleService
	roleForeign
)

func (d *chromiumDriver) hosted() bool { return d.s.view != nil }

func (d *chromiumDriver) wins() frameHost {
	if d.host != nil {
		return d.host
	}
	return d.s.view
}

func (d *chromiumDriver) roleOf(info cdpTargetInfo) pageRole {
	if !d.hosted() || info.Type != "page" {
		return rolePage
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case info.TargetID == d.launcherID, d.parked[info.TargetID]:
		return roleService
	case d.parkNext && info.OpenerID == "":
		d.parked[info.TargetID] = true
		d.parkNext = false
		return roleService
	case d.context != "" && info.Context != "" && info.Context != d.context:
		return roleForeign
	}
	return rolePage
}

func (d *chromiumDriver) claimLoop() {
	host := d.s.view.Host.Handle
	scan := &embed.FrameScan{Pid: d.s.pid(), Host: host}
	d.expectWindow()
	for {
		for _, h := range scan.Frames() {
			embed.ClaimFrame(h, host)
		}
		wait := 25 * time.Millisecond
		if time.Now().UnixNano() < d.eager.Load() {
			wait = 2 * time.Millisecond
		}
		select {
		case <-d.s.done:
			return
		case <-time.After(wait):
		}
	}
}

func (d *chromiumDriver) expectWindow() {
	d.eager.Store(time.Now().Add(5 * time.Second).UnixNano())
}

func (d *chromiumDriver) pause(ctx context.Context, dur time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.s.done:
		return ErrSessionClosed
	case <-time.After(dur):
		return nil
	}
}

func (d *chromiumDriver) startHosted(ctx context.Context) error {
	for d.launcherID == "" {
		var existing struct {
			TargetInfos []cdpTargetInfo `json:"targetInfos"`
		}
		if err := d.rpc.Call(ctx, "", "Target.getTargets", nil, &existing); err != nil {
			return err
		}
		for _, t := range existing.TargetInfos {
			if t.Type == "page" && strings.HasPrefix(t.URL, launcherURL) {
				d.mu.Lock()
				d.launcherID, d.context = t.TargetID, t.Context
				d.mu.Unlock()
			}
		}
		if d.launcherID == "" && d.pause(ctx, 20*time.Millisecond) != nil {
			return errors.New("the browser did not report its first window")
		}
	}
	if err := d.rpc.Call(ctx, "", "Target.setAutoAttach", map[string]any{
		"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true,
	}, nil); err != nil {
		return err
	}
	select {
	case <-d.launcherReady:
	case <-ctx.Done():
		return errors.New("the browser did not report its first window")
	}
	scan := &embed.FrameScan{Pid: d.s.pid(), Host: d.s.view.Host.Handle}
	var frame uintptr
	for frame == 0 {
		for _, h := range scan.Frames() {
			if embed.FrameShown(h) {
				frame = h
				break
			}
		}
		if frame == 0 && d.pause(ctx, 2*time.Millisecond) != nil {
			return errors.New("the browser did not open a window")
		}
	}
	d.wins().Park(frame)
	if win, err := d.windowOf(ctx, d.launcherID); err == nil {
		d.mu.Lock()
		d.windows[win] = true
		d.mu.Unlock()
	}

	d.mu.Lock()
	d.parkNext = true
	d.mu.Unlock()
	var res struct {
		TargetID string `json:"targetId"`
	}
	err := d.rpc.Call(ctx, "", "Target.createTarget", map[string]any{"url": urlbar.Blank, "newWindow": true}, &res)
	d.mu.Lock()
	d.parkNext = false
	if err == nil {
		d.parked[res.TargetID] = true
	}
	d.mu.Unlock()
	if err != nil {
		return nil
	}
	if win, err := d.windowWait(ctx, res.TargetID); err == nil {
		_ = d.frameOf(ctx, win, func(hwnd uintptr, _ int) error {
			d.wins().Park(hwnd)
			d.mu.Lock()
			d.tabbed[win] = true
			d.mu.Unlock()
			return nil
		})
	}
	return nil
}

func (d *chromiumDriver) windowWait(ctx context.Context, targetID string) (int, error) {
	deadline := time.Now().Add(windowTimeout)
	for {
		win, err := d.windowOf(ctx, targetID)
		if err == nil {
			return win, nil
		}
		var rerr *rpc.Error
		if !errors.As(err, &rerr) || time.Now().After(deadline) {
			return 0, err
		}
		if err := d.pause(ctx, 15*time.Millisecond); err != nil {
			return 0, err
		}
	}
}

func (d *chromiumDriver) setWidth(ctx context.Context, win, width int) error {
	return d.rpc.Call(ctx, "", "Browser.setWindowBounds", map[string]any{
		"windowId": win,
		"bounds":   map[string]any{"width": width},
	}, nil)
}

func (d *chromiumDriver) frameOf(ctx context.Context, win int, use func(hwnd uintptr, inset int) error) error {
	d.locMu.Lock()
	defer d.locMu.Unlock()
	d.expectWindow()
	if err := d.setWidth(ctx, win, markerWidth); err != nil {
		return err
	}
	find := d.findMarked
	if find == nil {
		find = d.scanMarked
	}
	frame, inset, err := find(ctx)
	if err != nil {
		return err
	}
	return use(frame, inset)
}

func (d *chromiumDriver) scanMarked(ctx context.Context) (uintptr, int, error) {
	scan := &embed.FrameScan{Pid: d.s.pid(), Host: d.s.view.Host.Handle}
	deadline := time.Now().Add(windowTimeout)
	var frame uintptr
	for frame == 0 {
		for _, h := range scan.Frames() {
			if w := embed.FrameWidth(h); w >= markerWidth-4 && w <= markerWidth+4 && embed.FrameShown(h) {
				frame = h
				break
			}
		}
		if frame != 0 {
			break
		}
		if time.Now().After(deadline) {
			return 0, 0, errors.New("the browser did not open a window")
		}
		if err := d.pause(ctx, 3*time.Millisecond); err != nil {
			return 0, 0, err
		}
	}
	inset := 0
	for i := 0; i < 40; i++ {
		if in, ok := embed.FrameTopInset(frame); ok {
			inset = in
			break
		}
		if d.pause(ctx, 10*time.Millisecond) != nil {
			break
		}
	}
	return frame, inset, nil
}

func (d *chromiumDriver) place(ctx context.Context, p *Page) error {
	win, err := d.windowWait(ctx, p.ID)
	if err != nil {
		return err
	}
	var frame uintptr
	err = d.frameOf(ctx, win, func(hwnd uintptr, _ int) error {
		if !d.wins().Add(hwnd) {
			return errors.New("the browser window could not be hosted")
		}
		frame = hwnd
		d.mu.Lock()
		d.frames[p.ID] = hwnd
		d.windows[win] = true
		d.mu.Unlock()
		return nil
	})
	if err != nil {
		return err
	}
	d.wins().Show(frame)
	return nil
}

func (d *chromiumDriver) openHosted(ctx context.Context) (*Page, error) {
	ch := make(chan *Page, 1)
	d.mu.Lock()
	d.own = ch
	sid := d.launcherSID
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.own == ch {
			d.own = nil
		}
		d.mu.Unlock()
	}()
	d.expectWindow()
	if err := d.rpc.Call(ctx, sid, "Runtime.evaluate", map[string]any{
		"expression": openPopup, "userGesture": true,
	}, nil); err != nil {
		return nil, err
	}
	var p *Page
	select {
	case p = <-ch:
	case <-ctx.Done():
		return nil, errors.New("the browser did not open a new tab")
	case <-d.s.done:
		return nil, ErrSessionClosed
	}
	if err := d.place(ctx, p); err != nil {
		d.s.removePage(p.ID)
		d.rpc.Post("", "Target.closeTarget", map[string]any{"targetId": p.ID})
		return nil, err
	}
	return p, nil
}

func (d *chromiumDriver) attachedHosted(t *cdpTarget, page *Page, info cdpTargetInfo, role pageRole) (foreign bool) {
	d.mu.Lock()
	d.targets[t.session] = t
	launcher := info.TargetID == d.launcherID
	if launcher && d.launcherSID == "" {
		d.launcherSID = t.session
		close(d.launcherReady)
	}
	var own chan *Page
	orphan := false
	switch {
	case page == nil:
	case info.OpenerID != "" && info.OpenerID == d.launcherID:
		page.opener = ""
		own, d.own = d.own, nil
		orphan = own == nil
	default:
		t.undecided = true
		t.paused = make(chan cdpPaused, 1)
		d.pending[info.TargetID] = page
		foreign = true
	}
	d.mu.Unlock()
	switch {
	case orphan:
		d.rpc.Post("", "Target.closeTarget", map[string]any{"targetId": info.TargetID})
	case own != nil:
		d.s.addPage(page)
		own <- page
	case foreign:
		d.rpc.Post(t.session, "Fetch.enable", map[string]any{
			"patterns": []any{map[string]any{"urlPattern": "*", "resourceType": "Document"}},
		})
	}
	if role == roleForeign || (info.Type != "worker" && strings.HasPrefix(info.URL, "devtools://")) {
		go d.surfaceTarget(info.TargetID)
	}
	return foreign
}

func (d *chromiumDriver) surfaceTarget(targetID string) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	win, err := d.windowWait(ctx, targetID)
	if err != nil {
		return
	}
	d.mu.Lock()
	ours := d.windows[win] || d.tabbed[win]
	d.mu.Unlock()
	if !ours {
		d.surface(win)
	}
}

func (d *chromiumDriver) hold(ev rpc.Event) bool {
	switch ev.Method {
	case "Fetch.requestPaused", "Target.attachedToTarget", "Target.detachedFromTarget":
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.targets[ev.Session]
	if t == nil || !t.undecided {
		return false
	}
	t.buffer = append(t.buffer, ev)
	return true
}

func (d *chromiumDriver) onPaused(ev rpc.Event) {
	var p struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL     string     `json:"url"`
			Headers cdpHeaders `json:"headers"`
		} `json:"request"`
	}
	if json.Unmarshal(ev.Params, &p) != nil || p.RequestID == "" {
		return
	}
	d.mu.Lock()
	t := d.targets[ev.Session]
	keep := t != nil && t.undecided && t.held == nil
	if keep {
		req := cdpPaused{id: p.RequestID, url: p.Request.URL}
		for k, v := range p.Request.Headers {
			if strings.EqualFold(k, "Referer") {
				req.referrer = v
			}
		}
		t.held = &req
		select {
		case t.paused <- req:
		default:
		}
	}
	d.mu.Unlock()
	if !keep {
		d.rpc.Post(ev.Session, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID})
	}
}

func (d *chromiumDriver) release(t *cdpTarget) {
	for {
		d.mu.Lock()
		batch := t.buffer
		t.buffer = nil
		if len(batch) == 0 {
			t.undecided = false
			held := t.held
			t.held = nil
			delete(d.pending, t.id)
			d.mu.Unlock()
			if held != nil {
				d.rpc.Post(t.session, "Fetch.continueRequest", map[string]any{"requestId": held.id})
			}
			d.rpc.Post(t.session, "Fetch.disable", nil)
			return
		}
		d.mu.Unlock()
		for _, ev := range batch {
			d.dispatch(ev)
		}
	}
}

func (d *chromiumDriver) discard(t *cdpTarget) {
	d.mu.Lock()
	t.undecided = false
	t.buffer = nil
	t.held = nil
	t.page = nil
	delete(d.pending, t.id)
	d.mu.Unlock()
}

func (d *chromiumDriver) forget(targetID string) {
	d.mu.Lock()
	frame := d.frames[targetID]
	delete(d.frames, targetID)
	delete(d.pending, targetID)
	delete(d.parked, targetID)
	d.spare = withoutPage(d.spare, targetID)
	d.held = withoutPage(d.held, targetID)
	d.mu.Unlock()
	if frame != 0 && d.hosted() {
		d.wins().Drop(frame)
	}
}

func withoutPage(pages []*Page, id string) []*Page {
	return slices.DeleteFunc(pages, func(p *Page) bool { return p.ID == id })
}

func (d *chromiumDriver) adopt(t *cdpTarget, p *Page, info cdpTargetInfo) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	win, err := d.windowWait(ctx, p.ID)
	if err != nil {
		d.discard(t)
		return
	}
	d.mu.Lock()
	tabbed := d.tabbed[win]
	d.mu.Unlock()
	var frame uintptr
	if !tabbed {
		err = d.frameOf(ctx, win, func(hwnd uintptr, inset int) error {
			if inset > tabbedInset {
				tabbed = true
				d.mu.Lock()
				d.tabbed[win] = true
				d.mu.Unlock()
				return d.setWidth(ctx, win, defaultWidth)
			}
			if !d.wins().Add(hwnd) {
				return errors.New("the browser window could not be hosted")
			}
			frame = hwnd
			d.mu.Lock()
			d.frames[p.ID] = hwnd
			d.windows[win] = true
			d.mu.Unlock()
			return nil
		})
		if err != nil {
			tabbed = true
		}
	}
	if tabbed {
		d.reopen(ctx, t, p, info)
		return
	}
	d.s.addPage(p)
	d.release(t)
	d.wins().Show(frame)
	d.s.pageOpened(p)
}

func (d *chromiumDriver) reopen(ctx context.Context, t *cdpTarget, p *Page, info cdpTargetInfo) {
	url, referrer := info.URL, ""
	if urlbar.IsBlank(url) {
		select {
		case req := <-t.paused:
			url, referrer = req.url, req.referrer
		case <-time.After(pausedWait):
			var res struct {
				TargetInfo cdpTargetInfo `json:"targetInfo"`
			}
			if d.rpc.Call(ctx, "", "Target.getTargetInfo", map[string]any{"targetId": p.ID}, &res) == nil {
				url = res.TargetInfo.URL
			}
		case <-d.s.done:
			return
		}
	}
	d.discard(t)
	_ = d.rpc.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": p.ID}, nil)
	if newTabURL(url) {
		url = urlbar.Blank
	}
	d.s.openMu.Lock()
	np, err := d.openHosted(ctx)
	d.s.openMu.Unlock()
	if err != nil {
		return
	}
	np.mu.Lock()
	np.opener = info.OpenerID
	np.mu.Unlock()
	if !urlbar.IsBlank(url) {
		params := map[string]any{"url": url}
		if referrer != "" {
			params["referrer"] = referrer
		}
		_ = d.rpc.Call(ctx, np.native, "Page.navigate", params, nil)
	}
	d.s.pageOpened(np)
}

func newTabURL(url string) bool {
	for _, p := range []string{"chrome://newtab", "chrome://new-tab-page", "edge://newtab", "chrome-search://", "about:newtab"} {
		if strings.HasPrefix(url, p) {
			return true
		}
	}
	return false
}

func (d *chromiumDriver) schemeParams() map[string]any {
	value := d.s.scheme().media()
	if value == "" {
		return nil
	}
	return map[string]any{"features": []any{map[string]any{"name": "prefers-color-scheme", "value": value}}}
}

func (d *chromiumDriver) applyScheme(context.Context) error {
	media := d.schemeParams()
	if media == nil {
		media = map[string]any{"features": []any{}}
	}
	d.mu.Lock()
	var sessions []string
	for sid, t := range d.targets {
		if (t.kind == "page" || t.kind == "iframe") && t.id != d.launcherID && !d.parked[t.id] {
			sessions = append(sessions, sid)
		}
	}
	d.mu.Unlock()
	for _, sid := range sessions {
		d.rpc.Post(sid, "Emulation.setEmulatedMedia", media)
	}
	return nil
}
