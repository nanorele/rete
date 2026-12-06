package har

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rete/internal/har"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/unit"
)

func variantDoc(n int, tag string) string {
	var sb strings.Builder
	sb.WriteString(`{"log":{"version":"1.2","pages":[{"id":"p1","title":"One"},{"id":"p2","title":"Two"}],"entries":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		page := "p1"
		if i%2 == 1 {
			page = "p2"
		}
		fmt.Fprintf(&sb, `{"pageref":"%s","request":{"method":"GET","url":"https://%s.example.com/row%d","headers":[{"name":"Accept","value":"*/*"}]},"response":{"status":200,"headers":[{"name":"Content-Type","value":"text/plain"}],"content":{"mimeType":"text/plain","text":"%s body %d needle"}}}`, page, tag, i, tag, i)
	}
	sb.WriteString(`]}}`)
	return sb.String()
}

func TestL17_LoadingAnotherArchiveResetsScrollAndSearch(t *testing.T) {
	rig := newRig(t, variantDoc(200, "first"), image.Pt(1200, 600))
	openBodySearch(t, rig, "needle")
	if !rig.s.BodySearch.Open {
		t.Fatal("precondition: search open")
	}
	rig.s.ReqList.Position.First = 80
	rig.s.ReqList.Position.BeforeEnd = true
	rig.s.TopTab = TabFiles
	rig.frames(2)
	rig.s.FileList.Position.First = 60
	rig.s.FileList.Position.BeforeEnd = true
	rig.s.TopTab = TabRequests
	rig.frames(2)
	if rig.s.ReqList.Position.First != 80 {
		t.Fatalf("precondition: request list at row %d", rig.s.ReqList.Position.First)
	}

	rig.s.ApplyLoad([]byte(variantDoc(200, "second")), "second.har", nil)
	rig.s.InspTab = 1
	rig.frames(3)
	if got := rig.s.ReqList.Position.First; got != 0 {
		t.Errorf("a freshly loaded archive opens with its request list scrolled to row %d", got)
	}
	if got := rig.s.FileList.Position.First; got != 0 {
		t.Errorf("a freshly loaded archive keeps the previous file list scroll (row %d)", got)
	}
	if rig.s.BodySearch.Open {
		t.Errorf("the search panel of the previous archive is still open over the new one (query %q)", rig.s.BodySearch.Editor.Text())
	}
}

func TestL17_SwitchingPageResetsRequestScroll(t *testing.T) {
	rig := newRig(t, variantDoc(200, "pg"), image.Pt(1200, 600))
	rig.s.TopTab = TabRequests
	rig.frames(2)
	rig.s.ReqList.Position.First = 70
	rig.s.ReqList.Position.BeforeEnd = true
	rig.frames(2)
	rig.s.selectPage("p2")
	rig.frames(2)
	if got := rig.s.ReqList.Position.First; got != 0 {
		t.Errorf("filtering by another page keeps the list scrolled to row %d", got)
	}
}

func TestL17_HeaderListResetsWhenAnotherEntryIsSelected(t *testing.T) {
	var hdrs []string
	for i := 0; i < 80; i++ {
		hdrs = append(hdrs, fmt.Sprintf(`{"name":"X-H-%d","value":"v"}`, i))
	}
	entry := `{"request":{"method":"GET","url":"https://x.example.com/%d","headers":[` + strings.Join(hdrs, ",") + `]},"response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"b"}}}`
	doc := `{"log":{"version":"1.2","entries":[` + fmt.Sprintf(entry, 0) + "," + fmt.Sprintf(entry, 1) + `]}}`
	rig := newRig(t, doc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 0
	rig.frames(2)
	rig.s.ReqHdrList.Position.First = 30
	rig.s.ReqHdrList.Position.BeforeEnd = true
	rig.frames(2)
	if rig.s.ReqHdrList.Position.First != 30 {
		t.Fatalf("precondition: header list at row %d", rig.s.ReqHdrList.Position.First)
	}
	rig.s.SelReq = 1
	rig.frames(2)
	if got := rig.s.ReqHdrList.Position.First; got != 0 {
		t.Errorf("selecting another request keeps its header list scrolled to row %d", got)
	}
}

const harLongMimeDoc = `{"log":{"version":"1.2","entries":[
  {"request":{"method":"POST","url":"https://x.example.com/a","headers":[],
     "postData":{"mimeType":"application/vnd.example.very-long-vendor-specific-type+json","text":"{\"a\":1}"}},
   "response":{"status":200,"headers":[],"content":{"mimeType":"application/vnd.example.very-long-vendor-specific-type+json","text":"{\"b\":2}"}}},
  {"request":{"method":"GET","url":"https://x.example.com/empty","headers":[]},
   "response":{"status":200,"headers":[],"content":{"mimeType":"image/png","encoding":"base64","text":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="}}}
]}}`

func TestB3_BodyHeaderKeepsPrettyAndCopy(t *testing.T) {
	const w = 526
	rig := newRig(t, harLongMimeDoc, image.Pt(w, 600))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 0
	rig.s.SplitRatio = 0.9
	rig.frames(3)
	ls := rig.labels()
	for _, name := range []string{"Pretty", "Copy"} {
		l := mustLabel(t, ls, name)
		need := textWidth(rig.host.Theme, unit.Sp(12), name)
		if l.bounds.Dx() < need || l.bounds.Min.X+need > w {
			t.Errorf("%s is pushed out of a 280px inspector by the body title: %dpx at x=%d, needs %dpx of %d", name, l.bounds.Dx(), l.bounds.Min.X, need, w)
		}
	}
}

func TestB4_DisabledBodyButtonsDoNotReact(t *testing.T) {
	rig := newRig(t, harLongMimeDoc, image.Pt(1200, 600))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 1
	rig.s.InspTab = 0
	rig.frames(3)
	l := mustLabel(t, rig.labels(), "Pretty")
	rig.click(float32(l.bounds.Min.X+6), float32(l.bounds.Min.Y+5))
	if rig.s.Pretty {
		t.Error("the greyed-out Pretty button toggled on a request with no body")
	}
	rig.s.InspTab = 1
	rig.frames(3)
	l = mustLabel(t, rig.labels(), "Pretty")
	rig.click(float32(l.bounds.Min.X+6), float32(l.bounds.Min.Y+5))
	if rig.s.Pretty {
		t.Error("Pretty toggled on a binary (image/png) body, where it changes nothing")
	}
}

func TestB9_RowsShowTheHandCursor(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.frames(2)
	l := mustLabel(t, rig.labels(), "/v1/users?page=2")
	rig.move(float32(l.bounds.Min.X+10), float32(l.bounds.Min.Y+5))
	rig.frame()
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("request row: cursor is %v, want the hand", got)
	}
	rig.s.TopTab = TabFiles
	rig.frames(2)
	rig.move(120, 60)
	rig.frame()
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("file row: cursor is %v, want the hand", got)
	}
}

func TestB12_RowHoverReachesThePaneEdge(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.frames(2)
	l := mustLabel(t, rig.labels(), "/v1/users?page=2")
	rig.move(float32(rig.s.leftDrawn-4), float32(l.bounds.Min.Y+5))
	rig.frames(2)
	if c := rig.s.ReqRows[0]; c == nil || !c.Hovered() {
		t.Error("the last 10px of a request row are a dead strip: the row is not hovered there")
	}
}

func TestB19_TopTabsNeedAnArchive(t *testing.T) {
	rig := newRig(t, "", image.Pt(1200, 700))
	rig.frames(2)
	l := mustLabel(t, rig.labels(), "Files (0)")
	rig.click(float32(l.bounds.Min.X+6), float32(l.bounds.Min.Y+5))
	if rig.s.TopTab != TabRequests {
		t.Errorf("with no archive loaded the Files tab still switches (TopTab=%d) to an identical empty page", rig.s.TopTab)
	}
}

func realisticHAR() []byte {
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="
	var sb strings.Builder
	sb.WriteString(`{"log":{"version":"1.2","creator":{"name":"WebInspector","version":"537.36"},
"pages":[{"startedDateTime":"2024-05-02T09:15:00.000Z","id":"page_1","title":"https://shop.example.com/","pageTimings":{"onContentLoad":412.5,"onLoad":980.1}},
         {"startedDateTime":"2024-05-02T09:16:10.000Z","id":"page_2","title":"https://shop.example.com/cart","pageTimings":{"onContentLoad":210.0,"onLoad":530.7}}],
"entries":[`)
	entries := []string{
		`{"_initiator":{"type":"other"},"_priority":"VeryHigh","_resourceType":"document","cache":{},"connection":"443","pageref":"page_1",
		  "request":{"method":"GET","url":"https://shop.example.com/","httpVersion":"http/2.0",
		    "headers":[{"name":":authority","value":"shop.example.com"},{"name":":method","value":"GET"},{"name":"accept","value":"text/html"},{"name":"cookie","value":"sid=abc; theme=dark"}],
		    "queryString":[],"cookies":[{"name":"sid","value":"abc"}],"headersSize":-1,"bodySize":0},
		  "response":{"status":200,"statusText":"","httpVersion":"http/2.0",
		    "headers":[{"name":"content-type","value":"text/html; charset=utf-8"},{"name":"set-cookie","value":"sid=xyz; Path=/; HttpOnly"}],
		    "cookies":[],"content":{"size":61,"mimeType":"text/html","text":"<!doctype html><html><body><h1>Shop front</h1></body></html>"},
		    "redirectURL":"","headersSize":-1,"bodySize":-1,"_transferSize":512},
		  "serverIPAddress":"203.0.113.10","startedDateTime":"2024-05-02T09:15:00.120Z","time":88.4,
		  "timings":{"blocked":1.2,"dns":-1,"ssl":-1,"connect":-1,"send":0.3,"wait":80.1,"receive":6.8}}`,
		`{"pageref":"page_1","_resourceType":"script",
		  "request":{"method":"GET","url":"https://cdn.example.net/assets/app.9f3c.js?v=42","httpVersion":"http/2.0","headers":[{"name":"accept","value":"*/*"}],"queryString":[{"name":"v","value":"42"}],"cookies":[],"headersSize":-1,"bodySize":0},
		  "response":{"status":200,"statusText":"","httpVersion":"http/2.0","headers":[{"name":"content-type","value":"application/javascript"}],"cookies":[],
		    "content":{"size":46,"mimeType":"application/javascript","text":"(function(){console.log(\"shop app ready\");})();"},"redirectURL":"","headersSize":-1,"bodySize":-1},
		  "startedDateTime":"2024-05-02T09:15:00.300Z","time":35.0,"timings":{"send":0.1,"wait":30,"receive":4.9}}`,
		`{"pageref":"page_1","_resourceType":"image",
		  "request":{"method":"GET","url":"https://cdn.example.net/img/logo.png","httpVersion":"http/2.0","headers":[],"queryString":[],"cookies":[],"headersSize":-1,"bodySize":0},
		  "response":{"status":200,"statusText":"","httpVersion":"http/2.0","headers":[{"name":"content-type","value":"image/png"}],"cookies":[],
		    "content":{"size":70,"mimeType":"image/png","encoding":"base64","text":"` + png + `"},"redirectURL":"","headersSize":-1,"bodySize":-1},
		  "startedDateTime":"2024-05-02T09:15:00.410Z","time":12.5,"timings":{"send":0.1,"wait":10,"receive":2.4}}`,
		`{"pageref":"page_2","_resourceType":"xhr",
		  "request":{"method":"POST","url":"https://api.example.com/v2/cart/items","httpVersion":"http/1.1",
		    "headers":[{"name":"Content-Type","value":"application/json"},{"name":"Authorization","value":"Bearer t0ken"}],"queryString":[],"cookies":[],"headersSize":180,"bodySize":27,
		    "postData":{"mimeType":"application/json","text":"{\"sku\":\"A-1\",\"qty\":2,\"note\":\"x\"}"}},
		  "response":{"status":201,"statusText":"Created","httpVersion":"http/1.1","headers":[{"name":"Content-Type","value":"application/json"}],"cookies":[],
		    "content":{"size":38,"mimeType":"application/json","text":"{\"id\":77,\"items\":[{\"sku\":\"A-1\",\"qty\":2}]}"},"redirectURL":"","headersSize":120,"bodySize":38},
		  "startedDateTime":"2024-05-02T09:16:11.000Z","time":140.2,"timings":{"send":0.4,"wait":130,"receive":9.8}}`,
		`{"pageref":"page_2","_resourceType":"fetch",
		  "request":{"method":"GET","url":"https://api.example.com/v2/missing","httpVersion":"http/1.1","headers":[],"queryString":[],"cookies":[],"headersSize":90,"bodySize":0},
		  "response":{"status":404,"statusText":"Not Found","httpVersion":"http/1.1","headers":[{"name":"Content-Type","value":"text/plain"}],"cookies":[],
		    "content":{"size":9,"mimeType":"text/plain","text":"not found"},"redirectURL":"","headersSize":80,"bodySize":9},
		  "startedDateTime":"2024-05-02T09:16:12.000Z","time":20.0,"timings":{"send":0.1,"wait":18,"receive":1.9}}`,
		`{"pageref":"page_2","_resourceType":"websocket",
		  "request":{"method":"GET","url":"wss://live.example.com/socket","httpVersion":"http/1.1","headers":[{"name":"Upgrade","value":"websocket"},{"name":"Connection","value":"Upgrade"}],"queryString":[],"cookies":[],"headersSize":200,"bodySize":0},
		  "response":{"status":101,"statusText":"Switching Protocols","httpVersion":"http/1.1","headers":[{"name":"Upgrade","value":"websocket"}],"cookies":[],"content":{"size":0,"mimeType":"x-unknown"},"redirectURL":"","headersSize":120,"bodySize":0},
		  "_webSocketMessages":[{"type":"send","time":1714641372.1,"opcode":1,"data":"{\"op\":\"subscribe\",\"ch\":\"cart\"}"},{"type":"receive","time":1714641372.4,"opcode":1,"data":"{\"ch\":\"cart\",\"count\":2}"},{"type":"receive","time":1714641373.0,"opcode":2,"data":"AAECAwQF"}],
		  "startedDateTime":"2024-05-02T09:16:12.500Z","time":900.0,"timings":{"send":0.1,"wait":5,"receive":894.9}}`,
		`{"pageref":"page_2","_resourceType":"other",
		  "request":{"method":"GET","url":"https://api.example.com/v2/cancelled","httpVersion":"","headers":[],"queryString":[],"cookies":[],"headersSize":-1,"bodySize":0},
		  "response":{"status":0,"statusText":"","httpVersion":"","headers":[],"cookies":[],"content":{"size":0,"mimeType":"x-unknown"},"redirectURL":"","headersSize":-1,"bodySize":-1,"_error":"net::ERR_ABORTED"},
		  "startedDateTime":"2024-05-02T09:16:13.000Z","time":3.0,"timings":{"send":-1,"wait":-1,"receive":-1}}`,
	}
	sb.WriteString(strings.Join(entries, ",\n"))
	sb.WriteString("]}}")
	return []byte(sb.String())
}

type zipSink struct {
	bytes.Buffer
	closed bool
}

func (z *zipSink) Close() error { z.closed = true; return nil }

func TestHARImportEndToEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shop session.har")
	if err := os.WriteFile(path, realisticHAR(), 0o600); err != nil {
		t.Fatal(err)
	}
	rig := newRig(t, "", image.Pt(1400, 800))
	rig.frames(1)
	rig.s.LoadPathAsync(path, nil)
	deadline := time.Now().Add(5 * time.Second)
	for rig.s.Doc == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	if rig.s.Doc == nil {
		t.Fatalf("archive did not load: %q", rig.s.Banner)
	}
	if got := len(rig.s.Doc.Entries); got != 7 {
		t.Fatalf("entries = %d, want 7", got)
	}
	rig.frames(2)
	ls := rig.labels()
	mustLabel(t, ls, "Requests (7)")
	mustLabel(t, ls, "Pages (2)")
	for _, file := range []string{"/", "/assets/app.9f3c.js?v=42", "/img/logo.png", "/v2/cart/items", "/v2/missing", "/socket", "/v2/cancelled"} {
		if _, ok := findLabel(ls, file); !ok {
			t.Errorf("request row for %q is not on screen", file)
		}
	}
	if rig.s.SelReq != 0 {
		t.Errorf("first request not selected after load: %d", rig.s.SelReq)
	}

	row := mustLabel(t, ls, "/v2/cart/items")
	rig.click(float32(row.bounds.Min.X+10), float32(row.bounds.Min.Y+5))
	if rig.s.SelReq != 3 {
		t.Fatalf("clicking the cart row selected entry %d, want 3", rig.s.SelReq)
	}
	rig.frames(2)
	ls = rig.labels()
	mustLabel(t, ls, "https://api.example.com/v2/cart/items")
	mustLabel(t, ls, "201 Created")
	mustLabel(t, ls, "Authorization")
	if got := rig.s.ReqViewer.Text(); !strings.Contains(got, `"sku":"A-1"`) {
		t.Errorf("request body not shown: %q", got)
	}

	resp := mustLabel(t, ls, "Response")
	rig.click(float32(resp.bounds.Min.X+6), float32(resp.bounds.Min.Y+5))
	rig.frames(2)
	if rig.s.InspTab != 1 {
		t.Fatal("Response tab click did not switch the inspector")
	}
	if got := rig.s.ReqViewer.Text(); !strings.Contains(got, `"id":77`) {
		t.Errorf("response body not shown: %q", got)
	}
	pretty := mustLabel(t, rig.labels(), "Pretty")
	rig.click(float32(pretty.bounds.Min.X+6), float32(pretty.bounds.Min.Y+5))
	rig.frames(2)
	if got := rig.s.ReqViewer.Text(); !rig.s.Pretty || !strings.Contains(got, "\n") {
		t.Errorf("Pretty did not reformat the JSON body: pretty=%v text=%q", rig.s.Pretty, got)
	}

	rig.s.SelReq = 2
	rig.frames(3)
	if _, ok := findLabel(rig.labels(), "binary"); !ok {
		t.Error("image response is not shown through the binary viewer")
	}
	rig.s.SelReq = 5
	rig.frames(3)
	mustLabel(t, rig.labels(), "Messages (3)")
	if got := rig.s.ReqViewer.Text(); !strings.Contains(got, "subscribe") || !strings.Contains(got, "→ send") {
		t.Errorf("WebSocket frames not listed: %q", got)
	}
	rig.s.SelReq = 6
	rig.frames(3)
	mustLabel(t, rig.labels(), "(no response)")

	pages := mustLabel(t, rig.labels(), "Pages (2)")
	rig.click(float32(pages.bounds.Min.X+6), float32(pages.bounds.Min.Y+5))
	rig.frames(2)
	if rig.s.TopTab != TabPages {
		t.Fatal("Pages tab click did not switch")
	}
	cart := mustLabel(t, rig.labels(), "https://shop.example.com/cart")
	rig.click(float32(cart.bounds.Min.X+10), float32(cart.bounds.Min.Y+5))
	rig.frames(2)
	if rig.s.TopTab != TabRequests || rig.s.SelPageID != "page_2" {
		t.Fatalf("page click: tab=%d page=%q", rig.s.TopTab, rig.s.SelPageID)
	}
	ls = rig.labels()
	mustLabel(t, ls, "Requests (4)")
	if _, ok := findLabel(ls, "/img/logo.png"); ok {
		t.Error("a page_1 request is listed while page_2 is selected")
	}

	files := mustLabel(t, ls, fmt.Sprintf("Files (%d)", len(rig.s.Resources)))
	rig.click(float32(files.bounds.Min.X+6), float32(files.bounds.Min.Y+5))
	rig.frames(2)
	if rig.s.TopTab != TabFiles || len(rig.s.Resources) < 5 {
		t.Fatalf("files tab: tab=%d resources=%d", rig.s.TopTab, len(rig.s.Resources))
	}
	info := mustLabel(t, rig.labels(), "Info")
	rig.click(float32(info.bounds.Min.X+4), float32(info.bounds.Min.Y+5))
	rig.frames(2)
	ls = rig.labels()
	mustLabel(t, ls, "HAR version")
	mustLabel(t, ls, "WebInspector 537.36")

	sink := &zipSink{}
	rig.host.CreateFile = func(name string) (io.WriteCloser, error) {
		if name != "shop session.zip" {
			t.Errorf("suggested export name = %q", name)
		}
		return sink, nil
	}
	rig.s.exportZip()
	waitBanner(t, rig.s, "Exported")
	if !sink.closed {
		t.Error("export writer not closed")
	}
	zr, err := zip.NewReader(bytes.NewReader(sink.Bytes()), int64(sink.Len()))
	if err != nil {
		t.Fatalf("exported zip unreadable: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"cdn.example.net/assets/app.9f3c.js__v=42", "cdn.example.net/img/logo.png", "api.example.com/v2/cart/items"} {
		if !names[want] {
			t.Errorf("zip misses %q; has %v", want, names)
		}
	}
	dir := t.TempDir()
	n, err := har.WriteDirOS(dir, rig.s.Resources)
	if err != nil || n != len(rig.s.Resources) {
		t.Errorf("folder export wrote %d of %d files: %v", n, len(rig.s.Resources), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cdn.example.net", "img", "logo.png")); err != nil {
		t.Errorf("exported image missing: %v", err)
	}
}
