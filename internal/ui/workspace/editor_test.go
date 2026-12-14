package workspace

import (
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"
	"rete/pkg/syntax"
	"rete/pkg/ws"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/transfer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
	"golang.org/x/image/math/fixed"
)

const benchTarget = 10 << 20

type memSample struct {
	heapAlloc  uint64
	heapSys    uint64
	sys        uint64
	totalAlloc uint64
	mallocs    uint64
}

func sampleMem() memSample {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return memSample{
		heapAlloc:  ms.HeapAlloc,
		heapSys:    ms.HeapSys,
		sys:        ms.Sys,
		totalAlloc: ms.TotalAlloc,
		mallocs:    ms.Mallocs,
	}
}

func mb(v uint64) float64 { return float64(v) / (1 << 20) }

type benchRig struct {
	r      input.Router
	ops    *op.Ops
	shaper *text.Shaper
	resp   *ResponseViewer
	req    *RequestEditor
	size   image.Point
	wrap   bool
	lang   syntax.Lang
	now    time.Time
}

func newBenchRig(wrap bool, lang syntax.Lang) *benchRig {
	return &benchRig{
		ops:    new(op.Ops),
		shaper: text.NewShaper(text.WithCollection(gofont.Collection())),
		resp:   NewResponseViewer(),
		req:    NewRequestEditor(),
		size:   image.Pt(900, 700),
		wrap:   wrap,
		lang:   lang,
		now:    time.Unix(1700000000, 0),
	}
}

func (rig *benchRig) gtx() layout.Context {
	rig.ops.Reset()
	return layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
}

func (rig *benchRig) frameResp() {
	gtx := rig.gtx()
	ResponseViewerStyle{
		Viewer:   rig.resp,
		Shaper:   rig.shaper,
		TextSize: unit.Sp(13),
		Wrap:     rig.wrap,
		Padding:  unit.Dp(4),
		Lang:     rig.lang,
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
	rig.now = rig.now.Add(16 * time.Millisecond)
}

func (rig *benchRig) frameReq() {
	gtx := rig.gtx()
	RequestEditorStyle{
		Viewer:   rig.req,
		Shaper:   rig.shaper,
		TextSize: unit.Sp(13),
		Wrap:     rig.wrap,
		Padding:  unit.Dp(4),
		Lang:     rig.lang,
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
	rig.now = rig.now.Add(16 * time.Millisecond)
}

func settleTokens(t *testing.T, frame func()) {
	t.Helper()
	for i := 0; i < 3; i++ {
		frame()
	}
	time.Sleep(tokenizeDebounce + 20*time.Millisecond)
	for i := 0; i < 3; i++ {
		frame()
	}
}

func report(t *testing.T, name string, base, after memSample, frames int) {
	t.Helper()
	t.Logf("%-46s heap=%7.1fMB heapSys=%7.1fMB sys=%7.1fMB  churn/frame=%7.2fMB  allocs/frame=%d", name, mb(after.heapAlloc), mb(after.heapSys), mb(after.sys), mb(after.totalAlloc-base.totalAlloc)/float64(frames), (after.mallocs-base.mallocs)/uint64(frames))
}

func scrollSweep(rig *benchRig, v *textCore, frame func(), steps int) {
	total := v.lastTotalH
	if total <= 0 {
		total = 1
	}
	for i := 0; i < steps; i++ {
		v.SetScrollY(total * i / steps)
		frame()
	}
}

func TestMemBenchRequest(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	settings.SyntaxHighlightMaxMB = 100
	cases := []struct {
		id   string
		name string
		wrap bool
		lang syntax.Lang
		text func(int) string
	}{
		{"req_pretty_wrapON_json", "req pretty  wrap=on   lang=json ", true, syntax.LangJSON, genPrettyJSON},
		{"req_pretty_wrapOFF_json", "req pretty  wrap=off  lang=json ", false, syntax.LangJSON, genPrettyJSON},
		{"req_min_wrapON_json", "req minified wrap=on  lang=json ", true, syntax.LangJSON, genMinifiedJSON},
		{"req_min_wrapOFF_json", "req minified wrap=off lang=json ", false, syntax.LangJSON, genMinifiedJSON},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			body := c.text(benchTarget)
			rig := newBenchRig(c.wrap, c.lang)
			empty := sampleMem()
			if !rig.req.SetText(body) {
				t.Fatalf("SetText rejected %d bytes", len(body))
			}
			afterSet := sampleMem()
			settleTokens(t, rig.frameReq)
			afterTok := sampleMem()

			const steps = 40
			before := sampleMem()
			scrollSweep(rig, &rig.req.textCore, rig.frameReq, steps)
			after := sampleMem()

			os.Stdout.WriteString(c.name + " bytes=" + strconv.Itoa(len(body)>>20) + "MB lines=" + strconv.Itoa(len(rig.req.lineStarts)) + " tokens=" + strconv.Itoa(len(rig.req.tokens)) + "\n")
			os.Stdout.WriteString("   empty heap=" + strconv.FormatFloat(mb(empty.heapAlloc), 'f', 1, 64) + "MB  afterSetText=" + strconv.FormatFloat(mb(afterSet.heapAlloc), 'f', 1, 64) + "MB  afterTokenize=" + strconv.FormatFloat(mb(afterTok.heapAlloc), 'f', 1, 64) + "MB\n")
			report(t, "   scrolling: ", before, after, steps)
			runtime.KeepAlive(rig)
		})
	}
}

func TestMemBenchProfile(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	settings.SyntaxHighlightMaxMB = 100
	out := os.Getenv("MEMBENCH_OUT")
	if out == "" {
		t.Skip("set MEMBENCH_OUT to write heap profile")
	}
	wrap := os.Getenv("MEMBENCH_WRAP") != "0"
	minified := os.Getenv("MEMBENCH_MIN") == "1"
	gen := genPrettyJSON
	if minified {
		gen = genMinifiedJSON
	}
	body := gen(benchTarget)
	rig := newBenchRig(wrap, syntax.LangJSON)
	rig.resp.SetText(body)
	rig.req.SetText(body)
	settleTokens(t, rig.frameResp)
	settleTokens(t, rig.frameReq)

	const steps = 40
	scrollSweep(rig, &rig.resp.textCore, rig.frameResp, steps)
	scrollSweep(rig, &rig.req.textCore, rig.frameReq, steps)

	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	runtime.GC()
	if err := pprof.WriteHeapProfile(f); err != nil {
		t.Fatal(err)
	}
	m := sampleMem()
	os.Stdout.WriteString("profile written: heap=" + strconv.FormatFloat(mb(m.heapAlloc), 'f', 1, 64) + "MB heapSys=" + strconv.FormatFloat(mb(m.heapSys), 'f', 1, 64) + "MB sys=" + strconv.FormatFloat(mb(m.sys), 'f', 1, 64) + "MB\n")
	runtime.KeepAlive(rig)
}

func TestP7FindPanelMovesOffTheCurrentMatch(t *testing.T) {
	closeTop := func(body, query string) int {
		rig := newVStackRig()
		rig.size = image.Pt(430, 600)
		rig.tab.HeadersExpanded = false
		rig.tab.ReqEditor.SetText(body)
		rig.frames(3)
		rig.tab.ReqSearch.Editor.SetText(query)
		rig.tab.ReqSearchBtn.Click()
		rig.frames(5)
		if !rig.tab.ReqSearch.Open {
			t.Fatalf("setup: request search did not open")
		}
		box, ok := rig.hoverBox(&rig.tab.ReqSearch.CloseBtn, image.Rect(rig.size.X-80, rig.paneTop(), rig.size.X, rig.paneTop()+rig.paneH()), 4, 4)
		if !ok {
			t.Fatalf("setup: find panel close button not found")
		}
		return box.Min.Y
	}
	clear := closeTop("1\n2\n3\n4\n5\n6\n7\n8\n9 line with needle\n", "needle")
	covered := closeTop("say hello to the needle here\nsecond line\nthird line\n", "needle")
	if covered < clear+20 {
		t.Errorf("the find panel sits at y=%d over a first-line match (it sits at y=%d when the match is elsewhere): it covers the current match", covered, clear)
	}
}

func TestH6FindPanelKeepsKeyboardAndReturnsFocus(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.HeadersExpanded = false
	rig.tab.ReqEditor.SetText("alpha beta\nalpha gamma\nalpha delta\n")
	rig.frames(3)
	rig.tab.ReqSearch.Editor.SetText("alpha")
	rig.tab.ReqSearchBtn.Click()
	rig.frames(4)
	box := &rig.tab.ReqSearch
	if !rig.r.Source().Focused(&box.Editor) {
		t.Fatalf("setup: find field not focused after opening")
	}
	rig.r.Source().Execute(key.FocusCmd{})
	rig.frame()
	box.NextBtn.Click()
	rig.frames(3)
	if !rig.r.Source().Focused(&box.Editor) {
		t.Errorf("after clicking Next the find field lost the keyboard")
	}

	rig.focusTag(&rig.tab.ReqEditor)
	rig.pressKey(key.NameEscape, 0)
	if box.Open {
		t.Errorf("Esc with focus in the document did not close the open find panel")
	}

	rig.tab.ReqSearchBtn.Click()
	rig.frames(4)
	box.CloseBtn.Click()
	rig.frames(3)
	if box.Open {
		t.Fatalf("setup: close button did not close the panel")
	}
	if !rig.r.Source().Focused(&rig.tab.ReqEditor) {
		t.Errorf("closing the find panel did not return focus to the document editor")
	}
}

func TestH17TabIndentsAndShiftTabOutdents(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("one\ntwo\nthree\n")
	rig.focus()
	rig.v.selStart, rig.v.selEnd = 1, 6
	rig.frame()
	rig.pressKey(key.NameTab, 0)
	if got := rig.v.Text(); got != "\tone\n\ttwo\nthree\n" {
		t.Fatalf("Tab over a two-line selection gave %q, want both lines indented", got)
	}
	if s, e := rig.v.normSel(); s > 2 || e < 8 {
		t.Errorf("selection after indent = [%d,%d], want it to keep covering the indented lines", s, e)
	}
	rig.pressKey(key.NameTab, key.ModShift)
	if got := rig.v.Text(); got != "one\ntwo\nthree\n" {
		t.Fatalf("Shift+Tab over the indented lines gave %q, want them outdented", got)
	}
	rig.v.Undo()
	if got := rig.v.Text(); got != "\tone\n\ttwo\nthree\n" {
		t.Errorf("one undo after Shift+Tab gave %q, want the indented text back", got)
	}

	rig.v.SetText("  spaced\nplain")
	rig.v.selStart, rig.v.selEnd = 5, 5
	rig.frame()
	rig.pressKey(key.NameTab, key.ModShift)
	if got := rig.v.Text(); got != "spaced\nplain" {
		t.Errorf("Shift+Tab with the caret in a space-indented line gave %q, want the indent removed", got)
	}
	rig.v.selStart, rig.v.selEnd = 8, 8
	rig.frame()
	rig.pressKey(key.NameTab, key.ModShift)
	if got := rig.v.Text(); got != "spaced\nplain" {
		t.Errorf("Shift+Tab on an unindented line changed the text to %q", got)
	}
}

func TestC6FindPanelSwallowsClicksOnItsSurface(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.HeadersExpanded = false
	rig.tab.ReqEditor.SetText(strings.Repeat("some body text that fills the whole first lines of the editor pane\n", 12))
	rig.frames(3)
	rig.tab.ReqSearch.Editor.SetText("zzz")
	rig.tab.ReqSearchBtn.Click()
	rig.frames(4)
	closeBox, ok := rig.hoverBox(&rig.tab.ReqSearch.CloseBtn, image.Rect(rig.size.X-80, rig.paneTop(), rig.size.X, rig.paneTop()+rig.paneH()), 1, 2)
	if !ok {
		t.Fatalf("find panel not found")
	}
	rig.tab.ReqEditor.selStart, rig.tab.ReqEditor.selEnd = 0, 0
	rig.clickXY(closeBox.Max.X+2, (closeBox.Min.Y+closeBox.Max.Y)/2)
	if rig.tab.ReqEditor.selEnd != 0 || rig.r.Source().Focused(&rig.tab.ReqEditor) {
		t.Errorf("a click on the find panel's padding went through to the editor below (caret=%d focused=%v)", rig.tab.ReqEditor.selEnd, rig.r.Source().Focused(&rig.tab.ReqEditor))
	}
}

type chipRig struct {
	*editorKeyRig
	wrap bool
}

func (rig *chipRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(400, 300)),
		Now:         time.Now(),
		Source:      rig.r.Source(),
	}
	RequestEditorStyle{Viewer: rig.v, Shaper: rig.shaper, TextSize: unit.Sp(14), Wrap: rig.wrap}.Layout(gtx)
	rig.r.Frame(rig.ops)
}

func (rig *chipRig) hoveredChip(x, y int) (int, bool) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(-20, -20), Source: pointer.Mouse})
	rig.frame()
	widgets.GlobalVarHover = nil
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if h := widgets.GlobalVarHover; h != nil && h.Editor == rig.v {
		return h.Range.Start, true
	}
	return 0, false
}

func TestP4F19VarChipsDoNotOverlapAndWrapSegmentsAreHit(t *testing.T) {
	t.Cleanup(func() { widgets.GlobalVarHover = nil })
	for _, wrap := range []bool{false, true} {
		rig := &chipRig{editorKeyRig: newEditorKeyRig(), wrap: wrap}
		rig.v.SetText("{{first}}\n{{second}}\n")
		rig.frame()
		rig.frame()
		lineH := rig.v.chunkHeights[0]
		if lineH <= 4 {
			t.Fatalf("setup: line height %d", lineH)
		}
		if start, ok := rig.hoveredChip(6, lineH-1); !ok || start != 0 {
			t.Errorf("wrap=%v: the last pixel row of line 1 belongs to the chip at %d (hovered=%v), want the line's own chip at 0: adjacent chips overlap", wrap, start, ok)
		}
		if start, ok := rig.hoveredChip(6, lineH); !ok || start != 10 {
			t.Errorf("wrap=%v: the first pixel row of line 2 belongs to the chip at %d (hovered=%v), want 10", wrap, start, ok)
		}
	}

	rig := &chipRig{editorKeyRig: newEditorKeyRig(), wrap: true}
	body := "{{" + strings.Repeat("abcdefghijklmnopqrstuvwxyzabcd ", 4) + "}}"
	rig.v.SetText(body)
	rig.frame()
	rig.frame()
	lineH := rig.v.lastLineHeight
	gtx := layout.Context{Ops: rig.ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(400, 300))}
	glyphs := widgets.ShapeChunkForWrapInto(nil, rig.shaper, font.Font{}, unit.Sp(14), gtx, []byte(body), 400)
	endX, lastLine := widgets.CaretXYInWrap(glyphs, len(body))
	if lastLine < 1 || endX > 380 {
		t.Fatalf("setup: the variable must wrap and end before the viewport edge (line %d, x %d)", lastLine, endX)
	}
	if _, ok := rig.hoveredChip(10, lineH+lineH/2); !ok {
		t.Errorf("the second line of a wrapped {{var}} chip does not react to the pointer")
	}
	if _, ok := rig.hoveredChip(10, lineH/2); !ok {
		t.Errorf("the first line of a wrapped {{var}} chip does not react to the pointer")
	}
	if _, ok := rig.hoveredChip(10, lastLine*lineH+lineH/2); !ok {
		t.Errorf("the last line of a wrapped {{var}} chip does not react to the pointer")
	}
	if _, ok := rig.hoveredChip(endX+(400-endX)/2, lastLine*lineH+lineH/2); ok {
		t.Errorf("the room right of the chip's last glyph (x=%d, text ends at %d) belongs to the chip", endX+(400-endX)/2, endX)
	}
}

func TestP4C10ErrorDetailsButtonIsNotAChevron(t *testing.T) {
	for _, open := range []bool{false, true} {
		ic := errDetailsIcon(open)
		if ic == nil || ic == widgets.IconExpandMore || ic == widgets.IconExpandLess {
			t.Errorf("open=%v: the error-details button draws the same chevron as the pane collapse button next to it", open)
		}
	}
}

func TestP5M5EmptyNoWrapEditorWithLongHintHasNoScrollStrip(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	var r input.Router
	var ed widget.Editor
	ops := new(op.Ops)
	size := image.Pt(160, 40)
	hint := strings.Repeat("a very long placeholder ", 12)
	now := time.Unix(1700000000, 0)
	frame := func() {
		now = now.Add(16 * time.Millisecond)
		ops.Reset()
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
			Now:         now,
			Source:      r.Source(),
		}
		es := material.Editor(th, &ed, hint)
		es.TextSize = unit.Sp(12)
		layoutNoWrapEditor(gtx, es)
		r.Frame(ops)
	}
	strip := func() (other []int) {
		for y := 0; y < size.Y; y++ {
			for x := 2; x < size.X; x += 6 {
				r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
				frame()
				frame()
				if c := r.Cursor(); c != pointer.CursorText && c != pointer.CursorDefault {
					other = append(other, y)
					break
				}
			}
		}
		return other
	}
	frame()
	frame()
	if rows := strip(); len(rows) > 0 {
		t.Errorf("an empty no-wrap editor shows a horizontal scroll thumb (hand/resize cursor on rows %d..%d) sized for its placeholder", rows[0], rows[len(rows)-1])
	}
	r.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(40, 10), Source: pointer.Mouse, Scroll: f32.Pt(300, 0), Modifiers: 0})
	frame()
	frame()
	if x := widgets.GetEditorScrollX(&ed); x != 0 {
		t.Errorf("an empty no-wrap editor scrolled its placeholder sideways by %dpx", x)
	}
	ed.SetText(strings.Repeat("real text ", 40))
	frame()
	frame()
	if rows := strip(); len(rows) == 0 {
		t.Errorf("an editor with long text lost its horizontal scroll thumb")
	}
}

func TestFixGraphQLPaneHasLoadMoreAndErrorRow(t *testing.T) {
	rig := newGQLRig(image.Pt(900, 700))
	rig.tab.RespEditor.SetText("partial body\n")
	rig.tab.respSize = 1000
	rig.tab.respFile = "missing.tmp"
	rig.tab.previewLoaded.Store(13)
	rig.tab.PreviewEnabled = true
	rig.frames(3)
	area := image.Rect(100, rig.paneTop(), rig.size.X, rig.size.Y)
	if _, ok := rig.hoverBox(&rig.tab.LoadMoreBtn, area, 12, 4); !ok {
		t.Errorf("GraphQL response pane has no reachable Load more button for a partially loaded response")
	}
	rig.tab.respFile = ""
	rig.tab.Status = "Error: dial tcp 10.0.0.1:443: connectex: a very long failure description"
	rig.frames(3)
	if _, ok := rig.hoverBox(&rig.tab.ErrDetailsBtn, area, 6, 4); !ok {
		t.Errorf("GraphQL response pane has no reachable error-details toggle for a failed request")
	}
}

func TestCtrlRightKeepsCaretOnLine(t *testing.T) {
	body := "{\n    \"phoneNumber\": 123456789,\n\t\"force\": true\n}"
	rig := newEditorKeyRig()
	rig.v.SetText(body)

	valueStart := strings.Index(body, "123456789")
	lineEnd := strings.Index(body[valueStart:], "\n") + valueStart

	rig.focus()
	rig.v.selStart, rig.v.selEnd = valueStart, valueStart
	rig.pressKey(key.NameRightArrow, key.ModShortcut)

	caret := rig.v.selEnd
	if caret > lineEnd {
		t.Fatalf("Ctrl+Right jumped past the line break: caret=%d (%q), line ends at %d",
			caret, body[caret:min(caret+5, len(body))], lineEnd)
	}
	if caret <= valueStart {
		t.Fatalf("Ctrl+Right did not advance: caret=%d", caret)
	}

	rig.pressKey(key.NameRightArrow, key.ModShortcut)
	caret = rig.v.selEnd
	if want := strings.Index(body, "force"); caret != want {
		t.Fatalf("second Ctrl+Right: caret=%d (%q), want %d (start of \"force\")",
			caret, body[caret:min(caret+5, len(body))], want)
	}
}

func (rig *editorKeyRig) typeLikeWindow(s string) {
	start, end := rig.v.normSel()
	startRune := utf8.RuneCount(rig.v.text[:start])
	endRune := utf8.RuneCount(rig.v.text[:end])
	echo := startRune + utf8.RuneCountInString(s)
	rig.r.Queue(
		key.EditEvent{Range: key.Range{Start: startRune, End: endRune}, Text: s},
		key.SnippetEvent{Start: 0, End: echo},
		key.SelectionEvent{Start: echo, End: echo},
	)
	rig.frame()
}

func TestRequestEditorQuoteWrapIgnoresWindowSelectionEcho(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("test")
	rig.focus()
	rig.v.selStart, rig.v.selEnd = 0, 4
	rig.frame()

	rig.typeLikeWindow("\"")
	if got := rig.v.Text(); got != "\"test\"" {
		t.Fatalf("first quote: got %q", got)
	}
	if rig.v.selStart != 1 || rig.v.selEnd != 5 {
		t.Fatalf("selection must stay on the word despite the window's caret echo, got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}

	rig.typeLikeWindow("\"")
	if got := rig.v.Text(); got != "\"\"test\"\"" {
		t.Fatalf("second quote should wrap again, got %q", got)
	}
	if rig.v.selStart != 2 || rig.v.selEnd != 6 {
		t.Fatalf("selection after second wrap: got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}

	rig.typeLikeWindow("(")
	if got := rig.v.Text(); got != "\"\"(test)\"\"" {
		t.Fatalf("paren after quotes: got %q", got)
	}
}

func TestRequestEditorPlainTypingStillFollowsWindowSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("ab")
	rig.focus()
	rig.v.selStart, rig.v.selEnd = 2, 2
	rig.frame()

	rig.typeLikeWindow("c")
	if got := rig.v.Text(); got != "abc" {
		t.Fatalf("got %q", got)
	}
	if rig.v.selStart != 3 || rig.v.selEnd != 3 {
		t.Fatalf("caret after plain insert: got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}

	rig.r.Queue(key.SelectionEvent{Start: 1, End: 1})
	rig.frame()
	if rig.v.selStart != 1 || rig.v.selEnd != 1 {
		t.Fatalf("a later, unrelated selection event must still apply, got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}
}

func TestRequestEditorFocusMoveCollapsesSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("hello world")
	rig.focus()
	rig.v.selStart, rig.v.selEnd = 0, 5
	rig.frame()

	other := new(int)
	rig.r.Source().Execute(key.FocusCmd{Tag: other})
	rig.frame()
	rig.frame()

	if rig.v.selStart != rig.v.selEnd {
		t.Fatalf("selection must collapse when another widget takes focus, got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}
}

func TestRequestEditorWindowDeactivationKeepsSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("hello world")
	rig.focus()
	rig.v.selStart, rig.v.selEnd = 0, 5
	rig.frame()

	rig.r.Queue(key.FocusEvent{Focus: false})
	rig.frame()
	rig.r.Queue(key.FocusEvent{Focus: true})
	rig.frame()

	if rig.v.selStart != 0 || rig.v.selEnd != 5 {
		t.Fatalf("losing window focus must not drop the selection, got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}
}

func TestRequestEditorClosingBracketWrapsSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("test")
	rig.focus()
	rig.v.selStart, rig.v.selEnd = 0, 4
	rig.frame()

	rig.typeLikeWindow("\"")
	rig.typeLikeWindow("}")
	if got := rig.v.Text(); got != "\"{test}\"" {
		t.Fatalf("a closing bracket over a selection must wrap it, got %q", got)
	}
	if rig.v.selStart != 2 || rig.v.selEnd != 6 {
		t.Fatalf("selection after wrap: got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}
	rig.typeLikeWindow(")")
	rig.typeLikeWindow("]")
	rig.typeLikeWindow(">")
	if got := rig.v.Text(); got != "\"{([<test>])}\"" {
		t.Fatalf("closing chars must wrap like their openers, got %q", got)
	}
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestEditorSizeBytesAndSoftLimit(t *testing.T) {
	ed := NewRequestEditor()
	if ed.SizeBytes() != 0 {
		t.Errorf("SizeBytes() = %d, want 0", ed.SizeBytes())
	}
	if ed.IsOverSoftLimit() {
		t.Error("an empty editor must not be over the limit")
	}
	ed.SetText("héllo")
	if ed.SizeBytes() != len("héllo") {
		t.Errorf("SizeBytes() = %d, want the byte length %d", ed.SizeBytes(), len("héllo"))
	}
	if ed.IsOverSoftLimit() {
		t.Error("a small body must not be over the limit")
	}
}

func TestEditorSetTextRejectsOversize(t *testing.T) {
	ed := NewRequestEditor()
	ed.SetText("keep")
	big := strings.Repeat("x", RequestBodyMaxBytes+1)
	if ed.SetText(big) {
		t.Fatal("SetText must reject a body over 100 MB")
	}
	if ed.Text() != "keep" {
		t.Errorf("a rejected SetText must leave the old text: %q", ed.Text())
	}
	if ed.OversizeMsg() == "" {
		t.Error("a rejected SetText must explain itself")
	}
	ed.DismissOversize()
	if ed.OversizeMsg() != "" {
		t.Errorf("DismissOversize left %q", ed.OversizeMsg())
	}
}

func TestEditorLoadFromReader(t *testing.T) {
	ed := NewRequestEditor()
	if err := ed.LoadFromReader(strings.NewReader("line1\nline2\n")); err != nil {
		t.Fatalf("LoadFromReader: %v", err)
	}
	if ed.Text() != "line1\nline2\n" {
		t.Errorf("Text() = %q", ed.Text())
	}
	if ed.SizeBytes() != 12 {
		t.Errorf("SizeBytes() = %d, want 12", ed.SizeBytes())
	}
	if ed.OversizeMsg() != "" {
		t.Errorf("a successful load must clear the message, got %q", ed.OversizeMsg())
	}
	if got := len(ed.lineStarts); got != 3 {
		t.Errorf("line index = %d entries, want 3", got)
	}
}

func TestEditorLoadFromReaderEmpty(t *testing.T) {
	ed := NewRequestEditor()
	ed.SetText("previous")
	if err := ed.LoadFromReader(strings.NewReader("")); err != nil {
		t.Fatalf("LoadFromReader(empty): %v", err)
	}
	if ed.Text() != "" {
		t.Errorf("Text() = %q, want empty", ed.Text())
	}
}

func TestEditorLoadFromReaderPropagatesReadError(t *testing.T) {
	ed := NewRequestEditor()
	want := errors.New("disk on fire")
	err := ed.LoadFromReader(failingReader{err: want})
	if !errors.Is(err, want) {
		t.Errorf("LoadFromReader error = %v, want %v", err, want)
	}
	if !strings.Contains(ed.OversizeMsg(), "disk on fire") {
		t.Errorf("OversizeMsg = %q, want the read error surfaced", ed.OversizeMsg())
	}
}

func TestEditorLoadFromReaderResetsViewState(t *testing.T) {
	ed := NewRequestEditor()
	ed.SetText(strings.Repeat("abcdef\n", 50))
	ed.SetCaret(3, 9)
	ed.SetScrollY(40)
	if err := ed.LoadFromReader(strings.NewReader("fresh")); err != nil {
		t.Fatalf("LoadFromReader: %v", err)
	}
	if ed.GetScrollY() != 0 {
		t.Errorf("GetScrollY() = %d, want 0 after a load", ed.GetScrollY())
	}
	if ed.SelectedText() != "" {
		t.Errorf("SelectedText() = %q, want the selection cleared", ed.SelectedText())
	}
}

func TestEditorLoadFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "body.json")
	if err := os.WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ed := NewRequestEditor()
	if err := ed.LoadFromFile(path); err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}
	if ed.Text() != `{"a":1}` {
		t.Errorf("Text() = %q", ed.Text())
	}
	if ed.OversizeMsg() != "" {
		t.Errorf("OversizeMsg = %q, want empty", ed.OversizeMsg())
	}
}

func TestEditorLoadFromFileMissing(t *testing.T) {
	ed := NewRequestEditor()
	ed.SetText("keep")
	err := ed.LoadFromFile(filepath.Join(t.TempDir(), "nope.txt"))
	if err == nil {
		t.Fatal("LoadFromFile must fail for a missing path")
	}
	if !strings.HasPrefix(ed.OversizeMsg(), "Load failed: ") {
		t.Errorf("OversizeMsg = %q, want a 'Load failed' message", ed.OversizeMsg())
	}
	if ed.Text() != "keep" {
		t.Errorf("a failed load must leave the old text: %q", ed.Text())
	}
}

func TestEditorLoadFromFileUnreadableDirectory(t *testing.T) {
	dir := t.TempDir()
	ed := NewRequestEditor()
	if err := ed.LoadFromFile(dir); err == nil {
		t.Error("LoadFromFile must fail when handed a directory")
	}
	if ed.OversizeMsg() == "" {
		t.Error("a directory load failure must be reported")
	}
}

func TestErrBodyTooLargeMessage(t *testing.T) {
	if errBodyTooLarge.Error() == "" {
		t.Error("errBodyTooLarge must carry a message")
	}
	if !errors.Is(errBodyTooLarge, errBodyTooLarge) {
		t.Error("errBodyTooLarge must compare equal to itself")
	}
}

func TestEditorAppend(t *testing.T) {
	ed := NewRequestEditor()
	if !ed.Append("") {
		t.Error("appending an empty string must succeed")
	}
	if ed.SizeBytes() != 0 {
		t.Errorf("SizeBytes() = %d after an empty append", ed.SizeBytes())
	}

	if !ed.Append("a\nb") {
		t.Fatal("Append failed")
	}
	if !ed.Append("c\nd\n") {
		t.Fatal("second Append failed")
	}
	if ed.Text() != "a\nbc\nd\n" {
		t.Errorf("Text() = %q, want %q", ed.Text(), "a\nbc\nd\n")
	}
	if got := len(ed.lineStarts); got != 4 {
		t.Errorf("line index = %d entries, want 4 for %q", got, ed.Text())
	}
}

func TestEditorAppendKeepsLineIndexConsistent(t *testing.T) {
	ed := NewRequestEditor()
	ed.SetText("one\ntwo")
	ed.Append("\nthree\nfour")

	built := NewRequestEditor()
	built.SetText(ed.Text())
	if len(ed.lineStarts) != len(built.lineStarts) {
		t.Fatalf("appended line index = %v, want %v (same text loaded whole)", ed.lineStarts, built.lineStarts)
	}
	for i := range ed.lineStarts {
		if ed.lineStarts[i] != built.lineStarts[i] {
			t.Fatalf("appended line index = %v, want %v", ed.lineStarts, built.lineStarts)
		}
	}
}

func TestEditorAppendRejectsOverflow(t *testing.T) {
	ed := NewRequestEditor()
	ed.SetText(strings.Repeat("x", 64))
	stub := ed.SizeBytes()
	huge := strings.Repeat("y", RequestBodyMaxBytes)
	if ed.Append(huge) {
		t.Fatal("Append must refuse to cross the 100 MB ceiling")
	}
	if ed.SizeBytes() != stub {
		t.Errorf("a rejected Append must not grow the buffer: %d -> %d", stub, ed.SizeBytes())
	}
	if !strings.Contains(ed.OversizeMsg(), "Append rejected") {
		t.Errorf("OversizeMsg = %q, want an append-rejected message", ed.OversizeMsg())
	}
}

func TestEditorLoadFromReaderRejectsOversizeStream(t *testing.T) {
	ed := NewRequestEditor()
	ed.SetText("keep")
	r := io.LimitReader(zeroReader{}, int64(RequestBodyMaxBytes)+1)
	err := ed.LoadFromReader(r)
	if !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("LoadFromReader error = %v, want errBodyTooLarge", err)
	}
	if !strings.Contains(ed.OversizeMsg(), "exceeds 100 MB") {
		t.Errorf("OversizeMsg = %q", ed.OversizeMsg())
	}
	if ed.Text() != "keep" {
		t.Errorf("a rejected stream load must leave the old text: %q", ed.Text())
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'z'
	}
	return len(p), nil
}

func TestZeroValueEditor_TypingIsRendered(t *testing.T) {
	v := &RequestEditor{}
	v.Insert(0, "a")
	if len(v.lineStarts) == 0 {
		t.Fatalf("lineStarts empty after typing into a fresh editor: text=%q would never render", v.text)
	}
	s, e := v.lineBounds(0)
	if got := string(v.text[s:e]); got != "a" {
		t.Fatalf("line 0 does not cover typed text: got %q, want %q", got, "a")
	}
}

func TestRequestEditorQuoteWrapsSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "hello world"})
	rig.frame()

	rig.v.selStart = 6
	rig.v.selEnd = 11

	rig.r.Queue(key.EditEvent{Text: "\""})
	rig.frame()

	if got := rig.v.Text(); got != "hello \"world\"" {
		t.Fatalf("quote should wrap selection, got %q", got)
	}
	if rig.v.selStart != 7 || rig.v.selEnd != 12 {
		t.Fatalf("selection should stay on the wrapped word, got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}
}

func TestRequestEditorQuoteWrapsBackwardSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "hello world"})
	rig.frame()

	rig.v.selStart = 11
	rig.v.selEnd = 6

	rig.r.Queue(key.EditEvent{Text: "\""})
	rig.frame()

	if got := rig.v.Text(); got != "hello \"world\"" {
		t.Fatalf("quote should wrap a right-to-left selection, got %q", got)
	}
	if rig.v.selStart != 12 || rig.v.selEnd != 7 {
		t.Fatalf("selection should stay on the wrapped word and keep its direction, got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}
}

func TestRequestEditorBracketWrapsSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "abc"})
	rig.frame()
	rig.v.selStart = 0
	rig.v.selEnd = 3

	rig.r.Queue(key.EditEvent{Text: "("})
	rig.frame()
	if got := rig.v.Text(); got != "(abc)" {
		t.Fatalf("paren should wrap selection, got %q", got)
	}
}

func TestRequestEditorWrapUndoIsSingleStep(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "abc"})
	rig.frame()
	rig.v.selStart = 0
	rig.v.selEnd = 3

	rig.r.Queue(key.EditEvent{Text: "["})
	rig.frame()
	if got := rig.v.Text(); got != "[abc]" {
		t.Fatalf("setup: got %q", got)
	}

	rig.pressKey("Z", key.ModShortcut)
	if got := rig.v.Text(); got != "abc" {
		t.Fatalf("single undo should revert the wrap, got %q", got)
	}
}

func TestRequestEditorTypingWithoutSelectionUnchanged(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "ab"})
	rig.frame()
	rig.v.selStart = 2
	rig.v.selEnd = 2

	rig.r.Queue(key.EditEvent{Text: "\""})
	rig.frame()
	if got := rig.v.Text(); got != "ab\"" {
		t.Fatalf("typing a quote with no selection should insert a single quote, got %q", got)
	}
}

func TestRequestEditorNonPairReplacesSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "hello"})
	rig.frame()
	rig.v.selStart = 0
	rig.v.selEnd = 5

	rig.r.Queue(key.EditEvent{Text: "x"})
	rig.frame()
	if got := rig.v.Text(); got != "x" {
		t.Fatalf("a non-pair char should replace the selection, got %q", got)
	}
}

func validateLineStarts(t *testing.T, v *RequestEditor) {
	t.Helper()
	want := []int{0}
	for i := 0; i < len(v.text); i++ {
		if v.text[i] == '\n' {
			want = append(want, i+1)
		}
	}
	have := make(map[int]struct{}, len(v.lineStarts))
	for _, s := range v.lineStarts {
		have[s] = struct{}{}
	}
	for _, w := range want {
		if _, ok := have[w]; !ok {
			t.Errorf("lineStarts missing entry %d after edit (have=%v, text=%q)", w, v.lineStarts, string(v.text))
			return
		}
	}
}

func TestRequestEditorInsert(t *testing.T) {
	v := NewRequestEditor()

	v.Insert(0, "hello")
	if v.Text() != "hello" {
		t.Fatalf("after Insert(0, hello) got %q", v.Text())
	}
	validateLineStarts(t, v)

	v.Insert(5, " world")
	if v.Text() != "hello world" {
		t.Fatalf("after Insert(5, ' world') got %q", v.Text())
	}

	v.Insert(5, ",")
	if v.Text() != "hello, world" {
		t.Fatalf("after Insert(5, ',') got %q", v.Text())
	}
	validateLineStarts(t, v)

	v.Insert(0, "a\nb\n")
	if v.Text() != "a\nb\nhello, world" {
		t.Fatalf("after multi-line insert got %q", v.Text())
	}
	validateLineStarts(t, v)
}

func TestRequestEditorDeleteRange(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("hello, world")

	v.DeleteRange(5, 7)
	if v.Text() != "helloworld" {
		t.Fatalf("after DeleteRange(5,7) got %q", v.Text())
	}
	validateLineStarts(t, v)

	v.SetText("first\nsecond\nthird")
	v.DeleteRange(3, 9)
	if v.Text() != "firond\nthird" {
		t.Fatalf("after cross-line delete got %q", v.Text())
	}
	validateLineStarts(t, v)
}

func TestRequestEditorReplace(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("foo bar baz")

	v.Replace(4, 7, "QUX")
	if v.Text() != "foo QUX baz" {
		t.Fatalf("after Replace got %q", v.Text())
	}
	validateLineStarts(t, v)

	v.Replace(3, 8, "")
	if v.Text() != "foobaz" {
		t.Fatalf("after Replace with empty got %q", v.Text())
	}
	validateLineStarts(t, v)
}

func TestRequestEditorUndoRedo(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("base")

	v.Insert(4, " text")
	if v.Text() != "base text" {
		t.Fatalf("setup failed: %q", v.Text())
	}

	if !v.Undo() || v.Text() != "base" {
		t.Fatalf("Undo failed; got %q", v.Text())
	}
	if !v.Redo() || v.Text() != "base text" {
		t.Fatalf("Redo failed; got %q", v.Text())
	}

	v.Replace(0, 4, "REPLACED")
	if v.Text() != "REPLACED text" {
		t.Fatalf("Replace setup failed: %q", v.Text())
	}
	if !v.Undo() || v.Text() != "base text" {
		t.Fatalf("Undo across Replace failed; got %q", v.Text())
	}
	if !v.Redo() || v.Text() != "REPLACED text" {
		t.Fatalf("Redo across Replace failed; got %q", v.Text())
	}

	v.SetText("fresh")
	if v.Undo() {
		t.Fatalf("Undo should have nothing to do after SetText")
	}
}

func TestRequestEditorOverLimit(t *testing.T) {
	v := NewRequestEditor()
	huge := strings.Repeat("a", RequestBodyMaxBytes+1)
	if v.SetText(huge) {
		t.Fatalf("SetText should reject input larger than RequestBodyMaxBytes")
	}
	if len(v.text) != 0 {
		t.Fatalf("buffer should remain empty after rejected SetText, got %d bytes", len(v.text))
	}

	v.SetText(strings.Repeat("a", RequestBodyMaxBytes-10))
	v.Insert(0, strings.Repeat("b", 100))
	if len(v.text) != RequestBodyMaxBytes-10 {
		t.Fatalf("Insert past limit should be a no-op, got %d", len(v.text))
	}
}

func TestRequestEditorUndoGrouping(t *testing.T) {
	v := NewRequestEditor()
	for i, c := range "hello" {
		v.Insert(i, string(c))
	}
	if v.Text() != "hello" {
		t.Fatalf("setup: %q", v.Text())
	}
	if got := len(v.undoStack); got != 1 {
		t.Fatalf("expected 5 inserts to merge into 1 undo step, got %d", got)
	}
	if !v.Undo() {
		t.Fatalf("Undo failed")
	}
	if v.Text() != "" {
		t.Fatalf("after one Undo expected empty, got %q", v.Text())
	}

	v.SetText("")
	v.Insert(0, "a")
	v.Insert(1, "b")
	v.Insert(2, " ")
	v.Insert(3, "c")
	if got := len(v.undoStack); got != 3 {
		t.Fatalf("expected 3 steps (ab | space | c), got %d (stack=%v)", got, v.undoStack)
	}

	v.SetText("abcd")
	v.selStart, v.selEnd = 4, 4
	v.DeleteRange(3, 4)
	v.DeleteRange(2, 3)
	v.DeleteRange(1, 2)
	if got := len(v.undoStack); got != 1 {
		t.Fatalf("expected 3 backspaces to merge, got %d", got)
	}
	if !v.Undo() {
		t.Fatalf("Undo backspace chain failed")
	}
	if v.Text() != "abcd" {
		t.Fatalf("after Undo expected 'abcd', got %q", v.Text())
	}
}

func TestRequestEditorChangedFlag(t *testing.T) {
	v := NewRequestEditor()
	if v.Changed() {
		t.Fatalf("fresh editor should not report Changed()")
	}
	v.Insert(0, "x")
	if !v.Changed() {
		t.Fatalf("Changed() should be true after Insert")
	}
	if v.Changed() {
		t.Fatalf("Changed() should reset to false after read")
	}
	v.DeleteRange(0, 1)
	if !v.Changed() {
		t.Fatalf("Changed() should be true after DeleteRange")
	}
}

func TestRequestEditorUnicodeInsertDelete(t *testing.T) {
	v := NewRequestEditor()

	v.Insert(0, "Привет, мир!")
	if v.Text() != "Привет, мир!" {
		t.Errorf("unicode insert: got %q", v.Text())
	}

	v.Insert(v.Len(), "\n🚀 emoji")
	if !strings.Contains(v.Text(), "🚀") {
		t.Errorf("emoji insert missing: %q", v.Text())
	}
	if len(v.lineStarts) < 2 {
		t.Errorf("expected lineStarts > 1 after newline insert, got %v", v.lineStarts)
	}

	v.Insert(0, "Hello ")
	if !strings.HasPrefix(v.Text(), "Hello Привет") {
		t.Errorf("prefix insert: %q", v.Text())
	}
}

func TestRequestEditorASCIIFlagInvalidatesOnUnicodeInsert(t *testing.T) {
	v := NewRequestEditor()
	v.Insert(0, "plain ascii")
	if !v.isASCIIOnly() {
		t.Errorf("expected asciiOnly=true after ASCII insert")
	}
	if v.byteToRune(5) != 5 {
		t.Errorf("byteToRune fast-path for ASCII broken")
	}

	v.Insert(v.Len(), " 🚀")
	if v.isASCIIOnly() {
		t.Errorf("expected asciiOnly=false after emoji insert")
	}

	want := 11 + 1 + 1
	if v.byteToRune(v.Len()) != want {
		t.Errorf("byteToRune after emoji: got %d, want %d", v.byteToRune(v.Len()), want)
	}
}

func TestRequestEditorTotalRunesCacheUnicode(t *testing.T) {
	v := NewRequestEditor()
	v.Insert(0, "abc")
	if v.totalRunes() != 3 {
		t.Errorf("ascii total runes: got %d", v.totalRunes())
	}

	v.Insert(v.Len(), "🚀")
	if v.totalRunes() != 4 {
		t.Errorf("after emoji append: got %d, want 4", v.totalRunes())
	}

	v.DeleteRange(0, 3)
	if v.totalRunes() != 1 {
		t.Errorf("after delete ascii prefix: got %d, want 1", v.totalRunes())
	}

	v.Insert(v.Len(), "👨‍👩‍👧‍👦")
	want := 1 + 7
	if v.totalRunes() != want {
		t.Errorf("after family emoji: got %d, want %d", v.totalRunes(), want)
	}
}

func TestRequestEditorLineStartsUnicode(t *testing.T) {
	v := NewRequestEditor()
	v.Insert(0, "строка1\nстрока2\nстрока3")
	if len(v.lineStarts) != 3 {
		t.Errorf("expected 3 lineStarts, got %v", v.lineStarts)
	}
	validateLineStarts(t, v)

	v.Insert(0, "\n")
	if len(v.lineStarts) != 4 {
		t.Errorf("expected 4 lineStarts after prepending newline, got %v", v.lineStarts)
	}
	validateLineStarts(t, v)

	v.DeleteRange(0, 1)
	if len(v.lineStarts) != 3 {
		t.Errorf("expected 3 lineStarts after removing newline, got %v", v.lineStarts)
	}
	validateLineStarts(t, v)

	emojiLine := "🚀 emoji line"
	v.Insert(v.Len(), "\n"+emojiLine)
	if !strings.HasSuffix(v.Text(), emojiLine) {
		t.Errorf("expected suffix %q in %q", emojiLine, v.Text())
	}
	validateLineStarts(t, v)
}

func TestRequestEditorRandomInsertDelete(t *testing.T) {
	v := NewRequestEditor()
	v.Insert(0, "abcdef")

	v.Insert(3, "Х")
	v.Insert(v.Len(), "\n🔥тест")
	v.Insert(2, "  ")
	v.DeleteRange(0, 1)

	totalBytes := 0
	totalRunes := 0
	for i := 0; i < len(v.text); {
		_, sz := decodeOne(v.text[i:])
		if sz < 1 {
			sz = 1
		}
		i += sz
		totalRunes++
		totalBytes = i
	}
	if totalBytes != len(v.text) {
		t.Errorf("byte count mismatch: %d vs %d", totalBytes, len(v.text))
	}
	if v.totalRunes() != totalRunes {
		t.Errorf("rune count mismatch: cached %d vs computed %d", v.totalRunes(), totalRunes)
	}
}

func tokensSnapshot(v *RequestEditor) []syntax.Token {
	out := make([]syntax.Token, len(v.tokens))
	copy(out, v.tokens)
	return out
}

func setTokens(v *RequestEditor, toks []syntax.Token) {
	v.tokens = append(v.tokens[:0], toks...)
	v.tokensLang = syntax.LangJSON
	v.tokensTxt = len(v.text)
	v.tokensDirty = false
}

func TestShiftTokens_InsertBeforeAllTokens(t *testing.T) {
	v := NewRequestEditor()
	v.SetText(`"hello"`)
	setTokens(v, []syntax.Token{{Start: 0, Len: uint16(7 - (0)), Kind: syntax.TokString}})

	v.Insert(0, "X")
	if v.Text() != `X"hello"` {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 1, Len: uint16(8 - (1)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after insert at 0:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_InsertAtTokenEndDoesNotExtend(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abc")
	setTokens(v, []syntax.Token{{Start: 0, Len: uint16(3 - (0)), Kind: syntax.TokString}})

	v.Insert(3, "X")
	if v.Text() != "abcX" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 0, Len: uint16(3 - (0)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after insert at End boundary:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_InsertAtTokenStartPushesToken(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abc")
	setTokens(v, []syntax.Token{{Start: 0, Len: uint16(3 - (0)), Kind: syntax.TokString}})

	v.Insert(0, " ")
	if v.Text() != " abc" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 1, Len: uint16(4 - (1)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after insert at Start:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_InsertInsideTokenExtends(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("hello")
	setTokens(v, []syntax.Token{{Start: 0, Len: uint16(5 - (0)), Kind: syntax.TokKeyword}})

	v.Insert(2, "XY")
	if v.Text() != "heXYllo" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 0, Len: uint16(7 - (0)), Kind: syntax.TokKeyword}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after insert inside token:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_InsertBetweenTwoTokens(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("AA BB")
	setTokens(v, []syntax.Token{
		{Start: 0, Len: uint16(2 - (0)), Kind: syntax.TokKeyword},
		{Start: 3, Len: uint16(5 - (3)), Kind: syntax.TokKeyword},
	})

	v.Insert(2, "X")
	if v.Text() != "AAX BB" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{
		{Start: 0, Len: uint16(2 - (0)), Kind: syntax.TokKeyword},
		{Start: 4, Len: uint16(6 - (4)), Kind: syntax.TokKeyword},
	}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after between-tokens insert:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_DeleteEntirelyAfterToken(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abc def")
	setTokens(v, []syntax.Token{{Start: 0, Len: uint16(3 - (0)), Kind: syntax.TokString}})

	v.DeleteRange(4, 7)
	if v.Text() != "abc " {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 0, Len: uint16(3 - (0)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after delete-after-token:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_DeleteEntirelyBeforeToken(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abc def")
	setTokens(v, []syntax.Token{{Start: 4, Len: uint16(7 - (4)), Kind: syntax.TokString}})

	v.DeleteRange(0, 4)
	if v.Text() != "def" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 0, Len: uint16(3 - (0)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after delete-before-token:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_DeleteInsideTokenShrinks(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abcdef")
	setTokens(v, []syntax.Token{{Start: 0, Len: uint16(6 - (0)), Kind: syntax.TokString}})

	v.DeleteRange(2, 4)
	if v.Text() != "abef" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 0, Len: uint16(4 - (0)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after inside-token delete:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_DeleteFullyContainsToken(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("aaXXbb")
	setTokens(v, []syntax.Token{
		{Start: 0, Len: uint16(2 - (0)), Kind: syntax.TokKeyword},
		{Start: 2, Len: uint16(4 - (2)), Kind: syntax.TokString},
		{Start: 4, Len: uint16(6 - (4)), Kind: syntax.TokKeyword},
	})

	v.DeleteRange(2, 4)
	if v.Text() != "aabb" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{
		{Start: 0, Len: uint16(2 - (0)), Kind: syntax.TokKeyword},
		{Start: 2, Len: uint16(4 - (2)), Kind: syntax.TokKeyword},
	}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after delete that contains token:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_DeleteSpanningPartialToken(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abcDEFGHIjkl")
	setTokens(v, []syntax.Token{{Start: 3, Len: uint16(9 - (3)), Kind: syntax.TokString}})

	v.DeleteRange(5, 12)
	if v.Text() != "abcDE" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 3, Len: uint16(5 - (3)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after partial-tail delete:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_DeleteSpanningTokenLeftEdge(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abcDEFGHIjkl")
	setTokens(v, []syntax.Token{{Start: 3, Len: uint16(9 - (3)), Kind: syntax.TokString}})

	v.DeleteRange(0, 5)
	if v.Text() != "FGHIjkl" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{{Start: 0, Len: uint16(4 - (0)), Kind: syntax.TokString}}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after partial-head delete:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestShiftTokens_NoOpWhenNoTokens(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("abc")
	v.Insert(1, "X")
	if len(v.tokens) != 0 {
		t.Fatalf("expected no tokens, got %+v", v.tokens)
	}
	v.DeleteRange(0, 1)
	if len(v.tokens) != 0 {
		t.Fatalf("expected no tokens, got %+v", v.tokens)
	}
}

func TestShiftTokens_ReplaceShiftsCorrectly(t *testing.T) {
	v := NewRequestEditor()
	v.SetText("aa bb cc")
	setTokens(v, []syntax.Token{
		{Start: 0, Len: uint16(2 - (0)), Kind: syntax.TokKeyword},
		{Start: 3, Len: uint16(5 - (3)), Kind: syntax.TokKeyword},
		{Start: 6, Len: uint16(8 - (6)), Kind: syntax.TokKeyword},
	})

	v.Replace(2, 6, "X")
	if v.Text() != "aaXcc" {
		t.Fatalf("text: %q", v.Text())
	}
	want := []syntax.Token{
		{Start: 0, Len: uint16(2 - (0)), Kind: syntax.TokKeyword},
		{Start: 3, Len: uint16(5 - (3)), Kind: syntax.TokKeyword},
	}
	if got := tokensSnapshot(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens after Replace:\n  got  %+v\n  want %+v", got, want)
	}
}

func TestSpansAfterInsert_PreservesTrailingColor(t *testing.T) {
	v := NewRequestEditor()
	v.SetText(`{"name":"hello"}`)
	v.tokens = syntax.Tokenize(syntax.LangJSON, v.text)
	v.tokensLang = syntax.LangJSON
	v.tokensTxt = len(v.text)
	v.tokensDirty = false

	var helloTok *syntax.Token
	for i := range v.tokens {
		if v.tokens[i].Kind == syntax.TokString && v.tokens[i].Start == 8 {
			helloTok = &v.tokens[i]
			break
		}
	}
	if helloTok == nil || helloTok.End() != 15 {
		t.Fatalf("setup tokenization changed: tokens=%+v", v.tokens)
	}

	v.Insert(3, "X")
	if v.Text() != `{"nXame":"hello"}` {
		t.Fatalf("text after insert: %q", v.Text())
	}

	var got *syntax.Token
	for i := range v.tokens {
		if v.tokens[i].Kind == syntax.TokString && v.tokens[i].Start == 9 {
			got = &v.tokens[i]
			break
		}
	}
	if got == nil {
		t.Fatalf("could not find shifted hello token; tokens=%+v", v.tokens)
	}
	if got.End() != 16 {
		t.Fatalf("hello token End should be 16 (covers \"hello\" in new text), got %d", got.End())
	}
	if v.text[got.End()-1] != '"' {
		t.Fatalf("expected closing quote at byte End-1, got %q (text=%q)",
			v.text[got.End()-1], v.Text())
	}
}

type editorKeyRig struct {
	r      input.Router
	ops    *op.Ops
	shaper *text.Shaper
	v      *RequestEditor
	noWrap bool
}

func newEditorKeyRig() *editorKeyRig {
	return &editorKeyRig{
		ops:    new(op.Ops),
		shaper: material.NewTheme().Shaper,
		v:      NewRequestEditor(),
	}
}

func (rig *editorKeyRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(400, 300)),
		Now:         time.Now(),
		Source:      rig.r.Source(),
	}
	RequestEditorStyle{
		Viewer:   rig.v,
		Shaper:   rig.shaper,
		TextSize: unit.Sp(14),
		Wrap:     !rig.noWrap,
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
}

func (rig *editorKeyRig) focus() {
	rig.frame()
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(10, 10), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Release, Position: f32.Pt(10, 10), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
	)
	rig.frame()
}

func (rig *editorKeyRig) pressKey(name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rig.frame()
}

func TestRequestEditorCtrlZKeyUndo(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("base")
	rig.v.Replace(4, 4, " text")
	if got := rig.v.Text(); got != "base text" {
		t.Fatalf("setup: got %q", got)
	}

	rig.focus()
	rig.pressKey("Z", key.ModShortcut)

	if got := rig.v.Text(); got != "base" {
		t.Fatalf("Ctrl+Z should undo to %q, got %q", "base", got)
	}
}

func TestRequestEditorCtrlYKeyRedo(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("base")
	rig.v.Replace(4, 4, " text")

	rig.focus()
	rig.pressKey("Z", key.ModShortcut)
	if got := rig.v.Text(); got != "base" {
		t.Fatalf("Ctrl+Z should undo to %q, got %q", "base", got)
	}

	rig.pressKey("Y", key.ModShortcut)
	if got := rig.v.Text(); got != "base text" {
		t.Fatalf("Ctrl+Y should redo to %q, got %q", "base text", got)
	}
}

func TestRequestEditorCtrlShiftZKeyRedo(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("base")
	rig.v.Replace(4, 4, " text")

	rig.focus()
	rig.pressKey("Z", key.ModShortcut)
	if got := rig.v.Text(); got != "base" {
		t.Fatalf("Ctrl+Z should undo to %q, got %q", "base", got)
	}

	rig.pressKey("Z", key.ModShortcut|key.ModShift)
	if got := rig.v.Text(); got != "base text" {
		t.Fatalf("Ctrl+Shift+Z should redo to %q, got %q", "base text", got)
	}
}

func TestRequestEditorTypeThenCtrlZ(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("base")
	rig.focus()
	before := rig.v.Text()

	rig.r.Queue(key.EditEvent{Text: " typed"})
	rig.frame()
	if rig.v.Text() == before {
		t.Fatalf("typing via EditEvent had no effect; still %q", before)
	}

	rig.pressKey("Z", key.ModShortcut)
	if got := rig.v.Text(); got != before {
		t.Fatalf("Ctrl+Z after typing should undo to %q, got %q", before, got)
	}
}

func TestRequestEditorCtrlBackspaceDeletesWord(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "hello world"})
	rig.frame()
	if got := rig.v.Text(); got != "hello world" {
		t.Fatalf("setup: got %q", got)
	}

	rig.pressKey(key.NameDeleteBackward, key.ModShortcut)
	if got := rig.v.Text(); got != "hello " {
		t.Fatalf("Ctrl+Backspace should delete trailing word, got %q", got)
	}
}

func TestRequestEditorCtrlDeleteDeletesForwardWord(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "hello world"})
	rig.frame()

	rig.v.selStart = 0
	rig.v.selEnd = 0
	rig.pressKey(key.NameDeleteForward, key.ModShortcut)
	if got := rig.v.Text(); got != "world" {
		t.Fatalf("Ctrl+Delete should delete the leading word and separator, got %q", got)
	}
}

func TestRequestEditorPlainBackspaceStillDeletesChar(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()

	rig.r.Queue(key.EditEvent{Text: "hello"})
	rig.frame()

	rig.pressKey(key.NameDeleteBackward, 0)
	if got := rig.v.Text(); got != "hell" {
		t.Fatalf("plain Backspace should delete a single char, got %q", got)
	}
}

func TestBytesIndexAndTwoBraces(t *testing.T) {
	if got := bytesIndex([]byte("abc"), ""); got != 0 {
		t.Errorf("empty needle should return 0, got %d", got)
	}
	if got := bytesIndex([]byte("hello"), "ll"); got != 2 {
		t.Errorf("bytesIndex = %d, want 2", got)
	}
	if got := bytesIndex([]byte("hello"), "zz"); got != -1 {
		t.Errorf("missing needle should return -1, got %d", got)
	}
	if bytesContainsTwoBraces([]byte("{")) {
		t.Error("a single brace is not a variable opener")
	}
	if bytesContainsTwoBraces([]byte("{a{b")) {
		t.Error("non-adjacent braces are not a variable opener")
	}
	if !bytesContainsTwoBraces([]byte("x{{y")) {
		t.Error("adjacent braces should be detected")
	}
}

func TestEditor_SetCaretClampsAndScrolls(t *testing.T) {
	var v RequestEditor
	v.SetText(strings.Repeat("line\n", 200))

	v.SetCaret(-5, -9)
	if s, e := v.Selection(); s != 0 || e != 0 {
		t.Errorf("negative offsets must clamp to 0, got (%d,%d)", s, e)
	}

	v.SetCaret(1<<20, 1<<20)
	s, e := v.Selection()
	if s != v.Len() || e != v.Len() {
		t.Errorf("offsets past the end must clamp to len, got (%d,%d) len=%d", s, e, v.Len())
	}

	reveal := func(lineH, innerH int) {
		v.applyReveal(layout.Context{}, fixed.I(8), lineH, 200, innerH, false)
	}

	v.scrollY = 999
	v.SetCaret(10, 10)
	reveal(0, 100)
	if v.scrollY != 999 {
		t.Error("with no measured line height the viewport must not move")
	}

	v.lastViewportH = 100
	v.SetCaret(v.Len(), v.Len())
	reveal(20, 100)
	if v.scrollY <= 0 {
		t.Errorf("scrolling to the end should produce a positive offset, got %d", v.scrollY)
	}

	v.lastViewportH = 0
	v.SetCaret(0, 0)
	reveal(20, 0)
	if v.scrollY != 0 {
		t.Errorf("scrolling to offset 0 should land at 0, got %d", v.scrollY)
	}
}

func TestEditor_ReplaceRangeAndClamp(t *testing.T) {
	var v RequestEditor
	v.SetText("hello world")

	if !v.Replace(6, 11, "there") {
		t.Fatal("Replace should succeed")
	}
	if v.Text() != "hello there" {
		t.Fatalf("after replace = %q", v.Text())
	}

	if !v.Replace(11, 6, "!") {
		t.Fatal("reversed range should be normalized and succeed")
	}
	if v.Text() != "hello !" {
		t.Fatalf("after reversed replace = %q", v.Text())
	}

	if !v.Replace(-5, 100, "reset") {
		t.Fatal("out-of-range bounds should clamp and succeed")
	}
	if v.Text() != "reset" {
		t.Fatalf("after clamped replace = %q", v.Text())
	}

	if !v.Replace(0, 0, "") {
		t.Fatal("an empty no-op replace should return true")
	}
}

func TestEditor_ReplaceRejectsOversize(t *testing.T) {
	var v RequestEditor
	v.SetText("x")
	huge := strings.Repeat("a", RequestBodyMaxBytes+10)
	if v.Replace(0, 1, huge) {
		t.Fatal("a replacement over the size limit must be rejected")
	}
	if v.Text() != "x" {
		t.Fatalf("rejected replace must not mutate the buffer, got len %d", v.Len())
	}
	if v.oversizeMsg == "" {
		t.Error("an oversize rejection should set a user message")
	}
}

func TestAutoSurroundPair(t *testing.T) {
	pairs := map[string][2]string{
		"(": {"(", ")"}, "[": {"[", "]"}, "{": {"{", "}"}, "<": {"<", ">"},
		")": {"(", ")"}, "]": {"[", "]"}, "}": {"{", "}"}, ">": {"<", ">"},
		"\"": {"\"", "\""}, "'": {"'", "'"}, "`": {"`", "`"},
	}
	for in, want := range pairs {
		o, c, ok := autoSurroundPair(in)
		if !ok || o != want[0] || c != want[1] {
			t.Errorf("autoSurroundPair(%q) = (%q,%q,%v), want (%q,%q,true)", in, o, c, ok, want[0], want[1])
		}
	}
	for _, in := range []string{"a", "", "ab", "-"} {
		if _, _, ok := autoSurroundPair(in); ok {
			t.Errorf("autoSurroundPair(%q) should not surround", in)
		}
	}
}

func TestCountRunesBetween(t *testing.T) {
	text := []byte("héllo")
	if got := countRunesBetween(text, 3, 3); got != 0 {
		t.Errorf("equal bounds = %d, want 0", got)
	}
	if got := countRunesBetween(text, 5, 2); got != 0 {
		t.Errorf("reversed bounds = %d, want 0", got)
	}
	if got := countRunesBetween(text, 0, len(text)); got != 5 {
		t.Errorf("full range = %d, want 5 runes", got)
	}
	if got := countRunesBetween(text, 0, 999); got != 5 {
		t.Errorf("past-end bound should clamp, got %d", got)
	}
}

func TestEditor_ByteToRuneASCIIAndUnicode(t *testing.T) {
	var a RequestEditor
	a.SetText("abcdef")
	if got := a.byteToRune(3); got != 3 {
		t.Errorf("ascii byteToRune(3) = %d, want 3", got)
	}
	if got := a.byteToRune(100); got != 6 {
		t.Errorf("ascii byteToRune past end should clamp to len, got %d", got)
	}

	var u RequestEditor
	u.SetText("héllo")
	if got := u.byteToRune(len("hé")); got != 2 {
		t.Errorf("unicode byteToRune after 'hé' = %d, want 2 runes", got)
	}
}

func TestEditor_ShiftRangesInsertAndDelete(t *testing.T) {
	var v RequestEditor
	v.SetText("0123456789")
	v.selStart, v.selEnd = 4, 7
	v.highlightStart, v.highlightEnd = 5, 8

	v.shiftRanges(3, 2)
	if v.selStart != 6 || v.selEnd != 9 {
		t.Errorf("insert shift sel = (%d,%d), want (6,9)", v.selStart, v.selEnd)
	}
	if v.highlightStart != 7 || v.highlightEnd != 10 {
		t.Errorf("insert shift highlight = (%d,%d), want (7,10)", v.highlightStart, v.highlightEnd)
	}

	var d RequestEditor
	d.SetText("0123456789")
	d.selStart, d.selEnd = 2, 9
	d.shiftRanges(8, -3)
	if d.selStart != 2 {
		t.Errorf("offset before the deleted [5,8) should be unchanged, got %d", d.selStart)
	}
	if d.selEnd != 6 {
		t.Errorf("offset after the cut should move left by 3, got %d", d.selEnd)
	}

	var c RequestEditor
	c.SetText("0123456789")
	c.selStart, c.selEnd = 6, 9
	c.shiftRanges(8, -3)
	if c.selStart != 5 {
		t.Errorf("an offset inside the deleted range should collapse to its start (5), got %d", c.selStart)
	}
	if c.selEnd != 6 {
		t.Errorf("offset after the cut should move left by 3, got %d", c.selEnd)
	}
}

func TestEditorInsertWorks(t *testing.T) {
	var ed widget.Editor
	ed.Insert("hello")
	if ed.Text() != "hello" {
		t.Errorf("expected hello, got %q", ed.Text())
	}
}

func decodeOne(b []byte) (rune, int) {
	if len(b) == 0 {
		return 0, 0
	}
	if b[0] < 0x80 {
		return rune(b[0]), 1
	}
	r, sz := decodeRune(b)
	if sz == 0 {
		sz = 1
	}
	return r, sz
}

func decodeRune(b []byte) (rune, int) {
	type t struct {
		r rune
		s int
	}
	res := func() t {
		switch {
		case len(b) < 1:
			return t{0, 0}
		case b[0] < 0x80:
			return t{rune(b[0]), 1}
		case b[0]&0xE0 == 0xC0 && len(b) >= 2:
			return t{rune(b[0]&0x1F)<<6 | rune(b[1]&0x3F), 2}
		case b[0]&0xF0 == 0xE0 && len(b) >= 3:
			return t{rune(b[0]&0x0F)<<12 | rune(b[1]&0x3F)<<6 | rune(b[2]&0x3F), 3}
		case b[0]&0xF8 == 0xF0 && len(b) >= 4:
			return t{rune(b[0]&0x07)<<18 | rune(b[1]&0x3F)<<12 | rune(b[2]&0x3F)<<6 | rune(b[3]&0x3F), 4}
		}
		return t{0xFFFD, 1}
	}()
	return res.r, res.s
}

func scratchGtx(ops *op.Ops) layout.Context {
	return layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(600, 400)),
		Now:         time.Unix(1700000000, 0),
	}
}

func scratchBody() string {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		io.WriteString(&b, strings.Repeat("w", 3+i*11)+strings.Repeat(".il ", i%5)+"\n")
	}
	return b.String()
}

func scratchSetup(v *textCore) (layout.Context, *text.Shaper, font.Font) {
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	fnt := font.Font{Typeface: "Go Mono"}
	v.layoutShaper, v.layoutFont, v.layoutSize = shaper, fnt, unit.Sp(13)
	v.lastLineHeight = 16
	return scratchGtx(new(op.Ops)), shaper, fnt
}

func TestScratchBuffersIndependentEditor(t *testing.T) {
	e := NewRequestEditor()
	e.SetText(scratchBody())
	gtx, shaper, fnt := scratchSetup(&e.textCore)

	const paintLine = 45
	s0, e0 := e.lineStarts[paintLine], e.lineStarts[paintLine+1]
	e.paintScratch = widgets.ShapeChunkForWrapInto(e.paintScratch, shaper, fnt, e.layoutSize,
		gtx, e.text[s0:e0], 300)
	painted := e.paintScratch
	if len(painted) < 100 {
		t.Fatalf("paint path produced %d glyphs, expected a long line", len(painted))
	}
	before := append([]widgets.WrapGlyph(nil), painted...)

	for line := 0; line < 15; line++ {
		s, en := e.lineStarts[line], e.lineStarts[line+1]
		e.wrapCaretXY(line, s, en, s+7, gtx, 300)
		e.wrapByteAt(line, s, en, 55, 0, gtx, 300)
	}

	for i := range painted {
		if painted[i] != before[i] {
			t.Fatalf("hit-test overwrote painted glyph %d of %d", i, len(painted))
		}
	}
}

func TestSearchScroll_EditorWrapOn(t *testing.T) {
	rig := newSearchEditorRig(prettyJSON(120), true)
	rig.frame()
	rig.frame()
	rig.search("item-0090")
	rig.report(t, "editor wrap-on, first match")
}

func TestSearchScroll_BeforeFirstLayout(t *testing.T) {
	rig := newSearchRig(prettyJSON(200), true)
	rig.search("item-0150")
	rig.frame()
	rig.frame()
	rig.report(t, "search issued before first layout")
}

func (t *RequestTab) drainAppendText() string {
	var sb strings.Builder
	for {
		select {
		case c := <-t.appendChan:
			sb.WriteString(c.text)
		default:
			return sb.String()
		}
	}
}

func TestWSPingButtonWithoutConnectionReportsError(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	rig.frame()
	s.PingBtn.Click()
	rig.frame()
	rig.frame()
	msgs := wsMessages(s)
	if len(msgs) != 1 || msgs[0].Error != "Not connected" {
		t.Errorf("messages = %+v, want a single 'Not connected' error", msgs)
	}
}

func TestWSLayoutCollapsedSectionsAndSizes(t *testing.T) {
	sizes := []image.Point{{X: 1400, Y: 900}, {X: 700, Y: 500}, {X: 380, Y: 300}}
	for _, sz := range sizes {
		rig := newWSRig()
		rig.size = sz
		s := rig.tab.EnsureWS()
		s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("x")})
		s.Selected = 0
		for _, collapse := range []bool{false, true} {
			s.HeadersCollapsed = collapse
			s.ComposeCollapsed = collapse
			s.MessagesCollapsed = collapse
			for i := 0; i < 2; i++ {
				rig.frame()
			}
		}
	}
}

func (rig *editorKeyRig) caretX() int {
	return colPx(rig.v.lastCharAdv, rig.v.columnAt(rig.v.selEnd))
}

func (rig *editorKeyRig) caretOnScreen() bool {
	x := rig.caretX()
	return x >= rig.v.scrollX && x <= rig.v.scrollX+rig.v.layoutInnerW
}

func newNoWrapLongLineRig(t *testing.T, cols int) *editorKeyRig {
	t.Helper()
	rig := newEditorKeyRig()
	rig.noWrap = true
	rig.v.SetText("MMMMM\n" + strings.Repeat("M", cols) + "\nMMMMM")
	rig.focus()
	rig.frame()
	if rig.v.maxLineWidth <= rig.v.layoutInnerW {
		t.Fatalf("setup: the long line (%d px) does not overflow the %d px viewport", rig.v.maxLineWidth, rig.v.layoutInnerW)
	}
	return rig
}

func TestRequestEditorNoWrapEditKeepsHorizontalScroll(t *testing.T) {
	const cols = 500
	rig := newNoWrapLongLineRig(t, cols)
	end := len("MMMMM\n") + cols
	rig.v.selStart, rig.v.selEnd = end, end
	rig.v.scrollX = rig.v.maxLineWidth - rig.v.layoutInnerW
	rig.frame()
	before := rig.v.scrollX
	if before <= 0 || !rig.caretOnScreen() {
		t.Fatalf("setup: scrollX=%d caretOnScreen=%v", before, rig.caretOnScreen())
	}

	rig.typeLikeWindow("M")
	rig.frame()
	rig.frame()
	if rig.v.scrollX < before {
		t.Errorf("typing at the end of a long line moved the view from x=%d to x=%d", before, rig.v.scrollX)
	}
	if !rig.caretOnScreen() {
		t.Errorf("after typing the caret (x=%d) is outside the view [%d,%d]", rig.caretX(), rig.v.scrollX, rig.v.scrollX+rig.v.layoutInnerW)
	}

	rig.pressKey(key.NameDeleteBackward, 0)
	rig.frame()
	if rig.v.scrollX <= 0 || !rig.caretOnScreen() {
		t.Errorf("after Backspace scrollX=%d caretOnScreen=%v", rig.v.scrollX, rig.caretOnScreen())
	}

	rig.pressKey("Z", key.ModShortcut)
	rig.frame()
	if rig.v.scrollX <= 0 || !rig.caretOnScreen() {
		t.Errorf("after undo scrollX=%d caretOnScreen=%v", rig.v.scrollX, rig.caretOnScreen())
	}
}

func TestRequestEditorNoWrapEditOutsideLayoutKeepsHorizontalScroll(t *testing.T) {
	const cols = 500
	rig := newNoWrapLongLineRig(t, cols)
	end := len("MMMMM\n") + cols
	rig.v.selStart, rig.v.selEnd = end, end
	rig.v.scrollX = rig.v.maxLineWidth - rig.v.layoutInnerW
	rig.frame()
	before := rig.v.scrollX

	rig.v.Insert(end, "M")
	rig.frame()
	rig.frame()
	if rig.v.scrollX < before {
		t.Errorf("an edit applied between frames moved the view from x=%d to x=%d", before, rig.v.scrollX)
	}
}

func TestRequestEditorNoWrapCaretKeysScrollHorizontally(t *testing.T) {
	const cols = 500
	rig := newNoWrapLongLineRig(t, cols)
	start := len("MMMMM\n")
	rig.v.selStart, rig.v.selEnd = start, start
	rig.frame()
	if rig.v.scrollX != 0 {
		t.Fatalf("setup: scrollX=%d", rig.v.scrollX)
	}
	rig.pressKey(key.NameEnd, 0)
	rig.frame()
	if rig.v.selEnd != start+cols {
		t.Fatalf("setup: End moved the caret to %d, want %d", rig.v.selEnd, start+cols)
	}
	if !rig.caretOnScreen() {
		t.Errorf("End moved the caret to x=%d but the view stayed at [%d,%d]", rig.caretX(), rig.v.scrollX, rig.v.scrollX+rig.v.layoutInnerW)
	}
	rig.pressKey(key.NameHome, 0)
	rig.frame()
	if !rig.caretOnScreen() {
		t.Errorf("Home moved the caret to x=%d but the view stayed at [%d,%d]", rig.caretX(), rig.v.scrollX, rig.v.scrollX+rig.v.layoutInnerW)
	}
}

func TestRequestEditorNoWrapWidthShrinksAfterLongLineIsDeleted(t *testing.T) {
	const cols = 500
	rig := newNoWrapLongLineRig(t, cols)
	start := len("MMMMM\n")
	rig.v.DeleteRange(start, start+cols)
	rig.v.selStart, rig.v.selEnd = start, start
	rig.frame()
	rig.frame()
	if rig.v.scrollX != 0 {
		t.Errorf("scrollX=%d after the long line was removed", rig.v.scrollX)
	}
	if rig.v.maxLineWidth > rig.v.layoutInnerW {
		t.Errorf("maxLineWidth=%d still reports the removed long line (viewport %d)", rig.v.maxLineWidth, rig.v.layoutInnerW)
	}
}

func (rig *editorKeyRig) paste(t *testing.T, s string) {
	t.Helper()
	rig.pressKey("V", key.ModShortcut)
	if !rig.r.ClipboardRequested() {
		t.Fatal("Ctrl+V did not request the clipboard")
	}
	rig.r.Queue(transfer.DataEvent{
		Type: "application/text",
		Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(s)) },
	})
	rig.frame()
}

func TestRequestEditorPasteNormalizesCRLF(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()
	rig.paste(t, "abc\r\ndef\rghi\n")
	if got := rig.v.Text(); got != "abc\ndef\nghi\n" {
		t.Fatalf("pasted text = %q, want line breaks normalised to \\n", got)
	}
	if rig.v.selEnd != len("abc\ndef\nghi\n") || rig.v.selStart != rig.v.selEnd {
		t.Errorf("caret after paste = [%d,%d], want the end of the pasted text", rig.v.selStart, rig.v.selEnd)
	}

	rig.v.selStart, rig.v.selEnd = 4, 4
	rig.pressKey(key.NameLeftArrow, 0)
	rig.typeLikeWindow("X")
	if got := rig.v.Text(); got != "abcX\ndef\nghi\n" {
		t.Errorf("typing after Left from the start of line 2 gave %q", got)
	}
}

func TestRequestEditorPasteIntoCRLFDocumentKeepsItsLineEndings(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("a\r\nb")
	rig.focus()
	end := len("a\r\nb")
	rig.v.selStart, rig.v.selEnd = end, end
	rig.paste(t, "\nc\r\nd")
	if got := rig.v.Text(); got != "a\r\nb\r\nc\r\nd" {
		t.Errorf("paste into a CRLF document gave %q, want uniform \\r\\n endings", got)
	}
	rig.pressKey(key.NameReturn, 0)
	if got := rig.v.Text(); got != "a\r\nb\r\nc\r\nd\r\n" {
		t.Errorf("Enter in a CRLF document gave %q", got)
	}
	if strings.Contains(strings.ReplaceAll(rig.v.Text(), "\r\n", ""), "\r") {
		t.Errorf("a lone \\r is left in %q", rig.v.Text())
	}
}

func TestRequestEditorCaretSkipsCRLFPair(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("abc\r\ndef")
	rig.focus()
	second := len("abc\r\n")

	rig.v.selStart, rig.v.selEnd = second, second
	rig.pressKey(key.NameLeftArrow, 0)
	if rig.v.selEnd != 3 {
		t.Fatalf("Left from the start of line 2 put the caret at %d, want 3 (before \\r\\n)", rig.v.selEnd)
	}
	rig.pressKey(key.NameRightArrow, 0)
	if rig.v.selEnd != second {
		t.Fatalf("Right from the end of line 1 put the caret at %d, want %d (after \\r\\n)", rig.v.selEnd, second)
	}

	rig.pressKey(key.NameLeftArrow, 0)
	rig.typeLikeWindow("X")
	if got := rig.v.Text(); got != "abcX\r\ndef" {
		t.Fatalf("typing at the end of line 1 gave %q", got)
	}

	second = len("abcX\r\n")
	rig.v.selStart, rig.v.selEnd = second, second
	rig.pressKey(key.NameDeleteBackward, 0)
	if got := rig.v.Text(); got != "abcXdef" {
		t.Fatalf("Backspace at the start of line 2 gave %q, want the whole \\r\\n removed", got)
	}

	rig.v.SetText("abc\r\ndef")
	rig.frame()
	rig.v.selStart, rig.v.selEnd = 3, 3
	rig.pressKey(key.NameDeleteForward, 0)
	if got := rig.v.Text(); got != "abcdef" {
		t.Fatalf("Delete at the end of line 1 gave %q, want the whole \\r\\n removed", got)
	}

	rig.v.SetText("abc\r\ndef")
	rig.frame()
	rig.r.Queue(key.SelectionEvent{Start: 4, End: 4})
	rig.frame()
	if rig.v.selEnd == 4 {
		t.Errorf("a selection event put the caret between \\r and \\n")
	}
}

func TestRequestEditorIMECompositionReplacesRange(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()
	rig.r.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "n"},
		key.SnippetEvent{Start: 0, End: 1},
		key.SelectionEvent{Start: 1, End: 1},
	)
	rig.frame()
	rig.r.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 1}, Text: "ni"},
		key.SnippetEvent{Start: 0, End: 2},
		key.SelectionEvent{Start: 2, End: 2},
	)
	rig.frame()
	if got := rig.v.Text(); got != "ni" {
		t.Fatalf("composition update gave %q, want %q", got, "ni")
	}
	rig.r.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 2}, Text: "你"},
		key.SnippetEvent{Start: 0, End: 1},
		key.SelectionEvent{Start: 1, End: 1},
	)
	rig.frame()
	if got := rig.v.Text(); got != "你" {
		t.Fatalf("composition result gave %q, want %q", got, "你")
	}
	if rig.v.selStart != len("你") || rig.v.selEnd != len("你") {
		t.Errorf("caret after the composition = [%d,%d], want %d", rig.v.selStart, rig.v.selEnd, len("你"))
	}
}

func TestRequestEditorIMECompositionInsideText(t *testing.T) {
	rig := newEditorKeyRig()
	rig.v.SetText("aяb")
	rig.focus()
	rig.v.selStart, rig.v.selEnd = len("aя"), len("aя")
	rig.frame()
	rig.typeLikeWindow("k")
	rig.r.Queue(
		key.EditEvent{Range: key.Range{Start: 2, End: 3}, Text: "か"},
		key.SnippetEvent{Start: 0, End: 4},
		key.SelectionEvent{Start: 3, End: 3},
	)
	rig.frame()
	if got := rig.v.Text(); got != "aяかb" {
		t.Fatalf("composition inside text gave %q, want %q", got, "aяかb")
	}
	rig.r.Queue(
		key.EditEvent{Range: key.Range{Start: 2, End: 3}, Text: ""},
		key.SelectionEvent{Start: 2, End: 2},
	)
	rig.frame()
	if got := rig.v.Text(); got != "aяb" {
		t.Fatalf("cancelling the composition gave %q, want %q", got, "aяb")
	}
}

func TestRequestEditorEditEventWithStaleRangeUsesOwnSelection(t *testing.T) {
	rig := newEditorKeyRig()
	rig.focus()
	rig.typeLikeWindow("hello world")
	rig.v.selStart, rig.v.selEnd = 0, 5
	rig.frame()
	rig.r.Queue(key.EditEvent{Range: key.Range{Start: 11, End: 11}, Text: "x"})
	rig.frame()
	if got := rig.v.Text(); got != "x world" {
		t.Errorf("a plain insert replaced %q, want the editor's own selection replaced (\"x world\")", got)
	}
}
