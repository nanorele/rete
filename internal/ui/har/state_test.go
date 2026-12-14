package har

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/pkg/har"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

type semLabel struct {
	text     string
	bounds   image.Rectangle
	selected bool
}

func (rig *harRig) nodes() []input.SemanticNode { return rig.r.AppendSemantics(nil) }

func (rig *harRig) labels() []semLabel {
	var out []semLabel
	for _, n := range rig.nodes() {
		if n.Desc.Label != "" {
			out = append(out, semLabel{text: n.Desc.Label, bounds: n.Desc.Bounds})
		}
	}
	return out
}

func findLabel(ls []semLabel, txt string) (semLabel, bool) {
	for _, l := range ls {
		if l.text == txt {
			return l, true
		}
	}
	return semLabel{}, false
}

func mustLabel(t *testing.T, ls []semLabel, txt string) semLabel {
	t.Helper()
	l, ok := findLabel(ls, txt)
	if !ok {
		var all []string
		for _, x := range ls {
			all = append(all, x.text)
		}
		t.Fatalf("label %q is not on screen; have %q", txt, all)
	}
	return l
}

func bigHARDoc(entries, bodyBytes int) []byte {
	var sb strings.Builder
	sb.WriteString(`{"log":{"version":"1.2","entries":[`)
	body := strings.Repeat("abcdefgh", bodyBytes/8)
	for i := 0; i < entries; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		io.WriteString(&sb, "{\"request\":{\"method\":\"GET\",\"url\":\"https://host"+strconv.Itoa(i%7)+".example.com/path/"+strconv.Itoa(i)+"/file.js\",\"headers\":[{\"name\":\"Accept\",\"value\":\"*/*\"}]},\"response\":{\"status\":200,\"headers\":[],\"content\":{\"mimeType\":\"application/javascript\",\"text\":\""+body+"\"}}}")
	}
	sb.WriteString(`]}}`)
	return []byte(sb.String())
}

func TestAudit03_ImportParsesOffTheUIGoroutine(t *testing.T) {
	data := bigHARDoc(3000, 8192)
	path := filepath.Join(t.TempDir(), "big.har")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := har.Parse(data); err != nil {
		t.Fatal(err)
	}
	parse := time.Since(start)

	st := &Section{}
	st.Ensure()
	ready := make(chan struct{}, 1)
	st.LoadPathAsync(path, func() {
		select {
		case ready <- struct{}{}:
		default:
		}
	})
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatal("load never signalled")
	}
	start = time.Now()
	if !st.DrainLoads() {
		t.Fatal("nothing to drain")
	}
	drain := time.Since(start)
	if st.Doc == nil || len(st.Doc.Entries) != 3000 {
		t.Fatalf("archive not applied: banner=%q", st.Banner)
	}
	if len(st.rowCache) != 3000 || len(st.Resources) != 3000 {
		t.Fatalf("derived state missing: rows=%d resources=%d", len(st.rowCache), len(st.Resources))
	}
	if drain > parse/4 {
		t.Errorf("the frame that applies a %d MB archive took %v (a bare parse takes %v): parsing still happens on the UI goroutine", len(data)>>20, drain, parse)
	}
}

func TestAudit16_SuccessBannerIsShown(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1400, 700))
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), rig.s.Banner); !ok || rig.s.Banner == "" {
		t.Errorf("load banner %q is not shown in the toolbar", rig.s.Banner)
	}
	rig.s.setBanner("Exported 3 files to C:\\stub", false)
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), "Exported 3 files to C:\\stub"); !ok {
		t.Error("a successful export leaves no visible confirmation")
	}
}

func selectedCount(rig *harRig) int {
	n := 0
	for _, node := range rig.nodes() {
		if node.Desc.Selected {
			n++
		}
	}
	return n
}

func TestAudit16_ClickNeverShowsTwoSelectedRows(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.frames(2)
	if got := selectedCount(rig); got != 1 {
		t.Fatalf("precondition: %d selected rows", got)
	}
	target := mustLabel(t, rig.labels(), "/img.png")
	x, y := float32(target.bounds.Min.X+10), float32(target.bounds.Min.Y+5)
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rig.frame()
	if rig.s.SelReq == 0 {
		rig.frame()
	}
	if rig.s.SelReq != 2 {
		t.Fatalf("click did not select the /img.png row: SelReq=%d", rig.s.SelReq)
	}
	if got := selectedCount(rig); got != 1 {
		t.Errorf("the frame that handled the click drew %d rows as selected", got)
	}
}

func manyEntriesDoc(n int) string {
	var sb strings.Builder
	sb.WriteString(`{"log":{"version":"1.2","entries":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		io.WriteString(&sb, "{\"request\":{\"method\":\"GET\",\"url\":\"https://x.example.com/row"+strconv.Itoa(i)+"\",\"headers\":[]},\"response\":{\"status\":200,\"headers\":[],\"content\":{\"mimeType\":\"text/plain\",\"text\":\"r"+strconv.Itoa(i)+"\"}}}")
	}
	sb.WriteString(`]}}`)
	return sb.String()
}

func TestAudit16_NoPhantomHoverAfterScroll(t *testing.T) {
	rig := newRig(t, manyEntriesDoc(200), image.Pt(1200, 500))
	rig.s.TopTab = TabRequests
	rig.frames(2)
	first := mustLabel(t, rig.labels(), "/row0")
	rig.move(float32(first.bounds.Min.X+10), float32(first.bounds.Min.Y+5))
	rig.frames(2)
	if rig.s.ReqRows[0] == nil || !rig.s.ReqRows[0].Hovered() {
		t.Fatal("precondition: row 0 must be hovered")
	}
	rig.s.ReqList.Position.First = 80
	rig.s.ReqList.Position.Offset = 0
	rig.s.ReqList.Position.BeforeEnd = true
	rig.frames(2)
	rig.move(900, 450)
	rig.frames(2)
	rig.s.ReqList.Position.First = 0
	rig.s.ReqList.Position.Offset = 0
	rig.frames(2)
	if rig.s.ReqRows[0] == nil {
		t.Fatal("row 0 is not laid out after scrolling back")
	}
	if rig.s.ReqRows[0].Hovered() {
		t.Error("row 0 is still drawn hovered after it was scrolled away and the pointer left the list")
	}
}

func TestAudit16_ColumnResizeRecoversFromOverflow(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1243, 700))
	rig.s.TopTab = TabRequests
	rig.s.SplitRatio = 0.7
	rig.frames(3)
	ls := rig.labels()
	dom := mustLabel(t, ls, "Domain")
	hx := float32(dom.bounds.Max.X + 6)
	rig.press(hx, 60)
	rig.move(hx+260, 60)
	rig.release(hx+260, 60)
	rig.s.SplitRatio = 0.45
	rig.frames(3)
	file := mustLabel(t, rig.labels(), "/v1/users?page=2")
	if file.bounds.Dx() < 48 {
		t.Errorf("after widening Domain and narrowing the pane, File is %dpx wide: the table stays overflowed", file.bounds.Dx())
	}
}

func TestAudit16_PageCountsAreCachedAndCorrect(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	want := map[string]int{"p1": 2, "p2": 2, "": 1}
	for id, n := range want {
		if got := rig.s.pageRequestCount(id); got != n {
			t.Errorf("page %q: %d requests, want %d", id, got, n)
		}
	}
	if rig.s.pageCount == nil {
		t.Fatal("page counts are recomputed on every call instead of cached per archive")
	}
	rig.s.clear()
	if rig.s.pageCount != nil {
		t.Error("clear must drop the cached page counts")
	}
}

type harRig struct {
	s    *Section
	host *Host
	r    input.Router
	sz   image.Point
	now  time.Time
}

func newRig(t *testing.T, doc string, sz image.Point) *harRig {
	t.Helper()
	rig := &harRig{s: &Section{}, host: testHost(), sz: sz, now: time.Unix(1700000000, 0)}
	rig.s.Ensure()
	if doc != "" {
		rig.s.ApplyLoad([]byte(doc), "capture.har", nil)
		if rig.s.Doc == nil {
			t.Fatalf("precondition: doc must parse; banner=%q", rig.s.Banner)
		}
	}
	return rig
}

func (rig *harRig) frame() layout.Dimensions {
	rig.now = rig.now.Add(16 * time.Millisecond)
	gtx := testGtx(&rig.r, rig.sz, rig.now)
	dims := rig.s.Layout(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	return dims
}

func (rig *harRig) frames(n int) layout.Dimensions {
	var d layout.Dimensions
	for i := 0; i < n; i++ {
		d = rig.frame()
	}
	return d
}

func (rig *harRig) press(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
}

func (rig *harRig) move(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rig.frame()
}

func (rig *harRig) release(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rig.frames(2)
}

func (rig *harRig) click(x, y float32) {
	rig.press(x, y)
	rig.release(x, y)
}

func TestLayout_ClearButtonHandler(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1200, 700))
	rig.frames(2)
	rig.s.ClearBtn.Click()
	rig.frame()
	if rig.s.Doc != nil {
		t.Error("Clear must drop the document")
	}
	if rig.s.SelReq != -1 || rig.s.SelFile != -1 {
		t.Errorf("Clear must reset selections, got %d/%d", rig.s.SelReq, rig.s.SelFile)
	}
	if d := rig.frames(2); d.Size.Y <= 0 {
		t.Fatal("layout broke after Clear")
	}
}

func TestVisibleIndices_NilDoc(t *testing.T) {
	st := &Section{}
	st.Ensure()
	if got := st.visibleIndices(); got != nil {
		t.Errorf("nil doc must yield no indices, got %v", got)
	}
	if got := st.pageRequestCount("p1"); got != 0 {
		t.Errorf("nil doc page count = %d, want 0", got)
	}
}

func TestVisibleIndices_CachedUntilPageChanges(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	st := rig.s
	first := st.visibleIndices()
	second := st.visibleIndices()
	if len(first) != len(second) {
		t.Fatalf("cached result changed: %v vs %v", first, second)
	}
	st.selectPage("p1")
	if got := st.visibleIndices(); len(got) != 2 {
		t.Errorf("p1 = %v, want 2 entries", got)
	}
	st.selectPage("")
	if got := st.visibleIndices(); len(got) != 5 {
		t.Errorf("all = %v, want 5 entries", got)
	}
}

func TestSortedResources_Ordered(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(800, 600))
	if len(rig.s.Resources) < 2 {
		t.Fatalf("precondition: need >= 2 resources, got %d", len(rig.s.Resources))
	}
	for i := 1; i < len(rig.s.Resources); i++ {
		if rig.s.Resources[i-1].ZipPath > rig.s.Resources[i].ZipPath {
			t.Errorf("not sorted: %q before %q", rig.s.Resources[i-1].ZipPath, rig.s.Resources[i].ZipPath)
		}
	}
}

func TestSetBanner(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.setBanner("hello", false)
	st.DrainLoads()
	if st.Banner != "hello" || st.BannerErr {
		t.Errorf("banner = %q err=%v", st.Banner, st.BannerErr)
	}
	st.setBanner("boom", true)
	st.DrainLoads()
	if st.Banner != "boom" || !st.BannerErr {
		t.Errorf("error banner = %q err=%v", st.Banner, st.BannerErr)
	}
}

func TestQueueLoad_RequiresEnsuredChannel(t *testing.T) {
	st := &Section{}
	st.queueLoad([]byte(harNoPagesDoc), "dropped.har", nil)
	if st.loaded != nil {
		t.Fatal("queueLoad must not create the channel from a background goroutine (data race); ensureLoaded owns creation on the UI thread")
	}

	st.ensureLoaded()
	st.queueLoad([]byte(harNoPagesDoc), "lazy.har", nil)
	if st.loaded == nil {
		t.Fatal("ensureLoaded must create the channel")
	}
	if !st.DrainLoads() {
		t.Fatal("drain must report the queued load")
	}
	if st.Source != "lazy.har" {
		t.Errorf("Source = %q", st.Source)
	}
}

func TestLoadPathAsync_RealFileAndMissingFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.har")
	if err := os.WriteFile(good, []byte(harNoPagesDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	st := &Section{}
	st.Ensure()
	var invalidated atomic.Int32
	st.LoadPathAsync(`"`+good+`"`, func() { invalidated.Add(1) })
	waitDrain(t, st)
	if st.Doc == nil {
		t.Fatalf("file load failed: %q", st.Banner)
	}
	if st.Source != "good.har" {
		t.Errorf("Source = %q, want good.har", st.Source)
	}
	if invalidated.Load() == 0 {
		t.Error("invalidate callback was never called")
	}

	st2 := &Section{}
	st2.Ensure()
	st2.LoadPathAsync(filepath.Join(dir, "missing.har"), nil)
	waitDrain(t, st2)
	if !st2.BannerErr {
		t.Errorf("missing file must set an error banner, got %q", st2.Banner)
	}
}

func TestEnsure_Defaults(t *testing.T) {
	st := &Section{}
	st.Ensure()
	if st.SplitRatio != 0.42 {
		t.Errorf("SplitRatio = %v, want 0.42", st.SplitRatio)
	}
	if st.HdrH != 150 {
		t.Errorf("HdrH = %v, want 150", st.HdrH)
	}
	if st.SelReq != -1 || st.SelFile != -1 {
		t.Errorf("selections = %d/%d, want -1/-1", st.SelReq, st.SelFile)
	}
	if st.ReqViewer == nil || st.FileViewer == nil || st.Table == nil || st.loaded == nil {
		t.Error("Ensure must allocate viewers, table and load channel")
	}

	prevViewer, prevTable, prevRatio := st.ReqViewer, st.Table, float32(0.9)
	st.SplitRatio = prevRatio
	st.Ensure()
	if st.ReqViewer != prevViewer || st.Table != prevTable {
		t.Error("Ensure must not reallocate existing state")
	}
	if st.SplitRatio != prevRatio {
		t.Errorf("Ensure must not overwrite a set SplitRatio, got %v", st.SplitRatio)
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

func harPagesState(t *testing.T) *Section {
	t.Helper()
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harPagesDoc), "p.har", nil)
	if st.Doc == nil || len(st.Doc.Pages) != 2 || len(st.Doc.Entries) != 3 {
		t.Fatalf("precondition: doc must load 2 pages / 3 entries, got %+v", st.Doc)
	}
	return st
}

func TestHarPages_SelectMovesSelection(t *testing.T) {
	st := harPagesState(t)
	st.selectPage("page_2")
	if st.SelReq != 2 {
		t.Errorf("SelReq = %d, want 2 (first entry of page_2)", st.SelReq)
	}
	st.selectPage("")
	if st.SelReq != 0 {
		t.Errorf("SelReq after reset = %d, want 0", st.SelReq)
	}
}

func TestHarPageRequestCount(t *testing.T) {
	st := harPagesState(t)
	if got := st.pageRequestCount("page_1"); got != 2 {
		t.Errorf("page_1 count = %d, want 2", got)
	}
	if got := st.pageRequestCount("page_2"); got != 1 {
		t.Errorf("page_2 count = %d, want 1", got)
	}
}

func TestHarPages_ResetOnReload(t *testing.T) {
	st := harPagesState(t)
	st.selectPage("page_2")
	st.ApplyLoad([]byte(harPagesDoc), "p2.har", nil)
	if st.SelPageID != "" {
		t.Errorf("reload must clear the page filter, got %q", st.SelPageID)
	}
	if got := st.visibleIndices(); len(got) != 3 {
		t.Errorf("reload must show all entries, got %v", got)
	}
}

func fileIndexByMime(t *testing.T, rig *harRig, mime string) int {
	t.Helper()
	for i, r := range rig.s.Resources {
		if r.MimeType == mime {
			return i
		}
	}
	t.Fatalf("no %s resource among %d files", mime, len(rig.s.Resources))
	return -1
}

func TestHARFileSearch_StateIsPerFile(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1100, 700))
	rig.s.TopTab = TabFiles
	jsonFile := fileIndexByMime(t, rig, "application/json")
	cssFile := fileIndexByMime(t, rig, "text/css")

	rig.s.SelFile = jsonFile
	rig.frames(3)
	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.HandleSearchShortcut(gtx)
	if !rig.s.FileSearch.Open {
		t.Fatal("Ctrl+F must open the file search")
	}
	rig.s.FileSearch.Editor.SetText(`"`)
	rig.frames(3)
	_, total := rig.s.FileSearch.Position()
	if total < 2 {
		t.Fatalf("precondition: the JSON body should hold several quotes, got %d", total)
	}
	rig.s.FileSearch.NextBtn.Click()
	rig.frames(3)
	if cur, _ := rig.s.FileSearch.Position(); cur != 2 {
		t.Fatalf("precondition: expected to be on match 2, got %d", cur)
	}

	rig.s.SelFile = cssFile
	rig.frames(3)
	if rig.s.FileSearch.Open {
		t.Errorf("a file that was never searched must not inherit the open panel")
	}
	if got := rig.s.FileViewer.SelectedText(); got != "" {
		t.Errorf("the other file's match must not stay selected on this file, got %q", got)
	}

	rig.s.SelFile = jsonFile
	rig.frames(3)
	if !rig.s.FileSearch.Open || rig.s.FileSearch.Editor.Text() != `"` {
		t.Fatalf("returning to the file must restore its search, got open=%v query=%q", rig.s.FileSearch.Open, rig.s.FileSearch.Editor.Text())
	}
	if cur, n := rig.s.FileSearch.Position(); cur != 2 || n != total {
		t.Errorf("returning to the file must land on its match 2/%d, got %d/%d", total, cur, n)
	}
	if got := rig.s.FileViewer.SelectedText(); got != `"` {
		t.Errorf("the restored match must be selected again, got %q", got)
	}
}

func bigBodyHAR(lines int) string {
	var sb strings.Builder
	sb.WriteString("{\n  \"items\": [\n")
	for i := 0; i < lines; i++ {
		io.WriteString(&sb, "    { \"id\": "+strconv.Itoa(i)+", \"marker\": \"MARKER-"+padZero(strconv.Itoa(i), 4)+"\", \"pad\": \""+strings.Repeat("long-", 20)+"\" },\n")
	}
	sb.WriteString("  ]\n}\n")
	body, _ := json.Marshal(sb.String())

	return `{"log":{"version":"1.2","entries":[
	  {"startedDateTime":"2024-01-01T10:00:00Z",
	   "request":{"method":"GET","url":"https://example.com/big.json","headers":[]},
	   "response":{"status":200,"headers":[{"name":"Content-Type","value":"application/json"}],
	     "content":{"mimeType":"application/json","text":` + string(body) + `}}}
	]}}`
}

func openBodySearch(t *testing.T, rig *harRig, query string) {
	t.Helper()
	rig.s.TopTab = TabRequests
	rig.s.SelReq = 0
	rig.s.InspTab = 1
	rig.frames(3)

	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.HandleSearchShortcut(gtx)
	if !rig.s.BodySearch.Open {
		t.Fatal("Ctrl+F must open the body search on the requests tab")
	}
	rig.s.BodySearch.Editor.SetText(query)
	rig.frames(3)
}

func TestHARSearch_RevealsDeepMatch(t *testing.T) {
	rig := newRig(t, bigBodyHAR(400), image.Pt(1100, 700))
	openBodySearch(t, rig, "MARKER-0350")

	v := rig.s.ReqViewer
	if got := v.SelectedText(); got != "MARKER-0350" {
		t.Fatalf("search did not land on the match, selection = %q", got)
	}
	if v.GetScrollY() <= 0 {
		t.Errorf("a match 350 entries down must scroll the viewer, scrollY = %d", v.GetScrollY())
	}
	y, ok := v.RevealScreenY()
	if !ok {
		t.Fatal("the viewer never resolved the pending reveal")
	}
	if y < 0 || y >= rig.sz.Y {
		t.Errorf("match revealed at row %d, outside the %d-tall section", y, rig.sz.Y)
	}
}

func TestHARSearch_ClosingClearsTheMatchSelection(t *testing.T) {
	rig := newRig(t, bigBodyHAR(400), image.Pt(1100, 700))
	openBodySearch(t, rig, "MARKER-0350")
	if got := rig.s.ReqViewer.SelectedText(); got != "MARKER-0350" {
		t.Fatalf("precondition: match should be selected, got %q", got)
	}

	rig.s.BodySearch.Close(rig.s.ReqViewer)
	rig.frames(2)

	if got := rig.s.ReqViewer.SelectedText(); got != "" {
		t.Errorf("closing the search left %q selected in the inspector body", got)
	}
}

func TestHARSearch_FollowsEntryBodySwap(t *testing.T) {
	rig := newRig(t, bigBodyHAR(400), image.Pt(1100, 700))
	openBodySearch(t, rig, "MARKER-0200")
	if got := rig.s.ReqViewer.SelectedText(); got != "MARKER-0200" {
		t.Fatalf("selection = %q before the swap", got)
	}

	rig.s.Pretty = !rig.s.Pretty
	rig.frames(3)

	v := rig.s.ReqViewer
	if got := v.SelectedText(); got != "MARKER-0200" {
		t.Errorf("after the body was reformatted the search still points at %q", got)
	}
	if y, ok := v.RevealScreenY(); !ok || y < 0 || y >= rig.sz.Y {
		t.Errorf("match not revealed after the swap: y=%d ok=%v", y, ok)
	}
}

func TestHARSearch_ClosesWhenBodyGoesAway(t *testing.T) {
	rig := newRig(t, bigBodyHAR(20), image.Pt(1100, 700))
	openBodySearch(t, rig, "MARKER-0010")
	if !rig.s.BodySearch.Open {
		t.Fatal("precondition: search open on the response body")
	}

	rig.s.InspTab = 0
	rig.frames(3)
	if rig.s.BodySearch.Open {
		t.Error("search stayed open on a pane where it cannot be drawn or dismissed")
	}
}

func TestHARSearch_FileViewerSharesTheFix(t *testing.T) {
	rig := newRig(t, bigBodyHAR(400), image.Pt(1100, 700))
	rig.s.TopTab = TabFiles
	rig.frames(3)
	if len(rig.s.Resources) == 0 {
		t.Skip("capture produced no extractable resources")
	}
	rig.s.SelFile = 0
	rig.frames(3)

	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.HandleSearchShortcut(gtx)
	if !rig.s.FileSearch.Open {
		t.Fatal("Ctrl+F must open the file search on the files tab")
	}
	rig.s.FileSearch.Editor.SetText("MARKER-0300")
	rig.frames(3)

	v := rig.s.FileViewer
	if got := v.SelectedText(); got != "MARKER-0300" {
		t.Fatalf("file viewer search landed on %q", got)
	}
	if y, ok := v.RevealScreenY(); !ok || y < 0 || y >= rig.sz.Y {
		t.Errorf("file match not revealed: y=%d ok=%v", y, ok)
	}
}

const harTestDoc = `{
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

func TestHarApplyLoad_Success(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "capture.har", nil)

	if st.Doc == nil {
		t.Fatal("Doc must be set after a successful load")
	}
	if len(st.Doc.Entries) != 2 {
		t.Errorf("entries = %d, want 2", len(st.Doc.Entries))
	}
	if len(st.Resources) != 1 {
		t.Errorf("resources = %d, want 1", len(st.Resources))
	}
	if st.SelReq != 0 || st.SelFile != 0 {
		t.Errorf("selection = req %d file %d, want 0/0", st.SelReq, st.SelFile)
	}
	if st.BannerErr {
		t.Error("BannerErr must be false on success")
	}
	if !strings.Contains(st.Banner, "capture.har") || !strings.Contains(st.Banner, "2 requests") {
		t.Errorf("banner = %q", st.Banner)
	}
	if st.Source != "capture.har" {
		t.Errorf("Source = %q", st.Source)
	}
}

func TestHarApplyLoad_ReadError(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad(nil, "x", errEmptyPath)
	if st.Doc != nil {
		t.Error("Doc must stay nil on read error")
	}
	if !st.BannerErr || !strings.Contains(st.Banner, "Import failed") {
		t.Errorf("banner = %q err=%v", st.Banner, st.BannerErr)
	}
}

func TestHarApplyLoad_ParseError(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte("not a har"), "x", nil)
	if st.Doc != nil {
		t.Error("Doc must stay nil on parse error")
	}
	if !st.BannerErr || !strings.Contains(st.Banner, "valid HAR") {
		t.Errorf("banner = %q", st.Banner)
	}
}

func TestHarApplyLoad_ReplacesPreviousDoc(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "first.har", nil)
	st.SelReq = 1
	st.ApplyLoad([]byte("garbage"), "second", nil)
	if st.Doc == nil || st.Source != "first.har" {
		t.Errorf("failed load must keep previous doc; Source=%q", st.Source)
	}
	st.ApplyLoad([]byte(harTestDoc), "third.har", nil)
	if st.SelReq != 0 {
		t.Errorf("SelReq after reload = %d, want 0", st.SelReq)
	}
}

func TestHarClear(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "x.har", nil)
	st.clear()
	if st.Doc != nil || st.Resources != nil || st.Source != "" {
		t.Error("clear must reset doc/resources/source")
	}
	if st.SelReq != -1 || st.SelFile != -1 {
		t.Errorf("clear must reset selections to -1, got %d/%d", st.SelReq, st.SelFile)
	}
	if st.Banner != "" {
		t.Errorf("clear must reset banner, got %q", st.Banner)
	}
}

func TestHarQueueAndDrain(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.queueLoad([]byte(harTestDoc), "queued.har", nil)
	if st.Doc != nil {
		t.Error("queueLoad must not apply until drained")
	}
	changed := st.DrainLoads()
	if !changed {
		t.Error("drainLoads must report a change")
	}
	if st.Doc == nil || st.Source != "queued.har" {
		t.Errorf("drain did not apply queued load; Source=%q", st.Source)
	}
	if st.DrainLoads() {
		t.Error("second drain must report no change")
	}
}

func TestHarQueueLoad_DoesNotBlockWhenFull(t *testing.T) {
	st := &Section{}
	st.Ensure()
	for i := 0; i < 10; i++ {
		st.queueLoad([]byte(harTestDoc), "x", nil)
	}
}

func TestHarLoadPathAsync_EmptyPath(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.LoadPathAsync("   ", nil)
	if !st.DrainLoads() {
		t.Fatal("empty path must queue an error result")
	}
	if !st.BannerErr {
		t.Errorf("empty path must set an error banner, got %q", st.Banner)
	}
}

func TestHarSortedResources_OrderedByPath(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "x.har", nil)
	for i := 1; i < len(st.Resources); i++ {
		if st.Resources[i-1].ZipPath > st.Resources[i].ZipPath {
			t.Errorf("resources not sorted: %q before %q", st.Resources[i-1].ZipPath, st.Resources[i].ZipPath)
		}
	}
}

func TestBaseName(t *testing.T) {
	cases := map[string]string{
		`C:\stub\sub\capture.har`: "capture.har",
		"/stub/user/a.har":        "a.har",
		"plain.har":               "plain.har",
		"":                        "",
	}
	for in, want := range cases {
		if got := baseName(in); got != want {
			t.Errorf("baseName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestItoaN(t *testing.T) {
	cases := map[int]string{0: "0", 7: "7", 42: "42", 1000: "1000", -5: "-5"}
	for in, want := range cases {
		if got := itoaN(in); got != want {
			t.Errorf("itoaN(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildRowCache_ClearedAndRebuilt(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.ApplyLoad([]byte(harTestDoc), "x.har", nil)
	st.clear()
	if st.rowCache != nil {
		t.Error("clear must drop rowCache")
	}
	st.ApplyLoad([]byte(harTestDoc), "y.har", nil)
	if len(st.rowCache) != 2 {
		t.Errorf("rowCache after reload = %d, want 2", len(st.rowCache))
	}
}

func TestInspectorBody_CachesUntilKeyChanges(t *testing.T) {
	st := &Section{}
	calls := 0
	build := func() []byte { calls++; return []byte("body-A") }

	if got := string(st.inspectorBody("k1", build)); got != "body-A" {
		t.Fatalf("first call = %q", got)
	}
	for i := 0; i < 5; i++ {
		if got := string(st.inspectorBody("k1", build)); got != "body-A" {
			t.Fatalf("cached call = %q", got)
		}
	}
	if calls != 1 {
		t.Fatalf("build ran %d times for one key, want 1", calls)
	}

	build2 := func() []byte { calls++; return []byte("body-B") }
	if got := string(st.inspectorBody("k2", build2)); got != "body-B" {
		t.Errorf("after key change = %q", got)
	}
	if calls != 2 {
		t.Errorf("build ran %d times total, want 2", calls)
	}
}

func TestInspectorBody_ResetOnLoadAndClear(t *testing.T) {
	st := &Section{}
	st.Ensure()
	st.inspectorBody("resp/0", func() []byte { return []byte("stale") })
	st.ApplyLoad([]byte(harTestDoc), "x.har", nil)
	if st.bodyCacheKey != "" || st.bodyCache != nil {
		t.Errorf("load must reset body cache, got key=%q len=%d", st.bodyCacheKey, len(st.bodyCache))
	}
	st.inspectorBody("resp/0", func() []byte { return []byte("fresh") })
	st.clear()
	if st.bodyCacheKey != "" || st.bodyCache != nil {
		t.Errorf("clear must reset body cache, got key=%q len=%d", st.bodyCacheKey, len(st.bodyCache))
	}
}

func harSnap() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

func TestHARLoadRetention(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	const entries, bodySize = 400, 256 << 10
	doc := genHAR(entries, bodySize)
	raw := []byte(doc)
	srcMB := float64(len(raw)) / (1 << 20)

	base := harSnap()
	parsed, err := har.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	afterParse := harSnap()

	st := &Section{}
	st.Ensure()
	st.ApplyLoad(raw, "bench.har", nil)
	afterApply := harSnap()

	res := sortedResources(parsed)
	afterResources := harSnap()

	rows := buildRowCache(parsed.Entries)
	afterRows := harSnap()

	os.Stdout.WriteString("\n=== HAR retention (source " + strconv.FormatFloat(srcMB, 'f', 1, 64) + "MB, " + strconv.Itoa(entries) + " entries) ===\n")
	t.Logf("har.Parse            +%7.1fMB  (%.2fx source)", float64(afterParse-base)/(1<<20), float64(afterParse-base)/float64(len(raw)))
	t.Logf("ApplyLoad (2nd copy) +%7.1fMB", float64(afterApply-afterParse)/(1<<20))
	t.Logf("sortedResources      +%7.1fMB  (%d files)", float64(afterResources-afterApply)/(1<<20), len(res))
	t.Logf("buildRowCache        +%7.1fMB  (%d rows)", float64(afterRows-afterResources)/(1<<20), len(rows))
	t.Logf("total resident        %7.1fMB", float64(afterRows)/(1<<20))

	runtime.KeepAlive(parsed)
	runtime.KeepAlive(st)
	runtime.KeepAlive(res)
	runtime.KeepAlive(rows)
	runtime.KeepAlive(raw)
}

func benchMB(v uint64) float64 { return float64(v) / (1 << 20) }

func benchChurn(rig *harRig, frames int) float64 {
	rig.frames(5)
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	rig.frames(frames)
	runtime.ReadMemStats(&b)
	return float64(b.TotalAlloc-a.TotalAlloc) / float64(frames) / (1 << 10)
}

func genHAR(entries, bodySize int) string {
	var b strings.Builder
	b.Grow(entries * (bodySize + 512))
	b.WriteString(`{"log":{"version":"1.2","creator":{"name":"bench","version":"1"},"entries":[`)
	payload := strings.Repeat("x", bodySize)
	for i := 0; i < entries; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		io.WriteString(&b, "{\"startedDateTime\":\"2024-01-01T10:00:00Z\",\"time\":12.5,\"request\":{\"method\":\"GET\",\"url\":\"https://api"+strconv.Itoa(i%13)+".example.com/v1/resource/"+strconv.Itoa(i)+"?q=1\",\"headers\":[{\"name\":\"Accept\",\"value\":\"*/*\"},{\"name\":\"User-Agent\",\"value\":\"bench\"}]},\"response\":{\"status\":200,\"statusText\":\"OK\",\"headers\":[{\"name\":\"Content-Type\",\"value\":\"application/json\"}],\"content\":{\"mimeType\":\"application/json\",\"size\":"+strconv.Itoa(bodySize)+",\"text\":\""+payload+"\"}}}")
	}
	b.WriteString(`]}}`)
	return b.String()
}

func TestHARChurn(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	os.Stdout.WriteString("\n=== HAR section churn ===\n")
	for _, c := range []struct {
		entries  int
		body     int
		selected bool
	}{
		{0, 0, false},
		{200, 512, false},
		{200, 512, true},
		{2000, 512, true},
		{200, 512 << 10, true},
	} {
		doc := ""
		if c.entries > 0 {
			doc = genHAR(c.entries, c.body)
		}
		rig := newRig(t, doc, image.Pt(1280, 720))
		if c.selected && rig.s.Doc != nil {
			rig.s.SelReq = c.entries / 2
		}
		rig.frames(3)
		runtime.GC()
		var live runtime.MemStats
		runtime.ReadMemStats(&live)
		churn := benchChurn(rig, 40)
		t.Logf("entries=%4d body=%7d selected=%-5v  churn=%9.1f KB/frame  heap=%7.1fMB  doc=%6.1fMB", c.entries, c.body, c.selected, churn, benchMB(live.HeapAlloc), float64(len(doc))/(1<<20))
		runtime.KeepAlive(rig)
	}
}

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
		io.WriteString(&sb, "{\"pageref\":\""+page+"\",\"request\":{\"method\":\"GET\",\"url\":\"https://"+tag+".example.com/row"+strconv.Itoa(i)+"\",\"headers\":[{\"name\":\"Accept\",\"value\":\"*/*\"}]},\"response\":{\"status\":200,\"headers\":[{\"name\":\"Content-Type\",\"value\":\"text/plain\"}],\"content\":{\"mimeType\":\"text/plain\",\"text\":\""+tag+" body "+strconv.Itoa(i)+" needle\"}}}")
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
		hdrs = append(hdrs, "{\"name\":\"X-H-"+strconv.Itoa(i)+"\",\"value\":\"v\"}")
	}
	entry := `{"request":{"method":"GET","url":"https://x.example.com/%d","headers":[` + strings.Join(hdrs, ",") + `]},"response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"b"}}}`
	doc := `{"log":{"version":"1.2","entries":[` + strings.Replace(entry, "%d", "0", 1) + "," + strings.Replace(entry, "%d", "1", 1) + `]}}`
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

	files := mustLabel(t, ls, "Files ("+strconv.Itoa(len(rig.s.Resources))+")")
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

type chosenFile struct {
	io.Reader
	closed chan struct{}
}

func (c *chosenFile) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}

type brokenReader struct {
	head []byte
	err  error
	sent bool
}

func (b *brokenReader) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, b.head), nil
	}
	return 0, b.err
}

func (rig *harRig) clickImport(t *testing.T) {
	t.Helper()
	rig.frames(2)
	l := mustLabel(t, rig.labels(), "Import")
	rig.click(float32(l.bounds.Min.X+4), float32(l.bounds.Min.Y+5))
}

func (rig *harRig) importReader(t *testing.T, r io.Reader) {
	t.Helper()
	f := &chosenFile{Reader: r, closed: make(chan struct{})}
	rig.host.ChooseHAR = func() (io.ReadCloser, error) { return f, nil }
	rig.clickImport(t)
	select {
	case <-f.closed:
	case <-time.After(30 * time.Second):
		t.Fatal("the chosen file was never read to the end and closed")
	}
	rig.frames(3)
}

func (rig *harRig) importBytes(t *testing.T, data []byte) {
	t.Helper()
	rig.importReader(t, strings.NewReader(string(data)))
}

func errorShownInFull(t *testing.T, rig *harRig, reason string) {
	t.Helper()
	if !rig.s.BannerErr || !strings.Contains(rig.s.Banner, reason) {
		t.Fatalf("banner = %q (err=%v), want an error mentioning %q", rig.s.Banner, rig.s.BannerErr, reason)
	}
	l, ok := findLabel(rig.labels(), rig.s.Banner)
	if !ok {
		t.Fatalf("the error %q is set but drawn nowhere in the HAR section", rig.s.Banner)
	}
	need := textWidth(rig.host.Theme, unit.Sp(11), rig.s.Banner)
	if got, avail := l.bounds.Dx(), rig.sz.X-24; got < min(need, avail) {
		t.Errorf("window %dpx: the error text is %dpx long and the section has %dpx, but it is squeezed into %dpx and cut off: %q", rig.sz.X, need, avail, got, rig.s.Banner)
	}
	if l.bounds.Max.X > rig.sz.X || l.bounds.Min.X < 0 {
		t.Errorf("window %dpx: the error is drawn outside the section: %v", rig.sz.X, l.bounds)
	}
}

func TestP4HARImportButtonLoadsChosenBytes(t *testing.T) {
	rig := newRig(t, "", image.Pt(1400, 800))
	rig.importBytes(t, realisticHAR())
	if rig.s.Doc == nil {
		t.Fatalf("Import did not load the chosen file: %q", rig.s.Banner)
	}
	if got := len(rig.s.Doc.Entries); got != 7 {
		t.Fatalf("entries = %d, want 7", got)
	}
	if rig.s.BannerErr {
		t.Errorf("a successful import reports an error: %q", rig.s.Banner)
	}
	ls := rig.labels()
	mustLabel(t, ls, "Requests (7)")
	mustLabel(t, ls, "Pages (2)")
	mustLabel(t, ls, "/v2/cart/items")
	mustLabel(t, ls, rig.s.Banner)
	if !strings.HasPrefix(rig.s.Banner, "Loaded ") || !strings.Contains(rig.s.Banner, "7 requests") {
		t.Errorf("banner = %q", rig.s.Banner)
	}
	row := mustLabel(t, ls, "/v2/missing")
	rig.click(float32(row.bounds.Min.X+10), float32(row.bounds.Min.Y+5))
	if rig.s.SelReq != 4 {
		t.Errorf("clicking a row of the imported archive selected entry %d, want 4", rig.s.SelReq)
	}
	rig.frames(2)
	mustLabel(t, rig.labels(), "404 Not Found")
}

func TestP4HARImportErrorsAreShown(t *testing.T) {
	full := realisticHAR()
	cases := []struct {
		name   string
		reader func() io.Reader
		reason string
	}{
		{"not-json", func() io.Reader { return strings.NewReader("this is a text file, not an archive") }, "Not a valid HAR file"},
		{"json-but-not-har", func() io.Reader { return strings.NewReader(`{"name":"package","version":"1.0.0"}`) }, "Not a valid HAR file"},
		{"empty-file", func() io.Reader { return strings.NewReader("") }, "Not a valid HAR file"},
		{"truncated-json", func() io.Reader { return strings.NewReader(string(full[:len(full)/2])) }, "Not a valid HAR file"},
		{"read-error", func() io.Reader { return &brokenReader{head: full[:100], err: errors.New("device not ready")} }, "device not ready"},
	}
	for _, c := range cases {
		for _, w := range []int{1400, 900, 443} {
			t.Run(c.name, func(t *testing.T) {
				rig := newRig(t, "", image.Pt(w, 700))
				rig.importReader(t, c.reader())
				if rig.s.Doc != nil {
					t.Fatalf("a broken file was loaded as an archive")
				}
				errorShownInFull(t, rig, c.reason)
				mustLabel(t, rig.labels(), "No HAR loaded")
			})
		}
	}
}

func TestP4HARImportErrorKeepsTheLoadedArchive(t *testing.T) {
	for _, w := range []int{1400, 900, 443} {
		rig := newRig(t, harBigDoc, image.Pt(w, 700))
		rig.importBytes(t, []byte(`{"log":`))
		if rig.s.Doc == nil || len(rig.s.Doc.Entries) != 5 {
			t.Fatalf("window %dpx: a failed import dropped the archive that was open", w)
		}
		errorShownInFull(t, rig, "Not a valid HAR file")
		ls := rig.labels()
		mustLabel(t, ls, "Requests (5)")
		if _, ok := findLabel(ls, "/static/app.css"); !ok {
			t.Errorf("window %dpx: the rows of the open archive are gone after a failed import", w)
		}
		rig.importBytes(t, realisticHAR())
		if rig.s.BannerErr || rig.s.Doc == nil || len(rig.s.Doc.Entries) != 7 {
			t.Fatalf("window %dpx: a good import after a failed one: err=%v banner=%q", w, rig.s.BannerErr, rig.s.Banner)
		}
		if _, ok := findLabel(rig.labels(), "Not a valid HAR file: har: unexpected end of JSON input"); ok {
			t.Errorf("window %dpx: the old error is still drawn after a successful import", w)
		}
	}
}

func TestP4HARImportHugeEntry(t *testing.T) {
	const bodyLen = 6 << 20
	var sb strings.Builder
	sb.WriteString(`{"log":{"version":"1.2","entries":[`)
	sb.WriteString(`{"request":{"method":"GET","url":"https://x.example.com/small","headers":[]},"response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"tiny"}}},`)
	sb.WriteString(`{"request":{"method":"GET","url":"https://x.example.com/huge.txt","headers":[]},"response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"`)
	line := strings.Repeat("0123456789abcdef", 6) + `\n`
	for sb.Len() < bodyLen {
		sb.WriteString(line)
	}
	sb.WriteString(`TAIL-MARKER"}}}]}}`)
	rig := newRig(t, "", image.Pt(1400, 800))
	rig.importBytes(t, []byte(sb.String()))
	if rig.s.Doc == nil || len(rig.s.Doc.Entries) != 2 {
		t.Fatalf("an archive with one %d MB entry did not load: %q", bodyLen>>20, rig.s.Banner)
	}
	if rig.s.BannerErr {
		t.Fatalf("error after loading a big entry: %q", rig.s.Banner)
	}
	ls := rig.labels()
	row := mustLabel(t, ls, "/huge.txt")
	start := time.Now()
	rig.click(float32(row.bounds.Min.X+10), float32(row.bounds.Min.Y+5))
	if rig.s.SelReq != 1 {
		t.Fatalf("clicking the huge row selected entry %d", rig.s.SelReq)
	}
	rig.s.InspTab = 1
	rig.frames(3)
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("showing a %d MB body took %v", bodyLen>>20, d)
	}
	if got := rig.s.ReqViewer.Len(); got < bodyLen/2 {
		t.Errorf("the huge body is not in the viewer: %d bytes of about %d", got, bodyLen)
	}
	if !strings.HasSuffix(rig.s.ReqViewer.Text(), "TAIL-MARKER") {
		t.Error("the end of the huge body is missing from the viewer")
	}
	if _, ok := findLabelPrefixHAR(rig.labels(), "Body — text/plain  (5."); !ok {
		if _, ok := findLabelPrefixHAR(rig.labels(), "Body — text/plain  (6."); !ok {
			t.Error("the body header does not report the size of the huge body")
		}
	}
	start = time.Now()
	rig.frames(5)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("five idle frames over a %d MB body took %v", bodyLen>>20, d)
	}
}

func findLabelPrefixHAR(ls []semLabel, prefix string) (semLabel, bool) {
	for _, l := range ls {
		if strings.HasPrefix(l.text, prefix) {
			return l, true
		}
	}
	return semLabel{}, false
}

func (rig *harRig) hoverRange(x float32, y0, y1 int, hovered func() bool) (top, bottom int) {
	top, bottom = -1, -1
	for y := y0; y < y1; y++ {
		rig.move(x, float32(y))
		rig.frame()
		if hovered() {
			if top < 0 {
				top = y
			}
			bottom = y + 1
		}
	}
	return top, bottom
}

func TestP4N7_RowTextIsCentredInItsClickArea(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(1400, 700))
	rig.frames(2)
	check := func(name string, size unit.Sp, label semLabel, top, bottom int) {
		t.Helper()
		if top < 0 {
			t.Fatalf("%s: row not found under the pointer", name)
		}
		lineH := textLineHeight(rig, size)
		above := label.bounds.Min.Y - top
		below := bottom - (label.bounds.Min.Y + lineH)
		if d := above - below; d < -1 || d > 1 {
			t.Errorf("%s: the row reacts in %d..%d (%dpx) but its text has %dpx above and %dpx below: the hover and selection fill covers only the top of the row", name, top, bottom, bottom-top, above, below)
		}
	}
	row := mustLabel(t, rig.labels(), "/static/app.css")
	top, bottom := rig.hoverRange(20, row.bounds.Min.Y-20, row.bounds.Min.Y+40, func() bool { c := rig.s.ReqRows[1]; return c != nil && c.Hovered() })
	check("Requests", 11, row, top, bottom)

	rig.s.TopTab = TabFiles
	rig.frames(2)
	file := mustLabel(t, rig.labels(), "cdn.example.com/static/app.css")
	top, bottom = rig.hoverRange(20, file.bounds.Min.Y-20, file.bounds.Min.Y+40, func() bool { c := rig.s.FileRows[1]; return c != nil && c.Hovered() })
	check("Files", 11, file, top, bottom)

	rig.s.TopTab = TabPages
	rig.frames(2)
	page := mustLabel(t, rig.labels(), "Home")
	top, bottom = rig.hoverRange(40, page.bounds.Min.Y-30, page.bounds.Min.Y+50, func() bool { c := rig.s.PageRows[1]; return c != nil && c.Hovered() })
	check("Pages", 12, page, top, bottom)
}

func textLineHeight(rig *harRig, size unit.Sp) int {
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
	return material.Label(rig.host.Theme, size, "Ag").Layout(gtx).Size.Y
}

func padZero(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}
