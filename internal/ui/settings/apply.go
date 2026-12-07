package settings

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"rete/internal/model"
	"rete/internal/ui/theme"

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
	UserAgent = s.UserAgent
	if UserAgent == "" {
		UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	}
	DefaultHeaders = append(DefaultHeaders[:0], s.DefaultHeaders...)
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
	SendConnClose = s.SendConnectionClose
	AcceptEncoding = s.DefaultAcceptEncoding
	BracketColorization = s.BracketPairColorization
	StackBreakpointDp = s.StackBreakpointDp
	if key := httpKeyOf(s); HTTPClient == nil || HTTPClient != httpBuilt || key != httpBuiltKey {
		oldClient := HTTPClient
		HTTPClient = buildHTTPClient(s)
		httpBuilt, httpBuiltKey = HTTPClient, key
		if oldClient != nil && oldClient != HTTPClient {
			if tr, ok := oldClient.Transport.(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
		}
	}
	if th != nil {
		th.Bg = theme.Bg
		th.Fg = theme.Fg
		th.ContrastBg = theme.Accent
		th.ContrastFg = theme.AccentFg
		th.TextSize = unit.Sp(float32(s.UITextSize))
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
	if raw := strings.TrimSpace(s.Proxy); raw != "" {
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			tr.Proxy = http.ProxyURL(u)
		}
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
				return fmt.Errorf("stopped after %d redirects", maxR)
			}
			return nil
		}
	}
	return c
}
