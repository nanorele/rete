package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"rete/internal/persist"
	"rete/pkg/debuglog"
	"rete/pkg/mcp"
)

const (
	mcpDefaultPort = 39117
	mcpConfigFile  = "mcp.json"
	mcpServerName  = "rete"
)

const mcpInstructions = `Rete is a desktop HTTP/WebSocket/GraphQL client. These tools drive the running app; every change is shown in its window and saved like a manual edit.
Collections hold folders and requests. Address a node with collection_id (id or exact name) plus either path (child indices from the collection root, [] = the root) or name_path (child names). list_collections shows ids and paths.
Environments hold {{variables}} used by requests; one environment is active.
Scenarios (the Flows section) are graphs of nodes joined by edges; a run starts at the "start" node.
Use execute_request to send a request and read the response, run_scenario to run a scenario.
Open tabs: list_tabs/get_tab read them (get_tab includes the full request and response); new_tab, update_tab, duplicate_tab, move_tab, select_tab, close_tab, close_tabs, close_inactive_tabs, save_tab, save_tab_as and cancel_request manage them. Unused tabs close automatically after the tab_auto_close setting (default 2 weeks; tab_auto_close_unsaved decides whether tabs with unsaved edits may close).
A JSON response or request body of an open tab can be shown as a table: get_table lists its columns with how often each field occurs (count) and how often it has a non-empty value (filled, fill); columns are ordered by filled, update_table_columns hides, shows and reorders them (hide_fill_below hides rarely used ones), sort_table, filter_table, select_table, get_table_rows, open_table_cell and table_up work on what is shown.
Requests: import_curl turns a curl command into a tab or saved request, get_curl builds one; resolve_variables previews {{variables}}, list_dynamic_variables lists generated ones like {{$guid}}; get_example/show_example read saved examples; execute_request with save_to writes the body to a file. run_load_test, get_load_test and stop_load_test run a tab's request many times in parallel and report latency percentiles.
WebSocket tabs (method WS): ws_connect, ws_send, ws_get_messages, ws_disconnect, ws_clear_messages, ws_set_options (subprotocols, deflate, lz4+msgpack codec).
HAR viewer (section har): har_load opens a .har file, har_info, har_list_entries, har_get_entry, har_list_files, har_get_file, har_select, har_open_entry (to a request tab), har_export, har_clear.
MITM proxy (section mitm): mitm_status, mitm_start, mitm_stop, mitm_set_options (decrypt, manual intercept), mitm_list_flows, mitm_get_flow, mitm_open_flow, mitm_annotate_flow, mitm_select_flow, mitm_delete_flows, mitm_list_intercepted, mitm_forward, mitm_drop, mitm_get_rules, mitm_set_match_replace, mitm_set_scope, mitm_set_intercept_conditions, mitm_set_target, mitm_remove_target, mitm_list_ws_messages.
Network limiter (section netlimit): netlimit_status, netlimit_list_processes, netlimit_configure, netlimit_start, netlimit_pause, netlimit_stop.
Built-in browser (section explorer): browser_status, browser_open, browser_navigate, browser_tab_action, browser_set_recording, browser_list_requests, browser_get_request, browser_open_request, browser_clear_requests, browser_export_har.`

var mcpUITimeout = 20 * time.Second

type mcpConfig struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
}

type mcpState struct {
	cfg    mcpConfig
	server *mcp.Server
	err    string
	exec   func(func())
}

func mcpConfigPath() string {
	return filepath.Join(persist.ConfigDir(), mcpConfigFile)
}

func loadMCPConfig() mcpConfig {
	cfg := mcpConfig{Port: mcpDefaultPort}
	data, err := os.ReadFile(mcpConfigPath())
	if err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		cfg.Port = mcpDefaultPort
	}
	return cfg
}

func saveMCPConfig(cfg mcpConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return persist.AtomicWriteFile(mcpConfigPath(), data)
}

func (ui *AppUI) mcpServer() *mcp.Server {
	if ui.mcp.server == nil {
		s := mcp.NewServer(mcpServerName, "1.0.0")
		s.SetInstructions(mcpInstructions)
		ui.registerMCPTools(s)
		ui.mcp.server = s
	}
	return ui.mcp.server
}

func (ui *AppUI) initMCP() {
	ui.mcp.cfg = loadMCPConfig()
	if ui.mcp.cfg.Enabled {
		ui.startMCP()
	}
}

func (ui *AppUI) mcpAddr() string {
	return "127.0.0.1:" + strconv.Itoa(ui.mcp.cfg.Port)
}

func (ui *AppUI) mcpRunning() bool {
	return ui.mcp.server != nil && ui.mcp.server.Running()
}

func (ui *AppUI) startMCP() bool {
	if err := ui.mcpServer().Start(ui.mcpAddr()); err != nil {
		ui.mcp.err = err.Error()
		debuglog.Print("mcp start: ", err.Error())
		return false
	}
	ui.mcp.err = ""
	return true
}

func (ui *AppUI) stopMCP() {
	if ui.mcp.server != nil {
		_ = ui.mcp.server.Stop()
	}
}

func (ui *AppUI) toggleMCP() {
	if ui.mcpRunning() {
		ui.stopMCP()
		ui.mcp.cfg.Enabled = false
		ui.mcp.err = ""
	} else {
		ui.mcp.cfg.Enabled = ui.startMCP()
	}
	if err := saveMCPConfig(ui.mcp.cfg); err != nil {
		debuglog.Print("mcp config: ", err.Error())
	}
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) closeMCP() {
	ui.stopMCP()
}

func (ui *AppUI) wireMCPTitlebar() {
	m := &ui.TitleBar.MCP
	m.On = ui.mcpRunning()
	m.URL = ""
	if m.On {
		m.URL = ui.mcp.server.URL()
	}
	m.Err = ui.mcp.err
	m.OnToggle = ui.toggleMCP
}

var errMCPUIBusy = errors.New("the app's UI thread was busy and did not take the request in time; nothing was changed, retry later")

const (
	mcpTaskPending int32 = iota
	mcpTaskRunning
	mcpTaskCancelled
)

func (ui *AppUI) onUI(ctx context.Context, fn func() (any, error)) (any, error) {
	type result struct {
		v   any
		err error
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var state atomic.Int32
	done := make(chan result, 1)
	run := func() {
		if !state.CompareAndSwap(mcpTaskPending, mcpTaskRunning) {
			return
		}
		defer func() {
			if r := recover(); r != nil {
				done <- result{err: errors.New("internal error while applying the change")}
			}
		}()
		v, err := fn()
		done <- result{v, err}
	}
	if ui.mcp.exec != nil {
		ui.mcp.exec(run)
	} else {
		ui.postUI(run)
	}
	timer := time.NewTimer(mcpUITimeout)
	defer timer.Stop()
	var err error
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		err = ctx.Err()
	case <-timer.C:
		err = errMCPUIBusy
	}
	if state.CompareAndSwap(mcpTaskPending, mcpTaskCancelled) {
		return nil, err
	}
	r := <-done
	return r.v, r.err
}

type mcpToolFn[T any] func(ctx context.Context, args T) (any, error)

func missingArg(required []string, raw json.RawMessage) string {
	if len(required) == 0 {
		return ""
	}
	given := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &given)
	for _, name := range required {
		if v, ok := given[name]; !ok || string(v) == "null" {
			return name
		}
	}
	return ""
}

func mcpTool[T any](s *mcp.Server, name, desc string, schema json.RawMessage, readOnly, destructive bool, fn mcpToolFn[T]) {
	var declared struct {
		Required []string `json:"required"`
	}
	_ = json.Unmarshal(schema, &declared)
	s.AddTool(mcp.Tool{
		Name:        name,
		Description: desc,
		InputSchema: schema,
		ReadOnly:    readOnly,
		Destructive: destructive,
		Handler: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var args T
			if err := mcp.Bind(raw, &args); err != nil {
				return nil, err
			}
			if name := missingArg(declared.Required, raw); name != "" {
				return nil, errors.New("missing required argument: " + name)
			}
			return fn(ctx, args)
		},
	})
}

func (ui *AppUI) registerMCPTools(s *mcp.Server) {
	ui.registerMCPCollectionTools(s)
	ui.registerMCPExecTools(s)
	ui.registerMCPEnvTools(s)
	ui.registerMCPFlowTools(s)
	ui.registerMCPSettingsTools(s)
	ui.registerMCPTableTools(s)
	ui.registerMCPTabEditTools(s)
	ui.registerMCPHARTools(s)
	ui.registerMCPMITMTools(s)
	ui.registerMCPNetLimitTools(s)
	ui.registerMCPWSTools(s)
	ui.registerMCPBrowserTools(s)
	ui.registerMCPRequestTools(s)
	ui.registerMCPLoadTestTools(s)
}

func pStr(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func pInt(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

func pBool(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }

func pEnum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

func pArr(desc string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": items}
}

func pObj(desc string, props map[string]any) map[string]any {
	o := map[string]any{"type": "object", "description": desc}
	if props != nil {
		o["properties"] = props
	}
	return o
}
