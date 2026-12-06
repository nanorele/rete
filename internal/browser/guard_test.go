package browser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLocalAddressesAreToldFromPublicOnes(t *testing.T) {
	local := []string{"127.0.0.1", "127.8.9.10", "::1", "0.0.0.0", "10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "fe80::1", "fd00::1", "224.0.0.251", "::ffff:192.168.0.1"}
	public := []string{"93.184.216.34", "8.8.8.8", "172.32.0.1", "100.128.0.1", "2606:2800:220:1::1", "192.169.1.1"}
	for _, a := range local {
		if !localIP(net.ParseIP(a)) {
			t.Errorf("%s is not seen as a local address", a)
		}
	}
	for _, a := range public {
		if localIP(net.ParseIP(a)) {
			t.Errorf("%s is seen as a local address", a)
		}
	}
	for _, name := range []string{"localhost", "LOCALHOST", "app.localhost", "localhost.", "127.0.0.1", "::1", "0.0.0.0"} {
		if !loopbackName(name) {
			t.Errorf("%q is not seen as this computer", name)
		}
	}
	for _, name := range []string{"example.com", "localhost.example.com", "192.168.1.1", "notlocalhost"} {
		if loopbackName(name) {
			t.Errorf("%q is seen as this computer", name)
		}
	}
}

func TestGuardLetsThePersonAndLocalPagesThrough(t *testing.T) {
	header := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i+1 < len(kv); i += 2 {
			h.Set(kv[i], kv[i+1])
		}
		return h
	}
	g := newLocalGuard()
	g.trust("router.lan")
	cases := []struct {
		what   string
		target string
		h      http.Header
		want   bool
	}{
		{"a website asking by script", "127.0.0.1", header("Origin", "https://evil.test"), false},
		{"a website linking or embedding", "192.168.1.1", header("Referer", "https://evil.test/page"), false},
		{"a website that hides where it comes from", "127.0.0.1", header("Sec-Fetch-Site", "cross-site"), false},
		{"a name pointed at this computer, asking itself", "evil.test", header("Referer", "http://evil.test/", "Sec-Fetch-Site", "same-origin"), false},
		{"a page with an opaque origin", "127.0.0.1", header("Origin", "null"), false},
		{"an address the person typed", "127.0.0.1", header("Sec-Fetch-Site", "none"), true},
		{"a local page calling its own service", "127.0.0.1", header("Origin", "http://localhost:5173"), true},
		{"a local page on the network calling another device", "192.168.1.20", header("Referer", "http://192.168.1.1/"), true},
		{"a page of a host the person went to", "192.168.1.20", header("Origin", "http://router.lan"), true},
		{"a tunnel to a host nobody went to", "192.168.1.1", nil, false},
		{"a tunnel to a host the person went to", "router.lan", nil, true},
	}
	for _, c := range cases {
		if got := g.permits(c.target, c.h); got != c.want {
			t.Errorf("%s: permitted = %v, want %v", c.what, got, c.want)
		}
	}
	// Once the person went to this computer under one name, a tunnel to it
	// under another is theirs too: a tunnel does not say where it comes from.
	if g.permits("127.0.0.1", nil) {
		t.Errorf("a tunnel to this computer is permitted before the person ever went there")
	}
	g.trust("localhost")
	if !g.permits("127.0.0.1", nil) || !g.permits("[::1]", nil) {
		t.Errorf("a tunnel to this computer is refused after the person went to localhost")
	}
	if g.permits("192.168.1.1", nil) {
		t.Errorf("going to this computer opened the local network as well")
	}
	var none *localGuard
	if !none.permits("127.0.0.1", header("Origin", "https://evil.test")) {
		t.Errorf("a profile that is not isolated is guarded")
	}
}

// localService is a server on this computer that counts how often it is
// asked.
func localService(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("secret"))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func proxied(t *testing.T, f *Forwarder) *http.Client {
	t.Helper()
	tr := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: f.Addr()}), DisableKeepAlives: true}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

func getVia(t *testing.T, c *http.Client, target string, kv ...string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		req.Header.Set(kv[i], kv[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestIsolatedForwarderKeepsWebsitesOffThisComputer(t *testing.T) {
	srv, hits := localService(t)
	f, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Isolate()
	client := proxied(t, f)
	byName := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)

	for _, c := range []struct {
		what   string
		target string
		h      []string
	}{
		{"a script of a website", srv.URL + "/api", []string{"Origin", "https://evil.test"}},
		{"a link on a website", srv.URL + "/admin", []string{"Referer", "https://evil.test/", "Sec-Fetch-Site", "cross-site"}},
		{"a website using the computer's name", byName + "/api", []string{"Origin", "https://evil.test"}},
		{"a request that says nothing", srv.URL + "/", nil},
	} {
		if code := getVia(t, client, c.target, c.h...); code != http.StatusForbidden {
			t.Errorf("%s got %d, want 403", c.what, code)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the local server was asked %d times by websites", n)
	}

	if code := getVia(t, client, srv.URL+"/", "Sec-Fetch-Site", "none"); code != http.StatusOK {
		t.Errorf("an address the person typed got %d", code)
	}
	if code := getVia(t, client, srv.URL+"/api", "Origin", "http://localhost:5173"); code != http.StatusOK {
		t.Errorf("a local page calling a local service got %d", code)
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("the local server was asked %d times by the person, want 2", n)
	}
	f.Trust(context.Background(), srv.URL+"/somewhere")
	if code := getVia(t, client, srv.URL+"/"); code != http.StatusOK {
		t.Errorf("a host the person went to got %d", code)
	}
}

func connectVia(t *testing.T, f *Forwarder, target string) string {
	t.Helper()
	c, err := net.Dial("tcp", f.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_, _ = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		t.Fatalf("CONNECT %s: %v", target, err)
	}
	return strings.TrimSpace(line)
}

func TestIsolatedForwarderTunnelsToLocalHostsOnlyForThePerson(t *testing.T) {
	srv, _ := localService(t)
	addr := srv.Listener.Addr().String()
	f, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Isolate()
	if line := connectVia(t, f, addr); !strings.Contains(line, "403") {
		t.Errorf("a tunnel to this computer nobody asked for: %s", line)
	}
	f.Trust(context.Background(), "http://"+addr+"/")
	if line := connectVia(t, f, addr); !strings.Contains(line, "200") {
		t.Errorf("a tunnel to a host the person went to: %s", line)
	}
}

func TestGuardJudgesTheAddressActuallyConnectedTo(t *testing.T) {
	srv, hits := localService(t)
	g := newLocalGuard()
	// Whatever name led here, the connection itself is to a local address.
	_, err := g.dialer(false).DialContext(context.Background(), "tcp", srv.Listener.Addr().String())
	if !errors.Is(err, errLocalBlocked) {
		t.Fatalf("dial = %v, want the connection refused by the guard", err)
	}
	c, err := g.dialer(true).DialContext(context.Background(), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("a permitted connection failed: %v", err)
	}
	_ = c.Close()
	if hits.Load() != 0 {
		t.Errorf("the server was asked")
	}
}

func TestOpenForwarderDoesNotGuard(t *testing.T) {
	srv, hits := localService(t)
	f, err := StartForwarder(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Isolated() {
		t.Fatalf("a forwarder is isolated without being asked")
	}
	if code := getVia(t, proxied(t, f), srv.URL+"/", "Origin", "https://site.test"); code != http.StatusOK || hits.Load() != 1 {
		t.Errorf("a profile that is not isolated was kept from a local address: %d, %d requests", code, hits.Load())
	}
}

func TestIsolatedForwarderNeverSendsThisComputerToTheUpstreamProxy(t *testing.T) {
	srv, hits := localService(t)
	upstream := newHTTPUpstream(t, "", "")
	f, err := StartForwarder(upstream.proxy(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Isolate()
	before := upstream.requests.Load() + upstream.tunnels.Load()
	if code := getVia(t, proxied(t, f), srv.URL+"/", "Sec-Fetch-Site", "none"); code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("a local address the person typed: %d, %d requests", code, hits.Load())
	}
	if got := upstream.requests.Load() + upstream.tunnels.Load(); got != before {
		t.Errorf("a request for this computer went to the upstream proxy")
	}
}
