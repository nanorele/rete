// Package explorer is the Explorer section: browser tabs rendered by the
// engines installed on the machine, grouped into session profiles. A profile
// has its own browser data, its own proxy and its own request journal.
package explorer

import (
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rete/internal/browser"
	"rete/internal/har"
	harui "rete/internal/ui/har"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// ID is the sidebar section identifier of the Explorer.
const ID = "explorer"

// A page that could not be opened is tried again a few times before the
// failure is shown.
const (
	openRetries    = 2
	openRetryDelay = 900 * time.Millisecond
)

const saveDebounce = 500 * time.Millisecond

// Host is what the Explorer needs from the application on every frame.
type Host struct {
	Theme  *material.Theme
	Window *app.Window
	// Native is the application window browser pages are embedded in.
	Native browser.NativeHost
	// Origin is the top-left corner of the section's content area, in pixels
	// of the application window.
	Origin image.Point

	CreateFile func(name string) (io.WriteCloser, error)
	RunEntry   func(*har.Entry)
	Confirm    func(title, detail string, do func())
	// PickColor opens the application's colour picker at the pointer,
	// starting from current; picked is called for every colour chosen.
	// PickingColor tells whether that picker is open.
	PickColor    func(current color.NRGBA, picked func(color.NRGBA))
	PickingColor bool
}

// Tab is one browser tab. Its page lives in the browser of its profile and is
// created the first time the tab is shown.
type Tab struct {
	ProfileID string
	URL       string
	Title     string
	typed     bool

	sess     *browser.Session
	page     *browser.Page
	info     browser.PageInfo
	opening  bool
	detached bool
	closed   bool
	errText  string
	gen      int
	// retries counts the attempts to open the page that failed in a row;
	// retryAt is when the next one may start.
	retries   int
	retryAt   time.Time
	retryWake time.Time

	TabBtn   widget.Clickable
	CloseBtn widget.Clickable
}

func (t *Tab) label() string {
	if s := strings.TrimSpace(t.Title); s != "" {
		return s
	}
	if !browser.IsBlank(t.URL) {
		if u, err := url.Parse(t.URL); err == nil && u.Host != "" {
			return u.Host
		}
		return t.URL
	}
	return "New tab"
}

type profileRow struct {
	Data browser.Profile

	Row     widget.Clickable
	OpenBtn widget.Clickable
	Pick    widget.Clickable
}

// runtime is the live side of a profile: its request journal, the UI mirror
// of that journal and the browser, when one is running.
//
// A browser has one window, hosted in the application window, and the tabs of
// the profile are tabs of it. front is the page that window currently shows.
type runtime struct {
	id   string
	log  *browser.NetLog
	view browser.LogView
	net  harui.Section

	front      *browser.Page
	activating *browser.Page
	retryAt    time.Time
	orphans    []*browser.Page

	startMu sync.Mutex
	// stops counts the shutdowns still under way; epoch counts the times
	// the profile's browser was stopped or restarted.
	stops sync.WaitGroup
	epoch atomic.Int64
	mu    sync.Mutex
	sess  *browser.Session
}

func (rt *runtime) session() *browser.Session {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.sess
}

func (rt *runtime) running() bool {
	s := rt.session()
	return s != nil && s.Alive()
}

type proxyCheck struct {
	running bool
	text    string
	failed  bool
}

// Section is the state of the Explorer.
type Section struct {
	host   *Host
	win    atomic.Pointer[app.Window]
	loaded bool

	Profiles   []*profileRow
	SelectedID string
	Tabs       []*Tab
	Active     int
	runtimes   map[string]*runtime

	taskMu sync.Mutex
	tasks  []func()

	dirty    bool
	dirtyAt  time.Time
	saveMu   sync.Mutex
	saveSeq  uint64
	savedSeq uint64

	// tab strip
	AddTabBtn  widget.Clickable
	stripTag   struct{}
	stripRects []image.Rectangle
	ctxOpen    bool
	ctxIdx     int
	ctxPos     image.Point
	CtxReload  widget.Clickable
	CtxDup     widget.Clickable
	CtxClose   widget.Clickable
	CtxOthers  widget.Clickable
	CtxAll     widget.Clickable

	// toolbar
	BackBtn     widget.Clickable
	FwdBtn      widget.Clickable
	ReloadBtn   widget.Clickable
	NetBtn      widget.Clickable
	ProfileBtn  widget.Clickable
	profileMenu bool
	URL         widget.Editor
	urlTab      *Tab
	urlShown    string
	urlFocused  bool
	urlEdited   bool
	RetryBtn    widget.Clickable
	EmptyNewBtn widget.Clickable

	// network panel
	NetOpen      bool
	NetRatio     float32
	netDrag      gesture.Drag
	netDragY     float32
	netPx        float32
	netTop       int
	netShown     atomic.Pointer[string]
	Filter       widget.Editor
	RecordBtn    widget.Clickable
	ClearBtn     widget.Clickable
	ExportBtn    widget.Clickable
	NetHideBtn   widget.Clickable
	exporting    atomic.Bool
	netNote      string
	netNoteErr   bool
	netNoteUntil time.Time

	// sidebar
	AddProfileBtn widget.Clickable
	ProfList      widget.List
	FormList      widget.List
	formFor       string
	NameEd        widget.Editor
	HostEd        widget.Editor
	PortEd        widget.Editor
	UserEd        widget.Editor
	PassEd        widget.Editor
	ProxySwitch   widget.Bool
	schemeSel     int
	SchemeBtns    [3]widget.Clickable
	EngineBtns    [3]widget.Clickable
	EngineSel     widget.Clickable
	engineMenu    bool
	ColorBtn      widget.Clickable
	ProxyHdr      widget.Clickable
	proxyOpen     bool
	ApplyBtn      widget.Clickable
	CheckBtn      widget.Clickable
	scheme        browser.ColorScheme
	IsolateSwitch widget.Bool
	BlockerSwitch widget.Bool
	DownloadsBtn  widget.Clickable
	ExtBtn        widget.Clickable
	StoreBtn      widget.Clickable
	RestartBtn    widget.Clickable
	ClearDataBtn  widget.Clickable
	DeleteBtn     widget.Clickable
	proxyNote     string
	proxyNoteErr  bool
	check         proxyCheck
	sideDrag      gesture.Drag
	sideDragY     float32
	sidePx        float32
	sideTop       int
	SideRatio     float32

	// native view placement
	laidOut   bool
	viewRect  image.Rectangle
	shown     *browser.View
	blockStep int
	revealing bool
	nested    *nestedState
	focusPage bool
	snap      paint.ImageOp
	snapSize  image.Point
	snapFor   *Tab
	hasSnap   bool
}

func (s *Section) post(fn func()) {
	s.taskMu.Lock()
	s.tasks = append(s.tasks, fn)
	s.taskMu.Unlock()
	s.invalidate()
}

var frameAsked func()

var startBrowser = browser.Start

func (s *Section) invalidate() {
	if frameAsked != nil {
		frameAsked()
	}
	if w := s.win.Load(); w != nil {
		w.Invalidate()
	}
}

func (s *Section) drain() {
	s.taskMu.Lock()
	tasks := s.tasks
	s.tasks = nil
	s.taskMu.Unlock()
	for _, fn := range tasks {
		fn()
	}
}

func (s *Section) ensure(host *Host) {
	s.host = host
	if host.Window != nil && s.win.Load() != host.Window {
		s.win.Store(host.Window)
	}
	if s.loaded {
		return
	}
	s.loaded = true
	s.runtimes = make(map[string]*runtime)
	s.URL.SingleLine, s.URL.Submit = true, true
	s.Filter.SingleLine = true
	for _, ed := range []*widget.Editor{&s.NameEd, &s.HostEd, &s.PortEd, &s.UserEd, &s.PassEd} {
		ed.SingleLine, ed.Submit = true, true
	}
	s.PassEd.Mask = '•'
	s.ProfList.Axis = layout.Vertical
	s.FormList.Axis = layout.Vertical

	st := browser.LoadState()
	for _, p := range st.Profiles {
		s.Profiles = append(s.Profiles, &profileRow{Data: p})
	}
	if len(s.Profiles) == 0 {
		s.Profiles = append(s.Profiles, &profileRow{Data: browser.NewProfile("Default", 0)})
		s.markDirty()
	}
	for _, t := range st.Tabs {
		s.Tabs = append(s.Tabs, &Tab{ProfileID: t.ProfileID, URL: t.URL, Title: t.Title, typed: t.Typed})
	}
	s.Active = st.ActiveTab
	if s.Active >= len(s.Tabs) {
		s.Active = len(s.Tabs) - 1
	}
	if s.Active < 0 {
		s.Active = 0
	}
	s.SelectedID = st.SelectedID
	if s.profile(s.SelectedID) == nil {
		s.SelectedID = s.Profiles[0].Data.ID
	}
	s.NetOpen = st.NetOpen
	s.NetRatio = st.NetRatio
	if s.NetRatio < 0.15 || s.NetRatio > 0.85 {
		s.NetRatio = 0.4
	}
	// Zero means the divider was never dragged and the list sizes itself;
	// so does the value older versions stored for that.
	s.SideRatio = st.SettingsRatio
	if s.SideRatio < 0 || s.SideRatio > 0.95 || s.SideRatio == 0.3 {
		s.SideRatio = 0
	}
}

func (s *Section) markDirty() {
	if !s.dirty {
		s.dirty = true
		s.dirtyAt = time.Now()
	}
	s.invalidate()
}

func (s *Section) snapshotState() browser.State {
	st := browser.State{
		ActiveTab:     s.Active,
		SelectedID:    s.SelectedID,
		NetOpen:       s.NetOpen,
		NetRatio:      s.NetRatio,
		SettingsRatio: s.SideRatio,
	}
	for _, p := range s.Profiles {
		st.Profiles = append(st.Profiles, p.Data)
	}
	for _, t := range s.Tabs {
		st.Tabs = append(st.Tabs, browser.TabState{ProfileID: t.ProfileID, URL: t.URL, Title: t.Title, Typed: t.typed})
	}
	return st
}

func (s *Section) flushSave(force bool) {
	if !s.dirty {
		return
	}
	if !force && time.Since(s.dirtyAt) < saveDebounce {
		if w := s.win.Load(); w != nil {
			time.AfterFunc(saveDebounce, w.Invalidate)
		}
		return
	}
	s.dirty = false
	st := s.snapshotState()
	s.saveSeq++
	seq := s.saveSeq
	if force {
		s.writeState(st, seq)
		return
	}
	go s.writeState(st, seq)
}

func (s *Section) writeState(st browser.State, seq uint64) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	if seq < s.savedSeq {
		return
	}
	s.savedSeq = seq
	_ = browser.SaveState(st)
}

func (s *Section) profile(id string) *profileRow {
	for _, p := range s.Profiles {
		if p.Data.ID == id {
			return p
		}
	}
	return nil
}

func (s *Section) selected() *profileRow { return s.profile(s.SelectedID) }

func (s *Section) activeTab() *Tab {
	if s.Active >= 0 && s.Active < len(s.Tabs) {
		return s.Tabs[s.Active]
	}
	return nil
}

func (s *Section) runtime(id string) *runtime {
	if rt := s.runtimes[id]; rt != nil {
		return rt
	}
	rt := &runtime{id: id, log: browser.NewNetLog(browser.JournalPath(id))}
	rt.net.SelReq = -1
	rt.log.OnChange(func() {
		if shown := s.netShown.Load(); shown != nil && *shown == id {
			s.invalidate()
		}
	})
	go rt.log.Load()
	s.runtimes[id] = rt
	return rt
}

func (s *Section) events(rt *runtime) browser.Events {
	return browser.Events{
		PageChanged:   func(p *browser.Page) { s.post(func() { s.onPageChanged(p) }) },
		PageOpened:    func(p *browser.Page) { s.post(func() { s.onPageOpened(rt, p) }) },
		PageActivated: func(p *browser.Page) { s.post(func() { s.onPageActivated(rt, p) }) },
		PageClosed:    func(p *browser.Page) { s.post(func() { s.onPageClosed(p) }) },
		Exited:        func(err error) { s.post(func() { s.onExited(rt, err) }) },
	}
}

// errSuperseded is the outcome of a start that was overtaken by a stop or a
// restart of the profile: its browser is not the one wanted anymore.
var errSuperseded = errors.New("the browser was restarted meanwhile")

// startSession returns the running browser of a profile, launching it when
// needed. It runs off the UI goroutine. Starts and stops of one profile are
// serialized, and a start waits for every stop asked for before it: two
// browsers never run on the same data directory, where the second one would
// find the data taken and fail.
//
// epoch is the profile's restart count when the start was asked for. A
// browser that comes up after the profile was stopped or restarted again was
// started with settings that are no longer current, and is shut down.
func (s *Section) startSession(rt *runtime, data browser.Profile, native browser.NativeHost, epoch int64) (*browser.Session, error) {
	rt.stops.Wait()
	rt.startMu.Lock()
	defer rt.startMu.Unlock()
	if rt.epoch.Load() != epoch {
		return nil, errSuperseded
	}
	if sess := rt.session(); sess != nil && sess.Alive() {
		return sess, nil
	}
	sess, err := startBrowser(context.Background(), data, rt.log, s.events(rt), native, browser.Options{Scheme: colorScheme()})
	if err != nil {
		return nil, err
	}
	if rt.epoch.Load() != epoch {
		sess.Stop()
		return nil, errSuperseded
	}
	rt.mu.Lock()
	rt.sess = sess
	rt.mu.Unlock()
	return sess, nil
}

// stopSession shuts the browser of a profile down in the background and then
// runs after, before any new browser of the profile may start.
func (s *Section) stopSession(rt *runtime, after func()) {
	rt.epoch.Add(1)
	rt.mu.Lock()
	sess := rt.sess
	rt.sess = nil
	rt.mu.Unlock()
	rt.front, rt.activating, rt.orphans = nil, nil, nil
	if sess != nil {
		if v := sess.View(); v != nil {
			if s.shown == v {
				s.shown = nil
			}
			v.SetVisible(false)
		}
	}
	// Counted here, on the UI goroutine, so that a start asked for on the
	// next frame cannot slip in before the stop has begun.
	rt.stops.Add(1)
	go func() {
		defer rt.stops.Done()
		rt.startMu.Lock()
		defer rt.startMu.Unlock()
		if sess != nil {
			sess.Stop()
		}
		if after != nil {
			after()
		}
	}()
}

func (s *Section) tabByPage(p *browser.Page) *Tab {
	for _, t := range s.Tabs {
		if t.page == p {
			return t
		}
	}
	return nil
}

// openTab creates the page of a tab that has none yet.
func (s *Section) openTab(t *Tab) {
	if t.page != nil || t.opening || t.errText != "" || t.closed {
		return
	}
	prof := s.profile(t.ProfileID)
	if prof == nil {
		t.errText = "The profile of this tab was deleted."
		return
	}
	if _, ok := browser.Find(prof.Data.Engine); !ok {
		t.errText = prof.Data.Engine.Label() + " is not installed on this computer."
		return
	}
	if browser.HostPending(s.host.Native) {
		return
	}
	rt := s.runtime(prof.Data.ID)
	if time.Now().Before(t.retryAt) {
		if !t.retryWake.Equal(t.retryAt) {
			t.retryWake = t.retryAt
			time.AfterFunc(time.Until(t.retryAt)+time.Millisecond, s.invalidate)
		}
		return
	}
	t.opening = true
	epoch := rt.epoch.Load()
	gen := t.gen
	data := prof.Data
	target := t.URL
	typed := t.typed
	native := s.host.Native
	go func() {
		sess, page, err := openTabPage(s, rt, data, native, epoch, target, typed)
		s.post(func() {
			browser.Logf("%s/%.6s: tab attempt finished: page=%v stale=%v closed=%v err=%v", data.Engine, data.ID, page != nil, t.gen != gen, t.closed, err)
			if t.gen != gen || t.closed {
				// The tab was closed, moved or restarted meanwhile and this
				// attempt is not its own anymore: a newer one may be under
				// way, and whether the tab is opening is that one's to say.
				// Clearing it here would make the browser look unused and
				// get it stopped under the attempt that is still running.
				s.dropPage(data.ID, sess, page)
				return
			}
			t.opening = false
			if page == nil {
				browser.Logf("%s/%.6s: a tab could not get its page (attempt %d): %v", data.Engine, data.ID, t.retries+1, err)
			}
			if page == nil && (errors.Is(err, errSuperseded) || t.retries < openRetries) {
				// A start overtaken by a restart, or one that failed for a
				// reason that may well be gone a moment later (a browser
				// still letting go of its data): tried again before the
				// person is shown an error.
				if !errors.Is(err, errSuperseded) {
					t.retries++
					t.retryAt = time.Now().Add(openRetryDelay)
				}
				s.invalidate()
				return
			}
			if page == nil {
				t.errText = "Could not open the page."
				if err != nil {
					t.errText = capitalize(err.Error()) + "."
				}
				s.stopIfUnused(data.ID)
				return
			}
			t.retries = 0
			// A new tab is created in front of the others.
			if rt.session() == sess {
				rt.front = page
			}
			s.bindPage(t, sess, page)
			for _, o := range rt.orphans {
				go func() { _ = sess.ClosePage(o) }()
			}
			rt.orphans = nil
		})
	}()
}

var openTabPage = func(s *Section, rt *runtime, data browser.Profile, native browser.NativeHost, epoch int64, target string, typed bool) (*browser.Session, *browser.Page, error) {
	sess, err := s.startSession(rt, data, native, epoch)
	if err != nil {
		return nil, nil, err
	}
	open := sess.Reopen
	if typed {
		open = sess.Open
	}
	page, err := open(context.Background(), target)
	return sess, page, err
}

func sameAddress(a, b string) bool {
	if a == b {
		return true
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	path := func(u *url.URL) string {
		if p := u.EscapedPath(); p != "" {
			return p
		}
		return "/"
	}
	return ua.Host != "" && strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host) &&
		ua.User.String() == ub.User.String() && path(ua) == path(ub) && ua.RawQuery == ub.RawQuery && ua.Fragment == ub.Fragment
}

// dropPage disposes of a page no tab uses anymore. The last tab of a browser
// is never closed on its own: that would close the browser window, and the
// browser with it, under a tab of the same profile that is still opening.
// Without any user left the whole browser is stopped instead.
func (s *Section) dropPage(profileID string, sess *browser.Session, page *browser.Page) {
	bound, opening := 0, false
	for _, t := range s.Tabs {
		if t.ProfileID != profileID {
			continue
		}
		if t.page != nil {
			bound++
		}
		opening = opening || t.opening
	}
	rt := s.runtimes[profileID]
	switch {
	case page == nil || sess == nil || !sess.Alive():
	case bound > 0:
		go func() { _ = sess.ClosePage(page) }()
	case opening && rt != nil:
		rt.orphans = append(rt.orphans, page)
	}
	if rt != nil && rt.front == page {
		rt.front = nil
	}
	s.stopIfUnused(profileID)
}

// viewOf is where the page of a tab is displayed, or nil.
func (s *Section) viewOf(t *Tab) *browser.View {
	if t == nil || t.sess == nil || t.page == nil {
		return nil
	}
	return t.sess.View()
}

func capitalize(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), ".")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (s *Section) bindPage(t *Tab, sess *browser.Session, page *browser.Page) {
	t.sess, t.page = sess, page
	t.detached = sess.View() == nil
	s.applyInfo(t, page.Info())
	s.invalidate()
}

func (s *Section) applyInfo(t *Tab, info browser.PageInfo) {
	t.info = info
	if !browser.IsBlank(info.URL) && info.URL != t.URL {
		if !sameAddress(t.URL, info.URL) {
			t.typed = false
		}
		t.URL = info.URL
		s.markDirty()
	}
	title := info.Title
	if browser.IsBlank(info.URL) {
		// A blank document reports its own address as the title.
		title = ""
	}
	if title != t.Title && (title != "" || browser.IsBlank(info.URL)) {
		t.Title = title
		s.markDirty()
	}
}

func (s *Section) onPageChanged(p *browser.Page) {
	if t := s.tabByPage(p); t != nil {
		s.applyInfo(t, p.Info())
	}
}

func (s *Section) onPageOpened(rt *runtime, p *browser.Page) {
	if s.tabByPage(p) != nil || p.Info().Closed {
		return
	}
	sess := rt.session()
	if sess == nil || s.profile(rt.id) == nil {
		return
	}
	// The browser opened this tab itself and is showing it.
	rt.front = p
	t := &Tab{ProfileID: rt.id, URL: p.Info().URL}
	at := len(s.Tabs)
	if opener := p.Opener(); opener != "" {
		for i, o := range s.Tabs {
			if o.page != nil && o.page.ID == opener {
				at = i + 1
				break
			}
		}
	}
	s.Tabs = append(s.Tabs, nil)
	copy(s.Tabs[at+1:], s.Tabs[at:])
	s.Tabs[at] = t
	if s.ctxOpen && at <= s.ctxIdx {
		s.ctxIdx++
	}
	s.bindPage(t, sess, p)
	s.setActive(at)
	s.markDirty()
}

// onPageActivated follows the browser when it switched tabs on its own.
func (s *Section) onPageActivated(rt *runtime, p *browser.Page) {
	if rt.activating != nil {
		return
	}
	t := s.tabByPage(p)
	if t == nil {
		return
	}
	rt.front = p
	if cur := s.activeTab(); cur != nil && cur.ProfileID == rt.id && cur != t {
		for i, o := range s.Tabs {
			if o == t {
				s.setActive(i)
				break
			}
		}
	}
}

func (s *Section) onPageClosed(p *browser.Page) {
	t := s.tabByPage(p)
	if t == nil || t.sess == nil || !t.sess.Alive() {
		return
	}
	for i, o := range s.Tabs {
		if o == t {
			s.closeTab(i)
			return
		}
	}
}

func (s *Section) onExited(rt *runtime, err error) {
	rt.mu.Lock()
	if rt.sess != nil && !rt.sess.Alive() {
		rt.sess = nil
	}
	gone := rt.sess == nil
	rt.mu.Unlock()
	if gone {
		rt.front, rt.activating, rt.orphans = nil, nil, nil
	}
	name := "The browser"
	if p := s.profile(rt.id); p != nil {
		name = p.Data.Engine.Label()
	}
	for _, t := range s.Tabs {
		if t.sess == nil || t.sess.Alive() {
			continue
		}
		stopped := t.sess.Stopped()
		s.unbind(t)
		if stopped {
			// Shut down by the application itself, for a restart or as
			// unused: no failure to report, the tab opens its page again.
			continue
		}
		t.errText = name + " was closed."
		if err != nil && strings.Contains(err.Error(), "lost the connection") {
			t.errText = name + " stopped responding and was closed."
		}
	}
}

// unbind detaches a tab from its page without closing the page: the caller
// decides what happens to the page and to the browser, whose window is shared
// by all tabs of the profile.
func (s *Section) unbind(t *Tab) {
	t.gen++
	if s.snapFor == t {
		s.hasSnap = false
		s.snapFor = nil
	}
	t.page, t.sess = nil, nil
	t.opening, t.detached = false, false
	t.info = browser.PageInfo{}
	t.errText = ""
	t.retries, t.retryAt = 0, time.Time{}
}

func (s *Section) setActive(i int) {
	if i < 0 || i >= len(s.Tabs) {
		return
	}
	if s.Active != i {
		s.Active = i
		s.markDirty()
	}
	t := s.Tabs[i]
	if s.profile(t.ProfileID) != nil && s.SelectedID != t.ProfileID {
		s.SelectedID = t.ProfileID
		s.markDirty()
	}
}

// NewTab opens a tab for the selected profile and makes it active.
func (s *Section) NewTab(target string) {
	if s.selected() == nil {
		return
	}
	s.newTabFor(s.SelectedID, target)
}

func (s *Section) newTabFor(profileID, target string) *Tab {
	if target == "" {
		target = browser.BlankURL
	}
	t := &Tab{ProfileID: profileID, URL: target}
	s.Tabs = append(s.Tabs, t)
	s.setActive(len(s.Tabs) - 1)
	s.markDirty()
	if browser.IsBlank(target) {
		s.urlFocused = true
	}
	return t
}

func (s *Section) closeTab(i int) {
	if i < 0 || i >= len(s.Tabs) {
		return
	}
	t := s.Tabs[i]
	sess, page := t.sess, t.page
	id := t.ProfileID
	s.unbind(t)
	t.closed = true
	if s.urlTab == t {
		s.urlTab = nil
	}
	s.Tabs = append(s.Tabs[:i], s.Tabs[i+1:]...)
	switch {
	case !s.ctxOpen:
	case i == s.ctxIdx:
		s.ctxOpen = false
	case i < s.ctxIdx:
		s.ctxIdx--
	}
	switch {
	case len(s.Tabs) == 0:
		s.Active = 0
	case s.Active > i || s.Active >= len(s.Tabs):
		s.Active--
	}
	if s.Active < 0 {
		s.Active = 0
	}
	if t := s.activeTab(); t != nil {
		s.setActive(s.Active)
	}
	s.dropPage(id, sess, page)
	s.markDirty()
}

// CloseActiveTab closes the tab on screen.
func (s *Section) CloseActiveTab() {
	if s.activeTab() != nil {
		s.closeTab(s.Active)
	}
}

// stopIfUnused shuts a profile's browser down once no tab uses it.
func (s *Section) stopIfUnused(profileID string) {
	for _, t := range s.Tabs {
		if t.ProfileID == profileID && (t.page != nil || t.opening) {
			return
		}
	}
	if rt := s.runtimes[profileID]; rt != nil {
		s.stopSession(rt, nil)
	}
}

// restartProfile stops the browser of a profile; its tabs reopen on demand.
func (s *Section) restartProfile(id string, after func()) {
	for _, t := range s.Tabs {
		if t.ProfileID == id {
			s.unbind(t)
		}
	}
	if rt := s.runtimes[id]; rt != nil {
		s.stopSession(rt, after)
		return
	}
	if after != nil {
		go after()
	}
}

func (s *Section) addProfile() {
	n := len(s.Profiles) + 1
	name := "Profile " + strconv.Itoa(n)
	for taken := true; taken; {
		taken = false
		for _, p := range s.Profiles {
			if p.Data.Name == name {
				taken = true
				n++
				name = "Profile " + strconv.Itoa(n)
				break
			}
		}
	}
	p := &profileRow{Data: browser.NewProfile(name, len(s.Profiles))}
	s.Profiles = append(s.Profiles, p)
	s.SelectedID = p.Data.ID
	s.markDirty()
}

func (s *Section) deleteProfile(id string) {
	for i := len(s.Tabs) - 1; i >= 0; i-- {
		if s.Tabs[i].ProfileID == id {
			s.closeTab(i)
		}
	}
	for i, p := range s.Profiles {
		if p.Data.ID == id {
			s.Profiles = append(s.Profiles[:i], s.Profiles[i+1:]...)
			break
		}
	}
	rt := s.runtimes[id]
	delete(s.runtimes, id)
	cleanup := func() {
		if rt != nil {
			rt.log.Close()
		}
		_ = browser.RemoveProfileData(id)
	}
	if rt != nil {
		s.stopSession(rt, cleanup)
	} else {
		go cleanup()
	}
	if s.SelectedID == id {
		s.SelectedID = ""
		if len(s.Profiles) > 0 {
			s.SelectedID = s.Profiles[0].Data.ID
		}
	}
	if t := s.activeTab(); t != nil {
		s.setActive(s.Active)
	}
	s.formFor = ""
	s.markDirty()
}

// PageShown reports whether the page of the active tab is on the screen: its
// browser window is in place and visible.
func (s *Section) PageShown() bool {
	t := s.activeTab()
	return t != nil && s.viewOf(t).Visible()
}

// MenuOpen reports whether one of the section's popup menus is showing.
func (s *Section) MenuOpen() bool { return s.ctxOpen || s.profileMenu || s.engineMenu }

// CloseMenus dismisses the section's popup menus.
func (s *Section) CloseMenus() {
	s.ctxOpen = false
	s.profileMenu = false
	s.engineMenu = false
}

// Close saves the state and shuts every browser down. It is called once,
// when the application exits.
func (s *Section) Close() {
	if !s.loaded {
		return
	}
	s.dirty = true
	s.flushSave(true)
	var wg sync.WaitGroup
	for _, rt := range s.runtimes {
		wg.Add(1)
		go func(rt *runtime) {
			defer wg.Done()
			if sess := rt.session(); sess != nil {
				sess.Stop()
			}
			rt.log.Close()
		}(rt)
	}
	wg.Wait()
}
