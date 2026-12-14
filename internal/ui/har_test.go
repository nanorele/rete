package ui

import (
	"image"
	"strings"
	"testing"

	harui "rete/internal/ui/har"
	"rete/internal/ui/workspace"
	"rete/pkg/har"
	"rete/pkg/syntax"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
)

func TestHarSkipHeader(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{":authority", true},
		{":method", true},
		{":path", true},
		{"content-length", true},
		{"Content-Length", true},
		{"CONTENT-LENGTH", true},
		{"host", true},
		{"Host", true},
		{"content-type", false},
		{"Authorization", false},
		{"", false},
		{"x-content-length", false},
		{"hostname", false},
	}
	for _, c := range cases {
		if got := harSkipHeader(c.name); got != c.want {
			t.Errorf("harSkipHeader(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestHarWSURL(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"https://example.com/socket", "wss://example.com/socket"},
		{"http://example.com/socket", "ws://example.com/socket"},
		{"wss://example.com/socket", "wss://example.com/socket"},
		{"ws://example.com/socket", "ws://example.com/socket"},
		{"", ""},
		{"example.com", "example.com"},
		{"HTTPS://example.com", "HTTPS://example.com"},
		{"https://", "wss://"},
	}
	for _, c := range cases {
		if got := harWSURL(c.raw); got != c.want {
			t.Errorf("harWSURL(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestHarRunTitle(t *testing.T) {
	cases := []struct {
		method, reqURL, want string
	}{
		{"GET", "https://example.com/a/b", "GET example.com"},
		{"POST", "https://example.com:8443/x?q=1", "POST example.com:8443"},
		{"GET", "wss://example.com/socket", "GET example.com"},
		{"GET", "not a url", "GET not a url"},
		{"", "https://example.com/a", "example.com"},
		{"GET", "", "GET"},
	}
	for _, c := range cases {
		e := &har.Entry{Request: har.Request{Method: c.method, URL: c.reqURL}}
		if got := harRunTitle(e, c.reqURL); got != c.want {
			t.Errorf("harRunTitle(%q, %q) = %q, want %q", c.method, c.reqURL, got, c.want)
		}
	}
}

func TestHarHandleSearchShortcut_NoDocIsNoop(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	ui := rig.ui
	ui.HARView.Ensure()

	rig.frame(func(gtx layout.Context) { ui.harHandleSearchShortcut(gtx) })

	if ui.HARView.Doc != nil {
		t.Error("harHandleSearchShortcut fabricated a document")
	}
}

func TestHarHandleSearchShortcut_TogglesRequestSearch(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	ui := rig.ui
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harTestDoc), "capture.har", nil)
	if ui.HARView.Doc == nil {
		t.Fatalf("precondition: doc must parse; banner=%q", ui.HARView.Banner)
	}
	ui.HARView.SelReq = 0

	rig.frame(func(gtx layout.Context) { ui.layoutHARSection(gtx) })
	before := ui.HARView.BodySearch.Open

	rig.frame(func(gtx layout.Context) { ui.harHandleSearchShortcut(gtx) })

	if ui.HARView.BodySearch.Open == before {
		t.Errorf("BodySearch.Open stayed %v, want toggled", before)
	}
}

const harTestDoc = `{
  "log": {"version":"1.2","entries":[
    {"request":{"method":"GET","url":"https://example.com/a","headers":[]},
     "response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"hello"}}}
  ]}
}`

func TestHarPrettyShared(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harRunDoc), "p.har", nil)
	ui.HARView.Pretty = true

	sz := image.Pt(1100, 620)
	render := func() {
		gtx := dropGtx(sz)
		for i := 0; i < 2; i++ {
			gtx.Ops = new(op.Ops)
			ui.layoutHARSection(gtx)
		}
	}

	ui.HARView.TopTab = harui.TabRequests
	ui.HARView.SelReq = 0
	ui.HARView.InspTab = 1
	render()
	if !strings.Contains(ui.HARView.ReqViewerKey, "pretty=1") {
		t.Errorf("requests viewer key = %q, want pretty=1 from the shared toggle", ui.HARView.ReqViewerKey)
	}

	ui.HARView.TopTab = harui.TabFiles
	ui.HARView.SelFile = 0
	render()
	if !strings.Contains(ui.HARView.FileViewerKey, "pretty=1") {
		t.Errorf("files viewer key = %q, want pretty=1 from the shared toggle", ui.HARView.FileViewerKey)
	}
}

func TestHarRunEntry_CarriesLangHint(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harRunDoc), "x.har", nil)

	ui.harRunEntry(&ui.HARView.Doc.Entries[0])
	rt := ui.Tabs[ui.ActiveIdx]
	if rt.ReqLangHint != syntax.LangJSON {
		t.Errorf("ReqLangHint = %v, want LangJSON so the request tab keeps the HAR colouring", rt.ReqLangHint)
	}
}

const harRunDoc = `{
  "log": {
    "version": "1.2",
    "entries": [
      {"request": {"method": "POST", "url": "https://api.example.com/v1/users?q=1",
        "headers": [{"name":"Content-Type","value":"application/json"},{"name":":authority","value":"api.example.com"},{"name":"Content-Length","value":"9"}],
        "postData": {"mimeType":"application/json","text":"{\"a\":1}"}},
        "response": {"status": 200, "content": {"mimeType":"application/json","text":"{}"}}},
      {"request": {"method": "GET", "url": "https://example.com/socket",
        "headers": [{"name":"Upgrade","value":"websocket"}]},
        "response": {"status": 101},
        "_webSocketMessages": [
          {"type":"send","time":1,"opcode":1,"data":"{\"hi\":1}"},
          {"type":"receive","time":2,"opcode":1,"data":"pong"}
        ]}
    ]
  }
}`

func TestHarRunEntry_HTTP(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harRunDoc), "x.har", nil)

	before := len(ui.Tabs)
	ui.harRunEntry(&ui.HARView.Doc.Entries[0])
	if len(ui.Tabs) != before+1 {
		t.Fatalf("expected a new tab; tabs %d→%d", before, len(ui.Tabs))
	}
	rt := ui.Tabs[ui.ActiveIdx]
	if rt.Method != "POST" {
		t.Errorf("method = %q", rt.Method)
	}
	if got := rt.URLInput.Text(); got != "https://api.example.com/v1/users?q=1" {
		t.Errorf("url = %q", got)
	}
	if got := rt.ReqEditor.Text(); got != `{"a":1}` {
		t.Errorf("body = %q", got)
	}
	if ui.SidebarSection != "requests" {
		t.Errorf("section = %q, want requests", ui.SidebarSection)
	}
	if !rt.URLSubmitted {
		t.Error("URLSubmitted must be set so the request auto-runs")
	}
	hdrs := harTabHeaderNames(rt)
	if hdrs[":authority"] || hdrs["content-length"] {
		t.Errorf("must skip pseudo/recomputed headers, got %v", hdrs)
	}
	if !hdrs["content-type"] {
		t.Errorf("Content-Type header should carry over, got %v", hdrs)
	}
}

func TestHarRunEntry_WebSocket(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harRunDoc), "x.har", nil)

	ui.harRunEntry(&ui.HARView.Doc.Entries[1])
	rt := ui.Tabs[ui.ActiveIdx]
	if rt.Method != workspace.MethodWS {
		t.Errorf("ws method = %q, want %q", rt.Method, workspace.MethodWS)
	}
	if got := rt.URLInput.Text(); got != "wss://example.com/socket" {
		t.Errorf("ws url = %q, want wss://example.com/socket", got)
	}
}

func harTabHeaderNames(rt *workspace.RequestTab) map[string]bool {
	out := map[string]bool{}
	for _, h := range rt.Headers {
		out[strings.ToLower(h.Key.Text())] = true
	}
	return out
}

func TestExportedHarWSURL(t *testing.T) {
	cases := map[string]string{
		"https://x/s": "wss://x/s",
		"http://x/s":  "ws://x/s",
		"wss://x/s":   "wss://x/s",
	}
	for in, want := range cases {
		if got := harWSURL(in); got != want {
			t.Errorf("HarWSURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExportedHarSkipHeader(t *testing.T) {
	for _, n := range []string{":authority", ":method", "Content-Length", "host"} {
		if !harSkipHeader(n) {
			t.Errorf("%q should be skipped", n)
		}
	}
	for _, n := range []string{"Content-Type", "Accept", "Authorization"} {
		if harSkipHeader(n) {
			t.Errorf("%q should NOT be skipped", n)
		}
	}
}

const harPagesDoc = `{
  "log": {
    "version": "1.2",
    "pages": [
      {"id":"page_1","title":"Home","startedDateTime":"2024-01-01T10:00:00Z"},
      {"id":"page_2","title":"About","startedDateTime":"2024-01-01T10:01:00Z"}
    ],
    "entries": [
      {"pageref":"page_1","request":{"method":"GET","url":"https://x/a"},"response":{"status":200,"content":{"mimeType":"text/html","text":"a"}}},
      {"pageref":"page_1","request":{"method":"GET","url":"https://x/b"},"response":{"status":200,"content":{"mimeType":"text/css","text":"b"}}},
      {"pageref":"page_2","request":{"method":"GET","url":"https://x/c"},"response":{"status":200,"content":{"mimeType":"application/json","text":"c"}}}
    ]
  }
}`

func TestHARSection_PagesTabRenders(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harPagesDoc), "p.har", nil)
	ui.HARView.TopTab = harui.TabPages

	var r input.Router
	if d := layoutHARTwice(&r, image.Pt(1100, 620), ui.layoutHARSection); d.Size.Y <= 0 {
		t.Fatal("pages tab failed to render")
	}
}

const harEmptyEntriesDoc = `{"log":{"version":"1.2","entries":[]}}`

func TestHARSection_EmptyEntriesAndLoadedRender(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harEmptyEntriesDoc), "empty.har", nil)
	ui.HARView.TopTab = harui.TabRequests

	var r input.Router
	sz := image.Pt(1100, 620)
	if d := layoutHARTwice(&r, sz, ui.layoutHARSection); d.Size.Y <= 0 {
		t.Fatal("empty-entries requests view failed to render")
	}

	ui.HARView.ApplyLoad([]byte(harDropDoc), "x.har", nil)
	if d := layoutHARTwice(&r, sz, ui.layoutHARSection); d.Size.Y <= 0 {
		t.Fatal("loaded requests view failed to render")
	}
}

func TestHARSection_NarrowSplitRendersClipped(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harDropDoc), "x.har", nil)
	ui.HARView.TopTab = harui.TabRequests
	ui.HARView.SplitRatio = 0.8

	var r input.Router
	if d := layoutHARTwice(&r, image.Pt(700, 500), ui.layoutHARSection); d.Size.Y <= 0 {
		t.Fatal("narrow-split requests view failed to render")
	}
}

const harDropDoc = `{
  "log": {
    "version": "1.2",
    "creator": {"name": "Firefox", "version": "126.0"},
    "pages": [{"id": "p1", "title": "t", "startedDateTime": "2024-01-01T10:00:00Z"}],
    "entries": [
      {"startedDateTime": "2024-01-01T10:00:00.1Z", "request": {"method": "GET", "url": "https://example.com/app.js"},
        "response": {"status": 200, "content": {"mimeType": "application/javascript", "text": "code"}}},
      {"startedDateTime": "2024-01-01T10:00:00.2Z", "request": {"method": "GET", "url": "https://example.com/empty"},
        "response": {"status": 204, "content": {"mimeType": "text/plain"}}}
    ]
  }
}`

func harTestUI(t *testing.T) *AppUI {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	ui.Tabs = nil
	ui.SidebarSection = "har"
	return ui
}

func harTestGtx(r *input.Router, sz image.Point) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Source:      r.Source(),
	}
}

func layoutHARTwice(r *input.Router, sz image.Point, w func(layout.Context) layout.Dimensions) layout.Dimensions {
	var dims layout.Dimensions
	for i := 0; i < 2; i++ {
		gtx := harTestGtx(r, sz)
		dims = w(gtx)
		r.Frame(gtx.Ops)
	}
	return dims
}

func TestHARSection_EmptyStateRenders(t *testing.T) {
	ui := harTestUI(t)
	var r input.Router
	sz := image.Pt(1000, 600)

	dims := layoutHARTwice(&r, sz, ui.layoutHARSection)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("empty HAR section produced no dimensions: %+v", dims.Size)
	}
}

func TestHARSection_AllTabsRenderWhenLoaded(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harDropDoc), "capture.har", nil)
	if ui.HARView.Doc == nil {
		t.Fatal("precondition: doc must load")
	}

	var r input.Router
	sz := image.Pt(1100, 620)
	for _, tab := range []int{harui.TabRequests, harui.TabFiles, harui.TabPages, harui.TabInfo} {
		ui.HARView.TopTab = tab
		dims := layoutHARTwice(&r, sz, ui.layoutHARSection)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Errorf("tab %d produced no dimensions", tab)
		}
	}
}

func TestHARSection_RequestsTabSelectionRenders(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harDropDoc), "capture.har", nil)
	ui.HARView.TopTab = harui.TabRequests

	var r input.Router
	sz := image.Pt(1100, 620)

	ui.HARView.InspTab = 1
	if dims := layoutHARTwice(&r, sz, ui.layoutHARSection); dims.Size.Y <= 0 {
		t.Fatal("response inspector failed to render")
	}

	ui.HARView.SelReq = 999
	if dims := layoutHARTwice(&r, sz, ui.layoutHARSection); dims.Size.Y <= 0 {
		t.Fatal("out-of-range selection broke rendering")
	}
}

func TestHARSection_FilesTabPreviewRenders(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harDropDoc), "capture.har", nil)
	ui.HARView.TopTab = harui.TabFiles

	var r input.Router
	sz := image.Pt(1100, 620)
	if dims := layoutHARTwice(&r, sz, ui.layoutHARSection); dims.Size.Y <= 0 {
		t.Fatal("files tab failed to render")
	}

	ui.HARView.SelFile = -1
	if dims := layoutHARTwice(&r, sz, ui.layoutHARSection); dims.Size.Y <= 0 {
		t.Fatal("files tab with no selection failed to render")
	}
}

func TestHARSection_WebSocketAndPrettyRender(t *testing.T) {
	ui := harTestUI(t)
	ui.HARView.Ensure()
	ui.HARView.ApplyLoad([]byte(harRunDoc), "ws.har", nil)

	var r input.Router
	sz := image.Pt(1100, 620)

	ui.HARView.SelReq = 1
	ui.HARView.InspTab = 1
	ui.HARView.Pretty = true
	if d := layoutHARTwice(&r, sz, ui.layoutHARSection); d.Size.Y <= 0 {
		t.Fatal("websocket inspector failed to render")
	}

	ui.HARView.TopTab = harui.TabFiles
	ui.HARView.Pretty = true
	if d := layoutHARTwice(&r, sz, ui.layoutHARSection); d.Size.Y <= 0 {
		t.Fatal("files pretty view failed to render")
	}
}
