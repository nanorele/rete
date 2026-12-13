package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// quitTimeout is how long a browser asked to quit has to do so.
	quitTimeout   = 8 * time.Second
	startTimeout  = 40 * time.Second
	windowTimeout = 20 * time.Second
	callTimeout   = 15 * time.Second
	// BlankURL is the page a tab shows before it is given an address.
	BlankURL = "about:blank"
)

// IsBlank reports whether a URL is the empty document a new tab starts on,
// rather than a page somebody navigated to.
func IsBlank(u string) bool {
	return u == "" || u == BlankURL
}

// ErrSessionClosed is returned by commands issued after the browser stopped.
var ErrSessionClosed = errors.New("browser session is closed")

// PageInfo is a snapshot of what a page currently shows.
type PageInfo struct {
	URL        string
	Title      string
	Loading    bool
	CanBack    bool
	CanForward bool
	Closed     bool
}

// Page is one browser window driven by a Session.
type Page struct {
	ID string

	mu     sync.Mutex
	info   PageInfo
	opener string
	// native carries protocol-side state of the page: the DevTools session
	// ID for Chromium, the ID of the navigation in progress for Firefox.
	native string
	// fresh marks a page whose history still starts with the blank page it
	// was created on.
	fresh bool
}

// Info returns the current state of the page.
func (p *Page) Info() PageInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.info
}

// Opener is the ID of the page that opened this one, if any.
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

// Events are the notifications a session raises. They are called from the
// session's own goroutines and must not block.
type Events struct {
	// PageChanged fires when the URL, title, loading or history state of a
	// page changed.
	PageChanged func(p *Page)
	// PageOpened fires for a tab the browser opened on its own, in the
	// session's window: a link that asked for a new tab, a popup turned into
	// one, or a keyboard shortcut. The browser already shows it.
	PageOpened func(p *Page)
	// PageActivated fires when the browser switched to another of its tabs
	// without being asked to, for example on a keyboard shortcut.
	PageActivated func(p *Page)
	// PageClosed fires when a page went away.
	PageClosed func(p *Page)
	// Exited fires once, when the browser process ended.
	Exited func(err error)
}

// ColorScheme is the colour scheme pages are told the person prefers: what
// the prefers-color-scheme media query answers.
type ColorScheme int32

const (
	// SchemeAuto leaves the answer to the browser, which follows the system.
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

// Options are the settings of a launch that are not part of the profile.
type Options struct {
	// Scheme is the colour scheme pages start with.
	Scheme ColorScheme
}

type driver interface {
	// start connects to the freshly launched browser.
	start(ctx context.Context) error
	// open creates a new tab showing the blank page, in the foreground.
	open(ctx context.Context) (*Page, error)
	// activate brings the tab of a page to the front.
	activate(ctx context.Context, p *Page) error
	// showing reports whether the tab of a page is the one in front.
	showing(ctx context.Context, p *Page) (bool, error)
	navigate(ctx context.Context, p *Page, url string) error
	reload(ctx context.Context, p *Page) error
	stop(ctx context.Context, p *Page) error
	traverse(ctx context.Context, p *Page, delta int) error
	closePage(ctx context.Context, p *Page) error
	// applyScheme makes the pages follow the session's colour scheme.
	applyScheme(ctx context.Context) error
	// shutdown asks the browser to exit cleanly.
	shutdown(ctx context.Context)
	// disconnect drops the protocol connection.
	disconnect()
}

// Session is one running browser bound to a profile. It has a single window,
// hosted in the application window, and every page is a tab of it: the
// browser never opens another window for the pages the application asks for.
// All tabs share the profile's data directory, proxy and request journal.
type Session struct {
	Profile Profile
	Engine  Engine

	log    *NetLog
	fwd    *Forwarder
	events Events
	dir    string

	proc *process
	job  *killJob
	drv  driver
	view *View
	done chan struct{}
	// gone is closed when the browser's main process has exited.
	gone chan struct{}

	openMu  sync.Mutex
	colors  atomic.Int32
	stopped atomic.Bool

	mu      sync.Mutex
	pages   map[string]*Page
	front   *Page
	closed  bool
	exitErr error
}

// Start launches the profile's browser and connects to it. With a valid host
// the browser window is moved into the application window before it is ever
// shown; View then returns where it lives.
func Start(ctx context.Context, profile Profile, log *NetLog, ev Events, host NativeHost, opts Options) (*Session, error) {
	engine, ok := Find(profile.Engine)
	if !ok {
		return nil, fmt.Errorf("%s is not installed", profile.Engine.Label())
	}
	if log == nil {
		log = NewNetLog("")
	}
	fwd, err := StartForwarder(profile.Proxy)
	if err != nil {
		return nil, fmt.Errorf("start proxy forwarder: %w", err)
	}
	if profile.Isolated() {
		fwd.Isolate()
	}
	s := &Session{
		Profile: profile,
		Engine:  engine,
		log:     log,
		fwd:     fwd,
		events:  ev,
		dir:     DataDir(profile.ID, profile.Engine),
		done:    make(chan struct{}),
		gone:    make(chan struct{}),
		pages:   make(map[string]*Page),
	}
	s.colors.Store(int32(opts.Scheme))
	if err := os.MkdirAll(s.dir, privateDir); err != nil {
		fwd.Close()
		return nil, err
	}
	if canHost(profile.Engine, host) {
		// The container exists before the browser does, so its window can be
		// taken over the moment it is created.
		if s.view, err = newView(host, profile.Engine.Chromium()); err != nil {
			fwd.Close()
			return nil, err
		}
	}
	var args []string
	if profile.Engine.Chromium() {
		d := newChromiumDriver(s)
		s.drv = d
		args, err = d.prepare()
	} else {
		d := newFirefoxDriver(s)
		s.drv = d
		args, err = d.prepare()
	}
	if err != nil {
		fwd.Close()
		s.view.Release()
		return nil, err
	}
	s.job = newKillJob()
	var env []string
	if !profile.Engine.Chromium() {
		env = firefoxEnv
	}
	if s.view != nil {
		env = append(env[:len(env):len(env)], s.view.env()...)
	}
	proc, err := startProcess(engine.Path, args, env, s.job)
	if err != nil {
		fwd.Close()
		s.view.Release()
		s.job.close()
		return nil, fmt.Errorf("launch %s: %w", profile.Engine.Label(), err)
	}
	s.adopt(proc)
	began := time.Now()
	Logf("%s: launched, process %d, hosted=%v", s.tag(), proc.pid, s.view != nil)
	exited := make(chan error, 1)
	go func() {
		err := proc.wait()
		close(s.gone)
		exited <- err
	}()

	startCtx, cancel := context.WithTimeout(ctx, startTimeout)
	started := make(chan error, 1)
	go func() {
		caught := make(chan error, 1)
		go func() {
			err := s.catchWindow(startCtx)
			Logf("%s: window taken over after %v: %v", s.tag(), time.Since(began).Round(time.Millisecond), err)
			caught <- err
		}()
		err := s.drv.start(startCtx)
		Logf("%s: connected and set up after %v: %v", s.tag(), time.Since(began).Round(time.Millisecond), err)
		if werr := <-caught; err == nil {
			err = werr
		}
		started <- err
	}()
	select {
	case err = <-started:
	case werr := <-exited:
		Logf("%s: every process exited during startup, after %v: %v", s.tag(), time.Since(began).Round(time.Millisecond), werr)
		err = fmt.Errorf("%s exited during startup: %v", profile.Engine.Label(), werr)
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

func (s *Session) adopt(proc *process) {
	s.proc = proc
	if s.job == nil {
		return
	}
	if in, err := proc.confined(); !in {
		Logf("%s: the browser could not be put in its job (%v): it is stopped by its process tree instead", s.tag(), err)
		s.job.close()
		s.job = nil
	}
}

// View is where the browser window lives inside the application window, or
// nil when the browser runs in a window of its own.
func (s *Session) View() *View { return s.view }

// catchWindow waits for the window of a browser that has one window for all
// its pages and moves it into the view, without the window ever being
// displayed on its own.
//
// Firefox creates its window long before it shows it, and keeps processing
// messages meanwhile, so the window is taken over while it is still hidden:
// after it has been set up, before it is shown.
//
// Chromium has a window per page and looks after them itself: see
// chromium_host.go.
func (s *Session) catchWindow(ctx context.Context) error {
	if s.view == nil || s.Profile.Engine.Chromium() {
		return nil
	}
	if s.view.drawn() {
		return s.view.awaitWindow(ctx, s.done)
	}
	host := s.view.host.Handle
	deadline := time.Now().Add(windowTimeout)
	for {
		for _, h := range browserFrames(s.pid(), host) {
			// The window is taken over once it is set up, which is when it
			// can be told that it is active, or at the latest when it is
			// shown.
			if !frameSized(h) && !frameShown(h) {
				continue
			}
			s.view.attach(h)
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

// watchFront notices when the browser switched tabs on its own. Neither
// protocol reports that, so the tab believed to be in front is asked now and
// then whether it still is.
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

// SetColorScheme changes the colour scheme pages are told the person prefers,
// for the pages that are open and the ones opened later.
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

// Log is the request journal the session records into.
func (s *Session) Log() *NetLog { return s.log }

// Done is closed when the browser has stopped.
func (s *Session) Done() <-chan struct{} { return s.done }

// Alive reports whether the browser is still running.
func (s *Session) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed
}

// SetProxy switches the upstream proxy of the running browser.
func (s *Session) SetProxy(p Proxy) {
	s.mu.Lock()
	s.Profile.Proxy = p
	s.mu.Unlock()
	s.fwd.SetUpstream(p)
}

func (s *Session) pid() int {
	if s.proc == nil {
		return 0
	}
	return s.proc.pid
}

// teardown releases everything the session holds. It runs once, whichever of
// Stop, a startup failure or the browser exiting comes first.
func (s *Session) teardown(err error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.stopped.Load() {
		// The browser drops its connection on the way out; that is not
		// the failure it looks like.
		err = nil
	}
	Logf("%s: session ended (asked to stop: %v): %v", s.tag(), s.stopped.Load(), err)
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
		s.job.close()
	} else {
		killProcessTree(s.pid())
	}
	s.view.Release()
	s.fwd.Close()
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

// connectionLost is called by a driver when the browser dropped the
// connection it is driven over. A browser that was not asked to quit has
// failed. One that was asked drops the connection as the first thing it does
// on its way out, and is left to finish: it still has its data to write, and
// a browser cut off there takes the run for a crash. Firefox counts those,
// and after a few of them refuses to start normally.
func (s *Session) connectionLost() {
	if s.stopped.Load() {
		return
	}
	s.teardown(errors.New("lost the connection to the browser"))
}

// Stopped reports whether the browser was shut down by Stop, as opposed to
// having exited or failed on its own.
func (s *Session) Stopped() bool { return s.stopped.Load() }

// Stop shuts the browser down, giving it a moment to flush its profile.
func (s *Session) Stop() {
	s.stopped.Store(true)
	if !s.Alive() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	s.drv.shutdown(ctx)
	cancel()
	// The browser is given time to quit by itself, which is when it writes
	// its data out and marks the run as ended properly. Only one that does
	// not is cut off.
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
	Logf("%s: asked to stop: %s after %v", s.tag(), quit, time.Since(began).Round(time.Millisecond))
	s.teardown(nil)
	// The browser holds its data directory until its process is gone. A
	// browser started on the same data a moment too early finds it taken
	// and gives up, so stopping is not over before that.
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

// pageOpened reports a tab the browser opened on its own.
func (s *Session) pageOpened(p *Page) {
	if p.Info().Closed || !s.Alive() {
		return
	}
	s.setFront(p)
	if s.events.PageOpened != nil {
		s.events.PageOpened(p)
	}
}

// Open creates a tab, in front of the others, and points it at rawURL.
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
		Logf("%s: opening a page failed after %v: %v", s.tag(), time.Since(began).Round(time.Millisecond), err)
		return nil, err
	}
	s.setFront(p)
	opened := time.Since(began).Round(time.Millisecond)
	if !IsBlank(rawURL) {
		if typed {
			s.fwd.Trust(octx, rawURL)
		}
		trusted := time.Since(began).Round(time.Millisecond)
		err := s.drv.navigate(octx, p, rawURL)
		Logf("%s: page opened after %v, address checked after %v, navigation asked for after %v: %v",
			s.tag(), opened, trusted, time.Since(began).Round(time.Millisecond), err)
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

// Navigate loads rawURL in the page.
func (s *Session) Navigate(p *Page, rawURL string) error {
	return s.command(func(ctx context.Context) error {
		// The address comes from the person: if it is a local one, it is
		// theirs to reach even from an isolated profile.
		s.fwd.Trust(ctx, rawURL)
		return s.drv.navigate(ctx, p, rawURL)
	})
}

// Reload reloads the page.
func (s *Session) Reload(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.reload(ctx, p) })
}

// StopLoading aborts the load in progress.
func (s *Session) StopLoading(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.stop(ctx, p) })
}

// Back goes one entry back in the page history.
func (s *Session) Back(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.traverse(ctx, p, -1) })
}

// Forward goes one entry forward in the page history.
func (s *Session) Forward(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.traverse(ctx, p, 1) })
}

// Activate brings the tab of the page to the front of the browser window.
func (s *Session) Activate(p *Page) error {
	err := s.command(func(ctx context.Context) error { return s.drv.activate(ctx, p) })
	if err == nil {
		s.setFront(p)
	}
	return err
}

// ClosePage closes the tab of the page.
func (s *Session) ClosePage(p *Page) error {
	return s.command(func(ctx context.Context) error { return s.drv.closePage(ctx, p) })
}

// NormalizeURL turns what a user typed into an address bar into a URL: full
// URLs pass through, bare hosts get a scheme, anything else becomes a search.
func NormalizeURL(input string) string {
	in := strings.TrimSpace(input)
	if in == "" {
		return BlankURL
	}
	lower := strings.ToLower(in)
	for _, p := range []string{"about:", "data:", "file:", "view-source:", "chrome:", "edge:", "blob:", "javascript:"} {
		if strings.HasPrefix(lower, p) {
			return in
		}
	}
	if i := strings.Index(in, "://"); i > 0 && !strings.ContainsAny(in[:i], " /.") {
		return in
	}
	if !strings.ContainsAny(in, " \t") {
		host := in
		if i := strings.IndexAny(host, "/?#"); i >= 0 {
			host = host[:i]
		}
		name := host
		if i := strings.LastIndexByte(name, ':'); i >= 0 && !strings.Contains(name, "]") {
			name = name[:i]
		}
		local := name == "localhost" || strings.HasSuffix(name, ".localhost") || isIPLiteral(name)
		if local {
			return "http://" + in
		}
		if strings.Contains(name, ".") && !strings.HasSuffix(name, ".") {
			return "https://" + in
		}
	}
	return "https://www.google.com/search?q=" + url.QueryEscape(in)
}

func isIPLiteral(s string) bool {
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	if s == "" {
		return false
	}
	dots := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r == '.':
			dots++
		case r == ':' || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
			return strings.Contains(s, ":")
		default:
			return false
		}
	}
	return dots == 3
}
