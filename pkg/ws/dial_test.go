package ws

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func silentServer(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
			}()
		}
	}()
	return l
}

func TestDialHandshakeTimeout(t *testing.T) {
	l := silentServer(t)
	start := time.Now()
	_, err := Dial(context.Background(), "ws://"+l.Addr().String(), DialOptions{DialTimeout: 300 * time.Millisecond})
	if err == nil {
		t.Fatal("expected handshake timeout error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("dial blocked for %v despite timeout", elapsed)
	}
}

func TestDialCancelDuringHandshake(t *testing.T) {
	l := silentServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := Dial(ctx, "ws://"+l.Addr().String(), DialOptions{DialTimeout: 30 * time.Second})
	if err == nil {
		t.Fatal("expected error after context cancel")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("dial blocked for %v despite cancel", elapsed)
	}
}

func dialCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func startRawServer(t *testing.T, handle func(c net.Conn, req *http.Request, br *bufio.Reader)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				handle(c, req, br)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		wg.Wait()
	})
	return l.Addr().String()
}

func TestDialRejectsBadScheme(t *testing.T) {
	tests := []struct {
		name   string
		target string
	}{
		{"ftp", "ftp://example.invalid/"},
		{"file", "file:///stub/x"},
		{"no scheme", "example.invalid:9/"},
		{"empty", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Dial(dialCtx(t), tt.target, DialOptions{})
			if !errors.Is(err, ErrBadScheme) {
				t.Fatalf("err = %v, want ErrBadScheme", err)
			}
			if res != nil {
				t.Errorf("res = %+v, want nil", res)
			}
		})
	}
}

func TestDialRejectsUnparsableURL(t *testing.T) {
	res, err := Dial(dialCtx(t), "ws://[::1", DialOptions{})
	if err == nil {
		t.Fatal("expected parse error")
	}
	if res != nil {
		t.Errorf("res = %+v, want nil", res)
	}
}

func TestDialNon101Response(t *testing.T) {
	tests := []struct {
		name   string
		status string
		body   string
	}{
		{"forbidden", "403 Forbidden", "nope"},
		{"not found", "404 Not Found", "missing"},
		{"server error", "500 Internal Server Error", "boom"},
		{"empty body", "401 Unauthorized", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
				resp := "HTTP/1.1 " + tt.status + "\r\n" +
					"Content-Length: " + itoa(len(tt.body)) + "\r\n\r\n" + tt.body
				_, _ = c.Write([]byte(resp))
			})
			res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{})
			if !errors.Is(err, ErrBadHandshake) {
				t.Fatalf("err = %v, want ErrBadHandshake", err)
			}
			if res == nil || res.Response == nil {
				t.Fatal("expected DialResult carrying the response")
			}
			if res.Conn != nil {
				t.Error("Conn should be nil on failed handshake")
			}
			if string(res.ResponseBody) != tt.body {
				t.Errorf("ResponseBody = %q, want %q", res.ResponseBody, tt.body)
			}
		})
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestDialRejectsMalformedUpgradeHeaders(t *testing.T) {
	tests := []struct {
		name       string
		upgrade    string
		connection string
		wantErr    error
	}{
		{"missing upgrade", "", "Upgrade", ErrBadHandshake},
		{"wrong upgrade token", "h2c", "Upgrade", ErrBadHandshake},
		{"missing connection", "websocket", "", ErrBadHandshake},
		{"wrong connection token", "websocket", "keep-alive", ErrBadHandshake},
		{"case insensitive ok", "WebSocket", "UPGRADE", nil},
		{"connection list ok", "websocket", "keep-alive, Upgrade", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
				accept := expectedAccept(req.Header.Get("Sec-WebSocket-Key"))
				resp := "HTTP/1.1 101 Switching Protocols\r\n"
				if tt.upgrade != "" {
					resp += "Upgrade: " + tt.upgrade + "\r\n"
				}
				if tt.connection != "" {
					resp += "Connection: " + tt.connection + "\r\n"
				}
				resp += "Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
				_, _ = c.Write([]byte(resp))
				if tt.wantErr == nil {
					_, _ = c.Read(make([]byte, 1))
				}
			})
			res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil {
				if res.Conn == nil {
					t.Fatal("expected a Conn")
				}
				_ = res.Conn.Close()
				return
			}
			if res == nil || res.Response == nil {
				t.Fatal("expected DialResult carrying the response")
			}
		})
	}
}

func TestDialRejectsBadAcceptKey(t *testing.T) {
	tests := []struct {
		name   string
		accept string
	}{
		{"empty", ""},
		{"garbage", "not-a-real-accept-key"},
		{"key echoed back", "echo"},
		{"accept of wrong key", expectedAccept("AAAAAAAAAAAAAAAAAAAAAA==")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
				accept := tt.accept
				if accept == "echo" {
					accept = req.Header.Get("Sec-WebSocket-Key")
				}
				resp := "HTTP/1.1 101 Switching Protocols\r\n" +
					"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
					"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
				_, _ = c.Write([]byte(resp))
			})
			res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{})
			if !errors.Is(err, ErrBadAcceptKey) {
				t.Fatalf("err = %v, want ErrBadAcceptKey", err)
			}
			if res.Conn != nil {
				t.Error("Conn should be nil")
			}
		})
	}
}

func TestDialRejectsUnofferedExtension(t *testing.T) {
	addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
		accept := expectedAccept(req.Header.Get("Sec-WebSocket-Key"))
		resp := "HTTP/1.1 101 Switching Protocols\r\n" +
			"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + accept + "\r\n" +
			"Sec-WebSocket-Extensions: permessage-deflate\r\n\r\n"
		_, _ = c.Write([]byte(resp))
	})
	res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{OfferDeflate: false})
	if !errors.Is(err, ErrExtensionRefused) {
		t.Fatalf("err = %v, want ErrExtensionRefused", err)
	}
	if res.Conn != nil {
		t.Error("Conn should be nil")
	}
}

func TestDialRequestLineAndHeaders(t *testing.T) {
	tests := []struct {
		name        string
		target      string
		opts        DialOptions
		wantPath    string
		wantHeaders map[string]string
		absent      []string
	}{
		{
			name:     "root path defaulted",
			target:   "ws://%s",
			opts:     DialOptions{},
			wantPath: "/",
		},
		{
			name:     "path with query preserved",
			target:   "ws://%s/chat?room=1&x=2",
			opts:     DialOptions{},
			wantPath: "/chat?room=1&x=2",
		},
		{
			name:        "subprotocols joined",
			target:      "ws://%s/",
			opts:        DialOptions{Subprotocols: []string{"chat", "superchat"}},
			wantPath:    "/",
			wantHeaders: map[string]string{"Sec-Websocket-Protocol": "chat, superchat"},
		},
		{
			name:        "deflate offer",
			target:      "ws://%s/",
			opts:        DialOptions{OfferDeflate: true},
			wantPath:    "/",
			wantHeaders: map[string]string{"Sec-Websocket-Extensions": OfferExtensions()},
		},
		{
			name:     "custom headers pass through",
			target:   "ws://%s/",
			opts:     DialOptions{Headers: http.Header{"Authorization": {"Bearer tok"}, "X-Trace": {"abc"}}},
			wantPath: "/",
			wantHeaders: map[string]string{
				"Authorization": "Bearer tok",
				"X-Trace":       "abc",
			},
		},
		{
			name:   "handshake headers cannot be overridden",
			target: "ws://%s/",
			opts: DialOptions{Headers: http.Header{
				"Upgrade":               {"bogus"},
				"Connection":            {"bogus"},
				"Sec-WebSocket-Key":     {"bogus"},
				"Sec-WebSocket-Version": {"7"},
				"Content-Length":        {"999"},
			}},
			wantPath: "/",
			wantHeaders: map[string]string{
				"Upgrade":               "websocket",
				"Connection":            "Upgrade",
				"Sec-Websocket-Version": "13",
			},
			absent: []string{"Content-Length"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			var gotURI string
			done := make(chan struct{})
			addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
				got, gotURI = req, req.RequestURI
				close(done)
				accept := expectedAccept(req.Header.Get("Sec-WebSocket-Key"))
				resp := "HTTP/1.1 101 Switching Protocols\r\n" +
					"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
					"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
				_, _ = c.Write([]byte(resp))
				_, _ = c.Read(make([]byte, 1))
			})
			target := strings.Replace(tt.target, "%s", addr, 1)
			res, err := Dial(dialCtx(t), target, DialOptions(tt.opts))
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			defer res.Conn.Close()
			<-done
			if gotURI != tt.wantPath {
				t.Errorf("request URI = %q, want %q", gotURI, tt.wantPath)
			}
			if got.Host != addr {
				t.Errorf("Host header = %q, want %q", got.Host, addr)
			}
			if v := got.Header.Get("Sec-WebSocket-Version"); v != "13" {
				t.Errorf("Sec-WebSocket-Version = %q, want 13", v)
			}
			if k := got.Header.Get("Sec-WebSocket-Key"); k == "" || k == "bogus" {
				t.Errorf("Sec-WebSocket-Key = %q, want generated key", k)
			}
			for k, want := range tt.wantHeaders {
				if v := got.Header.Get(k); v != want {
					t.Errorf("header %s = %q, want %q", k, v, want)
				}
			}
			for _, k := range tt.absent {
				if v := got.Header.Get(k); v == "999" {
					t.Errorf("header %s leaked value %q", k, v)
				}
			}
		})
	}
}

func TestDialReportsSubprotocol(t *testing.T) {
	addr, stop := startEchoServer(t, UpgradeOptions{Subprotocols: []string{"superchat"}})
	defer stop()
	res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{Subprotocols: []string{"chat", "superchat"}})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	if res.Subprotocol != "superchat" {
		t.Errorf("Subprotocol = %q, want superchat", res.Subprotocol)
	}
}

func TestDialConnRefused(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{DialTimeout: 2 * time.Second})
	if err == nil {
		t.Fatal("expected dial error to a closed port")
	}
	if res != nil {
		t.Errorf("res = %+v, want nil", res)
	}
}

func TestDialAlreadyCancelledContext(t *testing.T) {
	addr, stop := startEchoServer(t, UpgradeOptions{})
	defer stop()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := Dial(ctx, "ws://"+addr+"/", DialOptions{DialTimeout: 2 * time.Second})
	if err == nil {
		if res != nil && res.Conn != nil {
			_ = res.Conn.Close()
		}
		t.Fatal("expected error for pre-cancelled context")
	}
}

func TestDialMalformedResponse(t *testing.T) {
	tests := []struct {
		name string
		resp string
	}{
		{"not http", "GARBAGE\r\n\r\n"},
		{"truncated status line", "HTTP/1.1\r\n"},
		{"empty", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
				_, _ = c.Write([]byte(tt.resp))
			})
			res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{DialTimeout: 3 * time.Second})
			if err == nil {
				t.Fatal("expected error")
			}
			if res != nil {
				t.Errorf("res = %+v, want nil", res)
			}
		})
	}
}

func TestDialSchemeAliasesAndPortDefaults(t *testing.T) {
	addr, stop := startEchoServer(t, UpgradeOptions{})
	defer stop()
	for _, scheme := range []string{"ws", "http", "WS", "Http"} {
		t.Run(scheme, func(t *testing.T) {
			res, err := Dial(dialCtx(t), scheme+"://"+addr+"/", DialOptions{})
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			defer res.Conn.Close()
			if err := res.Conn.WriteMessage(OpText, []byte("ok")); err != nil {
				t.Fatal(err)
			}
			_, p, err := res.Conn.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			if string(p) != "ok" {
				t.Errorf("echo = %q", p)
			}
		})
	}
}

func TestIsHandshakeHeader(t *testing.T) {
	tests := []struct {
		key  string
		want bool
	}{
		{"Host", true},
		{"host", true},
		{"HOST", true},
		{"Upgrade", true},
		{"Connection", true},
		{"Sec-WebSocket-Key", true},
		{"sec-websocket-version", true},
		{"Sec-WebSocket-Protocol", true},
		{"Sec-WebSocket-Extensions", true},
		{"Content-Length", true},
		{"Authorization", false},
		{"Cookie", false},
		{"X-Custom", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isHandshakeHeader(tt.key); got != tt.want {
			t.Errorf("isHandshakeHeader(%q) = %v, want %v", tt.key, got, tt.want)
		}
	}
}

func TestTokenContains(t *testing.T) {
	tests := []struct {
		value string
		token string
		want  bool
	}{
		{"Upgrade", "upgrade", true},
		{"upgrade", "upgrade", true},
		{"keep-alive, Upgrade", "upgrade", true},
		{"Upgrade, keep-alive", "upgrade", true},
		{"  Upgrade  ", "upgrade", true},
		{"keep-alive", "upgrade", false},
		{"", "upgrade", false},
		{"upgraded", "upgrade", false},
		{"a,b,c", "b", true},
	}
	for _, tt := range tests {
		if got := tokenContains(tt.value, tt.token); got != tt.want {
			t.Errorf("tokenContains(%q, %q) = %v, want %v", tt.value, tt.token, got, tt.want)
		}
	}
}

func TestExpectedAcceptKnownVector(t *testing.T) {
	if got := expectedAccept("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("expectedAccept = %q, want RFC 6455 vector", got)
	}
}

func TestGenerateSecKeyIsRandomBase64(t *testing.T) {
	seen := make(map[string]bool)
	for range 32 {
		k, err := generateSecKey()
		if err != nil {
			t.Fatal(err)
		}
		if len(k) != 24 || !strings.HasSuffix(k, "==") {
			t.Fatalf("key %q is not 16-byte base64", k)
		}
		if seen[k] {
			t.Fatalf("duplicate key %q", k)
		}
		seen[k] = true
	}
}

func TestReadHandshakeBody(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"nil-safe empty", "", 0},
		{"short", "hello", 5},
		{"exactly 4096", strings.Repeat("x", 4096), 4096},
		{"truncated at 4096", strings.Repeat("x", 9000), 4096},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rc := readCloser{strings.NewReader(tt.body)}
			got := readHandshakeBody(rc)
			if len(got) != tt.want {
				t.Errorf("len = %d, want %d", len(got), tt.want)
			}
		})
	}
	if got := readHandshakeBody(nil); got != nil {
		t.Errorf("readHandshakeBody(nil) = %v, want nil", got)
	}
}

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

func TestDialRejectsUnhonourableClientWindowBits(t *testing.T) {
	addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
		accept := expectedAccept(req.Header.Get("Sec-WebSocket-Key"))
		resp := "HTTP/1.1 101 Switching Protocols\r\n" +
			"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + accept + "\r\n" +
			"Sec-WebSocket-Extensions: permessage-deflate; client_max_window_bits=9\r\n\r\n"
		_, _ = c.Write([]byte(resp))
	})
	res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{OfferDeflate: true})
	if !errors.Is(err, ErrWindowBits) {
		t.Fatalf("err = %v, want ErrWindowBits: compress/flate always emits 15-bit "+
			"back references, so a smaller window would silently corrupt what we send", err)
	}
	if res.Conn != nil {
		t.Error("Conn should be nil")
	}
}

func TestDialAcceptsFullClientWindowBits(t *testing.T) {
	for _, ext := range []string{
		"permessage-deflate",
		"permessage-deflate; client_max_window_bits",
		"permessage-deflate; client_max_window_bits=15",
		"permessage-deflate; server_max_window_bits=10",
	} {
		t.Run(ext, func(t *testing.T) {
			addr := startRawServer(t, func(c net.Conn, req *http.Request, br *bufio.Reader) {
				accept := expectedAccept(req.Header.Get("Sec-WebSocket-Key"))
				resp := "HTTP/1.1 101 Switching Protocols\r\n" +
					"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
					"Sec-WebSocket-Accept: " + accept + "\r\n" +
					"Sec-WebSocket-Extensions: " + ext + "\r\n\r\n"
				_, _ = c.Write([]byte(resp))
			})
			res, err := Dial(dialCtx(t), "ws://"+addr+"/", DialOptions{OfferDeflate: true})
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			_ = res.Conn.Close()
		})
	}
}

func startEchoServer(t *testing.T, opts UpgradeOptions) (addr string, stop func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go handleEcho(c, opts)
		}
	}()
	return l.Addr().String(), func() {
		_ = l.Close()
		wg.Wait()
	}
}

func handleEcho(c net.Conn, opts UpgradeOptions) {
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	res, err := Upgrade(c, br, req, opts)
	if err != nil {
		return
	}
	defer res.Conn.Close()
	for {
		op, payload, err := res.Conn.ReadMessage()
		if err != nil {
			return
		}
		switch op {
		case OpText, OpBinary:
			if err := res.Conn.WriteMessage(op, payload); err != nil {
				return
			}
		case OpPing:
			if err := res.Conn.WriteMessage(OpPong, payload); err != nil {
				return
			}
		case OpClose:
			_ = res.Conn.WriteMessage(OpClose, payload)
			return
		}
	}
}

func selfSignedCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

func startTLSEchoServer(t *testing.T, opts UpgradeOptions) (addr string, pool *x509.CertPool) {
	t.Helper()
	cert, pool := selfSignedCert(t)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				handleEcho(c, opts)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		wg.Wait()
	})
	return l.Addr().String(), pool
}

func TestDialTLSEcho(t *testing.T) {
	addr, pool := startTLSEchoServer(t, UpgradeOptions{})
	res, err := Dial(dialCtx(t), "wss://"+addr+"/", DialOptions{TLSConfig: &tls.Config{RootCAs: pool}})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	if err := res.Conn.WriteMessage(OpText, []byte("secure")); err != nil {
		t.Fatal(err)
	}
	op, p, err := res.Conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if op != OpText || string(p) != "secure" {
		t.Errorf("got op=%v %q, want TEXT \"secure\"", op, p)
	}
	if _, ok := res.Conn.Underlying().(*tls.Conn); !ok {
		t.Errorf("Underlying = %T, want *tls.Conn", res.Conn.Underlying())
	}
}

func TestDialTLSSchemeAliases(t *testing.T) {
	addr, pool := startTLSEchoServer(t, UpgradeOptions{})
	for _, scheme := range []string{"wss", "https", "WSS", "HTTPS"} {
		t.Run(scheme, func(t *testing.T) {
			res, err := Dial(dialCtx(t), scheme+"://"+addr+"/", DialOptions{TLSConfig: &tls.Config{RootCAs: pool}})
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			_ = res.Conn.Close()
		})
	}
}

func TestDialTLSDoesNotMutateCallerConfig(t *testing.T) {
	addr, pool := startTLSEchoServer(t, UpgradeOptions{})
	cfg := &tls.Config{RootCAs: pool}
	res, err := Dial(dialCtx(t), "wss://"+addr+"/", DialOptions{TLSConfig: cfg})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	if cfg.ServerName != "" {
		t.Errorf("caller's TLSConfig was mutated: ServerName = %q", cfg.ServerName)
	}
}

func TestDialTLSSetsServerNameFromHost(t *testing.T) {
	addr, pool := startTLSEchoServer(t, UpgradeOptions{})
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Dial(dialCtx(t), "wss://localhost:"+port+"/", DialOptions{TLSConfig: &tls.Config{RootCAs: pool}})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	state := res.Conn.Underlying().(*tls.Conn).ConnectionState()
	if state.ServerName != "localhost" {
		t.Errorf("negotiated ServerName = %q, want localhost", state.ServerName)
	}
}

func TestDialTLSHonoursExplicitServerName(t *testing.T) {
	addr, pool := startTLSEchoServer(t, UpgradeOptions{})
	cfg := &tls.Config{RootCAs: pool, ServerName: "localhost"}
	res, err := Dial(dialCtx(t), "wss://"+addr+"/", DialOptions{TLSConfig: cfg})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	state := res.Conn.Underlying().(*tls.Conn).ConnectionState()
	if state.ServerName != "localhost" {
		t.Errorf("ServerName = %q, want localhost", state.ServerName)
	}
}

func TestDialTLSUntrustedCertificate(t *testing.T) {
	addr, _ := startTLSEchoServer(t, UpgradeOptions{})
	res, err := Dial(dialCtx(t), "wss://"+addr+"/", DialOptions{})
	if err == nil {
		if res != nil && res.Conn != nil {
			_ = res.Conn.Close()
		}
		t.Fatal("expected certificate verification to fail")
	}
	if res != nil {
		t.Errorf("res = %+v, want nil", res)
	}
	var certErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	if !errors.As(err, &certErr) && !errors.As(err, &hostErr) {
		t.Logf("verification error (accepted): %v", err)
	}
}

func TestDialTLSInsecureSkipVerify(t *testing.T) {
	addr, _ := startTLSEchoServer(t, UpgradeOptions{})
	res, err := Dial(dialCtx(t), "wss://"+addr+"/",
		DialOptions{TLSConfig: &tls.Config{InsecureSkipVerify: true}})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	if err := res.Conn.WriteMessage(OpText, []byte("skip")); err != nil {
		t.Fatal(err)
	}
	_, p, err := res.Conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if string(p) != "skip" {
		t.Errorf("echo = %q", p)
	}
}

func TestDialTLSAgainstPlainServer(t *testing.T) {
	addr, stop := startEchoServer(t, UpgradeOptions{})
	defer stop()
	res, err := Dial(dialCtx(t), "wss://"+addr+"/",
		DialOptions{TLSConfig: &tls.Config{InsecureSkipVerify: true}, DialTimeout: 3 * time.Second})
	if err == nil {
		if res != nil && res.Conn != nil {
			_ = res.Conn.Close()
		}
		t.Fatal("expected TLS handshake failure against a plaintext server")
	}
}

func TestDialTLSDeflateNegotiated(t *testing.T) {
	addr, pool := startTLSEchoServer(t, UpgradeOptions{AcceptDeflate: true})
	res, err := Dial(dialCtx(t), "wss://"+addr+"/",
		DialOptions{TLSConfig: &tls.Config{RootCAs: pool}, OfferDeflate: true})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer res.Conn.Close()
	if !res.Extensions.Negotiated {
		t.Fatal("expected permessage-deflate to be negotiated over TLS")
	}
	payload := strings.Repeat("compress-me ", 500)
	if err := res.Conn.WriteMessage(OpText, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	_, got, err := res.Conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Error("deflate roundtrip over TLS mismatched")
	}
}

func TestDialIPv6LiteralWithoutPort(t *testing.T) {
	cases := []struct {
		target, addr, serverName string
		useTLS                   bool
	}{
		{"ws://[::1]/", "[::1]:80", "::1", false},
		{"wss://[::1]/chat", "[::1]:443", "::1", true},
		{"ws://[::1]:8080/", "[::1]:8080", "::1", false},
		{"wss://[2001:db8::7]:8443/", "[2001:db8::7]:8443", "2001:db8::7", true},
		{"ws://example.com/", "example.com:80", "example.com", false},
		{"wss://example.com/", "example.com:443", "example.com", true},
		{"https://example.com:444/", "example.com:444", "example.com", true},
		{"ws://127.0.0.1/", "127.0.0.1:80", "127.0.0.1", false},
	}
	for _, c := range cases {
		u, err := url.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		addr, name, useTLS, err := dialAddress(u)
		if err != nil {
			t.Errorf("dialAddress(%q): %v", c.target, err)
			continue
		}
		if addr != c.addr || name != c.serverName || useTLS != c.useTLS {
			t.Errorf("dialAddress(%q) = (%q, %q, %v), want (%q, %q, %v)", c.target, addr, name, useTLS, c.addr, c.serverName, c.useTLS)
		}
		if _, _, err := net.SplitHostPort(addr); err != nil {
			t.Errorf("dialAddress(%q) produced an undialable address %q: %v", c.target, addr, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, target := range []string{"ws://[::1]/", "wss://[::1]/"} {
		_, err := Dial(ctx, target, DialOptions{DialTimeout: time.Second})
		if err == nil || strings.Contains(err.Error(), "[[") || !errors.Is(err, context.Canceled) {
			t.Errorf("Dial(%q) with a cancelled context: err = %v, want only the cancellation", target, err)
		}
	}
}

func TestDialTLSOverIPv6LiteralVerifiesCertificateByIP(t *testing.T) {
	cert, pool := selfSignedCert(t)
	l, err := tls.Listen("tcp", "[::1]:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Skipf("no IPv6 loopback on this host: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go handleEcho(c, UpgradeOptions{})
		}
	}()
	res, err := Dial(dialCtx(t), "wss://"+l.Addr().String()+"/", DialOptions{TLSConfig: &tls.Config{RootCAs: pool}})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	_ = res.Conn.Close()
}

func TestDialTLSHandshakeHonoursDialTimeout(t *testing.T) {
	l := silentServer(t)
	type outcome struct {
		err     error
		elapsed time.Duration
	}
	done := make(chan outcome, 1)
	go func() {
		start := time.Now()
		res, err := Dial(context.Background(), "wss://"+l.Addr().String()+"/", DialOptions{DialTimeout: 200 * time.Millisecond})
		if res != nil && res.Conn != nil {
			_ = res.Conn.Close()
		}
		done <- outcome{err, time.Since(start)}
	}()
	select {
	case got := <-done:
		if got.err == nil {
			t.Fatal("a server that never answers the TLS handshake must produce an error")
		}
		var ne net.Error
		if !errors.As(got.err, &ne) || !ne.Timeout() {
			t.Errorf("err = %v, want a timeout", got.err)
		}
		if got.elapsed > 2*time.Second {
			t.Errorf("Dial returned after %v, want about 200ms", got.elapsed)
		}
	case <-time.After(3 * time.Second):
		_ = l.Close()
		t.Fatal("Dial still blocked in the TLS handshake 3s after a 200ms DialTimeout")
	}
}
