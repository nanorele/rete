package browser

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"rete/internal/browser/embed"
	"rete/pkg/urlbar"
)

var (
	ErrSingleWindow = errors.New("this profile runs as an ordinary browser: open more tabs inside its window")
	errNoTabStrip   = errors.New("the browser's tabs are not reachable")
	errNoRemote     = errors.New("the browser does not answer: it has quit or hangs")
)

const (
	plainPageID = "window"
	plainKeyLog = "tls-keys.log"
)

const (
	plainTitleEvery = 250 * time.Millisecond
	plainSettle     = 1500 * time.Millisecond
)

type plainDriver struct {
	s    *Session
	page *Page
	quit chan struct{}
	once sync.Once
	ops  chan stripCmd

	mu      sync.Mutex
	given   bool
	started time.Time
	initial string
}

func newPlainDriver(s *Session) *plainDriver {
	p := &Page{ID: plainPageID}
	p.info.URL = urlbar.Blank
	return &plainDriver{s: s, page: p, quit: make(chan struct{}), ops: make(chan stripCmd), started: time.Now()}
}

type stripCmd struct {
	op   func(*tabStrip) error
	done chan error
}

func (d *plainDriver) stripOp(ctx context.Context, op func(*tabStrip) error) error {
	c := stripCmd{op: op, done: make(chan error, 1)}
	select {
	case d.ops <- c:
	case <-ctx.Done():
		return ctx.Err()
	case <-d.quit:
		return ErrSessionClosed
	case <-d.s.done:
		return ErrSessionClosed
	}
	select {
	case err := <-c.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *plainDriver) prepare() ([]string, error) {
	first := urlbar.Blank
	if !urlbar.IsBlank(d.s.startAt) {
		first = d.s.startAt
		d.initial = first
		d.page.info.URL = first
	}
	if d.s.Profile.Engine.Chromium() {
		args, err := chromiumArgs(d.s)
		if err != nil {
			return nil, err
		}
		if !d.s.fwd.Isolated() {
			args = append(args, "--proxy-bypass-list=<-loopback>")
		}
		if d.s.view != nil {
			args = append(args, "--window-position="+offscreenPosition, "--window-size=1280,800")
		}
		return append(args, first), nil
	}
	if err := writeFirefoxProfile(d.s, true); err != nil {
		return nil, err
	}
	return []string{"-profile", d.s.dir, "-new-instance", "-allow-downgrade", first}, nil
}

func (d *plainDriver) remoteArgs(url string) []string {
	if d.s.Profile.Engine.Chromium() {
		return []string{"--user-data-dir=" + d.s.dir, url}
	}
	return []string{"-profile", d.s.dir, "-allow-downgrade", url}
}

func (d *plainDriver) start(ctx context.Context) error {
	if err := d.awaitRemoting(ctx); err != nil {
		return err
	}
	if err := d.awaitRemote(ctx); err != nil {
		return err
	}
	d.s.addPage(d.page)
	go d.watchTitle()
	return nil
}

func (d *plainDriver) awaitRemoting(ctx context.Context) error {
	if d.s.view != nil {
		return nil
	}
	deadline := time.Now().Add(windowTimeout)
	for len(embed.BrowserFrames(d.s.pid(), 0)) == 0 {
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-d.s.done:
			return ErrSessionClosed
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

func (d *plainDriver) watchTitle() {
	var strip *tabStrip
	if d.s.view != nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if strip = openTabStrip(d.s.Profile.Engine); strip != nil {
			defer strip.release()
		}
	}
	tick := time.NewTicker(plainTitleEvery)
	defer tick.Stop()
	last := ""
	for {
		select {
		case <-d.quit:
			return
		case <-d.s.done:
			return
		case c := <-d.ops:
			err := errNoTabStrip
			if strip != nil {
				err = c.op(strip)
			}
			c.done <- err
		case <-tick.C:
		}
		var tabs []WindowTab
		if strip != nil {
			tabs, _ = strip.read(d.s.view)
			if d.page.setTabs(tabs) {
				d.s.pageChanged(d.page)
			}
		}
		d.s.view.Recheck()
		title := pageTitle(d.s.view.BrowserTitle(d.s.pid()))
		for _, w := range tabs {
			if w.Active {
				title = w.Title
			}
		}
		if title == last {
			continue
		}
		last = title
		d.page.update(func(i *PageInfo) { i.Title = title })
		d.s.pageChanged(d.page)
	}
}

var (
	browserBrands = []string{"Firefox", "Google Chrome", "Chromium", "Microsoft Edge", "Microsoft\u200b Edge"}
	morePages     = regexp.MustCompile(` and \d+ more pages?$`)
)

func branded(s string) bool {
	for _, b := range browserBrands {
		if strings.Contains(s, b) {
			return true
		}
	}
	return false
}

func pageTitle(window string) string {
	window = strings.TrimSpace(window)
	cut := -1
	for _, sep := range []string{" — ", " – ", " - "} {
		if i := strings.LastIndex(window, sep); i > cut && branded(window[i+len(sep):]) {
			cut = i
		}
	}
	if cut >= 0 {
		window = strings.TrimSpace(window[:cut])
	} else if branded(window) {
		return ""
	}
	return morePages.ReplaceAllString(window, "")
}

func tidyTabs(tabs []WindowTab, front, learned string) string {
	const sep = " - "
	for i := range tabs {
		name := tabs[i].Title
		if !tabs[i].Active || front == "" || strings.HasPrefix(front, name) {
			continue
		}
		n := 0
		for n < len(name) && n < len(front) && name[n] == front[n] {
			n++
		}
		cut := strings.LastIndex(name[:n], sep)
		if n == len(front) && strings.HasPrefix(name[n:], sep) {
			cut = n
		}
		if cut <= 0 {
			continue
		}
		tabs[i].Title = name[:cut]
		if d := strings.IndexAny(name[cut:], "0123456789"); d > 0 {
			learned = name[cut : cut+d]
		}
	}
	if learned == "" {
		return ""
	}
	for i := range tabs {
		if j := strings.LastIndex(tabs[i].Title, learned); j > 0 {
			tabs[i].Title = tabs[i].Title[:j]
		}
	}
	return learned
}

func (d *plainDriver) open(context.Context) (*Page, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.given {
		return nil, ErrSingleWindow
	}
	d.given = true
	return d.page, nil
}

func (d *plainDriver) activate(context.Context, *Page) error { return nil }

func (d *plainDriver) showing(context.Context, *Page) (bool, error) { return true, nil }

func (d *plainDriver) navigate(ctx context.Context, p *Page, url string) error {
	if !d.s.Alive() {
		return ErrSessionClosed
	}
	d.mu.Lock()
	launched := d.initial != "" && url == d.initial
	d.initial = ""
	d.mu.Unlock()
	if launched {
		return nil
	}
	if err := d.remote(ctx, d.remoteArgs(url)...); err != nil {
		return err
	}
	p.update(func(i *PageInfo) {
		i.URL = url
		i.CanBack, i.CanForward = false, false
	})
	d.s.pageChanged(p)
	return nil
}

var (
	remoteReady   = embed.RemoteReady
	remoteTimeout = windowTimeout
	runRemote     = func(cmd *exec.Cmd) error { return cmd.Run() }
)

func (d *plainDriver) remote(ctx context.Context, args ...string) error {
	if err := d.awaitRemote(ctx); err != nil {
		return err
	}
	if d.exited() {
		return ErrSessionClosed
	}
	cmd := exec.CommandContext(ctx, d.s.Engine.Path, args...)
	cmd.Env = append(os.Environ(), d.s.view.Env()...)
	return runRemote(cmd)
}

func (d *plainDriver) addTab(ctx context.Context) error {
	if d.s.Profile.Engine.Chromium() {
		return d.stripOp(ctx, func(t *tabStrip) error { return t.add(d.s.view) })
	}
	return d.remote(ctx, "-profile", d.s.dir, "-allow-downgrade", "-new-tab", "about:newtab")
}

func (d *plainDriver) awaitRemote(ctx context.Context) error {
	settled := d.started.Add(plainSettle)
	deadline := time.Now().Add(remoteTimeout)
	for {
		ready, known := remoteReady(d.s.Profile.Engine.Chromium(), d.s.dir, d.s.view)
		if ready || (!known && time.Now().After(settled)) {
			return nil
		}
		if time.Now().After(deadline) {
			if known {
				return errNoRemote
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-d.s.done:
			return ErrSessionClosed
		case <-d.s.gone:
			return ErrSessionClosed
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (d *plainDriver) exited() bool {
	if !d.s.Alive() {
		return true
	}
	select {
	case <-d.s.gone:
		return true
	default:
		return false
	}
}

func (d *plainDriver) pageAt(url string) {
	if d.page.update(func(i *PageInfo) { i.URL = url }) {
		d.s.pageChanged(d.page)
	}
}

func (d *plainDriver) reload(ctx context.Context, p *Page) error {
	url := p.Info().URL
	if urlbar.IsBlank(url) {
		return nil
	}
	return d.navigate(ctx, p, url)
}

func (d *plainDriver) stop(context.Context, *Page) error { return nil }

func (d *plainDriver) traverse(context.Context, *Page, int) error { return nil }

func (d *plainDriver) closePage(context.Context, *Page) error { return nil }

func (d *plainDriver) applyScheme(context.Context) error { return nil }

func (d *plainDriver) shutdown(ctx context.Context) {
	d.s.view.CloseBrowser(d.s.pid())
}

func (d *plainDriver) disconnect() {
	d.once.Do(func() { close(d.quit) })
}
