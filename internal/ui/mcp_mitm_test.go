package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/mitm"
)

func mcpMITMUI(t *testing.T) *AppUI {
	t.Helper()
	ui := mcpTabsUI(t, "first")
	prev := mitm.IsAdminHook
	t.Cleanup(func() {
		mitm.IsAdminHook = prev
		if ui.MITM.Proxy != nil {
			ui.MITM.Proxy.Manual.SetOn(false)
			ui.MITM.StopProxy()
		}
	})
	ui.MITM.Ensure()
	return ui
}

func addTestFlows(ui *AppUI) (*mitm.Flow, *mitm.Flow) {
	now := time.Now()
	a := ui.MITM.Store.Add(&mitm.Flow{
		Method: "GET", Scheme: "https", Host: "example.invalid", Path: "/logo.png", URL: "https://example.invalid/logo.png",
		StatusCode: 200, Status: "200 OK", RespHeaders: [][2]string{{"Content-Type", "image/png"}}, RespBody: []byte{0, 1, 2}, Ended: now,
	})
	b := ui.MITM.Store.Add(&mitm.Flow{
		Method: "POST", Scheme: "https", Host: "example.invalid", Path: "/api", URL: "https://example.invalid/api",
		ReqHeaders: [][2]string{{"Content-Type", "application/json"}, {"X-Stub", "1"}}, ReqBody: []byte(`{"k":1}`), ReqSize: 7,
		StatusCode: 201, Status: "201 Created", RespHeaders: [][2]string{{"Content-Type", "text/plain"}}, RespBody: []byte("stub"), RespSize: 10,
		Started: now.Add(-time.Second), Ended: now,
	})
	return a, b
}

func TestMCPMITMStatusStartStop(t *testing.T) {
	ui := mcpMITMUI(t)
	st := obj(mustTool(t, ui, "mitm_status", nil))
	if st["running"] != false || obj(st["ca"])["present"] != false || st["bind_addr"] != mitm.DefaultAddr {
		t.Fatalf("status = %v", st)
	}
	mitm.IsAdminHook = func() bool { return false }
	if msg := toolErr(t, ui, "mitm_start", map[string]any{"addr": "127.0.0.1:0"}); !strings.Contains(msg, "administrator") {
		t.Errorf("non-admin start = %s", msg)
	}
	mitm.IsAdminHook = func() bool { return true }
	st = obj(mustTool(t, ui, "mitm_start", map[string]any{"addr": "127.0.0.1:0", "show": true}))
	if st["running"] != true || st["addr"] == "" || ui.SidebarSection != "mitm" {
		t.Fatalf("start = %v section=%s", st, ui.SidebarSection)
	}
	st = obj(mustTool(t, ui, "mitm_stop", nil))
	if st["running"] != false {
		t.Errorf("stop = %v", st)
	}
}

func TestMCPMITMOptions(t *testing.T) {
	ui := mcpMITMUI(t)
	toolErr(t, ui, "mitm_set_options", map[string]any{"decrypt": true})
	toolErr(t, ui, "mitm_set_options", map[string]any{"view": "nope"})
	st := obj(mustTool(t, ui, "mitm_set_options", map[string]any{"intercept": true, "intercept_responses": true, "view": "websockets"}))
	if st["intercept"] != true || st["intercept_responses"] != true || st["view"] != "websockets" {
		t.Errorf("options = %v", st)
	}
	if cfg := mitm.LoadConfig(); !cfg.InterceptResponses || cfg.View != "websockets" {
		t.Errorf("options are saved: %+v", cfg)
	}
}

func TestMCPMITMFlows(t *testing.T) {
	ui := mcpMITMUI(t)
	a, b := addTestFlows(ui)
	list := obj(mustTool(t, ui, "mitm_list_flows", map[string]any{"hide_noise": true}))
	if list["total"].(float64) != 1 || obj(arr(list["flows"])[0])["method"] != "POST" {
		t.Fatalf("hide noise = %v", list)
	}
	list = obj(mustTool(t, ui, "mitm_list_flows", map[string]any{"newest_first": true, "limit": 1}))
	row := obj(arr(list["flows"])[0])
	if list["total"].(float64) != 2 || uint64(row["id"].(float64)) != b.ID || row["duration_ms"].(float64) != 1000 {
		t.Errorf("newest first = %v", list)
	}

	f := obj(mustTool(t, ui, "mitm_get_flow", map[string]any{"id": b.ID}))
	req, resp := obj(f["request"]), obj(f["response"])
	if req["body"] != `{"k":1}` || resp["body"] != "stub" || resp["captured_partially"] != true || !strings.Contains(f["curl"].(string), "X-Stub") {
		t.Errorf("get flow = %v", f)
	}
	if obj(obj(mustTool(t, ui, "mitm_get_flow", map[string]any{"id": a.ID}))["response"])["body_encoding"] != "base64" {
		t.Error("binary body is base64")
	}
	toolErr(t, ui, "mitm_get_flow", map[string]any{"id": 999})

	row = obj(mustTool(t, ui, "mitm_annotate_flow", map[string]any{"id": b.ID, "highlight": "red", "comment": "checked"}))
	if row["highlight"] != "red" || row["comment"] != "checked" {
		t.Errorf("annotate = %v", row)
	}
	row = obj(mustTool(t, ui, "mitm_annotate_flow", map[string]any{"id": b.ID, "highlight": ""}))
	if row["highlight"] != nil || row["comment"] != "checked" {
		t.Errorf("clear highlight keeps the comment: %v", row)
	}
	toolErr(t, ui, "mitm_annotate_flow", map[string]any{"id": b.ID, "highlight": "pink"})
	if obj(mustTool(t, ui, "mitm_list_flows", map[string]any{"filter": "checked"}))["total"].(float64) != 1 {
		t.Error("the filter matches comments")
	}

	st := obj(mustTool(t, ui, "mitm_select_flow", map[string]any{"id": b.ID}))
	if uint64(st["selected_flow"].(float64)) != b.ID || ui.SidebarSection != "mitm" {
		t.Errorf("select = %v", st)
	}
	toolErr(t, ui, "mitm_select_flow", map[string]any{"id": 999})

	tab := obj(mustTool(t, ui, "mitm_open_flow", map[string]any{"id": b.ID}))
	if tab["method"] != "POST" || tab["url"] != "https://example.invalid/api" || obj(tab["request"])["body"] != `{"k":1}` {
		t.Errorf("open flow = %v", tab)
	}
	if ui.Tabs[ui.ActiveIdx].URLSubmitted {
		t.Error("mitm_open_flow only opens the tab, it must not resend the captured request")
	}
	tunnel := ui.MITM.Store.Add(&mitm.Flow{Kind: mitm.FlowTunnel, Host: "example.invalid", Ended: time.Now()})
	toolErr(t, ui, "mitm_open_flow", map[string]any{"id": tunnel.ID})

	toolErr(t, ui, "mitm_delete_flows", map[string]any{})
	toolErr(t, ui, "mitm_delete_flows", map[string]any{"ids": []uint64{a.ID, 999}})
	if ui.MITM.Store.Len() != 3 {
		t.Fatal("a bad id deletes nothing")
	}
	mustTool(t, ui, "mitm_delete_flows", map[string]any{"ids": []uint64{b.ID}})
	if ui.MITM.Store.Len() != 2 || ui.MITM.Selected != 0 {
		t.Errorf("delete: len=%d selected=%d", ui.MITM.Store.Len(), ui.MITM.Selected)
	}
	ui.MITM.Proxy.WS.Add(&mitm.WSMessage{FlowID: a.ID, ToServer: true, Opcode: 1, Payload: []byte("hello")})
	ui.MITM.Proxy.WS.Add(&mitm.WSMessage{FlowID: tunnel.ID, Opcode: 2, Payload: []byte{0, 1}})
	msgs := obj(mustTool(t, ui, "mitm_list_ws_messages", map[string]any{"flow_id": a.ID}))
	m := obj(arr(msgs["messages"])[0])
	if msgs["total"].(float64) != 1 || m["body"] != "hello" || m["to_server"] != true || m["opcode"] != "text" {
		t.Errorf("ws = %v", msgs)
	}
	if obj(arr(obj(mustTool(t, ui, "mitm_list_ws_messages", map[string]any{"max_payload_bytes": 1}))["messages"])[0])["body_truncated"] != true {
		t.Error("payload limit")
	}
	mustTool(t, ui, "mitm_delete_flows", map[string]any{"all": true})
	if ui.MITM.Store.Len() != 0 || ui.MITM.Proxy.WS.Len() != 0 {
		t.Error("delete all")
	}
}

func TestMCPMITMIntercept(t *testing.T) {
	ui := mcpMITMUI(t)
	mustTool(t, ui, "mitm_set_options", map[string]any{"intercept": true})
	type res struct {
		raw  []byte
		drop bool
	}
	hold := func(raw string) chan res {
		ch := make(chan res, 1)
		go func() {
			out, drop := ui.MITM.Proxy.Manual.HoldContext(context.Background(), &mitm.Held{Kind: mitm.HeldRequest, Method: "GET", URL: "https://example.invalid/", Raw: []byte(raw)})
			ch <- res{out, drop}
		}()
		return ch
	}
	waitHeld := func(n int) {
		deadline := time.Now().Add(5 * time.Second)
		for ui.MITM.Proxy.Manual.Len() != n {
			if time.Now().After(deadline) {
				t.Fatalf("held = %d, want %d", ui.MITM.Proxy.Manual.Len(), n)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	first := hold("GET / HTTP/1.1\r\n\r\n")
	waitHeld(1)
	second := hold("GET /2 HTTP/1.1\r\n\r\n")
	waitHeld(2)
	held := arr(mustTool(t, ui, "mitm_list_intercepted", nil))
	if len(held) != 2 || obj(held[0])["raw"] != "GET / HTTP/1.1\r\n\r\n" {
		t.Fatalf("held = %v", held)
	}
	id1, id2 := obj(held[0])["id"], obj(held[1])["id"]
	out := obj(mustTool(t, ui, "mitm_forward", map[string]any{"id": id1, "raw": "GET /edited HTTP/1.1\r\n\r\n"}))
	if out["still_held"].(float64) != 1 {
		t.Errorf("forward = %v", out)
	}
	if r := <-first; r.drop || string(r.raw) != "GET /edited HTTP/1.1\r\n\r\n" {
		t.Errorf("forwarded = %+v", r)
	}
	toolErr(t, ui, "mitm_forward", map[string]any{"id": id1})
	mustTool(t, ui, "mitm_drop", map[string]any{"id": id2})
	if r := <-second; !r.drop {
		t.Error("dropped")
	}
	toolErr(t, ui, "mitm_drop", map[string]any{"id": id2})

	head := "POST /up HTTP/1.1\r\nContent-Type: application/octet-stream\r\n\r\n"
	body := string([]byte{0x00, 0xff, 0xfe, 0x80, 0x01})
	third := hold(head + body)
	waitHeld(1)
	row := obj(arr(mustTool(t, ui, "mitm_list_intercepted", nil))[0])
	if row["raw"] != head || row["body_kept_bytes"].(float64) != 5 {
		t.Fatalf("a binary body is kept out of raw: %v", row)
	}
	edited := strings.Replace(head, "/up", "/moved", 1)
	mustTool(t, ui, "mitm_forward", map[string]any{"id": row["id"], "raw": edited})
	if r := <-third; r.drop || string(r.raw) != edited+body {
		t.Errorf("the binary body survives an edited head: %q", r.raw)
	}
	fourth := hold(head + body)
	waitHeld(1)
	row = obj(arr(mustTool(t, ui, "mitm_list_intercepted", nil))[0])
	mustTool(t, ui, "mitm_forward", map[string]any{"id": row["id"], "raw": row["raw"]})
	if r := <-fourth; r.drop || string(r.raw) != head+body {
		t.Errorf("an unchanged head forwards the original message: %q", r.raw)
	}
}

func TestMCPMITMRules(t *testing.T) {
	ui := mcpMITMUI(t)
	rules := obj(mustTool(t, ui, "mitm_get_rules", nil))
	if len(arr(rules["match_replace"])) != 0 || len(arr(rules["targets"])) != 0 {
		t.Fatalf("empty rules = %v", rules)
	}
	for _, bad := range []map[string]any{
		{"type": "x", "area": "body", "pattern": "a"},
		{"type": "request", "area": "x", "pattern": "a"},
		{"type": "request", "area": "body", "pattern": " "},
		{"type": "request", "area": "body", "pattern": "(", "regex": true},
	} {
		toolErr(t, ui, "mitm_set_match_replace", map[string]any{"rules": []any{bad}})
	}
	rules = obj(mustTool(t, ui, "mitm_set_match_replace", map[string]any{"rules": []any{
		map[string]any{"enabled": true, "type": "request", "area": "header", "pattern": "X-Old", "replacement": "X-New"},
		map[string]any{"enabled": false, "type": "response", "area": "body", "pattern": "a+", "regex": true, "replacement": "b", "comment": "c"},
	}}))
	mr := arr(rules["match_replace"])
	if len(mr) != 2 || obj(mr[1])["regex"] != true || obj(mr[1])["comment"] != "c" {
		t.Fatalf("mr = %v", mr)
	}
	mustTool(t, ui, "mitm_set_match_replace", map[string]any{"rules": []any{mr[1]}})
	if got := ui.MITM.Proxy.MR.Snapshot(); len(got) != 1 || got[0].Pattern != "a+" {
		t.Errorf("replace list = %+v", got)
	}
	if cfg := mitm.LoadConfig(); len(cfg.MatchReplace) != 1 {
		t.Errorf("rules are saved: %+v", cfg.MatchReplace)
	}

	toolErr(t, ui, "mitm_set_scope", map[string]any{"rules": []any{map[string]any{"kind": "x", "field": "host", "pattern": "a"}}})
	toolErr(t, ui, "mitm_set_scope", map[string]any{"rules": []any{map[string]any{"kind": "include", "field": "x", "pattern": "a"}}})
	rules = obj(mustTool(t, ui, "mitm_set_scope", map[string]any{"rules": []any{map[string]any{"enabled": true, "kind": "include", "field": "host", "pattern": "example.invalid"}}}))
	if len(arr(rules["scope"])) != 1 || ui.MITM.Proxy.ScopeR.Len() != 1 {
		t.Errorf("scope = %v", rules["scope"])
	}

	mustTool(t, ui, "mitm_set_match_replace", map[string]any{"rules": []any{map[string]any{"type": "request", "area": "body", "pattern": "kept"}}})
	if got := ui.MITM.Proxy.MR.Snapshot(); len(got) != 1 || !got[0].Enabled {
		t.Errorf("a rule without enabled is on: %+v", got)
	}
	mustTool(t, ui, "mitm_set_scope", map[string]any{"rules": []any{map[string]any{"kind": "exclude", "field": "host", "pattern": "example.invalid"}}})
	if got := ui.MITM.Proxy.ScopeR.Snapshot(); len(got) != 1 || !got[0].Enabled {
		t.Errorf("a scope rule without enabled is on: %+v", got)
	}
	if msg := toolErr(t, ui, "mitm_set_match_replace", map[string]any{"rule": []any{}}); !strings.Contains(msg, "rules") {
		t.Errorf("missing rules = %s", msg)
	}
	toolErr(t, ui, "mitm_set_scope", map[string]any{})
	if len(ui.MITM.Proxy.MR.Snapshot()) != 1 || ui.MITM.Proxy.ScopeR.Len() != 1 {
		t.Error("a call without rules must not wipe the lists")
	}
	mustTool(t, ui, "mitm_set_intercept_conditions", map[string]any{"kind": "request", "conditions": []any{map[string]any{"field": "host", "value": "example.invalid"}}})
	if _, conds := ui.MITM.Proxy.IRules.Snapshot("request"); len(conds) != 1 || !conds[0].Enabled {
		t.Errorf("a condition without enabled is on: %+v", conds)
	}

	toolErr(t, ui, "mitm_set_intercept_conditions", map[string]any{"kind": "x"})
	toolErr(t, ui, "mitm_set_intercept_conditions", map[string]any{"kind": "request", "conditions": []any{map[string]any{"field": "x", "value": "a"}}})
	toolErr(t, ui, "mitm_set_intercept_conditions", map[string]any{"kind": "request", "conditions": []any{map[string]any{"field": "host", "value": ""}}})
	rules = obj(mustTool(t, ui, "mitm_set_intercept_conditions", map[string]any{"kind": "response", "enabled": true, "conditions": []any{
		map[string]any{"enabled": true, "field": "status", "value": "500"}, map[string]any{"enabled": true, "or": true, "field": "scope"},
	}}))
	resp := obj(obj(rules["intercept_conditions"])["response"])
	if resp["enabled"] != true || len(arr(resp["conditions"])) != 2 {
		t.Errorf("conditions = %v", resp)
	}
	mustTool(t, ui, "mitm_set_intercept_conditions", map[string]any{"kind": "response", "enabled": false})
	if on, list := ui.MITM.Proxy.IRules.Snapshot(mitm.HeldResponse); on || len(list) != 2 {
		t.Errorf("enabled only: on=%v list=%v", on, list)
	}

	toolErr(t, ui, "mitm_set_target", map[string]any{"domain": "nodot"})
	toolErr(t, ui, "mitm_set_target", map[string]any{"domain": "api.example.invalid", "upstream": "manual"})
	toolErr(t, ui, "mitm_set_target", map[string]any{"domain": "api.example.invalid", "tls": "x"})
	toolErr(t, ui, "mitm_set_target", map[string]any{"domain": "api.example.invalid", "delay_ms": -1})
	rules = obj(mustTool(t, ui, "mitm_set_target", map[string]any{"domain": "API.example.invalid"}))
	tg := obj(arr(rules["targets"])[0])
	if tg["domain"] != "api.example.invalid" || tg["upstream"] != "auto" || tg["tls"] != "decrypt" || !strings.Contains(tg["hosts_line"].(string), "api.example.invalid") {
		t.Fatalf("target = %v", tg)
	}
	rules = obj(mustTool(t, ui, "mitm_set_target", map[string]any{"domain": "api.example.invalid", "upstream": "manual", "upstream_addr": "127.0.0.1:9", "tls": "tunnel", "delay_ms": 50, "doh": true}))
	tg = obj(arr(rules["targets"])[0])
	if len(arr(rules["targets"])) != 1 || tg["upstream_addr"] != "127.0.0.1:9" || tg["delay_ms"].(float64) != 50 || tg["doh"] != true || tg["tls"] != "tunnel" {
		t.Errorf("update target = %v", tg)
	}
	row := &mitm.TargetRow{Expanded: true}
	row.AddrInput.SetText("127.0.0.1:9")
	row.DelayInput.SetText("50")
	ui.MITM.TargetRows["api.example.invalid"] = row
	rules = obj(mustTool(t, ui, "mitm_set_target", map[string]any{"domain": "api.example.invalid:443", "upstream_addr": "127.0.0.1:10", "delay_ms": 0}))
	tg = obj(arr(rules["targets"])[0])
	if len(arr(rules["targets"])) != 1 || tg["upstream_addr"] != "127.0.0.1:10" {
		t.Errorf("a domain with a port addresses the same target: %v", rules["targets"])
	}
	if row.AddrInput.Text() != "127.0.0.1:10" || row.DelayInput.Text() != "" {
		t.Errorf("the open sidebar row would write the old values back: addr=%q delay=%q", row.AddrInput.Text(), row.DelayInput.Text())
	}
	toolErr(t, ui, "mitm_remove_target", map[string]any{"domain": "other.example.invalid"})
	rules = obj(mustTool(t, ui, "mitm_remove_target", map[string]any{"domain": "api.example.invalid"}))
	if len(arr(rules["targets"])) != 0 {
		t.Errorf("remove target = %v", rules["targets"])
	}
}
