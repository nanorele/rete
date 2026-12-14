package har

import (
	"image"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/pkg/har"

	"github.com/nanorele/gio-x/explorer"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

func TestAudit09_ToolbarFitsMinimumWindow(t *testing.T) {
	for _, w := range []int{443, 640, 820} {
		rig := newRig(t, harBigDoc, image.Pt(w, 328))
		rig.frames(2)
		ls := rig.labels()
		th := rig.host.Theme
		imp := mustLabel(t, ls, "Import")
		need := textWidth(th, unit.Sp(12), "Import")
		if imp.bounds.Dx() < need || imp.bounds.Min.X+need > w {
			t.Errorf("window %dpx: Import has %dpx at x=%d, needs %dpx", w, imp.bounds.Dx(), imp.bounds.Min.X, need)
		}
		for _, tab := range []string{"Requests (5)", "Files (4)", "Pages (2)", "Info"} {
			l, ok := findLabel(ls, tab)
			if !ok {
				t.Errorf("window %dpx: tab %q is not laid out", w, tab)
				continue
			}
			if need := textWidth(th, unit.Sp(12), tab); l.bounds.Dx() < need || l.bounds.Min.X+need > w {
				t.Errorf("window %dpx: tab %q has %dpx at x=%d, needs %dpx", w, tab, l.bounds.Dx(), l.bounds.Min.X, need)
			}
		}
	}
}

const harBigDoc = `{
  "log": {
    "version": "1.2",
    "creator": {"name": "Chrome", "version": "125"},
    "browser": {"name": "Chrome", "version": "125"},
    "pages": [
      {"id":"p1","title":"Home","startedDateTime":"2024-01-01T10:00:00Z"},
      {"id":"p2","title":"","startedDateTime":"2024-01-01T10:05:00Z"}
    ],
    "entries": [
      {"pageref":"p1","startedDateTime":"2024-01-01T10:00:00.1Z",
       "request":{"method":"POST","url":"https://api.example.com/v1/users?page=2",
         "headers":[{"name":"Content-Type","value":"application/json"},{"name":"Accept","value":"*/*"}],
         "postData":{"mimeType":"application/json","text":"{\"name\":\"a\",\"tags\":[1,2,3]}"}},
       "response":{"status":201,"statusText":"Created",
         "headers":[{"name":"Content-Type","value":"application/json"}],
         "content":{"mimeType":"application/json","size":42,"text":"{\"id\":7,\"ok\":true}"}}},
      {"pageref":"p1","startedDateTime":"2024-01-01T10:00:01Z",
       "request":{"method":"GET","url":"https://cdn.example.com/static/app.css","headers":[]},
       "response":{"status":404,"statusText":"Not Found","headers":[],
         "content":{"mimeType":"text/css","text":"body{}"}}},
      {"pageref":"p2","startedDateTime":"2024-01-01T10:05:00.1Z",
       "request":{"method":"GET","url":"https://example.com/img.png","headers":[]},
       "response":{"status":500,"headers":[],
         "content":{"mimeType":"image/png","encoding":"base64","text":"AAECAwQFBgcICQAAAAA="}}},
      {"pageref":"p2","startedDateTime":"2024-01-01T10:05:01Z",
       "request":{"method":"GET","url":"https://example.com/sock","headers":[{"name":"Upgrade","value":"websocket"}]},
       "response":{"status":101,"headers":[]},
       "_webSocketMessages":[
         {"type":"send","time":1,"opcode":1,"data":"{\"op\":1}"},
         {"type":"receive","time":2,"opcode":2,"data":"AAECAwQF"},
         {"type":"receive","time":3,"opcode":1,"data":"plain"}
       ]},
      {"startedDateTime":"2024-01-01T10:06:00Z",
       "request":{"method":"DELETE","url":"https://example.com/gone","headers":[]},
       "response":{"status":0,"headers":[],"content":{"mimeType":""}}}
    ]
  }
}`

func testGtx(r *input.Router, sz image.Point, now time.Time) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Source:      r.Source(),
		Now:         now,
	}
}

func TestLayout_EmptyState(t *testing.T) {
	rig := newRig(t, "", image.Pt(1000, 600))
	dims := rig.frames(2)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("empty state produced no dimensions: %+v", dims.Size)
	}
	if rig.s.Doc != nil {
		t.Error("empty rig must have no doc")
	}
}

func TestLayout_AllTabsRender(t *testing.T) {
	tabs := []struct {
		name string
		tab  int
	}{
		{"requests", TabRequests},
		{"files", TabFiles},
		{"pages", TabPages},
		{"info", TabInfo},
		{"unknown-falls-back", 99},
	}
	for _, tc := range tabs {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t, harBigDoc, image.Pt(1200, 700))
			rig.s.TopTab = tc.tab
			if d := rig.frames(2); d.Size.X <= 0 || d.Size.Y <= 0 {
				t.Fatalf("tab %d produced no dimensions", tc.tab)
			}
		})
	}
}

func TestLayout_FilesTabVariants(t *testing.T) {
	cases := []struct {
		name    string
		selFile int
		pretty  bool
	}{
		{"first", 0, false},
		{"first-pretty", 0, true},
		{"unselected", -1, false},
		{"out-of-range", 999, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t, harBigDoc, image.Pt(1200, 700))
			rig.s.TopTab = TabFiles
			rig.s.SelFile = tc.selFile
			rig.s.Pretty = tc.pretty
			if d := rig.frames(2); d.Size.Y <= 0 {
				t.Fatal("files view produced no dimensions")
			}
		})
	}
}

func TestLayout_EmptyCollections(t *testing.T) {
	cases := []struct {
		name string
		tab  int
	}{
		{"no-pages", TabPages},
		{"no-files", TabFiles},
		{"requests", TabRequests},
		{"info", TabInfo},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t, harNoPagesDoc, image.Pt(1000, 600))
			rig.s.TopTab = tc.tab
			if d := rig.frames(2); d.Size.Y <= 0 {
				t.Fatal("no dimensions")
			}
		})
	}
}

func TestLayout_TabClicksSwitchTopTab(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1400, 700))
	rig.frames(2)

	seen := map[int]bool{}
	for x := float32(150); x < 560; x += 4 {
		rig.s.TopTab = -1
		rig.click(x, 16)
		if rig.s.TopTab >= 0 {
			seen[rig.s.TopTab] = true
		}
	}
	for _, want := range []int{TabRequests, TabFiles, TabPages, TabInfo} {
		if !seen[want] {
			t.Errorf("toolbar tab %d was never reachable by clicking", want)
		}
	}
}

func TestLayout_RowClickSelects(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.frames(2)

	sel := map[int]bool{}
	for y := float32(40); y < 260; y += 2 {
		rig.click(200, y)
		sel[rig.s.SelReq] = true
	}
	if len(sel) < 3 {
		t.Errorf("clicking the request table selected only %d distinct rows: %v", len(sel), sel)
	}
}

func TestLayout_SplitDragMovesRatio(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.frames(2)

	before := rig.s.SplitRatio
	handleX := float32(rig.s.leftDrawn) + 3
	rig.press(handleX, 400)
	rig.move(handleX+120, 400)
	rig.release(handleX+120, 400)

	if rig.s.SplitRatio <= before {
		t.Errorf("dragging the split right must grow SplitRatio: %v -> %v", before, rig.s.SplitRatio)
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke after split drag")
	}
}

func TestLayout_SplitDragClampsAtEdges(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.frames(2)

	handleX := float32(rig.s.leftDrawn) + 3
	rig.press(handleX, 400)
	rig.move(-5000, 400)
	rig.release(-5000, 400)
	rig.frames(2)
	if rig.s.leftDrawn < 240 {
		t.Errorf("left pane below minimum after dragging far left: %d", rig.s.leftDrawn)
	}

	handleX = float32(rig.s.leftDrawn) + 3
	rig.press(handleX, 400)
	rig.move(5000, 400)
	rig.release(5000, 400)
	rig.frames(2)
	if rig.s.leftDrawn > 1200-6-280 {
		t.Errorf("left pane above maximum after dragging far right: %d", rig.s.leftDrawn)
	}
}

func TestLayout_HeaderSplitDragResizes(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 0
	rig.frames(2)

	x := float32(rig.s.leftDrawn + 200)
	moved := false
	for y := float32(60); y < 620; y++ {
		before := rig.s.HdrH
		rig.press(x, y)
		rig.move(x, y+20)
		rig.release(x, y+20)
		if rig.s.HdrH != before {
			moved = true
			break
		}
	}
	if !moved {
		t.Error("header splitter drag never changed HdrH")
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke after header drag")
	}
}

func TestLayout_NarrowAndTinyViewports(t *testing.T) {
	for _, sz := range []image.Point{{X: 320, Y: 240}, {X: 640, Y: 200}, {X: 1920, Y: 1080}} {
		rig := newRig(t, harBigDoc, sz)
		for _, tab := range []int{TabRequests, TabFiles, TabPages, TabInfo} {
			rig.s.TopTab = tab
			if d := rig.frames(2); d.Size.X <= 0 {
				t.Errorf("size %v tab %d produced no dimensions", sz, tab)
			}
		}
	}
}

func TestLayout_HandleSearchShortcut(t *testing.T) {
	cases := []struct {
		name    string
		doc     string
		tab     int
		selReq  int
		selFile int
	}{
		{"no-doc", "", TabRequests, -1, -1},
		{"requests", harBigDoc, TabRequests, 0, 0},
		{"requests-unselected", harBigDoc, TabRequests, -1, 0},
		{"files", harBigDoc, TabFiles, 0, 0},
		{"files-unselected", harBigDoc, TabFiles, 0, -1},
		{"pages-noop", harBigDoc, TabPages, 0, 0},
		{"info-noop", harBigDoc, TabInfo, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t, tc.doc, image.Pt(1200, 700))
			rig.s.TopTab = tc.tab
			rig.s.SelReq = tc.selReq
			rig.s.SelFile = tc.selFile
			rig.frames(2)
			gtx := testGtx(&rig.r, rig.sz, rig.now)
			rig.s.HandleSearchShortcut(gtx)
			rig.frames(2)
		})
	}
}

func TestLayout_SearchOverlayRenders(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 1
	rig.frames(2)

	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.HandleSearchShortcut(gtx)
	rig.r.Frame(gtx.Ops)
	if d := rig.frames(3); d.Size.Y <= 0 {
		t.Fatal("layout broke with the search overlay open")
	}
}

func TestLayout_CopyAndRunActions(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.frames(2)
	gtx := testGtx(&rig.r, rig.sz, rig.now)

	var ran int
	rig.host.RunEntry = func(e *har.Entry) { ran++ }
	rig.s.host = rig.host

	rig.s.SelReq = 0
	rig.s.runSelected()
	if ran != 1 {
		t.Errorf("runSelected did not invoke RunEntry (%d)", ran)
	}
	rig.s.SelReq = 999
	rig.s.runSelected()
	if ran != 1 {
		t.Errorf("out-of-range runSelected must be a no-op (%d)", ran)
	}

	rig.s.SelReq = 0
	for _, tab := range []int{0, 1} {
		rig.s.InspTab = tab
		rig.s.copySelectedReqBody(gtx)
	}
	rig.s.SelReq = 3
	rig.s.InspTab = 1
	rig.s.copySelectedReqBody(gtx)
	rig.s.SelReq = -1
	rig.s.copySelectedReqBody(gtx)

	rig.s.SelFile = 0
	rig.s.copySelectedFile(gtx)
	rig.s.SelFile = -1
	rig.s.copySelectedFile(gtx)
}

func TestLayout_TopTabButtonHandlers(t *testing.T) {
	cases := []struct {
		name string
		btn  func(*Section) *widget.Clickable
		want int
	}{
		{"requests", func(s *Section) *widget.Clickable { return &s.TabReq }, TabRequests},
		{"files", func(s *Section) *widget.Clickable { return &s.TabFiles }, TabFiles},
		{"pages", func(s *Section) *widget.Clickable { return &s.TabPages }, TabPages},
		{"info", func(s *Section) *widget.Clickable { return &s.TabInfo }, TabInfo},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t, harBigDoc, image.Pt(1200, 700))
			rig.frames(2)
			rig.s.TopTab = -1
			tc.btn(rig.s).Click()
			rig.frame()
			if rig.s.TopTab != tc.want {
				t.Errorf("TopTab = %d, want %d", rig.s.TopTab, tc.want)
			}
		})
	}
}

func TestLayout_PrettyButtonToggles(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 1
	rig.frames(2)

	if rig.s.Pretty {
		t.Fatal("precondition: Pretty must start off")
	}
	rig.s.PrettyBtn.Click()
	rig.frame()
	if !rig.s.Pretty {
		t.Error("Pretty must be on after one click")
	}
	rig.s.PrettyBtn.Click()
	rig.frame()
	if rig.s.Pretty {
		t.Error("Pretty must be off after a second click")
	}
}

func TestLayout_BrowseButtonHandler(t *testing.T) {
	rig := newRig(t, "", image.Pt(1200, 700))
	rig.frames(2)
	var calls int32
	rig.host.ChooseHAR = func() (io.ReadCloser, error) {
		atomic.AddInt32(&calls, 1)
		return io.NopCloser(strings.NewReader(harBigDoc)), nil
	}
	rig.s.BrowseBtn.Click()
	rig.frame()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && rig.s.Doc == nil {
		rig.frame()
		time.Sleep(2 * time.Millisecond)
	}
	if atomic.LoadInt32(&calls) == 0 {
		t.Fatal("Import button never invoked the chooser")
	}
	if rig.s.Doc == nil {
		t.Fatalf("Import did not load the document: %q", rig.s.Banner)
	}
}

func TestLayout_ExportButtonHandlers(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.frames(2)
	var created int32
	rig.host.CreateFile = func(string) (io.WriteCloser, error) {
		atomic.AddInt32(&created, 1)
		return &memWriteCloser{}, nil
	}
	rig.s.ExportZipBtn.Click()
	rig.frame()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && atomic.LoadInt32(&created) == 0 {
		rig.frame()
		time.Sleep(2 * time.Millisecond)
	}
	if atomic.LoadInt32(&created) == 0 {
		t.Fatal("ZIP button never invoked CreateFile")
	}
	waitBanner(t, rig.s, "Exported")
}

func TestLayout_CopyButtonHandlers(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.frames(2)
	rig.s.ReqCopyBtn.Click()
	rig.frames(2)

	rig.s.TopTab = TabFiles
	rig.s.SelFile = 0
	rig.frames(2)
	rig.s.CopyBodyBtn.Click()
	rig.frames(2)
}

func TestLayout_RunButtonHandler(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 2
	var got *har.Entry
	rig.host.RunEntry = func(e *har.Entry) { got = e }
	rig.frames(2)

	rig.s.RunBtn.Click()
	rig.frame()
	if got == nil {
		t.Fatal("Run button never invoked RunEntry")
	}
	if got != &rig.s.Doc.Entries[2] {
		t.Error("Run must pass the selected entry")
	}
}

func TestLayout_CopyPrefersSelectedText(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 1
	rig.frames(3)
	rig.s.ReqViewer.SetCaret(0, 5)
	if rig.s.ReqViewer.SelectedText() == "" {
		t.Fatal("precondition: viewer must report a selection")
	}
	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.copySelectedReqBody(gtx)

	rig.s.TopTab = TabFiles
	rig.s.SelFile = 0
	rig.frames(3)
	rig.s.FileViewer.SetCaret(0, 3)
	if rig.s.FileViewer.SelectedText() == "" {
		t.Fatal("precondition: file viewer must report a selection")
	}
	gtx = testGtx(&rig.r, rig.sz, rig.now)
	rig.s.copySelectedFile(gtx)
}

func TestLayout_ToolbarShowsErrorBanner(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.frames(2)
	rig.s.ApplyLoad([]byte("not a har"), "bad.har", nil)
	if !rig.s.BannerErr {
		t.Fatal("precondition: a parse failure must set BannerErr")
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke while showing an error banner")
	}

	rig.s.Banner, rig.s.BannerErr, rig.s.Source = "", false, ""
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke with an empty status")
	}
}

func TestHumanSize(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{-1, "-"},
		{-4096, "-"},
		{0, "0B"},
		{1, "1B"},
		{1023, "1023B"},
		{1024, "1.0K"},
		{1536, "1.5K"},
		{1024*1024 - 1, "1024.0K"},
		{1024 * 1024, "1.0M"},
		{3 * 1024 * 1024, "3.0M"},
	}
	for _, c := range cases {
		if got := humanSize(c.n); got != c.want {
			t.Errorf("humanSize(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestBoolStr(t *testing.T) {
	if got := boolStr(true); got != "1" {
		t.Errorf("boolStr(true) = %q", got)
	}
	if got := boolStr(false); got != "0" {
		t.Errorf("boolStr(false) = %q", got)
	}
}

func TestHarReqLabel_ReflectsPageFilter(t *testing.T) {
	st := harPagesState(t)
	if got := reqLabel(st); got != "3" {
		t.Errorf("unfiltered req label = %q, want 3", got)
	}
	st.selectPage("page_1")
	if got := reqLabel(st); got != "2" {
		t.Errorf("page_1 req label = %q, want 2", got)
	}
	if got := pagesLabel(st); got != "2" {
		t.Errorf("pages label = %q, want 2", got)
	}
}

func TestHARSearch_NotLeftOpenOnBodylessPane(t *testing.T) {
	rig := newRig(t, bigBodyHAR(20), image.Pt(1100, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 0
	rig.frames(3)

	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.HandleSearchShortcut(gtx)
	rig.frames(3)
	if rig.s.BodySearch.Open {
		t.Error("search must not stay open over a pane that shows no body")
	}

	rig.s.InspTab = 1
	rig.frames(3)
	if rig.s.BodySearch.Open {
		t.Error("the response pane inherited a search box the user never sees opening")
	}
}

func TestP4HARCancelledDialogsAreNotErrors(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1400, 700))
	rig.frames(2)
	loaded := rig.s.Banner
	returned := make(chan struct{}, 2)
	rig.host.ChooseHAR = func() (io.ReadCloser, error) {
		defer func() { returned <- struct{}{} }()
		return nil, explorer.ErrUserDecline
	}
	rig.clickImport(t)
	<-returned
	for i := 0; i < 20; i++ {
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	if rig.s.BannerErr || rig.s.Banner != loaded {
		t.Errorf("closing the Import dialog without a file reports %q (err=%v)", rig.s.Banner, rig.s.BannerErr)
	}

	rig.host.CreateFile = func(string) (io.WriteCloser, error) {
		defer func() { returned <- struct{}{} }()
		return nil, explorer.ErrUserDecline
	}
	l := mustLabel(t, rig.labels(), "ZIP")
	rig.click(float32(l.bounds.Min.X+4), float32(l.bounds.Min.Y+5))
	<-returned
	for i := 0; i < 20; i++ {
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
	if rig.s.BannerErr || rig.s.Banner != loaded {
		t.Errorf("closing the ZIP export dialog without a file reports %q (err=%v)", rig.s.Banner, rig.s.BannerErr)
	}
}

func TestP4HARImportIgnoresClicksWhileItsDialogIsOpen(t *testing.T) {
	rig := newRig(t, "", image.Pt(1400, 700))
	var calls atomic.Int32
	release := make(chan struct{})
	done := make(chan struct{}, 8)
	rig.host.ChooseHAR = func() (io.ReadCloser, error) {
		calls.Add(1)
		<-release
		done <- struct{}{}
		return nil, nil
	}
	rig.clickImport(t)
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	rig.clickImport(t)
	rig.clickImport(t)
	time.Sleep(50 * time.Millisecond)
	close(release)
	<-done
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Errorf("clicking Import while its file dialog is open asked for %d dialogs, want 1", n)
	}
	rig.frames(2)
	var again atomic.Int32
	rig.host.ChooseHAR = func() (io.ReadCloser, error) {
		again.Add(1)
		return nil, nil
	}
	deadline = time.Now().Add(5 * time.Second)
	for again.Load() == 0 && time.Now().Before(deadline) {
		rig.clickImport(t)
		time.Sleep(5 * time.Millisecond)
	}
	if again.Load() == 0 {
		t.Error("Import stays dead after its dialog was closed")
	}
}
