package settings

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"rete/internal/model"
	"rete/internal/ui/theme"
	"rete/pkg/errs"

	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func Apply(th *material.Theme, s model.AppSettings) {
	p := theme.PaletteFor(s.Theme, s.CustomThemes)
	if ov, ok := s.ThemeOverrides[s.Theme]; ok {
		p = theme.ApplyOverride(p, ov)
	}
	if ov, ok := s.SyntaxOverrides[s.Theme]; ok {
		p.Syntax = theme.ApplySyntaxOverride(p.Syntax, ov)
	}
	theme.Apply(p)
	theme.CompactMenus = s.CompactMenus
	BodyTextSize = unit.Sp(float32(s.BodyTextSize))
	JSONIndent = s.JSONIndentSpaces
	if JSONIndent < 0 {
		JSONIndent = 2
	}
	PreviewMaxMB = s.PreviewMaxMB
	if PreviewMaxMB < 1 {
		PreviewMaxMB = 100
	}
	LinkPreviewMaxMB = s.LinkPreviewMaxMB
	if LinkPreviewMaxMB < 1 {
		LinkPreviewMaxMB = 100
	}
	SyntaxHighlightMaxMB = s.SyntaxHighlightMaxMB
	if SyntaxHighlightMaxMB < 1 {
		SyntaxHighlightMaxMB = 100
	}
	RespBodyPad = unit.Dp(s.ResponseBodyPadding)
	DefaultMethod = s.DefaultMethod
	if DefaultMethod == "" {
		DefaultMethod = "GET"
	}
	DefaultSplitRatio = s.DefaultSplitRatio
	if DefaultSplitRatio < 0.2 {
		DefaultSplitRatio = 0.5
	}
	if DefaultSplitRatio > 0.8 {
		DefaultSplitRatio = 0.8
	}
	AutoFormatJSON = s.AutoFormatJSON
	AutoFormatJSONRequest = s.AutoFormatJSONRequest
	StripJSONComments = s.StripJSONComments
	TrimTrailingWS = s.TrimTrailingWhitespace
	BracketColorization = s.BracketPairColorization
	StackBreakpointDp = s.StackBreakpointDp
	publishRequestConfig(s)
	if th != nil {
		th.Bg = theme.Bg
		th.Fg = theme.Fg
		th.ContrastBg = theme.Accent
		th.ContrastFg = theme.AccentFg
		th.TextSize = unit.Sp(BaseUITextSize)
	}
}

func publishRequestConfig(s model.AppSettings) {
	prev := requestConfig.Load()
	next := &RequestConfig{
		UserAgent:      s.UserAgent,
		DefaultHeaders: slices.Clone(s.DefaultHeaders),
		AcceptEncoding: s.DefaultAcceptEncoding,
		SendConnClose:  s.SendConnectionClose,
		Client:         prev.Client,
	}
	if next.UserAgent == "" {
		next.UserAgent = fallbackUserAgent
	}
	if key := httpKeyOf(s); next.Client == nil || next.Client != httpBuilt || key != httpBuiltKey {
		next.Client = buildHTTPClient(s)
		httpBuilt, httpBuiltKey = next.Client, key
	}
	requestConfig.Store(next)
	if prev.Client != nil && prev.Client != next.Client {
		if tr, ok := prev.Client.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
}

type httpKey struct {
	verifySSL, keepAlive, disableHTTP2, cookieJar, followRedirects bool
	maxConns, connectTO, tlsTO, idleTO, requestTO, maxRedirects    int
	proxy                                                          string
}

var (
	httpBuilt    *http.Client
	httpBuiltKey httpKey
)

func httpKeyOf(s model.AppSettings) httpKey {
	return httpKey{
		verifySSL:       s.VerifySSL,
		keepAlive:       s.KeepAlive,
		disableHTTP2:    s.DisableHTTP2,
		cookieJar:       s.CookieJarEnabled,
		followRedirects: s.FollowRedirects,
		maxConns:        s.MaxConnsPerHost,
		connectTO:       s.ConnectTimeoutSec,
		tlsTO:           s.TLSHandshakeTimeoutSec,
		idleTO:          s.IdleConnTimeoutSec,
		requestTO:       s.RequestTimeoutSec,
		maxRedirects:    s.MaxRedirects,
		proxy:           strings.TrimSpace(s.Proxy),
	}
}

func ParseProxy(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	label := "invalid proxy " + strconv.Quote(raw)
	full := raw
	if !strings.Contains(full, "://") {
		full = "http://" + full
	}
	u, err := url.Parse(full)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, errs.Wrap(label, err)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errs.New(label+": unsupported scheme "+strconv.Quote(u.Scheme), nil)
	}
	if u.Hostname() == "" {
		return nil, errs.New(label+": missing host", nil)
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, errs.New(label+": port out of range", nil)
		}
	}
	return u, nil
}

const (
	loadDialsAtOnce  = 128
	loadRefusedWait  = 25 * time.Millisecond
	loadRefusedTries = 5
	loadPortLow      = 1025
	loadPortHigh     = 49151
	loadPortTries    = 64
	loadSystemPorts  = 8192
	loadSystemLimit  = 14336
)

var ErrNoSourcePorts = errors.New("no free local ports left for another connection")

type loadDialer struct {
	dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	slots   chan struct{}
	timeout time.Duration

	mu   sync.Mutex
	used [(loadPortHigh-loadPortLow)/64 + 1]uint64
	next int

	resumeAt atomic.Int64
	system   atomic.Int64
}

type systemConn struct {
	net.Conn
	held *atomic.Int64
	once sync.Once
}

func (c *systemConn) Close() error {
	c.once.Do(func() { c.held.Add(-1) })
	return c.Conn.Close()
}

func connectionRefused(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == syscall.ECONNREFUSED || errno == 10061)
}

func (d *loadDialer) waitTurn(ctx context.Context) error {
	for {
		wait := time.Until(time.Unix(0, d.resumeAt.Load()))
		if wait <= 0 {
			return nil
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (d *loadDialer) noteResult(err error) {
	if err != nil && connectionRefused(err) {
		d.resumeAt.Store(time.Now().Add(loadRefusedWait).UnixNano())
	}
}

type pinnedConn struct {
	net.Conn
	release func()
	once    sync.Once
}

func (c *pinnedConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

func (d *loadDialer) takePort() (int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	span := loadPortHigh - loadPortLow + 1
	for range span {
		i := d.next
		d.next = (d.next + 1) % span
		if d.used[i/64]&(1<<(i%64)) == 0 {
			d.used[i/64] |= 1 << (i % 64)
			return loadPortHigh - i, true
		}
	}
	return 0, false
}

func (d *loadDialer) freePort(port int) {
	i := loadPortHigh - port
	d.mu.Lock()
	d.used[i/64] &^= 1 << (i % 64)
	d.mu.Unlock()
}

func ephemeralPortsExhausted(err error) bool {
	var se *os.SyscallError
	if errors.As(err, &se) && se.Syscall == "bind" {
		return true
	}
	return errors.Is(err, syscall.EADDRNOTAVAIL)
}

func localPortBusy(err error) bool {
	var se *os.SyscallError
	if errors.As(err, &se) && se.Syscall == "bind" {
		return true
	}
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == syscall.EADDRINUSE || errno == 10048)
}

func (d *loadDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	select {
	case d.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-d.slots }()
	var conn net.Conn
	var err error
	for range loadRefusedTries {
		if werr := d.waitTurn(ctx); werr != nil {
			return nil, werr
		}
		conn, err = d.dialOnce(ctx, network, addr)
		if err == nil || !connectionRefused(err) {
			break
		}
	}
	return conn, err
}

func (d *loadDialer) dialOnce(ctx context.Context, network, addr string) (net.Conn, error) {
	if d.system.Load() < loadSystemPorts {
		conn, err := d.dialSystem(ctx, network, addr)
		if err == nil || !(ephemeralPortsExhausted(err) || localPortBusy(err)) {
			return conn, err
		}
	}
	conn, fallBack, err := d.dialPinned(ctx, network, addr)
	if !fallBack {
		return conn, err
	}
	if d.system.Load() >= loadSystemLimit {
		return nil, ErrNoSourcePorts
	}
	return d.dialSystem(ctx, network, addr)
}

func (d *loadDialer) dialSystem(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := d.dial(ctx, network, addr)
	if err != nil {
		d.noteResult(err)
		return nil, err
	}
	d.system.Add(1)
	return &systemConn{Conn: conn, held: &d.system}, nil
}

func (d *loadDialer) dialPinned(ctx context.Context, network, addr string) (conn net.Conn, fallBack bool, err error) {
	for range loadPortTries {
		port, ok := d.takePort()
		if !ok {
			break
		}
		pinned := net.Dialer{Timeout: d.timeout, KeepAlive: 30 * time.Second, LocalAddr: &net.TCPAddr{Port: port}}
		conn, err := pinned.DialContext(ctx, network, addr)
		if err == nil {
			return &pinnedConn{Conn: conn, release: func() { d.freePort(port) }}, false, nil
		}
		if localPortBusy(err) && ctx.Err() == nil {
			continue
		}
		d.freePort(port)
		d.noteResult(err)
		return nil, false, err
	}
	return nil, true, nil
}

var loadPortCursor atomic.Int64

func LoadClient(workers int) (*http.Client, func()) {
	base := Request().Client
	tr, ok := base.Transport.(*http.Transport)
	if !ok || tr == nil {
		return base, func() {}
	}
	tr = tr.Clone()
	tr.MaxIdleConns = 0
	tr.MaxIdleConnsPerHost = max(workers, http.DefaultMaxIdleConnsPerHost)
	d := &loadDialer{dial: tr.DialContext, slots: make(chan struct{}, loadDialsAtOnce), timeout: 30 * time.Second}
	if httpBuiltKey.connectTO > 0 {
		d.timeout = time.Duration(httpBuiltKey.connectTO) * time.Second
	}
	if d.dial == nil {
		d.dial = (&net.Dialer{Timeout: d.timeout, KeepAlive: 30 * time.Second}).DialContext
	}
	d.next = int(loadPortCursor.Load())
	tr.DialContext = d.DialContext
	c := *base
	c.Transport = tr
	return &c, func() {
		tr.CloseIdleConnections()
		d.mu.Lock()
		loadPortCursor.Store(int64(d.next))
		d.mu.Unlock()
	}
}

func buildHTTPClient(s model.AppSettings) *http.Client {
	base, _ := http.DefaultTransport.(*http.Transport)
	var tr *http.Transport
	if base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	if !s.VerifySSL {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	} else {
		tr.TLSClientConfig = nil
	}
	tr.DisableKeepAlives = !s.KeepAlive
	if s.MaxConnsPerHost > 0 {
		tr.MaxConnsPerHost = s.MaxConnsPerHost
	} else {
		tr.MaxConnsPerHost = 0
	}
	if s.DisableHTTP2 {
		tr.ForceAttemptHTTP2 = false
		tr.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
	} else {
		tr.ForceAttemptHTTP2 = true
		tr.TLSNextProto = nil
	}
	if s.ConnectTimeoutSec > 0 {
		dialer := &net.Dialer{
			Timeout:   time.Duration(s.ConnectTimeoutSec) * time.Second,
			KeepAlive: 30 * time.Second,
		}
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		}
	}
	if s.TLSHandshakeTimeoutSec > 0 {
		tr.TLSHandshakeTimeout = time.Duration(s.TLSHandshakeTimeoutSec) * time.Second
	}
	tr.IdleConnTimeout = time.Duration(s.IdleConnTimeoutSec) * time.Second
	if u, err := ParseProxy(s.Proxy); err != nil {
		tr.Proxy = func(*http.Request) (*url.URL, error) { return nil, err }
	} else if u != nil {
		tr.Proxy = http.ProxyURL(u)
	}
	c := &http.Client{Transport: tr}
	if s.RequestTimeoutSec > 0 {
		c.Timeout = time.Duration(s.RequestTimeoutSec) * time.Second
	}
	if s.CookieJarEnabled {
		if persistentJar == nil {
			if jar, err := cookiejar.New(nil); err == nil {
				persistentJar = jar
			}
		}
		c.Jar = persistentJar
	} else {
		persistentJar = nil
	}
	switch {
	case !s.FollowRedirects:
		c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	case s.MaxRedirects > 0:
		maxR := s.MaxRedirects
		c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxR {
				return errors.New("stopped after " + strconv.Itoa(maxR) + " redirects")
			}
			return nil
		}
	}
	return c
}
