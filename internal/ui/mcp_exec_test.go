package ui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/ui/workspace"
)

func echoServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bin" {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{0x00, 0x81, 0xff, 0x10})
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"method": r.Method,
			"path":   r.URL.RequestURI(),
			"header": r.Header.Get("X-Test"),
			"auth":   r.Header.Get("Authorization"),
			"cookie": r.Header.Get("Cookie"),
			"body":   string(body),
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMCPExecuteSavedRequestWithEnvironment(t *testing.T) {
	ui := mcpTestUI(t)
	srv := echoServer(t)
	mustTool(t, ui, "create_environment", map[string]any{
		"name": "Local", "activate": true,
		"variables": []map[string]any{{"key": "base", "value": srv.URL}, {"key": "who", "value": "placeholder"}},
	})
	id := obj(mustTool(t, ui, "create_collection", map[string]any{"name": "C"}))["collection_id"].(string)
	mustTool(t, ui, "create_request", map[string]any{
		"collection_id": id, "name": "Echo", "method": "POST", "url": "{{base}}/echo?q={{who}}",
		"headers": []map[string]any{{"key": "X-Test", "value": "{{who}}"}},
		"body":    `{"n":"{{who}}"}`,
		"auth":    map[string]any{"type": "bearer", "token": "tok"},
		"cookies": []map[string]any{{"key": "c", "value": "1"}},
	})
	res := obj(mustTool(t, ui, "execute_request", map[string]any{"collection_id": id, "path": []int{0}}))
	if res["status_code"].(float64) != 200 {
		t.Fatalf("res = %v", res)
	}
	var echo map[string]string
	_ = json.Unmarshal([]byte(res["body"].(string)), &echo)
	if echo["method"] != "POST" || echo["path"] != "/echo?q=placeholder" || echo["header"] != "placeholder" || echo["body"] != `{"n":"placeholder"}` || echo["auth"] != "Bearer tok" || echo["cookie"] != "c=1" {
		t.Errorf("echo = %v", echo)
	}
	if len(arr(res["headers"])) == 0 || len(arr(res["sent_headers"])) == 0 {
		t.Error("headers must be reported")
	}

	res = obj(mustTool(t, ui, "execute_request", map[string]any{
		"collection_id": id, "path": []int{0}, "environment_id": "",
		"variables": map[string]string{"base": srv.URL, "who": "other"},
	}))
	_ = json.Unmarshal([]byte(res["body"].(string)), &echo)
	if echo["header"] != "other" {
		t.Errorf("override = %v", echo)
	}
	res = obj(mustTool(t, ui, "execute_request", map[string]any{"collection_id": id, "path": []int{0}, "environment_id": "Local"}))
	if res["status_code"].(float64) != 200 {
		t.Error("named environment")
	}
	toolErr(t, ui, "execute_request", map[string]any{"collection_id": id, "path": []int{0}, "environment_id": "missing"})
	toolErr(t, ui, "execute_request", map[string]any{"collection_id": id})
	toolErr(t, ui, "execute_request", map[string]any{"collection_id": "missing"})
	toolErr(t, ui, "execute_request", map[string]any{})
}

func TestMCPExecuteInlineAndTab(t *testing.T) {
	ui := mcpTestUI(t)
	srv := echoServer(t)
	res := obj(mustTool(t, ui, "execute_request", map[string]any{
		"request": map[string]any{"method": "PUT", "url": srv.URL + "/inline", "body": "x"},
	}))
	if !strings.Contains(res["body"].(string), `"method":"PUT"`) {
		t.Errorf("inline = %v", res)
	}
	bin := obj(mustTool(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": srv.URL + "/bin"}}))
	if bin["body_encoding"] != "base64" || bin["body"] != "AIH/EA==" {
		t.Errorf("binary = %v", bin)
	}
	cut := obj(mustTool(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": srv.URL + "/inline"}, "max_body_bytes": 5}))
	if cut["truncated"] != true || cut["body_bytes"].(float64) != 5 {
		t.Errorf("truncated = %v", cut)
	}
	toolErr(t, ui, "execute_request", map[string]any{"request": map[string]any{"method": "bad method"}})
	toolErr(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": ""}})
	toolErr(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": "http://127.0.0.1:1/x"}, "timeout_ms": 2000})

	tab := workspace.NewRequestTab("T")
	tab.Method = "DELETE"
	tab.URLInput.SetText(srv.URL + "/tab")
	ui.Tabs = append(ui.Tabs, tab)
	res = obj(mustTool(t, ui, "execute_request", map[string]any{"tab_index": 0}))
	if !strings.Contains(res["body"].(string), `"method":"DELETE"`) {
		t.Errorf("tab = %v", res)
	}
	toolErr(t, ui, "execute_request", map[string]any{"tab_index": 9})
	tab.Method = workspace.MethodWS
	toolErr(t, ui, "execute_request", map[string]any{"tab_index": 0})
	toolErr(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": "x"}, "in_ui": true})
}

func pumpUntil[T any](t *testing.T, rig *appSliderRig, ch <-chan T) T {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		rig.frame()
		select {
		case v := <-ch:
			return v
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out pumping frames")
		}
		time.Sleep(3 * time.Millisecond)
	}
}

func TestMCPExecuteInUIShowsResponseInTab(t *testing.T) {
	rig := newAppSliderRig(t)
	ui := rig.ui
	srv := echoServer(t)
	ui.Tabs = nil
	ui.ActiveIdx = -1
	ui.mcp.exec = func(f func()) { f() }
	id := obj(mustTool(t, ui, "create_collection", map[string]any{"name": "C"}))["collection_id"].(string)
	mustTool(t, ui, "create_request", map[string]any{"collection_id": id, "name": "Echo", "url": srv.URL + "/ui"})
	ui.mcp.exec = nil
	type out struct {
		v   any
		err error
	}
	ch := make(chan out, 1)
	go func() {
		v, err := ui.executeInUI(context.Background(), mcpExecArgs{mcpNodeRef: mcpNodeRef{CollectionID: id, Path: []int{0}}})
		ch <- out{v, err}
	}()
	r := pumpUntil(t, rig, ch)
	if r.err != nil {
		t.Fatal(r.err)
	}
	info := r.v.(map[string]any)
	if info["active"] != true || !strings.Contains(info["response_body"].(string), "/ui") || !strings.HasPrefix(info["status"].(string), "200") {
		t.Errorf("in ui = %v", info)
	}
	idx := info["index"].(int)
	if ui.ActiveIdx != idx || ui.Tabs[idx].LinkedNode == nil || ui.SidebarSection != "requests" {
		t.Error("the tab must be shown")
	}

	go func() {
		v, err := ui.executeInUI(context.Background(), mcpExecArgs{TabIndex: &idx})
		ch <- out{v, err}
	}()
	if r = pumpUntil(t, rig, ch); r.err != nil {
		t.Fatal(r.err)
	}
	bad := 7
	go func() {
		v, err := ui.executeInUI(context.Background(), mcpExecArgs{TabIndex: &bad})
		ch <- out{v, err}
	}()
	if r = pumpUntil(t, rig, ch); r.err == nil {
		t.Error("out of range tab")
	}
	go func() {
		v, err := ui.executeInUI(context.Background(), mcpExecArgs{mcpNodeRef: mcpNodeRef{CollectionID: id}})
		ch <- out{v, err}
	}()
	if r = pumpUntil(t, rig, ch); r.err == nil {
		t.Error("a collection is not a request")
	}
	go func() {
		v, err := ui.executeInUI(context.Background(), mcpExecArgs{mcpNodeRef: mcpNodeRef{CollectionID: "missing"}})
		ch <- out{v, err}
	}()
	if r = pumpUntil(t, rig, ch); r.err == nil {
		t.Error("missing collection")
	}
}

func TestMCPTabTools(t *testing.T) {
	ui := mcpTestUI(t)
	id := obj(mustTool(t, ui, "create_collection", map[string]any{"name": "C"}))["collection_id"].(string)
	mustTool(t, ui, "create_request", map[string]any{"collection_id": id, "name": "A", "url": "http://example.invalid/a", "open": true})
	mustTool(t, ui, "create_request", map[string]any{"collection_id": id, "name": "B", "url": "http://example.invalid/b", "open": true})
	tabs := arr(mustTool(t, ui, "list_tabs", map[string]any{}))
	if len(tabs) != 2 || obj(tabs[1])["active"] != true || obj(tabs[0])["collection_id"] != id {
		t.Fatalf("tabs = %v", tabs)
	}
	sel := obj(mustTool(t, ui, "select_tab", map[string]any{"index": 0}))
	if sel["active"] != true || ui.ActiveIdx != 0 {
		t.Error("select")
	}
	toolErr(t, ui, "select_tab", map[string]any{"index": 5})
	ui.Tabs[0].RespEditor.SetText(strings.Repeat("é", 10))
	got := obj(mustTool(t, ui, "get_tab", map[string]any{"index": 0, "max_body_chars": 5}))
	if got["response_truncated"] != true || got["response_body"] != "éé" {
		t.Errorf("get_tab = %v", got)
	}
	if obj(mustTool(t, ui, "get_tab", map[string]any{"index": 0}))["response_body"] == nil {
		t.Error("default body length")
	}
	toolErr(t, ui, "get_tab", map[string]any{"index": -1})
	toolErr(t, ui, "open_request", map[string]any{"collection_id": id})
	toolErr(t, ui, "open_request", map[string]any{"collection_id": "missing"})

	ui.Tabs[0].URLInput.SetText("http://example.invalid/changed")
	toolErr(t, ui, "close_tab", map[string]any{"index": 0})
	saved := obj(mustTool(t, ui, "save_tab", map[string]any{"index": 0}))
	if saved["dirty"] != false || ui.Collections[0].Data.Root.Children[0].Request.URL != "http://example.invalid/changed" {
		t.Errorf("save = %v", saved)
	}
	mustTool(t, ui, "close_tab", map[string]any{"index": 0})
	ui.Tabs[0].URLInput.SetText("http://example.invalid/edited")
	mustTool(t, ui, "close_tab", map[string]any{"index": 0, "discard": true})
	if len(ui.Tabs) != 0 {
		t.Error("tabs must be closed")
	}
	toolErr(t, ui, "close_tab", map[string]any{"index": 0})
	toolErr(t, ui, "save_tab", map[string]any{"index": 0})
	ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("loose"))
	toolErr(t, ui, "save_tab", map[string]any{"index": 0})
}

func TestMCPExecHelpers(t *testing.T) {
	if s, cut := truncRunes("abc", 0); s != "abc" || cut {
		t.Error("no limit")
	}
	if clampBody(0) != mcpDefaultBodyBytes || clampBody(1<<30) != mcpMaxBodyBytes || clampBody(10) != 10 {
		t.Error("clamp")
	}
	if b, enc := encodeBody([]byte("plain"), "text/plain"); b != "plain" || enc != "" {
		t.Error("text body")
	}
	text := []byte(strings.Repeat("\u0436", 10))
	for limit := 1; limit < len(text); limit++ {
		data, cut := cutBytes(text, limit)
		if b, enc := encodeBody(data, "text/plain; charset=utf-8"); !cut || enc != "" || len(data) > limit || len(data) < limit-1 || !strings.HasPrefix(string(text), b) {
			t.Fatalf("a text body cut at %d bytes stays text: %q enc=%q", limit, b, enc)
		}
	}
	if data, cut := cutBytes([]byte("abc"), 3); cut || string(data) != "abc" {
		t.Error("a body at the limit is not cut")
	}
	if data, cut := cutBytes([]byte("abc"), 0); !cut || len(data) != 0 {
		t.Error("zero limit")
	}
	if from, to := pageWindow(6, 1, int(^uint(0)>>1), 50); from != 1 || to != 6 {
		t.Errorf("a huge limit must not overflow: %d %d", from, to)
	}
	if from, to := pageWindow(6, 40, 2, 50); from != 6 || to != 6 {
		t.Errorf("offset past the end: %d %d", from, to)
	}
	if from, to := pageWindow(6, -3, 0, 4); from != 0 || to != 4 {
		t.Errorf("defaults: %d %d", from, to)
	}
}

func TestMCPExecuteSaveTo(t *testing.T) {
	ui := mcpTestUI(t)
	srv := echoServer(t)
	path := filepath.Join(t.TempDir(), "out.bin")
	res := obj(mustTool(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": srv.URL + "/bin"}, "save_to": path, "max_body_bytes": 1}))
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 4 || res["body_bytes"].(float64) != 4 || res["saved_to"] != path || res["body"] != "" {
		t.Fatalf("save_to = %v data=%v err=%v", res, data, err)
	}
	var posts atomic.Int64
	counter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if r.URL.Path == "/cut" {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "partial")
			return
		}
		_, _ = io.WriteString(w, "fresh")
	}))
	defer counter.Close()
	toolErr(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": counter.URL, "method": "POST"}, "save_to": filepath.Join(t.TempDir(), "missing", "x")})
	if posts.Load() != 0 {
		t.Error("a bad save_to path is rejected before the request is sent")
	}
	toolErr(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": counter.URL + "/cut"}, "save_to": path})
	if kept, _ := os.ReadFile(path); len(kept) != 4 {
		t.Errorf("a failed download must not replace the existing file: %q", kept)
	}
	if left, _ := filepath.Glob(path + ".*.part"); len(left) != 0 {
		t.Errorf("temp files left behind: %v", left)
	}
	mustTool(t, ui, "execute_request", map[string]any{"request": map[string]any{"url": counter.URL}, "save_to": path})
	if got, _ := os.ReadFile(path); string(got) != "fresh" {
		t.Errorf("a finished download replaces the file: %q", got)
	}
	for _, tool := range ui.mcpServer().Tools() {
		if tool.Name == "execute_request" && !strings.Contains(string(tool.InputSchema), `"save_to"`) {
			t.Error("save_to is part of the execute_request schema")
		}
	}
	ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("t"))
	toolErr(t, ui, "execute_request", map[string]any{"tab_index": 0, "in_ui": true, "save_to": path})
}

func TestMCPExecuteInUISendsOneRequestInLoadTestMode(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, `{"pong":true}`)
	}))
	defer srv.Close()
	ui := mcpTabsUI(t, "first")
	i := obj(mustTool(t, ui, "new_tab", map[string]any{"url": srv.URL}))["index"]

	out := obj(mustTool(t, ui, "execute_request", map[string]any{"tab_index": i, "in_ui": true}))
	if !strings.Contains(toString(out["response_body"]), "pong") || hits.Load() != 1 {
		t.Fatalf("plain in_ui send: hits=%d out=%v", hits.Load(), out)
	}

	st := obj(mustTool(t, ui, "run_load_test", map[string]any{"index": i, "iterations": 3, "workers": 1}))
	if st["completed"].(float64) != 3 || hits.Load() != 4 {
		t.Fatalf("load test: hits=%d st=%v", hits.Load(), st)
	}

	out = obj(mustTool(t, ui, "execute_request", map[string]any{"tab_index": i, "in_ui": true}))
	if !strings.Contains(toString(out["status"]), "200") || !strings.Contains(toString(out["response_body"]), "pong") {
		t.Errorf("in_ui after a load test returns the response: %v", out)
	}
	if hits.Load() != 5 {
		t.Errorf("in_ui after a load test sends exactly one request, hits=%d", hits.Load())
	}
	if st := obj(mustTool(t, ui, "get_load_test", map[string]any{"index": i})); st["running"] != false || st["completed"].(float64) != 3 {
		t.Errorf("the load test is not restarted: %v", st)
	}

	mustTool(t, ui, "run_load_test", map[string]any{"index": i, "duration_sec": 30, "delay_ms": 20, "workers": 1, "wait": false})
	if msg := toolErr(t, ui, "execute_request", map[string]any{"tab_index": i, "in_ui": true}); !strings.Contains(msg, "load test") {
		t.Errorf("in_ui while a load test runs = %s", msg)
	}
	if st := obj(mustTool(t, ui, "get_load_test", map[string]any{"index": i})); st["running"] != true {
		t.Errorf("in_ui must not stop a running load test: %v", st)
	}
	mustTool(t, ui, "stop_load_test", map[string]any{"index": i})
	waitFor(t, func() bool {
		return obj(mustTool(t, ui, "get_load_test", map[string]any{"index": i}))["running"] == false
	})
}
