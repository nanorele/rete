package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/persist"
)

func TestMCPEnvironmentLifecycle(t *testing.T) {
	ui := mcpTestUI(t)
	a := obj(mustTool(t, ui, "create_environment", map[string]any{
		"name": "Dev", "color": "#112233",
		"variables": []map[string]any{{"key": "base", "value": "http://example.invalid"}, {"key": " ", "value": "skip"}},
	}))
	aid := a["id"].(string)
	if a["active"] != true || len(arr(a["variables"])) != 1 || a["color"] != "#112233" {
		t.Fatalf("create = %v", a)
	}
	if _, err := os.Stat(filepath.Join(persist.EnvironmentsDir(), aid+".json")); err != nil {
		t.Error("the environment must be saved")
	}
	b := obj(mustTool(t, ui, "create_environment", map[string]any{"name": "Prod", "activate": true}))
	if ui.ActiveEnvID != b["id"] {
		t.Error("activate")
	}
	toolErr(t, ui, "create_environment", map[string]any{"name": "Bad", "color": "red"})

	list := obj(mustTool(t, ui, "list_environments", map[string]any{}))
	if list["active_id"] != b["id"] || len(arr(list["environments"])) != 2 {
		t.Errorf("list = %v", list)
	}
	got := obj(mustTool(t, ui, "get_environment", map[string]any{"id": "Dev"}))
	if obj(arr(got["variables"])[0])["key"] != "base" {
		t.Errorf("get = %v", got)
	}
	toolErr(t, ui, "get_environment", map[string]any{"id": "missing"})
	toolErr(t, ui, "get_environment", map[string]any{"id": ""})

	ui.EditingEnv = ui.Environments[0]
	ui.Environments[0].InitEditor()
	up := obj(mustTool(t, ui, "update_environment", map[string]any{
		"id": aid, "name": "Development", "color": "",
		"set":   []map[string]any{{"key": "base", "value": "http://example.invalid/v2"}, {"key": "token", "value": "t", "type": "secret"}},
		"unset": []string{"nothing"},
	}))
	vars := arr(up["variables"])
	if up["name"] != "Development" || up["color"] != nil || len(vars) != 2 || obj(vars[0])["value"] != "http://example.invalid/v2" {
		t.Errorf("update = %v", up)
	}
	if ui.Environments[0].NameEditor.Text() != "Development" || len(ui.Environments[0].Rows) != 2 {
		t.Error("the open environment editor must follow")
	}
	up = obj(mustTool(t, ui, "update_environment", map[string]any{"id": aid, "unset": []string{"token"}}))
	if len(arr(up["variables"])) != 1 {
		t.Errorf("unset = %v", up)
	}
	up = obj(mustTool(t, ui, "update_environment", map[string]any{"id": aid, "variables": []map[string]any{{"key": "x", "value": "1", "disabled": true}}}))
	if v := obj(arr(up["variables"])[0]); v["key"] != "x" || v["disabled"] != true {
		t.Errorf("replace = %v", up)
	}
	toolErr(t, ui, "update_environment", map[string]any{"id": aid, "name": " "})
	toolErr(t, ui, "update_environment", map[string]any{"id": aid, "color": "zz"})
	before := obj(mustTool(t, ui, "get_environment", map[string]any{"id": aid}))["name"]
	toolErr(t, ui, "update_environment", map[string]any{"id": aid, "name": "half applied", "color": "zz"})
	if after := obj(mustTool(t, ui, "get_environment", map[string]any{"id": aid}))["name"]; after != before {
		t.Errorf("a rejected update must not rename the environment: %v", after)
	}
	toolErr(t, ui, "update_environment", map[string]any{"id": "missing"})

	mustTool(t, ui, "set_active_environment", map[string]any{"id": aid})
	ui.refreshActiveEnv()
	if ui.ActiveEnvID != aid {
		t.Error("set active")
	}
	mustTool(t, ui, "set_active_environment", map[string]any{"id": ""})
	if ui.ActiveEnvID != "" {
		t.Error("clear active")
	}
	toolErr(t, ui, "set_active_environment", map[string]any{"id": "missing"})

	dup := obj(mustTool(t, ui, "duplicate_environment", map[string]any{"id": aid}))
	if !strings.HasSuffix(dup["name"].(string), "(copy)") || ui.Environments[1].Data.ID != dup["id"] {
		t.Errorf("dup = %v", dup)
	}
	toolErr(t, ui, "duplicate_environment", map[string]any{"id": "missing"})

	sep := obj(mustTool(t, ui, "add_environment_separator", map[string]any{"after_id": aid}))
	sid := sep["id"].(string)
	if !ui.Environments[1].IsSeparator {
		t.Fatal("separator placement")
	}
	toolErr(t, ui, "set_active_environment", map[string]any{"id": sid})
	toolErr(t, ui, "update_environment", map[string]any{"id": sid, "name": "x"})
	toolErr(t, ui, "export_environment", map[string]any{"id": sid})
	toolErr(t, ui, "add_environment_separator", map[string]any{"after_id": "missing"})
	count := len(ui.Environments)
	if toolErr(t, ui, "duplicate_environment", map[string]any{"id": sep["id"]}); len(ui.Environments) != count {
		t.Error("a separator must not be duplicated into an environment")
	}
	mustTool(t, ui, "add_environment_separator", map[string]any{})

	order := arr(mustTool(t, ui, "reorder_environments", map[string]any{"ids": []string{b["id"].(string), aid}}))
	if obj(order[0])["id"] != b["id"] {
		t.Errorf("reorder = %v", order)
	}

	exp := obj(mustTool(t, ui, "export_environment", map[string]any{"id": aid}))
	if exp["name"] != "Development" {
		t.Errorf("export = %v", exp)
	}
	toolErr(t, ui, "export_environment", map[string]any{"id": "missing"})
	data, _ := json.Marshal(exp)
	imp := obj(mustTool(t, ui, "import_environment", map[string]any{"json": string(data)}))
	if imp["name"] != "Development" {
		t.Errorf("import = %v", imp)
	}
	if !strings.Contains(toolErr(t, ui, "import_environment", map[string]any{"json": "{"}), "not a valid") {
		t.Error("bad import")
	}

	mustTool(t, ui, "delete_environment", map[string]any{"id": sid})
	mustTool(t, ui, "delete_environment", map[string]any{"id": dup["id"]})
	toolErr(t, ui, "delete_environment", map[string]any{"id": "missing"})
	if !strings.Contains(toolErr(t, ui, "get_environment", map[string]any{"id": "Development"}), "use the id") {
		t.Error("duplicate names must ask for the id")
	}
}

func TestMCPImportEnvironmentActivatesWhenNoneActive(t *testing.T) {
	ui := mcpTestUI(t)
	data, _ := json.Marshal(model.ExtEnvironment{Name: "Imported", Values: []model.ExtEnvVar{{Key: "k", Value: "v"}}})
	imp := obj(mustTool(t, ui, "import_environment", map[string]any{"json": string(data)}))
	if ui.ActiveEnvID != imp["id"] {
		t.Error("the first environment becomes active")
	}
}

func TestUpsertVars(t *testing.T) {
	vars := upsertVars([]model.EnvVar{{Key: "a", Value: "1"}}, []mcpEnvVar{{Key: "a", Value: "2"}, {Key: "b", Value: "3"}}, []string{" b "})
	if len(vars) != 1 || vars[0].Value != "2" {
		t.Errorf("vars = %v", vars)
	}
	vars = upsertVars([]model.EnvVar{{Key: "tok", Value: "1", Type: "secret"}}, []mcpEnvVar{{Key: "tok", Value: "2"}}, nil)
	if vars[0].Value != "2" || vars[0].Type != "secret" {
		t.Errorf("set keeps the variable type: %+v", vars)
	}
	if c, err := validColor(" "); c != "" || err != nil {
		t.Error("blank colour")
	}
}
