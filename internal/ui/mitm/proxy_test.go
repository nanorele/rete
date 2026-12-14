package mitm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"image"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rete/pkg/ws"
)

func TestAudit01_StopReleasesHeldMessage(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	p.Manual.SetOn(true)
	t.Cleanup(func() { p.Manual.SetOn(false) })

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 20 * time.Second}
	go func() {
		resp, err := cl.Get(upstream.URL + "/held")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}()
	waitQueue(t, p.Manual, 1)

	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not return within 3s while a message was held in the intercept queue (UI goroutine would hang)")
	}
	if n := p.Manual.Len(); n != 0 {
		t.Errorf("held queue still has %d entries after Stop", n)
	}
}

func TestAudit01_StopDoesNotWaitForUpstream(t *testing.T) {
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	defer close(release)

	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 20 * time.Second}
	go func() {
		resp, err := cl.Get(upstream.URL + "/slow")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for p.Store.Len() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if p.Store.Len() == 0 {
		t.Fatal("precondition: the slow request never reached the proxy")
	}
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop blocked for more than 3s on an in-flight upstream request")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Stop took %v with an in-flight upstream request, want well under 1s", d)
	}
}

func TestAudit01_HoldAfterStopDoesNotBlock(t *testing.T) {
	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	p.Manual.SetOn(true)
	t.Cleanup(func() { p.Manual.SetOn(false) })
	p.Stop()

	done := make(chan bool, 1)
	go func() {
		_, _, _, _, drop := p.processRequest(&Flow{ID: 1, Host: "x"}, "GET", "/", "HTTP/1.1", nil, nil, true)
		done <- drop
	}()
	select {
	case drop := <-done:
		if !drop {
			t.Error("a message that reaches the interceptor after Stop must be dropped")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a message arriving after Stop was parked in the intercept queue forever")
	}
}

func TestAudit06_BindAddrCanBeCleared(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.frames(2)
	if rig.s.BindAddr.Text() != DefaultAddr {
		t.Fatalf("precondition: bind = %q", rig.s.BindAddr.Text())
	}
	rig.s.BindAddr.SetText("")
	rig.frames(2)
	rig.sidebarFrames(1)
	if got := rig.s.BindAddr.Text(); got != "" {
		t.Errorf("emptied Bind field was refilled with %q", got)
	}
	rig.s.BindAddr.Insert("0.0.0.0:9000")
	rig.frames(2)
	if got := rig.s.BindAddr.Text(); got != "0.0.0.0:9000" {
		t.Errorf("typing after clearing produced %q, want 0.0.0.0:9000", got)
	}
}

var (
	testTrustMu      sync.Mutex
	testTrustCalls   []string
	testTrustRemoved *CA
	testTrustByCN    atomic.Bool
	testTrustForCA   atomic.Bool
	testAdmin        atomic.Bool
)

func trustCalls() []string {
	testTrustMu.Lock()
	defer testTrustMu.Unlock()
	return append([]string(nil), testTrustCalls...)
}

func resetTrustFakes() {
	testTrustMu.Lock()
	testTrustCalls = nil
	testTrustRemoved = nil
	testTrustMu.Unlock()
	testTrustByCN.Store(false)
	testTrustForCA.Store(false)
	testAdmin.Store(false)
}

func TestAuditCA_StartNeverGeneratesOrInstalls(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	rig := newUIRig(t, image.Pt(1200, 900))
	rig.s.BindAddr.SetText("127.0.0.1:0")
	rig.frames(2)
	rig.s.StartBtn.Click()
	rig.frames(3)
	rig.sidebarFrames(3)
	if !rig.s.Proxy.Running() {
		t.Fatalf("precondition: proxy did not start: %q", rig.s.StatusBanner)
	}
	time.Sleep(100 * time.Millisecond)
	rig.sidebarFrames(2)
	if rig.s.Proxy.CA() != nil {
		t.Error("starting the proxy generated a CA")
	}
	if _, err := os.Stat(CACertPath(MITMDir())); err == nil {
		t.Error("starting the proxy wrote a CA to disk")
	}
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("starting the proxy touched the trust store: %v", calls)
	}
}

func waitCAIdle(t *testing.T, rig *uiRig) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		rig.sidebarFrames(1)
		if !rig.s.caBusy && len(rig.s.caQueue) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("CA jobs never finished")
}

func TestCanonicalHost(t *testing.T) {
	cases := map[string]string{
		"localhost":    "127.0.0.1",
		"LOCALHOST":    "127.0.0.1",
		"  Localhost ": "127.0.0.1",
		"::1":          "127.0.0.1",
		"[::1]":        "127.0.0.1",
		"0.0.0.0":      "127.0.0.1",
		"example.com":  "example.com",
		"EXAMPLE.COM":  "example.com",
	}
	for in, want := range cases {
		if got := canonicalHost(in); got != want {
			t.Errorf("canonicalHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameHost(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"127.0.0.1:8888", "localhost:8888", true},
		{"127.0.0.1:8888", "127.0.0.1:9999", false},
		{"example.com", "EXAMPLE.com", true},
		{"example.com:80", "example.com:81", false},
		{"example.com", "other.test", false},

		{"example.com:80", "example.com", true},
	}
	for _, c := range cases {
		if got := sameHost(c.a, c.b); got != c.want {
			t.Errorf("sameHost(%q,%q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func firstNonLoopbackIP(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skip("no interface addresses: " + err.Error())
	}
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLoopback() || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		if v4 := ipn.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	t.Skip("this host has no non-loopback IPv4 address")
	return ""
}

func TestSameHostWildcardBindMatchesLocalIPs(t *testing.T) {
	lan := firstNonLoopbackIP(t)
	host, _ := os.Hostname()
	cases := []struct {
		target, listen string
		want           bool
	}{
		{lan + ":8888", "0.0.0.0:8888", true},
		{lan + ":8888", "[::]:8888", true},
		{"127.0.0.1:8888", "[::]:8888", true},
		{"localhost:8888", "[::]:8888", true},
		{"[::1]:8888", "0.0.0.0:8888", true},
		{lan + ":8889", "0.0.0.0:8888", false},
		{"192.0.2.77:8888", "0.0.0.0:8888", false},
		{"upstream.example.com:8888", "0.0.0.0:8888", false},
		{lan + ":8888", "127.0.0.1:8888", false},
		{"127.0.0.1:8888", "", false},
	}
	if host != "" {
		cases = append(cases, struct {
			target, listen string
			want           bool
		}{strings.ToUpper(host) + ":8888", "0.0.0.0:8888", true})
	}
	for _, c := range cases {
		if got := sameHost(c.target, c.listen); got != c.want {
			t.Errorf("sameHost(%q, %q) = %v, want %v", c.target, c.listen, got, c.want)
		}
	}
}

func TestProxyDefaultPortRequestIsNotTreatedAsSelf(t *testing.T) {
	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = io.WriteString(c, "GET http://127.0.0.1/ HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusMisdirectedRequest {
		t.Fatal("a request for port 80 of this machine is not a request for the proxy listener")
	}
}

func TestDialUpstreamDoHFailureDoesNotFallbackToLoopback(t *testing.T) {
	hits, _ := fakeDoH(t, "")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())

	p := NewProxy(NewStore())
	p.Rules.Set("localhost", HostRule{UseDoH: true})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := p.dialUpstream(ctx, "tcp", "localhost", port)
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil {
		t.Fatal("a failed DoH lookup fell back to the system resolver and reached loopback")
	}
	if !strings.Contains(err.Error(), "DoH") {
		t.Fatalf("the dial error must name the DoH failure, got %v", err)
	}

	p.Rules.Set("app.example.com", HostRule{UseDoH: true})
	before := hits.Load()
	conn, err = p.dialUpstream(ctx, "tcp", "app.example.com", port)
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil || hits.Load() == before {
		t.Fatalf("an unanswered DoH lookup must fail the dial after asking the resolver: err=%v", err)
	}
}

func TestHTTPForwardIgnoresSelfProxyFromEnv(t *testing.T) {
	var envProxyHits atomic.Int32
	envProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		envProxyHits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer envProxy.Close()
	t.Setenv("HTTP_PROXY", envProxy.URL)
	t.Setenv("NO_PROXY", "")

	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits.Add(1)
		_, _ = io.WriteString(w, "direct")
	}))
	defer upstream.Close()
	_, upPort, _ := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))

	fakeDoH(t, "127.0.0.1")
	p := NewProxy(NewStore())
	p.Rules.Set("upstream.example.com", HostRule{UseDoH: true})
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	if tr := p.forwardTransport("upstream.example.com", upPort); tr.Proxy != nil {
		t.Error("the forward transport must not take an upstream proxy from the environment")
	}

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 10 * time.Second}
	resp, err := cl.Get("http://upstream.example.com:" + upPort + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if n := envProxyHits.Load(); n != 0 {
		t.Fatalf("the request was sent to the proxy from HTTP_PROXY %d time(s)", n)
	}
	if string(body) != "direct" || upstreamHits.Load() != 1 {
		t.Fatalf("upstream must be reached directly exactly once: body=%q hits=%d", body, upstreamHits.Load())
	}
	if n := p.Store.Len(); n != 1 {
		t.Fatalf("exactly one flow expected, got %d", n)
	}
}

func TestSplitHostPort(t *testing.T) {
	h, p, err := splitHostPort("example.com:8080", "80")
	if err != nil || h != "example.com" || p != "8080" {
		t.Fatalf("got %q %q %v", h, p, err)
	}

	h, p, err = splitHostPort("example.com", "443")
	if err != nil || h != "example.com" || p != "443" {
		t.Fatalf("default port: got %q %q %v", h, p, err)
	}

	h, p, err = splitHostPort("[::1]:9999", "443")
	if err != nil || h != "::1" || p != "9999" {
		t.Fatalf("ipv6: got %q %q %v", h, p, err)
	}
}

func TestStripHopByHop(t *testing.T) {
	h := http.Header{}
	h.Set("Connection", "X-Custom, Keep-Alive")
	h.Set("X-Custom", "drop me")
	h.Set("Keep-Alive", "timeout=5")
	h.Set("Proxy-Authenticate", "Basic")
	h.Set("Transfer-Encoding", "chunked")
	h.Set("Upgrade", "websocket")
	h.Set("X-Keep", "kept")
	h.Set("Trailer", "Expires")
	h.Set("Te", "trailers")
	h.Set("Proxy-Authorization", "creds")

	stripHopByHop(h)

	for _, k := range []string{
		"Connection", "Keep-Alive", "Proxy-Authenticate", "Transfer-Encoding",
		"Upgrade", "X-Custom", "Trailer", "Te", "Proxy-Authorization",
	} {
		if v := h.Get(k); v != "" {
			t.Errorf("expected %s removed, still %q", k, v)
		}
	}
	if h.Get("X-Keep") != "kept" {
		t.Errorf("X-Keep wrongly dropped")
	}
}

func TestStripHopByHopEmptyConnection(t *testing.T) {
	h := http.Header{}
	h.Set("X-Real", "ok")
	stripHopByHop(h)
	if h.Get("X-Real") != "ok" {
		t.Fatal("non-hop-by-hop header lost")
	}
}

func TestCollectHeaders(t *testing.T) {
	h := http.Header{}
	h.Add("X-Multi", "a")
	h.Add("X-Multi", "b")
	h.Set("X-Single", "z")
	out := collectHeaders(h)

	if len(out) != 3 {
		t.Fatalf("expected 3, got %d (%v)", len(out), out)
	}
	count := map[string]int{}
	for _, kv := range out {
		count[kv[0]+"="+kv[1]]++
	}
	for _, want := range []string{"X-Multi=a", "X-Multi=b", "X-Single=z"} {
		if count[want] != 1 {
			t.Errorf("missing entry %q in %v", want, out)
		}
	}
}

func TestReadLimited(t *testing.T) {
	b, err := readLimited(nil, 16)
	if err != nil || b != nil {
		t.Fatalf("nil reader: got %v %v", b, err)
	}

	src := bytes.NewReader([]byte("0123456789ABCDEF"))
	b, err = readLimited(src, 4)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "0123" {
		t.Errorf("got %q", b)
	}

	src2 := bytes.NewReader([]byte("hi"))
	b, err = readLimited(src2, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "hi" {
		t.Errorf("got %q", b)
	}
}

func TestWriteStatus(t *testing.T) {
	p1, p2 := net.Pipe()
	defer p2.Close()
	go func() {
		defer p1.Close()
		writeStatus(p1, 502, "boom")
	}()
	r := bufio.NewReader(p2)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Errorf("status = %d, want 502", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "boom" {
		t.Errorf("body = %q", body)
	}

	if !resp.Close {
		t.Errorf("expected Close=true; headers=%v", resp.Header)
	}
}

func TestBridgeCountsBytes(t *testing.T) {
	pair := func() (net.Conn, net.Conn) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		type result struct {
			c   net.Conn
			err error
		}
		ch := make(chan result, 1)
		go func() {
			c, err := l.Accept()
			ch <- result{c, err}
		}()
		client, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		r := <-ch
		if r.err != nil {
			t.Fatal(r.err)
		}
		return client, r.c
	}
	clientA, serverA := pair()
	clientB, serverB := pair()
	defer clientA.Close()
	defer serverA.Close()
	defer clientB.Close()
	defer serverB.Close()

	go func() {
		_, _ = serverA.Write([]byte("hello"))
		_ = serverA.(*net.TCPConn).CloseWrite()
	}()

	go func() {
		buf := make([]byte, 16)
		_, _ = serverB.Read(buf)
		_, _ = serverB.Write([]byte("WORLD!"))
		_ = serverB.(*net.TCPConn).CloseWrite()
	}()
	in, out := bridge(clientA, clientB)
	if out != 5 {
		t.Errorf("out=%d, want 5", out)
	}
	if in != 6 {
		t.Errorf("in=%d, want 6", in)
	}
}

func TestProxyInterceptingRequiresCA(t *testing.T) {
	p := NewProxy(NewStore())
	if p.Intercepting() {
		t.Fatal("default should be off")
	}

	p.SetIntercept(true)
	if p.Intercepting() {
		t.Fatal("intercept must remain off when CA is nil")
	}
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	p.SetCA(ca)
	p.SetIntercept(true)
	if !p.Intercepting() {
		t.Fatal("intercept must turn on once CA is set")
	}

	p.SetCA(nil)
	if p.Intercepting() {
		t.Fatal("SetCA(nil) must force intercept off")
	}
	if p.CA() != nil {
		t.Fatal("CA() after SetCA(nil) must be nil")
	}
}

func TestProxyStartInvalidAddr(t *testing.T) {
	p := NewProxy(NewStore())

	if err := p.Start("invalid host:::not a port"); err == nil {
		t.Fatal("expected error from invalid Start addr")
	}
	if p.Running() {
		t.Fatal("Running should stay false after failed Start")
	}
}

func TestProxyStartDefaultAddrUsedWhenEmpty(t *testing.T) {
	p := NewProxy(NewStore())
	if err := p.Start(""); err != nil {
		t.Skipf("DefaultAddr %s unavailable: %v", DefaultAddr, err)
	}
	defer p.Stop()
	if !strings.HasPrefix(p.Addr(), "127.0.0.1") {
		t.Errorf("addr = %q", p.Addr())
	}
}

func TestProxyServeExitsOnAcceptError(t *testing.T) {
	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() { p.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop blocked > 2s after listener close")
	}
}

func TestProxyConnectDialFailure(t *testing.T) {
	store := NewStore()
	p := NewProxy(store)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closedAddr := l.Addr().String()
	_ = l.Close()

	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "CONNECT "+closedAddr+" HTTP/1.1\r\nHost: "+closedAddr+"\r\n\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatalf("dial-fail status = %d, want 502", resp.StatusCode)
	}

	deadline := time.Now().Add(time.Second)
	var f *Flow
	for time.Now().Before(deadline) {
		if store.Len() > 0 {
			f = store.At(0)
			if f != nil && f.StatusCode != 0 {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if f == nil || f.StatusCode != 502 {
		t.Fatalf("flow not recorded with 502: %+v", f)
	}
	if f.Error == "" {
		t.Errorf("expected Error on dial failure")
	}
}

func TestProxyMalformedConnectHost(t *testing.T) {
	store := NewStore()
	p := NewProxy(store)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	io.WriteString(c, "CONNECT  HTTP/1.1\r\nHost: \r\n\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return
	}
	resp.Body.Close()
	if resp.StatusCode < 400 {
		t.Fatalf("expected 4xx/5xx for malformed CONNECT, got %d", resp.StatusCode)
	}
}

func TestProxyHTTPUpstreamError(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := l.Addr().String()
	_ = l.Close()

	store := NewStore()
	p := NewProxy(store)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   3 * time.Second,
	}
	req, _ := http.NewRequest("GET", "http://"+deadAddr+"/", nil)
	resp, err := cl.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	deadline := time.Now().Add(time.Second)
	var f *Flow
	for time.Now().Before(deadline) {
		if store.Len() > 0 {
			f = store.At(0)
			if f != nil && f.StatusCode != 0 {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if f == nil || f.StatusCode != 502 || f.Error == "" {
		t.Fatalf("expected 502 flow with Error, got %+v", f)
	}
}

func TestProxyClearsCapturedBodyAtLimit(t *testing.T) {
	const respLen = maxCaptureBody + 1024
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := bytes.Repeat([]byte("x"), respLen)
		_, _ = w.Write(buf)
	}))
	defer upstream.Close()

	store := NewStore()
	p := NewProxy(store)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   10 * time.Second,
	}
	resp, err := cl.Get(upstream.URL + "/big")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(body) != respLen {
		t.Fatalf("wire body len = %d, want %d", len(body), respLen)
	}

	deadline := time.Now().Add(2 * time.Second)
	var f *Flow
	for time.Now().Before(deadline) {
		if store.Len() > 0 {
			f = store.At(0)
			if f != nil && f.StatusCode != 0 && f.RespSize > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if f == nil {
		t.Fatal("no flow recorded")
	}
	if int64(len(f.RespBody)) > maxCaptureBody {
		t.Errorf("captured body len = %d > cap %d", len(f.RespBody), maxCaptureBody)
	}
	if f.RespSize != int64(respLen) {
		t.Errorf("RespSize = %d, want %d", f.RespSize, respLen)
	}
}

func TestProxyInterceptUpstreamUnreachable(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore()
	p := NewProxy(store)
	p.SetCA(ca)
	p.SetIntercept(true)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	l, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := l.Addr().String()
	_ = l.Close()

	clientPool := x509.NewCertPool()
	clientPool.AddCert(ca.Cert)

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool, ServerName: "ignored"},
		},
		Timeout: 5 * time.Second,
	}
	resp, err := cl.Get("https://" + deadAddr + "/x")
	if err != nil {
		return
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d body=%q, want 502", resp.StatusCode, body)
	}

	if store.Len() == 0 {
		t.Fatal("no flow recorded")
	}
	flows := store.Snapshot()
	sawError := false
	for _, f := range flows {
		if f.Error != "" {
			sawError = true
			break
		}
	}
	if !sawError {
		t.Errorf("expected at least one flow with Error: %+v", flows)
	}
}

func TestReverseProxyHTTP(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Server", "up")
		_, _ = io.WriteString(w, "upstream-body:"+r.Host)
	}))
	defer upstream.Close()
	upAddr := strings.TrimPrefix(upstream.URL, "http://")

	store := NewStore()
	p := NewProxy(store)
	if ok := p.Targets.Add(&Target{Domain: "shop.example.com", Upstream: UpstreamManual, UpstreamAddr: upAddr}); !ok {
		t.Fatal("add target failed")
	}
	p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: "X-Frame-Options"})

	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = io.WriteString(c, "GET /page HTTP/1.1\r\nHost: shop.example.com\r\nConnection: close\r\n\r\n")

	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.HasPrefix(string(body), "upstream-body:") {
		t.Fatalf("unexpected body: %q", body)
	}
	if resp.Header.Get("X-Frame-Options") != "" {
		t.Fatalf("match&replace did not strip X-Frame-Options: %v", resp.Header)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && store.Len() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	flows := store.Snapshot()
	if len(flows) == 0 {
		t.Fatal("no flow captured")
	}
	f := flows[0]
	if f.Src != SrcReverse || f.TargetDomain != "shop.example.com" {
		t.Fatalf("flow not tagged reverse: src=%q target=%q", f.Src, f.TargetDomain)
	}
	tv := p.Targets.Snapshot()
	if len(tv) != 1 || tv[0].Status != StatusProxying || tv[0].Requests == 0 {
		t.Fatalf("target status not updated: %+v", tv)
	}
}

func TestProxyHTTPSIntercept(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Inner", "decrypted")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("inner:" + string(body)))
	}))
	defer upstream.Close()

	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}

	store := NewStore()
	p := NewProxy(store)
	p.SetCA(ca)
	p.SetIntercept(true)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	clientPool := x509.NewCertPool()
	clientPool.AddCert(ca.Cert)
	upstreamPool := x509.NewCertPool()
	upstreamPool.AddCert(upstream.Certificate())

	interceptDialRoots = upstreamPool
	defer func() { interceptDialRoots = nil }()

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 5 * time.Second,
	}

	resp, err := cl.Post(upstream.URL+"/x", "text/plain", strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "inner:hello" {
		t.Fatalf("body = %q", body)
	}
	if resp.Header.Get("X-Inner") != "decrypted" {
		t.Fatalf("X-Inner header missing: %v", resp.Header)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if store.Len() >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	flows := store.Snapshot()
	if len(flows) < 2 {
		t.Fatalf("expected ≥2 flows, got %d", len(flows))
	}

	var inner *Flow
	for _, f := range flows {
		if f.Kind == FlowHTTP && f.Method == "POST" {
			inner = f
			break
		}
	}
	if inner == nil {
		t.Fatalf("no intercepted HTTP flow: %+v", flows)
	}
	if inner.StatusCode != 200 {
		t.Fatalf("inner status = %d", inner.StatusCode)
	}
	if string(inner.ReqBody) != "hello" {
		t.Fatalf("captured req body = %q", inner.ReqBody)
	}
	if string(inner.RespBody) != "inner:hello" {
		t.Fatalf("captured resp body = %q", inner.RespBody)
	}
	gotInner := false
	for _, h := range inner.RespHeaders {
		if h[0] == "X-Inner" && h[1] == "decrypted" {
			gotInner = true
		}
	}
	if !gotInner {
		t.Fatalf("X-Inner not captured in resp headers: %v", inner.RespHeaders)
	}
}

func TestProxyHTTPCapture(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Test", "hello")
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("echo:" + string(body)))
	}))
	defer upstream.Close()

	store := NewStore()
	p := NewProxy(store)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer p.Stop()

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   5 * time.Second,
	}

	req, _ := http.NewRequest(http.MethodPost, upstream.URL+"/x", strings.NewReader("payload"))
	req.Header.Set("X-From", "rete")
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatalf("client do: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("status = %d, want 418", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "echo:payload" {
		t.Fatalf("body = %q", body)
	}
	if got := resp.Header.Get("X-Test"); got != "hello" {
		t.Fatalf("X-Test = %q", got)
	}

	deadline := time.Now().Add(time.Second)
	var flow *Flow
	for time.Now().Before(deadline) {
		if store.Len() > 0 {
			flow = store.At(0)
			if flow != nil && flow.StatusCode != 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if flow == nil {
		t.Fatalf("no flow captured")
	}
	if flow.Method != "POST" || flow.StatusCode != http.StatusTeapot {
		t.Fatalf("flow = %+v", flow)
	}
	if string(flow.ReqBody) != "payload" {
		t.Fatalf("captured req body = %q", flow.ReqBody)
	}
	if string(flow.RespBody) != "echo:payload" {
		t.Fatalf("captured resp body = %q", flow.RespBody)
	}
}

func TestProxyDirectHitNoLoop(t *testing.T) {
	store := NewStore()
	p := NewProxy(store)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer p.Stop()

	cl := &http.Client{Timeout: 5 * time.Second}
	resp, err := cl.Get("http://" + p.Addr() + "/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("status = %d, want 421", resp.StatusCode)
	}

	proxyURL, _ := url.Parse("http://" + p.Addr())
	cl2 := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   5 * time.Second,
	}
	resp2, err := cl2.Get("http://" + p.Addr() + "/anything")
	if err != nil {
		t.Fatalf("loop get: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("loop status = %d, want 421", resp2.StatusCode)
	}
}

func TestProxyConnectTunnelMarksEndedOnStop(t *testing.T) {
	upL, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upL.Close()
	go func() {
		for {
			c, err := upL.Accept()
			if err != nil {
				return
			}

			go func(c net.Conn) {
				_, _ = io.Copy(io.Discard, c)
				_ = c.Close()
			}(c)
		}
	}()

	store := NewStore()
	p := NewProxy(store)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}

	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "CONNECT "+upL.Addr().String()+" HTTP/1.1\r\nHost: "+upL.Addr().String()+"\r\nUser-Agent: test\r\nProxy-Connection: keep-alive\r\n\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("read CONNECT resp: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("CONNECT status = %d", resp.StatusCode)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		f := store.At(0)
		if f != nil && !f.Ended.IsZero() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	f := store.At(0)
	if f == nil {
		t.Fatal("flow not recorded")
	}
	if f.Ended.IsZero() {
		t.Fatalf("Ended must be stamped right after handshake; flow=%+v", f)
	}
	if f.TunnelClosed {
		t.Fatalf("tunnel must still be open at this point; flow=%+v", f)
	}

	stopDone := make(chan struct{})
	go func() { p.Stop(); close(stopDone) }()
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return within 2s — connection not force-closed")
	}
	f = store.At(0)
	if !f.TunnelClosed {
		t.Fatalf("tunnel should be marked closed after Stop: %+v", f)
	}
}

func TestConnectPreservesPipelinedBytes(t *testing.T) {
	upL, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upL.Close()
	early := make(chan string, 1)
	late := make(chan string, 1)
	go func() {
		c, err := upL.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 4)
		if _, err := io.ReadFull(c, buf); err != nil {
			early <- "read error: " + err.Error()
			return
		}
		early <- string(buf)
		_, _ = io.WriteString(c, "PONG")
		_ = c.(*net.TCPConn).CloseWrite()
		rest, _ := io.ReadAll(c)
		late <- string(rest)
	}()

	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	c, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	target := upL.Addr().String()
	if _, err := io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\nPING"); err != nil {
		t.Fatal(err)
	}
	const established = "HTTP/1.1 200 Connection Established\r\n\r\n"
	head := make([]byte, len(established))
	if _, err := io.ReadFull(c, head); err != nil || string(head) != established {
		t.Fatalf("CONNECT reply = %q, err = %v", head, err)
	}
	select {
	case got := <-early:
		if got != "PING" {
			t.Fatalf("upstream got %q, want the bytes sent together with CONNECT", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("bytes sent in the same write as CONNECT never reached the upstream")
	}
	reply, err := io.ReadAll(c)
	if err != nil || string(reply) != "PONG" {
		t.Fatalf("client read %q, err = %v; want PONG then EOF from the upstream half-close", reply, err)
	}
	if _, err := io.WriteString(c, "LATE"); err != nil {
		t.Fatal(err)
	}
	_ = c.(*net.TCPConn).CloseWrite()
	select {
	case got := <-late:
		if got != "LATE" {
			t.Fatalf("upstream got %q after its half-close, want LATE", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client bytes sent after the upstream half-close were lost")
	}
}

func TestProxyStartStop(t *testing.T) {
	p := NewProxy(NewStore())
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !p.Running() {
		t.Fatal("expected running")
	}
	if err := p.Start("127.0.0.1:0"); err == nil {
		t.Fatal("expected error on second start")
	}
	p.Stop()
	if p.Running() {
		t.Fatal("expected stopped")
	}
}

func serveWSEcho(c net.Conn) {
	defer func() { _ = c.Close() }()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	res, err := ws.Upgrade(c, br, req, ws.UpgradeOptions{})
	if err != nil {
		return
	}
	conn := res.Conn
	for {
		op, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if op == ws.OpClose {
			_ = conn.WriteClose(ws.CloseNormal, "bye")
			return
		}
		if err := conn.WriteMessage(op, payload); err != nil {
			return
		}
	}
}

func TestInterceptWebSocket_EndToEnd(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	upstreamCert, err := ca.LeafFor("127.0.0.1")
	if err != nil {
		t.Fatalf("LeafFor: %v", err)
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{*upstreamCert}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serveWSEcho(c)
		}
	}()
	host, port, _ := net.SplitHostPort(l.Addr().String())

	store := NewStore()
	p := NewProxy(store)
	p.SetCA(ca)
	p.SetIntercept(true)
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer p.Stop()

	caPool := x509.NewCertPool()
	caPool.AddCert(ca.Cert)
	interceptDialRoots = caPool
	defer func() { interceptDialRoots = nil }()

	proxyConn, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer func() { _ = proxyConn.Close() }()

	target := net.JoinHostPort(host, port)
	if _, err := proxyConn.Write([]byte("CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n")); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	pbr := bufio.NewReader(proxyConn)
	connectResp, err := http.ReadResponse(pbr, nil)
	if err != nil {
		t.Fatalf("read CONNECT response: %v", err)
	}
	if connectResp.StatusCode != 200 {
		t.Fatalf("CONNECT status = %d", connectResp.StatusCode)
	}

	tlsConn := tls.Client(proxyConn, &tls.Config{ServerName: host, RootCAs: caPool})
	if err := tlsConn.HandshakeContext(context.Background()); err != nil {
		t.Fatalf("tls handshake through proxy: %v", err)
	}

	handshake := "GET /socket HTTP/1.1\r\n" +
		"Host: " + target + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := tlsConn.Write([]byte(handshake)); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	tbr := bufio.NewReader(tlsConn)
	upgradeResp, err := http.ReadResponse(tbr, nil)
	if err != nil {
		t.Fatalf("read handshake response: %v", err)
	}
	if upgradeResp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade status = %d, want 101", upgradeResp.StatusCode)
	}

	if _, err := tlsConn.Write(mkWSFrame(0x1, []byte("hello-mitm"), true)); err != nil {
		t.Fatalf("write text frame: %v", err)
	}
	op, _, payload, err := readTestWSFrame(tbr)
	if err != nil {
		t.Fatalf("read echo frame: %v", err)
	}
	if op != 0x1 || string(payload) != "hello-mitm" {
		t.Fatalf("echo mismatch: op=%x payload=%q", op, payload)
	}

	if _, err := tlsConn.Write(mkWSFrame(0x2, []byte{9, 8, 7}, true)); err != nil {
		t.Fatalf("write binary frame: %v", err)
	}
	if op, _, _, err := readTestWSFrame(tbr); err != nil || op != 0x2 {
		t.Fatalf("binary echo: op=%x err=%v", op, err)
	}

	if _, err := tlsConn.Write(mkWSFrame(0x8, []byte{0x03, 0xe8}, true)); err != nil {
		t.Fatalf("write close: %v", err)
	}
	_ = tlsConn.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if p.WS.Len() >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	msgs := p.WS.Snapshot()
	if len(msgs) < 2 {
		t.Fatalf("expected captured WS frames, got %d", len(msgs))
	}

	var sawText, sawToServer, sawFromServer bool
	for _, m := range msgs {
		if m.Opcode == 0x1 && string(m.Payload) == "hello-mitm" {
			sawText = true
		}
		if m.ToServer {
			sawToServer = true
		} else {
			sawFromServer = true
		}
		if m.URL == "" || !strings.HasPrefix(m.URL, "wss://") {
			t.Errorf("captured frame has a bad URL: %q", m.URL)
		}
	}
	if !sawText {
		t.Errorf("the intercepted text frame was not captured: %+v", msgs)
	}
	if !sawToServer || !sawFromServer {
		t.Errorf("expected both directions captured: toServer=%v fromServer=%v", sawToServer, sawFromServer)
	}

	deadline = time.Now().Add(2 * time.Second)
	var wsFlow *Flow
	for time.Now().Before(deadline) {
		for _, f := range store.Snapshot() {
			if f.WebSocket {
				wsFlow = f
			}
		}
		if wsFlow != nil && wsFlow.TunnelClosed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if wsFlow == nil {
		t.Fatalf("no WebSocket flow recorded")
	}
	if wsFlow.StatusCode != http.StatusSwitchingProtocols {
		t.Errorf("ws flow status = %d, want 101", wsFlow.StatusCode)
	}
	if wsFlow.Method != "WS" {
		t.Errorf("ws flow method = %q, want WS", wsFlow.Method)
	}
}

func TestB4_DisabledExportDoesNotReact(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrames(2)
	if rig.s.Proxy.CA() != nil {
		t.Skip("a CA is present")
	}
	l := mustLabel(t, rig.labels(), "Export PEM")
	rig.sidebarClick300(float32(l.bounds.Min.X+l.bounds.Dx()/2), float32(l.bounds.Min.Y+5))
	if rig.s.CABanner != "" {
		t.Errorf("the greyed-out Export PEM button reacted to a click: %q", rig.s.CABanner)
	}
}

func TestB19_BindAddressLooksReadOnlyWhileRunning(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.s.BindAddr.SetText("127.0.0.1:0")
	rig.frames(2)
	if err := rig.s.Proxy.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), rig.s.Proxy.Addr()); !ok {
		t.Error("while the proxy runs the Bind field is still drawn as an editable field instead of the address it listens on")
	}
}
