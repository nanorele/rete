package browser

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const forwardDialTimeout = 30 * time.Second

// Forwarder is the loopback HTTP proxy a profile's browser is pointed at. It
// relays every connection through the profile's upstream proxy, supplying the
// credentials itself, so the browser needs no proxy authentication and the
// upstream can be swapped while the browser keeps running.
type Forwarder struct {
	ln net.Listener

	mu        sync.Mutex
	up        Proxy
	transport *http.Transport
	conns     map[net.Conn]struct{}
	closed    bool
	// route is cancelled whenever the upstream changes, which aborts the
	// connections still being set up through the previous one.
	route   context.Context
	reroute context.CancelFunc
	// guard and local are set for an isolated profile: the watch on local
	// addresses, and the transport for requests that are not relayed.
	guard *localGuard
	local *http.Transport
}

// Isolate makes the forwarder keep pages away from this computer and its
// local network; see localGuard. It is called before the browser is started.
func (f *Forwarder) Isolate() {
	g := newLocalGuard()
	tr := &http.Transport{
		// A connection is never reused: each request is judged on the
		// address it actually connects to.
		DisableKeepAlives:   true,
		DisableCompression:  true,
		TLSHandshakeTimeout: forwardDialTimeout,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			permitted, _ := ctx.Value(permitKey{}).(bool)
			return g.dialer(permitted).DialContext(ctx, "tcp", addr)
		},
	}
	f.mu.Lock()
	f.guard, f.local = g, tr
	f.mu.Unlock()
}

// Isolated reports whether Isolate was called.
func (f *Forwarder) Isolated() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guard != nil
}

// Trust records that the person asked for rawURL themselves, which makes its
// host theirs to reach if it is a local one.
func (f *Forwarder) Trust(ctx context.Context, rawURL string) {
	f.mu.Lock()
	g, up := f.guard, f.up
	f.mu.Unlock()
	if g == nil {
		return
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return
	}
	host := u.Hostname()
	// Behind a proxy names are resolved by the proxy, on its side: only what
	// is spelled as a local address is one.
	if localName(host) || (!up.Active() && resolvesLocal(ctx, host)) {
		g.trust(host)
	}
}

// dial connects to addr for a request: through the upstream proxy, or
// directly, in which case an isolated profile only gets to a local address
// when permitted. This computer is never asked for through the proxy.
func (f *Forwarder) dial(ctx context.Context, up Proxy, g *localGuard, addr string, permitted bool) (net.Conn, error) {
	if g != nil && (!up.Active() || loopbackName(hostOnly(addr))) {
		return g.dialer(permitted).DialContext(ctx, "tcp", addr)
	}
	return dialVia(ctx, up, addr)
}

// StartForwarder opens the loopback listener and starts serving.
func StartForwarder(up Proxy) (*Forwarder, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &Forwarder{ln: ln, up: up, conns: make(map[net.Conn]struct{})}
	f.route, f.reroute = context.WithCancel(context.Background())
	f.transport = f.newTransport(up)
	go f.serve()
	return f, nil
}

// Port is the loopback port the browser connects to.
func (f *Forwarder) Port() int {
	if a, ok := f.ln.Addr().(*net.TCPAddr); ok {
		return a.Port
	}
	return 0
}

// Addr is the loopback host:port the browser connects to.
func (f *Forwarder) Addr() string { return f.ln.Addr().String() }

// Upstream returns the proxy traffic is currently relayed through.
func (f *Forwarder) Upstream() Proxy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.up
}

// SetUpstream switches the upstream proxy. Live connections are dropped so
// nothing keeps flowing through the previous route.
func (f *Forwarder) SetUpstream(up Proxy) {
	f.mu.Lock()
	if f.closed || f.up == up {
		f.mu.Unlock()
		return
	}
	f.up = up
	old := f.transport
	f.transport = f.newTransport(up)
	f.reroute()
	f.route, f.reroute = context.WithCancel(context.Background())
	conns := make([]net.Conn, 0, len(f.conns))
	for c := range f.conns {
		conns = append(conns, c)
	}
	f.mu.Unlock()
	old.CloseIdleConnections()
	for _, c := range conns {
		_ = c.Close()
	}
}

// Close stops the listener and drops every live connection.
func (f *Forwarder) Close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	f.reroute()
	conns := make([]net.Conn, 0, len(f.conns))
	for c := range f.conns {
		conns = append(conns, c)
	}
	tr := f.transport
	f.mu.Unlock()
	_ = f.ln.Close()
	tr.CloseIdleConnections()
	for _, c := range conns {
		_ = c.Close()
	}
}

// newTransport builds the transport plain-HTTP requests are relayed with.
// Through an HTTP proxy they are passed on as proxy requests, the way a
// browser would send them: tunnelling them with CONNECT instead would be
// refused by proxies that only allow tunnels to TLS ports. A SOCKS proxy has
// no such notion and simply carries the connection.
func (f *Forwarder) newTransport(up Proxy) *http.Transport {
	tr := &http.Transport{
		ForceAttemptHTTP2:   false,
		DisableCompression:  true,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: forwardDialTimeout,
	}
	switch {
	case !up.Active():
	case up.scheme() == ProxySOCKS5:
		tr.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) { return dialVia(ctx, up, addr) }
	default:
		u := &url.URL{Scheme: up.scheme(), Host: up.Addr()}
		if up.User != "" || up.Pass != "" {
			u.User = url.UserPassword(up.User, up.Pass)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return tr
}

func (f *Forwarder) track(c net.Conn) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return false
	}
	f.conns[c] = struct{}{}
	return true
}

func (f *Forwarder) untrack(c net.Conn) {
	f.mu.Lock()
	delete(f.conns, c)
	f.mu.Unlock()
}

func (f *Forwarder) snapshot() (Proxy, *http.Transport, context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.up, f.transport, f.route
}

func (f *Forwarder) watch() (*localGuard, *http.Transport) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guard, f.local
}

func (f *Forwarder) serve() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		if !f.track(c) {
			_ = c.Close()
			return
		}
		go func() {
			defer f.untrack(c)
			defer func() { _ = c.Close() }()
			f.handle(c)
		}()
	}
}

func (f *Forwarder) handle(c net.Conn) {
	br := bufio.NewReader(c)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		if req.Method == http.MethodConnect {
			f.tunnel(c, br, req)
			return
		}
		if !f.roundTrip(c, br, req) {
			return
		}
	}
}

func (f *Forwarder) tunnel(c net.Conn, br *bufio.Reader, req *http.Request) {
	up, _, route := f.snapshot()
	g, _ := f.watch()
	// A tunnel carries no word of where it comes from: it gets to a local
	// address only if the person went to that host themselves.
	permitted := g.permits(hostOnly(req.Host), nil)
	if g != nil && !permitted && localName(hostOnly(req.Host)) {
		writeBlocked(c, req.Host)
		return
	}
	ctx, cancel := context.WithTimeout(route, forwardDialTimeout)
	remote, err := f.dial(ctx, up, g, req.Host, permitted)
	cancel()
	if errors.Is(err, errLocalBlocked) {
		writeBlocked(c, req.Host)
		return
	}
	if err != nil {
		if g != nil && loopbackName(hostOnly(req.Host)) {
			up = Proxy{}
		}
		writeProxyError(c, up, err)
		return
	}
	if !f.track(remote) {
		_ = remote.Close()
		return
	}
	defer f.untrack(remote)
	defer func() { _ = remote.Close() }()
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	pipe(c, br, remote)
}

// roundTrip relays one plain-HTTP request and reports whether the client
// connection can carry another one.
func (f *Forwarder) roundTrip(c net.Conn, br *bufio.Reader, req *http.Request) bool {
	up, tr, route := f.snapshot()
	if req.URL == nil || req.URL.Host == "" {
		if req.Host == "" {
			writeProxyError(c, Proxy{}, errors.New("request has no target host"))
			return false
		}
		req.URL.Scheme = "http"
		req.URL.Host = req.Host
	}
	if req.URL.Scheme == "" {
		req.URL.Scheme = "http"
	}
	if f.own(req.URL) {
		writeNotAProxyRequest(c)
		return false
	}
	if g, local := f.watch(); g != nil {
		host := req.URL.Hostname()
		permitted := g.permits(host, req.Header)
		if !permitted && localName(host) {
			writeBlocked(c, req.URL.Host)
			return false
		}
		// What is not relayed is connected to from here, under watch. This
		// computer is never asked for through the proxy.
		if !up.Active() || loopbackName(host) {
			tr, up = local, Proxy{}
		}
		route = context.WithValue(route, permitKey{}, permitted)
	}
	upgrade := strings.EqualFold(req.Header.Get("Upgrade"), "websocket")
	out := req.Clone(route)
	out.RequestURI = ""
	for _, h := range []string{"Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate"} {
		out.Header.Del(h)
	}
	if !upgrade {
		out.Header.Del("Connection")
	}
	resp, err := tr.RoundTrip(out)
	if errors.Is(err, errLocalBlocked) {
		writeBlocked(c, req.URL.Host)
		return false
	}
	if err != nil {
		writeProxyError(c, up, err)
		return false
	}
	if resp.StatusCode == http.StatusSwitchingProtocols {
		rwc, ok := resp.Body.(io.ReadWriteCloser)
		if !ok {
			_ = resp.Body.Close()
			return false
		}
		defer func() { _ = rwc.Close() }()
		var head strings.Builder
		fmt.Fprintf(&head, "HTTP/1.1 %s\r\n", resp.Status)
		_ = resp.Header.Write(&head)
		head.WriteString("\r\n")
		if _, err := io.WriteString(c, head.String()); err != nil {
			return false
		}
		done := make(chan struct{}, 2)
		go func() { _, _ = io.Copy(rwc, br); done <- struct{}{} }()
		go func() { _, _ = io.Copy(c, rwc); done <- struct{}{} }()
		<-done
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	keep := !req.Close && !resp.Close && req.ProtoAtLeast(1, 1)
	if !keep {
		resp.Header.Set("Connection", "close")
	}
	if err := resp.Write(c); err != nil {
		return false
	}
	return keep
}

func (f *Forwarder) own(u *url.URL) bool {
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return port == strconv.Itoa(f.Port()) && loopbackName(u.Hostname())
}

func writeNotAProxyRequest(c net.Conn) {
	msg := "rete: this address is the proxy of a browser profile and serves no pages\n"
	_, _ = fmt.Fprintf(c, "HTTP/1.1 400 Bad Request\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(msg), msg)
}

func pipe(client net.Conn, clientR io.Reader, remote net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(remote, clientR)
		closeWrite(remote)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, remote)
		closeWrite(client)
		done <- struct{}{}
	}()
	<-done
	<-done
}

func closeWrite(c net.Conn) {
	type halfCloser interface{ CloseWrite() error }
	if hc, ok := c.(halfCloser); ok {
		_ = hc.CloseWrite()
		return
	}
	_ = c.Close()
}

func proxyErrorText(up Proxy, err error) string {
	if !up.Active() {
		return err.Error()
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "the address of the upstream proxy could not be resolved"
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return "the certificate of the upstream proxy was not accepted"
	}
	text := err.Error()
	var op *net.OpError
	if errors.As(err, &op) {
		for {
			var inner *net.OpError
			if op.Err == nil || !errors.As(op.Err, &inner) {
				break
			}
			op = inner
		}
		text = "the upstream proxy could not be reached"
		if op.Err != nil {
			text += ": " + op.Err.Error()
		}
	}
	text = strings.ReplaceAll(text, up.Addr(), "the proxy")
	if host := strings.TrimSpace(up.Host); len(host) >= 4 {
		text = strings.ReplaceAll(text, host, "the proxy")
	}
	return text
}

func writeProxyError(c net.Conn, up Proxy, err error) {
	msg := "rete: upstream proxy error: " + proxyErrorText(up, err) + "\n"
	_, _ = fmt.Fprintf(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(msg), msg)
}

// dialVia opens a TCP connection to addr, through the proxy when it is active.
func dialVia(ctx context.Context, up Proxy, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: forwardDialTimeout, KeepAlive: 30 * time.Second}
	if !up.Active() {
		return d.DialContext(ctx, "tcp", addr)
	}
	c, err := d.DialContext(ctx, "tcp", up.Addr())
	if err != nil {
		return nil, fmt.Errorf("connect to proxy %s: %w", up.Addr(), err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	} else {
		_ = c.SetDeadline(time.Now().Add(forwardDialTimeout))
	}
	// A cancelled context also aborts the proxy handshake in progress.
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	var out net.Conn
	switch up.scheme() {
	case ProxySOCKS5:
		out, err = socks5Connect(c, up, addr)
	case ProxyHTTPS:
		tc := tls.Client(c, &tls.Config{ServerName: strings.TrimSpace(up.Host), MinVersion: tls.VersionTLS12})
		if err = tc.HandshakeContext(ctx); err == nil {
			out, err = httpConnect(tc, up, addr)
		}
	default:
		out, err = httpConnect(c, up, addr)
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return out, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b *bufferedConn) CloseWrite() error {
	type halfCloser interface{ CloseWrite() error }
	if hc, ok := b.Conn.(halfCloser); ok {
		return hc.CloseWrite()
	}
	return nil
}

func httpConnect(c net.Conn, up Proxy, addr string) (net.Conn, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", addr, addr)
	if up.User != "" || up.Pass != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(up.User + ":" + up.Pass))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("Proxy-Connection: Keep-Alive\r\n\r\n")
	if _, err := io.WriteString(c, b.String()); err != nil {
		return nil, err
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, fmt.Errorf("proxy handshake: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusProxyAuthRequired {
			return nil, errors.New("proxy rejected the credentials (407)")
		}
		return nil, fmt.Errorf("proxy refused the connection: %s", resp.Status)
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: c, r: br}, nil
	}
	return c, nil
}

func socks5Connect(c net.Conn, up Proxy, addr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, errors.New("socks5: bad target port")
	}
	if len(host) > 255 {
		return nil, errors.New("socks5: target host name is too long")
	}
	auth := up.User != "" || up.Pass != ""
	greet := []byte{5, 1, 0}
	if auth {
		greet = []byte{5, 2, 0, 2}
	}
	if _, err := c.Write(greet); err != nil {
		return nil, err
	}
	var rep [2]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		return nil, fmt.Errorf("socks5 handshake: %w", err)
	}
	if rep[0] != 5 {
		return nil, errors.New("socks5: not a SOCKS5 proxy")
	}
	switch rep[1] {
	case 0:
	case 2:
		if len(up.User) > 255 || len(up.Pass) > 255 {
			return nil, errors.New("socks5: credentials are too long")
		}
		msg := []byte{1, byte(len(up.User))}
		msg = append(msg, up.User...)
		msg = append(msg, byte(len(up.Pass)))
		msg = append(msg, up.Pass...)
		if _, err := c.Write(msg); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(c, rep[:]); err != nil {
			return nil, fmt.Errorf("socks5 auth: %w", err)
		}
		if rep[1] != 0 {
			return nil, errors.New("socks5: proxy rejected the credentials")
		}
	default:
		return nil, errors.New("socks5: proxy offers no usable authentication method")
	}
	req := []byte{5, 1, 0}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 1)
			req = append(req, v4...)
		} else {
			req = append(req, 4)
			req = append(req, ip.To16()...)
		}
	} else {
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := c.Write(req); err != nil {
		return nil, err
	}
	var head [4]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		return nil, fmt.Errorf("socks5 connect: %w", err)
	}
	if head[1] != 0 {
		return nil, fmt.Errorf("socks5: connect failed: %s", socks5Reply(head[1]))
	}
	skip := 0
	switch head[3] {
	case 1:
		skip = 4
	case 4:
		skip = 16
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return nil, err
		}
		skip = int(n[0])
	default:
		return nil, errors.New("socks5: bad address type in reply")
	}
	if _, err := io.CopyN(io.Discard, c, int64(skip+2)); err != nil {
		return nil, err
	}
	return c, nil
}

func socks5Reply(code byte) string {
	switch code {
	case 1:
		return "general failure"
	case 2:
		return "connection not allowed"
	case 3:
		return "network unreachable"
	case 4:
		return "host unreachable"
	case 5:
		return "connection refused"
	case 6:
		return "TTL expired"
	case 7:
		return "command not supported"
	case 8:
		return "address type not supported"
	}
	return "error " + strconv.Itoa(int(code))
}

// CheckProxy verifies that the proxy accepts a tunnel, returning the time the
// handshake took.
func CheckProxy(ctx context.Context, p Proxy, target string) (time.Duration, error) {
	if !p.Active() {
		return 0, errors.New("proxy is not configured")
	}
	if target == "" {
		target = "example.com:443"
	}
	start := time.Now()
	c, err := dialVia(ctx, p, target)
	if err != nil {
		return 0, err
	}
	_ = c.Close()
	return time.Since(start), nil
}
