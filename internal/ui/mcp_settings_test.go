package ui

import (
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/settings"
)

func TestMCPGetAndUpdateSettings(t *testing.T) {
	ui := mcpTestUI(t)
	got := obj(mustTool(t, ui, "get_settings", map[string]any{}))
	if obj(got["settings"])["theme"] != ui.Settings.Theme || len(arr(got["themes"])) == 0 {
		t.Fatalf("get = %v", got)
	}
	ui.SettingsOpen = true
	ui.SettingsState = settings.NewEditor(ui.Settings)
	ui.SettingsState.Category = 2
	old := ui.SettingsState
	out := obj(mustTool(t, ui, "update_settings", map[string]any{"settings": map[string]any{
		"request_timeout_sec": 30, "follow_redirects": false, "ui_text_size": 99,
		"default_headers": []map[string]any{{"key": "X-Default", "value": "1"}},
	}}))
	if out["request_timeout_sec"].(float64) != 30 || out["follow_redirects"] != false || out["ui_text_size"].(float64) != 28 {
		t.Errorf("update = %v", out)
	}
	if ui.Settings.RequestTimeoutSec != 30 || len(ui.Settings.DefaultHeaders) != 1 {
		t.Error("settings must be applied")
	}
	if ui.SettingsState == old || ui.SettingsState.Category != 2 {
		t.Error("an open settings page must be rebuilt on the same category")
	}
	if !strings.Contains(toolErr(t, ui, "update_settings", map[string]any{"settings": map[string]any{"nope": 1, "also": 2}}), "also, nope") {
		t.Error("unknown keys must be listed")
	}
	toolErr(t, ui, "update_settings", map[string]any{"settings": map[string]any{}})
	toolErr(t, ui, "update_settings", map[string]any{"settings": map[string]any{"ui_text_size": "big"}})
	toolErr(t, ui, "update_settings", map[string]any{"settings": map[string]any{"proxy": "::bad::"}})
	mustTool(t, ui, "update_settings", map[string]any{"settings": map[string]any{"theme": "no-such-theme"}})
	if ui.Settings.Theme != "dark" {
		t.Errorf("invalid theme must be sanitized, got %q", ui.Settings.Theme)
	}
	mustTool(t, ui, "reset_settings", map[string]any{})
	if ui.Settings.RequestTimeoutSec != model.DefaultSettings().RequestTimeoutSec {
		t.Error("reset")
	}
}

func TestMCPAppStateAndSections(t *testing.T) {
	ui := mcpTestUI(t)
	st := obj(mustTool(t, ui, "get_app_state", map[string]any{}))
	if st["sidebar_section"] != ui.SidebarSection || st["mcp_url"] != nil {
		t.Errorf("state = %v", st)
	}
	ui.SettingsOpen = true
	st = obj(mustTool(t, ui, "set_sidebar_section", map[string]any{"section": "flows"}))
	if st["sidebar_section"] != "flows" || ui.SettingsOpen {
		t.Errorf("section = %v", st)
	}
	toolErr(t, ui, "set_sidebar_section", map[string]any{"section": "nowhere"})
	mustTool(t, ui, "set_settings_open", map[string]any{"open": true})
	if !ui.SettingsOpen || ui.SettingsState == nil {
		t.Error("open settings")
	}
	mustTool(t, ui, "set_settings_open", map[string]any{"open": false})
	if ui.SettingsOpen {
		t.Error("close settings")
	}
	ui.mcp.cfg.Port = freePort(t)
	if !ui.startMCP() {
		t.Fatal(ui.mcp.err)
	}
	if obj(mustTool(t, ui, "get_app_state", map[string]any{}))["mcp_url"] == nil {
		t.Error("the endpoint must be reported while running")
	}
}

func TestSettingsKeysCoverOmitempty(t *testing.T) {
	keys := settingsKeys()
	for _, k := range []string{"theme", "custom_themes", "sticky_max_lines", "default_sidebar_width_px"} {
		if !keys[k] {
			t.Errorf("key %s missing", k)
		}
	}
}

func TestMCPAppStateSections(t *testing.T) {
	ui := mcpTestUI(t)
	st := obj(mustTool(t, ui, "get_app_state", nil))
	if _, ok := st["har_file"]; ok {
		t.Errorf("no HAR loaded: %v", st)
	}
	if st["netlimit_active"] != false {
		t.Errorf("netlimit = %v", st["netlimit_active"])
	}
	mustTool(t, ui, "har_load", map[string]any{"content": mcpStubHAR, "name": "stub.har", "show": false})
	ui.MITM.Ensure()
	st = obj(mustTool(t, ui, "get_app_state", nil))
	if st["har_file"] != "stub.har" || st["mitm_running"] != false {
		t.Errorf("state = %v", st)
	}
}

func TestMCPAppStateCountsSeparatorsApart(t *testing.T) {
	ui := flowTestUI(t)
	base := obj(mustTool(t, ui, "get_app_state", nil))
	envs0, cols0 := base["environments"].(float64), base["collections"].(float64)
	scens0, scenSeps0 := base["scenarios"].(float64), base["scenario_separators"].(float64)
	mustTool(t, ui, "create_scenario", map[string]any{"name": "A"})
	mustTool(t, ui, "create_scenario", map[string]any{"name": "B"})
	mustTool(t, ui, "create_scenario", map[string]any{"name": "C"})
	mustTool(t, ui, "add_scenario_separator", map[string]any{})
	mustTool(t, ui, "create_environment", map[string]any{"name": "Dev"})
	mustTool(t, ui, "create_environment", map[string]any{"name": "Prod"})
	mustTool(t, ui, "add_environment_separator", map[string]any{})
	mustTool(t, ui, "add_environment_separator", map[string]any{})
	seedMCPCollection(t, ui)
	mustTool(t, ui, "add_collection_separator", map[string]any{})
	st := obj(mustTool(t, ui, "get_app_state", nil))
	if st["environments"].(float64) != envs0+2 || st["environment_separators"].(float64) != base["environment_separators"].(float64)+2 {
		t.Errorf("environments = %v, separators = %v", st["environments"], st["environment_separators"])
	}
	if st["collections"].(float64) != cols0+1 || st["collection_separators"].(float64) != base["collection_separators"].(float64)+1 {
		t.Errorf("collections = %v, separators = %v", st["collections"], st["collection_separators"])
	}
	if st["scenarios"].(float64) != scens0+3 || st["scenario_separators"].(float64) != scenSeps0+1 {
		t.Errorf("scenarios = %v, separators = %v", st["scenarios"], st["scenario_separators"])
	}
}
