package mitm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	pathForward   = "forward"
	pathIntercept = "intercept"
	pathReverse   = "reverse"
)

var exchangePaths = []string{pathForward, pathIntercept, pathReverse}

type exchangeRig struct {
	p        *Proxy
	client   *http.Client
	base     string
	upstream *httptest.Server
	dial     func(t *testing.T) (net.Conn, string)
}

func newExchangeRig(t *testing.T, kind string, handler http.Handler) *exchangeRig {
	t.Helper()
	rig := &exchangeRig{p: NewProxy(NewStore())}
	switch kind {
	case pathIntercept:
		rig.upstream = httptest.NewTLSServer(handler)
		ca, err := GenerateCA()
		if err != nil {
			t.Fatal(err)
		}
		rig.p.SetCA(ca)
		rig.p.SetIntercept(true)
		upstreamPool := x509.NewCertPool()
		upstreamPool.AddCert(rig.upstream.Certificate())
		interceptDialRoots = upstreamPool
		t.Cleanup(func() { interceptDialRoots = nil })
		clientPool := x509.NewCertPool()
		clientPool.AddCert(ca.Cert)
		if err := rig.p.Start("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		proxyURL, _ := url.Parse("http://" + rig.p.Addr())
		rig.client = &http.Client{Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		}}
		rig.base = rig.upstream.URL
		target := strings.TrimPrefix(rig.upstream.URL, "https://")
		rig.dial = func(t *testing.T) (net.Conn, string) {
			t.Helper()
			raw, err := net.Dial("tcp", rig.p.Addr())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = raw.Close() })
			_ = raw.SetDeadline(time.Now().Add(30 * time.Second))
			_, _ = io.WriteString(raw, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
			resp, err := http.ReadResponse(bufio.NewReader(raw), nil)
			if err != nil || resp.StatusCode != 200 {
				t.Fatalf("CONNECT failed: %v %v", resp, err)
			}
			conn := tls.Client(raw, &tls.Config{RootCAs: clientPool, ServerName: "127.0.0.1"})
			if err := conn.HandshakeContext(context.Background()); err != nil {
				t.Fatal(err)
			}
			return conn, "/"
		}
	case pathReverse:
		rig.upstream = httptest.NewServer(handler)
		upAddr := strings.TrimPrefix(rig.upstream.URL, "http://")
		if !rig.p.Targets.Add(&Target{Domain: "rev.example.com", Upstream: UpstreamManual, UpstreamAddr: upAddr}) {
			t.Fatal("add target failed")
		}
		if err := rig.p.Start("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		proxyAddr := rig.p.Addr()
		rig.client = &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, network, proxyAddr)
			},
		}}
		rig.base = "http://rev.example.com"
		rig.dial = func(t *testing.T) (net.Conn, string) {
			t.Helper()
			c, err := net.Dial("tcp", proxyAddr)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Close() })
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			return c, "/"
		}
	default:
		rig.upstream = httptest.NewServer(handler)
		if err := rig.p.Start("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		proxyURL, _ := url.Parse("http://" + rig.p.Addr())
		rig.client = &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
		rig.base = rig.upstream.URL
		rig.dial = func(t *testing.T) (net.Conn, string) {
			t.Helper()
			c, err := net.Dial("tcp", rig.p.Addr())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Close() })
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			return c, rig.upstream.URL + "/"
		}
	}
	rig.client.Timeout = 30 * time.Second
	t.Cleanup(func() {
		rig.client.CloseIdleConnections()
		rig.p.Stop()
		rig.upstream.CloseClientConnections()
		rig.upstream.Close()
	})
	return rig
}

func (r *exchangeRig) hostHeader() string {
	if strings.HasPrefix(r.base, "http://rev.") {
		return "rev.example.com"
	}
	u, _ := url.Parse(r.base)
	return u.Host
}

func (r *exchangeRig) httpFlow(t *testing.T, done func(*Flow) bool) *Flow {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, f := range r.p.Store.Snapshot() {
			if f.Kind == FlowHTTP && done(f) {
				return f
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no matching HTTP flow among %d flows", r.p.Store.Len())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func setForwardCap(t *testing.T, n int64) {
	t.Helper()
	prev := maxBodyForward
	maxBodyForward = n
	t.Cleanup(func() { maxBodyForward = prev })
}

func patternBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i>>8)
	}
	return b
}

func digestHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := sha256.New()
		n, _ := io.Copy(h, r.Body)
		_, _ = io.WriteString(w, strconv.FormatInt(n, 10)+" "+hex.EncodeToString(h.Sum(nil)))
	})
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return strconv.Itoa(len(b)) + " " + hex.EncodeToString(sum[:])
}

func TestForwardBodyNotTruncatedByCaptureLimit(t *testing.T) {
	payload := patternBytes(3 << 20)
	for _, kind := range exchangePaths {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, digestHandler())
			resp, err := rig.client.Post(rig.base+"/upload", "application/octet-stream", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			got, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if string(got) != digestOf(payload) {
				t.Fatalf("upstream received %q, want %q", got, digestOf(payload))
			}
			f := rig.httpFlow(t, func(f *Flow) bool { return f.StatusCode != 0 })
			if len(f.ReqBody) != maxCaptureBody || !bytes.Equal(f.ReqBody, payload[:maxCaptureBody]) {
				t.Errorf("history keeps the first MiB, got %d bytes", len(f.ReqBody))
			}
			if f.ReqSize != int64(len(payload)) {
				t.Errorf("ReqSize = %d, want the real size %d", f.ReqSize, len(payload))
			}
		})
	}
}

func TestRequestBodyBeyondForwardCapIsStreamed(t *testing.T) {
	setForwardCap(t, 256<<10)
	payload := patternBytes(3 << 20)
	for _, kind := range exchangePaths {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, digestHandler())
			rig.p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRRequest, Area: MRBody, Pattern: "never-present", Replacement: "x"})
			resp, err := rig.client.Post(rig.base+"/upload", "application/octet-stream", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			got, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if string(got) != digestOf(payload) {
				t.Fatalf("upstream received %q, want %q", got, digestOf(payload))
			}
			f := rig.httpFlow(t, func(f *Flow) bool { return f.StatusCode != 0 && f.ReqSize == int64(len(payload)) })
			if !f.BodyRulesSkipped {
				t.Error("a body larger than the buffering cap must be flagged as passed through untouched")
			}
			if len(f.ReqBody) > maxCaptureBody {
				t.Errorf("captured %d bytes, cap is %d", len(f.ReqBody), maxCaptureBody)
			}
		})
	}
}

func TestRequestBodyReadErrorNotForwarded(t *testing.T) {
	for _, kind := range []string{pathForward, pathReverse} {
		t.Run(kind, func(t *testing.T) {
			var hits atomic.Int32
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
			}))
			c, target := rig.dial(t)
			_, _ = io.WriteString(c, "POST "+target+"upload HTTP/1.1\r\nHost: "+rig.hostHeader()+
				"\r\nContent-Length: 1000\r\n\r\n"+strings.Repeat("a", 100))
			_ = c.(*net.TCPConn).CloseWrite()
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusBadRequest {
					t.Errorf("status = %d, want 400 for a body that ended early", resp.StatusCode)
				}
			}
			f := rig.httpFlow(t, func(f *Flow) bool { return !f.Ended.IsZero() })
			if f.Error == "" {
				t.Errorf("the flow must record the broken request body: %+v", f)
			}
			if n := hits.Load(); n != 0 {
				t.Fatalf("a partial request body was forwarded to the upstream %d time(s)", n)
			}
		})
	}
}

func bigBodyHandler(body []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	})
}

func TestResponseLargerThanForwardCapStreamsFully(t *testing.T) {
	setForwardCap(t, 256<<10)
	body := patternBytes(1<<20 + 512)
	for _, kind := range exchangePaths {
		for _, rules := range []bool{false, true} {
			name := kind + "/plain"
			if rules {
				name = kind + "/with-body-rule"
			}
			t.Run(name, func(t *testing.T) {
				rig := newExchangeRig(t, kind, bigBodyHandler(body))
				if rules {
					rig.p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "never-present", Replacement: "x"})
				}
				resp, err := rig.client.Get(rig.base + "/big")
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if err != nil || !bytes.Equal(got, body) {
					t.Fatalf("client got %d bytes (err %v), want all %d", len(got), err, len(body))
				}
				f := rig.httpFlow(t, func(f *Flow) bool { return f.RespSize == int64(len(body)) })
				if len(f.RespBody) != maxCaptureBody {
					t.Errorf("captured %d bytes, want the first MiB", len(f.RespBody))
				}
				if f.BodyRulesSkipped != rules {
					t.Errorf("BodyRulesSkipped = %v, want %v", f.BodyRulesSkipped, rules)
				}
			})
		}
	}
}

func abortingHandler(declared, sent int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, bw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_, _ = bw.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nContent-Length: " +
			strconv.Itoa(declared) + "\r\n\r\n")
		_, _ = bw.Write(bytes.Repeat([]byte("z"), sent))
		_ = bw.Flush()
		_ = c.Close()
	})
}

func TestUpstreamAbortPropagatesToClient(t *testing.T) {
	const declared, sent = 2 << 20, 1 << 20
	for _, kind := range exchangePaths {
		for _, rules := range []bool{false, true} {
			name := kind + "/streamed"
			if rules {
				name = kind + "/buffered"
			}
			t.Run(name, func(t *testing.T) {
				rig := newExchangeRig(t, kind, abortingHandler(declared, sent))
				if rules {
					rig.p.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRBody, Pattern: "never-present", Replacement: "x"})
				}
				resp, err := rig.client.Get(rig.base + "/file")
				if err == nil {
					var got []byte
					got, err = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					if err == nil && resp.StatusCode == http.StatusOK {
						t.Fatalf("the client received a clean 200 with %d of %d bytes", len(got), declared)
					}
				}
				f := rig.httpFlow(t, func(f *Flow) bool { return !f.Ended.IsZero() })
				if f.Error == "" {
					t.Errorf("the flow must record the aborted upstream body: status=%q size=%d", f.Status, f.RespSize)
				}
			})
		}
	}
}

func TestSlowBodyNotCutByClientTimeout(t *testing.T) {
	const half = 64 << 10
	for _, kind := range []string{pathForward, pathReverse} {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(2*half))
				_, _ = w.Write(bytes.Repeat([]byte("a"), half))
				w.(http.Flusher).Flush()
				time.Sleep(1200 * time.Millisecond)
				_, _ = w.Write(bytes.Repeat([]byte("b"), half))
			}))
			resp, err := rig.client.Get(rig.base + "/slow")
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil || len(got) != 2*half {
				t.Fatalf("a slow download was cut: %d of %d bytes, err %v", len(got), 2*half, err)
			}
			if cl := newUpstreamClient(&http.Transport{}); cl.Timeout != 0 {
				t.Errorf("the upstream client must not limit the whole exchange, Timeout = %v", cl.Timeout)
			}
		})
	}
}

func TestSSEPassesThroughIncrementally(t *testing.T) {
	for _, kind := range exchangePaths {
		t.Run(kind, func(t *testing.T) {
			release := make(chan struct{})
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: first\n\n")
				w.(http.Flusher).Flush()
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				_, _ = io.WriteString(w, "data: second\n\n")
			}))
			type result struct {
				line string
				err  error
			}
			first := make(chan result, 1)
			rest := make(chan result, 1)
			go func() {
				resp, err := rig.client.Get(rig.base + "/events")
				if err != nil {
					first <- result{err: err}
					return
				}
				defer resp.Body.Close()
				br := bufio.NewReader(resp.Body)
				line, err := br.ReadString('\n')
				first <- result{line: line, err: err}
				tail, err := io.ReadAll(br)
				rest <- result{line: string(tail), err: err}
			}()
			select {
			case r := <-first:
				if r.err != nil || r.line != "data: first\n" {
					t.Fatalf("first event = %q, err %v", r.line, r.err)
				}
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("the first event did not reach the client while the stream was still open")
			}
			f := rig.httpFlow(t, func(f *Flow) bool { return f.StatusCode == 200 })
			if !f.Ended.IsZero() {
				t.Error("the flow must stay live while the stream is open")
			}
			close(release)
			select {
			case r := <-rest:
				if r.err != nil || !strings.Contains(r.line, "data: second") {
					t.Fatalf("rest of the stream = %q, err %v", r.line, r.err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the stream never completed")
			}
			done := rig.httpFlow(t, func(f *Flow) bool { return !f.Ended.IsZero() })
			if string(done.RespBody) != "data: first\n\ndata: second\n\n" {
				t.Errorf("captured stream = %q", done.RespBody)
			}
		})
	}
}

func TestHTTPProxyKeepAliveOrConnectionClose(t *testing.T) {
	for _, kind := range []string{pathForward, pathReverse} {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				_, _ = io.WriteString(w, "echo:"+string(body))
			}))
			c, target := rig.dial(t)
			_, _ = io.WriteString(c, "GET "+target+"one HTTP/1.1\r\nHost: "+rig.hostHeader()+"\r\n\r\n")
			br := bufio.NewReader(c)
			resp, err := http.ReadResponse(br, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if !resp.Close {
				_, _ = io.WriteString(c, "GET "+target+"two HTTP/1.1\r\nHost: "+rig.hostHeader()+"\r\n\r\n")
				second, err := http.ReadResponse(br, nil)
				if err != nil {
					t.Fatalf("the response did not announce Connection: close, yet the connection was closed: %v", err)
				}
				_ = second.Body.Close()
			}
			for i := 0; i < 5; i++ {
				resp, err := rig.client.Post(rig.base+"/p", "text/plain", strings.NewReader("n"+strconv.Itoa(i)))
				if err != nil {
					t.Fatalf("POST %d through a reused client failed: %v", i, err)
				}
				got, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if string(got) != "echo:n"+strconv.Itoa(i) {
					t.Fatalf("POST %d body = %q", i, got)
				}
				time.Sleep(30 * time.Millisecond)
			}
		})
	}
}

func holdResponses(p *Proxy) {
	p.Manual.SetOn(true)
	p.Manual.SetInterceptResponses(true)
	p.IRules.Add(HeldRequest, InterceptCond{Enabled: true, Field: CondHost, Value: "never.example"})
}

func awaitHeld(t *testing.T, p *Proxy) *Held {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if q := p.Manual.Queue(); len(q) > 0 {
			return q[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("nothing was held")
	return nil
}

func TestResponseDropSends403OnPlainHTTP(t *testing.T) {
	for _, kind := range exchangePaths {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "secret")
			}))
			holdResponses(rig.p)
			type result struct {
				code int
				err  error
			}
			res := make(chan result, 1)
			go func() {
				resp, err := rig.client.Get(rig.base + "/x")
				if err != nil {
					res <- result{err: err}
					return
				}
				_ = resp.Body.Close()
				res <- result{code: resp.StatusCode}
			}()
			rig.p.Manual.Drop(awaitHeld(t, rig.p).ID)
			r := <-res
			if r.err != nil {
				t.Fatalf("a dropped response left the client without any reply: %v", r.err)
			}
			if r.code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", r.code)
			}
			f := rig.httpFlow(t, func(f *Flow) bool { return !f.Ended.IsZero() })
			if f.Error != "response dropped" {
				t.Errorf("flow error = %q", f.Error)
			}
		})
	}
}

func TestEditedStatusCodeRecordedInFlow(t *testing.T) {
	for _, kind := range exchangePaths {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "fine")
			}))
			holdResponses(rig.p)
			code := make(chan int, 1)
			go func() {
				resp, err := rig.client.Get(rig.base + "/x")
				if err != nil {
					code <- -1
					return
				}
				_ = resp.Body.Close()
				code <- resp.StatusCode
			}()
			h := awaitHeld(t, rig.p)
			edited := bytes.Replace(h.Raw, []byte("200 OK"), []byte("500 Internal Server Error"), 1)
			if bytes.Equal(edited, h.Raw) {
				t.Fatalf("held response has no 200 status line: %q", h.Raw)
			}
			rig.p.Manual.Forward(h.ID, edited)
			if got := <-code; got != 500 {
				t.Fatalf("client status = %d, want the edited 500", got)
			}
			f := rig.httpFlow(t, func(f *Flow) bool { return !f.Ended.IsZero() })
			if f.StatusCode != 500 || !strings.HasPrefix(f.Status, "500") {
				t.Fatalf("history shows %d %q, want the status the client received", f.StatusCode, f.Status)
			}
		})
	}
}

func TestBodilessResponsesKeepTheirFraming(t *testing.T) {
	for _, kind := range exchangePaths {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/none":
					w.WriteHeader(http.StatusNoContent)
				case "/cached":
					w.Header().Set("ETag", `"v1"`)
					w.WriteHeader(http.StatusNotModified)
				default:
					w.Header().Set("Content-Length", "1234")
					if r.Method != http.MethodHead {
						_, _ = w.Write(bytes.Repeat([]byte("h"), 1234))
					}
				}
			}))
			resp, err := rig.client.Head(rig.base + "/doc")
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != 200 || resp.ContentLength != 1234 {
				t.Errorf("HEAD: status %d, Content-Length %d; want 200 and 1234", resp.StatusCode, resp.ContentLength)
			}
			for path, want := range map[string]int{"/none": 204, "/cached": 304} {
				resp, err := rig.client.Get(rig.base + path)
				if err != nil {
					t.Fatalf("GET %s: %v", path, err)
				}
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != want || len(body) != 0 {
					t.Errorf("GET %s: status %d with %d body bytes, want %d and none", path, resp.StatusCode, len(body), want)
				}
			}
		})
	}
}

func TestChunkedUpstreamBodyIsRelayedWhole(t *testing.T) {
	body := patternBytes(300 << 10)
	for _, kind := range exchangePaths {
		t.Run(kind, func(t *testing.T) {
			rig := newExchangeRig(t, kind, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for off := 0; off < len(body); off += 50 << 10 {
					_, _ = w.Write(body[off : off+50<<10])
					w.(http.Flusher).Flush()
				}
			}))
			for i := 0; i < 2; i++ {
				resp, err := rig.client.Get(rig.base + "/chunks")
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if err != nil || !bytes.Equal(got, body) {
					t.Fatalf("request %d: client got %d bytes (err %v), want %d", i, len(got), err, len(body))
				}
			}
		})
	}
}

func TestInterceptedConnectionServesSeveralRequests(t *testing.T) {
	rig := newExchangeRig(t, pathIntercept, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			_, _ = io.WriteString(w, "part-one ")
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, "part-two")
			return
		}
		_, _ = io.WriteString(w, "plain:"+r.URL.Path)
	}))
	c, _ := rig.dial(t)
	br := bufio.NewReader(c)
	for _, path := range []string{"/a", "/stream", "/b"} {
		_, _ = io.WriteString(c, "GET "+path+" HTTP/1.1\r\nHost: "+rig.hostHeader()+"\r\n\r\n")
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatalf("GET %s on a kept-alive tunnel: %v", path, err)
		}
		got, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		want := "plain:" + path
		if path == "/stream" {
			want = "part-one part-two"
		}
		if err != nil || string(got) != want {
			t.Fatalf("GET %s body = %q, err %v", path, got, err)
		}
	}
}
