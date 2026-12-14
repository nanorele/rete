package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/netlog"
	"rete/internal/browser/profile"
	"rete/internal/persist"
	"rete/pkg/errs"
	"rete/pkg/forward"
	"rete/pkg/proc"
	"rete/pkg/tlstap"
	"rete/pkg/urlbar"
)

const (
	quitTimeout   = 8 * time.Second
	startTimeout  = 40 * time.Second
	windowTimeout = 20 * time.Second
	callTimeout   = 15 * time.Second
)

var ErrSessionClosed = errors.New("browser session is closed")

type PageInfo struct {
	URL        string
	Title      string
	Loading    bool
	CanBack    bool
	CanForward bool
	Closed     bool
}

type Page struct {
	ID string

	mu     sync.Mutex
	info   PageInfo
	opener string
	native string
	fresh  bool
	told   bool
	tabs   []WindowTab
}

func (p *Page) announce() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.told {
		return false
	}
	p.told = true
	return true
}

type WindowTab struct {
	Title  string
	Active bool
}

func (p *Page) Tabs() []WindowTab {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.tabs)
}

func (p *Page) setTabs(tabs []WindowTab) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if slices.Equal(p.tabs, tabs) {
		return false
	}
	p.tabs = tabs
	return true
}

func (p *Page) Info() PageInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.info
}

func (p *Page) Opener() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opener
}

func (p *Page) update(fn func(info *PageInfo)) bool {
	p.mu.Lock()
	before := p.info
	fn(&p.info)
	changed := before != p.info
	p.mu.Unlock()
	return changed
}

type Events struct {
	PageChanged   func(p *Page)
	PageOpened    func(p *Page)
	PageActivated func(p *Page)
	PageClosed    func(p *Page)
	Exited        func(err error)
}

type ColorScheme int32

const (
	SchemeAuto ColorScheme = iota
	SchemeLight
	SchemeDark
)

func (c ColorScheme) media() string {
	switch c {
	case SchemeLight:
		return "light"
	case SchemeDark:
		return "dark"
	}
	return ""
}

type Options struct {
	Scheme ColorScheme

	StartURL   string
	StartTyped bool
}

type driver interface {
	start(ctx context.Context) error
	open(ctx context.Context) (*Page, error)
	activate(ctx context.Context, p *Page) error
	showing(ctx context.Context, p *Page) (bool, error)
	navigate(ctx context.Context, p *Page, url string) error
	reload(ctx context.Context, p *Page) error
	stop(ctx context.Context, p *Page) error
	traverse(ctx context.Context, p *Page, delta int) error
	closePage(ctx context.Context, p *Page) error
	applyScheme(ctx context.Context) error
	shutdown(ctx context.Context)
	disconnect()
}

type Session struct {
	Profile profile.Profile
	Engine  engine.Installed

	log    *netlog.Log
	fwd    *forward.Forwarder
	events Events
	dir    string

	proc *proc.Process
	job  *proc.Job
	drv  driver
	view *embed.View
	done chan struct{}
	gone chan struct{}

	openMu  sync.Mutex
	startAt string
	tap     *tlstap.Tap
	keylog  string
	colors  atomic.Int32
	stopped atomic.Bool

	mu      sync.Mutex
	pages   map[string]*Page
	front   *Page
	closed  bool
	exitErr error
}

func Start(ctx context.Context, prof profile.Profile, log *netlog.Log, ev Events, host embed.Host, opts Options) (*Session, error) {
	installed, ok := engine.Find(prof.Engine)
	if !ok {
		return nil, errors.New(prof.Engine.Label() + " is not installed")
	}
	if log == nil {
		log = netlog.New("")
	}
	fwd, err := forward.Start(prof.Proxy)
	if err != nil {
		return nil, errs.Wrap("start proxy forwarder", err)
	}
	if prof.Isolated() {
		fwd.Isolate()
	}
	s := &Session{
		Profile: prof,
		Engine:  installed,
		log:     log,
		fwd:     fwd,
		events:  ev,
		dir:     profile.DataDir(prof.ID, prof.Engine),
		done:    make(chan struct{}),
		gone:    make(chan struct{}),
		pages:   make(map[string]*Page),
	}
	s.colors.Store(int32(opts.Scheme))
	if prof.Unautomated() && !urlbar.IsBlank(opts.StartURL) {
		s.startAt = opts.StartURL
		if opts.StartTyped {
			fwd.Trust(ctx, opts.StartURL)
		}
	}
	if err := os.MkdirAll(s.dir, persist.PrivateDir); err != nil {
		fwd.Close()
		return nil, err
	}
	if embed.CanHost(prof.Engine, host) {
		if s.view, err = embed.New(host, prof.Engine.Chromium() && !prof.Unautomated()); err != nil {
			fwd.Close()
			return nil, err
		}
	}
	var args []string
	switch {
	case prof.Unautomated():
		d := newPlainDriver(s)
		s.drv = d
		args, err = d.prepare()
	case prof.Engine.Chromium():
		d := newChromiumDriver(s)
		s.drv = d
		args, err = d.prepare()
	default:
		d := newFirefoxDriver(s)
		s.drv = d
		args, err = d.prepare()
	}
	if err != nil {
		fwd.Close()
		s.view.Release()
		return nil, err
	}
	s.job = proc.NewJob()
	var env []string
	if !prof.Engine.Chromium() && !prof.Unautomated() {
		env = firefoxEnv
	}
	if s.view != nil {
		env = append(env[:len(env):len(env)], s.view.Env()...)
	}
	if d, ok := s.drv.(*plainDriver); ok {
		s.keylog = filepath.Join(s.dir, plainKeyLog)
		if err := os.WriteFile(s.keylog, nil, persist.PrivateFile); err == nil {
			env = append(env[:len(env):len(env)], "SSLKEYLOGFILE="+s.keylog)
			s.tap = tlstap.New(netlog.NewRecorder(log), s.keylog, plainPageID, d.pageAt)
			fwd.SetTap(s.tap)
		}
	}
	p, err := proc.Start(installed.Path, args, env, s.job)
	if err != nil {
		fwd.Close()
		s.view.Release()
		s.job.Close()
		return nil, errs.Wrap("launch "+prof.Engine.Label(), err)
	}
	s.adopt(p)
	began := time.Now()
	logLine(s.tag(), ": launched, process ", strconv.Itoa(p.Pid), ", hosted=", strconv.FormatBool(s.view != nil))
	exited := make(chan error, 1)
	go func() {
		err := p.Wait()
		close(s.gone)
		exited <- err
		<-s.done
		p.Release()
	}()

	startCtx, cancel := context.WithTimeout(ctx, startTimeout)
	started := make(chan error, 1)
	go func() {
		caught := make(chan error, 1)
		go func() {
			err := s.catchWindow(startCtx)
			logLine(s.tag(), ": window taken over after ", since(began), ": ", errText(err))
			caught <- err
		}()
		err := s.drv.start(startCtx)
		logLine(s.tag(), ": connected and set up after ", since(began), ": ", errText(err))
		if werr := <-caught; err == nil {
			err = werr
		}
		started <- err
	}()
	select {
	case err = <-started:
	case werr := <-exited:
		logLine(s.tag(), ": every process exited during startup, after ", since(began), ": ", errText(werr))
		err = errors.New(prof.Engine.Label() + " exited during startup: " + errText(werr))
		exited <- werr
	}
	cancel()
	if err != nil {
		s.teardown(err)
		return nil, err
	}
	go func() {
		werr := <-exited
		s.teardown(werr)
	}()
	go s.watchFront()
	return s, nil
}

func (s *Session) adopt(p *proc.Process) {
	s.proc = p
	s.keepJob(p.Confined())
}

func (s *Session) keepJob(confined bool, err error) {
	if s.job == nil || confined {
		return
	}
	logLine(s.tag(), ": the browser could not be put in its job (", errText(err), "): it is stopped by its process tree instead")
	s.job.Close()
	s.job = nil
}

func (s *Session) View() *embed.View { return s.view }

func (s *Session) Unautomated() bool { return s.Profile.Unautomated() }

func (s *Session) catchWindow(ctx context.Context) error {
	if s.view == nil || (s.Profile.Engine.Chromium() && !s.Profile.Unautomated()) {
		return nil
	}
	if s.view.Drawn() {
		if err := s.view.AwaitWindow(ctx, s.done, windowTimeout); !errors.Is(err, embed.ErrViewClosed) {
			return err
		}
		return ErrSessionClosed
	}
	host := s.view.Host.Handle
	deadline := time.Now().Add(windowTimeout)
	for {
		for _, h := range embed.BrowserFrames(s.pid(), host) {
			if !embed.FrameSized(h) && !embed.FrameShown(h) {
				continue
			}
			if s.Unautomated() && !embed.FrameTitled(h) {
				continue
			}
			s.view.Attach(h)
			return nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return errors.New("the browser did not open a window")
		}
		select {
		case <-s.done:
			return ErrSessionClosed
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (s *Session) watchFront() {
	tick := time.NewTicker(700 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-tick.C:
		}
		if s.view != nil && !s.view.Visible() {
			continue
		}
		s.mu.Lock()
		front := s.front
		others := make([]*Page, 0, len(s.pages))
		for _, p := range s.pages {
			if p != front {
				others = append(others, p)
			}
		}
		s.mu.Unlock()
		if front == nil || len(others) == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if on, err := s.drv.showing(ctx, front); err != nil || on {
			cancel()
			continue
		}
		for _, p := range others {
			if on, err := s.drv.showing(ctx, p); err == nil && on {
				s.mu.Lock()
				moved := s.front == front
				if moved {
					s.front = p
				}
				s.mu.Unlock()
				if moved && s.events.PageActivated != nil {
					s.events.PageActivated(p)
				}
				break
			}
		}
		cancel()
	}
}

func (s *Session) SetColorScheme(c ColorScheme) {
	if ColorScheme(s.colors.Swap(int32(c))) == c || !s.Alive() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		_ = s.drv.applyScheme(ctx)
	}()
}

func (s *Session) scheme() ColorScheme { return ColorScheme(s.colors.Load()) }

func (s *Session) Log() *netlog.Log { return s.log }

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed
}

func (s *Session) SetProxy(p forward.Proxy) {
	s.mu.Lock()
	s.Profile.Proxy = p
	s.mu.Unlock()
	s.fwd.SetUpstream(p)
}

func (s *Session) pid() int {
	if s.proc == nil {
		return 0
	}
	return s.proc.Pid
}

func (s *Session) teardown(err error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.stopped.Load() {
		err = nil
	}
	logLine(s.tag(), ": session ended (asked to stop: ", strconv.FormatBool(s.stopped.Load()), "): ", errText(err))
	s.closed = true
	s.exitErr = err
	pages := make([]*Page, 0, len(s.pages))
	for _, p := range s.pages {
		pages = append(pages, p)
	}
	s.mu.Unlock()

	if s.drv != nil {
		s.drv.disconnect()
	}
	if s.job != nil {
		s.job.Close()
	} else {
		proc.KillTree(s.pid())
	}
	s.view.Release()
	s.fwd.Close()
	if s.tap != nil {
		s.tap.Close()
		_ = os.Remove(s.keylog)
	}
	s.log.Flush()
	for _, p := range pages {
		if p.update(func(i *PageInfo) { i.Closed = true; i.Loading = false }) && s.events.PageClosed != nil {
			s.events.PageClosed(p)
		}
	}
	close(s.done)
	if s.events.Exited != nil {
		s.events.Exited(err)
	}
}

func (s *Session) connectionLost() {
	if s.stopped.Load() {
		return
	}
	s.teardown(errors.New("lost the connection to the browser"))
}

func (s *Session) Stopped() bool { return s.stopped.Load() }

func (s *Session) Stop() {
	s.stopped.Store(true)
	if !s.Alive() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	s.drv.shutdown(ctx)
	cancel()
	began := time.Now()
	quit := "no process"
	if s.proc != nil {
		select {
		case <-s.gone:
			quit = "quit by itself"
		case <-s.done:
			quit = "ended meanwhile"
		case <-time.After(quitTimeout):
			quit = "did not quit in time and is cut off"
		}
	}
	logLine(s.tag(), ": asked to stop: ", quit, " after ", since(began))
	s.teardown(nil)
	if s.proc != nil {
		select {
		case <-s.gone:
		case <-time.After(5 * time.Second):
		}
	}
}

func (s *Session) addPage(p *Page) {
	s.mu.Lock()
	s.pages[p.ID] = p
	s.mu.Unlock()
}

func (s *Session) pageCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pages)
}

func (s *Session) page(id string) *Page {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pages[id]
}

func (s *Session) removePage(id string) *Page {
	s.mu.Lock()
	p := s.pages[id]
	delete(s.pages, id)
	if s.front == p {
		s.front = nil
	}
	s.mu.Unlock()
	return p
}

func (s *Session) pageChanged(p *Page) {
	if p != nil && s.events.PageChanged != nil {
		s.events.PageChanged(p)
	}
}

func (s *Session) pageClosed(id string) {
	p := s.removePage(id)
	if p == nil {
		return
	}
	p.update(func(i *PageInfo) { i.Closed = true; i.Loading = false })
	if s.events.PageClosed != nil {
		s.events.PageClosed(p)
	}
}

func (s *Session) setFront(p *Page) {
	s.mu.Lock()
	if _, ok := s.pages[p.ID]; ok {
		s.front = p
	}
	s.mu.Unlock()
}

func (s *Session) pageOpened(p *Page) {
	if p.Info().Closed || !s.Alive() || !p.announce() {
		return
	}
	s.setFront(p)
	if s.events.PageOpened != nil {
		s.events.PageOpened(p)
	}
}

func (s *Session) Open(ctx context.Context, rawURL string) (*Page, error) {
	return s.open(ctx, rawURL, true)
}

func (s *Session) Reopen(ctx context.Context, rawURL string) (*Page, error) {
	return s.open(ctx, rawURL, false)
}

func (s *Session) open(ctx context.Context, rawURL string, typed bool) (*Page, error) {
	if !s.Alive() {
		return nil, ErrSessionClosed
	}
	s.openMu.Lock()
	defer s.openMu.Unlock()
	octx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	began := time.Now()
	p, err := s.drv.open(octx)
	if err != nil {
		logLine(s.tag(), ": opening a page failed after ", since(began), ": ", errText(err))
		return nil, err
	}
	p.announce()
	s.setFront(p)
	opened := time.Since(began).Round(time.Millisecond)
	if !urlbar.IsBlank(rawURL) {
		if typed {
			s.fwd.Trust(octx, rawURL)
		}
		trusted := time.Since(began).Round(time.Millisecond)
		err := s.drv.navigate(octx, p, rawURL)
		logLine(s.tag(), ": page opened after ", opened.String(), ", address checked after ", trusted.String(), ", navigation asked for after ", since(began), ": ", errText(err))
		if err != nil {
			return p, err
		}
	}
	return p, nil
}

func (s *Session) command(fn func(ctx context.Context) error) error {
	if !s.Alive() {
		return ErrSessionClosed
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return fn(ctx)
}

func (s *Session) Navigate(p *Page, rawURL string) error {
	return s.command(func(ctx context.Context) error {
		s.fwd.Trust(ctx, rawURL)
		return s.drv.navigate(ctx, p, rawURL)
	})
}

func (s *Session) Reload(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.reload(ctx, p) })
}

func (s *Session) StopLoading(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.stop(ctx, p) })
}

func (s *Session) Back(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.traverse(ctx, p, -1) })
}

func (s *Session) SelectTab(p *Page, i int) error {
	return s.stripOp(func(t *tabStrip) error { return t.pick(s.view, i) })
}

func (s *Session) CloseTab(p *Page, i int) error {
	return s.stripOp(func(t *tabStrip) error { return t.close(s.view, i) })
}

func (s *Session) AddTab(p *Page) error {
	d, ok := s.drv.(*plainDriver)
	if !ok {
		return errNoTabStrip
	}
	return s.command(d.addTab)
}

func (s *Session) stripOp(op func(*tabStrip) error) error {
	d, ok := s.drv.(*plainDriver)
	if !ok {
		return errNoTabStrip
	}
	return s.command(func(ctx context.Context) error { return d.stripOp(ctx, op) })
}

func (s *Session) Forward(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.traverse(ctx, p, 1) })
}

func (s *Session) Activate(p *Page) error {
	err := s.command(func(ctx context.Context) error { return s.drv.activate(ctx, p) })
	if err == nil {
		s.setFront(p)
	}
	return err
}

func (s *Session) ClosePage(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.closePage(ctx, p) })
}
