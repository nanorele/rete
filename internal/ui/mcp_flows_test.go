package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rete/internal/ui/flow"
)

func flowTestUI(t *testing.T) *AppUI {
	t.Helper()
	ui := mcpTestUI(t)
	ui.Flow = ui.newFlowEditor()
	return ui
}

func nodeByID(view map[string]any, id string) map[string]any {
	for _, n := range arr(view["nodes"]) {
		if obj(n)["id"] == id {
			return obj(n)
		}
	}
	return nil
}

func TestMCPCreateScenarioWithGraph(t *testing.T) {
	ui := flowTestUI(t)
	view := obj(mustTool(t, ui, "create_scenario", map[string]any{
		"name": "Login flow",
		"nodes": []map[string]any{
			{"id": "req", "kind": "http", "name": "Login", "method": "POST", "url": "{{base}}/login", "headers": "X-A: 1"},
			{"id": "wait", "kind": "delay", "delay_ms": "10"},
		},
		"edges": []map[string]any{
			{"from": "start", "to": "req"},
			{"from": "Login", "to": "wait", "cond": "status", "value": "200"},
		},
	}))
	id := view["id"].(string)
	if len(arr(view["nodes"])) != 3 || len(arr(view["edges"])) != 2 {
		t.Fatalf("view = %v", view)
	}
	if nodeByID(view, "req")["kind"] != "http" || obj(arr(view["edges"])[1])["cond"] != "status" {
		t.Errorf("kinds = %v", view)
	}
	list := arr(mustTool(t, ui, "list_scenarios", map[string]any{}))
	found := false
	for _, s := range list {
		if obj(s)["id"] == id && obj(s)["name"] == "Login flow" {
			found = true
		}
	}
	if !found {
		t.Errorf("list = %v", list)
	}
	got := obj(mustTool(t, ui, "get_scenario", map[string]any{"id": "Login flow"}))
	if got["id"] != id {
		t.Error("lookup by name")
	}
	toolErr(t, ui, "get_scenario", map[string]any{"id": "missing"})
	toolErr(t, ui, "get_scenario", map[string]any{"id": ""})

	for _, bad := range []map[string]any{
		{"name": "x", "nodes": []map[string]any{{"kind": "bogus"}}},
		{"name": "x", "nodes": []map[string]any{{"kind": 5}}},
		{"name": "x", "edges": []map[string]any{{"from": "start", "to": "nowhere"}}},
		{"name": "x", "edges": []map[string]any{{"from": "start", "to": "start"}}},
		{"name": "x", "nodes": []map[string]any{{"kind": "note", "id": "a"}, {"kind": "note", "id": "a"}}},
		{"name": "x", "nodes": []map[string]any{{"kind": "note", "x": "left"}}},
	} {
		toolErr(t, ui, "create_scenario", bad)
	}

	own := obj(mustTool(t, ui, "create_scenario", map[string]any{
		"name":  "Own start",
		"nodes": []map[string]any{{"id": "s", "kind": "start"}, {"id": "n", "kind": "note"}},
		"edges": []map[string]any{{"from": "s", "to": "n", "cond": "always"}},
		"open":  true,
	}))
	starts := 0
	for _, n := range arr(own["nodes"]) {
		if obj(n)["kind"] == "start" {
			starts++
		}
	}
	if starts != 1 || own["open"] != true || ui.SidebarSection != "flows" || ui.Flow.Scenario.ID != own["id"] {
		t.Errorf("own start = %v", own)
	}
}

func TestMCPScenarioNodeAndEdgeEditing(t *testing.T) {
	ui := flowTestUI(t)
	id := obj(mustTool(t, ui, "create_scenario", map[string]any{"name": "S", "open": true}))["id"].(string)
	v := obj(mustTool(t, ui, "add_scenario_node", map[string]any{
		"scenario_id": id, "connect_from": "start",
		"node": map[string]any{"kind": "set_var", "var_name": "a", "var_value": "1"},
	}))
	nid := obj(v["changed"])["node_id"].(string)
	n := nodeByID(v, nid)
	if n["kind"] != "set_var" || n["x"].(float64) <= 80 || len(arr(v["edges"])) != 1 {
		t.Errorf("added = %v", v)
	}
	if ui.Flow.Scenario.NodeByID(nid) == nil {
		t.Error("the open editor must show the node")
	}
	toolErr(t, ui, "add_scenario_node", map[string]any{"scenario_id": id, "node": map[string]any{"kind": "nope"}})
	toolErr(t, ui, "add_scenario_node", map[string]any{"scenario_id": id, "node": map[string]any{"kind": "note"}, "connect_from": "ghost"})
	toolErr(t, ui, "add_scenario_node", map[string]any{"scenario_id": "missing", "node": map[string]any{"kind": "note"}})

	v = obj(mustTool(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": nid, "fields": map[string]any{"var_value": "2", "id": "ignored"}}))
	if nodeByID(v, nid)["var_value"] != "2" {
		t.Errorf("update node = %v", v)
	}
	mustTool(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": nid, "fields": map[string]any{"kind": "note"}})
	toolErr(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": "start", "fields": map[string]any{"kind": "note"}})
	toolErr(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": nid, "fields": map[string]any{"kind": "start"}})
	toolErr(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": nid, "fields": map[string]any{"kind": "zzz"}})
	toolErr(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": "ghost", "fields": map[string]any{}})

	v = obj(mustTool(t, ui, "add_scenario_edge", map[string]any{"scenario_id": id, "edge": map[string]any{"id": "e2", "from": nid, "to": "start", "cond": "body_value", "value": "a.b", "op": "==", "value2": "x"}}))
	if len(arr(v["edges"])) != 2 {
		t.Fatalf("edges = %v", v["edges"])
	}
	toolErr(t, ui, "add_scenario_edge", map[string]any{"scenario_id": id, "edge": map[string]any{"id": "e2", "from": nid, "to": "start"}})
	toolErr(t, ui, "add_scenario_edge", map[string]any{"scenario_id": id, "edge": map[string]any{"from": nid, "to": "start", "cond": "nope"}})
	toolErr(t, ui, "add_scenario_edge", map[string]any{"scenario_id": id, "edge": map[string]any{"from": nid}})

	v = obj(mustTool(t, ui, "update_scenario_edge", map[string]any{"scenario_id": id, "edge_id": "e2", "fields": map[string]any{"cond": "array_count", "op": ">=", "count": "3", "from_side": "bottom"}}))
	for _, e := range arr(v["edges"]) {
		if obj(e)["id"] == "e2" && (obj(e)["cond"] != "array_count" || obj(e)["from_side"] != "b") {
			t.Errorf("edge = %v", e)
		}
	}
	toolErr(t, ui, "update_scenario_edge", map[string]any{"scenario_id": id, "edge_id": "ghost", "fields": map[string]any{}})
	toolErr(t, ui, "update_scenario_edge", map[string]any{"scenario_id": id, "edge_id": "e2", "fields": map[string]any{"to": nid}})
	mustTool(t, ui, "delete_scenario_edge", map[string]any{"scenario_id": id, "edge_id": "e2"})
	toolErr(t, ui, "delete_scenario_edge", map[string]any{"scenario_id": id, "edge_id": "e2"})

	toolErr(t, ui, "delete_scenario_node", map[string]any{"scenario_id": id, "node_id": "start"})
	toolErr(t, ui, "delete_scenario_node", map[string]any{"scenario_id": id, "node_id": "ghost"})
	v = obj(mustTool(t, ui, "delete_scenario_node", map[string]any{"scenario_id": id, "node_id": nid}))
	if len(arr(v["nodes"])) != 1 || len(arr(v["edges"])) != 0 {
		t.Errorf("delete node = %v", v)
	}

	v = obj(mustTool(t, ui, "update_scenario", map[string]any{
		"id": id, "name": "Renamed",
		"nodes": []map[string]any{{"id": "d", "kind": "delay", "delay_ms": "1"}},
		"edges": []map[string]any{{"from": "start", "to": "d"}},
	}))
	if v["name"] != "Renamed" || len(arr(v["nodes"])) != 2 || len(arr(v["edges"])) != 1 {
		t.Errorf("update scenario = %v", v)
	}
	v = obj(mustTool(t, ui, "update_scenario", map[string]any{"id": id, "edges": []map[string]any{}}))
	if len(arr(v["edges"])) != 0 {
		t.Error("edges replaced")
	}
	toolErr(t, ui, "update_scenario", map[string]any{"id": id, "nodes": []map[string]any{{"kind": "x"}}})
	toolErr(t, ui, "update_scenario", map[string]any{"id": id, "edges": []map[string]any{{"from": "a"}}})
	if ui.Flow.Scenario.NameEd.Text() != "Renamed" {
		t.Error("the editor shows the new name")
	}
}

func TestMCPAddRequestToScenarioAndRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	}))
	defer srv.Close()
	ui := flowTestUI(t)
	col := obj(mustTool(t, ui, "create_collection", map[string]any{"name": "C"}))["collection_id"].(string)
	mustTool(t, ui, "create_request", map[string]any{"collection_id": col, "name": "Ping", "url": srv.URL + "/ping", "headers": []map[string]any{{"key": "X-A", "value": "1"}}})
	id := obj(mustTool(t, ui, "create_scenario", map[string]any{"name": "Runner"}))["id"].(string)

	toolErr(t, ui, "run_scenario", map[string]any{"id": id})

	v := obj(mustTool(t, ui, "add_request_to_scenario", map[string]any{"scenario_id": id, "collection_id": col, "path": []int{0}, "connect_from": "start"}))
	nid := obj(v["changed"])["node_id"].(string)
	if n := nodeByID(v, nid); n["url"] != srv.URL+"/ping" || !strings.Contains(n["headers"].(string), "X-A: 1") || len(arr(v["edges"])) != 1 {
		t.Fatalf("added = %v", v)
	}
	toolErr(t, ui, "add_request_to_scenario", map[string]any{"scenario_id": id, "collection_id": col})
	toolErr(t, ui, "add_request_to_scenario", map[string]any{"scenario_id": "missing", "collection_id": col, "path": []int{0}})
	toolErr(t, ui, "add_request_to_scenario", map[string]any{"scenario_id": id, "collection_id": "missing"})
	toolErr(t, ui, "add_request_to_scenario", map[string]any{"scenario_id": id, "collection_id": col, "path": []int{0}, "connect_from": "ghost"})

	res := obj(mustTool(t, ui, "run_scenario", map[string]any{"id": id, "max_body_chars": 100}))
	if res["done"] != true || res["failed"] == true {
		t.Fatalf("run = %v", res)
	}
	steps := arr(res["steps"])
	ok := false
	for _, s := range steps {
		if strings.Contains(obj(s)["body"].(string), "/ping") {
			ok = true
		}
	}
	if !ok {
		t.Errorf("steps = %v", steps)
	}
	runs := obj(mustTool(t, ui, "get_scenario_runs", map[string]any{}))
	if runs["scenario_id"] != id || len(arr(runs["runs"])) != 1 {
		t.Errorf("runs = %v", runs)
	}
	started := obj(mustTool(t, ui, "run_scenario", map[string]any{"id": id, "wait": false}))
	if started["started"] == nil {
		t.Errorf("no wait = %v", started)
	}
	mustTool(t, ui, "stop_scenario", map[string]any{})
	for ui.Flow.Runner.Running() {
		mustTool(t, ui, "stop_scenario", map[string]any{})
	}
	if obj(mustTool(t, ui, "stop_scenario", map[string]any{}))["running"] != false {
		t.Error("nothing running")
	}
	toolErr(t, ui, "run_scenario", map[string]any{"id": "missing"})
}

func TestMCPScenarioListOperations(t *testing.T) {
	ui := flowTestUI(t)
	a := obj(mustTool(t, ui, "create_scenario", map[string]any{"name": "A"}))["id"].(string)
	b := obj(mustTool(t, ui, "create_scenario", map[string]any{"name": "B"}))["id"].(string)

	if obj(mustTool(t, ui, "rename_scenario", map[string]any{"id": a, "name": "A2"}))["name"] != "A2" {
		t.Error("rename closed scenario")
	}
	toolErr(t, ui, "rename_scenario", map[string]any{"id": a, "name": " "})
	toolErr(t, ui, "rename_scenario", map[string]any{"id": "missing", "name": "x"})
	mustTool(t, ui, "open_scenario", map[string]any{"id": a})
	if ui.Flow.Scenario.ID != a || ui.SidebarSection != "flows" {
		t.Fatal("open")
	}
	mustTool(t, ui, "open_scenario", map[string]any{"id": a})
	toolErr(t, ui, "open_scenario", map[string]any{"id": "missing"})
	if obj(mustTool(t, ui, "rename_scenario", map[string]any{"id": a, "name": "A3"}))["name"] != "A3" || ui.Flow.Scenario.NameEd.Text() != "A3" {
		t.Error("rename open scenario")
	}

	dup := obj(mustTool(t, ui, "duplicate_scenario", map[string]any{"id": b}))
	if !strings.HasSuffix(dup["name"].(string), "Copy") {
		t.Errorf("dup = %v", dup)
	}
	toolErr(t, ui, "duplicate_scenario", map[string]any{"id": "missing"})

	sep := obj(mustTool(t, ui, "add_scenario_separator", map[string]any{"after_id": a}))["id"].(string)
	mustTool(t, ui, "add_scenario_separator", map[string]any{})
	toolErr(t, ui, "add_scenario_separator", map[string]any{"after_id": "missing"})
	ids := arr(mustTool(t, ui, "reorder_scenarios", map[string]any{"ids": []string{b, sep}}))
	if ids[0] != b || ids[1] != sep {
		t.Errorf("order = %v", ids)
	}
	list := arr(mustTool(t, ui, "list_scenarios", map[string]any{}))
	if obj(list[0])["id"] != b || obj(list[1])["separator"] != true {
		t.Errorf("list = %v", list)
	}
	toolErr(t, ui, "get_scenario", map[string]any{"id": sep})
	mustTool(t, ui, "delete_scenario", map[string]any{"id": sep})
	mustTool(t, ui, "delete_scenario", map[string]any{"id": dup["id"]})
	toolErr(t, ui, "delete_scenario", map[string]any{"id": "missing"})

	exported := mustTool(t, ui, "export_scenario", map[string]any{"id": b})
	data, ok := exported.(map[string]any)
	if !ok || data["name"] != "B" || data["open"] != nil {
		t.Fatalf("export = %v", exported)
	}
	txt, _ := callTool(t, ui, "export_scenario", map[string]any{"id": b})
	imp := obj(mustTool(t, ui, "import_scenario", map[string]any{"json": txt}))
	if imp["id"] == b || imp["name"] != "B" {
		t.Errorf("import = %v", imp)
	}
	toolErr(t, ui, "import_scenario", map[string]any{"json": "{"})
	toolErr(t, ui, "import_scenario", map[string]any{"json": `{"nodes":[]}`})
	toolErr(t, ui, "export_scenario", map[string]any{"id": "missing"})

	mustTool(t, ui, "create_scenario", map[string]any{"name": "Same"})
	mustTool(t, ui, "create_scenario", map[string]any{"name": "Same"})
	if !strings.Contains(toolErr(t, ui, "get_scenario", map[string]any{"id": "Same"}), "use the id") {
		t.Error("ambiguous scenario names")
	}
}

func TestMCPScenarioRunsWithoutEditor(t *testing.T) {
	ui := mcpTestUI(t)
	ui.Flow = nil
	runs := obj(mustTool(t, ui, "get_scenario_runs", map[string]any{}))
	if len(arr(runs["runs"])) != 0 {
		t.Error("no editor, no runs")
	}
	if obj(mustTool(t, ui, "stop_scenario", map[string]any{}))["running"] != false {
		t.Error("stop without editor")
	}
	id := obj(mustTool(t, ui, "create_scenario", map[string]any{"name": "Lazy", "open": true}))["id"].(string)
	if ui.Flow == nil || ui.Flow.Scenario.ID != id {
		t.Error("opening must create the editor")
	}
	if !hasStartNode(flow.NewScenarioData("x")) {
		t.Error("new scenarios have a start node")
	}
}

func startNodes(view map[string]any) int {
	n := 0
	for _, node := range arr(view["nodes"]) {
		if obj(node)["kind"] == "start" {
			n++
		}
	}
	return n
}

func TestMCPScenarioKeepsOneStartNode(t *testing.T) {
	ui := flowTestUI(t)
	view := obj(mustTool(t, ui, "create_scenario", map[string]any{
		"name":  "One start",
		"nodes": []map[string]any{{"id": "a", "kind": "http", "url": "https://example.invalid/a"}, {"id": "b", "kind": "delay", "delay_ms": "1"}},
		"edges": []map[string]any{{"from": "start", "to": "a"}, {"from": "a", "to": "b"}},
	}))
	id := view["id"].(string)
	toolErr(t, ui, "add_scenario_node", map[string]any{"scenario_id": id, "node": map[string]any{"kind": "start"}})
	toolErr(t, ui, "add_scenario_node", map[string]any{"scenario_id": id, "node": map[string]any{"kind": 0}})
	for _, kind := range []any{"Start", " START ", 0} {
		toolErr(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": "a", "fields": map[string]any{"kind": kind}})
	}
	toolErr(t, ui, "update_scenario_node", map[string]any{"scenario_id": id, "node_id": "start", "fields": map[string]any{"kind": "http"}})
	toolErr(t, ui, "create_scenario", map[string]any{"name": "Two", "nodes": []map[string]any{{"kind": "start"}, {"kind": "start"}}})
	if got := obj(mustTool(t, ui, "get_scenario", map[string]any{"id": id})); startNodes(got) != 1 {
		t.Fatalf("start nodes = %d", startNodes(got))
	}

	view = obj(mustTool(t, ui, "update_scenario", map[string]any{"id": id, "nodes": []map[string]any{
		{"id": "a", "kind": "http", "url": "https://example.invalid/changed"}, {"id": "c", "kind": "note", "body": "x"},
	}}))
	if len(arr(view["edges"])) != 1 || obj(arr(view["edges"])[0])["to"] != "a" || nodeByID(view, "a")["url"] != "https://example.invalid/changed" {
		t.Errorf("replacing nodes keeps the edges between surviving nodes: %v", view["edges"])
	}

	native := `{"name":"native","nodes":[{"id":"s","kind":0,"x":80,"y":200},{"id":"h","kind":1,"x":300,"y":200}],"edges":[{"id":"e","from":"s","to":"h"}]}`
	imp := obj(mustTool(t, ui, "import_scenario", map[string]any{"json": native}))
	if startNodes(imp) != 1 || nodeByID(imp, "h")["kind"] != "http" || len(arr(imp["edges"])) != 1 {
		t.Errorf("a scenario file with numeric kinds imports: %v", imp)
	}
}

func TestMCPDeleteOpenScenarioLeavesTheEditor(t *testing.T) {
	ui := flowTestUI(t)
	id := obj(mustTool(t, ui, "create_scenario", map[string]any{"name": "Doomed", "open": true}))["id"].(string)
	mustTool(t, ui, "set_sidebar_section", map[string]any{"section": "requests"})
	mustTool(t, ui, "delete_scenario", map[string]any{"id": id})
	toolErr(t, ui, "get_scenario", map[string]any{"id": id})
	toolErr(t, ui, "rename_scenario", map[string]any{"id": id, "name": "zombie"})
	toolErr(t, ui, "run_scenario", map[string]any{"id": id})
	for _, s := range arr(mustTool(t, ui, "list_scenarios", map[string]any{})) {
		if obj(s)["id"] == id {
			t.Error("the deleted scenario came back")
		}
	}
}

func TestMCPRunScenarioIgnoresStepModeAndValidatesFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	ui := flowTestUI(t)
	id := obj(mustTool(t, ui, "create_scenario", map[string]any{
		"name": "Stepper", "open": true,
		"nodes": []map[string]any{{"id": "a", "kind": "http", "url": srv.URL}},
		"edges": []map[string]any{{"from": "start", "to": "a"}},
	}))["id"].(string)
	ui.Flow.Runner.SetStepMode(true)
	out := obj(mustTool(t, ui, "run_scenario", map[string]any{"id": id, "timeout_ms": 5000}))
	if out["timed_out"] == true || out["done"] != true || len(arr(out["steps"])) != 1 {
		t.Errorf("run_scenario must not wait in step mode: %v", out)
	}
	if !ui.Flow.Runner.StepMode() {
		t.Error("run_scenario must leave the user's step mode switch on")
	}

	colID := seedMCPCollection(t, ui)
	before := len(arr(obj(mustTool(t, ui, "get_scenario", map[string]any{"id": id}))["nodes"]))
	toolErr(t, ui, "add_request_to_scenario", map[string]any{"scenario_id": id, "collection_id": colID, "path": []int{0, 0}, "connect_from": "typo"})
	if after := len(arr(obj(mustTool(t, ui, "get_scenario", map[string]any{"id": id}))["nodes"])); after != before {
		t.Errorf("a rejected add_request_to_scenario must not add the node: %d -> %d", before, after)
	}
}
