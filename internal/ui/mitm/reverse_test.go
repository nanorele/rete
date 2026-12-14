package mitm

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func init() {
	lookupHostFn = func(context.Context, string) ([]string, error) {
		return nil, errors.New("the system resolver is replaced in tests")
	}
}

func fakeSystemResolver(t *testing.T, answers ...string) *atomic.Int32 {
	t.Helper()
	calls := &atomic.Int32{}
	prev := lookupHostFn
	lookupHostFn = func(context.Context, string) ([]string, error) {
		calls.Add(1)
		if len(answers) == 0 {
			return nil, errors.New("no such host")
		}
		return answers, nil
	}
	t.Cleanup(func() { lookupHostFn = prev })
	return calls
}

func TestResolveUpstream_Manual(t *testing.T) {
	p := NewProxy(NewStore())

	if _, err := p.resolveUpstream(&Target{Upstream: UpstreamManual}, "h.example.com", "80"); err == nil {
		t.Fatal("empty manual address must be an error")
	}

	addr, err := p.resolveUpstream(&Target{Upstream: UpstreamManual, UpstreamAddr: "10.0.0.5"}, "h.example.com", "8443")
	if err != nil || addr != "10.0.0.5:8443" {
		t.Fatalf("bare manual addr should gain the request port: %q %v", addr, err)
	}

	addr, err = p.resolveUpstream(&Target{Upstream: UpstreamManual, UpstreamAddr: "10.0.0.5:9000"}, "h.example.com", "80")
	if err != nil || addr != "10.0.0.5:9000" {
		t.Fatalf("manual host:port should pass through: %q %v", addr, err)
	}
}

func TestResolveUpstream_AutoWithIPHost(t *testing.T) {
	p := NewProxy(NewStore())
	addr, err := p.resolveUpstream(&Target{Upstream: UpstreamAuto}, "198.51.100.9", "443")
	if err != nil || addr != "198.51.100.9:443" {
		t.Fatalf("auto+IP must skip DoH: %q %v", addr, err)
	}
}

func TestResolveUpstream_AutoResolveFailure(t *testing.T) {
	p := NewProxy(NewStore())
	_, err := p.resolveUpstream(&Target{Upstream: UpstreamAuto}, "bad\x7fhost", "443")
	if err == nil {
		t.Fatal("auto resolve failure must be reported")
	}
	if !strings.Contains(err.Error(), "DoH resolve failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestReverseTargetRespectsDoHFlag(t *testing.T) {
	dohHits, _ := fakeDoH(t, "198.51.100.7")
	p := NewProxy(NewStore())
	target := func(doh bool) *Target {
		return &Target{Domain: "app.example.com", Upstream: UpstreamAuto, DoH: doh}
	}

	sys := fakeSystemResolver(t, "203.0.113.5")
	addr, err := p.resolveUpstream(target(false), "app.example.com", "80")
	if err != nil || addr != "203.0.113.5:80" {
		t.Fatalf("with DoH off the system resolver must be used: %q %v", addr, err)
	}
	if dohHits.Load() != 0 {
		t.Fatalf("DoH was queried %d time(s) although the target has it switched off", dohHits.Load())
	}

	before := sys.Load()
	addr, err = p.resolveUpstream(target(true), "app.example.com", "80")
	if err != nil || addr != "198.51.100.7:80" {
		t.Fatalf("with DoH on the DoH answer must be used: %q %v", addr, err)
	}
	if sys.Load() != before {
		t.Error("the system resolver must not be asked when DoH is on")
	}

	fakeSystemResolver(t, "127.0.0.1", "::1")
	addr, err = p.resolveUpstream(target(false), "app.example.com", "80")
	if err != nil || addr != "198.51.100.7:80" {
		t.Fatalf("a system answer that points back at this machine must not be dialled: %q %v", addr, err)
	}

	fakeSystemResolver(t, "127.0.0.1", "203.0.113.9")
	addr, err = p.resolveUpstream(target(false), "app.example.com", "80")
	if err != nil || addr != "203.0.113.9:80" {
		t.Fatalf("the first non-local system answer must be used: %q %v", addr, err)
	}
}

func TestReverseResolveFailsWhenNoResolverAnswers(t *testing.T) {
	fakeDoH(t, "")
	fakeSystemResolver(t)
	p := NewProxy(NewStore())
	_, err := p.resolveUpstream(&Target{Domain: "app.example.com", Upstream: UpstreamAuto}, "app.example.com", "80")
	if err == nil || !strings.Contains(err.Error(), "resolve failed") {
		t.Fatalf("an unresolvable upstream must be an error, got %v", err)
	}
}

func reverseTLSRig(t *testing.T, mode string, handler http.Handler) (*Proxy, *httptest.Server, *CA) {
	t.Helper()
	upstream := httptest.NewTLSServer(handler)
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(NewStore())
	p.SetCA(ca)
	upAddr := strings.TrimPrefix(upstream.URL, "https://")
	if !p.Targets.Add(&Target{Domain: "example.com", Upstream: UpstreamManual, UpstreamAddr: upAddr, TLS: mode}) {
		t.Fatal("add target failed")
	}
	upstreamPool := x509.NewCertPool()
	upstreamPool.AddCert(upstream.Certificate())
	interceptDialRoots = upstreamPool
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.Stop()
		upstream.CloseClientConnections()
		upstream.Close()
		interceptDialRoots = nil
	})
	return p, upstream, ca
}

func reverseTLSClient(p *Proxy, roots *x509.CertPool, peer *atomic.Pointer[x509.Certificate]) *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialTLSContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				var d net.Dialer
				raw, err := d.DialContext(ctx, network, p.Addr())
				if err != nil {
					return nil, err
				}
				conn := tls.Client(raw, &tls.Config{ServerName: "example.com", RootCAs: roots})
				if err := conn.HandshakeContext(ctx); err != nil {
					_ = raw.Close()
					return nil, err
				}
				if peer != nil {
					peer.Store(conn.ConnectionState().PeerCertificates[0])
				}
				return conn, nil
			},
		},
	}
}

func TestReverseHTTPSDecrypt(t *testing.T) {
	var upstreamConns atomic.Int32
	p, upstream, ca := reverseTLSRig(t, TLSDecrypt, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Upstream-Host", r.Host)
		_, _ = io.WriteString(w, "secure:"+r.URL.Path+":"+string(body))
	}))
	upstream.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			upstreamConns.Add(1)
		}
	}
	clientPool := x509.NewCertPool()
	clientPool.AddCert(ca.Cert)
	var peer atomic.Pointer[x509.Certificate]
	cl := reverseTLSClient(p, clientPool, &peer)
	defer cl.CloseIdleConnections()

	for i, path := range []string{"/one", "/two"} {
		resp, err := cl.Post("https://example.com"+path, "text/plain", strings.NewReader("ping"))
		if err != nil {
			t.Fatalf("request %d through the reverse TLS listener failed: %v", i, err)
		}
		got, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(got) != "secure:"+path+":ping" || resp.Header.Get("X-Upstream-Host") != "example.com" {
			t.Fatalf("request %d: body %q, upstream host %q", i, got, resp.Header.Get("X-Upstream-Host"))
		}
	}
	if cert := peer.Load(); cert == nil || cert.Issuer.CommonName != caCommonName {
		t.Fatalf("in decrypt mode the client must be served a leaf from the proxy CA, got %+v", cert)
	}
	if n := upstreamConns.Load(); n != 1 {
		t.Errorf("both requests of one client connection must share an upstream connection, got %d", n)
	}

	deadline := time.Now().Add(3 * time.Second)
	var flows []*Flow
	for time.Now().Before(deadline) {
		flows = flows[:0]
		for _, f := range p.Store.Snapshot() {
			if f.Kind == FlowHTTP && !f.Ended.IsZero() {
				flows = append(flows, f)
			}
		}
		if len(flows) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(flows) != 2 {
		t.Fatalf("want two decrypted flows, got %d", len(flows))
	}
	f := flows[0]
	if f.Src != SrcReverse || f.Scheme != "https" || f.TargetDomain != "example.com" || f.URL != "https://example.com/one" {
		t.Errorf("flow not recorded as reverse https: %+v", f)
	}
	if string(f.ReqBody) != "ping" || string(f.RespBody) != "secure:/one:ping" || f.StatusCode != 200 {
		t.Errorf("decrypted exchange not captured: req %q resp %q status %d", f.ReqBody, f.RespBody, f.StatusCode)
	}
	if tv := p.Targets.Snapshot(); tv[0].Status != StatusProxying || tv[0].Requests != 2 {
		t.Errorf("target status not updated: %+v", tv[0])
	}
}

func TestReverseHTTPSTunnel(t *testing.T) {
	p, upstream, _ := reverseTLSRig(t, TLSTunnel, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "end-to-end:"+r.URL.Path)
	}))
	upstreamPool := x509.NewCertPool()
	upstreamPool.AddCert(upstream.Certificate())
	var peer atomic.Pointer[x509.Certificate]
	cl := reverseTLSClient(p, upstreamPool, &peer)

	resp, err := cl.Get("https://example.com/raw")
	if err != nil {
		t.Fatalf("request through the reverse TLS tunnel failed: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(got) != "end-to-end:/raw" {
		t.Fatalf("body = %q", got)
	}
	if cert := peer.Load(); cert == nil || !cert.Equal(upstream.Certificate()) {
		t.Fatal("in tunnel mode the client must see the upstream certificate, not one minted by the proxy")
	}
	cl.CloseIdleConnections()

	deadline := time.Now().Add(3 * time.Second)
	var tunnel *Flow
	for time.Now().Before(deadline) {
		for _, f := range p.Store.Snapshot() {
			if f.Kind == FlowTunnel && f.TunnelClosed {
				tunnel = f
			}
		}
		if tunnel != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if tunnel == nil {
		t.Fatalf("no closed tunnel flow among %d flows", p.Store.Len())
	}
	if tunnel.Src != SrcReverse || tunnel.Host != "example.com" || tunnel.BytesIn == 0 || tunnel.BytesOut == 0 {
		t.Errorf("tunnel flow = %+v", tunnel)
	}
	for _, f := range p.Store.Snapshot() {
		if f.Kind == FlowHTTP {
			t.Errorf("a tunnelled exchange must not be decrypted: %+v", f)
		}
	}
}

func TestReverseHTTPSWithoutCAFallsBackToTunnel(t *testing.T) {
	p, upstream, _ := reverseTLSRig(t, TLSDecrypt, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "untouched")
	}))
	p.SetCA(nil)
	upstreamPool := x509.NewCertPool()
	upstreamPool.AddCert(upstream.Certificate())
	cl := reverseTLSClient(p, upstreamPool, nil)
	defer cl.CloseIdleConnections()
	resp, err := cl.Get("https://example.com/")
	if err != nil {
		t.Fatalf("without a CA the connection must still be relayed: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(got) != "untouched" {
		t.Fatalf("body = %q", got)
	}
}

func TestReverseTLSUnknownServerNameIsRefused(t *testing.T) {
	p, _, ca := reverseTLSRig(t, TLSDecrypt, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	raw, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
	conn := tls.Client(raw, &tls.Config{ServerName: "other.example.net", RootCAs: pool})
	if err := conn.Handshake(); err == nil {
		t.Fatal("a TLS connection for a name that is not a target must not be answered")
	}
	if n := p.Store.Len(); n != 0 {
		t.Errorf("no flow expected for a refused connection, got %d", n)
	}
}

func TestReverseHTTPSWebSocketIsRelayedAndLogged(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.LeafFor("example.com")
	if err != nil {
		t.Fatal(err)
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{*leaf}})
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
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				if _, err := http.ReadRequest(br); err != nil {
					return
				}
				_, _ = io.WriteString(c, wsSwitching)
				for {
					op, _, payload, err := readTestWSFrame(br)
					if err != nil {
						return
					}
					if _, err := c.Write(mkWSFrame(op, payload, false)); err != nil || op == 0x8 {
						return
					}
				}
			}()
		}
	}()

	p := NewProxy(NewStore())
	p.SetCA(ca)
	if !p.Targets.Add(&Target{Domain: "example.com", Upstream: UpstreamManual, UpstreamAddr: l.Addr().String()}) {
		t.Fatal("add target failed")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	interceptDialRoots = pool
	defer func() { interceptDialRoots = nil }()
	if err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()

	raw, err := net.Dial("tcp", p.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(15 * time.Second))
	conn := tls.Client(raw, &tls.Config{ServerName: "example.com", RootCAs: pool})
	if err := conn.Handshake(); err != nil {
		t.Fatalf("reverse TLS handshake: %v", err)
	}
	_, _ = io.WriteString(conn, "GET /live HTTP/1.1\r\nHost: example.com\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade through the reverse listener failed: %v %v", resp, err)
	}
	_, _ = conn.Write(mkWSFrame(0x1, []byte("hi"), true))
	if op, _, payload, err := readTestWSFrame(br); err != nil || op != 0x1 || string(payload) != "hi" {
		t.Fatalf("echo = %#x %q, err %v", op, payload, err)
	}
	_, _ = conn.Write(mkWSFrame(0x8, []byte{0x03, 0xe8}, true))
	if op, _, _, err := readTestWSFrame(br); err != nil || op != 0x8 {
		t.Fatalf("close reply = %#x, err %v", op, err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for p.WS.Len() < 4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := p.WS.Len(); n != 4 {
		t.Fatalf("want 4 logged frames (text and close in both directions), got %d", n)
	}
	var flow *Flow
	for _, f := range p.Store.Snapshot() {
		if f.WebSocket {
			flow = f
		}
	}
	if flow == nil || flow.Src != SrcReverse || flow.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("reverse WebSocket flow = %+v", flow)
	}
}
