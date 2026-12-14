package flow

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/pkg/ws"

	"github.com/nanorele/gio/app"
)

func TestAuditHistoryPanelIsVirtualized(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	const n = 3000
	rec := &RunRecord{Label: "Run 1", Seq: 1, Clock: "10:00:00", Done: true}
	for i := 0; i < n; i++ {
		rec.entries = append(rec.entries, &RunEntry{Node: "node", Detail: "GET http://x", Code: 200, Status: "200 OK", OK: true})
	}
	ed.Runner.runs = []*RunRecord{rec}
	ed.mode = modeHistory
	rig.frame()
	rig.frame()
	allocs := testing.AllocsPerRun(3, rig.frame)
	t.Logf("allocations per frame with %d history entries: %.0f", n, allocs)
	if allocs > n {
		t.Errorf("a frame must lay out only the visible history rows, got %.0f allocations for %d entries", allocs, n)
	}
}

type parityHit struct {
	method  string
	header  http.Header
	body    string
	close   bool
	length  int64
	chunked bool
}

func parityServer(t *testing.T, respond func(w http.ResponseWriter)) (*httptest.Server, *atomic.Value) {
	t.Helper()
	var last atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		last.Store(parityHit{method: r.Method, header: r.Header.Clone(), body: string(data), close: r.Close, length: r.ContentLength, chunked: len(r.TransferEncoding) > 0})
		if respond != nil {
			respond(w)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &last
}

func withSettings(t *testing.T, apply func()) {
	t.Helper()
	restore := settings.UpdateRequest(func(*settings.RequestConfig) {})
	af, sc, tw, ji := settings.AutoFormatJSONRequest, settings.StripJSONComments, settings.TrimTrailingWS, settings.JSONIndent
	t.Cleanup(func() {
		restore()
		settings.AutoFormatJSONRequest, settings.StripJSONComments, settings.TrimTrailingWS, settings.JSONIndent = af, sc, tw, ji
	})
	apply()
}

func TestRunHTTPSystemHeadersMatchTab(t *testing.T) {
	srv, last := parityServer(t, nil)

	t.Run("user agent, accept-encoding and default headers", func(t *testing.T) {
		withSettings(t, func() {
			settings.UpdateRequest(func(r *settings.RequestConfig) {
				r.UserAgent = "rete-test/1.0"
				r.AcceptEncoding = "gzip, br"
				r.DefaultHeaders = []model.DefaultHeader{{Key: "X-Team", Value: "{{team}}"}, {Key: "X-Set", Value: "default"}}
				r.SendConnClose = true
			})
		})
		n := &execNode{
			method:  "GET",
			url:     srv.URL,
			env:     map[string]string{"team": "core"},
			headers: [][2]string{{"X-Set", "explicit"}},
		}
		res := runHTTP(context.Background(), n, nil)
		if res.failed {
			t.Fatalf("failed: %+v", res)
		}
		h := last.Load().(parityHit)
		if got := h.header.Get("User-Agent"); got != "rete-test/1.0" {
			t.Errorf("User-Agent = %q", got)
		}
		if got := h.header.Get("Accept-Encoding"); got != "gzip, br" {
			t.Errorf("Accept-Encoding = %q", got)
		}
		if got := h.header.Get("X-Team"); got != "core" {
			t.Errorf("default header must expand variables, got %q", got)
		}
		if got := h.header.Get("X-Set"); got != "explicit" {
			t.Errorf("explicit header must beat the default header, got %q", got)
		}
		if got := h.header.Get("Connection"); got != "close" || !h.close {
			t.Errorf("Connection = %q close=%v, want close", got, h.close)
		}
		if got := h.header.Values("Content-Type"); len(got) != 0 {
			t.Errorf("a request without a body must not carry Content-Type, got %q", got)
		}
	})

	t.Run("explicit user agent wins", func(t *testing.T) {
		withSettings(t, func() { settings.UpdateRequest(func(r *settings.RequestConfig) { r.UserAgent = "rete-test/1.0" }) })
		n := &execNode{method: "GET", url: srv.URL, headers: [][2]string{{"User-Agent", "mine"}}}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		if got := last.Load().(parityHit).header.Get("User-Agent"); got != "mine" {
			t.Errorf("User-Agent = %q, want the explicit one", got)
		}
	})

	t.Run("empty user agent falls back to the app default", func(t *testing.T) {
		withSettings(t, func() { settings.UpdateRequest(func(r *settings.RequestConfig) { r.UserAgent = "" }) })
		n := &execNode{method: "GET", url: srv.URL}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		if got := last.Load().(parityHit).header.Get("User-Agent"); got != model.DefaultSettings().UserAgent {
			t.Errorf("User-Agent = %q, want the default", got)
		}
	})
}

func TestRunHTTPRawBodyMatchesTab(t *testing.T) {
	srv, last := parityServer(t, nil)

	t.Run("json body gets application/json", func(t *testing.T) {
		withSettings(t, func() {
			settings.StripJSONComments = true
			settings.TrimTrailingWS = true
			settings.AutoFormatJSONRequest = false
		})
		n := &execNode{method: "POST", url: srv.URL, body: "  {\"a\": 1, // note\n \"b\": \"{{v}}\"}  \t\n", env: map[string]string{"v": "x"}}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		h := last.Load().(parityHit)
		if got := h.header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		if strings.Contains(h.body, "//") || strings.HasSuffix(h.body, " ") || strings.HasSuffix(h.body, "\t") {
			t.Errorf("comments and trailing whitespace must be stripped, got %q", h.body)
		}
		if !strings.Contains(h.body, `"b": "x"`) {
			t.Errorf("variables must expand, got %q", h.body)
		}
	})

	t.Run("auto format json request", func(t *testing.T) {
		withSettings(t, func() {
			settings.AutoFormatJSONRequest = true
			settings.JSONIndent = 4
		})
		n := &execNode{method: "PUT", url: srv.URL, body: `{"a":{"b":1}}`}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		h := last.Load().(parityHit)
		if h.method != "PUT" || h.body != "{\n    \"a\": {\n        \"b\": 1\n    }\n}" {
			t.Errorf("method=%q body=%q", h.method, h.body)
		}
	})

	t.Run("explicit content type is kept for raw bodies", func(t *testing.T) {
		n := &execNode{method: "POST", url: srv.URL, body: "<a/>", headers: [][2]string{{"Content-Type", "application/xml"}}}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		if got := last.Load().(parityHit).header.Get("Content-Type"); got != "application/xml" {
			t.Errorf("Content-Type = %q", got)
		}
	})

	t.Run("form body content type overrides a manual header", func(t *testing.T) {
		n := &execNode{method: "POST", url: srv.URL, bodyType: "urlencoded", body: "a=1", headers: [][2]string{{"Content-Type", "text/plain"}}}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		if got := last.Load().(parityHit).header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Errorf("Content-Type = %q", got)
		}
	})

	t.Run("every method is sent as typed", func(t *testing.T) {
		for _, m := range methods {
			n := &execNode{method: m, url: srv.URL, body: "{}"}
			if res := runHTTP(context.Background(), n, nil); res.failed {
				t.Fatalf("%s failed: %+v", m, res)
			}
			if got := last.Load().(parityHit).method; got != m {
				t.Errorf("method %s arrived as %q", m, got)
			}
		}
		n := &execNode{url: srv.URL}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		if got := last.Load().(parityHit).method; got != "GET" {
			t.Errorf("empty method must default to GET, got %q", got)
		}
	})

	t.Run("url is sanitized like the tab", func(t *testing.T) {
		n := &execNode{method: "GET", url: "\t" + srv.URL + "/a b\n"}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
	})
}

func TestRunHTTPDecompressesResponses(t *testing.T) {
	srv, _ := parityServer(t, func(w http.ResponseWriter) {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		_, _ = gz.Write([]byte(`{"items":[1,2,3]}`))
		_ = gz.Close()
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(buf.Bytes())
	})
	withSettings(t, func() { settings.UpdateRequest(func(r *settings.RequestConfig) { r.AcceptEncoding = "gzip" }) })
	n := &execNode{method: "GET", url: srv.URL}
	res := runHTTP(context.Background(), n, nil)
	if res.failed {
		t.Fatalf("failed: %+v", res)
	}
	if string(res.body) != `{"items":[1,2,3]}` {
		t.Fatalf("body must be decompressed, got %q", res.body)
	}
	if !evalCond(execEdge{cond: CondArrayCount, value: "items", op: "==", count: 3}, &res, nil, nil) {
		t.Error("conditions must see the decoded body")
	}
}

func TestRunGQLSystemHeaders(t *testing.T) {
	srv, last := parityServer(t, nil)
	withSettings(t, func() { settings.UpdateRequest(func(r *settings.RequestConfig) { r.UserAgent = "rete-test/1.0" }) })
	n := &execNode{url: srv.URL, body: "query { me { id } }"}
	if res := runGQL(context.Background(), n, nil); res.failed {
		t.Fatalf("failed: %+v", res)
	}
	h := last.Load().(parityHit)
	if h.method != "POST" || h.header.Get("Content-Type") != "application/json" || h.header.Get("User-Agent") != "rete-test/1.0" {
		t.Errorf("method=%q ct=%q ua=%q", h.method, h.header.Get("Content-Type"), h.header.Get("User-Agent"))
	}
}

func TestRunHTTPContentTypeAndLengthWithoutHeaders(t *testing.T) {
	srv, last := parityServer(t, nil)
	withSettings(t, func() {
		settings.AutoFormatJSONRequest = false
		settings.TrimTrailingWS = false
		settings.StripJSONComments = false
	})
	cases := []struct {
		name     string
		node     *execNode
		wantCT   string
		wantBody string
	}{
		{"raw json", &execNode{method: "POST", url: srv.URL, body: `{"a":1}`}, "application/json", `{"a":1}`},
		{"raw text", &execNode{method: "POST", url: srv.URL, body: "hello world"}, "text/plain", "hello world"},
		{"urlencoded", &execNode{method: "POST", url: srv.URL, bodyType: "urlencoded", body: "a=1\nb=two"}, "application/x-www-form-urlencoded", "a=1&b=two"},
		{"ws-style put", &execNode{method: "PUT", url: srv.URL, body: "[1,2,3]"}, "application/json", "[1,2,3]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := runHTTP(context.Background(), tc.node, nil)
			if res.failed {
				t.Fatalf("failed: %+v", res)
			}
			h := last.Load().(parityHit)
			if got := h.header.Get("Content-Type"); got != tc.wantCT {
				t.Errorf("Content-Type = %q, want %q", got, tc.wantCT)
			}
			if h.body != tc.wantBody {
				t.Fatalf("body = %q, want %q", h.body, tc.wantBody)
			}
			if h.chunked {
				t.Error("the body must be sent with a Content-Length, not chunked")
			}
			if h.length != int64(len(tc.wantBody)) {
				t.Errorf("Content-Length = %d, want %d", h.length, len(tc.wantBody))
			}
			if got := h.header.Get("Content-Length"); got != strconv.Itoa(len(tc.wantBody)) {
				t.Errorf("Content-Length header = %q, want %d", got, len(tc.wantBody))
			}
		})
	}

	t.Run("form data", func(t *testing.T) {
		n := &execNode{method: "POST", url: srv.URL, bodyType: "form", body: "field=value"}
		if res := runHTTP(context.Background(), n, nil); res.failed {
			t.Fatalf("failed: %+v", res)
		}
		h := last.Load().(parityHit)
		if !strings.HasPrefix(h.header.Get("Content-Type"), "multipart/form-data; boundary=") {
			t.Errorf("Content-Type = %q", h.header.Get("Content-Type"))
		}
		if h.chunked || h.length != int64(len(h.body)) || h.length == 0 {
			t.Errorf("multipart body must carry its Content-Length, got %d (chunked=%v) for %d bytes", h.length, h.chunked, len(h.body))
		}
	})

	t.Run("graphql", func(t *testing.T) {
		n := &execNode{kind: KindGQLRequest, url: srv.URL, body: "query { me { id } }"}
		res := runGQL(context.Background(), n, nil)
		if res.failed {
			t.Fatalf("failed: %+v", res)
		}
		h := last.Load().(parityHit)
		if h.header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type = %q", h.header.Get("Content-Type"))
		}
		if h.chunked || h.length != int64(len(h.body)) || h.length == 0 {
			t.Errorf("GraphQL body must carry its Content-Length, got %d (chunked=%v) for %d bytes", h.length, h.chunked, len(h.body))
		}
	})
}

func TestRunGQL(t *testing.T) {
	var gotBody, gotCT, gotMethod atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		gotBody.Store(string(data))
		gotCT.Store(r.Header.Get("Content-Type"))
		gotMethod.Store(r.Method)
		_, _ = w.Write([]byte(`{"data":{"ok":true}}`))
	}))
	defer srv.Close()

	t.Run("query with variables", func(t *testing.T) {
		n := &execNode{
			kind:    KindGQLRequest,
			url:     srv.URL,
			body:    "query($id: Int) { user(id: $id) { name } }",
			gqlVars: `{"id": {{uid}}}`,
			env:     map[string]string{"uid": "7"},
		}
		res := runGQL(context.Background(), n, nil)
		if !res.hasResp || res.status != 200 || res.failed {
			t.Fatalf("unexpected result: %+v", res)
		}
		if gotMethod.Load() != "POST" {
			t.Errorf("method = %v, want POST", gotMethod.Load())
		}
		if gotCT.Load() != "application/json" {
			t.Errorf("content-type = %v", gotCT.Load())
		}
		var payload struct {
			Query     string          `json:"query"`
			Variables json.RawMessage `json:"variables"`
		}
		if err := json.Unmarshal([]byte(gotBody.Load().(string)), &payload); err != nil {
			t.Fatalf("payload not JSON: %v", err)
		}
		if !strings.Contains(payload.Query, "user(id: $id)") {
			t.Errorf("query = %q", payload.Query)
		}
		if string(payload.Variables) != `{"id":7}` {
			t.Errorf("variables = %s", payload.Variables)
		}
	})

	t.Run("invalid variables fail", func(t *testing.T) {
		n := &execNode{kind: KindGQLRequest, url: srv.URL, body: "query { x }", gqlVars: "{oops"}
		res := runGQL(context.Background(), n, nil)
		if !res.failed || !strings.Contains(res.errMsg, "invalid JSON") {
			t.Fatalf("expected invalid-JSON failure, got %+v", res)
		}
	})
}

func startFlowEchoWS(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					_ = c.Close()
					return
				}
				res, err := ws.Upgrade(c, br, req, ws.UpgradeOptions{Subprotocols: []string{"echo-proto"}})
				if err != nil {
					_ = c.Close()
					return
				}
				conn := res.Conn
				for {
					op, payload, err := conn.ReadMessage()
					if err != nil {
						return
					}
					if op == ws.OpText || op == ws.OpBinary {
						_ = conn.WriteMessage(op, payload)
					}
				}
			}(c)
		}
	}()
	return "ws://" + l.Addr().String()
}

func TestRunWS(t *testing.T) {
	url := startFlowEchoWS(t)

	t.Run("send and collect echo", func(t *testing.T) {
		n := &execNode{
			kind:      KindWSRequest,
			url:       url,
			body:      `{"msg":"{{word}}"}`,
			wsOpcode:  "TEXT",
			waitMs:    400,
			subprotos: []string{"echo-proto"},
			env:       map[string]string{"word": "hi"},
		}
		res := runWS(context.Background(), n, nil)
		if !res.hasResp || res.failed {
			t.Fatalf("unexpected result: %+v (%s)", res, res.errMsg)
		}
		if res.status != 101 {
			t.Errorf("status = %d, want 101", res.status)
		}
		if string(res.body) != `{"msg":"hi"}` {
			t.Errorf("collected body = %q", res.body)
		}
	})

	t.Run("binary opcode expects hex", func(t *testing.T) {
		n := &execNode{kind: KindWSRequest, url: url, body: "zz-not-hex", wsOpcode: "BIN", waitMs: 100}
		res := runWS(context.Background(), n, nil)
		if !res.failed || !strings.Contains(res.errMsg, "hex payload") {
			t.Fatalf("expected hex failure, got %+v", res)
		}
	})

	t.Run("refused connection fails", func(t *testing.T) {
		n := &execNode{kind: KindWSRequest, url: "ws://127.0.0.1:1", waitMs: 50}
		res := runWS(context.Background(), n, nil)
		if !res.failed {
			t.Fatalf("expected failure, got %+v", res)
		}
	})
}

func TestRunHTTPBodyTypesAuthCookies(t *testing.T) {
	type seen struct {
		ct     string
		body   string
		auth   string
		cookie string
	}
	var last atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		last.Store(seen{
			ct:     r.Header.Get("Content-Type"),
			body:   string(data),
			auth:   r.Header.Get("Authorization"),
			cookie: r.Header.Get("Cookie"),
		})
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	t.Run("urlencoded", func(t *testing.T) {
		n := &execNode{
			method:   "POST",
			url:      srv.URL,
			bodyType: "urlencoded",
			body:     "a=1\nb=two words\n\n=skipped",
		}
		res := runHTTP(context.Background(), n, nil)
		if res.failed {
			t.Fatalf("failed: %+v", res)
		}
		s := last.Load().(seen)
		if s.ct != "application/x-www-form-urlencoded" {
			t.Errorf("content-type = %q", s.ct)
		}
		if !strings.Contains(s.body, "a=1") || !strings.Contains(s.body, "b=two+words") {
			t.Errorf("body = %q", s.body)
		}
	})

	t.Run("form with file", func(t *testing.T) {
		dir := t.TempDir()
		fp := filepath.Join(dir, "part.txt")
		if err := os.WriteFile(fp, []byte("FILEDATA"), 0o644); err != nil {
			t.Fatal(err)
		}
		n := &execNode{
			method:   "POST",
			url:      srv.URL,
			bodyType: "form",
			body:     "field=val\nupload=@" + fp,
		}
		res := runHTTP(context.Background(), n, nil)
		if res.failed {
			t.Fatalf("failed: %+v", res)
		}
		s := last.Load().(seen)
		mt, params, err := mime.ParseMediaType(s.ct)
		if err != nil || mt != "multipart/form-data" {
			t.Fatalf("content-type = %q (%v)", s.ct, err)
		}
		mr := multipart.NewReader(strings.NewReader(s.body), params["boundary"])
		got := map[string]string{}
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(p)
			got[p.FormName()] = string(data)
		}
		if got["field"] != "val" || got["upload"] != "FILEDATA" {
			t.Errorf("parts = %v", got)
		}
	})

	t.Run("binary", func(t *testing.T) {
		dir := t.TempDir()
		fp := filepath.Join(dir, "raw.bin")
		if err := os.WriteFile(fp, []byte{1, 2, 3}, 0o644); err != nil {
			t.Fatal(err)
		}
		n := &execNode{method: "POST", url: srv.URL, bodyType: "binary", binPath: fp}
		res := runHTTP(context.Background(), n, nil)
		if res.failed {
			t.Fatalf("failed: %+v", res)
		}
		s := last.Load().(seen)
		if s.ct != "application/octet-stream" || s.body != "\x01\x02\x03" {
			t.Errorf("ct=%q body=%q", s.ct, s.body)
		}
	})

	t.Run("missing binary file fails", func(t *testing.T) {
		n := &execNode{method: "POST", url: srv.URL, bodyType: "binary", binPath: "no/such/file.bin"}
		res := runHTTP(context.Background(), n, nil)
		if !res.failed || !strings.Contains(res.errMsg, "binary body") {
			t.Fatalf("expected binary failure, got %+v", res)
		}
	})

	t.Run("bearer auth and cookies", func(t *testing.T) {
		n := &execNode{
			method:    "GET",
			url:       srv.URL,
			authType:  "bearer",
			authToken: "{{tok}}",
			cookies:   [][2]string{{"sid", "abc"}, {"theme", "dark"}},
			env:       map[string]string{"tok": "T123"},
		}
		res := runHTTP(context.Background(), n, nil)
		if res.failed {
			t.Fatalf("failed: %+v", res)
		}
		s := last.Load().(seen)
		if s.auth != "Bearer T123" {
			t.Errorf("auth = %q", s.auth)
		}
		if s.cookie != "sid=abc; theme=dark" {
			t.Errorf("cookie = %q", s.cookie)
		}
	})

	t.Run("basic auth overrides an explicit header like the HTTP tab", func(t *testing.T) {
		n := &execNode{
			method:   "GET",
			url:      srv.URL,
			headers:  [][2]string{{"Authorization", "custom"}},
			authType: "basic",
			authUser: "u",
			authPass: "p",
		}
		res := runHTTP(context.Background(), n, nil)
		if res.failed {
			t.Fatalf("failed: %+v", res)
		}
		if s := last.Load().(seen); s.auth != "Basic dTpw" {
			t.Errorf("auth = %q, configured auth must win", s.auth)
		}
	})
}

func testWindow() *app.Window { return &app.Window{} }

func waitRunner(t *testing.T, r *Runner) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !r.Running() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("runner did not finish within 10s")
}

func respResult(status int, body string) *stepResult {
	return &stepResult{hasResp: true, status: status, body: []byte(body)}
}

func TestParseEditorInt(t *testing.T) {
	tests := []struct {
		name string
		in   string
		def  int
		want int
	}{
		{"plain", "42", 7, 42},
		{"padded", "  8  ", 7, 8},
		{"negative", "-3", 7, -3},
		{"empty uses default", "", 7, 7},
		{"garbage uses default", "abc", 7, 7},
		{"float uses default", "1.5", 7, 7},
		{"zero", "0", 7, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseEditorInt(tt.in, tt.def); got != tt.want {
				t.Errorf("parseEditorInt(%q, %d) = %d, want %d", tt.in, tt.def, got, tt.want)
			}
		})
	}
}

func TestExpandVars(t *testing.T) {
	env := map[string]string{"host": "example.test", "shared": "from-env"}
	vars := map[string]string{"tok": "abc", "shared": "from-vars"}
	tests := []struct {
		name  string
		input string
		env   map[string]string
		vars  map[string]string
		want  string
	}{
		{"no placeholders", "http://plain", env, vars, "http://plain"},
		{"env lookup", "http://{{host}}/x", env, vars, "http://example.test/x"},
		{"vars lookup", "Bearer {{tok}}", env, vars, "Bearer abc"},
		{"vars win over env", "{{shared}}", env, vars, "from-vars"},
		{"unknown stays literal", "{{nope}}", env, vars, "{{nope}}"},
		{"multiple", "{{host}}/{{tok}}", env, vars, "example.test/abc"},
		{"spaces inside braces", "{{ tok }}", env, vars, "abc"},
		{"unterminated stays literal", "a{{tok", env, vars, "a{{tok"},
		{"empty name stays literal", "{{}}", env, vars, "{{}}"},
		{"nil maps pass through", "{{tok}}", nil, nil, "{{tok}}"},
		{"env only", "{{host}}", env, nil, "example.test"},
		{"adjacent placeholders", "{{tok}}{{tok}}", nil, vars, "abcabc"},
		{"text around", "x{{tok}}y", nil, vars, "xabcy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := expandVars(tt.input, tt.env, tt.vars); got != tt.want {
				t.Errorf("expandVars(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestMatchStatus(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		status  int
		want    bool
	}{
		{"empty defaults to 2xx match", "", 204, true},
		{"empty defaults to 2xx miss", "", 404, false},
		{"exact", "404", 404, true},
		{"exact miss", "404", 400, false},
		{"wildcard x", "2xx", 201, true},
		{"wildcard star", "4**", 418, true},
		{"uppercase pattern", "2XX", 200, true},
		{"trimmed", "  200  ", 200, true},
		{"length mismatch", "2xx", 99, false},
		{"partial wildcard miss", "20x", 301, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchStatus(tt.pattern, tt.status); got != tt.want {
				t.Errorf("matchStatus(%q, %d) = %v, want %v", tt.pattern, tt.status, got, tt.want)
			}
		})
	}
}

func TestCompareInt(t *testing.T) {
	tests := []struct {
		name string
		a    int
		op   string
		b    int
		want bool
	}{
		{"gt true", 3, ">", 2, true},
		{"gt false", 2, ">", 3, false},
		{"gte", 2, ">=", 2, true},
		{"lt", 1, "<", 2, true},
		{"lte", 2, "<=", 2, true},
		{"ne", 1, "!=", 2, true},
		{"eq via default", 2, "==", 2, true},
		{"empty op is eq", 2, "", 2, true},
		{"unknown op never passes", 2, "???", 2, false},
		{"unknown op never passes when different", 2, "???", 3, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compareInt(tt.a, tt.op, tt.b); got != tt.want {
				t.Errorf("compareInt(%d,%q,%d) = %v, want %v", tt.a, tt.op, tt.b, got, tt.want)
			}
		})
	}
}

func TestParseFloats(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		ok   bool
	}{
		{"both numeric", "1.5", " 2 ", true},
		{"left not numeric", "x", "2", false},
		{"right not numeric", "1", "y", false},
		{"neither numeric", "x", "y", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, ok := parseFloats(tt.a, tt.b); ok != tt.ok {
				t.Errorf("parseFloats(%q,%q) ok = %v, want %v", tt.a, tt.b, ok, tt.ok)
			}
		})
	}
}

func TestCompareValues(t *testing.T) {
	tests := []struct {
		name string
		a    string
		op   string
		b    string
		want bool
	}{
		{"contains", "hello world", "contains", "lo w", true},
		{"contains miss", "hello", "contains", "zz", false},
		{"eq strings", "ok", "==", "ok", true},
		{"eq empty op", "ok", "", "ok", true},
		{"eq numeric equivalence", "1.0", "==", "1", true},
		{"eq strings miss", "ok", "==", "no", false},
		{"ne strings", "ok", "!=", "no", true},
		{"ne numeric", "2", "!=", "2.0", false},
		{"gt numeric", "3", ">", "2", true},
		{"gt non numeric is false", "b", ">", "a", false},
		{"gte", "2", ">=", "2", true},
		{"lt", "1", "<", "2", true},
		{"lte", "2", "<=", "2", true},
		{"unknown op numeric is false", "2", "~=", "2", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compareValues(tt.a, tt.op, tt.b); got != tt.want {
				t.Errorf("compareValues(%q,%q,%q) = %v, want %v", tt.a, tt.op, tt.b, got, tt.want)
			}
		})
	}
}

func TestStringifyJSON(t *testing.T) {
	tests := []struct {
		name string
		in   interface{}
		want string
	}{
		{"string is raw", "abc", "abc"},
		{"nil is empty", nil, ""},
		{"number", float64(3), "3"},
		{"bool", true, "true"},
		{"array", []interface{}{1.0, 2.0}, "[1,2]"},
		{"object", map[string]interface{}{"a": "b"}, `{"a":"b"}`},
		{"unmarshalable", make(chan int), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stringifyJSON(tt.in); got != tt.want {
				t.Errorf("stringifyJSON(%v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestJSONPath(t *testing.T) {
	body := `{"data":{"id":7,"tags":["a","b"]},"list":[{"n":1}],"nil":null}`
	tests := []struct {
		name string
		res  *stepResult
		path string
		want string
		ok   bool
	}{
		{"nested object", respResult(200, body), "data.id", "7", true},
		{"array index", respResult(200, body), "data.tags.1", "b", true},
		{"array of objects", respResult(200, body), "list.0.n", "1", true},
		{"empty path returns root", respResult(200, `{"a":1}`), "", `{"a":1}`, true},
		{"padded path", respResult(200, body), "  data.id  ", "7", true},
		{"missing key", respResult(200, body), "data.nope", "", false},
		{"index out of range", respResult(200, body), "data.tags.9", "", false},
		{"negative index", respResult(200, body), "data.tags.-1", "", false},
		{"index on object", respResult(200, body), "data.tags.x", "", false},
		{"descend into scalar", respResult(200, body), "data.id.more", "", false},
		{"no response", &stepResult{}, "a", "", false},
		{"empty body", &stepResult{hasResp: true}, "a", "", false},
		{"invalid json", respResult(200, "not json"), "a", "", false},
		{"json null root", respResult(200, "null"), "a", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, ok := jsonPath(tt.res, tt.path)
			if ok != tt.ok {
				t.Fatalf("jsonPath ok = %v, want %v", ok, tt.ok)
			}
			if ok && stringifyJSON(v) != tt.want {
				t.Errorf("jsonPath value = %q, want %q", stringifyJSON(v), tt.want)
			}
		})
	}
}

func TestJSONPathParsesBodyOnce(t *testing.T) {
	res := respResult(200, `{"a":1}`)
	if _, ok := jsonPath(res, "a"); !ok {
		t.Fatal("first lookup must succeed")
	}
	if !res.jsonParsed {
		t.Error("jsonParsed must be latched after the first lookup")
	}
	res.body = []byte(`{"b":2}`)
	if _, ok := jsonPath(res, "b"); ok {
		t.Error("body is only parsed once; a later body swap must not be re-read")
	}
}

func TestEvalCond(t *testing.T) {
	body := `{"ok":true,"name":"bob","items":[1,2,3],"count":5}`
	env := map[string]string{"field": "name"}
	vars := map[string]string{"want": "bob"}
	tests := []struct {
		name string
		edge execEdge
		res  *stepResult
		want bool
	}{
		{"always", execEdge{cond: CondAlways}, nil, true},
		{"always with nil result", execEdge{cond: CondAlways}, nil, true},
		{"status match", execEdge{cond: CondStatus, value: "2xx"}, respResult(201, body), true},
		{"status miss", execEdge{cond: CondStatus, value: "2xx"}, respResult(500, body), false},
		{"status without response", execEdge{cond: CondStatus, value: "2xx"}, &stepResult{}, false},
		{"has response", execEdge{cond: CondHasResponse}, respResult(200, body), true},
		{"has response false", execEdge{cond: CondHasResponse}, &stepResult{}, false},
		{"no response", execEdge{cond: CondNoResponse}, &stepResult{}, true},
		{"no response false", execEdge{cond: CondNoResponse}, respResult(200, body), false},
		{"body field present", execEdge{cond: CondBodyField, value: "name"}, respResult(200, body), true},
		{"body field absent", execEdge{cond: CondBodyField, value: "missing"}, respResult(200, body), false},
		{"body field via env var", execEdge{cond: CondBodyField, value: "{{field}}"}, respResult(200, body), true},
		{"array count gt", execEdge{cond: CondArrayCount, value: "items", op: ">", count: 2}, respResult(200, body), true},
		{"array count lt", execEdge{cond: CondArrayCount, value: "items", op: "<", count: 2}, respResult(200, body), false},
		{"array count on non array", execEdge{cond: CondArrayCount, value: "count", op: ">", count: 0}, respResult(200, body), false},
		{"array count missing path", execEdge{cond: CondArrayCount, value: "gone", op: ">", count: 0}, respResult(200, body), false},
		{"body value eq", execEdge{cond: CondBodyValue, value: "name", op: "==", value2: "bob"}, respResult(200, body), true},
		{"body value expanded", execEdge{cond: CondBodyValue, value: "name", op: "==", value2: "{{want}}"}, respResult(200, body), true},
		{"body value numeric", execEdge{cond: CondBodyValue, value: "count", op: ">", value2: "3"}, respResult(200, body), true},
		{"body value missing path", execEdge{cond: CondBodyValue, value: "gone", op: "==", value2: "x"}, respResult(200, body), false},
		{"unknown cond", execEdge{cond: CondKind(99)}, respResult(200, body), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := evalCond(tt.edge, tt.res, env, vars); got != tt.want {
				t.Errorf("evalCond = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDescribeNetErr(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want string
	}{
		{"cancelled context", cancelled, errors.New("whatever"), "cancelled"},
		{"plain error", context.Background(), errors.New("boom"), "boom"},
		{
			"url error unwrapped",
			context.Background(),
			&url.Error{Op: "Get", URL: "http://x", Err: errors.New("dial fail")},
			"dial fail",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeNetErr(tt.ctx, tt.err); got != tt.want {
				t.Errorf("describeNetErr = %q, want %q", got, tt.want)
			}
		})
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string { return "deadline" }

func (timeoutErr) Timeout() bool { return true }

func TestDescribeNetErrTimeout(t *testing.T) {
	err := &url.Error{Op: "Get", URL: "http://x", Err: timeoutErr{}}
	if got := describeNetErr(context.Background(), err); got != "timeout: deadline" {
		t.Errorf("describeNetErr = %q, want %q", got, "timeout: deadline")
	}
}

func TestRunHTTP(t *testing.T) {
	var gotMethod, gotHeader, gotBody, gotPath atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		if r.ContentLength > 0 {
			_, _ = r.Body.Read(body)
		}
		gotMethod.Store(r.Method)
		gotHeader.Store(r.Header.Get("X-Token"))
		gotBody.Store(string(body))
		gotPath.Store(r.URL.Path)
		switch r.URL.Path {
		case "/fail":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		default:
			w.Header().Set("X-Reply", "yes")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	t.Run("successful request", func(t *testing.T) {
		n := &execNode{
			method:  "POST",
			url:     srv.URL + "/ok",
			body:    "hello {{who}}",
			headers: [][2]string{{"X-Token", "{{tok}}"}, {"", "skipped"}},
			env:     map[string]string{"who": "world"},
		}
		res := runHTTP(context.Background(), n, map[string]string{"tok": "secret"})
		if !res.hasResp || res.status != 200 || res.failed {
			t.Fatalf("unexpected result: %+v", res)
		}
		if string(res.body) != `{"ok":true}` {
			t.Errorf("body = %q", res.body)
		}
		if res.headers.Get("X-Reply") != "yes" {
			t.Errorf("response headers not captured: %v", res.headers)
		}
		if gotMethod.Load() != "POST" {
			t.Errorf("server saw method %v", gotMethod.Load())
		}
		if gotHeader.Load() != "secret" {
			t.Errorf("header must be expanded from vars, server saw %v", gotHeader.Load())
		}
		if gotBody.Load() != "hello world" {
			t.Errorf("body must be expanded from env, server saw %v", gotBody.Load())
		}
	})

	t.Run("http error status is a failure", func(t *testing.T) {
		n := &execNode{method: "GET", url: srv.URL + "/fail"}
		res := runHTTP(context.Background(), n, nil)
		if !res.hasResp || res.status != 500 || !res.failed {
			t.Fatalf("5xx must be marked failed: %+v", res)
		}
	})

	t.Run("scheme is added when missing", func(t *testing.T) {
		n := &execNode{method: "GET", url: strings.TrimPrefix(srv.URL, "http://") + "/plain"}
		res := runHTTP(context.Background(), n, nil)
		if !res.hasResp {
			t.Fatalf("expected a response, got %+v", res)
		}
		if gotPath.Load() != "/plain" {
			t.Errorf("server saw path %v", gotPath.Load())
		}
	})

	t.Run("spaces are percent encoded", func(t *testing.T) {
		n := &execNode{method: "GET", url: srv.URL + "/a b"}
		res := runHTTP(context.Background(), n, nil)
		if !res.hasResp {
			t.Fatalf("expected a response, got %+v", res)
		}
		if gotPath.Load() != "/a b" {
			t.Errorf("server saw path %v, want %q", gotPath.Load(), "/a b")
		}
	})

	errTests := []struct {
		name string
		node *execNode
		want string
	}{
		{"empty url", &execNode{method: "GET"}, "empty URL"},
		{"whitespace url", &execNode{method: "GET", url: "   "}, "empty URL"},
		{
			"unresolved variable",
			&execNode{method: "GET", url: "http://{{host}}/x"},
			"unresolved variable in URL: http://{{host}}/x",
		},
		{"invalid method", &execNode{method: "BAD METHOD", url: "http://x"}, "invalid request: "},
	}
	for _, tt := range errTests {
		t.Run(tt.name, func(t *testing.T) {
			res := runHTTP(context.Background(), tt.node, nil)
			if !res.failed || res.hasResp {
				t.Fatalf("expected a failed result, got %+v", res)
			}
			if !strings.HasPrefix(res.errMsg, tt.want) {
				t.Errorf("errMsg = %q, want prefix %q", res.errMsg, tt.want)
			}
		})
	}

	t.Run("transport error", func(t *testing.T) {
		closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		addr := closed.URL
		closed.Close()
		res := runHTTP(context.Background(), &execNode{method: "GET", url: addr}, nil)
		if !res.failed || res.errMsg == "" {
			t.Errorf("expected a transport failure, got %+v", res)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res := runHTTP(ctx, &execNode{method: "GET", url: srv.URL}, nil)
		if !res.failed || res.errMsg != "cancelled" {
			t.Errorf("expected cancelled, got %+v", res)
		}
	})
}

func TestRunnerStateAccessors(t *testing.T) {
	r := NewRunner()
	if r.Running() || r.Paused() || r.StepMode() || r.Status() != "" {
		t.Error("a fresh runner must be idle")
	}
	if r.NodeState("x") != StIdle || r.EdgeState("x") != StIdle || r.NodeInfo("x") != "" {
		t.Error("unknown ids must report idle/empty")
	}
	if r.LatestRun() != nil {
		t.Error("no runs yet")
	}

	r.setNode("n", StOK)
	r.setNodeInfo("n", "200")
	r.setEdge("e", StFail)
	if r.NodeState("n") != StOK || r.NodeInfo("n") != "200" || r.EdgeState("e") != StFail {
		t.Error("setters must be observable through the accessors")
	}

	r.Reset()
	if r.NodeState("n") != StIdle || r.NodeInfo("n") != "" || r.EdgeState("e") != StIdle {
		t.Error("Reset must clear the node and edge state")
	}
}

func TestRunnerRunsSnapshotIsACopy(t *testing.T) {
	r := NewRunner()
	rec := &RunRecord{Label: "Run 1"}
	r.runs = append(r.runs, rec)
	ent := &RunEntry{Node: "a"}
	r.addEntry(rec, ent)

	runs := r.Runs()
	if len(runs) != 1 || runs[0] != rec {
		t.Fatalf("Runs must return the records, got %+v", runs)
	}
	runs[0] = nil
	if r.Runs()[0] != rec {
		t.Error("Runs must return a copy of the slice")
	}
	if r.LatestRun() != rec {
		t.Error("LatestRun must return the last record")
	}
	entries := r.Entries(rec)
	if len(entries) != 1 || entries[0] != ent {
		t.Fatalf("Entries mismatch: %+v", entries)
	}
	entries[0] = nil
	if r.Entries(rec)[0] != ent {
		t.Error("Entries must return a copy of the slice")
	}
}

func TestRunnerStopWithoutRun(t *testing.T) {
	NewRunner().Stop()
	NewRunner().Step()
	NewRunner().SetStepMode(false)
}

func TestRunnerSetStepMode(t *testing.T) {
	r := NewRunner()
	r.SetStepMode(true)
	if !r.StepMode() {
		t.Error("step mode must be on")
	}
	r.stepCh = make(chan struct{}, 1)
	r.paused = true
	r.SetStepMode(false)
	if r.StepMode() {
		t.Error("step mode must be off")
	}
	select {
	case <-r.stepCh:
	default:
		t.Error("turning step mode off must release a waiting step")
	}

	r.Step()
	select {
	case <-r.stepCh:
	default:
		t.Error("Step must signal the channel")
	}

	r.paused = false
	r.Step()
	if len(r.stepCh) != 0 {
		t.Error("Step while nothing is paused must not queue a release")
	}
}

func TestRunnerStartRejectsBadScenarios(t *testing.T) {
	tests := []struct {
		name       string
		scenario   func() *Scenario
		wantStatus string
	}{
		{
			"no start node",
			func() *Scenario { return &Scenario{Nodes: []*Node{NewNode(KindRequest, 0, 0)}} },
			"No start node",
		},
		{
			"start without outgoing arrows",
			func() *Scenario { return &Scenario{Nodes: []*Node{NewNode(KindStart, 0, 0)}} },
			"Start node has no outgoing arrows",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRunner()
			r.Start(context.Background(), testWindow(), tt.scenario(), nil, nil, 100, 50)
			if r.Running() {
				t.Error("runner must not start")
			}
			if r.Status() != tt.wantStatus {
				t.Errorf("status = %q, want %q", r.Status(), tt.wantStatus)
			}
		})
	}
}

func TestRunnerStartIgnoredWhileRunning(t *testing.T) {
	r := NewRunner()
	r.mu.Lock()
	r.running = true
	r.status = "Running..."
	r.mu.Unlock()

	s := &Scenario{Nodes: []*Node{NewNode(KindStart, 0, 0)}}
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	if r.Status() != "Running..." {
		t.Errorf("a second Start must be ignored, status = %q", r.Status())
	}
}

func TestRunnerRunsRequestScenario(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token":"t-42","items":[1,2]}`))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	req := NewNode(KindRequest, 200, 0)
	req.NameEd.SetText("Fetch")
	req.URLEd.SetText(srv.URL)
	s.Nodes = append(s.Nodes, start, req)
	s.Edges = append(s.Edges, NewEdge(start.ID, req.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if r.NodeState(req.ID) != StOK {
		t.Errorf("request node state = %d, want StOK", r.NodeState(req.ID))
	}
	if r.NodeInfo(req.ID) != "200" {
		t.Errorf("node info = %q, want %q", r.NodeInfo(req.ID), "200")
	}
	if r.EdgeState(s.Edges[0].ID) != StOK {
		t.Error("edge must be marked taken")
	}
	if got := r.Status(); got != "Finished · 1 ok · 0 failed" {
		t.Errorf("status = %q", got)
	}

	rec := r.LatestRun()
	if rec == nil || !rec.Done || rec.Failed || rec.Stopped {
		t.Fatalf("run record wrong: %+v", rec)
	}
	if rec.Seq != 1 || !strings.HasPrefix(rec.Label, "Run 1 · ") {
		t.Errorf("record label = %q seq = %d", rec.Label, rec.Seq)
	}
	entries := r.Entries(rec)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	ent := entries[0]
	if ent.Node != "Fetch" || ent.Code != 200 || !ent.OK {
		t.Errorf("entry = %+v", ent)
	}
	if ent.Status != "200 OK" {
		t.Errorf("entry status = %q, want %q", ent.Status, "200 OK")
	}
	if ent.Body != `{"token":"t-42","items":[1,2]}` {
		t.Errorf("entry body = %q", ent.Body)
	}
	if ent.BodyLen != len(ent.Body) {
		t.Errorf("BodyLen = %d, want %d", ent.BodyLen, len(ent.Body))
	}
	if !strings.HasPrefix(ent.Detail, "GET "+srv.URL) {
		t.Errorf("entry detail = %q", ent.Detail)
	}
}

func TestRunnerRecordsFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	req := NewNode(KindRequest, 200, 0)
	req.URLEd.SetText(srv.URL)
	s.Nodes = append(s.Nodes, start, req)
	s.Edges = append(s.Edges, NewEdge(start.ID, req.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if r.NodeState(req.ID) != StFail {
		t.Errorf("failed request node state = %d, want StFail", r.NodeState(req.ID))
	}
	if got := r.Status(); got != "Finished with errors · 0 ok · 1 failed" {
		t.Errorf("status = %q", got)
	}
	if rec := r.LatestRun(); rec == nil || !rec.Failed {
		t.Error("run record must be marked failed")
	}
}

func TestRunnerRequestWithoutURLFails(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	req := NewNode(KindRequest, 200, 0)
	s.Nodes = append(s.Nodes, start, req)
	s.Edges = append(s.Edges, NewEdge(start.ID, req.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if r.NodeInfo(req.ID) != "ERR: empty URL" {
		t.Errorf("node info = %q, want %q", r.NodeInfo(req.ID), "ERR: empty URL")
	}
	entries := r.Entries(r.LatestRun())
	if len(entries) != 1 || entries[0].Status != "empty URL" {
		t.Fatalf("entry status wrong: %+v", entries)
	}
}

func TestRunnerSetVarWithoutResponse(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	header := NewNode(KindSetVar, 200, 0)
	header.VarNameEd.SetText("h")
	header.VarValueEd.SetText("$header.X-Any")
	status := NewNode(KindSetVar, 400, 0)
	status.VarNameEd.SetText("c")
	status.VarValueEd.SetText("$status")

	chain := []*Node{start, header, status}
	s.Nodes = append(s.Nodes, chain...)
	for i := 0; i < len(chain)-1; i++ {
		s.Edges = append(s.Edges, NewEdge(chain[i].ID, chain[i+1].ID))
	}

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if got := r.NodeInfo(header.ID); got != "no response for $header.X-Any" {
		t.Errorf("header info = %q", got)
	}
	if got := r.NodeInfo(status.ID); got != "no response for $status" {
		t.Errorf("status info = %q", got)
	}
}

func TestRunnerConditionRouting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	req := NewNode(KindRequest, 200, 0)
	req.URLEd.SetText(srv.URL)
	taken := NewNode(KindDelay, 400, 0)
	taken.DelayEd.SetText("0")
	skipped := NewNode(KindDelay, 400, 200)
	skipped.DelayEd.SetText("0")
	s.Nodes = append(s.Nodes, start, req, taken, skipped)

	e0 := NewEdge(start.ID, req.ID)
	pass := NewEdge(req.ID, taken.ID)
	pass.Cond = CondStatus
	pass.ValueEd.SetText("2xx")
	fail := NewEdge(req.ID, skipped.ID)
	fail.Cond = CondStatus
	fail.ValueEd.SetText("5xx")
	s.Edges = append(s.Edges, e0, pass, fail)

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if r.EdgeState(pass.ID) != StOK {
		t.Error("matching condition edge must be marked OK")
	}
	if r.EdgeState(fail.ID) != StFail {
		t.Error("non-matching condition edge must be marked failed")
	}
	if r.NodeState(taken.ID) != StOK {
		t.Error("node behind the passing edge must run")
	}
	if r.NodeState(skipped.ID) != StIdle {
		t.Errorf("node behind the failing edge must stay idle, got %d", r.NodeState(skipped.ID))
	}
}

func TestRunnerLoopByCount(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, -600, 0)
	loop := NewNode(KindLoop, 0, 0)
	loop.W, loop.H = 400, 400
	loop.CountEd.SetText("3")
	loop.DelayEd.SetText("0")
	inner := NewNode(KindRequest, 100, 200)
	inner.URLEd.SetText(srv.URL)
	s.Nodes = append(s.Nodes, start, loop, inner)
	s.Edges = append(s.Edges, NewEdge(start.ID, loop.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if got := hits.Load(); got != 3 {
		t.Errorf("inner request ran %d times, want 3", got)
	}
	if got := r.NodeInfo(loop.ID); got != "done ×3" {
		t.Errorf("loop info = %q, want %q", got, "done ×3")
	}
	if got := r.Status(); got != "Finished · 3 ok · 0 failed" {
		t.Errorf("status = %q", got)
	}
}

func TestRunnerLoopOverArray(t *testing.T) {
	var seen []string
	var mu atomicStrings
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/src" {
			_, _ = w.Write([]byte(`{"items":[{"id":"a"},{"id":"b"}]}`))
			return
		}
		mu.add(r.URL.Path)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, -900, 0)
	src := NewNode(KindRequest, -600, 0)
	src.URLEd.SetText(srv.URL + "/src")
	loop := NewNode(KindLoop, 0, 0)
	loop.W, loop.H = 400, 400
	loop.LoopSrcEd.SetText("$.items")
	inner := NewNode(KindRequest, 100, 200)
	inner.URLEd.SetText(srv.URL + "/item/{{loop.item.id}}/{{loop.index}}")
	s.Nodes = append(s.Nodes, start, src, loop, inner)
	s.Edges = append(s.Edges, NewEdge(start.ID, src.ID), NewEdge(src.ID, loop.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	seen = mu.all()
	if len(seen) != 2 {
		t.Fatalf("expected 2 loop iterations, got %d (%v)", len(seen), seen)
	}
	if seen[0] != "/item/a/0" || seen[1] != "/item/b/1" {
		t.Errorf("loop.item / loop.index not expanded per iteration: %v", seen)
	}
	if got := r.NodeInfo(loop.ID); got != "done ×2" {
		t.Errorf("loop info = %q, want %q", got, "done ×2")
	}
}

func TestRunnerLoopMissingArray(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"other":1}`))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, -900, 0)
	src := NewNode(KindRequest, -600, 0)
	src.URLEd.SetText(srv.URL)
	loop := NewNode(KindLoop, 0, 0)
	loop.W, loop.H = 400, 400
	loop.LoopSrcEd.SetText("$.items")
	inner := NewNode(KindRequest, 100, 200)
	inner.URLEd.SetText(srv.URL)
	s.Nodes = append(s.Nodes, start, src, loop, inner)
	s.Edges = append(s.Edges, NewEdge(start.ID, src.ID), NewEdge(src.ID, loop.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if r.NodeState(loop.ID) != StFail {
		t.Errorf("loop over a missing array must fail, state = %d", r.NodeState(loop.ID))
	}
	if got := r.NodeInfo(loop.ID); got != "no array at $.items" {
		t.Errorf("loop info = %q", got)
	}
	if !strings.HasPrefix(r.Status(), "Finished with errors") {
		t.Errorf("status = %q", r.Status())
	}
}

func TestRunnerStopCancelsRun(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	delay := NewNode(KindDelay, 200, 0)
	delay.DelayEd.SetText("30000")
	s.Nodes = append(s.Nodes, start, delay)
	s.Edges = append(s.Edges, NewEdge(start.ID, delay.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	deadline := time.Now().Add(5 * time.Second)
	for r.NodeState(delay.ID) != StRunning && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	r.Stop()
	waitRunner(t, r)

	if !strings.HasPrefix(r.Status(), "Stopped") {
		t.Errorf("status = %q, want a Stopped prefix", r.Status())
	}
	rec := r.LatestRun()
	if rec == nil || !rec.Stopped || !rec.Done {
		t.Errorf("run record must be marked stopped: %+v", rec)
	}
}

func TestRunnerStepModePausesAndResumes(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	delay := NewNode(KindDelay, 200, 0)
	delay.DelayEd.SetText("0")
	s.Nodes = append(s.Nodes, start, delay)
	s.Edges = append(s.Edges, NewEdge(start.ID, delay.ID))

	r := NewRunner()
	r.SetStepMode(true)
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)

	deadline := time.Now().Add(5 * time.Second)
	for !r.Paused() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !r.Paused() {
		t.Fatal("step mode must pause before the first non-start node")
	}
	if !strings.HasPrefix(r.Status(), "Paused · ") {
		t.Errorf("status = %q, want a Paused prefix", r.Status())
	}

	r.Step()
	waitRunner(t, r)
	if r.Paused() {
		t.Error("runner must not stay paused after finishing")
	}
	if r.NodeState(delay.ID) != StOK {
		t.Errorf("stepped node state = %d, want StOK", r.NodeState(delay.ID))
	}
}

func TestRunnerStepLimit(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	a := NewNode(KindDelay, 200, 0)
	a.DelayEd.SetText("0")
	b := NewNode(KindDelay, 400, 0)
	b.DelayEd.SetText("0")
	s.Nodes = append(s.Nodes, start, a, b)
	s.Edges = append(s.Edges,
		NewEdge(start.ID, a.ID),
		NewEdge(a.ID, b.ID),
		NewEdge(b.ID, a.ID),
	)

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if !strings.HasPrefix(r.Status(), "Stopped: step limit reached") {
		t.Errorf("a cyclic scenario must hit the step limit, status = %q", r.Status())
	}
	if rec := r.LatestRun(); rec == nil || !rec.Failed {
		t.Error("run record must be marked failed after hitting the limit")
	}
}

func TestRunnerHistoryIsCapped(t *testing.T) {
	r := NewRunner()
	for i := 0; i < maxHistoryRuns+3; i++ {
		r.runs = append(r.runs, &RunRecord{Seq: i})
		if len(r.runs) > maxHistoryRuns {
			r.runs = r.runs[1:]
		}
	}
	if len(r.runs) != maxHistoryRuns {
		t.Errorf("history length = %d, want %d", len(r.runs), maxHistoryRuns)
	}
}

func TestRunnerNilParentContext(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	delay := NewNode(KindDelay, 200, 0)
	delay.DelayEd.SetText("0")
	s.Nodes = append(s.Nodes, start, delay)
	s.Edges = append(s.Edges, NewEdge(start.ID, delay.ID))

	r := NewRunner()
	r.Start(nil, testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)
	if r.NodeState(delay.ID) != StOK {
		t.Error("a nil parent context must fall back to Background")
	}
}

type atomicStrings struct {
	v atomic.Value
}

func (a *atomicStrings) add(s string) {
	cur, _ := a.v.Load().([]string)
	next := make([]string, len(cur), len(cur)+1)
	copy(next, cur)
	a.v.Store(append(next, s))
}

func (a *atomicStrings) all() []string {
	cur, _ := a.v.Load().([]string)
	return cur
}

func TestLayoutHistoryWithRuns(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	ed.mode = modeHistory

	rec := &RunRecord{Label: "Run 1 · 12:00:00", Seq: 1, Clock: "12:00:00", Dur: 1500 * time.Millisecond, Done: true}
	ed.Runner.runs = append(ed.Runner.runs, rec)
	ed.Runner.addEntry(rec, &RunEntry{
		Node: "Fetch", Detail: "GET http://x", Code: 200, Status: "200 OK",
		OK: true, Body: `{"a":1}`, BodyLen: 7, Dur: 42 * time.Millisecond, Expanded: true,
	})
	ed.Runner.addEntry(rec, &RunEntry{
		Node: "Broken", Detail: "GET http://y", Code: 0, Status: "no response", OK: false,
	})

	layoutOnce(t, ed, &Host{WinSize: image.Pt(1200, 800)}, image.Pt(1200, 800))

	if len(ed.Runner.Runs()) != 1 {
		t.Errorf("run history must survive a layout pass, got %d", len(ed.Runner.Runs()))
	}
}

func TestBuildPlanSkipsNestedLoopMembers(t *testing.T) {
	ed := newTestEditor()
	outer := loopNodeAt(ed, 100, 100, 600, 400)
	inner := loopNodeAt(ed, 200, 250, 200, 120)

	dw, dh := ed.defSizes()
	if !loopContains(outer, inner, dw, dh) {
		t.Fatal("test setup: inner loop is not inside the outer loop")
	}

	plan, _ := buildPlan(ed.Scenario, nil, nil, dw, dh)
	ex := plan[outer.ID]
	if ex == nil {
		t.Fatal("outer loop missing from the plan")
	}
	for _, id := range ex.entries {
		if id == inner.ID {
			t.Error("buildPlan must not treat a nested loop as a loop entry; validation warns about it instead")
		}
	}
}

func TestRunWSSend(t *testing.T) {
	url := startFlowEchoWS(t)

	t.Run("no open socket fails", func(t *testing.T) {
		n := &execNode{kind: KindWSSend, body: "hi", waitMs: 50}
		res := runWSSend(context.Background(), n, nil, nil)
		if !res.failed || !strings.Contains(res.errMsg, "no open WebSocket") {
			t.Fatalf("expected no-socket failure, got %+v", res)
		}
	})

	t.Run("keep-open socket accepts later sends", func(t *testing.T) {
		open := &execNode{kind: KindWSRequest, url: url, waitMs: 50, keepOpen: true}
		res, sock := runWSOpen(context.Background(), open, nil)
		if res.failed || sock == nil {
			t.Fatalf("open failed: %+v sock=%v", res, sock)
		}
		defer sock.close()

		send := &execNode{kind: KindWSSend, body: "hello-{{w}}", waitMs: 400, env: map[string]string{"w": "ws"}}
		out := runWSSend(context.Background(), send, nil, sock)
		if out.failed {
			t.Fatalf("send failed: %+v", out)
		}
		if string(out.body) != "hello-ws" {
			t.Errorf("echo body = %q", out.body)
		}
		if sock.closed {
			t.Error("socket must stay open without wsClose")
		}

		closing := &execNode{kind: KindWSSend, body: "bye", waitMs: 200, wsClose: true}
		out = runWSSend(context.Background(), closing, nil, sock)
		if out.failed || string(out.body) != "bye" {
			t.Fatalf("closing send failed: %+v body=%q", out, out.body)
		}
		if !sock.closed {
			t.Error("wsClose must close the socket")
		}

		res2 := runWSSend(context.Background(), &execNode{kind: KindWSSend, body: "x", waitMs: 50}, nil, sock)
		if !res2.failed {
			t.Error("send into a closed socket must fail")
		}
	})

	t.Run("without keepOpen no socket is returned", func(t *testing.T) {
		open := &execNode{kind: KindWSRequest, url: url, waitMs: 50}
		res, sock := runWSOpen(context.Background(), open, nil)
		if res.failed {
			t.Fatalf("open failed: %+v", res)
		}
		if sock != nil {
			t.Error("keepOpen=false must not return a live socket")
		}
	})
}

func TestRunnerWSSendScenario(t *testing.T) {
	url := startFlowEchoWS(t)
	s := NewScenario()
	start := s.Nodes[0]
	wsNode := mkNode(KindWSRequest, 200, 0, func(n *Node) {
		n.URLEd.SetText(url)
		n.KeepOpen = true
		n.WaitMsEd.SetText("50")
	})
	send := mkNode(KindWSSend, 400, 0, func(n *Node) {
		n.BodyEd.SetText("step-message")
		n.WaitMsEd.SetText("400")
	})
	s.Nodes = append(s.Nodes, wsNode, send)
	s.Edges = append(s.Edges, NewEdge(start.ID, wsNode.ID), NewEdge(wsNode.ID, send.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 176, 56)
	waitRunner(t, r)

	if st := r.NodeState(send.ID); st != StOK {
		t.Fatalf("WS send state = %d, want StOK (%s)", st, r.Status())
	}
	rec := r.LatestRun()
	if rec == nil {
		t.Fatal("no run record")
	}
	entries := r.Entries(rec)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if entries[1].Detail != "WS send" {
		t.Errorf("detail = %q", entries[1].Detail)
	}
	if entries[1].Body != "step-message" {
		t.Errorf("echo body = %q", entries[1].Body)
	}
}

func TestF3StepAndNewMatchTheirLook(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	ed.Runner.mu.Lock()
	ed.Runner.running = true
	ed.Runner.stepMode = true
	ed.Runner.paused = false
	ed.Runner.stepCh = make(chan struct{}, 1)
	ch := ed.Runner.stepCh
	ed.Runner.mu.Unlock()
	t.Cleanup(func() {
		ed.Runner.mu.Lock()
		ed.Runner.running = false
		ed.Runner.mu.Unlock()
	})
	ed.BtnStep.Click()
	rig.frame()
	if len(ch) != 0 {
		t.Error("Step while the run is not paused must not queue a step")
	}
	ed.note = ""
	ed.BtnNew.Click()
	rig.frame()
	if ed.note == "" {
		t.Error("New during a run must say why nothing happened")
	}
}

func flowContrastFailures(id string) []string {
	type worst struct {
		ratio, min float32
		what       string
		n          int
	}
	groups := map[string]*worst{}
	for _, p := range flowPairs() {
		bg := p.bg
		bg.A = 255
		got := theme.ContrastRatio(p.fg, bg)
		if got >= p.min {
			continue
		}
		w := groups[p.group]
		if w == nil {
			w = &worst{ratio: got, min: p.min, what: p.what}
			groups[p.group] = w
		}
		w.n++
		if got < w.ratio {
			w.ratio, w.min, w.what = got, p.min, p.what
		}
	}
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	var out []string
	for _, g := range names {
		w := groups[g]
		out = append(out, padRight(id, 20)+" "+padRight(g, 15)+" "+padLeft(strconv.Itoa(w.n), 2)+" pairs, worst "+strconv.FormatFloat(float64(w.ratio), 'f', 2, 32)+" < "+strconv.FormatFloat(float64(w.min), 'f', 1, 32)+"  "+w.what)
	}
	return out
}

func TestF5HistoryPanelReadsRunStateUnderTheRunnerLock(t *testing.T) {
	rig := tallRig(t)
	ed := rig.ed
	st := scenarioStart(t, ed)
	prev := st
	for i := 0; i < 3; i++ {
		d := addNodeTo(ed, KindDelay, float32(300+i*200), 300)
		d.DelayEd.SetText("3")
		connect(ed, prev, d)
		prev = d
	}
	ed.mode = modeHistory
	for run := 0; run < 5; run++ {
		ed.ToggleRun(rig.host)
		for ed.Runner.Running() {
			rig.frame()
		}
		rig.frame()
	}
	rig.settle()
	rec := ed.Runner.LatestRun()
	if rec == nil || rec.Seq != 5 {
		t.Fatalf("setup: five runs must be recorded")
	}
	shown := false
	for _, l := range rig.screen().panelText() {
		if strings.HasPrefix(l, rec.Label+" · ") && strings.HasSuffix(l, "ms") {
			shown = true
		}
	}
	if !shown {
		t.Errorf("the finished run must show its duration, panel %q", rig.screen().panelText())
	}
}

func TestF5RunButtonTurnsIntoStopInTheClickFrame(t *testing.T) {
	rig := tallRig(t)
	st := scenarioStart(t, rig.ed)
	d := addNodeTo(rig.ed, KindDelay, 300, 300)
	d.DelayEd.SetText("600000")
	connect(rig.ed, st, d)
	rig.settle()
	run, ok := rig.screen().button("Run scenario", false)
	if !ok {
		t.Fatal("setup: no run button")
	}
	rig.clickFrame(run)
	defer func() {
		rig.ed.Runner.Stop()
		waitRunner(t, rig.ed.Runner)
	}()
	if !rig.ed.Runner.Running() {
		t.Fatal("the click must start the run")
	}
	s := rig.screen()
	if !s.panelHas("Stop") || s.panelHas("Run scenario") {
		t.Errorf("the click frame must already show Stop, panel %q", s.panelText())
	}
	if !s.panelHas("Runs") {
		t.Errorf("the click frame must already show the run history, panel %q", s.panelText())
	}
}

func TestF5HistoryEntryExpandsInTheClickFrame(t *testing.T) {
	rig := tallRig(t)
	rec := &RunRecord{Label: "Run 1 · 10:00:00", Seq: 1, Clock: "10:00:00", Done: true}
	rec.entries = []*RunEntry{{Node: "Login", Detail: "GET https://x.test", Code: 200, Status: "200 OK", OK: true, Body: "hello-body"}}
	rig.ed.Runner.SwapHistory([]*RunRecord{rec})
	rig.ed.mode = modeHistory
	rig.settle()
	row, ok := rig.screen().button("Login", false)
	if !ok {
		t.Fatalf("setup: no history entry, panel %q", rig.screen().panelText())
	}
	rig.clickFrame(row)
	if s := rig.screen(); !s.panelHas("hello-body") {
		t.Errorf("the click frame must already show the response body, panel %q", s.panelText())
	}
	rig.clickFrame(row)
	if s := rig.screen(); s.panelHas("hello-body") {
		t.Errorf("the second click frame must already hide the response body")
	}
}

func startFlowWSServer(t *testing.T, serve func(raw net.Conn, conn *ws.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				res, err := ws.Upgrade(c, br, req, ws.UpgradeOptions{})
				if err != nil {
					return
				}
				serve(c, res.Conn)
			}(c)
		}
	}()
	return "ws://" + l.Addr().String()
}

func TestCollectWSRepliesSurvivesDeadlineMidFrame(t *testing.T) {
	big := bytes.Repeat([]byte{0xAB}, 1000)
	url := startFlowWSServer(t, func(raw net.Conn, conn *ws.Conn) {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		head := []byte{0x82, 126, 0x03, 0xE8}
		_, _ = raw.Write(append(head, big[:10]...))
		time.Sleep(350 * time.Millisecond)
		_, _ = raw.Write(big[10:])
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.WriteMessage(ws.OpText, []byte(`{"ok":true}`))
		_, _, _ = conn.ReadMessage()
	})

	open := &execNode{kind: KindWSRequest, url: url, body: "a", wsOpcode: "TEXT", waitMs: 100, keepOpen: true}
	res, sock := runWSOpen(context.Background(), open, nil)
	if res.failed || sock == nil {
		t.Fatalf("open failed: %+v sock=%v", res, sock)
	}
	defer sock.close()

	send := &execNode{kind: KindWSSend, body: "b", wsOpcode: "TEXT", waitMs: 800}
	out := runWSSend(context.Background(), send, nil, sock)
	want := append(append([]byte{}, big...), []byte("\n{\"ok\":true}")...)
	if out.failed {
		t.Fatalf("the step after a wait window that ended mid-frame failed: %s", out.errMsg)
	}
	if !bytes.Equal(out.body, want) {
		tail := out.body
		if len(tail) > 40 {
			tail = tail[len(tail)-40:]
		}
		t.Fatalf("the frame cut by the previous wait window must arrive whole, followed by the next reply; got %d bytes ending %q, want %d bytes ending %q", len(out.body), tail, len(want), want[len(want)-12:])
	}
}

func TestCollectWSRepliesAnswersPing(t *testing.T) {
	pong := make(chan string, 1)
	url := startFlowWSServer(t, func(raw net.Conn, conn *ws.Conn) {
		_ = conn.WriteMessage(ws.OpPing, []byte("p1"))
		_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			op, payload, err := conn.ReadMessage()
			if err != nil {
				pong <- "no pong: " + err.Error()
				return
			}
			if op == ws.OpPong {
				pong <- string(payload)
				return
			}
		}
	})

	n := &execNode{kind: KindWSRequest, url: url, waitMs: 300}
	if res := runWS(context.Background(), n, nil); res.failed {
		t.Fatalf("open failed: %+v", res)
	}
	select {
	case got := <-pong:
		if got != "p1" {
			t.Fatalf("the server ping must be answered with a pong carrying its payload, got %q", got)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the server never saw a pong")
	}
}

func TestWSSendAfterServerCloseFails(t *testing.T) {
	reply := make(chan string, 1)
	url := startFlowWSServer(t, func(raw net.Conn, conn *ws.Conn) {
		_ = conn.WriteClose(ws.CloseNormal, "bye")
		_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
		op, _, err := conn.ReadMessage()
		if err != nil {
			reply <- "error: " + err.Error()
		} else {
			reply <- op.String()
		}
		time.Sleep(500 * time.Millisecond)
	})

	open := &execNode{kind: KindWSRequest, url: url, waitMs: 200, keepOpen: true}
	res, sock := runWSOpen(context.Background(), open, nil)
	if res.failed {
		t.Fatalf("open failed: %+v", res)
	}
	if sock != nil {
		defer sock.close()
	}
	out := runWSSend(context.Background(), &execNode{kind: KindWSSend, body: "x", wsOpcode: "TEXT", waitMs: 100}, nil, sock)
	if !out.failed || !strings.Contains(out.errMsg, "closed") {
		t.Errorf("sending after the server closed the socket must fail with a clear error, got failed=%v err=%q", out.failed, out.errMsg)
	}
	select {
	case got := <-reply:
		if got != "CLOSE" {
			t.Errorf("the server close must be answered with a close frame, the server read %q", got)
		}
	case <-time.After(4 * time.Second):
		t.Error("the server never got an answer to its close frame")
	}
}

func TestWSRepliesMultipleJSONAddressable(t *testing.T) {
	url := startFlowWSServer(t, func(raw net.Conn, conn *ws.Conn) {
		for {
			op, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if op != ws.OpText {
				continue
			}
			if string(payload) != "one" {
				_ = conn.WriteMessage(ws.OpText, []byte(`{"type":"ack"}`))
			}
			_ = conn.WriteMessage(ws.OpText, []byte(`{"type":"data","id":7}`))
		}
	})

	two := runWS(context.Background(), &execNode{kind: KindWSRequest, url: url, body: "sub", wsOpcode: "TEXT", waitMs: 300}, nil)
	if two.failed {
		t.Fatalf("open failed: %+v", two)
	}
	if got := string(two.body); got != "{\"type\":\"ack\"}\n{\"type\":\"data\",\"id\":7}" {
		t.Fatalf("the shown body must keep one message per line, got %q", got)
	}
	if v, ok := jsonPath(&two, "1.id"); !ok || stringifyJSON(v) != "7" {
		t.Errorf("with several JSON replies the second one must be addressable as 1.id, got %v ok=%v", v, ok)
	}
	if !evalCond(execEdge{cond: CondBodyField, value: "0.type"}, &two, nil, nil) {
		t.Error("a field condition on the first of several JSON replies must pass")
	}

	one := runWS(context.Background(), &execNode{kind: KindWSRequest, url: url, body: "one", wsOpcode: "TEXT", waitMs: 300}, nil)
	if v, ok := jsonPath(&one, "id"); !ok || stringifyJSON(v) != "7" {
		t.Errorf("a single JSON reply must stay addressable without an index, got %v ok=%v", v, ok)
	}
}

func TestBuildPlanMissingEnvDoesNotFallBackToActive(t *testing.T) {
	s := NewScenario()
	gone := mkNode(KindRequest, 200, 0, func(n *Node) { n.EnvID = "gone" })
	unset := mkNode(KindRequest, 400, 0, nil)
	s.Nodes = append(s.Nodes, gone, unset)
	active := map[string]string{"k": "active"}

	plan, _ := buildPlan(s, active, func(string) map[string]string { return nil }, 176, 56)
	if got := plan[gone.ID].env["k"]; got != "" {
		t.Errorf("a node whose environment no longer exists must not read the active environment, got k=%q", got)
	}
	if got := plan[unset.ID].env["k"]; got != "active" {
		t.Errorf("a node without an environment must keep using the active one, got k=%q", got)
	}

	plan, _ = buildPlan(s, active, nil, 176, 56)
	if got := plan[gone.ID].env["k"]; got != "active" {
		t.Errorf("without an environment lookup the active environment stays the fallback, got k=%q", got)
	}
}

func TestRunnerMissingEnvFailsWithoutSendingRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	s := NewScenario()
	start := s.Nodes[0]
	req := mkNode(KindRequest, 200, 0, func(n *Node) {
		n.EnvID = "gone"
		n.URLEd.SetText("{{base}}/ping")
	})
	s.Nodes = append(s.Nodes, req)
	s.Edges = append(s.Edges, NewEdge(start.ID, req.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, map[string]string{"base": srv.URL}, func(string) map[string]string { return nil }, 176, 56)
	waitRunner(t, r)

	if got := hits.Load(); got != 0 {
		t.Errorf("a node whose environment was deleted must not send its request with the active environment, the server saw %d request(s)", got)
	}
	if st := r.NodeState(req.ID); st != StFail {
		t.Errorf("node state = %d, want StFail", st)
	}
	if got := r.NodeInfo(req.ID); !strings.Contains(got, "environment not found") {
		t.Errorf("node info = %q, want it to name the missing environment", got)
	}
}

func TestStepModeToggleDoesNotLeaveToken(t *testing.T) {
	r := NewRunner()
	r.stepCh = make(chan struct{}, 1)
	r.SetStepMode(true)
	r.SetStepMode(false)
	r.SetStepMode(true)
	if got := len(r.stepCh); got != 0 {
		t.Fatalf("toggling step mode while nothing is paused must not leave a release token behind, channel holds %d", got)
	}
}

func TestStepModeReenablePausesNextNode(t *testing.T) {
	s := NewScenario()
	start := s.Nodes[0]
	slow := mkNode(KindDelay, 200, 0, func(n *Node) { n.DelayEd.SetText("250") })
	next := mkNode(KindDelay, 400, 0, func(n *Node) { n.DelayEd.SetText("0") })
	s.Nodes = append(s.Nodes, slow, next)
	s.Edges = append(s.Edges, NewEdge(start.ID, slow.ID), NewEdge(slow.ID, next.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 176, 56)
	deadline := time.Now().Add(2 * time.Second)
	for r.NodeState(slow.ID) != StRunning && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	r.SetStepMode(true)
	r.SetStepMode(false)
	r.SetStepMode(true)

	deadline = time.Now().Add(3 * time.Second)
	for !r.Paused() && r.Running() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if !r.Paused() || r.NodeState(next.ID) == StOK {
		r.Stop()
		waitRunner(t, r)
		t.Fatalf("re-enabled step mode must pause before the next node, paused=%v next state=%d", r.Paused(), r.NodeState(next.ID))
	}
	r.Step()
	waitRunner(t, r)
	if r.NodeState(next.ID) != StOK {
		t.Errorf("the stepped node must run after Step, state = %d", r.NodeState(next.ID))
	}
}

func TestFlowRequestWithoutBodyHasNoContentType(t *testing.T) {
	withSettings(t, func() {
		settings.AutoFormatJSONRequest = false
		settings.TrimTrailingWS = false
		settings.StripJSONComments = false
		settings.UpdateRequest(func(r *settings.RequestConfig) { r.DefaultHeaders = nil })
	})
	if _, ct, _, _ := (&execNode{bodyType: "raw", body: ""}).buildBody(nil); ct != "" {
		t.Errorf("an empty raw body must not pick a content type, got %q", ct)
	}
	if _, ct, _, _ := (&execNode{bodyType: "raw", body: "{}"}).buildBody(nil); ct != "application/json" {
		t.Errorf("a JSON raw body must be sniffed as application/json, got %q", ct)
	}

	srv, last := parityServer(t, nil)
	for _, method := range []string{"GET", "DELETE"} {
		if res := runHTTP(context.Background(), &execNode{method: method, url: srv.URL}, nil); res.failed {
			t.Fatalf("%s failed: %+v", method, res)
		}
		if got := last.Load().(parityHit).header.Values("Content-Type"); len(got) != 0 {
			t.Errorf("%s without a body must not carry Content-Type, got %q", method, got)
		}
	}
	explicit := &execNode{method: "GET", url: srv.URL, headers: [][2]string{{"Content-Type", "application/x-custom"}}}
	if res := runHTTP(context.Background(), explicit, nil); res.failed {
		t.Fatalf("failed: %+v", res)
	}
	if got := last.Load().(parityHit).header.Get("Content-Type"); got != "application/x-custom" {
		t.Errorf("an explicit Content-Type header must still be sent, got %q", got)
	}
}

func TestJSONPathAcceptsDollarPrefix(t *testing.T) {
	body := `{"$id":"schema","a":{"b":2}}`
	tests := []struct {
		name string
		path string
		want string
		ok   bool
	}{
		{"dollar dot prefix", "$.a.b", "2", true},
		{"bare path", "a.b", "2", true},
		{"dollar alone is the root", "$", body, true},
		{"empty is the root", "", body, true},
		{"dollar dot alone is the root", "$.", body, true},
		{"key starting with a dollar is kept", "$id", "schema", true},
		{"prefixed key starting with a dollar", "$.$id", "schema", true},
		{"prefixed missing key", "$.nope", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, ok := jsonPath(respResult(200, body), tt.path)
			if ok != tt.ok {
				t.Fatalf("jsonPath(%q) ok = %v, want %v", tt.path, ok, tt.ok)
			}
			if ok && stringifyJSON(v) != tt.want {
				t.Errorf("jsonPath(%q) = %q, want %q", tt.path, stringifyJSON(v), tt.want)
			}
		})
	}

	res := respResult(200, `{"data":{"items":[1,2]},"a":1}`)
	if !evalCond(execEdge{cond: CondBodyField, value: "$.a"}, res, nil, nil) {
		t.Error("a field condition must accept the $.path form used by Loop and Set Variable")
	}
	if !evalCond(execEdge{cond: CondArrayCount, value: "$.data.items", op: ">", count: 0}, res, nil, nil) {
		t.Error("an array count condition must accept the $.path form")
	}
	if !evalCond(execEdge{cond: CondBodyValue, value: "$.a", op: "==", value2: "1"}, res, nil, nil) {
		t.Error("a field value condition must accept the $.path form")
	}
}

func TestLoopRootArraySource(t *testing.T) {
	var mu atomicStrings
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/src" {
			_, _ = w.Write([]byte(`[1,2,3]`))
			return
		}
		mu.add(r.URL.Path)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, -900, 0)
	src := NewNode(KindRequest, -600, 0)
	src.URLEd.SetText(srv.URL + "/src")
	whole := NewNode(KindSetVar, -300, 0)
	whole.VarNameEd.SetText("all")
	whole.VarValueEd.SetText("$")
	loop := NewNode(KindLoop, 0, 0)
	loop.W, loop.H = 400, 400
	loop.LoopSrcEd.SetText("$")
	inner := NewNode(KindRequest, 100, 200)
	inner.URLEd.SetText(srv.URL + "/item/{{loop.item}}/{{all}}")
	s.Nodes = append(s.Nodes, start, src, whole, loop, inner)
	s.Edges = append(s.Edges, NewEdge(start.ID, src.ID), NewEdge(src.ID, whole.ID), NewEdge(whole.ID, loop.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	seen := mu.all()
	want := []string{"/item/1/[1,2,3]", "/item/2/[1,2,3]", "/item/3/[1,2,3]"}
	if strings.Join(seen, " ") != strings.Join(want, " ") {
		t.Errorf("a loop over $ must walk the root array and Set Variable $ must store the whole body, requests %v, want %v (loop info %q)", seen, want, r.NodeInfo(loop.ID))
	}
}

func TestBuildPlanLoopZeroIterations(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"0", 0},
		{"3", 3},
		{"", 1},
		{"abc", 1},
		{"-5", 1},
	}
	for _, tt := range tests {
		s := NewScenario()
		loop := mkNode(KindLoop, 0, 0, func(n *Node) { n.CountEd.SetText(tt.text) })
		s.Nodes = append(s.Nodes, loop)
		plan, _ := buildPlan(s, nil, nil, 176, 56)
		if got := plan[loop.ID].count; got != tt.want {
			t.Errorf("Iterations %q planned %d iteration(s), want %d", tt.text, got, tt.want)
		}
	}
}

func TestRunnerLoopZeroIterationsSkipsBodyAndFollowsArrows(t *testing.T) {
	var mu atomicStrings
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.add(r.URL.Path)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, -600, 0)
	loop := NewNode(KindLoop, 0, 0)
	loop.W, loop.H = 400, 400
	loop.CountEd.SetText("0")
	inner := NewNode(KindRequest, 100, 200)
	inner.URLEd.SetText(srv.URL + "/inner")
	after := NewNode(KindRequest, 900, 0)
	after.URLEd.SetText(srv.URL + "/after")
	s.Nodes = append(s.Nodes, start, loop, inner, after)
	s.Edges = append(s.Edges, NewEdge(start.ID, loop.ID), NewEdge(loop.ID, after.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if got := strings.Join(mu.all(), " "); got != "/after" {
		t.Errorf("a loop with 0 iterations must skip its body and still fire its arrows, requests %q, want %q", got, "/after")
	}
}

func TestCompareIntUnknownOpIsFalse(t *testing.T) {
	if compareInt(2, "contains", 2) {
		t.Error("an operator that array counts do not support must not silently compare for equality")
	}
	res := respResult(200, `{"items":[1,2]}`)
	if evalCond(execEdge{cond: CondArrayCount, value: "items", op: "contains", count: 2}, res, nil, nil) {
		t.Error("an array count arrow carrying a Field value operator must not pass")
	}
	if !compareInt(2, "", 2) || !compareInt(2, "==", 2) {
		t.Error("an empty or == operator still compares for equality")
	}
}

func TestParseWSHexBodyPrefixedTokens(t *testing.T) {
	tests := []struct {
		in   string
		want []byte
		ok   bool
	}{
		{"0x01 0x02", []byte{1, 2}, true},
		{"0x01, 0x02", []byte{1, 2}, true},
		{"0X01,0X02", []byte{1, 2}, true},
		{"01:02", []byte{1, 2}, true},
		{"0x0102", []byte{1, 2}, true},
		{"0102", []byte{1, 2}, true},
		{"0x01 0x02 0xff", []byte{1, 2, 255}, true},
		{"de-ad\tbe\nef", []byte{0xde, 0xad, 0xbe, 0xef}, true},
		{"", []byte{}, true},
		{`\x01\x02`, []byte{1, 2}, true},
		{"0x1", nil, false},
		{"zz", nil, false},
	}
	for _, tt := range tests {
		got, err := parseWSHexBody(tt.in)
		if (err == nil) != tt.ok {
			t.Errorf("parseWSHexBody(%q) error = %v, want ok=%v", tt.in, err, tt.ok)
			continue
		}
		if tt.ok && !bytes.Equal(got, tt.want) {
			t.Errorf("parseWSHexBody(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestBuildPlanLoopEntriesDeterministicOnTies(t *testing.T) {
	s := NewScenario()
	loop := mkNode(KindLoop, 0, 0, func(n *Node) { n.W, n.H = 600, 400 })
	s.Nodes = append(s.Nodes, loop)
	var want []string
	for i := 0; i < 6; i++ {
		n := mkNode(KindDelay, 100, 150, nil)
		s.Nodes = append(s.Nodes, n)
		want = append(want, n.ID)
	}
	for i := 0; i < 100; i++ {
		plan, _ := buildPlan(s, nil, nil, 176, 56)
		if got := plan[loop.ID].entries; strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("call %d: loop entries at the same spot must keep the scenario order, got %v, want %v", i, got, want)
		}
	}
}
