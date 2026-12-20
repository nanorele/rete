package ui

import (
	"os"
	"path/filepath"
	"testing"

	"rete/internal/browser/profile"
	explorerui "rete/internal/ui/explorer"
	"rete/pkg/har"
)

func mcpBrowserUI(t *testing.T) *AppUI {
	t.Helper()
	ui := mcpTabsUI(t, "first")
	t.Cleanup(func() { ui.Web.Close() })
	return ui
}

func TestMCPBrowserTabs(t *testing.T) {
	ui := mcpBrowserUI(t)
	st := obj(mustTool(t, ui, "browser_status", nil))
	profs := arr(st["profiles"])
	if len(profs) != 1 || len(arr(st["tabs"])) != 0 || st["section_shown"] != false {
		t.Fatalf("status = %v", st)
	}
	name := obj(profs[0])["name"].(string)

	toolErr(t, ui, "browser_open", map[string]any{"profile": "missing"})
	st = obj(mustTool(t, ui, "browser_open", map[string]any{"url": "example.invalid/page", "profile": name, "show": false}))
	tabs := arr(st["tabs"])
	if st["tab"].(float64) != 0 || len(tabs) != 1 || obj(tabs[0])["url"] != "https://example.invalid/page" || ui.SidebarSection == explorerui.ID {
		t.Fatalf("open = %v", st)
	}
	st = obj(mustTool(t, ui, "browser_open", map[string]any{}))
	if st["tab"].(float64) != 1 || ui.SidebarSection != explorerui.ID || st["section_shown"] != true {
		t.Errorf("blank tab shows the section: %v", st)
	}
	toolErr(t, ui, "browser_navigate", map[string]any{"index": 7, "url": "x"})
	toolErr(t, ui, "browser_tab_action", map[string]any{"index": 0, "action": "back"})
	toolErr(t, ui, "browser_tab_action", map[string]any{"index": 0, "action": "fly"})
	st = obj(mustTool(t, ui, "browser_tab_action", map[string]any{"index": 0, "action": "activate"}))
	if st["active_tab"].(float64) != 0 {
		t.Errorf("activate = %v", st)
	}
	st = obj(mustTool(t, ui, "browser_tab_action", map[string]any{"index": 1, "action": "close"}))
	if len(arr(st["tabs"])) != 1 {
		t.Errorf("close = %v", st)
	}
}

func TestMCPBrowserRequests(t *testing.T) {
	ui := mcpBrowserUI(t)
	toolErr(t, ui, "browser_list_requests", map[string]any{"profile": "missing"})
	id := obj(arr(obj(mustTool(t, ui, "browser_status", nil))["profiles"])[0])["id"].(string)
	writeBrowserJournal(t, id)
	if first := obj(mustTool(t, ui, "browser_list_requests", nil)); first["total"].(float64) != 2 {
		t.Fatalf("the first journal read must already see the saved requests: %v", first)
	}
	st := obj(mustTool(t, ui, "browser_set_recording", map[string]any{"on": true, "show": true}))
	if obj(arr(st["profiles"])[0])["recording"] != true || st["network_panel_open"] != true {
		t.Fatalf("recording = %v", st)
	}

	list := obj(mustTool(t, ui, "browser_list_requests", map[string]any{"filter": "post"}))
	if list["total"].(float64) != 1 || obj(arr(list["entries"])[0])["index"].(float64) != 1 {
		t.Fatalf("list = %v", list)
	}
	e := obj(mustTool(t, ui, "browser_get_request", map[string]any{"index": 1, "profile": id}))
	if obj(e["request"])["body"] != `{"a":1}` || obj(e["response"])["status"].(float64) != 201 {
		t.Errorf("get = %v", e)
	}
	toolErr(t, ui, "browser_get_request", map[string]any{"index": 5})
	toolErr(t, ui, "browser_open_request", map[string]any{"index": -1})
	tab := obj(mustTool(t, ui, "browser_open_request", map[string]any{"index": 1}))
	if tab["method"] != "POST" || tab["url"] != "https://example.invalid/b" {
		t.Errorf("open request = %v", tab)
	}
	if ui.Tabs[ui.ActiveIdx].URLSubmitted {
		t.Error("browser_open_request only opens the tab, it must not resend the recorded request")
	}

	path := filepath.Join(t.TempDir(), "rec.har")
	out := obj(mustTool(t, ui, "browser_export_har", map[string]any{"path": path, "entries": []int{1}}))
	if out["entries"].(float64) != 1 {
		t.Errorf("export = %v", out)
	}
	info := obj(mustTool(t, ui, "har_load", map[string]any{"path": path, "show": false}))
	if obj(info["summary"])["entries"].(float64) != 1 {
		t.Errorf("exported HAR reloads: %v", info)
	}
	st = obj(mustTool(t, ui, "browser_clear_requests", nil))
	if obj(arr(st["profiles"])[0])["recorded_requests"].(float64) != 0 {
		t.Errorf("clear = %v", st)
	}
	mustTool(t, ui, "browser_set_recording", map[string]any{"on": false})
}

func writeBrowserJournal(t *testing.T, id string) {
	t.Helper()
	var buf []byte
	for _, e := range []har.Entry{
		{Request: har.Request{Method: "GET", URL: "https://example.invalid/a"}, Response: har.Response{Status: 200}},
		{
			Request:  har.Request{Method: "POST", URL: "https://example.invalid/b", PostData: har.PostData{MimeType: "application/json", Text: `{"a":1}`}},
			Response: har.Response{Status: 201},
		},
	} {
		line, err := har.MarshalEntry(&e)
		if err != nil {
			t.Fatal(err)
		}
		buf = append(append(buf, line...), '\n')
	}
	path := profile.JournalPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
}
