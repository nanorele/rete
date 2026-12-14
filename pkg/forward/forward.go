package forward

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"rete/pkg/errs"
)

const forwardDialTimeout = 30 * time.Second

type Forwarder struct {
	ln net.Listener

	mu        sync.Mutex
	up        Proxy
	transport *http.Transport
	conns     map[net.Conn]struct{}
	closed    bool
	route     context.Context
	reroute   context.CancelFunc
	guard     *localGuard
	local     *http.Transport
	tap       Tap
}

type Tap interface {
	Closed() bool
	Tunnel(host string, remote net.Addr) (up, down io.Writer, finish func())
	Record(req *http.Request) (wrap func(*http.Response), done func(*http.Response, error))
}

func (f *Forwarder) SetTap(t Tap) {
	f.mu.Lock()
	f.tap = t
	f.mu.Unlock()
}

func (f *Forwarder) tapper() Tap {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tap == nil || f.tap.Closed() {
		return nil
	}
	return f.tap
}

func (f *Forwarder) Isolate() {
	g := newLocalGuard()
	tr := &http.Transport{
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

func (f *Forwarder) Isolated() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guard != nil
}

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
	if localName(host) || (!up.Active() && resolvesLocal(ctx, host)) {
		g.trust(host)
	}
}

func (f *Forwarder) dial(ctx context.Context, up Proxy, g *localGuard, addr string, permitted bool) (net.Conn, error) {
	if g != nil && (!up.Active() || loopbackName(hostOnly(addr))) {
		return g.dialer(permitted).DialContext(ctx, "tcp", addr)
	}
	return dialVia(ctx, up, addr)
}

func Start(up Proxy) (*Forwarder, error) {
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

func (f *Forwarder) Port() int {
	if a, ok := f.ln.Addr().(*net.TCPAddr); ok {
		return a.Port
	}
	return 0
}

func (f *Forwarder) Addr() string { return f.ln.Addr().String() }

func (f *Forwarder) Upstream() Proxy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.up
}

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
	case up.scheme() == SchemeSOCKS5:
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

func (f *Forwarder) Watch() (*localGuard, *http.Transport) {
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
	g, _ := f.Watch()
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
	if t := f.tapper(); t != nil {
		up, down, finish := t.Tunnel(req.Host, remote.RemoteAddr())
		defer finish()
		pipe(c, io.TeeReader(br, up), teeConn{remote, down})
		return
	}
	pipe(c, br, remote)
}

type teeConn struct {
	net.Conn
	w io.Writer
}

func (t teeConn) Read(p []byte) (int, error) {
	n, err := t.Conn.Read(p)
	if n > 0 {
		_, _ = t.w.Write(p[:n])
	}
	return n, err
}

func (t teeConn) CloseWrite() error {
	type halfCloser interface{ CloseWrite() error }
	if hc, ok := t.Conn.(halfCloser); ok {
		return hc.CloseWrite()
	}
	return t.Conn.Close()
}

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
	if g, local := f.Watch(); g != nil {
		host := req.URL.Hostname()
		permitted := g.permits(host, req.Header)
		if !permitted && localName(host) {
			writeBlocked(c, req.URL.Host)
			return false
		}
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
	var wrap func(*http.Response)
	var done func(*http.Response, error)
	if t := f.tapper(); t != nil && !upgrade {
		wrap, done = t.Record(out)
	}
	resp, err := tr.RoundTrip(out)
	if wrap != nil {
		wrap(resp)
	}
	if done != nil {
		defer done(resp, err)
	}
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
		head.WriteString("HTTP/1.1 " + resp.Status + "\r\n")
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
	_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: "+strconv.Itoa(len(msg))+"\r\nConnection: close\r\n\r\n"+msg)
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
	_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: "+strconv.Itoa(len(msg))+"\r\nConnection: close\r\n\r\n"+msg)
}

func dialVia(ctx context.Context, up Proxy, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: forwardDialTimeout, KeepAlive: 30 * time.Second}
	if !up.Active() {
		return d.DialContext(ctx, "tcp", addr)
	}
	c, err := d.DialContext(ctx, "tcp", up.Addr())
	if err != nil {
		return nil, errs.Wrap("connect to proxy "+up.Addr(), err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	} else {
		_ = c.SetDeadline(time.Now().Add(forwardDialTimeout))
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	var out net.Conn
	switch up.scheme() {
	case SchemeSOCKS5:
		out, err = socks5Connect(c, up, addr)
	case SchemeHTTPS:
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
	b.WriteString("CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n")
	if up.User != "" || up.Pass != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(up.User + ":" + up.Pass))
		b.WriteString("Proxy-Authorization: Basic " + cred + "\r\n")
	}
	b.WriteString("Proxy-Connection: Keep-Alive\r\n\r\n")
	if _, err := io.WriteString(c, b.String()); err != nil {
		return nil, err
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, errs.Wrap("proxy handshake", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusProxyAuthRequired {
			return nil, errors.New("proxy rejected the credentials (407)")
		}
		return nil, errors.New("proxy refused the connection: " + resp.Status)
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
		return nil, errs.Wrap("socks5 handshake", err)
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
			return nil, errs.Wrap("socks5 auth", err)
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
		return nil, errs.Wrap("socks5 connect", err)
	}
	if head[1] != 0 {
		return nil, errors.New("socks5: connect failed: " + socks5Reply(head[1]))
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

func Check(ctx context.Context, p Proxy, target string) (time.Duration, error) {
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
