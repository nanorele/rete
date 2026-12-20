package ui

import (
	"strings"
	"testing"
	"time"

	"rete/internal/ui/workspace"
)

func mcpTabsUI(t *testing.T, titles ...string) *AppUI {
	t.Helper()
	ui := mcpTestUI(t)
	for _, title := range titles {
		ui.Tabs = append(ui.Tabs, workspace.NewRequestTab(title))
	}
	if len(ui.Tabs) > 0 {
		ui.ActiveIdx = 0
	}
	t.Cleanup(func() {
		for _, tab := range ui.Tabs {
			tab.CancelRequest()
			tab.MarkClosed()
		}
	})
	return ui
}

func mcpTabTitles(ui *AppUI) string {
	var out []string
	for _, t := range ui.Tabs {
		out = append(out, t.GetCleanTitle())
	}
	return strings.Join(out, ",")
}

func TestMCPNewAndUpdateTab(t *testing.T) {
	ui := mcpTabsUI(t, "first")
	info := mustTool(t, ui, "new_tab", map[string]any{
		"title": "draft", "method": "POST", "url": "https://example.invalid/items",
		"headers": []map[string]any{{"key": "X-Placeholder", "value": "1"}}, "body_type": "raw", "body": `{"a":1}`,
	}).(map[string]any)
	if info["index"].(float64) != 1 || info["title"] != "draft" || info["unsaved"] != true || info["active"] != true {
		t.Fatalf("new_tab = %v", info)
	}
	req := info["request"].(map[string]any)
	if req["method"] != "POST" || req["body"] != `{"a":1}` || !strings.Contains(toJSON(req["headers"]), "X-Placeholder") {
		t.Errorf("request = %v", req)
	}
	mustTool(t, ui, "new_tab", map[string]any{"activate": false})
	if ui.ActiveIdx != 1 || mcpTabTitles(ui) != "first,draft,New request" {
		t.Fatalf("activate=false keeps the active tab: active=%d tabs=%s", ui.ActiveIdx, mcpTabTitles(ui))
	}

	info = mustTool(t, ui, "update_tab", map[string]any{"index": 1, "url": "https://example.invalid/other", "title": "renamed"}).(map[string]any)
	if info["url"] != "https://example.invalid/other" || info["title"] != "renamed" || info["request"].(map[string]any)["body"] != `{"a":1}` {
		t.Errorf("update_tab = %v", info)
	}
	if _, isErr := callTool(t, ui, "update_tab", map[string]any{"index": 1, "title": " "}); !isErr {
		t.Error("an empty title is rejected")
	}
	if _, isErr := callTool(t, ui, "update_tab", map[string]any{"index": 1, "method": "BAD METHOD"}); !isErr {
		t.Error("an invalid method is rejected")
	}
	if _, isErr := callTool(t, ui, "update_tab", map[string]any{"index": 9}); !isErr {
		t.Error("a bad index is rejected")
	}
	if _, isErr := callTool(t, ui, "new_tab", map[string]any{"body_type": "bogus"}); !isErr {
		t.Error("new_tab validates fields")
	}
}

func toJSON(v any) string {
	var b strings.Builder
	for _, m := range v.([]any) {
		for k, x := range m.(map[string]any) {
			b.WriteString(k + "=" + toString(x) + ";")
		}
	}
	return b.String()
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func TestMCPLinkedTabEditSaveAs(t *testing.T) {
	ui := mcpTabsUI(t, "scratch")
	col := mustTool(t, ui, "create_collection", map[string]any{"name": "placeholder-col"}).(map[string]any)
	colID := col["collection_id"].(string)
	mustTool(t, ui, "update_tab", map[string]any{"index": 0, "url": "https://example.invalid/saved"})
	out := mustTool(t, ui, "save_tab_as", map[string]any{"index": 0, "collection_id": colID, "name": "saved-req"}).(map[string]any)
	if out["linked"] != true || out["unsaved"] != false || out["title"] != "saved-req" || out["saved"].(map[string]any)["name"] != "saved-req" {
		t.Fatalf("save_tab_as = %v", out)
	}
	tab := ui.Tabs[0]
	if tab.LinkedNode == nil || tab.LinkedNode.Request.URL != "https://example.invalid/saved" {
		t.Fatal("the tab is linked to the new request")
	}
	info := mustTool(t, ui, "update_tab", map[string]any{"index": 0, "url": "https://example.invalid/edited"}).(map[string]any)
	if info["dirty"] != true || info["unsaved"] != true || tab.LinkedNode.Request.URL != "https://example.invalid/saved" {
		t.Errorf("editing a linked tab leaves unsaved edits: %v", info)
	}
	if _, isErr := callTool(t, ui, "update_tab", map[string]any{"index": 0, "title": "x"}); !isErr {
		t.Error("linked tabs are renamed through rename_node")
	}
	mustTool(t, ui, "save_tab", map[string]any{"index": 0})
	if tab.LinkedNode.Request.URL != "https://example.invalid/edited" {
		t.Error("save_tab stores the edit")
	}
	if _, isErr := callTool(t, ui, "save_tab_as", map[string]any{"index": 0, "collection_id": "nope"}); !isErr {
		t.Error("unknown collection")
	}
	if _, isErr := callTool(t, ui, "save_tab_as", map[string]any{"index": 5, "collection_id": colID}); !isErr {
		t.Error("bad tab index")
	}
}

func TestMCPDuplicateMoveCancel(t *testing.T) {
	ui := mcpTabsUI(t, "a", "b", "c")
	mustTool(t, ui, "update_tab", map[string]any{"index": 0, "url": "https://example.invalid/a"})
	info := mustTool(t, ui, "duplicate_tab", map[string]any{"index": 0}).(map[string]any)
	if mcpTabTitles(ui) != "a,a copy,b,c" || info["url"] != "https://example.invalid/a" || ui.ActiveIdx != 1 {
		t.Fatalf("duplicate: %s active=%d", mcpTabTitles(ui), ui.ActiveIdx)
	}
	mustTool(t, ui, "move_tab", map[string]any{"from": 3, "to": 0})
	if mcpTabTitles(ui) != "c,a,a copy,b" || ui.ActiveIdx != 2 {
		t.Errorf("move: %s active=%d", mcpTabTitles(ui), ui.ActiveIdx)
	}
	mustTool(t, ui, "move_tab", map[string]any{"from": 1, "to": 1})
	if _, isErr := callTool(t, ui, "move_tab", map[string]any{"from": 0, "to": 9}); !isErr {
		t.Error("out of range move")
	}
	out := mustTool(t, ui, "cancel_request", map[string]any{"index": 0}).(map[string]any)
	if out["cancelled"] != false {
		t.Error("an idle tab reports nothing cancelled")
	}
	if _, isErr := callTool(t, ui, "duplicate_tab", map[string]any{"index": 9}); !isErr {
		t.Error("bad duplicate index")
	}
}

func TestMCPCloseTabs(t *testing.T) {
	ui := mcpTabsUI(t, "a", "b", "c", "d")
	ui.Tabs[2].URLInput.SetText("https://example.invalid/draft")
	out := mustTool(t, ui, "close_tabs", map[string]any{"indices": []int{1, 2, 1}}).(map[string]any)
	if mcpTabTitles(ui) != "a,c,d" || len(out["kept_unsaved"].([]any)) != 1 {
		t.Fatalf("indices: %s %v", mcpTabTitles(ui), out)
	}
	mustTool(t, ui, "close_tabs", map[string]any{"others_than": 2})
	if mcpTabTitles(ui) != "c,d" {
		t.Errorf("others_than: %s", mcpTabTitles(ui))
	}
	mustTool(t, ui, "close_tabs", map[string]any{"all": true, "discard": true})
	if len(ui.Tabs) != 1 || ui.Tabs[0].GetCleanTitle() != "New request" || ui.ActiveIdx != 0 {
		t.Errorf("all: %s active=%d", mcpTabTitles(ui), ui.ActiveIdx)
	}
	if _, isErr := callTool(t, ui, "close_tabs", map[string]any{}); !isErr {
		t.Error("nothing selected")
	}
	if _, isErr := callTool(t, ui, "close_tabs", map[string]any{"indices": []int{7}}); !isErr {
		t.Error("bad index")
	}
	if _, isErr := callTool(t, ui, "close_tabs", map[string]any{"others_than": 7}); !isErr {
		t.Error("bad others_than")
	}
}

func TestMCPCloseInactiveTabsAndListing(t *testing.T) {
	ui := mcpTabsUI(t, "active", "old", "old-draft", "recent")
	old := time.Now().Add(-20 * 24 * time.Hour)
	ui.Tabs[1].LastActive = old
	ui.Tabs[2].LastActive = old
	ui.Tabs[2].URLInput.SetText("https://example.invalid/draft")
	list := mustTool(t, ui, "list_tabs", nil).([]any)
	first := list[1].(map[string]any)
	if first["last_active"] == nil || first["auto_close_at"] == nil || list[0].(map[string]any)["auto_close_at"] != nil || list[2].(map[string]any)["auto_close_at"] != nil {
		t.Errorf("list_tabs auto-close info: %v", list)
	}
	out := mustTool(t, ui, "close_inactive_tabs", map[string]any{"dry_run": true}).(map[string]any)
	if len(out["closed"].([]any)) != 1 || len(ui.Tabs) != 4 {
		t.Fatalf("dry run: %v", out)
	}
	out = mustTool(t, ui, "close_inactive_tabs", map[string]any{"include_unsaved": true}).(map[string]any)
	if len(out["closed"].([]any)) != 2 || mcpTabTitles(ui) != "active,recent" {
		t.Errorf("close: %v %s", out, mcpTabTitles(ui))
	}
	ui.Tabs[1].LastActive = time.Now().Add(-2 * time.Hour)
	out = mustTool(t, ui, "close_inactive_tabs", map[string]any{"inactive_days": 0.05}).(map[string]any)
	if mcpTabTitles(ui) != "active" {
		t.Errorf("inactive_days override: %s", mcpTabTitles(ui))
	}
	ui.Settings.TabAutoClose = "off"
	if _, isErr := callTool(t, ui, "close_inactive_tabs", map[string]any{}); !isErr {
		t.Error("auto-close off needs inactive_days")
	}
	if _, isErr := callTool(t, ui, "close_inactive_tabs", map[string]any{"inactive_days": -1}); !isErr {
		t.Error("negative days")
	}
}

func TestMCPTabAutoCloseSettings(t *testing.T) {
	ui := mcpTestUI(t)
	got := mustTool(t, ui, "update_settings", map[string]any{"settings": map[string]any{"tab_auto_close": "1w", "tab_auto_close_unsaved": true}}).(map[string]any)
	if got["tab_auto_close"] != "1w" || got["tab_auto_close_unsaved"] != true || ui.Settings.TabAutoClose != "1w" || !ui.Settings.TabAutoCloseUnsaved {
		t.Fatalf("update = %v", got)
	}
	if txt, isErr := callTool(t, ui, "update_settings", map[string]any{"settings": map[string]any{"tab_auto_close": "5d"}}); !isErr || !strings.Contains(txt, "2w") {
		t.Errorf("invalid period: %s", txt)
	}
	if _, isErr := callTool(t, ui, "update_settings", map[string]any{"settings": map[string]any{"tab_auto_close": 14}}); !isErr {
		t.Error("a number is not a period")
	}
	all := mustTool(t, ui, "get_settings", nil).(map[string]any)["settings"].(map[string]any)
	if all["tab_auto_close"] != "1w" {
		t.Errorf("get_settings = %v", all["tab_auto_close"])
	}
	mustTool(t, ui, "reset_settings", nil)
	if ui.Settings.TabAutoClose != "2w" || ui.Settings.TabAutoCloseUnsaved {
		t.Error("reset restores the defaults")
	}
}

func TestMCPCloseTabKeepsUnsavedContent(t *testing.T) {
	ui := mcpTabsUI(t, "first")
	i := obj(mustTool(t, ui, "new_tab", map[string]any{"url": "https://example.invalid/draft"}))["index"]
	if msg := toolErr(t, ui, "close_tab", map[string]any{"index": i}); !strings.Contains(msg, "discard") || len(ui.Tabs) != 2 {
		t.Errorf("close_tab must keep a never-saved request like close_tabs does: %s", msg)
	}
	mustTool(t, ui, "close_tab", map[string]any{"index": i, "discard": true})
	if len(ui.Tabs) != 1 {
		t.Error("discard closes it")
	}
}
