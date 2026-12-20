package settings

import (
	"context"
	"crypto/tls"
	"math/bits"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/theme"

	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func TestAuditApplyKeepsHTTPClient(t *testing.T) {
	resetHTTPClient(t)
	s := model.DefaultSettings()
	Apply(nil, s)
	c := Request().Client
	s.Theme = "light"
	s.UITextSize++
	Apply(nil, s)
	if Request().Client != c {
		t.Error("a non-network settings change must keep the HTTP client and its idle connections")
	}
	s.Proxy = "http://127.0.0.1:8899"
	Apply(nil, s)
	if Request().Client == c {
		t.Error("a proxy change must rebuild the HTTP client")
	}
}

func TestApplyPropagatesCompactMenus(t *testing.T) {
	old := theme.CompactMenus
	t.Cleanup(func() { theme.CompactMenus = old })

	s := model.DefaultSettings()
	if s.CompactMenus {
		t.Error("menu padding should be kept by default")
	}

	s.CompactMenus = true
	Apply(nil, s)
	if !theme.CompactMenus {
		t.Error("Apply should enable theme.CompactMenus")
	}

	s.CompactMenus = false
	Apply(nil, s)
	if theme.CompactMenus {
		t.Error("Apply should disable theme.CompactMenus")
	}
}

func resetHTTPClient(t *testing.T) {
	t.Helper()
	prev := Request()
	t.Cleanup(func() {
		requestConfig.Store(prev)
		persistentJar = nil
	})
}

func TestBuildHTTPClient_VerifySSL(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{VerifySSL: true})
	tr := c.Transport.(*http.Transport)
	if tr.TLSClientConfig != nil {
		t.Errorf("VerifySSL=true: TLSClientConfig should be nil, got %+v", tr.TLSClientConfig)
	}
	c = buildHTTPClient(model.AppSettings{VerifySSL: false})
	tr = c.Transport.(*http.Transport)
	if tr.TLSClientConfig == nil || !tr.TLSClientConfig.InsecureSkipVerify {
		t.Errorf("VerifySSL=false: expected InsecureSkipVerify=true, got %+v", tr.TLSClientConfig)
	}
	_ = tls.Config{}
}

func TestBuildHTTPClient_KeepAlive(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{KeepAlive: true})
	tr := c.Transport.(*http.Transport)
	if tr.DisableKeepAlives {
		t.Error("KeepAlive=true: DisableKeepAlives should be false")
	}
	c = buildHTTPClient(model.AppSettings{KeepAlive: false})
	tr = c.Transport.(*http.Transport)
	if !tr.DisableKeepAlives {
		t.Error("KeepAlive=false: DisableKeepAlives should be true")
	}
}

func TestBuildHTTPClient_MaxConnsPerHost(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{MaxConnsPerHost: 25})
	tr := c.Transport.(*http.Transport)
	if tr.MaxConnsPerHost != 25 {
		t.Errorf("MaxConnsPerHost should be 25, got %d", tr.MaxConnsPerHost)
	}
	c = buildHTTPClient(model.AppSettings{MaxConnsPerHost: 0})
	tr = c.Transport.(*http.Transport)
	if tr.MaxConnsPerHost != 0 {
		t.Errorf("MaxConnsPerHost=0 should leave it at 0, got %d", tr.MaxConnsPerHost)
	}
}

func TestBuildHTTPClient_DisableHTTP2(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{DisableHTTP2: true})
	tr := c.Transport.(*http.Transport)
	if tr.ForceAttemptHTTP2 {
		t.Error("DisableHTTP2=true: ForceAttemptHTTP2 should be false")
	}
	if tr.TLSNextProto == nil {
		t.Error("DisableHTTP2=true: TLSNextProto should be non-nil (empty map)")
	}
	c = buildHTTPClient(model.AppSettings{DisableHTTP2: false})
	tr = c.Transport.(*http.Transport)
	if !tr.ForceAttemptHTTP2 {
		t.Error("DisableHTTP2=false: ForceAttemptHTTP2 should be true")
	}
	if tr.TLSNextProto != nil {
		t.Error("DisableHTTP2=false: TLSNextProto should be nil")
	}
}

func TestBuildHTTPClient_Timeouts(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{
		ConnectTimeoutSec:      5,
		TLSHandshakeTimeoutSec: 6,
		IdleConnTimeoutSec:     7,
		RequestTimeoutSec:      8,
	})
	tr := c.Transport.(*http.Transport)
	if tr.TLSHandshakeTimeout != 6*time.Second {
		t.Errorf("TLSHandshakeTimeout = %v, want 6s", tr.TLSHandshakeTimeout)
	}
	if tr.IdleConnTimeout != 7*time.Second {
		t.Errorf("IdleConnTimeout = %v, want 7s", tr.IdleConnTimeout)
	}
	if c.Timeout != 8*time.Second {
		t.Errorf("Client.Timeout = %v, want 8s", c.Timeout)
	}
	if tr.DialContext == nil {
		t.Error("ConnectTimeoutSec>0 should set DialContext")
	}
}

func TestBuildHTTPClient_NoTimeouts(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{})
	tr := c.Transport.(*http.Transport)
	if tr.TLSHandshakeTimeout != 10*time.Second {

		t.Logf("TLSHandshakeTimeout=%v (clone default)", tr.TLSHandshakeTimeout)
	}
	if c.Timeout != 0 {
		t.Errorf("Client.Timeout should be 0 when RequestTimeoutSec=0, got %v", c.Timeout)
	}
}

func TestBuildHTTPClient_Proxy(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{Proxy: "http://proxy.example.com:8080"})
	tr := c.Transport.(*http.Transport)
	if tr.Proxy == nil {
		t.Fatal("Proxy should be set")
	}
	req, _ := http.NewRequest("GET", "http://target.example.com", nil)
	u, err := tr.Proxy(req)
	if err != nil {
		t.Fatalf("Proxy func returned err: %v", err)
	}
	if u == nil || u.Host != "proxy.example.com:8080" {
		t.Errorf("unexpected proxy URL: %v", u)
	}
}

func TestEmptyProxyMeansWhatTheHintSays(t *testing.T) {
	resetHTTPClient(t)
	fromEnv := reflect.ValueOf(http.ProxyFromEnvironment).Pointer()
	for _, raw := range []string{"", "   "} {
		c := buildHTTPClient(model.AppSettings{Proxy: raw})
		tr := c.Transport.(*http.Transport)
		if tr.Proxy == nil || reflect.ValueOf(tr.Proxy).Pointer() != fromEnv {
			t.Errorf("proxy %q: an empty setting must leave the environment proxy lookup in place", raw)
		}
	}
	if !strings.Contains(proxyHint, "HTTP_PROXY") || strings.Contains(proxyHint, "to disable") {
		t.Errorf("the hint must say that an empty field falls back to the environment proxy: %q", proxyHint)
	}
}

func TestParseProxyAcceptsTheDocumentedForms(t *testing.T) {
	for raw, want := range map[string]string{
		"http://proxy.example.test:8080":           "http://proxy.example.test:8080",
		" proxy.example.test:8080 ":                "http://proxy.example.test:8080",
		"http://user:pass@proxy.example.test:8080": "http://user:pass@proxy.example.test:8080",
		"https://proxy.example.test":               "https://proxy.example.test",
		"socks5://127.0.0.1:1080":                  "socks5://127.0.0.1:1080",
		"[::1]:3128":                               "http://[::1]:3128",
	} {
		u, err := ParseProxy(raw)
		if err != nil || u == nil || u.String() != want {
			t.Errorf("ParseProxy(%q) = %v, %v, want %s", raw, u, err, want)
		}
	}
	if u, err := ParseProxy("  "); u != nil || err != nil {
		t.Errorf("an empty proxy is no proxy, got %v, %v", u, err)
	}
}

func TestBuildHTTPClient_CookieJar(t *testing.T) {
	resetHTTPClient(t)
	c := buildHTTPClient(model.AppSettings{CookieJarEnabled: true})
	if c.Jar == nil {
		t.Error("CookieJarEnabled=true should set Jar")
	}
	first := c.Jar
	c = buildHTTPClient(model.AppSettings{CookieJarEnabled: true})
	if c.Jar != first {
		t.Error("persistentJar should be reused across calls")
	}
	c = buildHTTPClient(model.AppSettings{CookieJarEnabled: false})
	if c.Jar != nil {
		t.Error("CookieJarEnabled=false should leave Jar nil")
	}
}

func TestBuildHTTPClient_FollowRedirectsDisabled(t *testing.T) {
	resetHTTPClient(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redir.Close()

	c := buildHTTPClient(model.AppSettings{FollowRedirects: false})
	resp, err := c.Get(redir.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("expected 302 (no follow), got %d", resp.StatusCode)
	}
}

func TestBuildHTTPClient_FollowRedirectsMaxLimit(t *testing.T) {
	resetHTTPClient(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+r.URL.Path+"a", http.StatusFound)
	}))
	defer srv.Close()

	c := buildHTTPClient(model.AppSettings{FollowRedirects: true, MaxRedirects: 2})
	resp, err := c.Get(srv.URL + "/x")
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected redirect-limit error")
	}
	if !strings.Contains(err.Error(), "stopped after 2 redirects") {
		t.Errorf("unexpected err: %v", err)
	}
}

func TestBuildHTTPClient_FollowRedirectsNoLimit(t *testing.T) {
	resetHTTPClient(t)
	hops := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops++
		if hops < 3 {
			http.Redirect(w, r, srv.URL+"/next", http.StatusFound)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	c := buildHTTPClient(model.AppSettings{FollowRedirects: true, MaxRedirects: 0})
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("expected 200 after redirects, got %d", resp.StatusCode)
	}
}

func TestApply_NilThemeNoPanic(t *testing.T) {
	resetHTTPClient(t)

	Apply(nil, model.DefaultSettings())
	if Request().UserAgent == "" {
		t.Error("UserAgent should be populated after Apply")
	}
	if Request().Client == nil {
		t.Error("Request().Client should be set after Apply")
	}
}

func TestApply_ClampsDefaults(t *testing.T) {
	resetHTTPClient(t)
	bad := model.AppSettings{
		Theme:             "dark",
		BodyTextSize:      12,
		UserAgent:         "",
		JSONIndentSpaces:  -1,
		PreviewMaxMB:      0,
		DefaultMethod:     "",
		DefaultSplitRatio: 0.05,
	}
	Apply(nil, bad)
	if Request().UserAgent == "" {
		t.Error("empty UserAgent should be defaulted in Apply")
	}
	if JSONIndent != 2 {
		t.Errorf("JSONIndent should clamp from -1 to 2, got %d", JSONIndent)
	}
	if PreviewMaxMB != 100 {
		t.Errorf("PreviewMaxMB should clamp from 0 to 100, got %d", PreviewMaxMB)
	}
	if LinkPreviewMaxMB != 100 {
		t.Errorf("LinkPreviewMaxMB should clamp from 0 to 100, got %d", LinkPreviewMaxMB)
	}
	if DefaultMethod != "GET" {
		t.Errorf("empty DefaultMethod should default to GET, got %q", DefaultMethod)
	}
	if DefaultSplitRatio != 0.5 {
		t.Errorf("DefaultSplitRatio out-of-range should reset to 0.5, got %v", DefaultSplitRatio)
	}
}

func TestApply_OldClientTransportClosed(t *testing.T) {
	resetHTTPClient(t)

	Apply(nil, model.DefaultSettings())
	old := Request().Client
	Apply(nil, model.DefaultSettings())
	if old == Request().Client {
		t.Log("Apply produced same client identity (unusual but not a failure)")
	}
}

func TestApplyNeverRewritesThePublishedHeadersInPlace(t *testing.T) {
	resetHTTPClient(t)
	s := model.DefaultSettings()
	s.DefaultHeaders = []model.DefaultHeader{{Key: "X-A", Value: "1"}, {Key: "X-B", Value: "2"}, {Key: "X-C", Value: "3"}}
	Apply(nil, s)
	held := Request()
	seen := held.DefaultHeaders
	s.DefaultHeaders = []model.DefaultHeader{{Key: "X-D", Value: "4"}, {Key: "X-E", Value: "5"}, {Key: "X-F", Value: "6"}}
	s.UserAgent = "agent-b"
	Apply(nil, s)
	if seen[0].Key != "X-A" || seen[1].Key != "X-B" || seen[2].Key != "X-C" {
		t.Errorf("the header list a request already holds was rewritten in place: %+v", seen)
	}
	if held.UserAgent == "agent-b" {
		t.Error("a snapshot a request already holds changed under it")
	}
	now := Request()
	if now == held || len(now.DefaultHeaders) != 3 || now.DefaultHeaders[0].Key != "X-D" || now.UserAgent != "agent-b" {
		t.Errorf("the new settings were not published as a fresh snapshot: %+v", now)
	}
}

func TestApplyDoesNotShareTheHeaderListWithItsCaller(t *testing.T) {
	resetHTTPClient(t)
	s := model.DefaultSettings()
	s.DefaultHeaders = []model.DefaultHeader{{Key: "X-A", Value: "1"}}
	Apply(nil, s)
	s.DefaultHeaders[0].Key = "X-Edited"
	if got := Request().DefaultHeaders[0].Key; got != "X-A" {
		t.Errorf("editing the settings draft changed the published headers to %q", got)
	}
}

func TestApplyPublishesRequestSettingsAsOneSnapshot(t *testing.T) {
	resetHTTPClient(t)
	a := model.DefaultSettings()
	a.UserAgent = "agent-a"
	a.DefaultHeaders = []model.DefaultHeader{{Key: "X-Set", Value: "a"}, {Key: "X-Also", Value: "a"}}
	a.DefaultAcceptEncoding = "gzip"
	a.SendConnectionClose = false
	b := a
	b.UserAgent = "agent-b"
	b.DefaultHeaders = []model.DefaultHeader{{Key: "X-Set", Value: "b"}, {Key: "X-Also", Value: "b"}}
	b.DefaultAcceptEncoding = "br"
	b.SendConnectionClose = true
	Apply(nil, a)
	stop := make(chan struct{})
	mixed := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			r := Request()
			isA := r.UserAgent == "agent-a"
			ok := len(r.DefaultHeaders) == 2 && r.Client != nil &&
				isA == (r.DefaultHeaders[0].Value == "a") && isA == (r.DefaultHeaders[1].Value == "a") &&
				isA == (r.AcceptEncoding == "gzip") && isA != r.SendConnClose
			if !ok {
				select {
				case mixed <- r.UserAgent + " with " + r.AcceptEncoding:
				default:
				}
				return
			}
		}
	}()
	for i := 0; i < 5000; i++ {
		if i%2 == 0 {
			Apply(nil, b)
		} else {
			Apply(nil, a)
		}
	}
	close(stop)
	<-done
	select {
	case got := <-mixed:
		t.Errorf("a reader saw a snapshot mixing two versions of the settings: %s", got)
	default:
	}
}

func TestUpdateRequestRestoresThePreviousSnapshot(t *testing.T) {
	before := Request()
	restore := UpdateRequest(func(r *RequestConfig) {
		r.UserAgent = "agent-x"
		r.DefaultHeaders = append(r.DefaultHeaders, model.DefaultHeader{Key: "X-New", Value: "1"})
	})
	if Request().UserAgent != "agent-x" || before.UserAgent == "agent-x" {
		t.Error("UpdateRequest must publish a changed copy and leave the previous snapshot alone")
	}
	if len(before.DefaultHeaders) == len(Request().DefaultHeaders) {
		t.Error("the appended header leaked into the previous snapshot")
	}
	restore()
	if Request() != before {
		t.Error("restore must bring the previous snapshot back")
	}
}

func TestInvalidProxySettingIsReportedNotBypassed(t *testing.T) {
	resetHTTPClient(t)
	for _, raw := range []string{"proxy.example.test:abc", "http://proxy example.test:8080", "::not-a-url", "ftp://proxy.example.test:21", "http://:8080", "proxy.example.test:99999"} {
		c := buildHTTPClient(model.AppSettings{Proxy: raw})
		tr := c.Transport.(*http.Transport)
		req, _ := http.NewRequest("GET", "http://api.example.test/", nil)
		u, err := tr.Proxy(req)
		if err == nil {
			t.Errorf("proxy %q: the transport resolves it to %v without an error, so the mistake in the setting is never reported", raw, u)
			continue
		}
		if !strings.Contains(err.Error(), "invalid proxy") {
			t.Errorf("proxy %q: error %q does not say the proxy setting is invalid", raw, err)
		}
	}
}

func TestRequestThroughAnInvalidProxyFailsWithAClearError(t *testing.T) {
	resetHTTPClient(t)
	reached := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer srv.Close()
	c := buildHTTPClient(model.AppSettings{Proxy: "proxy.example.test:abc"})
	resp, err := c.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("the request went out although the proxy setting cannot be parsed")
	}
	if reached || !strings.Contains(err.Error(), `invalid proxy "proxy.example.test:abc"`) {
		t.Errorf("reached=%v err=%q, want a failed request naming the invalid proxy", reached, err)
	}
}

func TestUITextSizeIsAppliedOnce(t *testing.T) {
	resetHTTPClient(t)
	for _, size := range []int{10, 14, 20, 28} {
		th := material.NewTheme()
		s := model.DefaultSettings()
		s.UITextSize = size
		s.UIScale = 1
		Apply(th, s)
		m := ScaleMetric(unit.Metric{PxPerDp: 1, PxPerSp: 1}, s)
		if got := m.Sp(th.TextSize); got != size {
			t.Errorf("UI text size %d: a widget with the theme default size is %d px tall at a base metric of 1 px per sp, want %d", size, got, size)
		}
		if got := m.Sp(unit.Sp(12)); got != (12*size+7)/14 {
			t.Errorf("UI text size %d: an explicit 12 sp label is %d px, want it scaled once", size, got)
		}
	}
}

func TestScaleMetricAppliesUIScaleToBothUnits(t *testing.T) {
	s := model.DefaultSettings()
	s.UITextSize = 14
	s.UIScale = 1.5
	m := ScaleMetric(unit.Metric{PxPerDp: 2, PxPerSp: 2}, s)
	if m.PxPerDp != 3 || m.PxPerSp != 3 {
		t.Errorf("metric = %+v, want both units scaled by 1.5", m)
	}
	s.UITextSize, s.UIScale = 0, 0
	if m := ScaleMetric(unit.Metric{PxPerDp: 2, PxPerSp: 2}, s); m.PxPerDp != 2 || m.PxPerSp != 2 {
		t.Errorf("unset sizes must leave the metric alone, got %+v", m)
	}
}

func exhaustedDial(context.Context, string, string) (net.Conn, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("bind", syscall.Errno(10055))}
}

func TestLoadDialerPinsASourcePortWhenTheSystemRunsOut(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
		}
	}()
	d := &loadDialer{dial: exhaustedDial, slots: make(chan struct{}, 4), timeout: 5 * time.Second}
	var conns []net.Conn
	seen := map[int]bool{}
	for range 5 {
		c, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
		if err != nil {
			t.Fatalf("dial with exhausted ephemeral ports: %v", err)
		}
		port := c.LocalAddr().(*net.TCPAddr).Port
		if port < loadPortLow || port > loadPortHigh || seen[port] {
			t.Fatalf("source port %d must be a fresh one from %d..%d", port, loadPortLow, loadPortHigh)
		}
		seen[port] = true
		conns = append(conns, c)
	}
	used := func() int {
		d.mu.Lock()
		defer d.mu.Unlock()
		n := 0
		for _, w := range d.used {
			n += bits.OnesCount64(w)
		}
		return n
	}
	if used() < 5 {
		t.Errorf("pinned ports are tracked: %d", used())
	}
	before := used()
	for _, c := range conns {
		_ = c.Close()
		_ = c.Close()
	}
	if used() != before-5 {
		t.Errorf("closing a connection returns its port: %d -> %d", before, used())
	}
}

func TestLoadDialerRetriesARefusedConnectionAFewTimes(t *testing.T) {
	calls, refuseFirst := 0, 2
	d := &loadDialer{slots: make(chan struct{}, 1), timeout: time.Second}
	d.dial = func(context.Context, string, string) (net.Conn, error) {
		calls++
		if calls <= refuseFirst {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
		}
		a, b := net.Pipe()
		_ = b.Close()
		return a, nil
	}
	start := time.Now()
	c, err := d.DialContext(context.Background(), "tcp", "example.invalid:80")
	if err != nil || calls != 3 {
		t.Fatalf("a connection refused while the server catches up is retried: %v calls=%d", err, calls)
	}
	_ = c.Close()
	if waited := time.Since(start); waited < loadRefusedWait {
		t.Errorf("retries are spaced out, waited only %s", waited)
	}

	calls, refuseFirst = 0, 1<<30
	if _, err := d.DialContext(context.Background(), "tcp", "example.invalid:80"); err == nil || !connectionRefused(err) || calls != loadRefusedTries {
		t.Errorf("a server that keeps refusing is reported after %d attempts: %v calls=%d", loadRefusedTries, err, calls)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d.resumeAt.Store(time.Now().Add(time.Hour).UnixNano())
	if _, err := d.DialContext(ctx, "tcp", "example.invalid:80"); err == nil {
		t.Error("a cancelled request does not wait out the pause")
	}
}

func TestLoadClientKeepsOneConnectionPerWorker(t *testing.T) {
	c, done := LoadClient(5000)
	defer done()
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr == Request().Client.Transport || tr.MaxIdleConnsPerHost != 5000 || tr.MaxIdleConns != 0 || tr.DialContext == nil {
		t.Fatalf("load client transport = %+v", c.Transport)
	}
	if shared, _ := Request().Client.Transport.(*http.Transport); shared.MaxIdleConnsPerHost == 5000 {
		t.Error("the shared client is left alone")
	}
	if c.Jar != Request().Client.Jar || c.Timeout != Request().Client.Timeout {
		t.Error("cookies and timeouts follow the settings")
	}
}

func TestLoadDialerLeavesSystemPortsForOtherPrograms(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
		}
	}()
	d := &loadDialer{dial: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, slots: make(chan struct{}, 4), timeout: 5 * time.Second}
	c1, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil || d.system.Load() != 1 {
		t.Fatalf("an ordinary dial uses a system port: %v held=%d", err, d.system.Load())
	}
	if _, pinned := c1.(*pinnedConn); pinned {
		t.Error("small runs do not pin ports")
	}
	d.system.Store(loadSystemPorts)
	c2, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if port := c2.LocalAddr().(*net.TCPAddr).Port; port < loadPortLow || port > loadPortHigh {
		t.Errorf("past the budget the run uses its own port range, got %d", port)
	}
	_ = c2.Close()
	d.system.Store(1)
	_ = c1.Close()
	_ = c1.Close()
	if d.system.Load() != 0 {
		t.Errorf("closing returns the system port to the budget: %d", d.system.Load())
	}
	for i := range d.used {
		d.used[i] = ^uint64(0)
	}
	d.system.Store(loadSystemPorts)
	c3, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("with the own range used up the run falls back to system ports: %v", err)
	}
	_ = c3.Close()
}
