package forward

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/pkg/forward/forwardtest"
)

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

func upstreamProxy(u *forwardtest.HTTPUpstream) Proxy {
	return Proxy{Enabled: true, Scheme: SchemeHTTP, Host: u.Host(), Port: u.Port(), User: u.User, Pass: u.Pass}
}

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
	return Proxy{Enabled: true, Scheme: SchemeSOCKS5, Host: host, Port: port, User: s.user, Pass: s.pass}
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
	f, err := Start(Proxy{})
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
	if code, body := get(t, c, plain.URL+"/again"); code != 200 || body != "origin /again" {
		t.Errorf("keep-alive = %d %q", code, body)
	}
	if code, body := get(t, c, secure.URL+"/tls"); code != 200 || body != "origin /tls" {
		t.Errorf("tls = %d %q", code, body)
	}
}

func TestForwarderThroughAuthenticatingHTTPProxy(t *testing.T) {
	plain, secure := originServers(t)
	up := forwardtest.NewHTTPUpstream(t, "user", "s3cret")
	_, up.TLSPort, _ = net.SplitHostPort(strings.TrimPrefix(secure.URL, "https://"))
	f, err := Start(upstreamProxy(up))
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
	if up.Tunnels.Load() != 1 {
		t.Errorf("upstream opened %d tunnels, want 1 for the TLS request", up.Tunnels.Load())
	}
	if up.Requests.Load() != 1 {
		t.Errorf("upstream relayed %d plain requests, want 1: plain HTTP must go as a proxy request, not through a tunnel to port 80", up.Requests.Load())
	}
}

func TestForwarderReportsRejectedCredentials(t *testing.T) {
	_, secure := originServers(t)
	up := forwardtest.NewHTTPUpstream(t, "user", "s3cret")
	bad := upstreamProxy(up)
	bad.Pass = "wrong"
	f, err := Start(bad)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := clientVia(t, f).Get(secure.URL); err == nil || !strings.Contains(err.Error(), "Bad Gateway") {
		t.Fatalf("err = %v, want a 502 from the forwarder", err)
	}
	if _, err := Check(context.Background(), bad, strings.TrimPrefix(secure.URL, "https://")); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("CheckProxy = %v, want a credentials error", err)
	}
	if _, err := Check(context.Background(), upstreamProxy(up), strings.TrimPrefix(secure.URL, "https://")); err != nil {
		t.Fatalf("CheckProxy with the right password = %v", err)
	}
	if _, err := Check(context.Background(), Proxy{}, ""); err == nil {
		t.Fatalf("CheckProxy accepted an unconfigured proxy")
	}
}

func TestForwarderThroughSOCKS5(t *testing.T) {
	plain, secure := originServers(t)
	up := newSocksUpstream(t, "user", "s3cret")
	f, err := Start(up.proxy(t))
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
	if _, err := Check(context.Background(), wrong, strings.TrimPrefix(plain.URL, "http://")); err == nil || !strings.Contains(err.Error(), "credentials") {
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
	first := forwardtest.NewHTTPUpstream(t, "", "")
	second := newSocksUpstream(t, "", "")
	f, err := Start(upstreamProxy(first))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := clientVia(t, f)
	get(t, c, secure.URL+"/1")
	if first.Tunnels.Load() != 1 || second.seen() != 0 {
		t.Fatalf("first=%d second=%d before the switch", first.Tunnels.Load(), second.seen())
	}
	f.SetUpstream(second.proxy(t))
	if f.Upstream().Scheme != SchemeSOCKS5 {
		t.Fatalf("upstream = %+v", f.Upstream())
	}
	if code, _ := get(t, c, secure.URL+"/2"); code != 200 {
		t.Fatalf("request after the switch = %d", code)
	}
	if first.Tunnels.Load() != 1 || second.seen() != 1 {
		t.Fatalf("first=%d second=%d after the switch", first.Tunnels.Load(), second.seen())
	}
	f.SetUpstream(Proxy{})
	get(t, c, secure.URL+"/3")
	if first.Tunnels.Load() != 1 || second.seen() != 1 {
		t.Fatalf("a direct request went through a proxy: first=%d second=%d", first.Tunnels.Load(), second.seen())
	}
}

func TestForwarderCloseDropsConnections(t *testing.T) {
	_, secure := originServers(t)
	f, err := Start(Proxy{})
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
	f, err := Start(Proxy{Enabled: true, Scheme: SchemeHTTP, Host: host, Port: port})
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

func TestForwarderRefusesARequestAddressedToItself(t *testing.T) {
	f, err := Start(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	_, port, _ := net.SplitHostPort(f.Addr())
	for _, target := range []string{"/", "http://" + f.Addr() + "/", "http://localhost:" + port + "/x"} {
		c, err := net.Dial("tcp", f.Addr())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(c, "GET "+target+" HTTP/1.1\r\nHost: "+f.Addr()+"\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		status := make(chan int, 1)
		go func() {
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				status <- 0
				return
			}
			_ = resp.Body.Close()
			status <- resp.StatusCode
		}()
		deadline := time.Now().Add(5 * time.Second)
		got := -1
		for got < 0 {
			select {
			case got = <-status:
			case <-time.After(time.Millisecond):
				f.mu.Lock()
				depth := len(f.conns)
				f.mu.Unlock()
				if depth > 4 || time.Now().After(deadline) {
					f.Close()
					_ = c.Close()
					t.Fatalf("GET %s: the forwarder relayed the request to itself, %d connections deep and counting", target, depth)
				}
			}
		}
		_ = c.Close()
		if got != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want %d", target, got, http.StatusBadRequest)
		}
	}
}

func TestForwarderStillRelaysToOtherLocalPorts(t *testing.T) {
	f, err := Start(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	srv, hits := localService(t)
	if code := getVia(t, proxied(t, f), srv.URL); code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("status %d, %d hits: a server on another local port must stay reachable", code, hits.Load())
	}
}

func TestProxyErrorPageDoesNotNameTheUpstreamProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	n, _ := strconv.Atoi(port)

	for _, scheme := range []string{SchemeHTTP, SchemeSOCKS5, SchemeHTTPS} {
		up := Proxy{Enabled: true, Scheme: scheme, Host: "localhost", Port: n, User: "user", Pass: "hunter2"}
		f, err := Start(up)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range []string{
			"GET http://site.example/ HTTP/1.1\r\nHost: site.example\r\n\r\n",
			"CONNECT site.example:443 HTTP/1.1\r\nHost: site.example:443\r\n\r\n",
		} {
			c, err := net.Dial("tcp", f.Addr())
			if err != nil {
				t.Fatal(err)
			}
			_ = c.SetDeadline(time.Now().Add(20 * time.Second))
			if _, err := io.WriteString(c, request); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				t.Fatalf("%s %q: %v", scheme, request[:7], err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			_ = c.Close()
			text := string(body)
			if resp.StatusCode != http.StatusBadGateway || !strings.Contains(text, "upstream proxy") {
				t.Errorf("%s %q: status %d, body %q", scheme, request[:7], resp.StatusCode, text)
			}
			for _, secret := range []string{port, "localhost", "127.0.0.1", "::1", "hunter2"} {
				if strings.Contains(text, secret) {
					t.Errorf("%s %q: the error page shows %q of the upstream proxy to the page that asked: %q", scheme, request[:7], secret, text)
				}
			}
		}
		f.Close()
	}
}

func TestProxyErrorTextKeepsWhatTheProxySaid(t *testing.T) {
	up := Proxy{Enabled: true, Scheme: SchemeHTTP, Host: "proxy.corp.example", Port: 3128}
	for _, c := range []struct {
		err  error
		want string
	}{
		{errors.New("proxy rejected the credentials (407)"), "proxy rejected the credentials (407)"},
		{errors.New("socks5: connect failed: host unreachable"), "socks5: connect failed: host unreachable"},
		{errors.New("handshake with proxy.corp.example:3128 failed at proxy.corp.example"), "handshake with the proxy failed at the proxy"},
		{&net.DNSError{Err: "no such host", Name: "proxy.corp.example", IsNotFound: true}, "the address of the upstream proxy could not be resolved"},
		{&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 3128}, Err: errors.New("connection refused")}, "the upstream proxy could not be reached: connection refused"},
	} {
		if got := proxyErrorText(up, c.err); got != c.want {
			t.Errorf("proxyErrorText(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	direct := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(203, 0, 113, 7), Port: 80}, Err: errors.New("connection refused")}
	if got := proxyErrorText(Proxy{}, direct); got != direct.Error() {
		t.Errorf("without an upstream proxy the error is %q, want it as it is: %q", got, direct.Error())
	}
}
