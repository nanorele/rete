package ui

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"rete/internal/ui/mitm"
	"rete/pkg/har"
	"rete/pkg/mcp"
)

const mcpMITMListLimit = 100

var errFlowNotFound = errors.New("flow not found")

type mcpFlowListArgs struct {
	Filter      string `json:"filter"`
	HideNoise   bool   `json:"hide_noise"`
	NewestFirst bool   `json:"newest_first"`
	Offset      int    `json:"offset"`
	Limit       int    `json:"limit"`
}

type mcpFlowArgs struct {
	ID           uint64  `json:"id"`
	MaxBodyBytes int     `json:"max_body_bytes"`
	Highlight    *string `json:"highlight"`
	Comment      *string `json:"comment"`
	Show         *bool   `json:"show"`
}

type mcpFlowDeleteArgs struct {
	IDs []uint64 `json:"ids"`
	All bool     `json:"all"`
}

type mcpMITMOptions struct {
	Decrypt            *bool  `json:"decrypt"`
	Intercept          *bool  `json:"intercept"`
	InterceptResponses *bool  `json:"intercept_responses"`
	View               string `json:"view"`
	Show               *bool  `json:"show"`
}

type mcpHeldArgs struct {
	ID  uint64  `json:"id"`
	Raw *string `json:"raw"`
}

type mcpMRRule struct {
	mitm.MRConfig
	Enabled *bool `json:"enabled"`
}

type mcpScopeRule struct {
	mitm.ScopeConfig
	Enabled *bool `json:"enabled"`
}

type mcpCondRule struct {
	mitm.CondConfig
	Enabled *bool `json:"enabled"`
}

type mcpCondArgs struct {
	Kind       string         `json:"kind"`
	Enabled    *bool          `json:"enabled"`
	Conditions *[]mcpCondRule `json:"conditions"`
}

var errMCPRulesMissing = errors.New("rules is required; pass [] to remove every rule")

func mrRules(in []mcpMRRule) []mitm.MRConfig {
	out := make([]mitm.MRConfig, len(in))
	for i, r := range in {
		out[i] = r.MRConfig
		out[i].Enabled = boolOr(r.Enabled, true)
	}
	return out
}

func scopeRules(in []mcpScopeRule) []mitm.ScopeConfig {
	out := make([]mitm.ScopeConfig, len(in))
	for i, r := range in {
		out[i] = r.ScopeConfig
		out[i].Enabled = boolOr(r.Enabled, true)
	}
	return out
}

func condRules(in []mcpCondRule) []mitm.CondConfig {
	out := make([]mitm.CondConfig, len(in))
	for i, r := range in {
		out[i] = r.CondConfig
		out[i].Enabled = boolOr(r.Enabled, true)
	}
	return out
}

type mcpTargetArgs struct {
	Domain       string  `json:"domain"`
	Upstream     *string `json:"upstream"`
	UpstreamAddr *string `json:"upstream_addr"`
	TLS          *string `json:"tls"`
	DelayMs      *int64  `json:"delay_ms"`
	DoH          *bool   `json:"doh"`
}

type mcpWSListArgs struct {
	FlowID          uint64 `json:"flow_id"`
	Offset          int    `json:"offset"`
	Limit           int    `json:"limit"`
	MaxPayloadBytes int    `json:"max_payload_bytes"`
}

func (ui *AppUI) mitmState() *mitm.UIState {
	ui.MITM.Ensure()
	return &ui.MITM
}

func (ui *AppUI) mitmChanged() error {
	err := ui.MITM.SaveNow()
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
	return err
}

func (ui *AppUI) showMITM(show *bool) {
	if !boolOr(show, false) {
		return
	}
	if ui.SettingsOpen {
		ui.toggleSettings()
	}
	ui.SetSidebarSection("mitm")
	ui.saveState()
}

func (ui *AppUI) mitmStatus() map[string]any {
	s := ui.mitmState()
	p := s.Proxy
	out := map[string]any{
		"running":             p.Running(),
		"bind_addr":           strings.TrimSpace(s.BindAddr.Text()),
		"admin":               mitm.IsAdminHook(),
		"decrypt":             p.Intercepting(),
		"intercept":           p.Manual.On(),
		"intercept_responses": p.Manual.InterceptResponses(),
		"intercepted_waiting": p.Manual.Len(),
		"flows":               s.Store.Len(),
		"websocket_messages":  p.WS.Len(),
		"view":                s.View,
		"targets":             p.Targets.Len(),
	}
	if p.Running() {
		out["addr"] = p.Addr()
	}
	if s.StatusBanner != "" {
		out["banner"] = s.StatusBanner
	}
	ca := map[string]any{"present": p.CA() != nil, "cert_path": mitm.CACertPath(mitm.MITMDir())}
	if c := p.CA(); c != nil {
		ca["fingerprint"] = c.Fingerprint()
	}
	out["ca"] = ca
	if s.Selected != 0 {
		out["selected_flow"] = s.Selected
	}
	return out
}

func pairList(hs [][2]string) []mcpPair {
	out := make([]mcpPair, len(hs))
	for i, h := range hs {
		out[i] = mcpPair{h[0], h[1]}
	}
	return out
}

func pairValue(hs [][2]string, name string) string {
	for _, h := range hs {
		if strings.EqualFold(h[0], name) {
			return h[1]
		}
	}
	return ""
}

func flowRow(f *mitm.Flow) map[string]any {
	row := map[string]any{
		"id": f.ID, "method": f.Method, "url": f.URL, "host": f.Host, "status": f.StatusCode,
		"source": f.Src, "started": f.Started.UTC().Format(time.RFC3339Nano),
		"request_size": f.ReqSize, "response_size": f.RespSize,
	}
	if f.Kind == mitm.FlowTunnel {
		row["tunnel"] = true
	}
	if f.WebSocket {
		row["websocket"] = true
	}
	if f.Live() {
		row["live"] = true
	} else if !f.Ended.IsZero() {
		row["duration_ms"] = f.Ended.Sub(f.Started).Milliseconds()
	}
	if f.Error != "" {
		row["error"] = f.Error
	}
	if f.Highlight != "" {
		row["highlight"] = f.Highlight
	}
	if f.Comment != "" {
		row["comment"] = f.Comment
	}
	return row
}

func flowDetail(f *mitm.Flow, limit int) map[string]any {
	limit = clampBody(limit)
	out := flowRow(f)
	out["version"] = f.Version
	out["client_addr"] = f.ClientAddr
	req := map[string]any{"headers": pairList(f.ReqHeaders)}
	putBody(req, f.ReqBody, pairValue(f.ReqHeaders, "Content-Type"), limit)
	if f.ReqSize > int64(len(f.ReqBody)) {
		req["captured_partially"] = true
	}
	resp := map[string]any{"status": f.Status, "headers": pairList(f.RespHeaders)}
	putBody(resp, f.RespBody, pairValue(f.RespHeaders, "Content-Type"), limit)
	if f.RespSize > int64(len(f.RespBody)) {
		resp["captured_partially"] = true
	}
	out["request"] = req
	out["response"] = resp
	out["curl"] = mitm.FlowCurl(f)
	return out
}

func flowEntry(f *mitm.Flow) *har.Entry {
	e := &har.Entry{}
	e.Request.Method = f.Method
	e.Request.URL = f.URL
	for _, h := range f.ReqHeaders {
		e.Request.Headers = append(e.Request.Headers, har.Header{Name: h[0], Value: h[1]})
	}
	e.Request.PostData = har.PostData{MimeType: pairValue(f.ReqHeaders, "Content-Type"), Text: string(f.ReqBody)}
	if f.WebSocket {
		e.Response.Status = 101
	}
	return e
}

func heldRow(h *mitm.Held) map[string]any {
	text, kept, note := mitm.HeldEditable(h.Raw)
	out := map[string]any{
		"id": h.ID, "flow_id": h.FlowID, "kind": h.Kind, "method": h.Method, "url": h.URL,
		"host": h.Host, "source": h.Src, "raw": text,
	}
	if kept > 0 {
		out["body_kept_bytes"] = kept
		out["note"] = note
	}
	return out
}

func (ui *AppUI) mitmRules() map[string]any {
	p := ui.mitmState().Proxy
	cfg := mitm.Config{}
	cfg.CaptureFrom(p)
	targets := []map[string]any{}
	for _, t := range p.Targets.Snapshot() {
		row := map[string]any{
			"domain": t.Domain, "upstream": t.Upstream, "upstream_addr": t.UpstreamAddr, "tls": t.TLS,
			"delay_ms": t.Delay.Milliseconds(), "doh": t.DoH, "status": t.Status, "requests": t.Requests,
			"hosts_line": mitm.HostsLine(t.Domain),
		}
		if t.LastErr != "" {
			row["last_error"] = t.LastErr
		}
		targets = append(targets, row)
	}
	conds := func(kind string) map[string]any {
		on, list := p.IRules.Snapshot(kind)
		out := make([]mitm.CondConfig, len(list))
		for i, c := range list {
			out[i] = mitm.CondConfig{Enabled: c.Enabled, Or: c.Or, Not: c.Not, Field: c.Field, Value: c.Value}
		}
		return map[string]any{"enabled": on, "conditions": out}
	}
	return map[string]any{
		"targets":       targets,
		"match_replace": orEmpty(cfg.MatchReplace),
		"scope":         orEmpty(cfg.Scope),
		"intercept_conditions": map[string]any{
			mitm.HeldRequest:  conds(mitm.HeldRequest),
			mitm.HeldResponse: conds(mitm.HeldResponse),
		},
	}
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func checkPattern(pattern string, regex bool) error {
	if strings.TrimSpace(pattern) == "" {
		return errors.New("pattern must not be empty")
	}
	if regex {
		if _, err := regexp.Compile(pattern); err != nil {
			return errors.New("invalid regex " + strconv.Quote(pattern) + ": " + err.Error())
		}
	}
	return nil
}

func checkMRRules(rules []mitm.MRConfig) error {
	for i, r := range rules {
		at := "rule " + strconv.Itoa(i) + ": "
		if r.Type != mitm.MRRequest && r.Type != mitm.MRResponse {
			return errors.New(at + "type must be request or response")
		}
		if !slices.Contains([]string{mitm.MRHeader, mitm.MRBody, mitm.MRFirstLine}, r.Area) {
			return errors.New(at + "area must be header, body or firstline")
		}
		if err := checkPattern(r.Pattern, r.IsRegex); err != nil {
			return errors.New(at + err.Error())
		}
	}
	return nil
}

func checkScopeRules(rules []mitm.ScopeConfig) error {
	for i, r := range rules {
		at := "rule " + strconv.Itoa(i) + ": "
		if r.Kind != mitm.ScopeInclude && r.Kind != mitm.ScopeExclude {
			return errors.New(at + "kind must be include or exclude")
		}
		if !slices.Contains(mitm.ScopeFields(), r.Field) {
			return errors.New(at + "field must be one of " + strings.Join(mitm.ScopeFields(), ", "))
		}
		if err := checkPattern(r.Pattern, r.IsRegex); err != nil {
			return errors.New(at + err.Error())
		}
	}
	return nil
}

func checkConds(conds []mitm.CondConfig) error {
	for i, c := range conds {
		at := "condition " + strconv.Itoa(i) + ": "
		if !slices.Contains(mitm.ConditionFields(), c.Field) {
			return errors.New(at + "field must be one of " + strings.Join(mitm.ConditionFields(), ", "))
		}
		if strings.TrimSpace(c.Value) == "" && c.Field != mitm.CondScope {
			return errors.New(at + "value must not be empty")
		}
	}
	return nil
}

func applyTargetArgs(t *mitm.Target, a mcpTargetArgs) error {
	if a.Upstream != nil {
		if *a.Upstream != mitm.UpstreamAuto && *a.Upstream != mitm.UpstreamManual {
			return errors.New("upstream must be auto or manual")
		}
		t.Upstream = *a.Upstream
	}
	if a.UpstreamAddr != nil {
		t.UpstreamAddr = strings.TrimSpace(*a.UpstreamAddr)
	}
	if a.TLS != nil {
		if *a.TLS != mitm.TLSDecrypt && *a.TLS != mitm.TLSTunnel {
			return errors.New("tls must be decrypt or tunnel")
		}
		t.TLS = *a.TLS
	}
	if a.DelayMs != nil {
		if *a.DelayMs < 0 {
			return errors.New("delay_ms must not be negative")
		}
		t.Delay = time.Duration(*a.DelayMs) * time.Millisecond
	}
	if a.DoH != nil {
		t.DoH = *a.DoH
	}
	if t.Upstream == mitm.UpstreamManual && t.UpstreamAddr == "" {
		return errors.New("a manual upstream needs upstream_addr")
	}
	return nil
}

func (ui *AppUI) findTarget(domain string) (mitm.Target, bool) {
	for _, t := range ui.mitmState().Proxy.Targets.Snapshot() {
		if t.Domain == mitm.NormalizeDomain(domain) {
			return t.Target, true
		}
	}
	return mitm.Target{}, false
}

func (ui *AppUI) registerMCPMITMTools(s *mcp.Server) {
	mcpTool(s, "mitm_status", "State of the MITM proxy (MITM section): running, listen address, HTTPS decryption, root CA, manual intercept, captured flow and WebSocket message counts.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) { return ui.mitmStatus(), nil })
		})

	mcpTool(s, "mitm_start", "Start the MITM proxy. addr is host:port (default the address set in the app, initially "+mitm.DefaultAddr+"). Needs the app to run with administrator rights, like the Start button.",
		mcp.ObjectSchema(map[string]any{"addr": pStr("Listen address"), "show": pBool("Switch to the MITM section")}), false, false,
		func(ctx context.Context, a struct {
			Addr string `json:"addr"`
			Show *bool  `json:"show"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if !ui.mitmState().Proxy.Running() && !mitm.IsAdminHook() {
					return nil, mitm.ErrNeedsAdmin
				}
				if err := ui.MITM.StartProxy(a.Addr); err != nil {
					return nil, err
				}
				ui.showMITM(a.Show)
				ui.Window.Invalidate()
				return ui.mitmStatus(), nil
			})
		})

	mcpTool(s, "mitm_stop", "Stop the MITM proxy. Captured flows stay.",
		mcp.ObjectSchema(nil), false, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				ui.mitmState()
				ui.MITM.StopProxy()
				ui.Window.Invalidate()
				return ui.mitmStatus(), nil
			})
		})

	mcpTool(s, "mitm_set_options", "Change MITM switches: decrypt (HTTPS decryption, needs the root CA), intercept (hold requests for manual forward/drop), intercept_responses, and the view shown (history, intercept, websockets).",
		mcp.ObjectSchema(map[string]any{
			"decrypt":             pBool("Decrypt HTTPS"),
			"intercept":           pBool("Hold matching requests until mitm_forward/mitm_drop; turning it off forwards everything held"),
			"intercept_responses": pBool("Also hold responses"),
			"view":                pEnum("", mitm.ViewHistory, mitm.ViewIntercept, mitm.ViewWebSockets),
			"show":                pBool("Switch to the MITM section"),
		}), false, false,
		func(ctx context.Context, a mcpMITMOptions) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				s := ui.mitmState()
				if a.View != "" && !slices.Contains([]string{mitm.ViewHistory, mitm.ViewIntercept, mitm.ViewWebSockets}, a.View) {
					return nil, errors.New("view must be history, intercept or websockets")
				}
				if a.Decrypt != nil {
					if err := s.SetDecrypt(*a.Decrypt); err != nil {
						return nil, err
					}
				}
				if a.Intercept != nil || a.InterceptResponses != nil {
					if err := s.SetManualIntercept(a.Intercept, a.InterceptResponses); err != nil {
						return nil, err
					}
				}
				if a.View != "" {
					s.SetView(a.View)
				}
				if err := ui.mitmChanged(); err != nil {
					return nil, err
				}
				ui.showMITM(a.Show)
				return ui.mitmStatus(), nil
			})
		})

	mcpTool(s, "mitm_list_flows", "List captured proxy flows (HTTP exchanges and tunnels), oldest first. filter works like the history filter: words match method, host, path, URL and comment; src:fwd|rev, status:<code> and mime:<ext> narrow it.",
		mcp.ObjectSchema(map[string]any{
			"filter":       pStr("History filter"),
			"hide_noise":   pBool("Hide images, fonts, CSS and scripts"),
			"newest_first": pBool(""),
			"offset":       pInt(""),
			"limit":        pInt("Default 100"),
		}), true, false,
		func(ctx context.Context, a mcpFlowListArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				flows := mitm.FilterFlows(ui.mitmState().Store.SnapshotMeta(), a.Filter, a.HideNoise)
				if a.NewestFirst {
					slices.Reverse(flows)
				}
				from, to := pageWindow(len(flows), a.Offset, a.Limit, mcpMITMListLimit)
				rows := make([]map[string]any, 0, to-from)
				for _, f := range flows[from:to] {
					rows = append(rows, flowRow(f))
				}
				return map[string]any{"total": len(flows), "offset": from, "flows": rows}, nil
			})
		})

	mcpTool(s, "mitm_get_flow", "Get one captured flow with request and response headers and bodies (binary as base64) and a curl command that repeats it.",
		mcp.ObjectSchema(map[string]any{"id": pInt("Flow id"), "max_body_bytes": pInt("Default 1 MiB, max 32 MiB")}, "id"), true, false,
		func(ctx context.Context, a mcpFlowArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				f := ui.mitmState().Store.FindByID(a.ID)
				if f == nil {
					return nil, errFlowNotFound
				}
				return flowDetail(f, a.MaxBodyBytes), nil
			})
		})

	mcpTool(s, "mitm_open_flow", "Open a captured flow as a new request tab (method, URL, headers, body) to edit, resend or save it.",
		mcp.ObjectSchema(map[string]any{"id": pInt("Flow id")}, "id"), false, false,
		func(ctx context.Context, a mcpFlowArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				f := ui.mitmState().Store.FindByID(a.ID)
				if f == nil {
					return nil, errFlowNotFound
				}
				if f.Kind == mitm.FlowTunnel {
					return nil, errors.New("a tunnel has no readable request; enable decrypt to capture HTTPS")
				}
				ui.harOpenEntry(flowEntry(f))
				return ui.tabInfo(ui.ActiveIdx, mcpTabBodyChars), nil
			})
		})

	mcpTool(s, "mitm_annotate_flow", "Set a flow's highlight colour and/or comment (shown in the history; the filter matches comments).",
		mcp.ObjectSchema(map[string]any{
			"id":        pInt("Flow id"),
			"highlight": pEnum(`"" removes it`, mitm.HighlightKeys()...),
			"comment":   pStr(""),
		}, "id"), false, false,
		func(ctx context.Context, a mcpFlowArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				s := ui.mitmState()
				f := s.Store.FindByID(a.ID)
				if f == nil {
					return nil, errFlowNotFound
				}
				hl, comment := f.Highlight, f.Comment
				if a.Highlight != nil {
					if err := mitm.ValidHighlight(*a.Highlight); err != nil {
						return nil, errors.New("highlight must be one of " + strings.Join(mitm.HighlightKeys()[1:], ", ") + " or empty")
					}
					hl = *a.Highlight
				}
				if a.Comment != nil {
					comment = *a.Comment
				}
				s.Store.SetAnnotation(a.ID, hl, comment)
				ui.Window.Invalidate()
				if f = s.Store.FindByID(a.ID); f == nil {
					return nil, errFlowNotFound
				}
				return flowRow(f), nil
			})
		})

	mcpTool(s, "mitm_select_flow", "Select a flow in the MITM history so the inspector shows it.",
		mcp.ObjectSchema(map[string]any{"id": pInt("Flow id"), "show": pBool("Switch to the MITM section (default true)")}, "id"), false, false,
		func(ctx context.Context, a mcpFlowArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if !ui.mitmState().SelectFlow(a.ID) {
					return nil, errFlowNotFound
				}
				ui.showMITM(ptr(boolOr(a.Show, true)))
				ui.Window.Invalidate()
				return ui.mitmStatus(), nil
			})
		})

	mcpTool(s, "mitm_delete_flows", "Delete captured flows by id, or all=true to clear the whole history including WebSocket messages.",
		mcp.ObjectSchema(map[string]any{
			"ids": pArr("Flow ids", map[string]any{"type": "integer"}),
			"all": pBool("Clear everything"),
		}), false, true,
		func(ctx context.Context, a mcpFlowDeleteArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				s := ui.mitmState()
				switch {
				case a.All:
					s.ClearHistory()
				case len(a.IDs) > 0:
					for _, id := range a.IDs {
						if s.Store.FindByID(id) == nil {
							return nil, errors.New("flow not found: " + strconv.FormatUint(id, 10))
						}
					}
					for _, id := range a.IDs {
						s.Store.Delete(id)
						if s.Selected == id {
							s.Selected = 0
						}
					}
				default:
					return nil, errors.New("give ids or all")
				}
				ui.Window.Invalidate()
				return ui.mitmStatus(), nil
			})
		})

	mcpTool(s, "mitm_list_intercepted", "List requests and responses held by manual intercept, with their raw HTTP text.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				out := []map[string]any{}
				for _, h := range ui.mitmState().Proxy.Manual.Queue() {
					out = append(out, heldRow(h))
				}
				return out, nil
			})
		})

	mcpTool(s, "mitm_forward", "Let a held request or response continue, optionally replaced by edited raw HTTP text. When mitm_list_intercepted reports body_kept_bytes, raw holds only the head: send the edited head and the original body is forwarded after it.",
		mcp.ObjectSchema(map[string]any{"id": pInt("Held item id"), "raw": pStr("Edited raw HTTP message; default unchanged")}, "id"), false, false,
		func(ctx context.Context, a mcpHeldArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				m := ui.mitmState().Proxy.Manual
				queue := m.Queue()
				i := slices.IndexFunc(queue, func(h *mitm.Held) bool { return h.ID == a.ID })
				if i < 0 {
					return nil, errors.New("no held item with this id")
				}
				var raw []byte
				if a.Raw != nil {
					raw = mitm.HeldEdited(queue[i].Raw, *a.Raw)
				}
				m.Forward(a.ID, raw)
				ui.Window.Invalidate()
				return map[string]any{"forwarded": a.ID, "still_held": m.Len()}, nil
			})
		})

	mcpTool(s, "mitm_drop", "Drop a held request or response (the client gets an error).",
		mcp.ObjectSchema(map[string]any{"id": pInt("Held item id")}, "id"), false, true,
		func(ctx context.Context, a mcpHeldArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				m := ui.mitmState().Proxy.Manual
				if !slices.ContainsFunc(m.Queue(), func(h *mitm.Held) bool { return h.ID == a.ID }) {
					return nil, errors.New("no held item with this id")
				}
				m.Drop(a.ID)
				ui.Window.Invalidate()
				return map[string]any{"dropped": a.ID, "still_held": m.Len()}, nil
			})
		})

	mcpTool(s, "mitm_get_rules", "Read the MITM configuration: reverse-proxy targets, match & replace rules, scope rules and intercept conditions.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) { return ui.mitmRules(), nil })
		})

	mrItem := pObj("Rule", map[string]any{
		"enabled":     pBool("Default true"),
		"type":        pEnum("", mitm.MRRequest, mitm.MRResponse),
		"area":        pEnum("", mitm.MRHeader, mitm.MRBody, mitm.MRFirstLine),
		"pattern":     pStr("Text or regex to find"),
		"regex":       pBool(""),
		"replacement": pStr(""),
		"comment":     pStr(""),
	})
	mcpTool(s, "mitm_set_match_replace", "Replace the whole list of match & replace rules (applied in order to proxied traffic). Read the current list with mitm_get_rules.",
		mcp.ObjectSchema(map[string]any{"rules": pArr("Rules in order", mrItem)}, "rules"), false, true,
		func(ctx context.Context, a struct {
			Rules *[]mcpMRRule `json:"rules"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if a.Rules == nil {
					return nil, errMCPRulesMissing
				}
				rules := mrRules(*a.Rules)
				if err := checkMRRules(rules); err != nil {
					return nil, err
				}
				mr := ui.mitmState().Proxy.MR
				for len(mr.Snapshot()) > 0 {
					mr.Remove(0)
				}
				for _, r := range rules {
					mr.Add(mitm.MatchReplaceRule{Enabled: r.Enabled, Type: r.Type, Area: r.Area, Pattern: r.Pattern, IsRegex: r.IsRegex, Replacement: r.Replacement, Comment: r.Comment})
				}
				if err := ui.mitmChanged(); err != nil {
					return nil, err
				}
				return ui.mitmRules(), nil
			})
		})

	scopeItem := pObj("Rule", map[string]any{
		"enabled": pBool("Default true"),
		"kind":    pEnum("", mitm.ScopeInclude, mitm.ScopeExclude),
		"field":   pEnum("", mitm.ScopeFields()...),
		"pattern": pStr(""),
		"regex":   pBool(""),
	})
	mcpTool(s, "mitm_set_scope", "Replace the whole list of scope rules (which hosts/paths count as in scope for intercept conditions and the scope filter).",
		mcp.ObjectSchema(map[string]any{"rules": pArr("Rules", scopeItem)}, "rules"), false, true,
		func(ctx context.Context, a struct {
			Rules *[]mcpScopeRule `json:"rules"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if a.Rules == nil {
					return nil, errMCPRulesMissing
				}
				rules := scopeRules(*a.Rules)
				if err := checkScopeRules(rules); err != nil {
					return nil, err
				}
				sc := ui.mitmState().Proxy.ScopeR
				for sc.Len() > 0 {
					sc.Remove(0)
				}
				for _, r := range rules {
					sc.Add(mitm.ScopeRule{Enabled: r.Enabled, Kind: r.Kind, Field: r.Field, Pattern: r.Pattern, IsRegex: r.IsRegex})
				}
				if err := ui.mitmChanged(); err != nil {
					return nil, err
				}
				return ui.mitmRules(), nil
			})
		})

	condItem := pObj("Condition", map[string]any{
		"enabled": pBool("Default true"),
		"or":      pBool("Join with OR instead of AND"),
		"not":     pBool("Negate"),
		"field":   pEnum("", mitm.ConditionFields()...),
		"value":   pStr("Text to match (not needed for scope)"),
	})
	mcpTool(s, "mitm_set_intercept_conditions", "Set which requests or responses manual intercept holds: enabled turns the condition list on or off, conditions replaces it.",
		mcp.ObjectSchema(map[string]any{
			"kind":       pEnum("", mitm.HeldRequest, mitm.HeldResponse),
			"enabled":    pBool("Use the conditions"),
			"conditions": pArr("Conditions", condItem),
		}, "kind"), false, false,
		func(ctx context.Context, a mcpCondArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if a.Kind != mitm.HeldRequest && a.Kind != mitm.HeldResponse {
					return nil, errors.New("kind must be request or response")
				}
				ir := ui.mitmState().Proxy.IRules
				if a.Conditions != nil {
					conds := condRules(*a.Conditions)
					if err := checkConds(conds); err != nil {
						return nil, err
					}
					for {
						_, list := ir.Snapshot(a.Kind)
						if len(list) == 0 {
							break
						}
						ir.Remove(a.Kind, 0)
					}
					for _, c := range conds {
						ir.Add(a.Kind, mitm.InterceptCond{Enabled: c.Enabled, Or: c.Or, Not: c.Not, Field: c.Field, Value: strings.TrimSpace(c.Value)})
					}
				}
				if a.Enabled != nil {
					ir.SetEnabled(a.Kind, *a.Enabled)
				}
				if err := ui.mitmChanged(); err != nil {
					return nil, err
				}
				return ui.mitmRules(), nil
			})
		})

	mcpTool(s, "mitm_set_target", "Add a reverse-proxy target domain or change one. Traffic reaches it once the domain points at this machine (hosts_line from mitm_get_rules).",
		mcp.ObjectSchema(map[string]any{
			"domain":        pStr("Domain, e.g. api.example.com or *.example.com"),
			"upstream":      pEnum("auto resolves the real server, manual uses upstream_addr", mitm.UpstreamAuto, mitm.UpstreamManual),
			"upstream_addr": pStr("host:port for a manual upstream"),
			"tls":           pEnum("", mitm.TLSDecrypt, mitm.TLSTunnel),
			"delay_ms":      pInt("Added latency"),
			"doh":           pBool("Resolve the upstream over DNS-over-HTTPS"),
		}, "domain"), false, false,
		func(ctx context.Context, a mcpTargetArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				targets := ui.mitmState().Proxy.Targets
				cur, exists := ui.findTarget(a.Domain)
				if !exists {
					domain := mitm.NormalizeDomain(a.Domain)
					if !mitm.ValidDomain(domain) {
						return nil, errors.New("invalid domain")
					}
					cur = mitm.Target{Domain: domain, Upstream: mitm.UpstreamAuto, TLS: mitm.TLSDecrypt}
				}
				if err := applyTargetArgs(&cur, a); err != nil {
					return nil, err
				}
				if exists {
					targets.Update(cur.Domain, func(t *mitm.Target) {
						t.Upstream, t.UpstreamAddr, t.TLS, t.Delay, t.DoH = cur.Upstream, cur.UpstreamAddr, cur.TLS, cur.Delay, cur.DoH
					})
					ui.MITM.SyncTargetRow(cur.Domain)
				} else if !targets.Add(&cur) {
					return nil, errors.New("invalid domain")
				}
				if err := ui.mitmChanged(); err != nil {
					return nil, err
				}
				return ui.mitmRules(), nil
			})
		})

	mcpTool(s, "mitm_remove_target", "Remove a reverse-proxy target domain.",
		mcp.ObjectSchema(map[string]any{"domain": pStr("")}, "domain"), false, true,
		func(ctx context.Context, a mcpTargetArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, ok := ui.findTarget(a.Domain)
				if !ok {
					return nil, errors.New("target not found")
				}
				ui.MITM.Proxy.Targets.Remove(t.Domain)
				delete(ui.MITM.TargetRows, t.Domain)
				if err := ui.mitmChanged(); err != nil {
					return nil, err
				}
				return ui.mitmRules(), nil
			})
		})

	mcpTool(s, "mitm_list_ws_messages", "List WebSocket messages captured by the proxy, optionally of one flow (payloads of binary frames as base64).",
		mcp.ObjectSchema(map[string]any{
			"flow_id":           pInt("Only this flow's messages"),
			"offset":            pInt(""),
			"limit":             pInt("Default 100"),
			"max_payload_bytes": pInt("Per message, default 64 KiB"),
		}), true, false,
		func(ctx context.Context, a mcpWSListArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				var msgs []*mitm.WSMessage
				for _, m := range ui.mitmState().Proxy.WS.Snapshot() {
					if a.FlowID == 0 || m.FlowID == a.FlowID {
						msgs = append(msgs, m)
					}
				}
				limit := a.MaxPayloadBytes
				if limit <= 0 {
					limit = 64 << 10
				}
				from, to := pageWindow(len(msgs), a.Offset, a.Limit, mcpMITMListLimit)
				rows := make([]map[string]any, 0, to-from)
				for _, m := range msgs[from:to] {
					row := map[string]any{
						"id": m.ID, "flow_id": m.FlowID, "url": m.URL, "to_server": m.ToServer,
						"opcode": mitm.WSOpcodeName(m.Opcode), "time": m.Time.UTC().Format(time.RFC3339Nano),
					}
					putBody(row, m.Payload, "", min(limit, mcpMaxBodyBytes))
					rows = append(rows, row)
				}
				return map[string]any{"total": len(msgs), "offset": from, "messages": rows}, nil
			})
		})
}

func ptr[T any](v T) *T { return &v }
