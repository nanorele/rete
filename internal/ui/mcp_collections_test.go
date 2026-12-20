package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/collections"
)

func seedMCPCollection(t *testing.T, ui *AppUI) string {
	t.Helper()
	col := obj(mustTool(t, ui, "create_collection", map[string]any{"name": "Demo"}))
	id := col["collection_id"].(string)
	mustTool(t, ui, "create_folder", map[string]any{"collection_id": id, "name": "Users"})
	mustTool(t, ui, "create_request", map[string]any{
		"collection_id": id, "name_path": []string{"Users"}, "name": "List users",
		"method": "get", "url": "{{base}}/users?page=1",
	})
	return id
}

func TestMCPCreateAndListCollections(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	list := arr(mustTool(t, ui, "list_collections", map[string]any{}))
	if len(list) != 1 {
		t.Fatalf("list = %v", list)
	}
	c := obj(list[0])
	if c["id"] != id || c["name"] != "Demo" || c["requests"].(float64) != 1 {
		t.Errorf("collection = %v", c)
	}
	tree := obj(c["tree"])
	users := obj(arr(tree["children"])[0])
	req := obj(arr(users["children"])[0])
	if users["kind"] != "folder" || req["kind"] != "request" || req["method"] != "GET" {
		t.Errorf("tree = %v", tree)
	}
	if p := arr(req["path"]); len(p) != 2 || p[0].(float64) != 0 || p[1].(float64) != 0 {
		t.Errorf("path = %v", req["path"])
	}
	shallow := arr(mustTool(t, ui, "list_collections", map[string]any{"collection_id": "Demo", "depth": 0}))
	if len(shallow) != 1 || obj(obj(shallow[0])["tree"])["children"] != nil {
		t.Errorf("depth 0 = %v", shallow)
	}
	if len(arr(mustTool(t, ui, "list_collections", map[string]any{"collection_id": "zzz"}))) != 0 {
		t.Error("filter must exclude other collections")
	}
	if len(ui.VisibleCols) == 0 {
		t.Error("the sidebar rows must be rebuilt")
	}
}

func TestMCPGetNodeAndRequestSettings(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	n := obj(mustTool(t, ui, "get_node", map[string]any{"collection_id": id, "path": []int{0, 0}}))
	req := obj(n["request"])
	if req["url"] != "{{base}}/users?page=1" || req["body_type"] != "none" {
		t.Errorf("request = %v", req)
	}
	params := arr(req["params"])
	if len(params) != 1 || obj(params[0])["key"] != "page" {
		t.Errorf("params = %v", params)
	}
	root := obj(mustTool(t, ui, "get_node", map[string]any{"collection_id": id}))
	if root["kind"] != "collection" || len(arr(root["children"])) != 1 {
		t.Errorf("root = %v", root)
	}
	toolErr(t, ui, "get_node", map[string]any{"collection_id": id, "path": []int{5}})
	toolErr(t, ui, "get_node", map[string]any{"collection_id": id, "name_path": []string{"nope"}})
	toolErr(t, ui, "get_node", map[string]any{"collection_id": "missing"})
	toolErr(t, ui, "get_node", map[string]any{})
}

func TestMCPUpdateRequestAllSettings(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	ref := map[string]any{"collection_id": id, "name_path": []string{"users", "list users"}}
	args := map[string]any{
		"name":    "Create user",
		"method":  "post",
		"url":     "{{base}}/users",
		"params":  []map[string]any{{"key": "dry", "value": "1"}, {"key": "skip", "value": "x", "disabled": true}},
		"headers": []map[string]any{{"key": "X-One", "value": "1"}, {"key": "X-Off", "value": "0", "disabled": true}},
		"body":    `{"name":"placeholder"}`,
		"auth":    map[string]any{"type": "bearer", "token": "token-placeholder"},
		"cookies": []map[string]any{{"key": "sid", "value": "cookie-placeholder"}},
	}
	for k, v := range ref {
		args[k] = v
	}
	out := obj(mustTool(t, ui, "update_request", args))
	req := obj(out["request"])
	if out["name"] != "Create user" || req["method"] != "POST" || req["url"] != "{{base}}/users?dry=1" || req["body_type"] != "raw" {
		t.Fatalf("updated = %v", out)
	}
	hdr := arr(req["headers"])
	if len(hdr) != 2 || obj(hdr[1])["disabled"] != true {
		t.Errorf("headers = %v", hdr)
	}
	if obj(req["auth"])["type"] != "bearer" || len(arr(req["cookies"])) != 1 {
		t.Errorf("auth/cookies = %v %v", req["auth"], req["cookies"])
	}
	node := ui.Collections[0].Data.Root.Children[0].Children[0]
	if node.Request.Headers["X-One"] != "1" || node.Request.Headers["X-Off"] != "" {
		t.Errorf("enabled header map = %v", node.Request.Headers)
	}
	if _, ok := ui.dirtyCollections[id]; !ok {
		t.Error("the collection must be scheduled for saving")
	}

	form := map[string]any{"collection_id": id, "path": []int{0, 0}, "form_data": []map[string]any{
		{"key": "f", "type": "file", "file_path": "/tmp/placeholder.bin"}, {"key": "t", "value": "v"},
	}}
	req = obj(obj(mustTool(t, ui, "update_request", form))["request"])
	if req["body_type"] != "form-data" || len(arr(req["form_data"])) != 2 || obj(arr(req["form_data"])[0])["type"] != "file" {
		t.Errorf("form = %v", req)
	}
	ue := map[string]any{"collection_id": id, "path": []int{0, 0}, "urlencoded": []map[string]any{{"key": "a", "value": "b"}}}
	if obj(obj(mustTool(t, ui, "update_request", ue))["request"])["body_type"] != "x-www-form-urlencoded" {
		t.Error("urlencoded sets the body type")
	}
	bin := map[string]any{"collection_id": id, "path": []int{0, 0}, "binary_path": "/tmp/placeholder.bin"}
	if obj(obj(mustTool(t, ui, "update_request", bin))["request"])["body_type"] != "binary" {
		t.Error("binary_path sets the body type")
	}
	gql := map[string]any{"collection_id": id, "path": []int{0, 0}, "graphql": map[string]any{"query": "{ a }", "variables": "{}"}}
	req = obj(obj(mustTool(t, ui, "update_request", gql))["request"])
	if req["method"] != model.MethodGraphQL || obj(req["graphql"])["query"] != "{ a }" {
		t.Errorf("graphql = %v", req)
	}
	basic := map[string]any{"collection_id": id, "path": []int{0, 0}, "auth": map[string]any{"type": "basic", "username": "u", "password": "p"}, "body_type": "none"}
	req = obj(obj(mustTool(t, ui, "update_request", basic))["request"])
	if obj(req["auth"])["username"] != "u" || req["body_type"] != "none" {
		t.Errorf("basic = %v", req)
	}
	inherit := map[string]any{"collection_id": id, "path": []int{0, 0}, "auth": map[string]any{"type": "inherit"}}
	if obj(obj(obj(mustTool(t, ui, "update_request", inherit))["request"])["auth"])["type"] != "inherit" {
		t.Error("inherit clears auth")
	}
	noauth := map[string]any{"collection_id": id, "path": []int{0, 0}, "auth": map[string]any{"type": "none"}}
	if obj(obj(obj(mustTool(t, ui, "update_request", noauth))["request"])["auth"])["type"] != model.AuthNone {
		t.Error("none maps to noauth")
	}

	for _, bad := range []map[string]any{
		{"method": "G E T"},
		{"method": ""},
		{"body_type": "weird"},
		{"auth": map[string]any{"type": "digest"}},
		{"form_data": []map[string]any{{"key": "k", "type": "blob"}}},
	} {
		bad["collection_id"] = id
		bad["path"] = []int{0, 0}
		toolErr(t, ui, "update_request", bad)
	}
	toolErr(t, ui, "update_request", map[string]any{"collection_id": id, "path": []int{0}, "url": "x"})
}

func TestMCPUpdateRequestRefreshesCleanTabs(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	opened := obj(mustTool(t, ui, "open_request", map[string]any{"collection_id": id, "path": []int{0, 0}}))
	if opened["index"].(float64) != 0 || ui.SidebarSection != "requests" {
		t.Fatalf("open = %v", opened)
	}
	old := ui.Tabs[0]
	mustTool(t, ui, "update_request", map[string]any{"collection_id": id, "path": []int{0, 0}, "url": "{{base}}/v2"})
	if ui.Tabs[0] != old || old.URLInput.Text() != "{{base}}/v2" || old.IsDirty {
		t.Error("a clean tab is refreshed in place with the new request")
	}
	ui.Tabs[0].URLInput.SetText("edited")
	ui.Tabs[0].RefreshDirty()
	kept := ui.Tabs[0]
	mustTool(t, ui, "update_request", map[string]any{"collection_id": id, "path": []int{0, 0}, "url": "{{base}}/v3"})
	if ui.Tabs[0] != kept || kept.URLInput.Text() != "edited" || !kept.IsDirty {
		t.Error("a tab with unsaved edits must be left alone")
	}
}

func TestMCPUpdateRequestKeepsARunningTab(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	mustTool(t, ui, "update_request", map[string]any{"collection_id": id, "path": []int{0, 0}, "url": srv.URL})
	mustTool(t, ui, "open_request", map[string]any{"collection_id": id, "path": []int{0, 0}})
	tab := ui.Tabs[0]
	ui.dispatchSend(tab)
	if !tab.Busy() {
		t.Fatal("the request is running")
	}
	mustTool(t, ui, "update_request", map[string]any{"collection_id": id, "path": []int{0, 0}, "name": "renamed"})
	if ui.Tabs[0] != tab || !tab.Busy() || tab.GetCleanTitle() != "renamed" {
		t.Errorf("renaming a saved request must not cancel the request running in its tab: same=%v busy=%v title=%q", ui.Tabs[0] == tab, tab.Busy(), tab.GetCleanTitle())
	}
	tab.CancelRequest()
}

func TestMCPCreateRequestFullAndOpen(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	out := obj(mustTool(t, ui, "create_request", map[string]any{
		"collection_id": id, "name": "Post", "index": 0, "open": true,
		"method": "PUT", "url": "http://example.invalid", "body_type": "raw", "body": "{}",
		"headers": []map[string]any{{"key": "A", "value": "b"}},
	}))
	if out["tab_index"] == nil || arr(out["path"])[0].(float64) != 0 {
		t.Errorf("create = %v", out)
	}
	if len(ui.Tabs) != 1 || ui.Tabs[0].Method != "PUT" {
		t.Error("open must create a tab")
	}
	toolErr(t, ui, "create_request", map[string]any{"collection_id": id, "path": []int{0}, "name": "x"})
	toolErr(t, ui, "create_request", map[string]any{"collection_id": id, "name": "x", "body_type": "nope"})
	toolErr(t, ui, "create_folder", map[string]any{"collection_id": id, "path": []int{0}, "name": "x"})
	toolErr(t, ui, "create_folder", map[string]any{"collection_id": "missing", "name": "x"})
	toolErr(t, ui, "create_request", map[string]any{"collection_id": "missing", "name": "x"})
}

func TestMCPRenameDuplicateMoveDelete(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	mustTool(t, ui, "rename_node", map[string]any{"collection_id": id, "path": []int{0}, "name": "People"})
	if ui.Collections[0].Data.Root.Children[0].Name != "People" {
		t.Error("rename")
	}
	toolErr(t, ui, "rename_node", map[string]any{"collection_id": id, "path": []int{0}, "name": " "})
	toolErr(t, ui, "rename_node", map[string]any{"collection_id": "missing", "name": "x"})

	dup := obj(mustTool(t, ui, "duplicate_node", map[string]any{"collection_id": id, "path": []int{0, 0}}))
	if arr(dup["path"])[1].(float64) != 1 {
		t.Errorf("dup = %v", dup)
	}
	colDup := obj(mustTool(t, ui, "duplicate_node", map[string]any{"collection_id": id}))
	if colDup["kind"] != "collection" || len(ui.Collections) != 2 {
		t.Errorf("collection dup = %v", colDup)
	}
	toolErr(t, ui, "duplicate_node", map[string]any{"collection_id": "missing"})

	moved := obj(mustTool(t, ui, "move_node", map[string]any{"collection_id": id, "path": []int{0, 1}, "target_path": []int{}, "index": 0}))
	if arr(moved["path"])[0].(float64) != 0 || len(arr(moved["path"])) != 1 {
		t.Errorf("move to root = %v", moved)
	}
	other := colDup["collection_id"].(string)
	cross := obj(mustTool(t, ui, "move_node", map[string]any{"collection_id": id, "path": []int{0}, "target_collection_id": other}))
	if cross["collection_id"] != other {
		t.Errorf("cross move = %v", cross)
	}
	mustTool(t, ui, "create_folder", map[string]any{"collection_id": other, "name": "nest", "path": []int{}})
	otherRoot, _ := ui.resolveNode(mcpNodeRef{CollectionID: other})
	nest := len(otherRoot.Children) - 1
	for _, name := range []string{"n1", "n2", "n3"} {
		mustTool(t, ui, "create_request", map[string]any{"collection_id": other, "path": []int{nest}, "name": name})
	}
	inside := obj(mustTool(t, ui, "move_node", map[string]any{"collection_id": other, "path": []int{nest, 2}, "index": 0}))
	if p := arr(inside["path"]); len(p) != 2 || p[0].(float64) != float64(nest) || p[1].(float64) != 0 {
		t.Errorf("index without target_* reorders inside the current folder: %v", inside)
	}
	mustTool(t, ui, "delete_node", map[string]any{"collection_id": other, "path": []int{nest}})
	toolErr(t, ui, "move_node", map[string]any{"collection_id": id, "path": []int{0}, "target_path": []int{0, 0}})
	toolErr(t, ui, "move_node", map[string]any{"collection_id": id})
	toolErr(t, ui, "move_node", map[string]any{"collection_id": id, "path": []int{0}, "target_collection_id": "missing"})
	toolErr(t, ui, "move_node", map[string]any{"collection_id": "missing"})

	order := arr(mustTool(t, ui, "move_collection", map[string]any{"collection_id": other, "index": 0}))
	if obj(order[0])["collection_id"] != other {
		t.Errorf("order = %v", order)
	}
	toolErr(t, ui, "move_collection", map[string]any{"collection_id": "missing", "index": 0})
	order = arr(mustTool(t, ui, "reorder_collections", map[string]any{"ids": []string{id, other}}))
	if obj(order[0])["collection_id"] != id {
		t.Errorf("reorder = %v", order)
	}

	tabs := len(ui.Tabs)
	del := obj(mustTool(t, ui, "delete_node", map[string]any{"collection_id": other, "path": []int{0, 0}}))
	if len(ui.Tabs) != tabs {
		t.Error("deleting must not close unrelated tabs")
	}
	if del["deleted"] == "" || del["kind"] != "request" || len(arr(del["path"])) != 2 || del["collection_id"] != nil {
		t.Errorf("delete request = %v", del)
	}
	if msg := toolErr(t, ui, "delete_node", map[string]any{"collection_id": other, "node_path": []int{0}}); !strings.Contains(msg, "path: []") || len(ui.Collections) != 2 {
		t.Errorf("a whole collection is deleted only with an explicit path: %s", msg)
	}
	del = obj(mustTool(t, ui, "delete_node", map[string]any{"collection_id": other, "path": []int{}}))
	if len(ui.Collections) != 1 {
		t.Error("collection delete")
	}
	if del["kind"] != "collection" || del["collection_id"] != other || del["deleted"] == other {
		t.Errorf("delete collection = %v", del)
	}
	toolErr(t, ui, "delete_node", map[string]any{"collection_id": other})
	if _, err := ui.resolveNode(mcpNodeRef{CollectionID: id, Path: []int{9}}); err == nil {
		t.Error("out of range path")
	}
	if nodeKind(&collections.CollectionNode{IsSeparator: true}) != "separator" {
		t.Error("separator kind")
	}
}

func TestMCPSeparatorsExpandExportImport(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	sep := obj(mustTool(t, ui, "add_collection_separator", map[string]any{"after_collection_id": id}))
	sepID := sep["collection_id"].(string)
	if !ui.Collections[1].Data.IsSeparator() {
		t.Fatal("separator after the collection")
	}
	mustTool(t, ui, "add_collection_separator", map[string]any{})
	toolErr(t, ui, "add_collection_separator", map[string]any{"after_collection_id": "missing"})
	toolErr(t, ui, "export_collection", map[string]any{"collection_id": sepID})
	del := obj(mustTool(t, ui, "delete_node", map[string]any{"collection_id": sepID}))
	if del["deleted"] != sepID || del["kind"] != "separator" || del["collection_id"] != sepID {
		t.Errorf("delete separator = %v", del)
	}

	mustTool(t, ui, "set_expanded", map[string]any{"collection_id": id, "path": []int{0}, "expanded": false})
	if ui.Collections[0].Data.Root.Children[0].Expanded {
		t.Error("collapse folder")
	}
	toolErr(t, ui, "set_expanded", map[string]any{"collection_id": id, "path": []int{0, 0}, "expanded": true})
	toolErr(t, ui, "set_expanded", map[string]any{"collection_id": "missing", "expanded": true})
	mustTool(t, ui, "set_all_expanded", map[string]any{"expanded": true})
	if !ui.Collections[0].Data.Root.Children[0].Expanded {
		t.Error("expand all")
	}

	exported := mustTool(t, ui, "export_collection", map[string]any{"collection_id": id}).(map[string]any)
	if obj(exported["info"])["name"] != "Demo" {
		t.Errorf("export = %v", exported)
	}
	toolErr(t, ui, "export_collection", map[string]any{"collection_id": "missing"})
	data, _ := json.Marshal(exported)
	imp := obj(mustTool(t, ui, "import_collection", map[string]any{"json": string(data)}))
	if imp["requests"].(float64) != 1 {
		t.Errorf("import = %v", imp)
	}
	if !strings.Contains(toolErr(t, ui, "import_collection", map[string]any{"json": "nope"}), "not a valid") {
		t.Error("bad import")
	}
}

func TestMCPAmbiguousCollectionName(t *testing.T) {
	ui := mcpTestUI(t)
	mustTool(t, ui, "create_collection", map[string]any{"name": "Same"})
	mustTool(t, ui, "create_collection", map[string]any{"name": "Same"})
	if !strings.Contains(toolErr(t, ui, "get_node", map[string]any{"collection_id": "Same"}), "use the id") {
		t.Error("ambiguous names must ask for the id")
	}
}

func TestMCPRequestHelpers(t *testing.T) {
	if got := withURLParams("http://h/p?x=1#frag", []mcpKV{{Key: "a", Value: "b"}}); got != "http://h/p?a=b#frag" {
		t.Errorf("params = %q", got)
	}
	if got := withURLParams("http://h/p?x=1", nil); got != "http://h/p" {
		t.Errorf("no params = %q", got)
	}
	if len(urlParams("http://h/p?a&&b=2")) != 2 {
		t.Error("params parse")
	}
	req := &model.ParsedRequest{Headers: map[string]string{"B": "2", "A": "1"}}
	rows := headerRowsAll(req)
	if len(rows) != 2 || rows[0].Key != "A" {
		t.Errorf("fallback headers = %v", rows)
	}
	req.RawHeaders = json.RawMessage(`[{"key":"K","value":"V","description":"d"}]`)
	if rows := headerRowsAll(req); len(rows) != 1 || rows[0].Description != "d" {
		t.Errorf("raw headers = %v", rows)
	}
	if bt, err := parseBodyType("JSON"); err != nil || bt != model.BodyRaw {
		t.Error("json is raw")
	}
	if intOr(nil, 3) != 3 {
		t.Error("intOr")
	}
}

func TestMCPRowDescriptionsAndCookiesSurviveSaving(t *testing.T) {
	ui := mcpTestUI(t)
	id := seedMCPCollection(t, ui)
	req := obj(obj(mustTool(t, ui, "update_request", map[string]any{
		"collection_id": id, "path": []int{0, 0},
		"urlencoded": []map[string]any{{"key": "a", "value": "1", "description": "note \"a\""}},
		"cookies":    []map[string]any{{"key": "sid", "value": "x"}},
	}))["request"])
	if obj(arr(req["urlencoded"])[0])["description"] != "note \"a\"" {
		t.Errorf("description reads back as given: %v", req["urlencoded"])
	}
	if c := arr(req["cookies"]); len(c) != 1 || obj(c[0])["key"] != "sid" {
		t.Errorf("cookies = %v", c)
	}
	msg := toolErr(t, ui, "update_request", map[string]any{
		"collection_id": id, "path": []int{0, 0}, "url": "https://example.invalid/not-applied",
		"cookies": []map[string]any{{"key": "sid", "value": "x"}, {"key": "off", "value": "y", "disabled": true}},
	})
	node, _ := ui.resolveNode(mcpNodeRef{CollectionID: id, Path: []int{0, 0}})
	if !strings.Contains(msg, "cannot be disabled") || len(node.Request.Cookies) != 1 || strings.Contains(node.Request.URL, "not-applied") {
		t.Errorf("a disabled cookie is refused and nothing is changed: %s", msg)
	}
	export := func() string {
		data, _ := json.Marshal(mustTool(t, ui, "export_collection", map[string]any{"collection_id": id}))
		return string(data)
	}
	exported := export()
	if !strings.Contains(strings.ReplaceAll(exported, " ", ""), `"description":"note\"a\""`) {
		t.Errorf("the description is written to the collection file: %s", exported)
	}
	mustTool(t, ui, "update_request", map[string]any{
		"collection_id": id, "path": []int{0, 0},
		"form_data": []map[string]any{{"key": "f", "value": "v", "description": "part"}},
	})
	exported = export()
	if !strings.Contains(strings.ReplaceAll(exported, " ", ""), `"description":"part"`) {
		t.Errorf("form part description is written: %s", exported)
	}
	if descFromModel(`{"content":"x"}`) != `{"content":"x"}` || descFromModel("") != "" || descToModel("") != "" {
		t.Error("non-string descriptions pass through")
	}
}
