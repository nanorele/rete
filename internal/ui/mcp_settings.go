package ui

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"

	"rete/internal/model"
	"rete/internal/ui/flow"
	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/pkg/mcp"
)

var mcpSections = []string{"requests", "flows", "mitm", "har", "netlimit", "explorer"}

func settingsKeys() map[string]bool {
	keys := map[string]bool{}
	t := reflect.TypeOf(model.AppSettings{})
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name != "" && name != "-" {
			keys[name] = true
		}
	}
	return keys
}

func mergeSettings(cur model.AppSettings, patch map[string]any) (model.AppSettings, error) {
	keys := settingsKeys()
	var unknown []string
	for k := range patch {
		if !keys[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return cur, errors.New("unknown settings: " + strings.Join(unknown, ", "))
	}
	data, err := json.Marshal(cur)
	if err != nil {
		return cur, err
	}
	m := map[string]any{}
	if err := json.Unmarshal(data, &m); err != nil {
		return cur, err
	}
	for k, v := range patch {
		m[k] = v
	}
	data, err = json.Marshal(m)
	if err != nil {
		return cur, err
	}
	var out model.AppSettings
	if err := json.Unmarshal(data, &out); err != nil {
		return cur, errors.New("invalid settings value: " + err.Error())
	}
	return settings.Sanitize(out), nil
}

func checkSettingValues(patch map[string]any) error {
	if v, ok := patch["tab_auto_close"]; ok {
		str, _ := v.(string)
		if !slices.Contains(model.TabAutoCloseValues(), str) {
			return errors.New("tab_auto_close must be one of " + strings.Join(model.TabAutoCloseValues(), ", "))
		}
	}
	return nil
}

func (ui *AppUI) applySettings(s model.AppSettings) {
	ui.Settings = s
	settings.Apply(ui.Theme, ui.Settings)
	if ui.SettingsState != nil {
		cat := ui.SettingsState.Category
		ui.SettingsState = settings.NewEditor(ui.Settings)
		ui.SettingsState.Category = cat
	}
	ui.saveState()
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

func themeIDs(custom []model.CustomTheme) []string {
	var ids []string
	for _, t := range theme.Registry {
		ids = append(ids, t.ID)
	}
	for _, c := range custom {
		ids = append(ids, c.ID)
	}
	return ids
}

func (ui *AppUI) appState() map[string]any {
	cols, colSeps := 0, 0
	for _, c := range ui.Collections {
		switch {
		case c == nil || c.Data == nil:
		case c.Data.IsSeparator():
			colSeps++
		default:
			cols++
		}
	}
	envs, envSeps := 0, 0
	for _, e := range ui.Environments {
		switch {
		case e == nil || e.Data == nil:
		case e.IsSeparator:
			envSeps++
		default:
			envs++
		}
	}
	scens, scenSeps := 0, 0
	for _, inf := range flow.ListScenarios() {
		if inf.Separator {
			scenSeps++
		} else {
			scens++
		}
	}
	out := map[string]any{
		"sidebar_section":        ui.SidebarSection,
		"sidebar_hidden":         ui.hideSidebar(),
		"settings_open":          ui.SettingsOpen,
		"active_env_id":          ui.ActiveEnvID,
		"tabs":                   len(ui.Tabs),
		"active_tab":             ui.ActiveIdx,
		"open_scenario":          flow.OpenScenarioID(),
		"collections":            cols,
		"collection_separators":  colSeps,
		"environments":           envs,
		"environment_separators": envSeps,
		"scenarios":              scens,
		"scenario_separators":    scenSeps,
	}
	if ui.mcpRunning() {
		out["mcp_url"] = ui.mcp.server.URL()
	}
	if ui.HARView.Doc != nil {
		out["har_file"] = ui.HARView.Source
	}
	if ui.MITM.Proxy != nil {
		out["mitm_running"] = ui.MITM.Proxy.Running()
	}
	if ui.Net.Manager() != nil {
		active, paused := ui.Net.Status()
		out["netlimit_active"] = active || paused
	}
	return out
}

func (ui *AppUI) registerMCPSettingsTools(s *mcp.Server) {
	mcpTool(s, "get_settings", "Read all app settings (theme, text sizes, timeouts, proxy, TLS, redirects, default headers, JSON formatting, layout, tab auto-close, ...) and the available theme ids.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				return map[string]any{"settings": ui.Settings, "themes": themeIDs(ui.Settings.CustomThemes)}, nil
			})
		})

	mcpTool(s, "update_settings", "Change app settings. Pass only the keys to change, with the names get_settings returns (e.g. {\"theme\":\"light\",\"request_timeout_sec\":30,\"follow_redirects\":false}). Values are clamped to valid ranges. Tab auto-close: tab_auto_close is one of "+strings.Join(model.TabAutoCloseValues(), ", ")+" (default "+model.TabAutoCloseDefault+"), tab_auto_close_unsaved (default false) lets it close tabs with unsaved edits.",
		mcp.ObjectSchema(map[string]any{
			"settings": map[string]any{"type": "object", "description": "Settings keys to change"},
		}, "settings"), false, false,
		func(ctx context.Context, a struct {
			Settings map[string]any `json:"settings"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if len(a.Settings) == 0 {
					return nil, errors.New("no settings given")
				}
				if err := checkSettingValues(a.Settings); err != nil {
					return nil, err
				}
				next, err := mergeSettings(ui.Settings, a.Settings)
				if err != nil {
					return nil, err
				}
				if p := strings.TrimSpace(next.Proxy); p != "" {
					if _, err := settings.ParseProxy(p); err != nil {
						return nil, errors.New("invalid proxy: " + err.Error())
					}
				}
				ui.applySettings(next)
				return ui.Settings, nil
			})
		})

	mcpTool(s, "reset_settings", "Restore every setting to its default value.",
		mcp.ObjectSchema(nil), false, true,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				ui.applySettings(settings.Sanitize(model.DefaultSettings()))
				return ui.Settings, nil
			})
		})

	mcpTool(s, "get_app_state", "What the app currently shows: sidebar section, tabs, active environment, open scenario, and counts of collections, environments and scenarios (the Scripts list), each with its separators counted apart.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) { return ui.appState(), nil })
		})

	mcpTool(s, "set_sidebar_section", "Switch the left sidebar section.",
		mcp.ObjectSchema(map[string]any{"section": pEnum("", mcpSections...)}, "section"), false, false,
		func(ctx context.Context, a struct {
			Section string `json:"section"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if !restorableSection(a.Section) {
					return nil, errors.New("section must be one of " + strings.Join(mcpSections, ", "))
				}
				if ui.SettingsOpen {
					ui.toggleSettings()
				}
				ui.SetSidebarSection(a.Section)
				ui.saveState()
				ui.Window.Invalidate()
				return ui.appState(), nil
			})
		})

	mcpTool(s, "set_settings_open", "Open or close the settings page.",
		mcp.ObjectSchema(map[string]any{"open": pBool("")}, "open"), false, false,
		func(ctx context.Context, a struct {
			Open bool `json:"open"`
		}) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if ui.SettingsOpen != a.Open {
					ui.toggleSettings()
				}
				ui.Window.Invalidate()
				return ui.appState(), nil
			})
		})
}
