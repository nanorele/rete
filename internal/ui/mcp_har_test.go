package ui

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

const mcpStubHAR = `{"log":{"version":"1.2","creator":{"name":"stub","version":"1"},
"pages":[{"id":"p1","title":"one"}],
"entries":[
{"pageref":"p1","startedDateTime":"2026-01-01T00:00:00Z","time":5,"request":{"method":"GET","url":"https://example.invalid/a","headers":[{"name":"Accept","value":"*/*"}]},"response":{"status":200,"headers":[{"name":"Content-Type","value":"text/plain"}],"content":{"mimeType":"text/plain","text":"placeholder body"}}},
{"pageref":"p1","request":{"method":"POST","url":"https://example.invalid/b","postData":{"mimeType":"application/json","text":"{\"k\":1}"}},"response":{"status":201,"content":{"mimeType":"image/png","encoding":"base64","text":"AAEC"}}},
{"request":{"method":"GET","url":"wss://example.invalid/ws"},"response":{"status":101,"content":{"mimeType":"x-unknown"}},"_webSocketMessages":[{"type":"send","time":1,"opcode":1,"data":"ping"},{"type":"receive","time":2,"opcode":2,"data":"AAE="}]}
]}}`

func mcpHARUI(t *testing.T) *AppUI {
	t.Helper()
	ui := mcpTabsUI(t, "first")
	mustTool(t, ui, "har_load", map[string]any{"content": mcpStubHAR, "name": "stub.har"})
	return ui
}

func TestMCPHARLoad(t *testing.T) {
	ui := mcpTabsUI(t, "first")
	info := obj(mustTool(t, ui, "har_info", nil))
	if info["loaded"] != false {
		t.Fatalf("nothing loaded: %v", info)
	}
	toolErr(t, ui, "har_list_entries", nil)
	toolErr(t, ui, "har_load", map[string]any{})
	toolErr(t, ui, "har_load", map[string]any{"content": "x", "path": "y"})
	toolErr(t, ui, "har_load", map[string]any{"content": "not json"})
	toolErr(t, ui, "har_load", map[string]any{"path": t.TempDir()})
	toolErr(t, ui, "har_load", map[string]any{"path": filepath.Join(t.TempDir(), "missing.har")})

	path := filepath.Join(t.TempDir(), "stub.har")
	if err := os.WriteFile(path, []byte(mcpStubHAR), 0o600); err != nil {
		t.Fatal(err)
	}
	info = obj(mustTool(t, ui, "har_load", map[string]any{"path": `"` + path + `"`}))
	sum := obj(info["summary"])
	if info["source"] != "stub.har" || sum["entries"].(float64) != 3 || ui.SidebarSection != "har" {
		t.Fatalf("har_load = %v section=%s", info, ui.SidebarSection)
	}
	if obj(sum["methods"])["GET"].(float64) != 2 || len(arr(info["pages"])) != 1 || obj(arr(info["pages"])[0])["requests"].(float64) != 2 {
		t.Errorf("summary = %v pages=%v", sum, info["pages"])
	}
	ui.SetSidebarSection("requests")
	mustTool(t, ui, "har_load", map[string]any{"content": mcpStubHAR, "show": false})
	if ui.SidebarSection != "requests" || ui.HARView.Source != "archive.har" {
		t.Errorf("show=false keeps the section: %s source=%s", ui.SidebarSection, ui.HARView.Source)
	}
}

func TestMCPHARListAndGet(t *testing.T) {
	ui := mcpHARUI(t)
	list := obj(mustTool(t, ui, "har_list_entries", map[string]any{"filter": "POST"}))
	if list["total"].(float64) != 1 || obj(arr(list["entries"])[0])["index"].(float64) != 1 {
		t.Fatalf("filter = %v", list)
	}
	list = obj(mustTool(t, ui, "har_list_entries", map[string]any{"page_id": "p1", "offset": 1, "limit": 5}))
	if list["total"].(float64) != 2 || len(arr(list["entries"])) != 1 {
		t.Errorf("page+offset = %v", list)
	}
	ws := obj(arr(obj(mustTool(t, ui, "har_list_entries", nil))["entries"])[2])
	if ws["websocket"] != true {
		t.Errorf("ws row = %v", ws)
	}

	e := obj(mustTool(t, ui, "har_get_entry", map[string]any{"index": 0}))
	if obj(e["response"])["body"] != "placeholder body" || obj(arr(obj(e["request"])["headers"])[0])["name"] != "Accept" {
		t.Errorf("entry 0 = %v", e)
	}
	e = obj(mustTool(t, ui, "har_get_entry", map[string]any{"index": 1, "max_body_bytes": 2}))
	resp := obj(e["response"])
	if resp["body_encoding"] != "base64" || resp["body_truncated"] != true || resp["body_bytes"].(float64) != 3 || obj(e["request"])["body_truncated"] != true {
		t.Errorf("entry 1 = %v", e)
	}
	if b := obj(obj(mustTool(t, ui, "har_get_entry", map[string]any{"index": 1}))["request"])["body"]; b != `{"k":1}` {
		t.Errorf("request body = %v", b)
	}
	e = obj(mustTool(t, ui, "har_get_entry", map[string]any{"index": 2}))
	msgs := arr(e["websocket_messages"])
	if len(msgs) != 2 || obj(msgs[0])["sent"] != true || obj(msgs[1])["data_encoding"] != "base64" {
		t.Errorf("ws messages = %v", msgs)
	}
	toolErr(t, ui, "har_get_entry", map[string]any{"index": 3})

	files := obj(mustTool(t, ui, "har_list_files", nil))
	if files["total"].(float64) < 2 {
		t.Fatalf("files = %v", files)
	}
	f := obj(mustTool(t, ui, "har_get_file", map[string]any{"index": 0}))
	if f["body"] == nil || f["path"] == "" {
		t.Errorf("file = %v", f)
	}
	toolErr(t, ui, "har_get_file", map[string]any{"index": 99})
}

func TestMCPHARSelectOpenExportClear(t *testing.T) {
	ui := mcpHARUI(t)
	info := obj(mustTool(t, ui, "har_select", map[string]any{"page_id": "p1", "entry": 1, "inspect": "response", "view": "requests"}))
	if info["selected_entry"].(float64) != 1 || info["selected_page"] != "p1" || ui.HARView.InspTab != 1 {
		t.Fatalf("select = %v", info)
	}
	mustTool(t, ui, "har_select", map[string]any{"file": 0, "show": false})
	if ui.HARView.ViewName() != "files" {
		t.Errorf("file select switches view: %s", ui.HARView.ViewName())
	}
	for _, bad := range []map[string]any{{"view": "x"}, {"inspect": "x"}, {"entry": 9}, {"file": 99}, {"page_id": "zz"}} {
		toolErr(t, ui, "har_select", bad)
	}

	tab := obj(mustTool(t, ui, "har_open_entry", map[string]any{"index": 1}))
	if tab["method"] != "POST" || tab["url"] != "https://example.invalid/b" || len(ui.Tabs) != 2 || ui.SidebarSection != "requests" {
		t.Fatalf("open entry = %v", tab)
	}
	if ui.Tabs[1].URLSubmitted {
		t.Error("har_open_entry only opens the tab, it must not send the captured request")
	}
	toolErr(t, ui, "har_open_entry", map[string]any{"index": -1})

	dir := t.TempDir()
	toolErr(t, ui, "har_export", map[string]any{})
	toolErr(t, ui, "har_export", map[string]any{"dir": dir, "zip_path": filepath.Join(dir, "x.zip")})
	toolErr(t, ui, "har_export", map[string]any{"har_path": filepath.Join(dir, "bad.har"), "entries": []int{7}})
	out := obj(mustTool(t, ui, "har_export", map[string]any{"har_path": filepath.Join(dir, "sub.har"), "entries": []int{0, 2}}))
	if out["entries"].(float64) != 2 {
		t.Errorf("har export = %v", out)
	}
	mustTool(t, ui, "har_clear", nil)
	mustTool(t, ui, "har_load", map[string]any{"path": filepath.Join(dir, "sub.har")})
	if n := len(ui.HARView.Doc.Entries); n != 2 {
		t.Errorf("re-imported subset has %d entries", n)
	}
	out = obj(mustTool(t, ui, "har_export", map[string]any{"zip_path": filepath.Join(dir, "files.zip")}))
	zr, err := zip.OpenReader(filepath.Join(dir, "files.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != int(out["files"].(float64)) || len(zr.File) == 0 {
		t.Errorf("zip has %d files, result %v", len(zr.File), out)
	}
	_ = zr.Close()
	out = obj(mustTool(t, ui, "har_export", map[string]any{"dir": filepath.Join(dir, "files")}))
	if out["files"].(float64) == 0 {
		t.Errorf("dir export = %v", out)
	}

	info = obj(mustTool(t, ui, "har_clear", nil))
	if info["loaded"] != false || ui.HARView.Doc != nil {
		t.Errorf("clear = %v", info)
	}
	toolErr(t, ui, "har_select", map[string]any{"view": "info"})
	toolErr(t, ui, "har_export", map[string]any{"dir": dir})
}
