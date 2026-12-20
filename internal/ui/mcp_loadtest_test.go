package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestMCPLoadTest(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path]++
		mu.Unlock()
	}))
	defer srv.Close()
	ui := mcpTabsUI(t, "first")
	tab := obj(mustTool(t, ui, "new_tab", map[string]any{"url": srv.URL + "/{{id}}"}))
	i := tab["index"]

	st := obj(mustTool(t, ui, "get_load_test", map[string]any{"index": i}))
	if st["started"] != false || obj(st["config"])["iterations"].(float64) != 100 {
		t.Fatalf("idle = %v", st)
	}
	toolErr(t, ui, "run_load_test", map[string]any{"index": i, "mode": "forever"})
	toolErr(t, ui, "run_load_test", map[string]any{"index": i, "workers": 0})
	toolErr(t, ui, "run_load_test", map[string]any{"index": i, "iterations": 1, "environment_id": "missing"})
	toolErr(t, ui, "run_load_test", map[string]any{"index": 9})
	toolErr(t, ui, "run_load_test", map[string]any{"index": i, "iterations": 1, "workers": 5000000})
	toolErr(t, ui, "run_load_test", map[string]any{"index": i, "iterations": 1, "variables": []map[string]any{{"name": "id", "values": []string{"1,2"}}}})
	toolErr(t, ui, "run_load_test", map[string]any{"index": i, "iterations": 7, "variables": []map[string]any{{"name": "ok", "values": []string{"1"}}, {"name": " ", "values": []string{"2"}}}})
	st = obj(mustTool(t, ui, "get_load_test", map[string]any{"index": i}))
	if obj(st["config"])["iterations"].(float64) != 100 || len(arr(obj(st["config"])["variables"])) != 0 || ui.Tabs[int(i.(float64))].RunOpen {
		t.Errorf("a rejected run_load_test must leave the tab untouched: %v", st)
	}

	st = obj(mustTool(t, ui, "run_load_test", map[string]any{
		"index": i, "iterations": 4, "workers": 2, "environment_id": "",
		"variables": []map[string]any{{"name": "id", "values": []string{"a", "b"}}},
	}))
	if st["completed"].(float64) != 4 || st["running"] != false || st["stopped"] != false || obj(st["config"])["mode"] != "iterations" {
		t.Fatalf("run = %v", st)
	}
	if obj(arr(st["statuses"])[0])["status"].(float64) != 200 || obj(st["latency_ms"])["p99"] == nil {
		t.Errorf("stats = %v", st)
	}
	mu.Lock()
	if seen["/a"] != 2 || seen["/b"] != 2 {
		t.Errorf("variables cycle: %v", seen)
	}
	mu.Unlock()

	st = obj(mustTool(t, ui, "run_load_test", map[string]any{"index": i, "duration_sec": 30, "delay_ms": 20, "workers": 1, "wait": false}))
	if st["running"] != true || obj(st["config"])["mode"] != "duration" {
		t.Fatalf("background run = %v", st)
	}
	st = obj(mustTool(t, ui, "stop_load_test", map[string]any{"index": i}))
	if st["was_running"] != true {
		t.Errorf("stop = %v", st)
	}
	waitFor(t, func() bool {
		return obj(mustTool(t, ui, "get_load_test", map[string]any{"index": i}))["running"] == false
	})
	if st := obj(mustTool(t, ui, "get_load_test", map[string]any{"index": i})); st["stopped"] != true {
		t.Errorf("stopped = %v", st)
	}
	ws := obj(mustTool(t, ui, "new_tab", map[string]any{"method": "WS", "url": "ws://example.invalid"}))
	if msg := toolErr(t, ui, "run_load_test", map[string]any{"index": ws["index"]}); !strings.Contains(msg, "WebSocket") {
		t.Errorf("ws = %s", msg)
	}
}
