package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer() *Server {
	s := NewServer("test", "0.0.1")
	s.SetInstructions("use the tools")
	s.AddTool(Tool{
		Name:        "echo",
		Description: "echoes",
		InputSchema: ObjectSchema(map[string]any{"text": map[string]any{"type": "string"}}, "text"),
		ReadOnly:    true,
		Handler: func(_ context.Context, args json.RawMessage) (any, error) {
			var p struct {
				Text string `json:"text"`
			}
			if err := Bind(args, &p); err != nil {
				return nil, err
			}
			return map[string]string{"echo": p.Text}, nil
		},
	})
	s.AddTool(Tool{
		Name:        "fail",
		Destructive: true,
		Handler: func(context.Context, json.RawMessage) (any, error) {
			return nil, errors.New("boom")
		},
	})
	s.AddTool(Tool{
		Name: "panic",
		Handler: func(context.Context, json.RawMessage) (any, error) {
			panic("x")
		},
	})
	s.AddTool(Tool{
		Name: "plain",
		Handler: func(context.Context, json.RawMessage) (any, error) {
			return "plain text", nil
		},
	})
	s.AddTool(Tool{
		Name: "raw",
		Handler: func(context.Context, json.RawMessage) (any, error) {
			return TextResult("custom", true), nil
		},
	})
	s.AddTool(Tool{
		Name: "nilres",
		Handler: func(context.Context, json.RawMessage) (any, error) {
			return nil, nil
		},
	})
	return s
}

func call(t *testing.T, s *Server, body string) map[string]any {
	t.Helper()
	out, ok := s.Handle(context.Background(), []byte(body))
	if !ok {
		t.Fatalf("no response for %s", body)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("bad json %s: %v", out, err)
	}
	return m
}

func TestInitializeNegotiatesVersion(t *testing.T) {
	s := newTestServer()
	m := call(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	res := m["result"].(map[string]any)
	if res["protocolVersion"] != "2025-03-26" {
		t.Errorf("version = %v", res["protocolVersion"])
	}
	if res["instructions"] != "use the tools" {
		t.Errorf("instructions = %v", res["instructions"])
	}
	m = call(t, s, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if m["result"].(map[string]any)["protocolVersion"] != LatestProtocolVersion {
		t.Error("unknown version must fall back to the latest")
	}
}

func TestToolsListDescribesTools(t *testing.T) {
	s := newTestServer()
	m := call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools := m["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 6 {
		t.Fatalf("tools = %d", len(tools))
	}
	echo := tools[0].(map[string]any)
	if echo["name"] != "echo" || echo["annotations"].(map[string]any)["readOnlyHint"] != true {
		t.Errorf("echo descriptor = %v", echo)
	}
	fail := tools[1].(map[string]any)
	if fail["annotations"].(map[string]any)["destructiveHint"] != true {
		t.Errorf("fail descriptor = %v", fail)
	}
	if fail["inputSchema"].(map[string]any)["type"] != "object" {
		t.Error("missing schema must default to an object schema")
	}
}

func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	res, ok := m["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", m)
	}
	content := res["content"].([]any)
	isErr, _ := res["isError"].(bool)
	return content[0].(map[string]any)["text"].(string), isErr
}

func TestToolsCall(t *testing.T) {
	s := newTestServer()
	txt, isErr := toolText(t, call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`))
	if isErr || !strings.Contains(txt, `"echo": "hi"`) {
		t.Errorf("echo = %q %v", txt, isErr)
	}
	txt, isErr = toolText(t, call(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"fail"}}`))
	if !isErr || txt != "boom" {
		t.Errorf("fail = %q %v", txt, isErr)
	}
	txt, isErr = toolText(t, call(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"panic","arguments":null}}`))
	if !isErr || txt != "tool panicked" {
		t.Errorf("panic = %q %v", txt, isErr)
	}
	txt, _ = toolText(t, call(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"plain"}}`))
	if txt != "plain text" {
		t.Errorf("plain = %q", txt)
	}
	txt, isErr = toolText(t, call(t, s, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"raw"}}`))
	if txt != "custom" || !isErr {
		t.Errorf("raw = %q", txt)
	}
	txt, _ = toolText(t, call(t, s, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"nilres"}}`))
	if txt != "ok" {
		t.Errorf("nil = %q", txt)
	}
	txt, isErr = toolText(t, call(t, s, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo","arguments":{"text":5}}}`))
	if !isErr || !strings.Contains(txt, "invalid arguments") {
		t.Errorf("bad args = %q", txt)
	}
}

func TestProtocolErrors(t *testing.T) {
	s := newTestServer()
	cases := map[string]float64{
		`{"jsonrpc":"2.0","id":1,"method":"nope"}`:                               CodeMethodNotFound,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"zzz"}}`: CodeInvalidParams,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`:             CodeInvalidParams,
		`{"jsonrpc":"2.0","id":1}`:                                               CodeInvalidRequest,
		`{not json`:                                                              CodeParseError,
		`   `:                                                                    CodeParseError,
	}
	for body, code := range cases {
		m := call(t, s, body)
		e, ok := m["error"].(map[string]any)
		if !ok || e["code"].(float64) != code {
			t.Errorf("%s: error = %v, want %v", body, m["error"], code)
		}
	}
}

func TestNotificationsHaveNoResponse(t *testing.T) {
	s := newTestServer()
	if _, ok := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); ok {
		t.Error("a notification must not be answered")
	}
	if _, ok := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0"}`)); ok {
		t.Error("an empty notification must not be answered")
	}
}

func TestBatch(t *testing.T) {
	s := newTestServer()
	out, ok := s.Handle(context.Background(), []byte(`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":2,"method":"prompts/list"}]`))
	if !ok {
		t.Fatal("batch must be answered")
	}
	var arr []map[string]any
	if err := json.Unmarshal(out, &arr); err != nil || len(arr) != 2 {
		t.Fatalf("batch = %s", out)
	}
	if _, ok := s.Handle(context.Background(), []byte(`[{"jsonrpc":"2.0","method":"x"}]`)); ok {
		t.Error("all-notification batch must not be answered")
	}
	out, _ = s.Handle(context.Background(), []byte(`[1,`))
	if !bytes.Contains(out, []byte("parse error")) {
		t.Errorf("broken batch = %s", out)
	}
}

func TestListMethods(t *testing.T) {
	s := newTestServer()
	for _, m := range []string{"resources/list", "resources/templates/list", "prompts/list", "ping"} {
		r := call(t, s, `{"jsonrpc":"2.0","id":"a","method":"`+m+`"}`)
		if _, ok := r["result"]; !ok {
			t.Errorf("%s: %v", m, r)
		}
	}
}

func TestAddToolReplacesAndIgnoresInvalid(t *testing.T) {
	s := NewServer("x", "1")
	s.AddTool(Tool{Name: ""})
	s.AddTool(Tool{Name: "a"})
	h := func(context.Context, json.RawMessage) (any, error) { return "1", nil }
	s.AddTool(Tool{Name: "a", Handler: h})
	s.AddTool(Tool{Name: "a", Description: "second", Handler: h})
	tools := s.Tools()
	if len(tools) != 1 || tools[0].Description != "second" {
		t.Errorf("tools = %+v", tools)
	}
}

func TestBindAndSchema(t *testing.T) {
	var v struct{ A int }
	if err := Bind(nil, &v); err != nil {
		t.Error(err)
	}
	if err := Bind(json.RawMessage(`[`), &v); err == nil {
		t.Error("broken args must fail")
	}
	var m map[string]any
	_ = json.Unmarshal(ObjectSchema(nil), &m)
	if m["type"] != "object" || m["required"] != nil {
		t.Errorf("schema = %v", m)
	}
}

func post(h http.Handler, host, origin, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://"+host+EndpointPath, strings.NewReader(body))
	r.Host = host
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHTTPHandler(t *testing.T) {
	s := newTestServer()
	w := post(s, "127.0.0.1:1", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if w.Code != 200 || w.Header().Get(SessionHeader) == "" || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("initialize = %d %v", w.Code, w.Header())
	}
	if w := post(s, "localhost:1", "http://localhost:3000", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); w.Code != http.StatusAccepted {
		t.Errorf("notification = %d", w.Code)
	}
	if w := post(s, "example.invalid", "", `{}`); w.Code != http.StatusForbidden {
		t.Errorf("foreign host = %d", w.Code)
	}
	if w := post(s, "127.0.0.1:1", "http://example.invalid", `{}`); w.Code != http.StatusForbidden {
		t.Errorf("foreign origin = %d", w.Code)
	}
	if w := post(s, "127.0.0.1:1", "null", `{}`); w.Code != http.StatusForbidden {
		t.Errorf("null origin = %d", w.Code)
	}
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		r := httptest.NewRequest(m, "http://127.0.0.1"+EndpointPath, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		want := http.StatusMethodNotAllowed
		if m == http.MethodDelete {
			want = http.StatusOK
		}
		if w.Code != want {
			t.Errorf("%s = %d", m, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/other", nil)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("path = %d", w.Code)
	}
}

func TestOriginRules(t *testing.T) {
	ok := []string{"", "http://127.0.0.1:5", "http://[::1]:9", "https://localhost"}
	bad := []string{"null", "http://example.invalid", "::", "http://"}
	for _, o := range ok {
		if !originAllowed(o) {
			t.Errorf("%q should be allowed", o)
		}
	}
	for _, o := range bad {
		if originAllowed(o) {
			t.Errorf("%q should be rejected", o)
		}
	}
}

func TestStartStopOverLoopback(t *testing.T) {
	s := newTestServer()
	if err := s.Start("example.invalid:0"); err == nil {
		t.Error("non-loopback bind must fail")
	}
	if err := s.Start("nohostport"); err == nil {
		t.Error("bad address must fail")
	}
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Stop() }()
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Error("second start must be a no-op")
	}
	if !s.Running() || s.Addr() == "" || !strings.HasSuffix(s.URL(), EndpointPath) {
		t.Fatalf("running=%v addr=%q", s.Running(), s.Addr())
	}
	resp, err := http.Post(s.URL(), "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"x"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !bytes.Contains(data, []byte(`echo`)) {
		t.Errorf("body = %s", data)
	}
	if err := s.Stop(); err != nil {
		t.Error(err)
	}
	if s.Running() || s.Addr() != "" || s.URL() != "" {
		t.Error("stopped server must report no address")
	}
	if err := s.Stop(); err != nil {
		t.Error("second stop must be a no-op")
	}
}

func TestTooLargeBody(t *testing.T) {
	s := newTestServer()
	big := strings.Repeat("a", maxBodyBytes+2)
	w := post(s, "127.0.0.1:1", "", big)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("code = %d", w.Code)
	}
}

func TestEncodeValue(t *testing.T) {
	if encodeValue([]byte("b")) != "b" {
		t.Error("bytes")
	}
	if !strings.Contains(encodeValue(func() {}), "unsupported") {
		t.Error("unencodable value must report the error")
	}
}
