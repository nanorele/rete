package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// A Chromium browser hosted in the application window.
//
// An ordinary browser window has a tab strip and toolbars. Clipping them away
// hides them from the eye but not from the browser, which keeps treating the
// mouse as hovering over them whenever the pointer is where they would be:
// tab previews and the like pop up over the application. So a hosted browser
// has no such window on display at all. Every page gets a window of its own,
// of the kind browsers give to installed web applications: a title bar and
// the page, nothing to hover.
//
// Such windows cannot be asked for over the protocol. They are opened the way
// a page opens a popup, from a window that is of that kind already: the
// launcher, the window the browser is started with. It is never shown.
//
// What the browser itself opens as a new tab (a link with a target, the
// "open in new tab" command) ends up in an ordinary window all the same. One
// such window is kept, out of sight, to receive them; each tab that lands
// there is closed before it loads anything and its address is opened again
// in a window of the right kind.

const (
	// launcherURL is the page of the window the others are opened from.
	launcherURL = "data:text/html,<title>Rete</title>"
	openPopup   = "window.open('about:blank','_blank','popup,noopener');1"
	// markerWidth is the width, in density-independent units, a window is
	// given to tell it apart from the browser's other windows.
	markerWidth  = 600
	defaultWidth = 1280
	// tabbedInset is the height above the page, in the same units, from
	// which a window has more than a title bar: a tab strip and a toolbar.
	tabbedInset = 56
	pausedWait  = 1500 * time.Millisecond
)

type pageRole int

const (
	// rolePage is a page of the profile: one somebody browses.
	rolePage pageRole = iota
	// roleService is a window that only serves the hosting.
	roleService
	// roleForeign is a page of another browsing context, such as a private
	// window: it is not part of the profile.
	roleForeign
)

func (d *chromiumDriver) hosted() bool { return d.s.view != nil }

func (d *chromiumDriver) wins() frameHost {
	if d.host != nil {
		return d.host
	}
	return d.s.view
}

// roleOf tells what a target is to a hosted browser.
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

// claimLoop keeps the browser's windows out of the taskbar and the window
// switcher. A window is created some time before it is shown; making it an
// owned window of the application in between means it never has a button.
// The loop looks often while a window is expected and rarely otherwise.
func (d *chromiumDriver) claimLoop() {
	host := d.s.view.host.Handle
	scan := &frameScan{pid: d.s.pid(), host: host}
	d.expectWindow()
	for {
		for _, h := range scan.frames() {
			claimFrame(h, host)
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

// startHosted sets the browser up for hosting: the launcher is found and put
// away, and so is the window that receives the tabs the browser opens.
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
	// The launcher is the only window so far.
	scan := &frameScan{pid: d.s.pid(), host: d.s.view.host.Handle}
	var frame uintptr
	for frame == 0 {
		for _, h := range scan.frames() {
			if frameShown(h) {
				frame = h
				break
			}
		}
		if frame == 0 && d.pause(ctx, 2*time.Millisecond) != nil {
			return errors.New("the browser did not open a window")
		}
	}
	d.wins().park(frame)
	if win, err := d.windowOf(ctx, d.launcherID); err == nil {
		d.mu.Lock()
		d.windows[win] = true
		d.mu.Unlock()
	}

	// The window for the tabs the browser opens by itself. Without it the
	// browser would make one whenever it needs it; those are recognized as
	// well, only later.
	d.mu.Lock()
	d.parkNext = true
	d.mu.Unlock()
	var res struct {
		TargetID string `json:"targetId"`
	}
	err := d.rpc.Call(ctx, "", "Target.createTarget", map[string]any{"url": BlankURL, "newWindow": true}, &res)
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
			d.wins().park(hwnd)
			d.mu.Lock()
			d.tabbed[win] = true
			d.mu.Unlock()
			return nil
		})
	}
	return nil
}

// windowWait is windowOf for a target that was just created: the browser
// announces a page a little before it has given it a window.
func (d *chromiumDriver) windowWait(ctx context.Context, targetID string) (int, error) {
	deadline := time.Now().Add(windowTimeout)
	for {
		win, err := d.windowOf(ctx, targetID)
		if err == nil {
			return win, nil
		}
		var rerr *rpcError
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

// frameOf finds the window the protocol knows as win among the windows of the
// browser process and hands it to use, together with the height of what the
// browser draws above the page.
//
// The protocol and the desktop name windows differently and neither knows the
// other's names. The window is given a width no other window has and is found
// by it. One window at a time is looked for, and use runs before the next
// search starts: it is expected to take the window out of the running.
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

// scanMarked looks through the windows of the browser process for the one
// with the marker width, and measures what it has above the page.
func (d *chromiumDriver) scanMarked(ctx context.Context) (uintptr, int, error) {
	scan := &frameScan{pid: d.s.pid(), host: d.s.view.host.Handle}
	deadline := time.Now().Add(windowTimeout)
	var frame uintptr
	for frame == 0 {
		for _, h := range scan.frames() {
			if w := frameWidth(h); w >= markerWidth-4 && w <= markerWidth+4 && frameShown(h) {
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
	// The page area appears a moment after the window does.
	inset := 0
	for i := 0; i < 40; i++ {
		if in, ok := frameTopInset(frame); ok {
			inset = in
			break
		}
		if d.pause(ctx, 10*time.Millisecond) != nil {
			break
		}
	}
	return frame, inset, nil
}

// place moves the window of a page into the view and puts it in front.
func (d *chromiumDriver) place(ctx context.Context, p *Page) error {
	win, err := d.windowWait(ctx, p.ID)
	if err != nil {
		return err
	}
	var frame uintptr
	err = d.frameOf(ctx, win, func(hwnd uintptr, _ int) error {
		if !d.wins().add(hwnd) {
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
	d.wins().show(frame)
	return nil
}

// openHosted opens a window for a new page from the launcher, the way a page
// opens a popup, which is what gives it a window without a tab strip.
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

// attachedHosted files a target that attached to a hosted browser. It
// reports whether the target is a page the browser opened by itself, which
// adopt has to find a place for.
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
		// Opened by openHosted. The launcher is not an opener anybody
		// should hear about.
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
		// Nobody is waiting for it any more.
		d.rpc.Post("", "Target.closeTarget", map[string]any{"targetId": info.TargetID})
	case own != nil:
		d.s.addPage(page)
		own <- page
	case foreign:
		// The request for its document is stopped until it is known whether
		// the page stays in this window.
		d.rpc.Post(t.session, "Fetch.enable", map[string]any{
			"patterns": []any{map[string]any{"urlPattern": "*", "resourceType": "Document"}},
		})
	}
	if role == roleForeign || (info.Type != "worker" && strings.HasPrefix(info.URL, "devtools://")) {
		go d.surfaceTarget(info.TargetID)
	}
	return foreign
}

// surfaceTarget brings the window of a target that is not hosted, such as
// detached developer tools or a private window, onto the desktop.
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

// hold keeps back what an undecided page reports. It reports whether the
// event was taken.
func (d *chromiumDriver) hold(ev rpcEvent) bool {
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

func (d *chromiumDriver) onPaused(ev rpcEvent) {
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

// release lets a page that stays where it is go on: what it reported while it
// was held back is processed, in order, and its document request is sent.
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

// discard drops a page that is not going to stay, with all it reported.
func (d *chromiumDriver) discard(t *cdpTarget) {
	d.mu.Lock()
	t.undecided = false
	t.buffer = nil
	t.held = nil
	t.page = nil
	delete(d.pending, t.id)
	d.mu.Unlock()
}

// forget drops what is kept about a target that is gone.
func (d *chromiumDriver) forget(targetID string) {
	d.mu.Lock()
	frame := d.frames[targetID]
	delete(d.frames, targetID)
	delete(d.pending, targetID)
	delete(d.parked, targetID)
	d.mu.Unlock()
	if frame != 0 && d.hosted() {
		d.wins().drop(frame)
	}
}

// adopt finds a place for a page the browser opened by itself. A popup has a
// window of the right kind and is moved into the view as it is, with its link
// to the page that opened it intact. A tab of an ordinary window is opened
// again in a window of the right kind.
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
				// An ordinary window after all: one the person asked for
				// with "new window". Its width is given back so it is not
				// mistaken for the next window looked for.
				tabbed = true
				d.mu.Lock()
				d.tabbed[win] = true
				d.mu.Unlock()
				return d.setWidth(ctx, win, defaultWidth)
			}
			if !d.wins().add(hwnd) {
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
			// Its window cannot be hosted: a new one can.
			tabbed = true
		}
	}
	if tabbed {
		d.reopen(ctx, t, p, info)
		return
	}
	d.s.addPage(p)
	d.release(t)
	d.wins().show(frame)
	d.s.pageOpened(p)
}

// reopen replaces a tab the browser opened in an ordinary window by a page in
// a window of its own, showing the same address. The tab is closed before its
// document was requested, so the address is requested once.
func (d *chromiumDriver) reopen(ctx context.Context, t *cdpTarget, p *Page, info cdpTargetInfo) {
	url, referrer := info.URL, ""
	if IsBlank(url) {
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
		url = BlankURL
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
	if !IsBlank(url) {
		params := map[string]any{"url": url}
		if referrer != "" {
			params["referrer"] = referrer
		}
		_ = d.rpc.Call(ctx, np.native, "Page.navigate", params, nil)
	}
	d.s.pageOpened(np)
}

// newTabURL reports whether a URL is the browser's own new tab page, which
// has no place in a hosted browser: the application has its own.
func newTabURL(url string) bool {
	for _, p := range []string{"chrome://newtab", "chrome://new-tab-page", "edge://newtab", "chrome-search://", "about:newtab"} {
		if strings.HasPrefix(url, p) {
			return true
		}
	}
	return false
}

// schemeParams is the colour scheme pages are told the person prefers, as the
// parameters of the emulation command, or nil while the browser's own
// setting applies.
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
