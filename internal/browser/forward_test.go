package browser

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// clientVia returns an HTTP client that uses the forwarder the way a browser
// does: plain requests are sent to it in absolute form, TLS goes through
// CONNECT.
func clientVia(t *testing.T, f *Forwarder) *http.Client {
	t.Helper()
	u, _ := url.Parse("http://" + f.Addr())
	tr := &http.Transport{
		Proxy:           http.ProxyURL(u),
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

func get(t *testing.T, c *http.Client, target string) (int, string) {
	t.Helper()
	resp, err := c.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func originServers(t *testing.T) (plain, secure *httptest.Server) {
	t.Helper()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Proxy-Connection") != "" {
			http.Error(w, "proxy headers leaked to the origin", http.StatusTeapot)
			return
		}
		_, _ = io.WriteString(w, "origin "+r.URL.Path)
	})
	plain = httptest.NewServer(h)
	secure = httptest.NewTLSServer(h)
	t.Cleanup(plain.Close)
	t.Cleanup(secure.Close)
	return plain, secure
}

func splitPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(port)
	return host, n
}

// httpUpstream is an authenticating HTTP proxy.
type httpUpstream struct {
	ln       net.Listener
	user     string
	pass     string
	tlsPort  string
	tunnels  atomic.Int64
	requests atomic.Int64
}

func newHTTPUpstream(t *testing.T, user, pass string) *httpUpstream {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := &httpUpstream{ln: ln, user: user, pass: pass}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go u.handle(c)
		}
	}()
	return u
}

func (u *httpUpstream) proxy(t *testing.T) Proxy {
	host, port := splitPort(t, u.ln.Addr().String())
	return Proxy{Enabled: true, Scheme: ProxyHTTP, Host: host, Port: port, User: u.user, Pass: u.pass}
}

func (u *httpUpstream) handle(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(u.user+":"+u.pass))
	if u.user != "" && req.Header.Get("Proxy-Authorization") != want {
		_, _ = io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
		return
	}
	if req.Method != http.MethodConnect {
		// A proxy request in absolute form: relay it to the origin.
		u.requests.Add(1)
		req.RequestURI = ""
		req.Header.Del("Proxy-Authorization")
		req.Header.Del("Proxy-Connection")
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
			return
		}
		resp.Close = true
		_ = resp.Write(c)
		_ = resp.Body.Close()
		return
	}
	// Like many real proxies, tunnels are only allowed to TLS ports.
	if _, port, _ := net.SplitHostPort(req.Host); u.tlsPort != "" && port != u.tlsPort {
		_, _ = io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
		return
	}
	remote, err := net.Dial("tcp", req.Host)
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	defer remote.Close()
	u.tunnels.Add(1)
	_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
	go func() { _, _ = io.Copy(remote, br) }()
	_, _ = io.Copy(c, remote)
}

// socksUpstream is a SOCKS5 proxy with username/password authentication.
type socksUpstream struct {
	ln      net.Listener
	user    string
	pass    string
	mu      sync.Mutex
	targets []string
}

func newSocksUpstream(t *testing.T, user, pass string) *socksUpstream {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &socksUpstream{ln: ln, user: user, pass: pass}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(c)
		}
	}()
	return s
}

func (s *socksUpstream) proxy(t *testing.T) Proxy {
	host, port := splitPort(t, s.ln.Addr().String())
	return Proxy{Enabled: true, Scheme: ProxySOCKS5, Host: host, Port: port, User: s.user, Pass: s.pass}
}

func (s *socksUpstream) handle(c net.Conn) {
	defer c.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	if s.user != "" {
		if !strings.Contains(string(methods), "\x02") {
			_, _ = c.Write([]byte{5, 0xff})
			return
		}
		_, _ = c.Write([]byte{5, 2})
		if _, err := io.ReadFull(c, head); err != nil {
			return
		}
		user := make([]byte, head[1])
		_, _ = io.ReadFull(c, user)
		n := make([]byte, 1)
		_, _ = io.ReadFull(c, n)
		pass := make([]byte, n[0])
		_, _ = io.ReadFull(c, pass)
		if string(user) != s.user || string(pass) != s.pass {
			_, _ = c.Write([]byte{1, 1})
			return
		}
		_, _ = c.Write([]byte{1, 0})
	} else {
		_, _ = c.Write([]byte{5, 0})
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[1] != 1 {
		return
	}
	var host string
	switch req[3] {
	case 1:
		ip := make([]byte, 4)
		_, _ = io.ReadFull(c, ip)
		host = net.IP(ip).String()
	case 3:
		n := make([]byte, 1)
		_, _ = io.ReadFull(c, n)
		name := make([]byte, n[0])
		_, _ = io.ReadFull(c, name)
		host = string(name)
	case 4:
		ip := make([]byte, 16)
		_, _ = io.ReadFull(c, ip)
		host = net.IP(ip).String()
	}
	port := make([]byte, 2)
	_, _ = io.ReadFull(c, port)
	target := net.JoinHostPort(host, strconv.Itoa(int(port[0])<<8|int(port[1])))
	s.mu.Lock()
	s.targets = append(s.targets, target)
	s.mu.Unlock()
	remote, err := net.Dial("tcp", target)
	if err != nil {
		_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()
	_, _ = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
	go func() { _, _ = io.Copy(remote, c) }()
	_, _ = io.Copy(c, remote)
}

func (s *socksUpstream) seen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.targets)
}

func TestForwarderDirect(t *testing.T) {
	plain, secure := originServers(t)
	f, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Port() == 0 || !strings.HasPrefix(f.Addr(), "127.0.0.1:") {
		t.Fatalf("forwarder listens on %s: it must stay on loopback", f.Addr())
	}
	c := clientVia(t, f)
	if code, body := get(t, c, plain.URL+"/plain"); code != 200 || body != "origin /plain" {
		t.Errorf("plain = %d %q", code, body)
	}
	// A second request reuses the client connection.
	if code, body := get(t, c, plain.URL+"/again"); code != 200 || body != "origin /again" {
		t.Errorf("keep-alive = %d %q", code, body)
	}
	if code, body := get(t, c, secure.URL+"/tls"); code != 200 || body != "origin /tls" {
		t.Errorf("tls = %d %q", code, body)
	}
}

func TestForwarderThroughAuthenticatingHTTPProxy(t *testing.T) {
	plain, secure := originServers(t)
	up := newHTTPUpstream(t, "eva", "s3cret")
	_, up.tlsPort, _ = net.SplitHostPort(strings.TrimPrefix(secure.URL, "https://"))
	f, err := StartForwarder(up.proxy(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := clientVia(t, f)
	if code, body := get(t, c, secure.URL+"/tls"); code != 200 || body != "origin /tls" {
		t.Errorf("tls = %d %q", code, body)
	}
	if code, body := get(t, c, plain.URL+"/plain"); code != 200 || body != "origin /plain" {
		t.Errorf("plain = %d %q", code, body)
	}
	if up.tunnels.Load() != 1 {
		t.Errorf("upstream opened %d tunnels, want 1 for the TLS request", up.tunnels.Load())
	}
	if up.requests.Load() != 1 {
		t.Errorf("upstream relayed %d plain requests, want 1: plain HTTP must go as a proxy request, not through a tunnel to port 80", up.requests.Load())
	}
}

func TestForwarderReportsRejectedCredentials(t *testing.T) {
	_, secure := originServers(t)
	up := newHTTPUpstream(t, "eva", "s3cret")
	bad := up.proxy(t)
	bad.Pass = "wrong"
	f, err := StartForwarder(bad)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := clientVia(t, f).Get(secure.URL); err == nil || !strings.Contains(err.Error(), "Bad Gateway") {
		t.Fatalf("err = %v, want a 502 from the forwarder", err)
	}
	if _, err := CheckProxy(context.Background(), bad, strings.TrimPrefix(secure.URL, "https://")); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("CheckProxy = %v, want a credentials error", err)
	}
	if _, err := CheckProxy(context.Background(), up.proxy(t), strings.TrimPrefix(secure.URL, "https://")); err != nil {
		t.Fatalf("CheckProxy with the right password = %v", err)
	}
	if _, err := CheckProxy(context.Background(), Proxy{}, ""); err == nil {
		t.Fatalf("CheckProxy accepted an unconfigured proxy")
	}
}

func TestForwarderThroughSOCKS5(t *testing.T) {
	plain, secure := originServers(t)
	up := newSocksUpstream(t, "eva", "s3cret")
	f, err := StartForwarder(up.proxy(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := clientVia(t, f)
	if code, body := get(t, c, secure.URL+"/tls"); code != 200 || body != "origin /tls" {
		t.Errorf("tls = %d %q", code, body)
	}
	if code, body := get(t, c, plain.URL+"/plain"); code != 200 || body != "origin /plain" {
		t.Errorf("plain = %d %q", code, body)
	}
	if up.seen() != 2 {
		t.Errorf("socks upstream saw %d connections, want 2", up.seen())
	}

	wrong := up.proxy(t)
	wrong.Pass = "nope"
	if _, err := CheckProxy(context.Background(), wrong, strings.TrimPrefix(plain.URL, "http://")); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("CheckProxy = %v, want a credentials error", err)
	}
}

func TestForwarderSocksPassesHostNamesToTheProxy(t *testing.T) {
	up := newSocksUpstream(t, "", "")
	c, err := dialVia(context.Background(), up.proxy(t), "name.invalid:443")
	if err == nil {
		_ = c.Close()
		t.Fatal("dialing an unresolvable name succeeded")
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if len(up.targets) != 1 || up.targets[0] != "name.invalid:443" {
		t.Fatalf("proxy was asked for %v: the name must be resolved by the proxy, not locally", up.targets)
	}
}

func TestForwarderSwitchesUpstreamWhileRunning(t *testing.T) {
	_, secure := originServers(t)
	first := newHTTPUpstream(t, "", "")
	second := newSocksUpstream(t, "", "")
	f, err := StartForwarder(first.proxy(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := clientVia(t, f)
	get(t, c, secure.URL+"/1")
	if first.tunnels.Load() != 1 || second.seen() != 0 {
		t.Fatalf("first=%d second=%d before the switch", first.tunnels.Load(), second.seen())
	}
	f.SetUpstream(second.proxy(t))
	if f.Upstream().Scheme != ProxySOCKS5 {
		t.Fatalf("upstream = %+v", f.Upstream())
	}
	// The tunnel through the old proxy was dropped: the next request has to
	// go through the new one even though the client would have reused it.
	if code, _ := get(t, c, secure.URL+"/2"); code != 200 {
		t.Fatalf("request after the switch = %d", code)
	}
	if first.tunnels.Load() != 1 || second.seen() != 1 {
		t.Fatalf("first=%d second=%d after the switch", first.tunnels.Load(), second.seen())
	}
	f.SetUpstream(Proxy{})
	get(t, c, secure.URL+"/3")
	if first.tunnels.Load() != 1 || second.seen() != 1 {
		t.Fatalf("a direct request went through a proxy: first=%d second=%d", first.tunnels.Load(), second.seen())
	}
}

func TestForwarderCloseDropsConnections(t *testing.T) {
	_, secure := originServers(t)
	f, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", f.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	target := strings.TrimPrefix(secure.URL, "https://")
	_, _ = io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("CONNECT = %v, %v", resp, err)
	}
	f.Close()
	f.Close()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := br.ReadByte(); err == nil {
		t.Fatal("tunnel still open after Close")
	}
	if _, err := net.DialTimeout("tcp", f.Addr(), time.Second); err == nil {
		t.Fatal("forwarder still accepts connections after Close")
	}
	f.SetUpstream(Proxy{Enabled: true, Host: "h", Port: 1})
}

func TestForwarderUnreachableUpstream(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, port := splitPort(t, ln.Addr().String())
	_ = ln.Close()
	f, err := StartForwarder(Proxy{Enabled: true, Scheme: ProxyHTTP, Host: host, Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	resp, err := clientVia(t, f).Get("http://example.invalid/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "upstream proxy error") {
		t.Fatalf("response = %d %q", resp.StatusCode, body)
	}
}
