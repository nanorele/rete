package ui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/pkg/mcp"

	"github.com/nanorele/gio/app"
)

func mcpTestUI(t *testing.T) *AppUI {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.ActiveIdx = -1
	ui.mcp.exec = func(f func()) { f() }
	t.Cleanup(func() {
		ui.closeMCP()
		waitBackgroundSaves(ui)
	})
	return ui
}

func callTool(t *testing.T, ui *AppUI, name string, args any) (string, bool) {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + string(params) + `}`
	out, ok := ui.mcpServer().Handle(context.Background(), []byte(body))
	if !ok {
		t.Fatalf("%s: no response", name)
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if resp.Error != nil {
		t.Fatalf("%s: protocol error %s", name, resp.Error.Message)
	}
	return resp.Result.Content[0].Text, resp.Result.IsError
}

func mustTool(t *testing.T, ui *AppUI, name string, args any) any {
	t.Helper()
	txt, isErr := callTool(t, ui, name, args)
	if isErr {
		t.Fatalf("%s failed: %s", name, txt)
	}
	var v any
	if err := json.Unmarshal([]byte(txt), &v); err != nil {
		return txt
	}
	return v
}

func toolErr(t *testing.T, ui *AppUI, name string, args any) string {
	t.Helper()
	txt, isErr := callTool(t, ui, name, args)
	if !isErr {
		t.Fatalf("%s must fail, got %s", name, txt)
	}
	return txt
}

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func arr(v any) []any {
	a, _ := v.([]any)
	return a
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestMCPConfigDefaultsAndRoundTrip(t *testing.T) {
	setupTestConfigDir(t)
	cfg := loadMCPConfig()
	if cfg.Enabled || cfg.Port != mcpDefaultPort {
		t.Errorf("default = %+v", cfg)
	}
	if err := saveMCPConfig(mcpConfig{Enabled: true, Port: 4242}); err != nil {
		t.Fatal(err)
	}
	if got := loadMCPConfig(); !got.Enabled || got.Port != 4242 {
		t.Errorf("round trip = %+v", got)
	}
	if err := os.WriteFile(mcpConfigPath(), []byte(`{"port":99999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadMCPConfig(); got.Port != mcpDefaultPort {
		t.Errorf("invalid port must fall back, got %d", got.Port)
	}
}

func TestMCPToggleStartsStopsAndPersists(t *testing.T) {
	ui := mcpTestUI(t)
	ui.mcp.cfg.Port = freePort(t)
	ui.wireMCPTitlebar()
	if ui.TitleBar.MCP.On || ui.TitleBar.MCP.URL != "" {
		t.Fatal("MCP starts off")
	}
	ui.toggleMCP()
	if !ui.mcpRunning() || !loadMCPConfig().Enabled {
		t.Fatalf("toggle must start and persist: err=%q", ui.mcp.err)
	}
	ui.wireMCPTitlebar()
	want := "http://127.0.0.1:" + strconv.Itoa(ui.mcp.cfg.Port) + "/mcp"
	if !ui.TitleBar.MCP.On || ui.TitleBar.MCP.URL != want {
		t.Errorf("titlebar = %+v", ui.TitleBar.MCP)
	}
	ui.TitleBar.MCP.OnToggle()
	if ui.mcpRunning() || loadMCPConfig().Enabled {
		t.Error("second toggle must stop and persist")
	}
}

func TestMCPStartFailureIsReported(t *testing.T) {
	ui := mcpTestUI(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	ui.mcp.cfg.Port = ln.Addr().(*net.TCPAddr).Port
	ui.toggleMCP()
	if ui.mcpRunning() || ui.mcp.err == "" || loadMCPConfig().Enabled {
		t.Errorf("busy port: running=%v err=%q", ui.mcpRunning(), ui.mcp.err)
	}
	ui.wireMCPTitlebar()
	if ui.TitleBar.MCP.Err == "" {
		t.Error("the error must reach the title bar")
	}
}

func TestMCPInitStartsWhenEnabled(t *testing.T) {
	setupTestConfigDir(t)
	port := freePort(t)
	if err := saveMCPConfig(mcpConfig{Enabled: true, Port: port}); err != nil {
		t.Fatal(err)
	}
	ui := NewAppUI()
	defer ui.closeMCP()
	if !ui.mcpRunning() {
		t.Fatalf("enabled config must start the server: %q", ui.mcp.err)
	}
	ui.persistForExit()
	if ui.mcpRunning() {
		t.Error("exit must stop the server")
	}
}

func TestOnUIRunsThroughFrameQueue(t *testing.T) {
	rig := newAppSliderRig(t)
	ui := rig.ui
	done := make(chan any, 1)
	go func() {
		v, _ := ui.onUI(context.Background(), func() (any, error) { return len(ui.Tabs), nil })
		done <- v
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rig.frame()
		select {
		case v := <-done:
			if v != 1 {
				t.Errorf("value = %v", v)
			}
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the UI task never ran")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestOnUIErrorsTimeoutAndPanic(t *testing.T) {
	ui := mcpTestUI(t)
	if _, err := ui.onUI(context.Background(), func() (any, error) { return nil, errors.New("nope") }); err == nil || err.Error() != "nope" {
		t.Errorf("err = %v", err)
	}
	if _, err := ui.onUI(context.Background(), func() (any, error) { panic("x") }); err == nil {
		t.Error("a panic must become an error")
	}
	ui.mcp.exec = func(func()) {}
	prev := mcpUITimeout
	mcpUITimeout = 20 * time.Millisecond
	defer func() { mcpUITimeout = prev }()
	if _, err := ui.onUI(context.Background(), func() (any, error) { return 1, nil }); err != errMCPUIBusy {
		t.Errorf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ui.onUI(ctx, func() (any, error) { return 1, nil }); err != context.Canceled {
		t.Errorf("cancelled err = %v", err)
	}
	if _, err := ui.onUI(nil, func() (any, error) { return 1, nil }); err != errMCPUIBusy {
		t.Errorf("nil ctx err = %v", err)
	}
}

func TestMCPToolsAreRegistered(t *testing.T) {
	ui := mcpTestUI(t)
	names := map[string]bool{}
	for _, tool := range ui.mcpServer().Tools() {
		names[tool.Name] = true
		var schema map[string]any
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil || schema["type"] != "object" {
			t.Errorf("%s: bad schema %s", tool.Name, tool.InputSchema)
		}
		if tool.Description == "" {
			t.Errorf("%s: no description", tool.Name)
		}
	}
	for _, want := range []string{
		"list_collections", "get_node", "create_collection", "create_folder", "create_request", "update_request",
		"rename_node", "duplicate_node", "move_node", "move_collection", "reorder_collections", "delete_node",
		"add_collection_separator", "set_expanded", "set_all_expanded", "export_collection", "import_collection",
		"list_tabs", "get_tab", "open_request", "select_tab", "close_tab", "save_tab", "execute_request",
		"list_environments", "get_environment", "create_environment", "update_environment", "duplicate_environment",
		"delete_environment", "set_active_environment", "add_environment_separator", "reorder_environments",
		"export_environment", "import_environment",
		"list_scenarios", "get_scenario", "create_scenario", "update_scenario", "add_scenario_node", "update_scenario_node",
		"delete_scenario_node", "add_scenario_edge", "update_scenario_edge", "delete_scenario_edge", "add_request_to_scenario",
		"rename_scenario", "duplicate_scenario", "delete_scenario", "add_scenario_separator", "reorder_scenarios",
		"import_scenario", "export_scenario", "open_scenario", "run_scenario", "stop_scenario", "get_scenario_runs",
		"get_settings", "update_settings", "reset_settings", "get_app_state", "set_sidebar_section", "set_settings_open",
		"get_table", "set_table_mode", "update_table_columns", "sort_table", "get_table_rows", "filter_table",
		"select_table", "open_table_cell", "table_up",
		"new_tab", "update_tab", "duplicate_tab", "move_tab", "close_tabs", "close_inactive_tabs", "save_tab_as", "cancel_request",
		"har_load", "har_info", "har_list_entries", "har_get_entry", "har_list_files", "har_get_file", "har_select",
		"har_open_entry", "har_export", "har_clear",
		"mitm_status", "mitm_start", "mitm_stop", "mitm_set_options", "mitm_list_flows", "mitm_get_flow", "mitm_open_flow",
		"mitm_annotate_flow", "mitm_select_flow", "mitm_delete_flows", "mitm_list_intercepted", "mitm_forward", "mitm_drop",
		"mitm_get_rules", "mitm_set_match_replace", "mitm_set_scope", "mitm_set_intercept_conditions", "mitm_set_target",
		"mitm_remove_target", "mitm_list_ws_messages",
		"netlimit_status", "netlimit_list_processes", "netlimit_configure", "netlimit_start", "netlimit_pause", "netlimit_stop",
		"ws_connect", "ws_disconnect", "ws_send", "ws_get_messages", "ws_clear_messages", "ws_set_options",
		"browser_status", "browser_open", "browser_navigate", "browser_tab_action", "browser_set_recording",
		"browser_list_requests", "browser_get_request", "browser_open_request", "browser_clear_requests", "browser_export_har",
		"import_curl", "get_curl", "resolve_variables", "list_dynamic_variables", "get_example", "show_example",
		"run_load_test", "get_load_test", "stop_load_test",
	} {
		if !names[want] {
			t.Errorf("tool %s is missing", want)
		}
	}
}

func TestMCPOverHTTPWithFramePump(t *testing.T) {
	rig := newAppSliderRig(t)
	ui := rig.ui
	ui.mcp.cfg.Port = freePort(t)
	if !ui.startMCP() {
		t.Fatal(ui.mcp.err)
	}
	defer ui.closeMCP()
	url := ui.mcp.server.URL()
	type res struct {
		body string
		err  error
	}
	done := make(chan res, 1)
	go func() {
		resp, err := http.Post(url, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"create_collection","arguments":{"name":"Via HTTP"}}}`))
		if err != nil {
			done <- res{err: err}
			return
		}
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		done <- res{body: string(data)}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rig.frame()
		select {
		case r := <-done:
			if r.err != nil || !strings.Contains(r.body, "Via HTTP") {
				t.Fatalf("response = %q %v", r.body, r.err)
			}
			if len(ui.Collections) != 1 || ui.Collections[0].Data.Name != "Via HTTP" {
				t.Error("the collection must appear in the UI state")
			}
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("no response over HTTP")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestSchemaHelpers(t *testing.T) {
	if pEnum("d", "a")["enum"].([]string)[0] != "a" {
		t.Error("enum")
	}
	if pObj("d", nil)["properties"] != nil {
		t.Error("nil props stay absent")
	}
	s := mcp.ObjectSchema(map[string]any{"x": pInt("")})
	if !strings.Contains(string(s), "integer") {
		t.Error("int schema")
	}
}

func shortMCPTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	prev := mcpUITimeout
	mcpUITimeout = d
	t.Cleanup(func() { mcpUITimeout = prev })
}

func TestOnUITimeoutCancelsQueuedTask(t *testing.T) {
	ui := mcpTestUI(t)
	shortMCPTimeout(t, 20*time.Millisecond)
	var queued []func()
	ui.mcp.exec = func(f func()) { queued = append(queued, f) }
	called := false
	if _, err := ui.onUI(context.Background(), func() (any, error) { called = true; return 1, nil }); err != errMCPUIBusy {
		t.Fatalf("err = %v", err)
	}
	if len(queued) != 1 {
		t.Fatalf("queued = %d", len(queued))
	}
	queued[0]()
	if called {
		t.Error("a task that timed out must not run when the queue is drained later")
	}
}

func TestOnUIWaitsForStartedTask(t *testing.T) {
	ui := mcpTestUI(t)
	shortMCPTimeout(t, 20*time.Millisecond)
	ui.mcp.exec = func(f func()) { go f() }
	v, err := ui.onUI(context.Background(), func() (any, error) {
		time.Sleep(80 * time.Millisecond)
		return "applied", nil
	})
	if err != nil || v != "applied" {
		t.Fatalf("v = %v, err = %v; a task that already started must report its result", v, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	ui.mcp.exec = func(f func()) { go f() }
	go func() {
		<-started
		cancel()
	}()
	v, err = ui.onUI(ctx, func() (any, error) {
		close(started)
		time.Sleep(40 * time.Millisecond)
		return "kept", nil
	})
	if err != nil || v != "kept" {
		t.Fatalf("v = %v, err = %v; cancelling after the start must not hide the result", v, err)
	}
}

func TestOnUICancelBeforeStart(t *testing.T) {
	ui := mcpTestUI(t)
	var queued []func()
	ui.mcp.exec = func(f func()) { queued = append(queued, f) }
	called := false
	fn := func() (any, error) { called = true; return 1, nil }

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	if _, err := ui.onUI(ctx, fn); err != context.Canceled {
		t.Fatalf("err = %v", err)
	}
	for _, f := range queued {
		f()
	}
	if called {
		t.Error("a task cancelled before it started must not run")
	}

	queued = nil
	done, stop := context.WithCancel(context.Background())
	stop()
	if _, err := ui.onUI(done, fn); err != context.Canceled {
		t.Fatalf("err = %v", err)
	}
	if len(queued) != 0 || called {
		t.Error("an already cancelled call must not queue the task")
	}
}

func TestOnUIRunsQueuedTaskOnce(t *testing.T) {
	ui := mcpTestUI(t)
	ui.mcp.exec = nil
	prevMin := minimizedWindow
	minimizedWindow = func(uintptr) bool { return true }
	t.Cleanup(func() { minimizedWindow = prevMin })
	calls := 0
	res := make(chan error, 1)
	go func() {
		_, err := ui.onUI(context.Background(), func() (any, error) { calls++; return nil, nil })
		res <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ui.uiTaskMu.Lock()
		n := len(ui.uiTasks)
		ui.uiTaskMu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the task was never queued")
		}
		time.Sleep(time.Millisecond)
	}
	ui.runFrameless()
	if err := <-res; err != nil {
		t.Fatalf("err = %v", err)
	}
	ui.runFrameless()
	ui.drainUITasks()
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestMCPBusyErrorText(t *testing.T) {
	msg := errMCPUIBusy.Error()
	if strings.Contains(msg, "foreground") {
		t.Errorf("message still asks for the foreground: %q", msg)
	}
	for _, want := range []string{"busy", "nothing was changed"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
}

func TestMCPRequiredArgumentsAreEnforced(t *testing.T) {
	ui := mcpTabsUI(t, "only")
	for tool, args := range map[string]map[string]any{
		"netlimit_pause":        {},
		"browser_set_recording": {},
		"har_open_entry":        {},
		"ws_clear_messages":     {},
		"stop_load_test":        {"index": nil},
		"set_all_expanded":      {},
		"move_tab":              {"from": 0},
		"close_tab":             {"discard": true},
	} {
		if msg := toolErr(t, ui, tool, args); !strings.Contains(msg, "missing required argument") {
			t.Errorf("%s without its required argument = %s", tool, msg)
		}
	}
	if len(ui.Tabs) != 1 {
		t.Error("close_tab without index must not close tab 0")
	}
	if missingArg(nil, []byte(`{}`)) != "" || missingArg([]string{"a"}, []byte(`{"a":0}`)) != "" || missingArg([]string{"a", "b"}, []byte(`{"a":false}`)) != "b" {
		t.Error("zero values count as given")
	}
}
