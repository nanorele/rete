package tlstap

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"rete/pkg/forward"
	"rete/pkg/har"
)

const testPageRef = "window"

type memRecorder struct {
	mu   sync.Mutex
	keys []string
	reqs map[string]*memRequest
}

type memRequest struct {
	entry   har.Entry
	started time.Time
	open    bool
}

func newMemRecorder() *memRecorder {
	return &memRecorder{reqs: map[string]*memRequest{}}
}

func (m *memRecorder) Begin(key string, e har.Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.reqs[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.reqs[key] = &memRequest{entry: e, started: time.Now(), open: true}
}

func (m *memRecorder) Update(key string, fn func(e *har.Entry)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.reqs[key]; r != nil && r.open {
		fn(&r.entry)
	}
}

func (m *memRecorder) End(key string, fn func(e *har.Entry)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.reqs[key]
	if r == nil || !r.open {
		return
	}
	r.open = false
	if r.entry.Time <= 0 {
		r.entry.Time = float64(time.Since(r.started).Nanoseconds())/1e6 + 0.001
	}
	if fn != nil {
		fn(&r.entry)
	}
}

func (m *memRecorder) Grow(string, int64) {}

func (m *memRecorder) WSFrame(key string, sent bool, opcode int, data string) {
	kind := "receive"
	if sent {
		kind = "send"
	}
	m.Update(key, func(e *har.Entry) {
		e.WebSocketMessages = append(e.WebSocketMessages, har.WSMessage{Type: kind, Opcode: opcode, Data: data})
	})
}

func (m *memRecorder) Drop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.reqs {
		r.open = false
	}
}

func (m *memRecorder) entries() []har.Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]har.Entry, 0, len(m.keys))
	for _, k := range m.keys {
		out = append(out, m.reqs[k].entry)
	}
	return out
}

type tapRig struct {
	rec    *memRecorder
	fwd    *forward.Forwarder
	tap    *Tap
	keylog *os.File
	mu     sync.Mutex
	pages  []string
}

func newTapRig(t *testing.T) *tapRig {
	t.Helper()
	fwd, err := forward.Start(forward.Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fwd.Close)
	path := filepath.Join(t.TempDir(), "keys.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	r := &tapRig{rec: newMemRecorder(), fwd: fwd, keylog: f}
	r.tap = New(r.rec, path, testPageRef, func(u string) {
		r.mu.Lock()
		r.pages = append(r.pages, u)
		r.mu.Unlock()
	})
	t.Cleanup(r.tap.Close)
	fwd.SetTap(r.tap)
	return r
}

func (r *tapRig) client(t *testing.T, srv *httptest.Server, cfg *tls.Config) *http.Client {
	t.Helper()
	proxy, _ := url.Parse("http://" + r.fwd.Addr())
	tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
	if srv != nil && srv.TLS != nil {
		pool := x509.NewCertPool()
		pool.AddCert(srv.Certificate())
		if cfg == nil {
			cfg = &tls.Config{}
		}
		cfg.RootCAs = pool
		cfg.KeyLogWriter = r.keylog
		tr.TLSClientConfig = cfg
		tr.ForceAttemptHTTP2 = srv.EnableHTTP2
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

func (r *tapRig) entries(t *testing.T, n int) []har.Entry {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var done []har.Entry
		for _, e := range r.rec.entries() {
			if e.Response.Status != 0 {
				done = append(done, e)
			}
		}
		if len(done) >= n {
			return done
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d finished entries recorded, want %d: %+v", len(done), n, r.rec.entries())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func findEntry(t *testing.T, es []har.Entry, method, suffix string) har.Entry {
	t.Helper()
	for _, e := range es {
		if e.Request.Method == method && strings.HasSuffix(e.Request.URL, suffix) {
			return e
		}
	}
	t.Fatalf("no %s …%s among %d entries", method, suffix, len(es))
	return har.Entry{}
}

func tapHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write(append([]byte("got:"), body...))
		return
	}
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	_, _ = z.Write([]byte(`{"hello":"world"}`))
	_ = z.Close()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Encoding", "gzip")
	_, _ = w.Write(buf.Bytes())
}

func doTap(t *testing.T, c *http.Client, method, u, body string, navigate bool) string {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		t.Fatal(err)
	}
	if navigate {
		req.Header.Set("Sec-Fetch-Dest", "document")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return string(out)
}

func checkTapPair(t *testing.T, r *tapRig, base, proto string) {
	t.Helper()
	es := r.entries(t, 2)
	get := findEntry(t, es, http.MethodGet, "/doc?q=1")
	if get.Response.Status != 200 || get.Response.Content.Text != `{"hello":"world"}` {
		t.Errorf("GET recorded as %d %q", get.Response.Status, get.Response.Content.Text)
	}
	if get.Request.URL != base+"/doc?q=1" || get.Response.HTTPVersion != proto || get.PageRef != testPageRef {
		t.Errorf("GET recorded as %s %s page %q", get.Request.URL, get.Response.HTTPVersion, get.PageRef)
	}
	if len(get.Request.QueryString) != 1 || get.Request.QueryString[0].Name != "q" {
		t.Errorf("query string = %+v", get.Request.QueryString)
	}
	post := findEntry(t, es, http.MethodPost, "/form")
	if post.Request.PostData.Text != "a=1&b=2" || post.Response.Content.Text != "got:a=1&b=2" {
		t.Errorf("POST recorded with body %q and answer %q", post.Request.PostData.Text, post.Response.Content.Text)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pages) != 1 || r.pages[0] != base+"/doc?q=1" {
		t.Errorf("navigations reported = %v", r.pages)
	}
}

func TestTapRecordsTLS13HTTP2(t *testing.T) {
	r := newTapRig(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(tapHandler))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	c := r.client(t, srv, &tls.Config{MinVersion: tls.VersionTLS13})
	if got := doTap(t, c, http.MethodGet, srv.URL+"/doc?q=1", "", true); got != `{"hello":"world"}` {
		t.Fatalf("the page went wrong through the tap: %q", got)
	}
	if got := doTap(t, c, http.MethodPost, srv.URL+"/form", "a=1&b=2", false); got != "got:a=1&b=2" {
		t.Fatalf("the form went wrong through the tap: %q", got)
	}
	checkTapPair(t, r, srv.URL, "h2")
}

func TestTapRecordsTLS12HTTP1(t *testing.T) {
	for _, tc := range []struct {
		name  string
		suite uint16
	}{
		{"aes-gcm", tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256},
		{"aes-256-gcm", tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384},
		{"chacha20", tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTapRig(t)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(tapHandler))
			srv.TLS = &tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tc.suite}, NextProtos: []string{"http/1.1"}}
			srv.StartTLS()
			t.Cleanup(srv.Close)
			c := r.client(t, srv, &tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tc.suite}})
			doTap(t, c, http.MethodGet, srv.URL+"/doc?q=1", "", true)
			doTap(t, c, http.MethodPost, srv.URL+"/form", "a=1&b=2", false)
			checkTapPair(t, r, srv.URL, "http/1.1")
		})
	}
}

func TestTapRecordsPlainHTTP(t *testing.T) {
	r := newTapRig(t)
	srv := httptest.NewServer(http.HandlerFunc(tapHandler))
	t.Cleanup(srv.Close)
	c := r.client(t, srv, nil)
	doTap(t, c, http.MethodGet, srv.URL+"/doc?q=1", "", true)
	doTap(t, c, http.MethodPost, srv.URL+"/form", "a=1&b=2", false)
	checkTapPair(t, r, srv.URL, "http/1.1")
}

func TestTapWithoutKeysKeepsTheConnectionWorking(t *testing.T) {
	r := newTapRig(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(tapHandler))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	c := r.client(t, srv, nil)
	c.Transport.(*http.Transport).TLSClientConfig.KeyLogWriter = nil
	for i := 0; i < 3; i++ {
		if got := doTap(t, c, http.MethodGet, srv.URL+"/doc", "", false); got != `{"hello":"world"}` {
			t.Fatalf("request %d went wrong without keys: %q", i, got)
		}
	}
	time.Sleep(200 * time.Millisecond)
	for _, e := range r.rec.entries() {
		if e.Response.Status != 0 {
			t.Fatalf("a request was recorded without its keys: %+v", e)
		}
	}
}

func TestTapStreamDropsOverflow(t *testing.T) {
	s := newTapStream()
	big := make([]byte, tapBacklog/2+1)
	_, _ = s.Write(big)
	_, _ = s.Write(big)
	if _, err := s.Read(make([]byte, 10)); err != errTapBroken {
		t.Fatalf("an overflowing stream read %v, want it broken", err)
	}
	if n, err := s.Write([]byte("x")); n != 1 || err != nil {
		t.Fatalf("a broken stream refused a write: %d %v", n, err)
	}
}
