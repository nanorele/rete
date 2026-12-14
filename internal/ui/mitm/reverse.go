package mitm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var lookupHostFn = net.DefaultResolver.LookupHost

func (p *Proxy) handleReverseHTTP(c net.Conn, req *http.Request, tg *Target) {
	transport := &http.Transport{
		ForceAttemptHTTP2:     false,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	defer transport.CloseIdleConnections()
	p.serveReverse(c, c.RemoteAddr().String(), req, tg, newUpstreamClient(transport), false)
}

func (p *Proxy) serveReverse(w io.Writer, clientAddr string, req *http.Request, tg *Target, cl *http.Client, secure bool) bool {
	scheme, defaultPort := "http", "80"
	if secure {
		scheme, defaultPort = "https", "443"
	}
	host, port, _ := splitHostPort(req.Host, defaultPort)
	if host == "" {
		host = tg.Domain
	}

	flow := &Flow{
		Kind:         FlowHTTP,
		Src:          SrcReverse,
		TargetDomain: tg.Domain,
		ClientAddr:   clientAddr,
		Scheme:       scheme,
		Method:       req.Method,
		Host:         host,
		Port:         port,
		Path:         req.URL.RequestURI(),
		URL:          scheme + "://" + host + req.URL.RequestURI(),
		Version:      req.Proto,
		ReqHeaders:   collectHeaders(req.Header),
	}
	in, ok := p.admitRequest(w, req, flow)
	if !ok {
		return false
	}
	defer p.markEnded(flow)
	defer p.settleRequest(flow, in)

	upstreamAddr, err := p.resolveUpstream(tg, host, port)
	if err != nil {
		p.Targets.markError(tg.Domain, err.Error())
		p.Store.Update(flow, func() {
			flow.Error = err.Error()
			flow.StatusCode = 502
			flow.Status = "502 Bad Gateway"
		})
		writeStatus(w, 502, "reverse upstream resolve failed: "+err.Error())
		return false
	}
	p.Targets.markRequest(tg.Domain)

	inScope := p.ScopeR.InScope(flow)
	method, requestURI, reqPairs, body, drop := p.shapeRequest(flow, req, in, inScope)
	if drop {
		p.Store.Update(flow, func() { flow.Error = "dropped"; flow.Status = "dropped" })
		writeStatus(w, 403, "Dropped by interceptor")
		return false
	}

	p.waitTargetDelay(tg)

	outURL := scheme + "://" + upstreamAddr + requestURI
	out, err := http.NewRequestWithContext(p.ctx(), method, outURL, body.reader)
	if err != nil {
		p.Store.Update(flow, func() { flow.Error = err.Error(); flow.StatusCode = 500 })
		writeStatus(w, 500, "bad reverse request: "+err.Error())
		return false
	}
	out.Header = pairsToHeader(reqPairs)
	stripHopByHop(out.Header)
	out.Host = host
	out.ContentLength = body.length

	resp, err := cl.Do(out)
	if err != nil {
		p.Targets.markError(tg.Domain, err.Error())
		p.Store.Update(flow, func() {
			flow.Error = err.Error()
			flow.StatusCode = 502
			flow.Status = "502 Bad Gateway"
		})
		writeStatus(w, 502, "reverse upstream error: "+err.Error())
		return false
	}
	defer func() { _ = resp.Body.Close() }()

	keep := p.relayResponse(clientSideOf(w, req, !secure), flow, resp, inScope)
	return keep && !in.streamed()
}

func (p *Proxy) waitTargetDelay(tg *Target) {
	if tg.Delay <= 0 {
		return
	}
	delay := time.NewTimer(tg.Delay)
	select {
	case <-delay.C:
	case <-p.ctx().Done():
		delay.Stop()
	}
}

type helloReader struct {
	r io.Reader
}

func (h helloReader) Read(b []byte) (int, error)     { return h.r.Read(b) }
func (helloReader) Write([]byte) (int, error)        { return 0, io.ErrClosedPipe }
func (helloReader) Close() error                     { return nil }
func (helloReader) LocalAddr() net.Addr              { return nil }
func (helloReader) RemoteAddr() net.Addr             { return nil }
func (helloReader) SetDeadline(time.Time) error      { return nil }
func (helloReader) SetReadDeadline(time.Time) error  { return nil }
func (helloReader) SetWriteDeadline(time.Time) error { return nil }

func sniffServerName(r io.Reader) (string, io.Reader) {
	var seen bytes.Buffer
	var name string
	_ = tls.Server(helloReader{r: io.TeeReader(r, &seen)}, &tls.Config{
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			name = hello.ServerName
			return nil, errors.New("server name captured")
		},
	}).Handshake()
	return strings.ToLower(name), io.MultiReader(&seen, r)
}

func (p *Proxy) handleReverseTLS(c net.Conn, br *bufio.Reader) {
	name, replay := sniffServerName(br)
	_ = c.SetReadDeadline(time.Time{})
	if name == "" {
		return
	}
	tg, ok := p.Targets.Match(name)
	if !ok {
		return
	}
	client := &bufferedConn{Conn: c, r: replay}
	if ca := p.CA(); ca != nil && tg.TLS != TLSTunnel {
		p.decryptReverseTLS(client, name, tg, ca)
		return
	}
	p.tunnelReverseTLS(client, name, tg)
}

func (p *Proxy) tunnelReverseTLS(client net.Conn, name string, tg *Target) {
	flow := p.Store.Add(&Flow{
		Kind:         FlowTunnel,
		Src:          SrcReverse,
		TargetDomain: tg.Domain,
		ClientAddr:   client.RemoteAddr().String(),
		Scheme:       "https",
		Method:       "TLS",
		Host:         name,
		Port:         "443",
		URL:          net.JoinHostPort(name, "443"),
	})
	defer p.markEnded(flow)
	fail := func(err error) {
		p.Targets.markError(tg.Domain, err.Error())
		p.Store.Update(flow, func() {
			flow.Error = err.Error()
			flow.TunnelClosed = true
		})
	}

	addr, err := p.resolveUpstream(tg, name, "443")
	if err != nil {
		fail(err)
		return
	}
	dialCtx, cancel := context.WithTimeout(p.ctx(), 15*time.Second)
	dst, err := (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(dialCtx, "tcp", addr)
	cancel()
	if err != nil {
		fail(err)
		return
	}
	p.trackConn(dst)
	defer func() {
		p.untrackConn(dst)
		_ = dst.Close()
	}()
	p.Targets.markRequest(tg.Domain)
	p.waitTargetDelay(tg)

	in, out := bridge(client, dst)
	p.Store.Update(flow, func() {
		flow.BytesIn = in
		flow.BytesOut = out
		flow.TunnelClosed = true
	})
}

func (p *Proxy) decryptReverseTLS(client net.Conn, name string, tg *Target, ca *CA) {
	tlsConn := tls.Server(client, &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(hi *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if hi.ServerName != "" {
				return ca.LeafFor(hi.ServerName)
			}
			return ca.LeafFor(name)
		},
	})
	defer func() { _ = tlsConn.Close() }()
	if err := tlsConn.Handshake(); err != nil {
		p.Targets.markError(tg.Domain, "tls handshake: "+err.Error())
		return
	}

	transport := &http.Transport{
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			tc := tls.Client(raw, &tls.Config{
				ServerName: name,
				RootCAs:    interceptDialRoots,
				MinVersion: tls.VersionTLS12,
				NextProtos: []string{"http/1.1"},
			})
			if err := tc.HandshakeContext(ctx); err != nil {
				_ = raw.Close()
				return nil, err
			}
			return tc, nil
		},
		ForceAttemptHTTP2:     false,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	defer transport.CloseIdleConnections()
	cl := newUpstreamClient(transport)
	clientAddr := client.RemoteAddr().String()

	br := bufio.NewReader(tlsConn)
	for {
		_ = tlsConn.SetReadDeadline(time.Now().Add(60 * time.Second))
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		_ = tlsConn.SetReadDeadline(time.Time{})

		if isWebSocketUpgrade(req.Header) {
			p.reverseWebSocket(tlsConn, br, clientAddr, req, tg)
			return
		}
		if !p.serveReverse(tlsConn, clientAddr, req, tg, cl, true) {
			return
		}
	}
}

func (p *Proxy) reverseWebSocket(tlsConn *tls.Conn, br *bufio.Reader, clientAddr string, req *http.Request, tg *Target) {
	host, port, _ := splitHostPort(req.Host, "443")
	if host == "" {
		host = tg.Domain
	}
	flow := p.Store.Add(&Flow{
		Kind:         FlowHTTP,
		Src:          SrcReverse,
		TargetDomain: tg.Domain,
		ClientAddr:   clientAddr,
		Scheme:       "https",
		Method:       "WS",
		Host:         host,
		Port:         port,
		Path:         req.URL.RequestURI(),
		URL:          "https://" + host + req.URL.RequestURI(),
		Version:      req.Proto,
		ReqHeaders:   collectHeaders(req.Header),
		WebSocket:    true,
	})
	addr, err := p.resolveUpstream(tg, host, port)
	if err != nil {
		p.Targets.markError(tg.Domain, err.Error())
		p.Store.Update(flow, func() {
			flow.Error = err.Error()
			flow.StatusCode = 502
			flow.Status = "502 Bad Gateway"
		})
		p.markEnded(flow)
		writeStatus(tlsConn, 502, "reverse upstream resolve failed: "+err.Error())
		return
	}
	p.Targets.markRequest(tg.Domain)
	p.interceptWebSocket(tlsConn, br, host, port, addr, req, flow)
}

func (p *Proxy) resolveUpstream(tg *Target, host, port string) (string, error) {
	if tg.Upstream == UpstreamManual {
		addr := tg.UpstreamAddr
		if addr == "" {
			return "", errors.New("manual upstream address is empty")
		}
		if _, _, err := net.SplitHostPort(addr); err != nil {
			addr = net.JoinHostPort(addr, port)
		}
		return addr, nil
	}
	ctx, cancel := context.WithTimeout(p.ctx(), 10*time.Second)
	defer cancel()
	if !tg.DoH {
		if ip := resolveSystem(ctx, host); ip != "" {
			return net.JoinHostPort(ip, port), nil
		}
	}
	ip := resolveDoH(ctx, host)
	if ip == "" {
		return "", errors.New("DoH resolve failed for " + host + " (set upstream to manual)")
	}
	return net.JoinHostPort(ip, port), nil
}

func resolveSystem(ctx context.Context, host string) string {
	if net.ParseIP(host) != nil {
		return ""
	}
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if strings.HasPrefix(name, "*.") || !ValidDomain(name) {
		return ""
	}
	addrs, err := lookupHostFn(ctx, name)
	if err != nil {
		return ""
	}
	fallback := ""
	for _, a := range addrs {
		ip := net.ParseIP(a)
		if ip == nil || isLocalHost(a) {
			continue
		}
		if ip.To4() != nil {
			return a
		}
		if fallback == "" {
			fallback = a
		}
	}
	return fallback
}
