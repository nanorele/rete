package workspace

import (
	"image"
	"io"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/pkg/ws"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
	"golang.org/x/image/math/fixed"
)

func TestP4N7WSAndGraphQLHeaderLabelsToggle(t *testing.T) {
	labelX := 4 + 1 + 6 + 6
	t.Run("ws", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		rig.frames(3)
		area := image.Rect(rig.size.X-60, rig.paneTop(), rig.size.X, rig.size.Y)
		for _, c := range []struct {
			name string
			btn  *widget.Clickable
			flag *bool
		}{
			{"Compose", &s.ComposeCollapseBtn, &s.ComposeCollapsed},
			{"Headers", &s.HeadersCollapseBtn, &s.HeadersCollapsed},
			{"Connection", &s.OptionsBtn, &s.OptionsExpanded},
			{"messages status", &s.MessagesCollapseBtn, &s.MessagesCollapsed},
		} {
			chev := rig.locate(t, c.name+" chevron", c.btn, area, 2, 2)
			if cur := rig.cursorAt(labelX, chev.Y); cur != pointer.CursorPointer {
				t.Errorf("%s: cursor over the header label is %v, want the hand", c.name, cur)
			}
			was := *c.flag
			rig.clickXY(labelX, chev.Y)
			rig.frames(2)
			if *c.flag == was {
				t.Errorf("%s: a click on the header label did not toggle the section", c.name)
			}
		}
	})
	t.Run("graphql", func(t *testing.T) {
		rig := newGQLRig(image.Pt(1000, 700))
		rig.frames(3)
		area := image.Rect(rig.size.X-60, rig.paneTop(), rig.size.X, rig.size.Y)
		chev := rig.locate(t, "Headers chevron", &rig.tab.ViewGeneratedBtn, area, 2, 2)
		was := rig.tab.HeadersExpanded
		rig.clickXY(labelX, chev.Y)
		rig.frames(2)
		if rig.tab.HeadersExpanded == was {
			t.Errorf("a click on the GraphQL Headers label did not toggle the list")
		}
	})
}

func p5TabBand(rig *vstackRig) image.Rectangle {
	return image.Rect(0, rig.paneTop()+10, 360, rig.paneTop()+24)
}

func TestP5W1GraphQLActiveSubTabAndChevronTogglePane(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubCookies {
		t.Fatalf("setup: Cookies not selected (sub=%d expanded=%v)", rig.tab.ReqSubTab, rig.tab.HeadersExpanded)
	}
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	if rig.tab.HeadersExpanded {
		t.Errorf("a click on the active sub-tab label did not collapse the pane")
	}
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubAuth {
		t.Errorf("a click on another sub-tab of a collapsed pane must select and expand it (sub=%d expanded=%v)", rig.tab.ReqSubTab, rig.tab.HeadersExpanded)
	}
	chev, ok := rig.p5Find(&rig.tab.ViewGeneratedBtn, p5BtnBand(rig))
	if !ok {
		t.Fatalf("no collapse chevron")
	}
	rig.clickXY(chev.X, chev.Y)
	rig.frames(2)
	if rig.tab.HeadersExpanded {
		t.Errorf("the chevron did not collapse the pane")
	}
	rig.clickXY(chev.X, chev.Y)
	rig.frames(2)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubAuth {
		t.Errorf("the chevron did not expand the pane back on Auth (sub=%d expanded=%v)", rig.tab.ReqSubTab, rig.tab.HeadersExpanded)
	}
}

func TestFixWSComposerWrapToggle(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	text := strings.Repeat("word ", 400)
	s.ComposerEditor.SetText(text)
	rig.frames(3)
	caretY := func() float32 {
		s.ComposerEditor.SetCaret(len(text), len(text))
		rig.frames(3)
		return s.ComposerEditor.CaretCoords().Y
	}
	wrapped := caretY()
	s.ComposerEditor.SetCaret(0, 0)
	rig.frames(2)
	s.ComposerWrapBtn.Click()
	rig.frames(3)
	if s.ComposerWrap {
		t.Fatalf("setup: the wrap flag should be off after the click")
	}
	unwrapped := caretY()
	if !(unwrapped < wrapped-8) {
		t.Errorf("caret at the end of a 2000-char line sits at y=%.0f with wrap on and y=%.0f with wrap off: the Wrap button changes nothing", wrapped, unwrapped)
	}
}

func TestFixSearchSpansCapped(t *testing.T) {
	rig := newSearchRig(strings.Repeat("aaaa\n", 600000), false)
	rig.box.Editor.SetText("a")
	rig.box.Open = true
	rig.box.invalidate()
	rig.box.refresh(rig.target(), rig.target().Text(), true)
	if n := len(rig.box.spans); n > 100000 {
		t.Errorf("a 1-character query over a 3 MB document collected %d match spans, want a cap of at most 100000", n)
	}
}

func TestFixSearchDoesNotCopyDocument(t *testing.T) {
	rig := newSearchRig(strings.Repeat("lower case line of text\n", (16<<20)/24), false)
	rig.box.Editor.SetText("zzz")
	gtx := rig.gtx()
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	rig.box.Toggle(gtx, rig.target())
	runtime.ReadMemStats(&b)
	if got := b.TotalAlloc - a.TotalAlloc; got > 2<<20 {
		t.Errorf("opening search on a 16 MB document allocated %d MB, want < 2 MB (the document is copied per query)", got>>20)
	}
}

func TestFixBackgroundWSTabDoesNotInvalidate(t *testing.T) {
	wsRig := newWSVRig()
	wsRig.frames(2)
	s := wsRig.tab.EnsureWS()
	if s.notify == nil {
		t.Fatalf("setup: the debouncer should exist after a frame")
	}
	other := newVStackRig()
	other.frames(2)
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte("bg")})
	armed := s.notify.armed.Load()
	time.Sleep(40 * time.Millisecond)
	if armed {
		t.Errorf("a message arriving in a WS tab that is not the one on screen scheduled a window redraw")
	}

	wsRig.frames(2)
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte("fg")})
	armed = s.notify.armed.Load()
	time.Sleep(40 * time.Millisecond)
	if !armed {
		t.Errorf("a message arriving in the visible WS tab must still schedule a redraw")
	}
}

func TestFixSearchShortcutIgnoredWhenViewerHidden(t *testing.T) {
	run := newRunnerRig()
	run.frames(3)
	run.frameWithSearchShortcut()
	run.frames(2)
	if run.tab.RespSearch.Open {
		t.Errorf("Ctrl+F in runner mode opened the response search over the runner panel")
	}

	col := newVStackRig()
	col.tab.RespBodyCollapsed = true
	col.frames(3)
	col.frameWithSearchShortcut()
	col.frames(2)
	if col.tab.RespSearch.Open {
		t.Errorf("Ctrl+F with the response pane collapsed opened a search panel that cannot be seen")
	}
}

func TestFixSearchStartsNearViewport(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 600; i++ {
		if i == 5 || i == 400 {
			b.WriteString("needle here\n")
		} else {
			b.WriteString("plain line of text\n")
		}
	}
	rig := newSearchRig(b.String(), false)
	rig.frame()
	rig.v.SetScrollY(rig.v.lastLineHeight * 300)
	rig.frame()
	rig.box.Editor.SetText("needle")
	rig.box.Toggle(rig.gtx(), rig.target())
	rig.frame()
	cur, total := rig.box.Position()
	if total != 2 || cur != 2 {
		t.Errorf("search opened with line 300 at the top of the viewport: current match = %d/%d, want 2/2 (the first match at or below the viewport)", cur, total)
	}
}

func TestSearchShiftEnterGoesToPreviousMatch(t *testing.T) {
	rig := newSearchRig("needle one\nplain\nneedle two\nplain\nneedle three\n", false)
	th := rig.theme()
	frame := func() {
		gtx := rig.gtx()
		rig.box.Process(gtx, rig.target())
		ResponseViewerStyle{Viewer: rig.v, Shaper: rig.shaper, TextSize: unit.Sp(13), Padding: rig.pad}.Layout(gtx)
		SearchOverlay(gtx, th, rig.box)
		rig.r.Frame(rig.ops)
	}
	frame()
	rig.box.Editor.SetText("needle")
	rig.box.Toggle(rig.gtx(), rig.target())
	frame()
	frame()
	frame()
	if cur, total := rig.box.Position(); total != 3 || cur != 1 {
		t.Fatalf("setup: position %d/%d, want 1/3", cur, total)
	}
	rig.r.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShift, State: key.Press})
	frame()
	frame()
	if got := rig.box.Editor.Text(); got != "needle" {
		t.Errorf("Shift+Enter changed the query to %q", got)
	}
	if cur, total := rig.box.Position(); total != 3 || cur != 3 {
		t.Errorf("Shift+Enter must go to the previous match (3/3 from 1/3), got %d/%d", cur, total)
	}
}

func TestFormPartKindToggleKeepsFile(t *testing.T) {
	rig := newVStackRig()
	rig.tab.BodyType = model.BodyFormData
	part := NewFormPart("avatar", "", model.FormPartFile, "C:\\stub\\a.png", 99)
	rig.tab.FormParts = []*FormDataPart{part}
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	part.KindBtn.Click()
	rig.frame()
	rig.frame()
	if part.Kind != model.FormPartText {
		t.Fatalf("first toggle must switch to text, got %v", part.Kind)
	}
	part.KindBtn.Click()
	rig.frame()
	rig.frame()
	if part.Kind != model.FormPartFile {
		t.Fatalf("second toggle must switch back to file, got %v", part.Kind)
	}
	if part.FilePath != "C:\\stub\\a.png" || part.FileSize != 99 {
		t.Errorf("chosen file must survive text/file round-trip: path %q size %d", part.FilePath, part.FileSize)
	}
}

func TestPerformSearch_RegexSpecialChars(t *testing.T) {
	tab := NewRequestTab("t")
	tab.RespEditor.SetText("price: $5.00 + $3.00 = $8.00")
	tab.invalidateSearchCache()
	tab.RespSearch.Editor.SetText("$5.00")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if len(tab.RespSearch.spans) != 1 {
		t.Errorf("expected literal dollar match, got %d", len(tab.RespSearch.spans))
	}

	tab.RespSearch.Editor.SetText(".00")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if len(tab.RespSearch.spans) != 3 {
		t.Errorf("expected literal '.00' to find 3, got %d", len(tab.RespSearch.spans))
	}
}

func TestPerformSearch_OverlappingNoDuplicate(t *testing.T) {
	tab := NewRequestTab("t")
	tab.RespEditor.SetText("aaaa")
	tab.invalidateSearchCache()
	tab.RespSearch.Editor.SetText("aa")
	tab.RespSearch.recompute(tab.RespEditor.Text())

	if len(tab.RespSearch.spans) != 2 {
		t.Errorf("expected 2 non-overlapping matches, got %d: %v", len(tab.RespSearch.spans), tab.RespSearch.spans)
	}
}

func TestSearchNavigate_DirZero(t *testing.T) {
	tab := NewRequestTab("t")
	tab.RespEditor.SetText("hello hello")
	tab.RespSearch.Editor.SetText("hello")
	tab.invalidateSearchCache()
	tab.RespSearch.recompute(tab.RespEditor.Text())
	tab.RespSearch.current = 0
	tab.RespSearch.navigate(0, tab.RespEditor)
	if tab.RespSearch.current != 0 {
		t.Errorf("dir=0 should stay at 0, got %d", tab.RespSearch.current)
	}
}

func TestFoldForSearch_Empty(t *testing.T) {
	if foldForSearch("") != "" {
		t.Errorf("empty should stay empty")
	}
	if foldForSearch("ASCII") != "ascii" {
		t.Errorf("ASCII conversion failed")
	}
	if foldForSearch("\x00\x01\x7F") != "\x00\x01\x7F" {
		t.Errorf("control chars should be unchanged")
	}
}

func TestGraphQLHeaderToggleAndAddButtons(t *testing.T) {
	rig := newGQLRig(image.Pt(1200, 700))
	rig.tab.HeadersExpanded = true
	rig.frame()

	before := len(rig.tab.Headers)
	rig.tab.AddHeaderBtn.Click()
	rig.frame()
	rig.frame()
	if len(rig.tab.Headers) <= before {
		t.Errorf("Add header = %d rows, want more than %d", len(rig.tab.Headers), before)
	}

	rig.tab.ViewGeneratedBtn.Click()
	rig.frame()
	rig.frame()
	if rig.tab.HeadersExpanded {
		t.Error("the toggle must collapse the headers area")
	}
	rig.tab.ViewGeneratedBtn.Click()
	rig.frame()
	rig.frame()
	if !rig.tab.HeadersExpanded {
		t.Error("the toggle must expand the headers area again")
	}
}

func TestHeadersToggleWhileAllCollapsedRehugs(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.HeadersAbsHeight = 120
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	rig.tab.RespCollapseBtn.Click()
	rig.frame()
	rig.frame()
	hugged := rig.paneH()
	if want := rig.tab.stackedReqPaneMinPx(rig.gtx()); !near(hugged, want, 4) {
		t.Fatalf("setup: collapsed request should hug: %d, want ~%d", hugged, want)
	}

	rig.tab.ViewGeneratedBtn.Click()
	rig.frame()
	rig.frame()
	opened := rig.paneH()
	if want := rig.tab.stackedReqPaneMinPx(rig.gtx()); !near(opened, want, 4) {
		t.Errorf("opening headers must grow the pane exactly to the headers min: %d, want ~%d", opened, want)
	}

	rig.tab.ViewGeneratedBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.paneH(); !near(got, hugged, 4) {
		t.Errorf("hiding headers must re-hug the collapsed request pane: %d, want ~%d", got, hugged)
	}
}

func TestFoldForSearch_PreservesByteLength(t *testing.T) {
	for _, s := range []string{
		"Hello World",
		"ПРИВЕТ Мир",
		"Grüße, Straße",
		"ΑΘΗΝΑ",
		"İstanbul KELVIN K",
		"🚀 emoji ЖЖ",
		"",
	} {
		if got := foldForSearch(s); len(got) != len(s) {
			t.Errorf("foldForSearch(%q) changed byte length: %d -> %d", s, len(s), len(got))
		}
	}
}

func TestSearch_CaseInsensitiveCyrillic(t *testing.T) {
	tab := NewRequestTab("t")
	tab.RespEditor.SetText(`{"имя": "Привет", "город": "МОСКВА", "note": "привет again"}`)

	for _, q := range []string{"привет", "ПРИВЕТ", "ПрИвЕт"} {
		tab.RespSearch.Editor.SetText(q)
		tab.invalidateSearchCache()
		tab.RespSearch.recompute(tab.RespEditor.Text())
		if got := len(tab.RespSearch.spans); got != 2 {
			t.Errorf("query %q: expected 2 matches, got %d", q, got)
		}
		for _, m := range tab.RespSearch.spans {
			if !strings.EqualFold(tab.RespEditor.Text()[m.start:m.end], q) {
				t.Errorf("query %q: span [%d,%d) covers %q, not the match",
					q, m.start, m.end, tab.RespEditor.Text()[m.start:m.end])
			}
		}
	}

	tab.RespSearch.Editor.SetText("москва")
	tab.invalidateSearchCache()
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if got := len(tab.RespSearch.spans); got != 1 {
		t.Fatalf("expected 1 match for москва, got %d", got)
	}
	m := tab.RespSearch.spans[0]
	if got := tab.RespEditor.Text()[m.start:m.end]; got != "МОСКВА" {
		t.Errorf("span [%d,%d) covers %q, want МОСКВА", m.start, m.end, got)
	}
}

func TestSearch_OffsetsSurviveLengthChangingRunes(t *testing.T) {
	tab := NewRequestTab("t")
	body := "Kİ padding TARGET tail"
	tab.RespEditor.SetText(body)

	tab.RespSearch.Editor.SetText("target")
	tab.invalidateSearchCache()
	tab.RespSearch.recompute(body)
	if got := len(tab.RespSearch.spans); got != 1 {
		t.Fatalf("expected 1 match, got %d", got)
	}
	m := tab.RespSearch.spans[0]
	if got := body[m.start:m.end]; got != "TARGET" {
		t.Errorf("span [%d,%d) covers %q, want TARGET", m.start, m.end, got)
	}
}

type searchRig struct {
	r      input.Router
	ops    *op.Ops
	shaper *text.Shaper
	v      *ResponseViewer
	ed     *RequestEditor
	box    *SearchBox
	size   image.Point
	pad    unit.Dp
	wrap   bool
}

func newSearchRig(txt string, wrap bool) *searchRig {
	rig := &searchRig{
		ops:    new(op.Ops),
		shaper: text.NewShaper(text.WithCollection(gofont.Collection())),
		v:      NewResponseViewer(),
		box:    &SearchBox{},
		size:   image.Pt(400, 300),
		pad:    unit.Dp(4),
		wrap:   wrap,
	}
	rig.v.SetText(txt)
	return rig
}

func (rig *searchRig) gtx() layout.Context {
	rig.ops.Reset()
	return layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0),
		Source:      rig.r.Source(),
	}
}

func (rig *searchRig) frame() {
	gtx := rig.gtx()
	if rig.v != nil {
		ResponseViewerStyle{
			Viewer:   rig.v,
			Shaper:   rig.shaper,
			TextSize: unit.Sp(13),
			Wrap:     rig.wrap,
			Padding:  rig.pad,
		}.Layout(gtx)
	} else {
		RequestEditorStyle{
			Viewer:   rig.ed,
			Shaper:   rig.shaper,
			TextSize: unit.Sp(13),
			Wrap:     rig.wrap,
		}.Layout(gtx)
	}
	rig.r.Frame(rig.ops)
}

func (rig *searchRig) theme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = rig.shaper
	return th
}

func (rig *searchRig) core() *textCore {
	if rig.v != nil {
		return &rig.v.textCore
	}
	return &rig.ed.textCore
}

func (rig *searchRig) target() searchableEditor {
	if rig.v != nil {
		return rig.v
	}
	return rig.ed
}

func (rig *searchRig) metrics() (charAdv fixed.Int26_6, lineH, innerW, innerH, pad int) {
	gtx := rig.gtx()
	m := op.Record(gtx.Ops)
	paint.ColorOp{}.Add(gtx.Ops)
	col := m.Stop()
	var fnt font.Font
	charAdv = measureCharAdvance(rig.shaper, fnt, unit.Sp(13), gtx)
	lineH = measureLineHeight(rig.shaper, fnt, unit.Sp(13), col, gtx)
	pad = gtx.Dp(rig.pad)
	if 2*pad >= rig.size.X || 2*pad >= rig.size.Y {
		pad = 0
	}
	innerW = rig.size.X - 2*pad
	innerH = rig.size.Y - 2*pad
	return
}

func (rig *searchRig) matchOnScreen(start, end int) bool {
	c := rig.core()
	charAdv, lineH, innerW, innerH, _ := rig.metrics()
	if lineH <= 0 {
		return false
	}
	gtx := rig.gtx()
	stepY := lineH / 2
	if stepY < 1 {
		stepY = 1
	}
	for y := 0; y < innerH; y += stepY {
		for x := 0; x <= innerW; x += 3 {
			off := c.coordToByteOffset(gtx, x, y, charAdv, lineH, innerW, rig.wrap)
			if off >= start && off < end {
				return true
			}
		}
	}
	return false
}

func (rig *searchRig) search(q string) {
	rig.box.Editor.SetText(q)
	rig.box.Open = true
	rig.box.invalidate()
	rig.box.refresh(rig.target(), rig.target().Text(), true)
	rig.frame()
}

func (rig *searchRig) next() {
	rig.box.navigate(1, rig.target())
	rig.frame()
}

func (rig *searchRig) report(t *testing.T, label string) bool {
	t.Helper()
	b := rig.box
	if b.current < 0 || b.current >= len(b.spans) {
		t.Errorf("%s: no current match (spans=%d)", label, len(b.spans))
		return false
	}
	m := b.spans[b.current]
	if !rig.matchOnScreen(m.start, m.end) {
		c := rig.core()
		t.Errorf("%s: match %d/%d at bytes [%d,%d) is NOT visible (scrollY=%d scrollX=%d viewportH=%d totalH=%d)",
			label, b.current+1, len(b.spans), m.start, m.end, c.scrollY, c.scrollX, c.lastViewportH, c.lastTotalH)
		return false
	}
	return true
}

func minifiedJSON(n int) string {
	var sb strings.Builder
	sb.WriteString(`{"items":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		io.WriteString(&sb, "{\"id\":"+strconv.Itoa(i)+",\"name\":\"item-"+padZero(strconv.Itoa(i), 4)+"\",\"tag\":\"filler-payload-value\"}")
	}
	sb.WriteString(`]}`)
	return sb.String()
}

func prettyJSON(n int) string {
	var sb strings.Builder
	sb.WriteString("{\n  \"items\": [\n")
	for i := 0; i < n; i++ {
		io.WriteString(&sb, "    { \"id\": "+strconv.Itoa(i)+", \"name\": \"item-"+padZero(strconv.Itoa(i), 4)+"\", \"tag\": \""+strings.Repeat("long-", 30)+"\" },\n")
	}
	sb.WriteString("  ]\n}\n")
	return sb.String()
}

func TestSearchScroll_MinifiedWrapOn(t *testing.T) {
	rig := newSearchRig(minifiedJSON(400), true)
	rig.frame()
	rig.frame()
	rig.search("item-0300")
	rig.report(t, "wrap-on minified, first match")
}

func TestSearchScroll_MinifiedWrapOff(t *testing.T) {
	rig := newSearchRig(minifiedJSON(400), false)
	rig.frame()
	rig.frame()
	rig.search("item-0300")
	rig.report(t, "wrap-off minified, first match")
}

func TestSearchScroll_PrettyWrapOn(t *testing.T) {
	rig := newSearchRig(prettyJSON(200), true)
	rig.frame()
	rig.frame()
	rig.search("item-0150")
	rig.report(t, "wrap-on pretty, first match")
}

func TestSearchScroll_NavigateAllPretty(t *testing.T) {
	rig := newSearchRig(prettyJSON(60), true)
	rig.frame()
	rig.frame()
	rig.search("name")
	n := len(rig.box.spans)
	if n < 10 {
		t.Fatalf("expected many matches, got %d", n)
	}
	bad := 0
	for i := 0; i < n; i++ {
		if !rig.report(t, "pretty next #"+strconv.Itoa(i+1)) {
			bad++
			if bad > 3 {
				t.Fatalf("too many invisible matches")
			}
		}
		rig.next()
	}
}

func TestSearchPanel_RevealKeepsMatchOutOfPanelBand(t *testing.T) {
	rig := newSearchRig(prettyJSON(200), true)
	rig.frame()
	rig.frame()
	rig.box.panelH = 40

	rig.search("item-0150")
	y, ok := rig.core().RevealScreenY()
	if !ok {
		t.Fatal("reveal not resolved")
	}
	if y < rig.box.panelH {
		t.Errorf("match revealed at row %d, inside the %d-tall panel band", y, rig.box.panelH)
	}
}

func TestSearchClose_ClearsTheLastMatchSelection(t *testing.T) {
	rig := newSearchRig(prettyJSON(60), true)
	rig.frame()
	rig.frame()
	rig.search("item-0030")
	if got := rig.v.SelectedText(); got != "item-0030" {
		t.Fatalf("precondition: match should be selected, got %q", got)
	}

	rig.box.closeOn(rig.target())
	rig.frame()

	if got := rig.v.SelectedText(); got != "" {
		t.Errorf("closing the search left %q selected in the viewer", got)
	}
	c := rig.core()
	if c.highlightEnd > c.highlightStart {
		t.Errorf("closing the search left the match highlight [%d,%d)", c.highlightStart, c.highlightEnd)
	}
}

func spanTexts(text string, spans []matchSpan) []string {
	out := make([]string, 0, len(spans))
	for _, m := range spans {
		out = append(out, text[m.start:m.end])
	}
	return out
}

func TestSearch_WholeWord(t *testing.T) {
	tab := NewRequestTab("t")
	body := "cat concatenate cat. Cat-cat _cat /cat/ кот, коты"
	tab.RespEditor.SetText(body)
	box := &tab.RespSearch

	box.Editor.SetText("cat")
	tab.invalidateSearchCache()
	box.recompute(body)
	if got := len(box.spans); got != 7 {
		t.Fatalf("substring mode: expected 7 matches, got %d %v", got, spanTexts(body, box.spans))
	}

	box.WholeWord = true
	box.recompute(body)
	want := []string{"cat", "cat", "Cat", "cat", "cat"}
	got := spanTexts(body, box.spans)
	if len(got) != len(want) {
		t.Fatalf("whole word: expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("whole word match %d = %q, want %q", i, got[i], want[i])
		}
	}
	for _, m := range box.spans {
		if m.start > 0 && body[m.start-1] == '_' {
			t.Errorf("underscore is a word character; _cat must not match whole-word")
		}
	}

	box.Editor.SetText("кот")
	box.recompute(body)
	if got := spanTexts(body, box.spans); len(got) != 1 || got[0] != "кот" {
		t.Errorf("cyrillic whole word: got %v, want [кот]", got)
	}

	box.Editor.SetText("cat.")
	box.recompute(body)
	if got := spanTexts(body, box.spans); len(got) != 1 {
		t.Errorf("a query ending in a separator is whole at its own edge: got %v", got)
	}
}

func TestSearch_PerDocumentState(t *testing.T) {
	tab := NewRequestTab("t")
	box := &tab.RespSearch
	ed := tab.RespEditor

	docA := "a a a"
	docB := "b b"

	ed.SetText(docA)
	box.SetDocument("A", ed)
	box.Open = true
	box.Editor.SetText("a")
	box.refresh(ed, ed.Text(), true)
	box.navigate(1, ed)
	if box.current != 1 || len(box.spans) != 3 {
		t.Fatalf("precondition: doc A on match 2/3, got %d/%d", box.current+1, len(box.spans))
	}

	ed.SetText(docB)
	box.SetDocument("B", ed)
	if box.Open || box.Editor.Text() != "" || box.current != -1 {
		t.Fatalf("a never-searched document must start closed and empty, got open=%v query=%q current=%d", box.Open, box.Editor.Text(), box.current)
	}
	if len(ed.searchSpans) != 0 {
		t.Errorf("switching to a closed document must clear the viewer's match spans")
	}
	box.Open = true
	box.Editor.SetText("b")
	box.refresh(ed, ed.Text(), true)
	if box.current != 0 || len(box.spans) != 2 {
		t.Fatalf("doc B: expected 1/2, got %d/%d", box.current+1, len(box.spans))
	}

	ed.SetText(docA)
	box.SetDocument("A", ed)
	if !box.Open || box.Editor.Text() != "a" {
		t.Fatalf("doc A must come back open with its own query, got open=%v query=%q", box.Open, box.Editor.Text())
	}
	if !box.cacheDirty {
		t.Errorf("switching documents must mark the fold cache dirty")
	}
	box.refresh(ed, ed.Text(), false)
	if box.current != 1 || len(box.spans) != 3 {
		t.Errorf("doc A must resume on match 2/3, got %d/%d", box.current+1, len(box.spans))
	}
	if box.query != "a" {
		t.Errorf("restored query must not read as a fresh edit: query=%q", box.query)
	}

	ed.SetText(docB)
	box.SetDocument("B", ed)
	box.refresh(ed, ed.Text(), false)
	if !box.Open || box.Editor.Text() != "b" || box.current != 0 {
		t.Errorf("doc B must resume on 1/2 with query b, got open=%v query=%q current=%d", box.Open, box.Editor.Text(), box.current)
	}

	box.closeOn(ed)
	ed.SetText(docA)
	box.SetDocument("A", ed)
	if !box.Open {
		t.Errorf("closing doc B must not close doc A")
	}
	box.SetDocument("A", ed)
	if !box.Open || box.Editor.Text() != "a" {
		t.Errorf("re-setting the same key must be a no-op")
	}
}

func TestSearch_DocStateEviction(t *testing.T) {
	tab := NewRequestTab("t")
	box := &tab.RespSearch
	ed := tab.RespEditor
	ed.SetText("x")
	for i := 0; i < maxSearchDocs+20; i++ {
		box.SetDocument(string(rune('a'+i%26))+string(rune('a'+i/26)), ed)
		box.Open = true
		box.Editor.SetText("x")
	}
	if len(box.docs) > maxSearchDocs {
		t.Errorf("parked document states must stay bounded, got %d", len(box.docs))
	}
}

func (rig *searchRig) queuePointer(ev pointer.Event) {
	ev.Source = pointer.Mouse
	rig.r.Queue(ev)
	rig.frame()
}

func TestSearch(t *testing.T) {
	tab := NewRequestTab("test")
	tab.RespEditor.SetText("Hello world! This is a test. Hello again!")

	tab.invalidateSearchCache()
	if !tab.RespSearch.cacheDirty {
		t.Errorf("expected cacheDirty to be true")
	}

	tab.RespSearch.Editor.SetText("")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if len(tab.RespSearch.spans) != 0 {
		t.Errorf("expected empty results for empty search")
	}

	tab.RespSearch.Editor.SetText("hello")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if tab.RespSearch.cacheDirty {
		t.Errorf("expected cacheDirty to be false after search")
	}
	if len(tab.RespSearch.spans) != 2 {
		t.Fatalf("expected 2 results, got %d", len(tab.RespSearch.spans))
	}
	if tab.RespSearch.spans[0].start != 0 || tab.RespSearch.spans[1].start != 29 {
		t.Errorf("unexpected search results: %v", tab.RespSearch.spans)
	}

	tab.RespSearch.current = 0
	tab.RespSearch.navigate(1, tab.RespEditor)
	if tab.RespSearch.current != 1 {
		t.Errorf("expected current to be 1, got %d", tab.RespSearch.current)
	}

	tab.RespSearch.navigate(1, tab.RespEditor)
	if tab.RespSearch.current != 0 {
		t.Errorf("expected current to wrap to 0, got %d", tab.RespSearch.current)
	}

	tab.RespSearch.navigate(-1, tab.RespEditor)
	if tab.RespSearch.current != 1 {
		t.Errorf("expected current to wrap to 1, got %d", tab.RespSearch.current)
	}

	tab.RespSearch.spans = nil
	tab.RespSearch.current = 5
	tab.RespSearch.navigate(1, tab.RespEditor)
	if tab.RespSearch.current != 5 {
		t.Errorf("expected current to remain unchanged when empty")
	}
}

func TestFoldForSearchUnicode(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Hello", "hello"},
		{"hello", "hello"},
		{"HELLO WORLD", "hello world"},
		{"Привет", "привет"},
		{"ПРИВЕТ", "привет"},
		{"ПрИвЕт", "привет"},
		{"Hello Мир 🚀", "hello мир 🚀"},
		{"你好", "你好"},
		{"안녕", "안녕"},
		{"🚀🔥", "🚀🔥"},
		{"", ""},
		{"123 ABC abc", "123 abc abc"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got := foldForSearch(tc.in)
			if got != tc.want {
				t.Errorf("foldForSearch(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if len(got) != len(tc.want) {
				t.Errorf("length changed: %d vs %d", len(got), len(tc.want))
			}
		})
	}
}

func TestSearchUnicode(t *testing.T) {
	tab := NewRequestTab("test")
	tab.RespEditor.SetText("Привет мир! Это тест. Привет снова!")
	tab.invalidateSearchCache()

	tab.RespSearch.Editor.SetText("привет")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if len(tab.RespSearch.spans) != 2 {
		t.Errorf("expected 2 unicode-case-insensitive matches, got %d (%v)", len(tab.RespSearch.spans), tab.RespSearch.spans)
	}

	tab.RespEditor.SetText("Hello 🚀 World 🚀 End")
	tab.invalidateSearchCache()
	tab.RespSearch.Editor.SetText("🚀")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if len(tab.RespSearch.spans) != 2 {
		t.Errorf("expected 2 emoji matches, got %d (%v)", len(tab.RespSearch.spans), tab.RespSearch.spans)
	}

	tab.RespEditor.SetText("你好世界 你好朋友")
	tab.invalidateSearchCache()
	tab.RespSearch.Editor.SetText("你好")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if len(tab.RespSearch.spans) != 2 {
		t.Errorf("expected 2 CJK matches, got %d (%v)", len(tab.RespSearch.spans), tab.RespSearch.spans)
	}
}

func searchGtx(r *input.Router) layout.Context {
	return layout.Context{Ops: new(op.Ops), Source: r.Source()}
}

func TestHandleSearchShortcutTargetsResponseByDefault(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ReqEditor.SetText("request text")
	tab.RespEditor.SetText("response text")

	var r input.Router
	tab.HandleSearchShortcut(searchGtx(&r))
	if !tab.RespSearch.Open {
		t.Error("with nothing focused the shortcut must open the response search")
	}
	if tab.ReqSearch.Open {
		t.Error("the request search must stay closed")
	}
}

func TestHandleSearchShortcutFollowsTheFocusedEditor(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.ReqEditor.SetText("request text here")
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	opened := false
	for y := 120; y < 460 && !opened; y += 4 {
		rig.tab.ReqSearch.Open = false
		rig.tab.RespSearch.Open = false
		rig.r.Queue(pointerPress(300, y))
		rig.frame()
		rig.r.Queue(pointerRelease(300, y))
		rig.frame()
		rig.frameWithSearchShortcut()
		opened = rig.tab.ReqSearch.Open && !rig.tab.RespSearch.Open
	}
	if !opened {
		t.Fatal("focusing the request body never routed the search shortcut to the request pane")
	}

	rig.frame()
	rig.frameWithSearchShortcut()
	if rig.tab.ReqSearch.Open {
		t.Error("a second shortcut with the search box focused must close it")
	}
}

func TestSearchBoxInvalidateForcesRecompute(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ReqEditor.SetText("alpha beta alpha")

	var r input.Router
	gtx := searchGtx(&r)
	tab.toggleSearch(gtx, &tab.ReqSearch, &tab.ReqEditor)
	tab.ReqSearch.Editor.SetText("alpha")
	tab.ReqSearch.refresh(&tab.ReqEditor, tab.ReqEditor.Text(), false)
	if got := len(tab.ReqSearch.spans); got != 2 {
		t.Fatalf("matches = %d, want 2", got)
	}

	tab.ReqEditor.SetText("alpha alpha alpha")
	tab.ReqSearch.Invalidate()
	tab.ReqSearch.refresh(&tab.ReqEditor, tab.ReqEditor.Text(), false)
	if got := len(tab.ReqSearch.spans); got != 3 {
		t.Errorf("matches after Invalidate = %d, want 3 against the new text", got)
	}
}

func TestSearchBoxCaseSensitivity(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ReqEditor.SetText("Alpha alpha ALPHA")

	var r input.Router
	gtx := searchGtx(&r)
	tab.toggleSearch(gtx, &tab.ReqSearch, &tab.ReqEditor)
	tab.ReqSearch.Editor.SetText("alpha")
	tab.ReqSearch.refresh(&tab.ReqEditor, tab.ReqEditor.Text(), false)
	if got := len(tab.ReqSearch.spans); got != 3 {
		t.Fatalf("case-insensitive matches = %d, want 3", got)
	}

	tab.ReqSearch.CaseSensitive = true
	tab.ReqSearch.Invalidate()
	tab.ReqSearch.refresh(&tab.ReqEditor, tab.ReqEditor.Text(), false)
	if got := len(tab.ReqSearch.spans); got != 1 {
		t.Errorf("case-sensitive matches = %d, want 1", got)
	}
}
