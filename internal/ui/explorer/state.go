package explorer

import (
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rete/internal/browser"
	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/netlog"
	"rete/internal/browser/profile"
	harui "rete/internal/ui/har"
	"rete/pkg/debuglog"
	"rete/pkg/forward"
	"rete/pkg/har"
	"rete/pkg/urlbar"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

const ID = "explorer"

const (
	openRetries    = 2
	openRetryDelay = 900 * time.Millisecond
)

const saveDebounce = 500 * time.Millisecond

var closeTimeout = 30 * time.Second

type Host struct {
	Theme  *material.Theme
	Window *app.Window
	Native embed.Host
	Origin image.Point

	CreateFile   func(name string) (io.WriteCloser, error)
	RunEntry     func(*har.Entry)
	Confirm      func(title, detail string, do func())
	PickColor    func(current color.NRGBA, picked func(color.NRGBA))
	PickingColor bool
}

type Tab struct {
	ProfileID string
	URL       string
	Title     string
	typed     bool

	sess      *browser.Session
	page      *browser.Page
	info      browser.PageInfo
	opening   bool
	detached  bool
	closed    bool
	errText   string
	gen       int
	retries   int
	retryAt   time.Time
	retryWake time.Time

	pendingNav string

	TabBtn   widget.Clickable
	CloseBtn widget.Clickable

	wins    []browser.WindowTab
	winBtns []winBtns
}

type winBtns struct {
	Tab, Close widget.Clickable
}

func (t *Tab) retryAfresh() {
	t.errText = ""
	t.retries = 0
	t.retryAt, t.retryWake = time.Time{}, time.Time{}
}

func (t *Tab) winLabel(j int) string {
	if s := strings.TrimSpace(t.wins[j].Title); s != "" {
		return s
	}
	return "New tab"
}

func (t *Tab) label() string {
	if s := strings.TrimSpace(t.Title); s != "" {
		return s
	}
	if !urlbar.IsBlank(t.URL) {
		if u, err := url.Parse(t.URL); err == nil && u.Host != "" {
			return u.Host
		}
		return t.URL
	}
	return "New tab"
}

type profileRow struct {
	Data profile.Profile

	Row     widget.Clickable
	OpenBtn widget.Clickable
	Pick    widget.Clickable
}

type runtime struct {
	id   string
	log  *netlog.Log
	view netlog.View
	net  harui.Section

	front      *browser.Page
	activating *browser.Page
	retryAt    time.Time
	orphans    []*browser.Page

	startMu sync.Mutex
	stops   sync.WaitGroup
	epoch   atomic.Int64
	mu      sync.Mutex
	sess    *browser.Session

	starting int
	proxy    forward.Proxy
	proxySet bool
}

func (rt *runtime) startCount(delta int) {
	rt.mu.Lock()
	rt.starting += delta
	rt.mu.Unlock()
}

func (rt *runtime) wantedProxy(fallback forward.Proxy) forward.Proxy {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.proxySet {
		return rt.proxy
	}
	return fallback
}

func (rt *runtime) adopt(sess *browser.Session, launched forward.Proxy) forward.Proxy {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.sess = sess
	if rt.proxySet {
		return rt.proxy
	}
	return launched
}

func (rt *runtime) setProxy(px forward.Proxy) (sess *browser.Session, starting bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.proxy, rt.proxySet = px, true
	return rt.sess, rt.starting > 0
}

func (rt *runtime) release() *browser.Session {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	sess := rt.sess
	rt.sess = nil
	return sess
}

func (rt *runtime) session() *browser.Session {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.sess
}

func (rt *runtime) running() bool {
	return alive(rt.session())
}

type proxyCheck struct {
	running bool
	text    string
	failed  bool
}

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

	bg     sync.WaitGroup
	lateMu sync.Mutex
	late   map[*lateTask]struct{}

	dirty    bool
	dirtyAt  time.Time
	saveMu   sync.Mutex
	saveSeq  uint64
	savedSeq uint64

	AddTabBtn  widget.Clickable
	stripTag   struct{}
	stripRects []image.Rectangle
	cells      []stripCell
	stripX     int
	ctxOpen    bool
	ctxIdx     int
	ctxPos     image.Point
	CtxReload  widget.Clickable
	CtxDup     widget.Clickable
	CtxClose   widget.Clickable
	CtxOthers  widget.Clickable
	CtxAll     widget.Clickable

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
	schemeNow     atomic.Int32
	IsolateSwitch widget.Bool
	PlainSwitch   widget.Bool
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

	laidOut   bool
	viewRect  image.Rectangle
	shown     *embed.View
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

var (
	startBrowser     = browser.Start
	stopBrowser      = (*browser.Session).Stop
	browserAlive     = (*browser.Session).Alive
	setBrowserProxy  = (*browser.Session).SetProxy
	setBrowserScheme = (*browser.Session).SetColorScheme
	navigatePage     = (*browser.Session).Navigate
)

func alive(sess *browser.Session) bool {
	return sess != nil && browserAlive(sess)
}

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

	st := profile.LoadState()
	for _, p := range st.Profiles {
		s.Profiles = append(s.Profiles, &profileRow{Data: p})
	}
	if len(s.Profiles) == 0 {
		s.Profiles = append(s.Profiles, &profileRow{Data: profile.New("Default", 0)})
		s.markDirty()
	}
	single := map[string]int{}
	s.Active = st.ActiveTab
	for i, t := range st.Tabs {
		at := len(s.Tabs)
		if p := s.profile(t.ProfileID); p != nil && p.Data.Unautomated() {
			if kept, dup := single[t.ProfileID]; dup {
				if i == st.ActiveTab {
					s.Active = kept
				}
				continue
			}
			single[t.ProfileID] = at
		}
		if i == st.ActiveTab {
			s.Active = at
		}
		s.Tabs = append(s.Tabs, &Tab{ProfileID: t.ProfileID, URL: t.URL, Title: t.Title, typed: t.Typed})
	}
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
	s.SideRatio = st.SettingsRatio
	if s.SideRatio < 0 || s.SideRatio > 0.95 || s.SideRatio == 0.3 {
		s.SideRatio = 0
	}
	s.syncScheme()
}

func (s *Section) markDirty() {
	if !s.dirty {
		s.dirty = true
		s.dirtyAt = time.Now()
	}
	s.invalidate()
}

func (s *Section) snapshotState() profile.State {
	st := profile.State{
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
		st.Tabs = append(st.Tabs, profile.TabState{ProfileID: t.ProfileID, URL: t.URL, Title: t.Title, Typed: t.typed})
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

func (s *Section) writeState(st profile.State, seq uint64) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	if seq < s.savedSeq {
		return
	}
	s.savedSeq = seq
	_ = profile.SaveState(st)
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
	rt := &runtime{id: id, log: netlog.New(profile.JournalPath(id))}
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

var errSuperseded = errors.New("the browser was restarted meanwhile")

func (s *Section) startSession(rt *runtime, data profile.Profile, native embed.Host, epoch int64, target string, typed bool) (*browser.Session, error) {
	rt.startCount(1)
	defer rt.startCount(-1)
	rt.stops.Wait()
	rt.startMu.Lock()
	defer rt.startMu.Unlock()
	if rt.epoch.Load() != epoch {
		return nil, errSuperseded
	}
	if sess := rt.session(); alive(sess) {
		return sess, nil
	}
	data.Proxy = rt.wantedProxy(data.Proxy)
	scheme := browser.ColorScheme(s.schemeNow.Load())
	sess, err := startBrowser(context.Background(), data, rt.log, s.events(rt), native, browser.Options{Scheme: scheme, StartURL: target, StartTyped: typed})
	if err != nil {
		return nil, err
	}
	if rt.epoch.Load() != epoch {
		stopBrowser(sess)
		return nil, errSuperseded
	}
	if px := rt.adopt(sess, data.Proxy); px != data.Proxy {
		setBrowserProxy(sess, px)
	}
	if now := browser.ColorScheme(s.schemeNow.Load()); now != scheme {
		setBrowserScheme(sess, now)
	}
	return sess, nil
}

type lateTask struct {
	once sync.Once
	fn   func()
}

func (s *Section) later(fn func()) *lateTask {
	if fn == nil {
		return nil
	}
	task := &lateTask{fn: fn}
	s.lateMu.Lock()
	if s.late == nil {
		s.late = make(map[*lateTask]struct{})
	}
	s.late[task] = struct{}{}
	s.lateMu.Unlock()
	return task
}

func (s *Section) finish(task *lateTask) {
	if task == nil {
		return
	}
	task.once.Do(task.fn)
	s.lateMu.Lock()
	delete(s.late, task)
	s.lateMu.Unlock()
}

func (s *Section) finishLate() {
	s.lateMu.Lock()
	tasks := make([]*lateTask, 0, len(s.late))
	for task := range s.late {
		tasks = append(tasks, task)
	}
	s.lateMu.Unlock()
	for _, task := range tasks {
		s.finish(task)
	}
}

func (s *Section) background(fn func()) {
	task := s.later(fn)
	if task == nil {
		return
	}
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		s.finish(task)
	}()
}

func (s *Section) stopSession(rt *runtime, after func()) {
	rt.epoch.Add(1)
	sess := rt.release()
	rt.front, rt.activating, rt.orphans = nil, nil, nil
	if sess != nil {
		if v := sess.View(); v != nil {
			if s.shown == v {
				s.shown = nil
			}
			v.SetVisible(false)
		}
	}
	task := s.later(after)
	rt.stops.Add(1)
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		defer rt.stops.Done()
		rt.startMu.Lock()
		defer rt.startMu.Unlock()
		if sess != nil {
			stopBrowser(sess)
		}
		s.finish(task)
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

func (s *Section) openTab(t *Tab) {
	if t.page != nil || t.opening || t.errText != "" || t.closed {
		return
	}
	prof := s.profile(t.ProfileID)
	if prof == nil {
		t.errText = "The profile of this tab was deleted."
		return
	}
	if _, ok := engine.Find(prof.Data.Engine); !ok {
		t.errText = prof.Data.Engine.Label() + " is not installed on this computer."
		return
	}
	if embed.HostPending(s.host.Native) {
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
			debuglog.Print(logTag(data.Engine, data.ID), ": tab attempt finished: page=", strconv.FormatBool(page != nil), " stale=", strconv.FormatBool(t.gen != gen), " closed=", strconv.FormatBool(t.closed), " err=", debuglog.Err(err))
			if t.gen != gen || t.closed {
				s.dropPage(data.ID, sess, page)
				return
			}
			t.opening = false
			pending := t.pendingNav
			t.pendingNav = ""
			if page != nil && !alive(sess) {
				stopped := sess != nil && sess.Stopped()
				s.dropPage(data.ID, sess, page)
				if !stopped {
					t.errText = data.Engine.Label() + " was closed."
				}
				s.invalidate()
				return
			}
			if page == nil {
				debuglog.Print(logTag(data.Engine, data.ID), ": a tab could not get its page (attempt ", strconv.Itoa(t.retries+1), "): ", debuglog.Err(err))
			}
			if page == nil && (errors.Is(err, errSuperseded) || t.retries < openRetries) {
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
			if rt.session() == sess {
				rt.front = page
			}
			s.bindPage(t, sess, page)
			if pending != "" && !sameAddress(pending, target) {
				t.URL, t.typed = pending, true
				s.markDirty()
				go func() { _ = navigatePage(sess, page, pending) }()
			}
			for _, o := range rt.orphans {
				go func() { _ = sess.ClosePage(o) }()
			}
			rt.orphans = nil
		})
	}()
}

var openTabPage = func(s *Section, rt *runtime, data profile.Profile, native embed.Host, epoch int64, target string, typed bool) (*browser.Session, *browser.Page, error) {
	sess, err := s.startSession(rt, data, native, epoch, target, typed)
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
	case page == nil || !alive(sess):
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

func (s *Section) viewOf(t *Tab) *embed.View {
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
	s.applyTabs(t, page.Tabs())
	s.invalidate()
}

func (s *Section) applyInfo(t *Tab, info browser.PageInfo) {
	t.info = info
	if !urlbar.IsBlank(info.URL) && info.URL != t.URL {
		if !sameAddress(t.URL, info.URL) {
			t.typed = false
		}
		t.URL = info.URL
		s.markDirty()
	}
	title := info.Title
	if urlbar.IsBlank(info.URL) {
		title = ""
	}
	if title != t.Title && (title != "" || urlbar.IsBlank(info.URL)) {
		t.Title = title
		s.markDirty()
	}
}

func (s *Section) onPageChanged(p *browser.Page) {
	if t := s.tabByPage(p); t != nil {
		s.applyInfo(t, p.Info())
		s.applyTabs(t, p.Tabs())
	}
}

func (s *Section) applyTabs(t *Tab, wins []browser.WindowTab) {
	t.wins = wins
	for len(t.winBtns) < len(wins) {
		t.winBtns = append(t.winBtns, winBtns{})
	}
}

func (s *Section) pickWindowTab(t *Tab, j int) {
	if j < 0 || j >= len(t.wins) || t.wins[j].Active || t.sess == nil {
		return
	}
	wins := slices.Clone(t.wins)
	for k := range wins {
		wins[k].Active = k == j
	}
	t.wins = wins
	sess, page := t.sess, t.page
	go func() { _ = sess.SelectTab(page, j) }()
}

func (s *Section) closeWindowTab(i, j int) {
	if i < 0 || i >= len(s.Tabs) {
		return
	}
	t := s.Tabs[i]
	if len(t.wins) < 2 || t.sess == nil {
		s.closeTab(i)
		return
	}
	if j < 0 || j >= len(t.wins) {
		return
	}
	t.wins = slices.Delete(slices.Clone(t.wins), j, j+1)
	sess, page := t.sess, t.page
	go func() { _ = sess.CloseTab(page, j) }()
}

func (s *Section) onPageOpened(rt *runtime, p *browser.Page) {
	if s.tabByPage(p) != nil || p.Info().Closed {
		return
	}
	sess := rt.session()
	if sess == nil || s.profile(rt.id) == nil {
		return
	}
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
	if t == nil || !alive(t.sess) {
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
	if rt.sess != nil && !alive(rt.sess) {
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
		if t.sess == nil || alive(t.sess) {
			continue
		}
		stopped := t.sess.Stopped()
		s.unbind(t)
		if stopped {
			continue
		}
		t.errText = name + " was closed."
		if err != nil && strings.Contains(err.Error(), "lost the connection") {
			t.errText = name + " stopped responding and was closed."
		}
	}
}

func (s *Section) unbind(t *Tab) {
	t.gen++
	if s.snapFor == t {
		s.hasSnap = false
		s.snapFor = nil
	}
	t.page, t.sess = nil, nil
	t.opening, t.detached = false, false
	t.info = browser.PageInfo{}
	t.wins = nil
	t.pendingNav = ""
	t.retryAfresh()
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

func (s *Section) NewTab(target string) {
	if s.selected() == nil {
		return
	}
	s.newTabFor(s.SelectedID, target)
}

func (s *Section) newTabFor(profileID, target string) *Tab {
	if target == "" {
		target = urlbar.Blank
	}
	if t, i := s.windowTab(profileID); t != nil {
		s.setActive(i)
		switch {
		case !urlbar.IsBlank(target):
			s.navigate(t, target)
		case len(t.wins) > 0 && t.sess != nil:
			sess, page := t.sess, t.page
			go func() { _ = sess.AddTab(page) }()
		default:
			s.viewOf(t).Focus()
		}
		return t
	}
	t := &Tab{ProfileID: profileID, URL: target}
	s.Tabs = append(s.Tabs, t)
	s.setActive(len(s.Tabs) - 1)
	s.markDirty()
	if urlbar.IsBlank(target) {
		s.urlFocused = true
	}
	return t
}

func (s *Section) windowTab(profileID string) (*Tab, int) {
	p := s.profile(profileID)
	if p == nil || !p.Data.Unautomated() {
		return nil, -1
	}
	for i, t := range s.Tabs {
		if t.ProfileID == profileID {
			return t, i
		}
	}
	return nil, -1
}

func (s *Section) keepOneTab(profileID string) {
	kept := false
	for i := 0; i < len(s.Tabs); {
		if s.Tabs[i].ProfileID != profileID {
			i++
			continue
		}
		if !kept {
			kept = true
			i++
			continue
		}
		s.closeTab(i)
	}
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

func (s *Section) CloseActiveTab() {
	if s.activeTab() != nil {
		s.closeTab(s.Active)
	}
}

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
	s.background(after)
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
	p := &profileRow{Data: profile.New(name, len(s.Profiles))}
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
		_ = profile.RemoveData(id)
	}
	if rt != nil {
		s.stopSession(rt, cleanup)
	} else {
		s.background(cleanup)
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

func (s *Section) PageShown() bool {
	t := s.activeTab()
	return t != nil && s.viewOf(t).Visible()
}

func (s *Section) MenuOpen() bool { return s.ctxOpen || s.profileMenu || s.engineMenu }

func (s *Section) CloseMenus() {
	s.ctxOpen = false
	s.profileMenu = false
	s.engineMenu = false
}

func (s *Section) StopBrowsers() {
	if !s.loaded {
		return
	}
	for _, t := range s.Tabs {
		s.unbind(t)
	}
	rts := make([]*runtime, 0, len(s.runtimes))
	for _, rt := range s.runtimes {
		s.stopSession(rt, nil)
		rts = append(rts, rt)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, rt := range rts {
			rt.stops.Wait()
		}
	}()
	select {
	case <-done:
	case <-time.After(closeTimeout):
	}
}

func (s *Section) Close() {
	if !s.loaded {
		return
	}
	s.dirty = true
	s.flushSave(true)
	rts := make([]*runtime, 0, len(s.runtimes))
	for _, rt := range s.runtimes {
		rt.epoch.Add(1)
		rts = append(rts, rt)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for _, rt := range rts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rt.stops.Wait()
				rt.startMu.Lock()
				sess := rt.release()
				rt.startMu.Unlock()
				if sess != nil {
					stopBrowser(sess)
				}
				rt.log.Close()
			}()
		}
		wg.Wait()
		s.bg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(closeTimeout):
		s.finishLate()
	}
}

func logTag(engine engine.Kind, id string) string {
	if len(id) > 6 {
		id = id[:6]
	}
	return string(engine) + "/" + id
}
