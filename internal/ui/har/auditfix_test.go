package har

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rete/internal/har"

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

func textWidth(th *material.Theme, size unit.Sp, txt string) int {
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(1<<20, 1<<20)}}
	return material.Label(th, size, txt).Layout(gtx).Size.X
}

func bigHARDoc(entries, bodyBytes int) []byte {
	var sb strings.Builder
	sb.WriteString(`{"log":{"version":"1.2","entries":[`)
	body := strings.Repeat("abcdefgh", bodyBytes/8)
	for i := 0; i < entries; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"request":{"method":"GET","url":"https://host%d.example.com/path/%d/file.js","headers":[{"name":"Accept","value":"*/*"}]},"response":{"status":200,"headers":[],"content":{"mimeType":"application/javascript","text":"%s"}}}`, i%7, i, body)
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
	rig.s.setBanner("Exported 3 files to C:\\out", false)
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), "Exported 3 files to C:\\out"); !ok {
		t.Error("a successful export leaves no visible confirmation")
	}
}

func TestAudit16_SplitMinimumsScaleWithDPI(t *testing.T) {
	rig := newRig(t, harBigDoc, image.Pt(2400, 1400))
	frame := func() {
		rig.now = rig.now.Add(16 * time.Millisecond)
		gtx := testGtx(&rig.r, rig.sz, rig.now)
		gtx.Metric = unit.Metric{PxPerDp: 2, PxPerSp: 2}
		rig.s.Layout(gtx, rig.host)
		rig.r.Frame(gtx.Ops)
	}
	rig.s.SplitRatio = 0.01
	frame()
	frame()
	if rig.s.leftDrawn < 480 {
		t.Errorf("at 200%% scale the request list can shrink to %dpx (%ddp); the 240 minimum is applied in raw pixels", rig.s.leftDrawn, rig.s.leftDrawn/2)
	}
	rig.s.SplitRatio = 0.99
	frame()
	frame()
	if right := 2400 - rig.s.leftDrawn; right < 560 {
		t.Errorf("at 200%% scale the inspector can shrink to %dpx (%ddp); the 280 minimum is applied in raw pixels", right, right/2)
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
		fmt.Fprintf(&sb, `{"request":{"method":"GET","url":"https://x.example.com/row%d","headers":[]},"response":{"status":200,"headers":[],"content":{"mimeType":"text/plain","text":"r%d"}}}`, i, i)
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

func TestAudit09_RequestTableKeepsFileColumn(t *testing.T) {
	for _, w := range []int{1243, 1000, 760, 560} {
		rig := newRig(t, harBigDoc, image.Pt(w, 700))
		rig.s.TopTab = TabRequests
		rig.frames(3)
		ls := rig.labels()
		file := mustLabel(t, ls, "/v1/users?page=2")
		if file.bounds.Dx() < 100 {
			t.Errorf("window %dpx: File column is %dpx wide", w, file.bounds.Dx())
		}
		hdr := mustLabel(t, ls, "File")
		if hdr.bounds.Min.X != file.bounds.Min.X || hdr.bounds.Max.X != file.bounds.Max.X {
			t.Errorf("window %dpx: File header spans x=%d..%d, cells x=%d..%d", w, hdr.bounds.Min.X, hdr.bounds.Max.X, file.bounds.Min.X, file.bounds.Max.X)
		}
		if size, ok := findLabel(ls, "42B"); ok {
			sh := mustLabel(t, ls, "Size")
			if sh.bounds.Min.X != size.bounds.Min.X || sh.bounds.Max.X != size.bounds.Max.X {
				t.Errorf("window %dpx: Size header spans x=%d..%d, cells x=%d..%d", w, sh.bounds.Min.X, sh.bounds.Max.X, size.bounds.Min.X, size.bounds.Max.X)
			}
		}
	}
}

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
