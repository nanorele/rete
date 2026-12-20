package ui

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"rete/internal/model"
	"rete/internal/ui/binview"
	"rete/internal/ui/collections"
	"rete/internal/ui/settings"
	"rete/internal/ui/workspace"
	"rete/pkg/charset"
	"rete/pkg/httpbody"
	"rete/pkg/mcp"

	"github.com/nanorele/gio/text"
)

const (
	mcpDefaultBodyBytes = 1 << 20
	mcpMaxBodyBytes     = 32 << 20
	mcpDefaultTimeout   = 60 * time.Second
	mcpPollEvery        = 100 * time.Millisecond
)

type mcpInlineRequest struct {
	mcpRequestPatch
}

type mcpExecArgs struct {
	mcpNodeRef
	TabIndex      *int              `json:"tab_index"`
	Request       *mcpInlineRequest `json:"request"`
	EnvironmentID *string           `json:"environment_id"`
	Variables     map[string]string `json:"variables"`
	TimeoutMs     int               `json:"timeout_ms"`
	MaxBodyBytes  int               `json:"max_body_bytes"`
	InUI          bool              `json:"in_ui"`
	SaveTo        string            `json:"save_to"`
}

type mcpHeader struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type mcpExecResult struct {
	Method       string      `json:"method"`
	URL          string      `json:"url"`
	Status       string      `json:"status"`
	StatusCode   int         `json:"status_code"`
	DurationMs   int64       `json:"duration_ms"`
	Headers      []mcpHeader `json:"headers"`
	Body         string      `json:"body"`
	BodyEncoding string      `json:"body_encoding,omitempty"`
	BodyBytes    int         `json:"body_bytes"`
	Truncated    bool        `json:"truncated,omitempty"`
	SavedTo      string      `json:"saved_to,omitempty"`
	SentHeaders  []mcpHeader `json:"sent_headers"`
}

func sortedHeaders(h http.Header) []mcpHeader {
	out := make([]mcpHeader, 0, len(h))
	for k, v := range h {
		out = append(out, mcpHeader{Name: k, Values: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (ui *AppUI) envVarsByID(id string) (map[string]string, bool) {
	for _, e := range ui.Environments {
		if e == nil || e.Data == nil || e.IsSeparator {
			continue
		}
		if e.Data.ID == id || e.Data.Name == id {
			m := make(map[string]string, len(e.Data.Vars))
			for _, v := range e.Data.Vars {
				if v.Value != "" && !v.Disabled {
					m[v.Key] = v.Value
				}
			}
			return m, true
		}
	}
	return nil, false
}

func (ui *AppUI) execEnv(envID *string, extra map[string]string) (map[string]string, error) {
	var env map[string]string
	switch {
	case envID == nil:
		ui.refreshActiveEnv()
		env = ui.activeEnvSnapshot()
	case *envID == "":
	default:
		m, ok := ui.envVarsByID(*envID)
		if !ok {
			return nil, errors.New("environment not found: " + *envID)
		}
		env = m
	}
	if len(extra) > 0 {
		if env == nil {
			env = map[string]string{}
		}
		for k, v := range extra {
			env[k] = v
		}
	}
	return env, nil
}

func (ui *AppUI) execTab(a mcpExecArgs) (*workspace.RequestTab, error) {
	switch {
	case a.TabIndex != nil:
		i := *a.TabIndex
		if i < 0 || i >= len(ui.Tabs) {
			return nil, errors.New("tab_index out of range")
		}
		return ui.Tabs[i], nil
	case a.Request != nil:
		req := &model.ParsedRequest{Method: "GET", BodyType: model.BodyNone}
		if err := applyRequestPatch(req, a.Request.mcpRequestPatch); err != nil {
			return nil, err
		}
		return ui.newRequestTabFor(&collections.CollectionNode{Name: "MCP request", Request: req}), nil
	case a.CollectionID != "":
		n, err := ui.resolveNode(a.mcpNodeRef)
		if err != nil {
			return nil, err
		}
		if n.IsFolder || n.Request == nil {
			return nil, errNotARequest
		}
		return ui.newRequestTabFor(n), nil
	}
	return nil, errors.New("give collection_id+path, tab_index or request")
}

func clampBody(n int) int {
	if n <= 0 {
		return mcpDefaultBodyBytes
	}
	return min(n, mcpMaxBodyBytes)
}

func readResponse(resp *http.Response, limit int) ([]byte, bool, error) {
	body := httpbody.DecompressBody(resp)
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
	if err != nil {
		return nil, false, err
	}
	data, cut := cutBytes(data, limit)
	return data, cut, nil
}

func cutBytes(data []byte, limit int) ([]byte, bool) {
	if len(data) <= limit {
		return data, false
	}
	data = data[:max(limit, 0)]
	for i := 1; i <= utf8.UTFMax && i <= len(data); i++ {
		if tail := data[len(data)-i:]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				data = data[:len(data)-i]
			}
			break
		}
	}
	return data, true
}

func saveTarget(path string) (string, error) {
	abs, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return "", errors.New("save_to: " + err.Error())
	}
	if fi, err := os.Stat(filepath.Dir(abs)); err != nil || !fi.IsDir() {
		return "", errors.New("save_to: the folder " + filepath.Dir(abs) + " does not exist")
	}
	if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
		return "", errors.New("save_to: " + abs + " is a folder")
	}
	return abs, nil
}

func saveResponse(resp *http.Response, path string) (int64, error) {
	body := httpbody.DecompressBody(resp)
	defer func() { _ = body.Close() }()
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.part")
	if err != nil {
		return 0, errors.New("save_to: " + err.Error())
	}
	n, err := io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return n, errors.New("saving the response failed: " + err.Error())
	}
	return n, nil
}

func encodeBody(data []byte, contentType string) (string, string) {
	if binview.IsBinary(data, contentType) {
		return base64.StdEncoding.EncodeToString(data), "base64"
	}
	decoded := charset.DecodeBody(data, contentType)
	if utf8.Valid(decoded) {
		return string(decoded), ""
	}
	return base64.StdEncoding.EncodeToString(data), "base64"
}

func (ui *AppUI) executeHeadless(ctx context.Context, a mcpExecArgs) (any, error) {
	type prepared struct {
		req    *http.Request
		cancel context.CancelFunc
	}
	if a.SaveTo != "" {
		target, err := saveTarget(a.SaveTo)
		if err != nil {
			return nil, err
		}
		a.SaveTo = target
	}
	v, err := ui.onUI(ctx, func() (any, error) {
		tab, err := ui.execTab(a)
		if err != nil {
			return nil, err
		}
		if tab.Method == workspace.MethodWS {
			return nil, errors.New("WebSocket requests cannot be executed here; open them in a tab and use in_ui")
		}
		env, err := ui.execEnv(a.EnvironmentID, a.Variables)
		if err != nil {
			return nil, err
		}
		req, cancel, err := tab.PrepareHTTPRequest(ui.rootCtx, env)
		if err != nil {
			return nil, err
		}
		return prepared{req, cancel}, nil
	})
	if err != nil {
		return nil, err
	}
	p := v.(prepared)
	defer p.cancel()
	timeout := mcpDefaultTimeout
	if a.TimeoutMs > 0 {
		timeout = time.Duration(a.TimeoutMs) * time.Millisecond
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req := p.req.WithContext(rctx)
	start := time.Now()
	resp, err := settings.Request().Client.Do(req)
	if err != nil {
		return nil, errors.New("request failed: " + err.Error())
	}
	if a.SaveTo != "" {
		n, err := saveResponse(resp, a.SaveTo)
		if err != nil {
			return nil, err
		}
		return mcpExecResult{
			Method: req.Method, URL: resp.Request.URL.String(), Status: resp.Status, StatusCode: resp.StatusCode,
			DurationMs: time.Since(start).Milliseconds(), Headers: sortedHeaders(resp.Header), BodyBytes: int(n),
			SavedTo: a.SaveTo, SentHeaders: sortedHeaders(req.Header),
		}, nil
	}
	data, truncated, rerr := readResponse(resp, clampBody(a.MaxBodyBytes))
	if rerr != nil {
		return nil, errors.New("reading the response failed: " + rerr.Error())
	}
	body, enc := encodeBody(data, resp.Header.Get("Content-Type"))
	return mcpExecResult{
		Method:       req.Method,
		URL:          resp.Request.URL.String(),
		Status:       resp.Status,
		StatusCode:   resp.StatusCode,
		DurationMs:   time.Since(start).Milliseconds(),
		Headers:      sortedHeaders(resp.Header),
		Body:         body,
		BodyEncoding: enc,
		BodyBytes:    len(data),
		Truncated:    truncated,
		SentHeaders:  sortedHeaders(req.Header),
	}, nil
}

func (ui *AppUI) shaper() *text.Shaper {
	if ui.Theme == nil {
		return nil
	}
	return ui.Theme.Shaper
}

func (ui *AppUI) tabIndexOf(t *workspace.RequestTab) int {
	for i, x := range ui.Tabs {
		if x == t {
			return i
		}
	}
	return -1
}

func truncRunes(s string, n int) (string, bool) {
	if n <= 0 || len(s) <= n {
		return s, false
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func (ui *AppUI) tabInfo(i int, bodyChars int) map[string]any {
	t := ui.Tabs[i]
	t.PumpResponse(ui.shaper())
	out := map[string]any{
		"index":   i,
		"title":   t.GetCleanTitle(),
		"method":  t.Method,
		"url":     t.URLInput.Text(),
		"status":  t.Status,
		"dirty":   t.IsDirty,
		"unsaved": t.Unsaved(),
		"active":  i == ui.ActiveIdx,
		"busy":    t.Busy(),
		"linked":  t.LinkedNode != nil,
	}
	if !t.LastActive.IsZero() {
		out["last_active"] = t.LastActive.UTC().Format(time.RFC3339)
	}
	if at, ok := ui.tabAutoCloseTime(t, i); ok {
		out["auto_close_at"] = at.UTC().Format(time.RFC3339)
	}
	if n := t.LinkedNode; n != nil && n.Collection != nil {
		out["collection_id"] = n.Collection.ID
		out["path"] = nodePath(n)
	}
	if bodyChars > 0 {
		out["request"] = requestView(t.GetCleanTitle(), t.RequestModel())
	}
	if t.IsWebSocket() {
		out["websocket"] = wsInfo(t)
	} else if rv := responseView(t); rv != nil {
		out["response"] = rv
	}
	if len(t.Examples) > 0 {
		out["example"] = t.ExampleSel
	}
	if bodyChars > 0 && t.RespEditor != nil {
		body, cut := truncRunes(t.RespEditor.Text(), bodyChars)
		out["response_body"] = body
		if cut {
			out["response_truncated"] = true
		}
	}
	return out
}

func (ui *AppUI) executeInUI(ctx context.Context, a mcpExecArgs) (any, error) {
	if a.Request != nil {
		return nil, errors.New("in_ui needs a saved request or an open tab")
	}
	if a.SaveTo != "" {
		return nil, errors.New("save_to works without in_ui")
	}
	v, err := ui.onUI(ctx, func() (any, error) {
		var tab *workspace.RequestTab
		if a.TabIndex != nil {
			i := *a.TabIndex
			if i < 0 || i >= len(ui.Tabs) {
				return nil, errors.New("tab_index out of range")
			}
			tab = ui.Tabs[i]
		} else {
			n, err := ui.resolveNode(a.mcpNodeRef)
			if err != nil {
				return nil, err
			}
			if n.IsFolder || n.Request == nil {
				return nil, errNotARequest
			}
			ui.openRequestInTab(n)
			for _, t := range ui.Tabs {
				if t.LinkedNode == n {
					tab = t
				}
			}
		}
		if tab == nil {
			return nil, errors.New("the tab could not be opened")
		}
		if tab.RunOpen && tab.Method != workspace.MethodWS {
			if tab.RunStats().Running {
				return nil, errors.New("a load test is running in this tab; stop it with stop_load_test first")
			}
			tab.RunOpen = false
		}
		ui.ActiveIdx = ui.tabIndexOf(tab)
		ui.SetSidebarSection("requests")
		ui.dispatchSend(tab)
		return tab, nil
	})
	if err != nil {
		return nil, err
	}
	tab := v.(*workspace.RequestTab)
	timeout := mcpDefaultTimeout
	if a.TimeoutMs > 0 {
		timeout = time.Duration(a.TimeoutMs) * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for {
		res, err := ui.onUI(ctx, func() (any, error) {
			i := ui.tabIndexOf(tab)
			if i < 0 {
				return nil, errors.New("the tab was closed")
			}
			tab.PumpResponse(ui.shaper())
			if tab.IsRequesting() {
				return nil, nil
			}
			return ui.tabInfo(i, clampBody(a.MaxBodyBytes)), nil
		})
		if err != nil {
			return nil, err
		}
		if res != nil {
			return res, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("timed out waiting for the response; it is still shown in the app")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(mcpPollEvery):
		}
	}
}

type mcpTabArgs struct {
	Index        int  `json:"index"`
	MaxBodyChars int  `json:"max_body_chars"`
	Discard      bool `json:"discard"`
}

func (ui *AppUI) tabAt(i int) (*workspace.RequestTab, error) {
	if i < 0 || i >= len(ui.Tabs) {
		return nil, errors.New("tab index out of range")
	}
	return ui.Tabs[i], nil
}

func (ui *AppUI) registerMCPExecTools(s *mcp.Server) {
	mcpTool(s, "execute_request", strings.Join([]string{
		"Send an HTTP or GraphQL request and return status, headers and body.",
		"Source: a saved request (collection_id + path/name_path), an open tab (tab_index, includes unsaved edits) or an inline request object.",
		"Variables come from the active environment unless environment_id is given (\"\" = none); variables override single values.",
		"in_ui=true sends it in the app's tab instead (active environment) and returns the tab state.",
	}, " "),
		mcp.ObjectSchema(nodeRefProps(map[string]any{
			"tab_index":      pInt("Open tab to send"),
			"request":        pObj("Inline request (same fields as create_request)", requestPatchProps(nil)),
			"environment_id": pStr("Environment id or name; \"\" for none; default the active one"),
			"variables":      map[string]any{"type": "object", "description": "Extra {{variable}} values", "additionalProperties": map[string]any{"type": "string"}},
			"timeout_ms":     pInt("Default 60000"),
			"max_body_bytes": pInt("Response bytes returned, default 1 MiB, max 32 MiB"),
			"save_to":        pStr("Write the whole response body to this file instead of returning it (not with in_ui); an existing file is replaced once the download succeeds"),
			"in_ui":          pBool("Send in the app tab and show the response there"),
		})), false, false,
		func(ctx context.Context, a mcpExecArgs) (any, error) {
			if a.InUI {
				return ui.executeInUI(ctx, a)
			}
			return ui.executeHeadless(ctx, a)
		})
}

func (ui *AppUI) registerMCPTabTools(s *mcp.Server) {
	mcpTool(s, "list_tabs", "List open request tabs with method, URL, status and the saved request each one is linked to.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				out := []map[string]any{}
				for i := range ui.Tabs {
					out = append(out, ui.tabInfo(i, 0))
				}
				return out, nil
			})
		})

	mcpTool(s, "get_tab", "Get an open tab including the shown response body.",
		mcp.ObjectSchema(map[string]any{"index": pInt(""), "max_body_chars": pInt("Default 65536")}, "index"), true, false,
		func(ctx context.Context, a mcpTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if _, err := ui.tabAt(a.Index); err != nil {
					return nil, err
				}
				n := a.MaxBodyChars
				if n <= 0 {
					n = 64 << 10
				}
				return ui.tabInfo(a.Index, n), nil
			})
		})

	mcpTool(s, "open_request", "Open a saved request in a tab (or focus its tab) and show the Requests section.",
		mcp.ObjectSchema(nodeRefProps(nil), "collection_id"), false, false,
		func(ctx context.Context, a mcpNodeRef) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				n, err := ui.resolveNode(a)
				if err != nil {
					return nil, err
				}
				if n.IsFolder || n.Request == nil {
					return nil, errNotARequest
				}
				ui.SetSidebarSection("requests")
				ui.openRequestInTab(n)
				return ui.tabInfo(ui.ActiveIdx, 0), nil
			})
		})

	mcpTool(s, "select_tab", "Make an open tab the active one.",
		mcp.ObjectSchema(map[string]any{"index": pInt("")}, "index"), false, false,
		func(ctx context.Context, a mcpTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if _, err := ui.tabAt(a.Index); err != nil {
					return nil, err
				}
				ui.ActiveIdx = a.Index
				ui.SetSidebarSection("requests")
				ui.saveState()
				ui.Window.Invalidate()
				return ui.tabInfo(a.Index, 0), nil
			})
		})

	mcpTool(s, "close_tab", "Close an open tab. A tab with unsaved edits is only closed with discard=true.",
		mcp.ObjectSchema(map[string]any{"index": pInt(""), "discard": pBool("Close even with unsaved edits")}, "index"), false, true,
		func(ctx context.Context, a mcpTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				if t.Unsaved() && !a.Discard {
					return nil, errors.New("the tab has unsaved edits; save_tab or save_tab_as first, or pass discard=true")
				}
				ui.closeTab(a.Index)
				ui.Window.Invalidate()
				return map[string]any{"closed": a.Index, "tabs": len(ui.Tabs)}, nil
			})
		})

	mcpTool(s, "save_tab", "Save a tab's edits into the request it is linked to.",
		mcp.ObjectSchema(map[string]any{"index": pInt("")}, "index"), false, false,
		func(ctx context.Context, a mcpTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				col := t.SaveToCollection()
				if col == nil {
					return nil, errors.New("the tab is not linked to a saved request")
				}
				ui.markCollectionDirty(col)
				ui.afterCollectionChange()
				return ui.tabInfo(a.Index, 0), nil
			})
		})
}
