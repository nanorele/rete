package ui

import (
	"strings"
	"testing"

	"rete/internal/ui/workspace"
)

const mcpTableBody = `[
  {"id":1,"name":"alpha","kind":"a","rare":"x","nested":{"items":[1,2]}},
  {"id":2,"name":"beta","kind":"b"},
  {"id":3,"name":"gamma","kind":"a"},
  {"id":4,"name":"delta"}
]`

func mcpTableUI(t *testing.T) (*AppUI, *workspace.RequestTab) {
	t.Helper()
	ui := mcpTestUI(t)
	tab := workspace.NewRequestTab("table")
	tab.PreviewEnabled = true
	tab.RespEditor.SetText(mcpTableBody)
	ui.Tabs = append(ui.Tabs, tab)
	ui.ActiveIdx = 0
	t.Cleanup(func() {
		tab.CancelRequest()
		tab.MarkClosed()
	})
	return ui, tab
}

func visibleColumns(v any) string {
	var out []string
	for _, c := range v.(map[string]any)["columns"].([]any) {
		m := c.(map[string]any)
		if m["visible"].(bool) {
			out = append(out, m["name"].(string))
		}
	}
	return strings.Join(out, ",")
}

func TestMCPTableHideRareColumns(t *testing.T) {
	ui, tab := mcpTableUI(t)
	info := mustTool(t, ui, "get_table", map[string]any{})
	if visibleColumns(info) != "id,name,kind,rare,nested.items" {
		t.Fatalf("columns = %s", visibleColumns(info))
	}
	if tab.TableEnabled {
		t.Fatal("get_table must not switch the view")
	}
	info = mustTool(t, ui, "update_table_columns", map[string]any{"hide_fill_below": 0.5})
	if visibleColumns(info) != "id,name,kind" || !tab.TableEnabled {
		t.Errorf("rare columns hidden and table shown: %s enabled=%v", visibleColumns(info), tab.TableEnabled)
	}
	info = mustTool(t, ui, "update_table_columns", map[string]any{"tab_index": 0, "show": []string{"rare"}, "order": []string{"rare"}})
	if visibleColumns(info) != "rare,id,name,kind" {
		t.Errorf("show+order = %s", visibleColumns(info))
	}
	if txt, isErr := callTool(t, ui, "update_table_columns", map[string]any{"hide": []string{"nope"}}); !isErr || !strings.Contains(txt, "nope") {
		t.Errorf("unknown column: %s", txt)
	}
	mustTool(t, ui, "update_table_columns", map[string]any{"reset": true})
}

func TestMCPTableSortRowsFilterSelect(t *testing.T) {
	ui, _ := mcpTableUI(t)
	info := mustTool(t, ui, "sort_table", map[string]any{"column": "name", "descending": true}).(map[string]any)
	if info["sort_column"] != "name" || info["sort_descending"] != true {
		t.Fatalf("sort = %v", info)
	}
	res := mustTool(t, ui, "get_table_rows", map[string]any{"limit": 2, "columns": []string{"name", "id"}}).(map[string]any)
	rows := res["rows"].([]any)
	if res["total"].(float64) != 4 || len(rows) != 2 || rows[0].(map[string]any)["name"] != "gamma" || rows[0].(map[string]any)["id"].(float64) != 3 {
		t.Fatalf("rows = %v", res)
	}
	info = mustTool(t, ui, "filter_table", map[string]any{"text": "alpha"}).(map[string]any)
	if info["shown_rows"].(float64) != 1 {
		t.Errorf("filter = %v", info)
	}
	mustTool(t, ui, "filter_table", map[string]any{"text": ""})
	info = mustTool(t, ui, "select_table", map[string]any{"from_row": 0, "to_row": 2}).(map[string]any)
	if sel := info["selected_rows"].([]any); sel[0].(float64) != 0 || sel[1].(float64) != 2 {
		t.Errorf("select rows = %v", sel)
	}
	info = mustTool(t, ui, "select_table", map[string]any{"column": "kind"}).(map[string]any)
	if info["selected_column"] != "kind" {
		t.Errorf("select column = %v", info)
	}
	info = mustTool(t, ui, "select_table", map[string]any{}).(map[string]any)
	if _, ok := info["selected_column"]; ok {
		t.Error("clearing the selection")
	}
}

func TestMCPTableOpenUpAndMode(t *testing.T) {
	ui, tab := mcpTableUI(t)
	info := mustTool(t, ui, "open_table_cell", map[string]any{"row": 0, "column": "nested.items"}).(map[string]any)
	if info["depth"].(float64) != 1 || info["shape"] != "values" {
		t.Fatalf("open = %v", info)
	}
	info = mustTool(t, ui, "table_up", map[string]any{}).(map[string]any)
	if info["depth"].(float64) != 0 {
		t.Errorf("up = %v", info)
	}
	mustTool(t, ui, "set_table_mode", map[string]any{"enabled": false})
	if tab.TableEnabled {
		t.Error("set_table_mode off")
	}
	tab.ReqEditor.SetText(`[{"q":1}]`)
	mustTool(t, ui, "set_table_mode", map[string]any{"pane": "request", "enabled": true})
	if !tab.ReqTableEnabled {
		t.Error("request pane mode")
	}
	info = mustTool(t, ui, "get_table", map[string]any{"pane": "request"}).(map[string]any)
	if info["pane"] != "request" || info["rows"].(float64) != 1 {
		t.Errorf("request table = %v", info)
	}
	if txt, isErr := callTool(t, ui, "get_table", map[string]any{"pane": "other"}); !isErr {
		t.Errorf("bad pane accepted: %s", txt)
	}
	if txt, isErr := callTool(t, ui, "get_table", map[string]any{"tab_index": 5}); !isErr || !strings.Contains(txt, "out of range") {
		t.Errorf("bad tab: %s", txt)
	}
	ui.Tabs = nil
	ui.ActiveIdx = -1
	if txt, isErr := callTool(t, ui, "get_table", map[string]any{}); !isErr || !strings.Contains(txt, "no request tab") {
		t.Errorf("no tabs: %s", txt)
	}
}
