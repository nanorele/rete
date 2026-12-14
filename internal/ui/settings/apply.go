package settings

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strconv"
	"strings"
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
