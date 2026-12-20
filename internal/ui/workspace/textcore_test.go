package workspace

import (
	"image"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/pkg/syntax"
	"rete/pkg/ws"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
	"golang.org/x/image/math/fixed"
)

const streamBatch = 8 << 20

type timingRig struct {
	v      *ResponseViewer
	shaper *text.Shaper
	r      input.Router
	ops    *op.Ops
	size   image.Point
	now    time.Time
	wrap   bool
}

func newTimingRig(wrap bool) *timingRig {
	return &timingRig{
		v:      NewResponseViewer(),
		shaper: text.NewShaper(text.WithCollection(gofont.Collection())),
		ops:    new(op.Ops),
		size:   image.Pt(500, 560),
		now:    time.Unix(1700000000, 0),
		wrap:   wrap,
	}
}

func (rig *timingRig) frame() time.Duration {
	start := time.Now()
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	ResponseViewerStyle{
		Viewer: rig.v, Shaper: rig.shaper, Font: font.Font{Typeface: "Go Mono"},
		TextSize: unit.Sp(13),
		Wrap:     rig.wrap, Padding: unit.Dp(4), Lang: syntax.LangJSON,
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
	rig.now = rig.now.Add(16 * time.Millisecond)
	return time.Since(start)
}

func (rig *timingRig) steadyFrame() time.Duration {
	best := time.Hour
	for i := 0; i < 5; i++ {
		if d := rig.frame(); d < best {
			best = d
		}
	}
	return best
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func TestLoadTiming(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	settings.SyntaxHighlightMaxMB = 200
	shapes := []struct {
		name string
		gen  func(int) string
	}{
		{"min", genMinifiedJSON},
		{"pretty", genPrettyJSON},
	}
	for _, sh := range shapes {
		for _, total := range []int{10 << 20, 50 << 20, 100 << 20} {
			body := sh.gen(total)
			for _, wrap := range []bool{true, false} {
				rig := newTimingRig(wrap)

				var appendTotal, frameDuringLoad time.Duration
				batches := 0
				for off := 0; off < len(body); off += streamBatch {
					end := off + streamBatch
					if end > len(body) {
						end = len(body)
					}
					t0 := time.Now()
					if off == 0 {
						rig.v.SetText(body[:end])
					} else {
						rig.v.Append(body[off:end])
					}
					appendTotal += time.Since(t0)
					batches++
					frameDuringLoad += rig.frame()
				}
				time.Sleep(tokenizeDebounce + 20*time.Millisecond)
				tokStart := time.Now()
				rig.frame()
				tokenize := time.Since(tokStart)

				top := rig.steadyFrame()

				t0 := time.Now()
				rig.v.moveCaret(len(rig.v.text), false)
				rig.v.ensureCaretVisible()
				jump := rig.frame() + time.Since(t0) - rig.frame()
				bottom := rig.steadyFrame()

				rig.v.SetScrollY(rig.v.lastTotalH / 2)
				mid := rig.steadyFrame()

				var ms2 runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&ms2)

				t.Logf("%-6s %3dMB wrap=%-5v lines=%8d  append=%6.0fms/%2db  load=%6.0fms tok=%6.0fms  top=%5.1f mid=%5.1f bot=%5.1f jump=%5.1f ms  heap=%6.1fMB  tokens=%9d cap=%9d (%6.1fMB)", sh.name, total>>20, wrap, len(rig.v.lineStarts), ms(appendTotal), batches, ms(frameDuringLoad), ms(tokenize), ms(top), ms(mid), ms(bottom), ms(jump), mb(ms2.HeapAlloc), len(rig.v.tokens), cap(rig.v.tokens), float64(cap(rig.v.tokens)*8)/(1<<20))
				runtime.KeepAlive(rig)
			}
		}
	}
}

func TestP4F4ScrollThumbTravelMatchesTheScroll(t *testing.T) {
	prev := settings.RespBodyPad
	settings.RespBodyPad = unit.Dp(20)
	t.Cleanup(func() { settings.RespBodyPad = prev })

	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	v := &rig.tab.ReqEditor
	right := rig.size.X - 8
	box := func() (int, int) {
		top, bottom, ok := longestRun(rig.cursorRuns(right-30, rig.paneTop(), rig.paneTop()+rig.paneH(), pointer.CursorText))
		if !ok {
			t.Fatalf("setup: body editor not found")
		}
		return top, bottom
	}
	thumb := func(top, bottom int) (int, int, bool) {
		runs := rig.cursorRuns(right, top, bottom, pointer.CursorDefault)
		if len(runs) != 1 {
			return 0, 0, false
		}
		return runs[0][0], runs[0][1], true
	}

	over := 0
	for n := 2; n < 200 && over <= 0; n++ {
		v.SetText(strings.Repeat("line\n", n))
		rig.frames(3)
		over = v.lastTotalH - v.lastViewportH
	}
	if over <= 0 || over >= 40 {
		t.Fatalf("setup: body overflow is %dpx, want a small positive one", over)
	}
	top, bottom := box()
	v.SetScrollY(0)
	rig.frames(2)
	y0, _, ok := thumb(top, bottom)
	if !ok {
		t.Fatalf("the body scrolls by %dpx but shows no scroll thumb to grab", over)
	}
	if y0 > top+1 {
		t.Errorf("at scroll 0 the thumb starts %dpx below the top of its track", y0-top)
	}
	v.SetScrollY(over / 2)
	rig.frames(2)
	if _, y1, ok := thumb(top, bottom); !ok || y1 >= bottom {
		t.Errorf("half way through the scroll the thumb already sits at the bottom (ends %d, box bottom %d, found=%v)", y1, bottom, ok)
	}
	v.SetScrollY(over)
	rig.frames(2)
	if _, y1, ok := thumb(top, bottom); !ok || y1 < bottom-1 || y1 > bottom {
		t.Errorf("at max scroll the thumb ends at %d, want the box bottom %d (found=%v)", y1, bottom, ok)
	}

	rig.tab.ReqWrapEnabled = false
	v.SetText(strings.Repeat(strings.Repeat("wide ", 80)+"\n", 300))
	rig.frames(4)
	top, bottom = box()
	v.SetScrollY(0)
	rig.frames(2)
	if y0, _, ok := thumb(top, bottom); !ok || y0 < top || y0 > top+1 {
		t.Errorf("long body at scroll 0: thumb starts at %d, box top %d (found=%v)", y0, top, ok)
	}
	for i := 0; i < 4; i++ {
		v.SetScrollY(1 << 30)
		rig.frames(2)
	}
	if v.GetScrollY() != v.lastTotalH-v.lastViewportH {
		t.Fatalf("setup: scrollY %d, want max %d", v.GetScrollY(), v.lastTotalH-v.lastViewportH)
	}
	if _, y1, ok := thumb(top, bottom); !ok || y1 > bottom-10+1 || y1 < bottom-10-1 {
		t.Errorf("long body at max scroll: thumb ends at %d, want it to stop at the horizontal bar %d (found=%v)", y1, bottom-10, ok)
	}
}

func TestP4X5TextColoursAreOpaque(t *testing.T) {
	cols := map[string]color.NRGBA{
		"runner Finished / OK counter": runOKColor(),
		"runner 2xx":                   runStatusColor(200),
		"runner 3xx":                   runStatusColor(302),
		"runner 4xx":                   runStatusColor(404),
		"runner 5xx":                   runStatusColor(503),
		"runner ERR":                   runStatusColor(0),
		"ws incoming arrow":            wsDirColor(ws.DirIn),
		"ws outgoing arrow":            wsDirColor(ws.DirOut),
		"ws TEXT":                      wsOpColor(ws.OpText),
		"ws BIN":                       wsOpColor(ws.OpBinary),
		"ws PING":                      wsOpColor(ws.OpPing),
		"ws CLOSE":                     wsOpColor(ws.OpClose),
	}
	for name, c := range cols {
		if c.A != 255 {
			t.Errorf("%s is drawn with a translucent colour (alpha %d): the text is barely readable", name, c.A)
		}
	}
	if wsDirColor(ws.DirIn) == wsDirColor(ws.DirOut) {
		t.Errorf("incoming and outgoing arrows share one colour")
	}
	if wsOpColor(ws.OpBinary) == wsOpColor(ws.OpText) {
		t.Errorf("BIN and TEXT opcode labels share one colour")
	}
	if runStatusColor(200) != onPane(theme.MethodGet) || runStatusColor(404) != onPane(theme.MethodPost) || runStatusColor(500) != onPane(theme.Danger) || runStatusColor(302) != onPane(theme.Accent) {
		t.Errorf("runner status colours differ from the MITM history list (2xx MethodGet, 3xx Accent, 4xop that eats the next click")
	}
}

func TestP5NoTextBelowTenSp(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`unit\.Sp\((\d+(?:\.\d+)?)\)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				if sz, _ := strconv.ParseFloat(m[1], 64); sz < 10 {
					t.Errorf("%s:%d draws text at %ssp, below the 10sp floor: %s", f, i+1, m[1], strings.TrimSpace(line))
				}
			}
		}
	}
}

func (rig *respRig) frameLang(now time.Time, lang syntax.Lang) {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         now,
		Source:      rig.r.Source(),
	}
	ResponseViewerStyle{
		Viewer:   rig.v,
		Shaper:   rig.shaper,
		TextSize: unit.Sp(13),
		Wrap:     rig.wrap,
		Padding:  unit.Dp(4),
		Lang:     lang,
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
}

func (rig *respRig) doubleClickSelections(lang syntax.Lang, line int) map[string]bool {
	base := time.Unix(1700000000, 0)
	for i := 0; i < 3; i++ {
		rig.frameLang(base, lang)
	}
	got := map[string]bool{}
	y := 4 + line*rig.v.lastLineHeight + rig.v.lastLineHeight/2
	at := time.Duration(0)
	for x := 6; x < rig.size.X-6; x += 3 {
		at += 5 * time.Second
		rig.v.selStart, rig.v.selEnd = 0, 0
		rig.v.lastClickTime = time.Time{}
		rig.v.multiClickN = 0
		pos := f32.Pt(float32(x), float32(y))
		for _, d := range []time.Duration{0, 80 * time.Millisecond} {
			rig.r.Queue(
				pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Time: at + d},
				pointer.Event{Kind: pointer.Release, Position: pos, Source: pointer.Mouse, Time: at + d},
			)
			rig.frameLang(base.Add(at+d), lang)
		}
		s, e := rig.v.SelectionRange()
		got[string(rig.v.text[s:e])] = true
	}
	return got
}

type respBodyRig struct {
	r    input.Router
	ops  *op.Ops
	th   *material.Theme
	win  *app.Window
	tab  *RequestTab
	size image.Point
	now  time.Duration
}

func newRespBodyRig(t *testing.T, body string) *respBodyRig {
	t.Helper()
	prevWin := widgets.GlobalWindowSize
	widgets.GlobalWindowSize = image.Point{}
	t.Cleanup(func() { widgets.GlobalWindowSize = prevWin })
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	rig := &respBodyRig{
		ops:  new(op.Ops),
		th:   th,
		win:  new(app.Window),
		tab:  NewRequestTab("ctx"),
		size: image.Pt(900, 400),
	}
	rig.tab.PreviewEnabled = true
	rig.tab.WrapEnabled = false
	rig.tab.respContentType = "application/json"
	rig.tab.RespEditor.SetText(body)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	return rig
}

func (rig *respBodyRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0).Add(rig.now),
		Source:      rig.r.Source(),
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: rig, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			gtx.Execute(key.FocusCmd{})
		}
	}
	event.Op(gtx.Ops, rig)
	rig.tab.layoutResponseBody(gtx, rig.th, rig.win, false)
	rig.r.Frame(rig.ops)
}

func (rig *respBodyRig) press(btn pointer.Buttons, x, y int) {
	rig.now += 80 * time.Millisecond
	pos := f32.Pt(float32(x), float32(y))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: pos, Buttons: btn, Source: pointer.Mouse, Time: rig.now},
		pointer.Event{Kind: pointer.Release, Position: pos, Source: pointer.Mouse, Time: rig.now},
	)
	rig.frame()
	rig.frame()
}

func (rig *respBodyRig) linePos(line, x int) (int, int) {
	v := rig.tab.RespEditor
	pad := int(settings.RespBodyPad)
	return x, pad + line*v.lastLineHeight + v.lastLineHeight/2
}

func (rig *respBodyRig) waitDecoded(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for rig.tab.RespCtx.Preview.loading {
		if time.Now().After(deadline) {
			t.Fatal("image preview never finished decoding")
		}
		time.Sleep(5 * time.Millisecond)
		rig.frame()
	}
}

func TestResponseContextMenuPreviewFlow(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	body := "{\n  \"type\": \"qrCode\",\n  \"message\": \"" + b64 + "\"\n}"
	rig := newRespBodyRig(t, body)
	tab := rig.tab
	v := tab.RespEditor

	x, y := rig.linePos(2, 300)
	rig.press(pointer.ButtonPrimary, x, y)
	rig.press(pointer.ButtonPrimary, x, y)
	if got := v.SelectedText(); got != b64 {
		t.Fatalf("double-click inside the value must select it whole, got %q", got)
	}
	if tab.RespCtx.Open {
		t.Fatal("left clicks must not open the context menu")
	}

	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.RespCtx.Open {
		t.Fatal("right-click on the selected value must open the context menu")
	}
	if got := v.SelectedText(); got != b64 {
		t.Fatalf("right-click must keep the selection, got %q", got)
	}
	if previewItem(t, tab).Disabled {
		t.Fatal("an image payload must enable Preview")
	}

	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	if tab.RespCtx.Open {
		t.Error("choosing an item must close the menu")
	}
	if !tab.RespCtx.Preview.Open {
		t.Fatal("Preview must open the image overlay")
	}
	rig.waitDecoded(t)
	p := &tab.RespCtx.Preview
	if p.errText != "" || p.natural != image.Pt(20, 12) || !strings.HasPrefix(p.info, "PNG | 20 × 12") {
		t.Fatalf("preview state: err=%q natural=%v info=%q", p.errText, p.natural, p.info)
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("the selection must survive opening the preview, got %q", got)
	}

	rig.press(pointer.ButtonPrimary, rig.size.X/2, rig.size.Y/2-10)
	if !p.Open {
		t.Fatal("a click on the image must not close the preview")
	}
	rig.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	rig.frame()
	if p.Open {
		t.Error("Escape must close the preview, also after a click on the image")
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("closing the preview must keep the selection, got %q", got)
	}

	rig.press(pointer.ButtonSecondary, x, y)
	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	rig.waitDecoded(t)
	if !p.Open {
		t.Fatal("preview must reopen")
	}
	rig.press(pointer.ButtonPrimary, 5, rig.size.Y-5)
	if p.Open {
		t.Error("a click on the backdrop must close the preview")
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("the backdrop click must not reach the text below, selection = %q", got)
	}

	rig.press(pointer.ButtonSecondary, x, y)
	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	rig.waitDecoded(t)
	rig.press(pointer.ButtonPrimary, rig.size.X-21, 19)
	if p.Open {
		t.Error("the close button must close the preview")
	}
	if got := v.SelectedText(); got != b64 {
		t.Errorf("the close button must keep the selection, got %q", got)
	}

	rig.press(pointer.ButtonSecondary, x, y)
	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	rig.waitDecoded(t)
	tab.RespEditor.SetText("{}")
	rig.frame()
	if p.Open {
		t.Error("a new response body must drop the preview")
	}
}

func TestResponseContextMenuWithoutImage(t *testing.T) {
	rig := newRespBodyRig(t, "{\n  \"type\": \"qrCode\",\n  \"count\": 12\n}")
	tab := rig.tab
	v := tab.RespEditor

	x, y := rig.linePos(1, 150)
	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.RespCtx.Open {
		t.Fatal("right-click must open the context menu")
	}
	if !previewItem(t, tab).Disabled {
		t.Error("Preview must be disabled when there is nothing to preview")
	}
	tab.RespCtx.PreviewBtn.Click()
	rig.frame()
	if tab.RespCtx.Preview.Open {
		t.Error("a disabled Preview must not open the overlay")
	}
	rig.press(pointer.ButtonSecondary, x, y)
	if !tab.RespCtx.Open {
		t.Fatal("right-click must reopen the context menu")
	}
	if s, e := v.SelectionRange(); s != e {
		t.Errorf("right-click on an ordinary value must not select anything, got %q", v.text[s:e])
	}

	tab.RespCtx.SelAllBtn.Click()
	rig.frame()
	if tab.RespCtx.Open {
		t.Error("choosing an item must close the menu")
	}
	if got := v.SelectedText(); got != v.Text() {
		t.Errorf("Select all selected %q", got)
	}
}

func TestRightClickSelectsUnselectedImageValue(t *testing.T) {
	b64 := testPNGBase64(t, 20, 12, false)
	rig := newRespBodyRig(t, "{\n  \"message\": \""+b64+"\"\n}")
	x, y := rig.linePos(1, 300)
	rig.press(pointer.ButtonSecondary, x, y)
	if got := rig.tab.RespEditor.SelectedText(); got != b64 {
		t.Fatalf("right-click inside an unselected base64 value must select it, got %q", got)
	}
	if !rig.tab.RespCtx.Open || previewItem(t, rig.tab).Disabled {
		t.Error("the menu must open with Preview enabled")
	}
}

func previewItem(t *testing.T, tab *RequestTab) widgets.MenuItem {
	t.Helper()
	for _, it := range tab.RespCtx.items() {
		if it.Label == "Preview" {
			if it.Icon != widgets.IconGallery || it.Click != &tab.RespCtx.PreviewBtn {
				t.Errorf("Preview must carry the gallery icon and its own click target")
			}
			return it
		}
	}
	t.Fatal("the menu must always list Preview")
	return widgets.MenuItem{}
}

func TestFixVarHoverClearedWhenChipScrollsAway(t *testing.T) {
	rig := newSearchEditorRig("{{token}}\n"+strings.Repeat("line\n", 400), false)
	prev := widgets.GlobalVarHover
	defer func() { widgets.GlobalVarHover = prev }()
	widgets.GlobalVarHover = nil
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(12, 6), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	widgets.SweepVarHover()
	if widgets.GlobalVarHover == nil {
		t.Fatalf("setup: hovering the chip did not set the var hover")
	}
	rig.ed.SetScrollY(rig.ed.lastLineHeight * 200)
	rig.frame()
	widgets.SweepVarHover()
	if widgets.GlobalVarHover != nil {
		t.Errorf("the chip scrolled out of the viewport but its hover (and popup) is still alive")
	}
}

func TestFixWSSelectionSurvivesTrim(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	add := func(n int, payload string) {
		for i := 0; i < n; i++ {
			s.appendMessage(WSDisplayMessage{Time: time.Unix(1700000000, 0), Opcode: ws.OpText, Dir: ws.DirIn, Payload: []byte(payload)})
		}
	}
	add(9400, "old")
	add(1, "keep")
	add(99, "old")
	rig.frames(2)
	s.Selected = 9400
	rig.frames(2)
	if got := s.DetailEditor.Text(); got != "keep" {
		t.Fatalf("setup: detail shows %q, want keep", got)
	}
	add(1500, "new")
	rig.frames(3)
	msgs := wsMessages(s)
	if len(msgs) > 10000 {
		t.Fatalf("log not trimmed: %d", len(msgs))
	}
	if s.Selected < 0 || s.Selected >= len(msgs) || string(msgs[s.Selected].Payload) != "keep" {
		t.Errorf("after the log was trimmed the selection points at index %d, not at the message the user picked", s.Selected)
	}
	if got := s.DetailEditor.Text(); got != "keep" {
		t.Errorf("after the log was trimmed the detail shows %q, want keep", got)
	}
}

func TestWrapPlanHandlesLineBeyondFixedPointRange(t *testing.T) {
	const innerW = 892
	const lineH = 18
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	gtx := bigTextGtx()

	v := &textCore{lineStarts: []int{0}}
	v.text = []byte(strings.Repeat("0123456789", 600000))
	v.padWrapPlans()

	p := v.ensureWrapPlan(0, 0, len(v.text), shaper, font.Font{}, unit.Sp(13), gtx, innerW, lineH)
	subLines := planTotalSubLines(p)
	if subLines < 10000 {
		t.Fatalf("6MB line wrapped into only %d sub-lines", subLines)
	}
	for i := range p.starts {
		start, end := planSubBounds(p, i, 0, len(v.text))
		if end-start > wrapShapeWindowBytes {
			t.Fatalf("sub-chunk %d spans %d bytes, over the %d-byte shaping window",
				i, end-start, wrapShapeWindowBytes)
		}
	}
}

func TestNoWrapPaintWindowTracksHorizontalScroll(t *testing.T) {
	const innerW = 400
	adv := fixedAdvance(8)

	line := strings.Repeat("abcdefghij", 20000)
	v := &textCore{lineStarts: []int{0}}
	v.text = []byte(line)

	short := &textCore{lineStarts: []int{0}}
	short.text = []byte("hello world")
	s, e, x, cols := short.noWrapPaintWindow(0, len(short.text), innerW, adv)
	if s != 0 || e != len(short.text) || x != 0 || cols != 0 {
		t.Errorf("short chunk = (%d,%d,%d,%d), want the whole chunk", s, e, x, cols)
	}

	for _, scrollX := range []int{0, 800, 40000, 1_000_000, 40000, 0} {
		v.scrollX = scrollX
		start, end, xOff, totalCols := v.noWrapPaintWindow(0, len(v.text), innerW, adv)
		if totalCols != len(line) {
			t.Fatalf("scrollX=%d: totalCols = %d, want %d", scrollX, totalCols, len(line))
		}
		wantFirst := colAtPx(adv, scrollX)
		if wantFirst > len(line) {
			wantFirst = len(line)
		}
		if start != wantFirst {
			t.Errorf("scrollX=%d: window starts at byte %d, want %d", scrollX, start, wantFirst)
		}
		if xOff != colPx(adv, wantFirst) {
			t.Errorf("scrollX=%d: xOff = %d, want %d", scrollX, xOff, colPx(adv, wantFirst))
		}
		if span := end - start; span > colAtPx(adv, innerW)+3 {
			t.Errorf("scrollX=%d: painted %d bytes for a %d px viewport", scrollX, span, innerW)
		}
		if end > len(line) {
			t.Errorf("scrollX=%d: window end %d past line end %d", scrollX, end, len(line))
		}
	}
}

func TestNoWrapPaintWindowRespectsRuneBoundaries(t *testing.T) {
	const innerW = 400
	adv := fixedAdvance(8)

	line := strings.Repeat("привет-мир ", 3000)
	v := &textCore{lineStarts: []int{0}}
	v.text = []byte(line)
	if len(v.text) <= longLineThresholdBytes {
		t.Fatalf("test line too short: %d bytes", len(v.text))
	}

	for _, scrollX := range []int{0, 500, 5000} {
		v.scrollX = scrollX
		start, end, _, _ := v.noWrapPaintWindow(0, len(v.text), innerW, adv)
		if !utf8Boundary(v.text, start) || !utf8Boundary(v.text, end) {
			t.Errorf("scrollX=%d: window [%d,%d) splits a rune", scrollX, start, end)
		}
	}
}

func fixedAdvance(px int) fixed.Int26_6 { return fixed.I(px) }

func utf8Boundary(b []byte, i int) bool {
	return i == len(b) || utf8.RuneStart(b[i])
}

func TestMonoWrapPlanMatchesShaper(t *testing.T) {
	const innerW = 492
	const lineH = 18
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	gtx := bigTextGtx()
	mono := font.Font{Typeface: "Go Mono"}

	cases := map[string]string{
		"ascii-no-space": strings.Repeat(`{"id":1,"name":"item","tags":["a","b"]},`, 6000),
		"with-spaces":    strings.Repeat("word alpha beta gamma delta ", 6000),
		"non-ascii":      strings.Repeat("привет-мир-данные-строка-", 6000),
	}
	for name, line := range cases {
		v := &textCore{lineStarts: []int{0}}
		v.text = []byte(line)
		v.padWrapPlans()
		v.monoAdvance = measureMonoAdvance(shaper, mono, unit.Sp(13), gtx)
		if v.monoAdvance <= 0 {
			t.Fatal("Go Mono did not measure as monospaced")
		}

		want := widgets.WrapLineStartsFor(shaper, mono, unit.Sp(13), gtx, v.text, innerW, nil)
		p := v.ensureWrapPlan(0, 0, len(v.text), shaper, mono, unit.Sp(13), gtx, innerW, lineH)

		if got := planTotalSubLines(p); got != len(want) {
			t.Errorf("%s: sub-lines = %d, want %d (mono=%v)", name, got, len(want), p.mono)
		}
		for i, start := range p.starts {
			idx := i * subLinesPerWrapChunk
			if idx < len(want) && start != want[idx] {
				t.Errorf("%s: chunk %d starts at %d, want %d (mono=%v)", name, i, start, want[idx], p.mono)
				break
			}
		}
	}
}

func TestDoubleClickPastLineEndDoesNotGrabNextLine(t *testing.T) {
	resp := "{\n  \"avatar\": \"\",\n  \"next\": 1\n}\n"
	rig := newRespRig(resp, true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}

	line2Start := strings.Index(resp, "  \"next\"")
	nlOff := line2Start - 1

	x := 300
	y := 4 + rig.v.lastLineHeight + rig.v.lastLineHeight/2
	rig.click(x, y, time.Second)
	rig.click(x, y, time.Second+80*time.Millisecond)

	s, e := rig.v.selStart, rig.v.selEnd
	if s > e {
		s, e = e, s
	}
	if e > nlOff {
		t.Errorf("double-click past line end selected across the newline: [%d,%d) = %q",
			s, e, resp[s:e])
	}
}

func TestDoubleClickOnIndentSelectsIndentOnly(t *testing.T) {
	resp := "{\n    \"avatar\": \"\",\n    \"next\": 1\n}\n"
	rig := newRespRig(resp, true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}

	x := 7
	y := 4 + rig.v.lastLineHeight + rig.v.lastLineHeight/2
	rig.click(x, y, time.Second)
	rig.click(x, y, time.Second+80*time.Millisecond)

	s, e := rig.v.selStart, rig.v.selEnd
	if s > e {
		s, e = e, s
	}
	if s != e {
		if got := resp[s:e]; strings.ContainsAny(got, "\n\r") {
			t.Errorf("double-click on indent spaces crossed a line break: [%d,%d) = %q", s, e, got)
		}
	}
}

type respRig struct {
	r      input.Router
	ops    *op.Ops
	shaper *text.Shaper
	v      *ResponseViewer
	size   image.Point
	wrap   bool
}

func newRespRig(txt string, wrap bool) *respRig {
	rig := &respRig{
		ops:    new(op.Ops),
		shaper: text.NewShaper(text.WithCollection(gofont.Collection())),
		v:      NewResponseViewer(),
		size:   image.Pt(400, 300),
		wrap:   wrap,
	}
	rig.v.SetText(txt)
	return rig
}

func (rig *respRig) frame(now time.Time) {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         now,
		Source:      rig.r.Source(),
	}
	ResponseViewerStyle{
		Viewer:   rig.v,
		Shaper:   rig.shaper,
		TextSize: unit.Sp(13),
		Wrap:     rig.wrap,
		Padding:  unit.Dp(4),
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
}

func (rig *respRig) click(x, y int, at time.Duration) {
	pos := f32.Pt(float32(x), float32(y))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Time: at},
		pointer.Event{Kind: pointer.Release, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Time: at},
	)
	rig.frame(time.Unix(1700000000, 0).Add(at))
}

func TestDoubleClickSelectsAcrossOSDoubleClickWindow(t *testing.T) {
	resp := `{"receiptId":3813,"body":{"typeWebhook":"incomingMessageReceived"}}`
	rig := newRespRig(resp, true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	x, y := 60, 4+rig.v.lastLineHeight/2

	base := time.Duration(0)
	for _, gap := range []time.Duration{50, 199, 250, 350, 480} {
		base += 5 * time.Second
		rig.v.selStart, rig.v.selEnd = 0, 0
		rig.v.lastClickTime = time.Time{}
		rig.v.multiClickN = 0
		rig.click(x, y, base)
		rig.click(x, y, base+gap*time.Millisecond)
		if rig.v.selStart == rig.v.selEnd {
			t.Errorf("gap=%dms: double-click within the OS double-click window must select a word, got empty", gap)
		} else if got := string(rig.v.text[rig.v.selStart:rig.v.selEnd]); got != "receiptId" {
			t.Errorf("gap=%dms: expected word %q, got %q", gap, "receiptId", got)
		}
	}
}

func TestSlowClicksDoNotSelect(t *testing.T) {
	rig := newRespRig(`{"receiptId":3813}`, true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	x, y := 60, 4+rig.v.lastLineHeight/2

	rig.click(x, y, time.Second)
	rig.click(x, y, time.Second+700*time.Millisecond)
	if rig.v.selStart != rig.v.selEnd {
		t.Errorf("clicks 700ms apart must not word-select; got %q", string(rig.v.text[rig.v.selStart:rig.v.selEnd]))
	}
}

func (rig *respRig) clickAt(x, y int, evTime, frameNow time.Duration) {
	pos := f32.Pt(float32(x), float32(y))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Time: evTime},
		pointer.Event{Kind: pointer.Release, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Time: evTime},
	)
	rig.frame(time.Unix(1700000000, 0).Add(frameNow))
}

func TestDoubleClickSurvivesSlowFrame(t *testing.T) {
	rig := newRespRig(`{"receiptId":3813}`, true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	x, y := 60, 4+rig.v.lastLineHeight/2

	rig.clickAt(x, y, 1*time.Second, 1*time.Second)
	rig.clickAt(x, y, 1300*time.Millisecond, 2800*time.Millisecond)
	if rig.v.selStart == rig.v.selEnd {
		t.Fatal("double-click 300ms apart must select even when the second press lands in a frame delayed by 1.5s")
	}
	if got := string(rig.v.text[rig.v.selStart:rig.v.selEnd]); got != "receiptId" {
		t.Errorf("expected word %q, got %q", "receiptId", got)
	}
}

func TestDoubleClickAfterWheelScroll(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		io.WriteString(&b, "line"+padZero(strconv.Itoa(i), 3)+" word"+padZero(strconv.Itoa(i), 3)+"\n")
	}
	rig := newRespRig(b.String(), true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	x, y := 20, 4+rig.v.lastLineHeight/2
	pos := f32.Pt(float32(x), float32(y))

	rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, PointerID: 1, Position: pos, Scroll: f32.Pt(0, float32(rig.v.lastLineHeight)), Time: 900 * time.Millisecond})
	rig.frame(time.Unix(1700000000, 0).Add(900 * time.Millisecond))

	for _, at := range []time.Duration{time.Second, time.Second + 200*time.Millisecond} {
		rig.r.Queue(
			pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, PointerID: 1, Time: at},
			pointer.Event{Kind: pointer.Release, Position: pos, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, PointerID: 1, Time: at},
		)
		rig.frame(time.Unix(1700000000, 0).Add(at))
	}
	if rig.v.selStart == rig.v.selEnd {
		t.Fatal("double-click after a wheel scroll with the same pointer ID must still select a word")
	}
}

func TestCoordToByteOffsetLongLineMatchesFullShape(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() < 20000; i++ {
		io.WriteString(&b, "\"key"+padZero(strconv.Itoa(i), 4)+"\":\"value"+padZero(strconv.Itoa(i), 4)+"\",")
	}
	rig := newRespRig(b.String(), true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	lineH := rig.v.lastLineHeight
	if lineH <= 0 {
		t.Fatal("no line height measured")
	}
	const pad = 4
	innerW := rig.size.X - 2*pad

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0),
		Source:      rig.r.Source(),
	}
	full := widgets.ShapeChunkForWrap(rig.shaper, rig.v.layoutFont, rig.v.layoutSize, gtx, rig.v.text, innerW)
	charAdv := measureCharAdvance(rig.shaper, rig.v.layoutFont, rig.v.layoutSize, gtx)

	for _, scrollLines := range []int{0, 70, 200} {
		rig.v.SetScrollY(scrollLines * lineH)
		rig.frame(time.Unix(1700000000, 0))
		for _, x := range []int{10, 90, 250} {
			for _, row := range []int{0, 3, 9} {
				y := pad + row*lineH + lineH/2
				got := rig.v.coordToByteOffset(gtx, x-pad, y-pad, charAdv, lineH, innerW, true)
				wrapLine := (y - pad + rig.v.scrollY) / lineH
				want := widgets.ByteOffInWrap(full, x-pad, wrapLine)
				if got != want {
					t.Errorf("scroll=%d x=%d row=%d: coordToByteOffset=%d, full-shape reference=%d", scrollLines, x, row, got, want)
				}
			}
		}
	}
}

func TestWrapNavLongLineMatchesFullShape(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() < 20000; i++ {
		io.WriteString(&b, "\"key"+padZero(strconv.Itoa(i), 4)+"\":\"value"+padZero(strconv.Itoa(i), 4)+"\",")
	}
	rig := newRespRig(b.String(), true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	const pad = 4
	innerW := rig.size.X - 2*pad
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0),
		Source:      rig.r.Source(),
	}
	full := widgets.ShapeChunkForWrap(rig.shaper, rig.v.layoutFont, rig.v.layoutSize, gtx, rig.v.text, innerW)
	isLineStart := map[int]bool{}
	for _, s := range widgets.WrapLineStarts(full) {
		isLineStart[s] = true
	}
	maxSub := widgets.WrapMaxLine(full)
	n := len(rig.v.text)

	for _, off := range []int{0, 777, 5003, 12347, n - 5, n} {
		for off > 0 && off < n && isLineStart[off] {
			off++
		}
		gotX := rig.v.visualXAt(off, gtx, innerW)
		wantX, wantSub := widgets.CaretXYInWrap(full, off)
		if gotX != wantX {
			t.Errorf("off=%d: visualXAt=%d, full-shape reference=%d", off, gotX, wantX)
		}
		for _, dir := range []int{-1, 1} {
			got := rig.v.wrapLineMoveX(off, 37, dir, gtx, innerW)
			var want int
			if dir < 0 {
				if wantSub > 0 {
					want = widgets.ByteOffInWrap(full, 37, wantSub-1)
				}
			} else {
				want = n
				if wantSub < maxSub {
					want = widgets.ByteOffInWrap(full, 37, wantSub+1)
				}
			}
			if got != want {
				t.Errorf("off=%d dir=%d: wrapLineMoveX=%d, full-shape reference=%d", off, dir, got, want)
			}
		}
	}
}

func TestTripleClickSelectsLine(t *testing.T) {
	rig := newRespRig("first line\nsecond line\nthird line", false)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	x, y := 40, 4+rig.v.lastLineHeight+rig.v.lastLineHeight/2

	rig.click(x, y, time.Second)
	rig.click(x, y, time.Second+120*time.Millisecond)
	rig.click(x, y, time.Second+240*time.Millisecond)
	if got := string(rig.v.text[rig.v.selStart:rig.v.selEnd]); got != "second line" {
		t.Errorf("triple-click should select the whole line; got %q", got)
	}
}

func TestMultiClickWordLineAll(t *testing.T) {
	rig := newRespRig("first line\nsecond line\nthird line", false)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	x, y := 40, 4+rig.v.lastLineHeight+rig.v.lastLineHeight/2
	sel := func() string { return string(rig.v.text[rig.v.selStart:rig.v.selEnd]) }

	rig.click(x, y, time.Second)
	rig.click(x, y, time.Second+120*time.Millisecond)
	if got := sel(); got != "second" {
		t.Errorf("double-click must select the word; got %q", got)
	}
	rig.click(x, y, time.Second+240*time.Millisecond)
	if got := sel(); got != "second line" {
		t.Errorf("triple-click must select the line; got %q", got)
	}
	rig.click(x, y, time.Second+360*time.Millisecond)
	if got := sel(); got != string(rig.v.text) {
		t.Errorf("quadruple-click must select everything; got %q", got)
	}
	rig.click(x, y, time.Second+480*time.Millisecond)
	if rig.v.selStart != rig.v.selEnd {
		t.Errorf("a fifth click must start over with a plain caret; got %q", sel())
	}

	rig.click(x, y, 5*time.Second)
	rig.click(x+40, y, 5*time.Second+120*time.Millisecond)
	if rig.v.selStart != rig.v.selEnd {
		t.Errorf("a second click far from the first must not count as a double-click; got %q", sel())
	}
}

func TestSpansForChunk_NoTrailingDropAfterInsert(t *testing.T) {
	v := NewRequestEditor()
	v.SetText(`{"k":"abc","m":"def"}`)
	v.tokens = syntax.Tokenize(syntax.LangJSON, v.text)
	v.tokensLang = syntax.LangJSON
	v.tokensTxt = len(v.text)
	v.tokensDirty = false

	v.Insert(5, "Y")
	if v.Text() != `{"k":Y"abc","m":"def"}` {
		t.Fatalf("text: %q", v.Text())
	}

	palette := theme.SyntaxPalette{
		String: color.NRGBA{R: 1, A: 255},
		Key:    color.NRGBA{R: 2, A: 255},
	}
	spans := v.spansForChunk(0, len(v.text), palette, false)

	covered := make([]bool, len(v.text))
	colored := make([]color.NRGBA, len(v.text))
	for _, sp := range spans {
		for i := sp.Start; i < sp.End && i < len(covered); i++ {
			covered[i] = true
			colored[i] = sp.Color
		}
	}

	for i := 6; i <= 10; i++ {
		if !covered[i] {
			t.Errorf("byte %d (%q) of first string lost its color: text=%q", i, v.text[i], v.Text())
		}
		if colored[i] != palette.String {
			t.Errorf("byte %d (%q) wrong color: got %+v want %+v", i, v.text[i], colored[i], palette.String)
		}
	}
	for i := 16; i <= 20; i++ {
		if !covered[i] {
			t.Errorf("byte %d (%q) of second string lost its color: text=%q", i, v.text[i], v.Text())
		}
		if colored[i] != palette.String {
			t.Errorf("byte %d (%q) wrong color: got %+v want %+v", i, v.text[i], colored[i], palette.String)
		}
	}
	if covered[5] {
		t.Errorf("inserted byte at position 5 unexpectedly carries a syntax color")
	}
}

func TestSpansForChunk_NoTrailingDropAfterDelete(t *testing.T) {
	v := NewRequestEditor()
	v.SetText(`{"k":"abc","m":"def"}`)
	v.tokens = syntax.Tokenize(syntax.LangJSON, v.text)
	v.tokensLang = syntax.LangJSON
	v.tokensTxt = len(v.text)
	v.tokensDirty = false

	v.DeleteRange(1, 5)
	if v.Text() != `{"abc","m":"def"}` {
		t.Fatalf("text: %q", v.Text())
	}

	palette := theme.SyntaxPalette{
		String: color.NRGBA{R: 1, A: 255},
		Key:    color.NRGBA{R: 2, A: 255},
	}
	spans := v.spansForChunk(0, len(v.text), palette, false)
	covered := make([]bool, len(v.text))
	for _, sp := range spans {
		for i := sp.Start; i < sp.End && i < len(covered); i++ {
			covered[i] = true
		}
	}
	for i := 11; i <= 15; i++ {
		if !covered[i] {
			t.Errorf("byte %d (%q) lost its color after delete: text=%q", i, v.text[i], v.Text())
		}
	}
}

func TestSpansForChunk_StableWithoutEdits(t *testing.T) {
	v := NewRequestEditor()
	v.SetText(`{"k":"v"}`)
	v.tokens = syntax.Tokenize(syntax.LangJSON, v.text)
	v.tokensLang = syntax.LangJSON
	v.tokensTxt = len(v.text)
	v.tokensDirty = false

	palette := theme.SyntaxPalette{
		String: color.NRGBA{R: 1, A: 255},
		Key:    color.NRGBA{R: 2, A: 255},
	}
	want := v.spansForChunk(0, len(v.text), palette, false)
	got := v.spansForChunk(0, len(v.text), palette, false)
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("spansForChunk non-deterministic: %+v vs %+v", want, got)
	}
	if len(got) == 0 {
		t.Fatalf("expected non-empty spans for %q", v.Text())
	}
}

func TestPerformSearch_QueryLongerThanText(t *testing.T) {
	tab := NewRequestTab("t")
	tab.RespEditor.SetText("hi")
	tab.invalidateSearchCache()
	tab.RespSearch.Editor.SetText("longer than text")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if len(tab.RespSearch.spans) != 0 {
		t.Errorf("expected no matches")
	}
}

func TestBytesAndTextAlignment(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ReqEditor.SetText("hello")
	if string(tab.ReqEditor.Bytes()) != tab.ReqEditor.Text() {
		t.Errorf("Bytes/Text mismatch")
	}
	if tab.ReqEditor.Len() != len("hello") {
		t.Errorf("Len mismatch: %d vs %d", tab.ReqEditor.Len(), len("hello"))
	}
}

func TestClipSpansToVars_NoVarsIsIdentity(t *testing.T) {
	spans := []widgets.ColoredSpan{{Start: 0, End: 5}, {Start: 6, End: 9}}
	got := clipSpansToVars(spans, []byte("hello world"))
	if len(got) != 2 || got[0] != spans[0] || got[1] != spans[1] {
		t.Fatalf("spans should pass through unchanged: %+v", got)
	}
}

func TestClipSpansToVars_UnterminatedVarIsIgnored(t *testing.T) {
	spans := []widgets.ColoredSpan{{Start: 0, End: 10}}
	got := clipSpansToVars(spans, []byte("abc{{unclosed"))
	if len(got) != 1 || got[0].End != 10 {
		t.Fatalf("an unterminated {{ must leave spans alone: %+v", got)
	}
}

func TestClipSpansToVars_SplitsAroundVariable(t *testing.T) {
	chunk := []byte("aa{{v}}bb")
	red := color.NRGBA{R: 255, A: 255}
	got := clipSpansToVars([]widgets.ColoredSpan{{Start: 0, End: len(chunk), Color: red}}, chunk)
	want := []widgets.ColoredSpan{
		{Start: 0, End: 2, Color: red},
		{Start: 7, End: 9, Color: red},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("segment %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestClipSpansToVars_SpanFullyInsideVariableIsDropped(t *testing.T) {
	chunk := []byte("{{token}}")
	got := clipSpansToVars([]widgets.ColoredSpan{{Start: 2, End: 7}}, chunk)
	if len(got) != 0 {
		t.Fatalf("a span entirely inside a variable must be dropped: %+v", got)
	}
}

func TestClipSpansToVars_MultipleVarsAndDisjointSpan(t *testing.T) {
	chunk := []byte("x{{a}}y{{b}}z")
	got := clipSpansToVars([]widgets.ColoredSpan{
		{Start: 0, End: len(chunk)},
		{Start: 12, End: 13},
	}, chunk)
	wantStarts := []int{0, 6, 12, 12}
	wantEnds := []int{1, 7, 13, 13}
	if len(got) != len(wantStarts) {
		t.Fatalf("got %+v", got)
	}
	for i := range wantStarts {
		if got[i].Start != wantStarts[i] || got[i].End != wantEnds[i] {
			t.Fatalf("segment %d = [%d,%d), want [%d,%d)", i, got[i].Start, got[i].End, wantStarts[i], wantEnds[i])
		}
	}
}

func TestTextCore_PadAndInvalidateHelpers(t *testing.T) {
	var v RequestEditor
	v.SetText("a\nb\nc\nd")

	v.chunkHeights = []int{1, 2, 3, 4, 5, 6}
	v.padChunkHeights()
	if len(v.chunkHeights) != len(v.lineStarts) {
		t.Fatalf("padChunkHeights should truncate to %d, got %d", len(v.lineStarts), len(v.chunkHeights))
	}
	v.chunkHeights = v.chunkHeights[:1]
	v.padChunkHeights()
	if len(v.chunkHeights) != len(v.lineStarts) {
		t.Fatalf("padChunkHeights should grow to %d, got %d", len(v.lineStarts), len(v.chunkHeights))
	}

	v.wrapPlans = make([]*wrapPlan, len(v.lineStarts)+3)
	v.padWrapPlans()
	if len(v.wrapPlans) != len(v.lineStarts) {
		t.Fatalf("padWrapPlans should truncate to %d, got %d", len(v.lineStarts), len(v.wrapPlans))
	}
	v.wrapPlans = nil
	v.padWrapPlans()
	if len(v.wrapPlans) != len(v.lineStarts) {
		t.Fatalf("padWrapPlans should grow to %d, got %d", len(v.lineStarts), len(v.wrapPlans))
	}

	for i := range v.wrapPlans {
		v.wrapPlans[i] = &wrapPlan{valid: true}
	}
	v.invalidateWrapPlansFrom(2)
	if !v.wrapPlans[0].valid || !v.wrapPlans[1].valid {
		t.Error("lines before the invalidation point must stay valid")
	}
	for i := 2; i < len(v.wrapPlans); i++ {
		if v.wrapPlans[i].valid {
			t.Errorf("line %d should have been invalidated", i)
		}
	}

	for i := range v.wrapPlans {
		v.wrapPlans[i] = &wrapPlan{valid: true}
	}
	v.invalidateWrapPlansFrom(-5)
	for i := range v.wrapPlans {
		if v.wrapPlans[i].valid {
			t.Fatalf("a negative start must clamp to 0 and invalidate line %d", i)
		}
	}

	v.invalidateChunkHeights()
	if len(v.chunkHeights) != 0 {
		t.Error("invalidateChunkHeights must empty the slice")
	}
}

func TestTextCore_SelectedTextClampsOutOfRange(t *testing.T) {
	var v RequestEditor
	v.SetText("abcdef")

	if got := v.SelectedText(); got != "" {
		t.Errorf("an empty selection must yield %q, got %q", "", got)
	}
	v.selStart, v.selEnd = 4, 1
	if got := v.SelectedText(); got != "bcd" {
		t.Errorf("a reversed selection should normalize, got %q", got)
	}
	v.selStart, v.selEnd = -3, 100
	if got := v.SelectedText(); got != "abcdef" {
		t.Errorf("out-of-range bounds should clamp, got %q", got)
	}
}

func TestTextCore_SpansForChunk(t *testing.T) {
	var v RequestEditor
	v.SetText("abcdefghij")
	v.tokens = []syntax.Token{
		{Start: 0, Len: 3},
		{Start: 3, Len: 3},
		{Start: 6, Len: 4},
	}
	pal := theme.Syntax

	if got := v.spansForChunk(5, 5, pal, false); got != nil {
		t.Error("an empty chunk range must produce no spans")
	}
	if got := v.spansForChunk(20, 30, pal, false); got != nil {
		t.Error("a chunk past every token must produce no spans")
	}

	got := v.spansForChunk(2, 7, pal, false)
	if len(got) != 3 {
		t.Fatalf("want 3 clipped spans, got %d (%+v)", len(got), got)
	}
	if got[0].Start != 0 || got[0].End != 1 {
		t.Errorf("first span should be clipped to the chunk start: %+v", got[0])
	}
	if got[2].Start != 4 || got[2].End != 5 {
		t.Errorf("last span should be clipped to the chunk end: %+v", got[2])
	}

	v.tokens = nil
	if got := v.spansForChunk(0, 5, pal, false); got != nil {
		t.Error("no tokens must produce no spans")
	}
}

func TestTextCore_SetScrollCaretIsInert(t *testing.T) {
	var v RequestEditor
	v.SetText("hello")
	v.scrollY = 17
	v.SetScrollCaret(true)
	v.SetScrollCaret(false)
	if v.scrollY != 17 {
		t.Errorf("SetScrollCaret must not move the viewport, scrollY = %d", v.scrollY)
	}
}

func TestCoordToByteOffset_NoWrap_RoundsToNearestChar(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abcdef")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	gtx := makeTestGtx()
	adv := fixed.I(8)

	if got := v.coordToByteOffset(gtx, 22, 0, adv, 10, 200, false); got != 3 {
		t.Errorf("click on right half of a glyph should place caret after it; got %d, want 3", got)
	}
	if got := v.coordToByteOffset(gtx, 17, 0, adv, 10, 200, false); got != 2 {
		t.Errorf("click on left half of a glyph should place caret before it; got %d, want 2", got)
	}
}

func htmlLikeText() string {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		io.WriteString(&b, "<div id="+strconv.Itoa(i)+">")
		for j := 0; j < 60; j++ {
			b.WriteString(" content word")
		}
		b.WriteString("</div>\n")
	}
	return b.String()
}

func (rig *respRig) bottomGap() int {
	return rig.v.lastTotalH - rig.v.lastViewportH - rig.v.scrollY
}

func (rig *respRig) topAnchor() (int, int) {
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0),
	}
	adv := measureCharAdvance(rig.shaper, font.Font{}, unit.Sp(13), gtx)
	innerW := rig.size.X - 2*4
	return rig.v.scrollAnchor(rig.v.lastLineHeight, adv, innerW, rig.wrap)
}

func TestResizeRoundTripReturnsToSamePlace(t *testing.T) {
	rig := newRespRig(htmlLikeText(), true)
	rig.size.X = 400
	now := time.Unix(1700000000, 0)
	for i := 0; i < 3; i++ {
		rig.frame(now)
	}
	rig.v.SetScrollY(rig.v.lastTotalH / 2)
	rig.frame(now)
	rig.frame(now)

	v := rig.v
	startLine, startSub := rig.topAnchor()
	if startLine == 0 && startSub == 0 {
		t.Fatalf("setup: expected mid-document, top at 0/0")
	}

	for w := 392; w >= 320; w -= 8 {
		rig.size.X = w
		rig.frame(now)
	}
	for w := 328; w <= 400; w += 8 {
		rig.size.X = w
		rig.frame(now)
	}
	rig.frame(now)
	rig.frame(now)

	endLine, endSub := rig.topAnchor()
	if endLine != startLine || endSub < startSub-1 || endSub > startSub+1 {
		t.Errorf("round-trip drag moved visible content: top %d/%d -> %d/%d (scrollY %d, lineH %d)",
			startLine, startSub, endLine, endSub, v.scrollY, v.lastLineHeight)
	}
}

func (rig *respRig) subRowRem() int {
	line, sub := rig.topAnchor()
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0),
	}
	adv := measureCharAdvance(rig.shaper, font.Font{}, unit.Sp(13), gtx)
	innerW := rig.size.X - 2*4
	return rig.v.scrollY - rig.v.scrollYForAnchor(line, sub, rig.v.lastLineHeight, adv, innerW, rig.wrap)
}

func TestResizePreservesSubRowOffset(t *testing.T) {
	rig := newRespRig(htmlLikeText(), true)
	rig.size.X = 400
	now := time.Unix(1700000000, 0)
	for i := 0; i < 3; i++ {
		rig.frame(now)
	}

	rig.v.SetScrollY(20*rig.v.lastLineHeight + 7)
	rig.frame(now)
	if rem := rig.subRowRem(); rem != 7 {
		t.Fatalf("setup: sub-row remainder = %d, want 7", rem)
	}

	rig.size.X = 360
	rig.frame(now)
	rig.frame(now)

	if rem := rig.subRowRem(); rem != 7 {
		t.Errorf("resize snapped the view to a whole row: sub-row remainder %d, want 7 (scrollY=%d lineH=%d)",
			rem, rig.v.scrollY, rig.v.lastLineHeight)
	}
}

func TestResizeAtBottomStaysAtBottom(t *testing.T) {
	rig := newRespRig(htmlLikeText(), true)
	rig.size.X = 400
	now := time.Unix(1700000000, 0)
	for i := 0; i < 3; i++ {
		rig.frame(now)
	}
	for i := 0; i < 5; i++ {
		rig.v.SetScrollY(1 << 30)
		rig.frame(now)
	}
	v := rig.v
	if v.scrollY <= 0 {
		t.Fatalf("setup: scrollY=%d", v.scrollY)
	}
	if g := rig.bottomGap(); g != 0 {
		t.Fatalf("setup: not at bottom, gap=%d", g)
	}

	for w := 392; w >= 320; w -= 8 {
		rig.size.X = w
		rig.frame(now)
		if g := rig.bottomGap(); g < 0 || g > v.lastLineHeight {
			t.Fatalf("width %d: viewer left the end mid-drag, gap=%dpx (lineH=%d)", w, g, v.lastLineHeight)
		}
	}
	rig.frame(now)
	rig.frame(now)

	if g := rig.bottomGap(); g < 0 || g > v.lastLineHeight {
		t.Errorf("after resizing at bottom the viewer drifted %dpx from the end (lineH=%d totalH=%d viewH=%d scrollY=%d)",
			g, v.lastLineHeight, v.lastTotalH, v.lastViewportH, v.scrollY)
	}
}

func resizeRigText() string {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		b.WriteString("line " + padZero(strconv.Itoa(i), 2) + ": ")
		b.WriteString(strings.Repeat("abcdefghij ", 10))
		b.WriteByte('\n')
	}
	return b.String()
}

func (rig *respRig) topSourceLine() int {
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         time.Unix(1700000000, 0),
	}
	adv := measureCharAdvance(rig.shaper, font.Font{}, unit.Sp(13), gtx)
	pad := 4
	innerW := rig.size.X - 2*pad
	line, _ := rig.v.firstChunkAtFn(rig.v.scrollY, rig.v.lastLineHeight, adv, innerW, rig.wrap)
	return line
}

func TestResizeKeepsResponseTextAnchored(t *testing.T) {
	cases := []struct {
		name    string
		startW  int
		endW    int
		scrollY int
	}{
		{"narrow", 400, 250, 15 * 18},
		{"widen", 400, 620, 15 * 18},
		{"narrow-unaligned", 400, 250, 15*18 + 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRespRig(resizeRigText(), true)
			rig.size.X = tc.startW
			now := time.Unix(1700000000, 0)
			for i := 0; i < 3; i++ {
				rig.frame(now)
			}

			rig.v.scrollY = tc.scrollY
			rig.frame(now)

			before := rig.topSourceLine()
			if before == 0 {
				t.Fatalf("setup: expected to be scrolled past the first line, got top line %d", before)
			}

			rig.size.X = tc.endW
			rig.frame(now)
			rig.frame(now)

			after := rig.topSourceLine()
			if after != before {
				t.Errorf("response text jumped on resize %d->%d: top source line was %d, became %d",
					tc.startW, tc.endW, before, after)
			}
		})
	}
}

func makeTestGtx() layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         time.Now(),
	}
}

func TestResponseSelection_DefaultsZero(t *testing.T) {
	v := NewResponseViewer()
	s, e := v.Selection()
	if s != 0 || e != 0 {
		t.Errorf("default Selection = (%d,%d), want (0,0)", s, e)
	}
}

func TestSetScrollCaret_NoPanicNoEffect(t *testing.T) {
	v := NewResponseViewer()
	v.SetScrollCaret(true)
	v.SetScrollCaret(false)
}

func TestSetScrollY_NegativeClamps(t *testing.T) {
	v := NewResponseViewer()
	v.SetScrollY(-100)
	if v.GetScrollY() != 0 {
		t.Errorf("expected clamp to 0, got %d", v.GetScrollY())
	}
}

func TestSetScrollY_ClampsToContentBounds(t *testing.T) {
	v := NewResponseViewer()
	v.lastTotalH = 1000
	v.lastViewportH = 200
	v.SetScrollY(5000)
	if v.GetScrollY() != 800 {
		t.Errorf("expected clamp to 800, got %d", v.GetScrollY())
	}
}

func TestSetScrollY_ZeroContentMaxClampsToZero(t *testing.T) {
	v := NewResponseViewer()
	v.lastTotalH = 50
	v.lastViewportH = 200
	v.SetScrollY(100)
	if v.GetScrollY() != 0 {
		t.Errorf("expected clamp to 0 when viewport>total, got %d", v.GetScrollY())
	}
}

func TestSetScrollY_NoClampWhenLayoutUnseeded(t *testing.T) {
	v := NewResponseViewer()

	v.SetScrollY(123)
	if v.GetScrollY() != 123 {
		t.Errorf("without layout info, scrollY should be kept; got %d", v.GetScrollY())
	}
}

func TestSetScrollX_NegativeClamps(t *testing.T) {
	v := NewResponseViewer()
	v.SetScrollX(-50)
	if v.GetScrollX() != 0 {
		t.Errorf("SetScrollX(-50) = %d, want 0", v.GetScrollX())
	}
}

func TestSetScrollX_PositivePreserved(t *testing.T) {
	v := NewResponseViewer()
	v.SetScrollX(42)
	if v.GetScrollX() != 42 {
		t.Errorf("SetScrollX(42) = %d, want 42", v.GetScrollX())
	}
}

func TestLineForByteOffset(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("a\nbb\nccc\nd")

	cases := []struct {
		off  int
		want int
	}{
		{0, 0},
		{1, 0},
		{2, 1},
		{3, 1},
		{5, 2},
		{7, 2},
		{9, 3},
		{12, 3},
	}
	for _, tc := range cases {
		if got := v.lineForByteOffset(tc.off); got != tc.want {
			t.Errorf("lineForByteOffset(%d) = %d, want %d (lineStarts=%v)", tc.off, got, tc.want, v.lineStarts)
		}
	}
}

func TestLineForByteOffset_Empty(t *testing.T) {
	v := NewResponseViewer()
	if got := v.lineForByteOffset(0); got != 0 {
		t.Errorf("empty: got %d", got)
	}
	if got := v.lineForByteOffset(999); got != 0 {
		t.Errorf("empty out-of-range: got %d", got)
	}
}

func TestLineForByteOffset_NegativeReturnsZero(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("a\nb")
	if got := v.lineForByteOffset(-100); got != 0 {
		t.Errorf("negative offset: got %d", got)
	}
}

func TestMoveCaret_NoExtendCollapsesSelection(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abcdef")
	v.selStart, v.selEnd = 1, 4
	v.moveCaret(2, false)
	if v.selStart != 2 || v.selEnd != 2 {
		t.Errorf("moveCaret(no-extend) should collapse to (2,2); got (%d,%d)", v.selStart, v.selEnd)
	}
}

func TestMoveCaret_ExtendKeepsAnchor(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abcdef")
	v.selStart, v.selEnd = 1, 1
	v.moveCaret(4, true)
	if v.selStart != 1 || v.selEnd != 4 {
		t.Errorf("moveCaret(extend) should keep anchor and move end; got (%d,%d)", v.selStart, v.selEnd)
	}
}

func TestMoveCaret_ClampsOutOfRange(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc")
	v.moveCaret(-5, false)
	if v.selStart != 0 || v.selEnd != 0 {
		t.Errorf("negative not clamped to 0; got (%d,%d)", v.selStart, v.selEnd)
	}
	v.moveCaret(1000, false)
	if v.selStart != 3 || v.selEnd != 3 {
		t.Errorf("over-end not clamped; got (%d,%d)", v.selStart, v.selEnd)
	}
}

func TestMoveCaret_ResetsDragActive(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc")
	v.dragActive = true
	v.moveCaret(1, false)
	if v.dragActive {
		t.Errorf("dragActive should be reset")
	}
}

func TestCharLeft(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("aбc")
	cases := []struct{ in, want int }{
		{0, 0},
		{1, 0},
		{3, 1},
		{4, 3},
		{-5, 0},
	}
	for _, tc := range cases {
		if got := v.charLeft(tc.in); got != tc.want {
			t.Errorf("charLeft(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestCharRight(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("aбc")
	cases := []struct{ in, want int }{
		{0, 1},
		{1, 3},
		{3, 4},
		{4, 4},
		{100, 4},
	}
	for _, tc := range cases {
		if got := v.charRight(tc.in); got != tc.want {
			t.Errorf("charRight(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestWordLeft(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("foo bar  baz")

	if got := v.wordLeft(11); got != 9 {
		t.Errorf("wordLeft(11)=%d, want 9", got)
	}

	if got := v.wordLeft(9); got != 4 {
		t.Errorf("wordLeft(9)=%d, want 4", got)
	}
	if got := v.wordLeft(0); got != 0 {
		t.Errorf("wordLeft(0)=%d, want 0", got)
	}
	if got := v.wordLeft(-3); got != 0 {
		t.Errorf("wordLeft(-3)=%d, want 0", got)
	}
}

func TestWordRight(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("foo bar  baz")

	if got := v.wordRight(0); got != 4 {
		t.Errorf("wordRight(0)=%d, want 4", got)
	}

	if got := v.wordRight(4); got != 9 {
		t.Errorf("wordRight(4)=%d, want 9", got)
	}
	if got := v.wordRight(12); got != 12 {
		t.Errorf("wordRight(12)=%d, want 12", got)
	}
	if got := v.wordRight(999); got != 12 {
		t.Errorf("wordRight past-end should clamp; got %d", got)
	}
}

func TestWordRightStaysOnLine(t *testing.T) {
	v := NewResponseViewer()
	body := "{\n    \"phoneNumber\": 123456789,\n\t\"force\": true\n}"
	v.SetText(body)

	valueStart := strings.Index(body, "123456789")
	lineEnd := strings.Index(body[valueStart:], "\n") + valueStart

	if got := v.wordRight(valueStart); got != lineEnd {
		t.Fatalf("wordRight from the start of the value = %d (%q), want %d (end of its line)",
			got, body[got:min(got+6, len(body))], lineEnd)
	}

	next := v.wordRight(lineEnd)
	wantNext := strings.Index(body, "force")
	if next != wantNext {
		t.Fatalf("wordRight from the line end = %d (%q), want %d (first word of the next line)",
			next, body[next:min(next+6, len(body))], wantNext)
	}
}

func TestColumnAt(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc\nпривет")
	if got := v.columnAt(0); got != 0 {
		t.Errorf("columnAt(0)=%d, want 0", got)
	}
	if got := v.columnAt(2); got != 2 {
		t.Errorf("columnAt(2)=%d, want 2", got)
	}
	if got := v.columnAt(3); got != 3 {
		t.Errorf("columnAt(3)=%d, want 3 (end of first line)", got)
	}

	if got := v.columnAt(4); got != 0 {
		t.Errorf("columnAt(4)=%d, want 0 (start of 'привет')", got)
	}

	if got := v.columnAt(6); got != 1 {
		t.Errorf("columnAt(6)=%d, want 1", got)
	}

	if got := v.columnAt(16); got != 6 {
		t.Errorf("columnAt(16)=%d, want 6", got)
	}
}

func TestOffsetAtColumn(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc\nпривет")

	if got := v.offsetAtColumn(0, 0); got != 0 {
		t.Errorf("offsetAtColumn(0,0)=%d, want 0", got)
	}
	if got := v.offsetAtColumn(0, 2); got != 2 {
		t.Errorf("offsetAtColumn(0,2)=%d, want 2", got)
	}
	if got := v.offsetAtColumn(0, 99); got != 3 {
		t.Errorf("offsetAtColumn(0,99) should clamp to lineEnd=3, got %d", got)
	}
	if got := v.offsetAtColumn(0, -1); got != 0 {
		t.Errorf("offsetAtColumn(0,-1)=%d, want 0", got)
	}

	if got := v.offsetAtColumn(4, 1); got != 6 {
		t.Errorf("offsetAtColumn(4,1) for 'п' should advance 2 bytes; got %d", got)
	}
	if got := v.offsetAtColumn(4, 6); got != 16 {
		t.Errorf("offsetAtColumn(4,6) should walk all 6 runes; got %d", got)
	}
}

func TestLineUp_FromSecondLine(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abcde\nfghij")

	if got := v.lineUp(8, 2); got != 2 {
		t.Errorf("lineUp(8,2)=%d, want 2", got)
	}
}

func TestLineUp_FromFirstLineReturnsZero(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abcde\nfghij")
	if got := v.lineUp(3, 3); got != 0 {
		t.Errorf("lineUp from first line should be 0; got %d", got)
	}
}

func TestLineDown(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abcde\nfghij\nklmno")

	if got := v.lineDown(2, 2); got != 8 {
		t.Errorf("lineDown(2,2)=%d, want 8", got)
	}
}

func TestLineDown_FromLastLineGoesToEOF(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("ab\ncd")
	if got := v.lineDown(4, 1); got != 5 {
		t.Errorf("lineDown from last line should clamp to len(text)=5; got %d", got)
	}
}

func TestLineDown_CRLFConsumed(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("ab\r\ncd")

	if got := v.lineDown(0, 1); got != 5 {
		t.Errorf("lineDown across CRLF; got %d, want 5", got)
	}
}

func TestVisualXAt_NilShaperReturnsZero(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("hello\nworld")
	if got := v.visualXAt(3, makeTestGtx(), 200); got != 0 {
		t.Errorf("with nil shaper, visualXAt should degrade to 0; got %d", got)
	}
}

func TestWrapLineMoveX_NoShaper_BoundaryBehavior(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("aa\nbb\ncc")
	gtx := makeTestGtx()

	if got := v.wrapLineMoveX(0, 0, +1, gtx, 100); got != 3 {
		t.Errorf("wrapLineMoveX down: got %d, want 3 (next line start)", got)
	}

	if got := v.wrapLineMoveX(7, 0, +1, gtx, 100); got != len(v.text) {
		t.Errorf("wrapLineMoveX down from last line; got %d, want %d", got, len(v.text))
	}

	if got := v.wrapLineMoveX(0, 0, -1, gtx, 100); got != 0 {
		t.Errorf("wrapLineMoveX up from line 0; got %d, want 0", got)
	}

	if got := v.wrapLineMoveX(3, 0, -1, gtx, 100); got != 0 {
		t.Errorf("wrapLineMoveX up from line 1; got %d, want 0", got)
	}
}

func TestEnsureCaretVisible_NoopWithoutLayout(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("hello")
	v.selEnd = 2
	v.scrollY = 999
	v.ensureCaretVisible()
	if v.scrollY != 999 {
		t.Errorf("without lastLineHeight, ensureCaretVisible must be a no-op; got scrollY=%d", v.scrollY)
	}
}

func TestEnsureCaretVisible_ScrollsUp(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2\nL3\nL4")
	v.lastLineHeight = 10
	v.lastViewportH = 25
	v.lastTotalH = 50
	v.padChunkHeights()
	v.scrollY = 30
	v.selEnd = 0
	v.ensureCaretVisible()
	if v.scrollY != 0 {
		t.Errorf("expected scrollY snapped up to 0, got %d", v.scrollY)
	}
}

func TestEnsureCaretVisible_ScrollsDown(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2\nL3\nL4")
	v.lastLineHeight = 10
	v.lastViewportH = 20
	v.lastTotalH = 50
	v.padChunkHeights()
	v.scrollY = 0

	v.selEnd = len(v.text)
	v.ensureCaretVisible()
	if v.scrollY != 30 {
		t.Errorf("expected scrollY=30, got %d", v.scrollY)
	}
}

func TestEnsureCaretVisible_UsesPerChunkHeightWhenAvailable(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2")
	v.lastLineHeight = 10
	v.lastViewportH = 20
	v.lastTotalH = 100
	v.padChunkHeights()

	v.chunkHeights[0] = 40
	v.scrollY = 0
	v.selEnd = 7
	v.ensureCaretVisible()

	if v.scrollY != 40 {
		t.Errorf("expected scrollY=40 reflecting tall chunkHeights[0]=40, got %d", v.scrollY)
	}
}

func TestFirstChunkAtFn_ZeroY(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	idx, acc := v.firstChunkAtFn(0, 10, fixed.I(8), 200, false)
	if idx != 0 || acc != 0 {
		t.Errorf("y=0 should return (0,0); got (%d,%d)", idx, acc)
	}
}

func TestFirstChunkAtFn_MidContent(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2\nL3")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}

	idx, acc := v.firstChunkAtFn(15, 10, fixed.I(8), 200, false)
	if idx != 1 || acc != 10 {
		t.Errorf("y=15: got (%d,%d), want (1,10)", idx, acc)
	}
}

func TestFirstChunkAtFn_BeyondLast(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	idx, acc := v.firstChunkAtFn(9999, 10, fixed.I(8), 200, false)
	if idx != len(v.chunkHeights) || acc != 20 {
		t.Errorf("beyond last: got (%d,%d), want (%d,%d)", idx, acc, len(v.chunkHeights), 20)
	}
}

func TestFirstChunkAtFn_ZeroHeightFallsBackToEstimate(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2")
	v.padChunkHeights()

	idx, acc := v.firstChunkAtFn(15, 10, fixed.I(8), 200, false)
	if idx != 1 || acc != 10 {
		t.Errorf("estimate path: got (%d,%d), want (1,10)", idx, acc)
	}
}

func TestCoordToByteOffset_GuardsReturnZero(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc")
	v.padChunkHeights()
	gtx := makeTestGtx()
	if got := v.coordToByteOffset(gtx, 0, 0, 0, 10, 100, false); got != 0 {
		t.Errorf("zero advance must return 0; got %d", got)
	}
	if got := v.coordToByteOffset(gtx, 0, 0, fixed.I(8), 0, 100, false); got != 0 {
		t.Errorf("zero lineHeight must return 0; got %d", got)
	}
	empty := NewResponseViewer()

	empty.lineStarts = empty.lineStarts[:0]
	if got := empty.coordToByteOffset(gtx, 0, 0, fixed.I(8), 10, 100, false); got != 0 {
		t.Errorf("empty lineStarts must return 0; got %d", got)
	}
}

func TestCoordToByteOffset_NoWrap_FirstLineCol(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abcdef\nXYZ")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	gtx := makeTestGtx()
	adv := fixed.I(8)

	if got := v.coordToByteOffset(gtx, 24, 0, adv, 10, 200, false); got != 3 {
		t.Errorf("col 3 expected byte 3; got %d", got)
	}
}

func TestCoordToByteOffset_NoWrap_BeyondLineClampsToEnd(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("ab\nXYZ")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	gtx := makeTestGtx()
	adv := fixed.I(8)

	if got := v.coordToByteOffset(gtx, 1000, 0, adv, 10, 200, false); got != 2 {
		t.Errorf("clamp to line end: got %d, want 2", got)
	}
}

func TestCoordToByteOffset_NoWrap_NegativeXClampsToCol0(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc\nXYZ")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	gtx := makeTestGtx()
	adv := fixed.I(8)
	if got := v.coordToByteOffset(gtx, -50, 0, adv, 10, 200, false); got != 0 {
		t.Errorf("negative X should clamp to 0; got %d", got)
	}
}

func TestCoordToByteOffset_NoWrap_NegativeYClampsToZero(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc\nXYZ")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	gtx := makeTestGtx()
	adv := fixed.I(8)

	v.scrollY = 5
	if got := v.coordToByteOffset(gtx, 8, -100, adv, 10, 200, false); got != 1 {
		t.Errorf("negative Y -> first line, col 1 -> byte 1; got %d", got)
	}
}

func TestCoordToByteOffset_NoWrap_PicksSecondLine(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc\nXYZW")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	gtx := makeTestGtx()
	adv := fixed.I(8)

	if got := v.coordToByteOffset(gtx, 16, 15, adv, 10, 200, false); got != 6 {
		t.Errorf("line1 col2 expected byte 6; got %d", got)
	}
}

func TestCoordToByteOffset_NoWrap_BeyondLastChunkReturnsTextEnd(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("a\nb")
	v.padChunkHeights()

	gtx := makeTestGtx()
	adv := fixed.I(8)

	v.chunkHeights = v.chunkHeights[:0]
	if got := v.coordToByteOffset(gtx, 0, 0, adv, 10, 200, false); got != len(v.text) {
		t.Errorf("empty chunkHeights -> chunkIdx=-1 path; got %d, want %d", got, len(v.text))
	}
}

func TestCoordToByteOffset_Wrap_NilShaperReturnsChunkStart(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("hello world\nXYZ")
	v.padChunkHeights()
	for i := range v.chunkHeights {
		v.chunkHeights[i] = 10
	}
	gtx := makeTestGtx()
	adv := fixed.I(8)

	if got := v.coordToByteOffset(gtx, 10, 15, adv, 10, 200, true); got != 12 {
		t.Errorf("wrap+nil shaper: expected chunkStart=12; got %d", got)
	}
}

func TestWordBoundsAt(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("hello world\nfoo.bar")
	cases := []struct {
		name               string
		byteOff            int
		wantStart, wantEnd int
	}{
		{"start of first word", 0, 0, 5},
		{"middle of word", 2, 0, 5},
		{"on space (separator run)", 5, 5, 6},
		{"on word 'w' (start of second word)", 6, 6, 11},
		{"on newline (clamps to line end, selects trailing word)", 11, 6, 11},
		{"start of foo (after newline)", 12, 12, 15},
		{"on dot separator", 15, 15, 16},
		{"on bar word", 17, 16, 19},
		{"at EOF (walks back into trailing word)", 19, 16, 19},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotS, gotE := v.wordBoundsAt(tc.byteOff)
			if gotS != tc.wantStart || gotE != tc.wantEnd {
				t.Errorf("wordBoundsAt(%d) = (%d,%d); want (%d,%d) — sel=%q",
					tc.byteOff, gotS, gotE, tc.wantStart, tc.wantEnd, string(v.text[gotS:gotE]))
			}
		})
	}
}

func TestWordBoundsAt_QuotesAndHyphens(t *testing.T) {
	v := NewResponseViewer()
	v.SetText(`"my-key": "Content-Type"`)

	cases := []struct {
		name               string
		byteOff            int
		wantStart, wantEnd int
		wantSel            string
	}{
		{"on opening quote", 0, 0, 1, `"`},
		{"on m of my-key", 1, 1, 3, "my"},
		{"on hyphen of my-key", 3, 3, 4, "-"},
		{"on k of key", 4, 4, 7, "key"},
		{"on closing quote of my-key", 7, 7, 8, `"`},
		{"on C of Content-Type", 11, 11, 18, "Content"},
		{"on hyphen of Content-Type", 18, 18, 19, "-"},
		{"on T of Type", 19, 19, 23, "Type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotS, gotE := v.wordBoundsAt(tc.byteOff)
			gotSel := string(v.text[gotS:gotE])
			if gotS != tc.wantStart || gotE != tc.wantEnd {
				t.Errorf("wordBoundsAt(%d) = (%d,%d) %q; want (%d,%d) %q",
					tc.byteOff, gotS, gotE, gotSel, tc.wantStart, tc.wantEnd, tc.wantSel)
			}
		})
	}
}

func TestWordBoundsAt_AtSign(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("634634634@c.us")

	cases := []struct {
		name               string
		byteOff            int
		wantStart, wantEnd int
		wantSel            string
	}{
		{"on digits before @", 3, 0, 9, "634634634"},
		{"on @", 9, 9, 10, "@"},
		{"on c after @", 10, 10, 11, "c"},
		{"on us after dot", 12, 12, 14, "us"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotS, gotE := v.wordBoundsAt(tc.byteOff)
			gotSel := string(v.text[gotS:gotE])
			if gotS != tc.wantStart || gotE != tc.wantEnd {
				t.Errorf("wordBoundsAt(%d) = (%d,%d) %q; want (%d,%d) %q",
					tc.byteOff, gotS, gotE, gotSel, tc.wantStart, tc.wantEnd, tc.wantSel)
			}
		})
	}
}

func TestSourceLineBoundsAt(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("line one\nsecond\r\nthird")
	cases := []struct {
		name               string
		byteOff            int
		wantStart, wantEnd int
	}{
		{"first line start", 0, 0, 8},
		{"first line middle", 4, 0, 8},
		{"first line end", 8, 0, 8},
		{"after first newline (= second line start)", 9, 9, 15},
		{"middle of second line", 12, 9, 15},
		{"after second newline", 17, 17, 22},
		{"in third line", 19, 17, 22},
		{"at EOF", 22, 17, 22},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotS, gotE := v.sourceLineBoundsAt(tc.byteOff)
			if gotS != tc.wantStart || gotE != tc.wantEnd {
				t.Errorf("sourceLineBoundsAt(%d) = (%d,%d); want (%d,%d) — sel=%q",
					tc.byteOff, gotS, gotE, tc.wantStart, tc.wantEnd, string(v.text[gotS:gotE]))
			}
		})
	}
}

func TestSelectAll(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("hello world")
	v.SelectAll()
	if v.selStart != 0 || v.selEnd != 11 {
		t.Errorf("SelectAll: got selection [%d,%d), want [0,11)", v.selStart, v.selEnd)
	}
	if got := v.SelectedText(); got != "hello world" {
		t.Errorf("SelectAll: SelectedText = %q, want full text", got)
	}
}

func TestScratchBuffersIndependent(t *testing.T) {
	v := NewResponseViewer()
	v.SetText(scratchBody())
	gtx, shaper, fnt := scratchSetup(&v.textCore)

	const paintLine = 40
	chunkStart, chunkEnd := v.lineStarts[paintLine], v.lineStarts[paintLine+1]
	v.paintScratch = widgets.ShapeChunkForWrapInto(v.paintScratch, shaper, fnt, v.layoutSize,
		gtx, v.text[chunkStart:chunkEnd], 600)
	painted := v.paintScratch
	if len(painted) < 100 {
		t.Fatalf("paint path produced %d glyphs, expected a long line", len(painted))
	}
	before := append([]widgets.WrapGlyph(nil), painted...)
	wantX, wantLine := widgets.CaretXYInWrap(painted, 300)

	for line := 0; line < 12; line++ {
		s, e := v.lineStarts[line], v.lineStarts[line+1]
		v.wrapCaretXY(line, s, e, s+3, gtx, 600)
		v.wrapByteAt(line, s, e, 120, 0, gtx, 600)
		v.wrapMaxLineOf(line, s, e, gtx, 600)
	}

	if len(painted) != len(before) {
		t.Fatalf("painted slice length changed: %d, want %d", len(painted), len(before))
	}
	for i := range painted {
		if painted[i] != before[i] {
			t.Fatalf("hit-test overwrote painted glyph %d of %d", i, len(painted))
		}
	}
	if gotX, gotLine := widgets.CaretXYInWrap(painted, 300); gotX != wantX || gotLine != wantLine {
		t.Fatalf("caret over painted glyphs = (%d,%d), want (%d,%d)", gotX, gotLine, wantX, wantLine)
	}
	if len(v.paintScratch) > 0 && len(v.hitScratch) > 0 &&
		&v.paintScratch[0] == &v.hitScratch[0] {
		t.Fatal("paint and hit-test scratch share a backing array")
	}
}

func TestResponseScrollbarFadeOnHover(t *testing.T) {
	var lines []string
	for i := 0; i < 200; i++ {
		lines = append(lines, "line of response content that is long enough to overflow horizontally too")
	}
	rig := newRespRig(strings.Join(lines, "\n"), false)

	var r input.Router
	ops := new(op.Ops)
	size := rig.size
	keepVisible := false
	now := time.Unix(1700000000, 0)
	frame := func() {
		now = now.Add(40 * time.Millisecond)
		ops.Reset()
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
			Now:         now,
			Source:      r.Source(),
		}
		layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				return ResponseViewerStyle{
					Viewer:   rig.v,
					Shaper:   rig.shaper,
					TextSize: unit.Sp(13),
					Wrap:     false,
					Padding:  unit.Dp(4),
				}.Layout(gtx)
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return rig.v.LayoutScrollbarHover(gtx, keepVisible)
			}),
		)
		r.Frame(ops)
	}

	for i := 0; i < 3; i++ {
		frame()
	}
	if f := rig.v.ScrollbarFade(); f != 0 {
		t.Fatalf("fade should start at 0 (not hovered), got %v", f)
	}

	cx, cy := size.X/2, size.Y/2
	for i := 0; i < 6; i++ {
		r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(cx), float32(cy)), Source: pointer.Mouse})
		frame()
	}
	if f := rig.v.ScrollbarFade(); f <= 0 {
		t.Fatalf("fade should rise above 0 while hovering the editor, got %v", f)
	}

	rightX := size.X - 3
	for i := 0; i < 6; i++ {
		r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(rightX), float32(cy)), Source: pointer.Mouse})
		frame()
	}
	if f := rig.v.ScrollbarFade(); f <= 0 {
		t.Fatalf("fade must stay > 0 while the cursor is over the vertical scrollbar, got %v", f)
	}

	keepVisible = true
	for i := 0; i < 12; i++ {
		r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(size.X+500), float32(size.Y+500)), Source: pointer.Mouse})
		frame()
	}
	if f := rig.v.ScrollbarFade(); f != 1 {
		t.Fatalf("fade must stay fully visible while dragging even with the pointer outside, got %v", f)
	}

	keepVisible = false
	for i := 0; i < 12; i++ {
		r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(size.X+500), float32(size.Y+500)), Source: pointer.Mouse})
		frame()
	}
	if f := rig.v.ScrollbarFade(); f != 0 {
		t.Fatalf("fade should fall back to 0 after the pointer leaves and drag ends, got %v", f)
	}
}

func TestJumpToEndKeepsScrollAnchorConsistent(t *testing.T) {
	rig := newRespRig(bigPrettyLines(50000), true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	rig.click(40, 40, 10*time.Millisecond)

	rig.r.Queue(key.Event{Name: key.NameEnd, Modifiers: key.ModShortcut, State: key.Press})
	rig.frame(time.Unix(1700000000, 0).Add(50 * time.Millisecond))

	v := rig.v
	wantLine, wantAccum := v.firstChunkAtFn(v.scrollY, v.lastLineHeight, 0, rig.size.X, true)
	if wantLine == 0 && v.scrollY > v.lastLineHeight {
		t.Fatalf("anchor collapsed to line 0 at scrollY=%d", v.scrollY)
	}
	if gap := v.scrollY - wantAccum; gap < 0 || gap > v.lastLineHeight {
		t.Errorf("anchor %d px off from scrollY=%d (line %d)", gap, v.scrollY, wantLine)
	}
}

func TestSearch_StaleCacheRebuiltOnTextChange(t *testing.T) {
	tab := NewRequestTab("t")
	tab.RespEditor.SetText("alpha beta")
	tab.RespSearch.Editor.SetText("alpha")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if got := len(tab.RespSearch.spans); got != 1 {
		t.Fatalf("expected 1 match, got %d", got)
	}

	tab.RespEditor.SetText("gamma delta alpha")
	tab.RespSearch.recompute(tab.RespEditor.Text())
	if got := len(tab.RespSearch.spans); got != 1 {
		t.Fatalf("expected 1 match after the swap, got %d", got)
	}
	m := tab.RespSearch.spans[0]
	if got := tab.RespEditor.Text()[m.start:m.end]; got != "alpha" {
		t.Errorf("stale cache: span [%d,%d) covers %q", m.start, m.end, got)
	}
}

func newSearchEditorRig(txt string, wrap bool) *searchRig {
	rig := &searchRig{
		ops:    new(op.Ops),
		shaper: text.NewShaper(text.WithCollection(gofont.Collection())),
		ed:     NewRequestEditor(),
		box:    &SearchBox{},
		size:   image.Pt(400, 300),
		wrap:   wrap,
	}
	rig.ed.SetText(txt)
	return rig
}

func TestSearchReseedsFromNewSelection(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ReqEditor.SetText(`{"name":"alice","role":"admin"}`)

	var r input.Router
	gtx := layout.Context{Ops: new(op.Ops), Source: r.Source()}

	tab.toggleSearch(gtx, &tab.ReqSearch, &tab.ReqEditor)
	tab.ReqSearch.Editor.SetText("name")
	tab.ReqSearch.refresh(&tab.ReqEditor, tab.ReqEditor.Text(), true)
	if got := len(tab.ReqSearch.spans); got != 1 {
		t.Fatalf("expected 1 match for %q, got %d", "name", got)
	}

	idx := strings.Index(tab.ReqEditor.Text(), "role")
	tab.ReqEditor.selStart = idx
	tab.ReqEditor.selEnd = idx + len("role")
	if got := tab.ReqEditor.SelectedText(); got != "role" {
		t.Fatalf("selection setup failed, got %q", got)
	}

	tab.toggleSearch(gtx, &tab.ReqSearch, &tab.ReqEditor)
	if got := tab.ReqSearch.Editor.Text(); got != "role" {
		t.Fatalf("search box not reseeded from new selection: got %q, want %q", got, "role")
	}
	if got := len(tab.ReqSearch.spans); got != 1 {
		t.Fatalf("expected 1 match for reseeded query, got %d", got)
	}
}

func TestSearchKeepsQueryWithoutSelection(t *testing.T) {
	tab := NewRequestTab("t")
	tab.ReqEditor.SetText(`{"name":"alice"}`)

	var r input.Router
	gtx := layout.Context{Ops: new(op.Ops), Source: r.Source()}

	tab.toggleSearch(gtx, &tab.ReqSearch, &tab.ReqEditor)
	tab.ReqSearch.Editor.SetText("name")
	tab.ReqSearch.closeOn(&tab.ReqEditor)

	tab.ReqEditor.SetCaret(0, 0)
	tab.toggleSearch(gtx, &tab.ReqSearch, &tab.ReqEditor)
	if got := tab.ReqSearch.Editor.Text(); got != "name" {
		t.Fatalf("search box query should be preserved when no selection: got %q", got)
	}
}

func TestSelectionDrag_WheelScrollStillWorks(t *testing.T) {
	rig := newSearchRig(prettyJSON(200), true)
	rig.frame()
	rig.frame()

	rig.queuePointer(pointer.Event{Kind: pointer.Press, Position: f32.Pt(50, 40), Buttons: pointer.ButtonPrimary})
	rig.queuePointer(pointer.Event{Kind: pointer.Move, Position: f32.Pt(120, 90), Buttons: pointer.ButtonPrimary})
	rig.queuePointer(pointer.Event{Kind: pointer.Move, Position: f32.Pt(121, 91), Buttons: pointer.ButtonPrimary})

	c := rig.core()
	if !c.dragActive {
		t.Fatal("precondition: dragging must be active after press+move")
	}
	if c.selStart == c.selEnd {
		t.Fatal("precondition: dragging must have selected something")
	}
	selBefore := c.selEnd

	rig.queuePointer(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(121, 91), Buttons: pointer.ButtonPrimary, Scroll: f32.Pt(0, 300)})
	rig.frame()
	if c.scrollY == 0 {
		t.Fatal("wheel scroll during an active selection drag must scroll the viewport")
	}
	if c.selEnd == selBefore {
		t.Error("scrolling under a held pointer must extend the selection to the new content")
	}
	if c.selStart == c.selEnd {
		t.Error("selection must survive the scroll")
	}
}

func TestSelectionDrag_EdgeAutoScrollsViewport(t *testing.T) {
	rig := newSearchRig(prettyJSON(200), true)
	rig.frame()
	rig.frame()

	rig.queuePointer(pointer.Event{Kind: pointer.Press, Position: f32.Pt(50, 40), Buttons: pointer.ButtonPrimary})
	rig.queuePointer(pointer.Event{Kind: pointer.Move, Position: f32.Pt(60, 350), Buttons: pointer.ButtonPrimary})

	c := rig.core()
	for i := 0; i < 30 && c.scrollY == 0; i++ {
		rig.frame()
	}
	if c.scrollY == 0 {
		t.Fatal("dragging past the bottom edge must auto-scroll the viewport")
	}
	prev := c.scrollY
	for i := 0; i < 10; i++ {
		rig.frame()
	}
	if c.scrollY <= prev {
		t.Error("auto-scroll must keep going while the pointer stays past the edge")
	}
	if c.selStart == c.selEnd {
		t.Error("auto-scrolling must keep extending the selection")
	}

	rig.queuePointer(pointer.Event{Kind: pointer.Release, Position: f32.Pt(60, 350)})
	stopped := c.scrollY
	rig.frame()
	rig.frame()
	if c.scrollY != stopped {
		t.Error("auto-scroll must stop on release")
	}
}

func TestEditorSelectionDrag_WheelScrollStillWorks(t *testing.T) {
	rig := newSearchEditorRig(prettyJSON(200), true)
	rig.frame()
	rig.frame()

	rig.queuePointer(pointer.Event{Kind: pointer.Press, Position: f32.Pt(50, 40), Buttons: pointer.ButtonPrimary})
	rig.queuePointer(pointer.Event{Kind: pointer.Move, Position: f32.Pt(120, 90), Buttons: pointer.ButtonPrimary})
	rig.queuePointer(pointer.Event{Kind: pointer.Move, Position: f32.Pt(121, 91), Buttons: pointer.ButtonPrimary})

	c := rig.core()
	if !c.dragActive || c.selStart == c.selEnd {
		t.Fatal("precondition: dragging must be active and selecting")
	}

	rig.queuePointer(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(121, 91), Buttons: pointer.ButtonPrimary, Scroll: f32.Pt(0, 300)})
	rig.frame()
	if c.scrollY == 0 {
		t.Fatal("wheel scroll during an active editor selection drag must scroll the viewport")
	}
	if c.selStart == c.selEnd {
		t.Error("selection must survive the scroll")
	}
}

func TestWrapSelectionStopsAtLastGlyph(t *testing.T) {
	const innerW = 400
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	gtx := bigTextGtx()
	fnt := font.Font{Typeface: widgets.MonoTypeface}
	size := unit.Sp(12)

	chunk := []byte(strings.Repeat("abcdefghij0123456789", 40))
	glyphs := widgets.ShapeChunkForWrap(shaper, fnt, size, gtx, chunk, innerW)
	if widgets.WrapMaxLine(glyphs) < 2 {
		t.Fatalf("chunk did not wrap into enough sub-lines: %d", widgets.WrapMaxLine(glyphs)+1)
	}
	lineStarts := widgets.WrapLineStarts(glyphs)

	shortOfEdge := 0
	for wl := 0; wl < len(lineStarts)-1; wl++ {
		x := wrapSubLineEndX(glyphs, wl, innerW)
		wantX, wantLine := widgets.CaretXYInWrap(glyphs, lineStarts[wl+1])
		if wantLine != wl {
			t.Fatalf("sub-line %d: caret at the next line start reported line %d", wl, wantLine)
		}
		if x != wantX && wantX <= innerW {
			t.Errorf("sub-line %d fill ends at %d, want the last glyph end %d", wl, x, wantX)
		}
		if x < innerW {
			shortOfEdge++
		}
	}
	if shortOfEdge == 0 {
		t.Error("no wrapped sub-line stopped short of the viewport edge; the fill is still viewport-wide")
	}

	last := len(lineStarts) - 1
	if x := wrapSubLineEndX(glyphs, last, innerW); x <= 0 || x > innerW {
		t.Errorf("last sub-line fill ends at %d, want inside (0, %d]", x, innerW)
	}
}

func TestClipSpansToVarsUsesInnermostVariable(t *testing.T) {
	chunk := []byte("{{{{v}}}}")
	spans := []widgets.ColoredSpan{{Start: 0, End: len(chunk)}}
	got := clipSpansToVars(spans, chunk)
	if len(got) != 2 || got[0].End != 2 || got[1].Start != 7 {
		t.Fatalf("spans should be cut around {{v}} only, got %+v", got)
	}
}

func TestURLTypingQueryKeepsCaretAndText(t *testing.T) {
	tab := NewRequestTab("t")
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(400, 40)),
			Now:         time.Now(),
			Source:      r.Source(),
		}
		tab.updateReqSubTabs(gtx)
		r.Frame(ops)
	}

	const url = "https://typo.example??m&x&&y=1&"
	typed := ""
	for _, ch := range url {
		tab.URLInput.Insert(string(ch))
		typed += string(ch)
		frame()
		frame()
		frame()
		if got := tab.URLInput.Text(); got != typed {
			t.Fatalf("after typing %q: URL text became %q", typed, got)
		}
		start, end := tab.URLInput.Selection()
		n := utf8.RuneCountInString(typed)
		if start != n || end != n {
			t.Fatalf("after typing %q: caret = (%d,%d), want %d", typed, start, end, n)
		}
	}
}

func TestURLCtrlBackspaceDeletesSelection(t *testing.T) {
	rig := newURLKeyRig("https://example.com/path")
	rig.focus()
	rig.tab.URLInput.SetCaret(0, utf8.RuneCountInString("https://example.com/path"))

	rig.pressKey(key.NameDeleteBackward, key.ModShortcut)
	if got := rig.tab.URLInput.Text(); got != "" {
		t.Fatalf("Ctrl+Backspace with a selection should delete it, got %q", got)
	}
}

func TestWSClearButtonDropsMessagesAndSelection(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("a")})
	s.appendMessage(WSDisplayMessage{Opcode: ws.OpText, Payload: []byte("b")})
	s.Selected = 1
	rig.frame()

	s.ClearBtn.Click()
	rig.frame()
	rig.frame()
	if len(wsMessages(s)) != 0 {
		t.Errorf("Clear left %d messages", len(wsMessages(s)))
	}
	if s.Selected != -1 {
		t.Errorf("Selected = %d, want -1 after Clear", s.Selected)
	}
}

func padZero(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

func TestWidgetEditorLenIsRunes(t *testing.T) {
	var e widget.Editor
	e.SetText("привет")
	if e.Len() != 6 {
		t.Errorf("gio widget.Editor.Len returned %d, expected rune count 6", e.Len())
	}
	if len(e.Text()) != 12 {
		t.Errorf("Text byte length wrong: %d", len(e.Text()))
	}
}

func TestSearch_QueryThatStopsMatchingClearsTheHighlight(t *testing.T) {
	rig := newSearchRig(prettyJSON(60), true)
	rig.frame()
	rig.frame()
	rig.search("item-0030")
	if got := rig.v.SelectedText(); got != "item-0030" {
		t.Fatalf("precondition: selection = %q", got)
	}

	rig.search("item-0030-no-such-thing")
	if len(rig.box.spans) != 0 {
		t.Fatalf("precondition: expected no matches, got %d", len(rig.box.spans))
	}
	c := rig.core()
	if c.highlightEnd > c.highlightStart {
		t.Errorf("0/0 still highlights [%d,%d) from the query that used to match",
			c.highlightStart, c.highlightEnd)
	}
	if got := rig.v.SelectedText(); got != "" {
		t.Errorf("0/0 still leaves %q selected", got)
	}
}

func TestClicksAtDifferentPositionsDoNotSelect(t *testing.T) {
	rig := newRespRig(`{"receiptId":3813,"body":{"a":1}}`, true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	y := 4 + rig.v.lastLineHeight/2

	rig.click(30, y, time.Second)
	rig.click(120, y, time.Second+80*time.Millisecond)
	if rig.v.selStart != rig.v.selEnd {
		t.Errorf("two fast clicks at far-apart positions must not word-select; got %q", string(rig.v.text[rig.v.selStart:rig.v.selEnd]))
	}
}

func TestNoWrapColumnMathBeyondInt26_6(t *testing.T) {
	const cols = 5_500_000
	const target = 5_000_000
	adv := fixed.I(7)
	v := NewRequestEditor()
	if !v.SetText(strings.Repeat("a", cols)) {
		t.Fatal("setup: text rejected")
	}
	v.chunkHeightsWrap = false
	x := colPx(adv, target)
	if x != 35_000_000 {
		t.Fatalf("setup: colPx = %d", x)
	}
	v.scrollX = x - 100
	if got := v.coordToByteOffset(layout.Context{}, 100, 0, adv, 16, 400, false); got != target {
		t.Errorf("a click on column %d resolved to byte %d", target, got)
	}
	if got := v.coordToByteOffset(layout.Context{}, 103, 0, adv, 16, 400, false); got != target {
		t.Errorf("a click 3px right of column %d resolved to byte %d, want the nearest column", target, got)
	}
	if got := v.coordToByteOffset(layout.Context{}, 104, 0, adv, 16, 400, false); got != target+1 {
		t.Errorf("a click 4px right of column %d resolved to byte %d, want the next column", target, got)
	}
	if got := v.colX(adv, target); got != 100 {
		t.Errorf("column %d is painted at x=%d, want 100", target, got)
	}
	if got := v.colX(adv, target+10); got != 170 {
		t.Errorf("column %d is painted at x=%d, want 170", target+10, got)
	}
	if got := v.colX(adv, 0); got >= 0 || got < -paintXLimit {
		t.Errorf("column 0 is painted at x=%d, want a bounded off-screen coordinate", got)
	}
	v.scrollX = 0
	if got := v.colX(adv, cols); got <= 400 || got > paintXLimit {
		t.Errorf("the far end of the line is painted at x=%d, want a bounded off-screen coordinate", got)
	}
}

func TestNoWrapColCacheInvalidatedOnSameLengthEdit(t *testing.T) {
	adv := fixed.I(7)
	line := "ab" + strings.Repeat("c", 20*1024)
	window := func(v *textCore, col int) (int, int) {
		v.scrollX = colPx(adv, col)
		start, _, _, total := v.noWrapPaintWindow(0, len(v.text), 400, adv)
		return start, total
	}

	ed := NewRequestEditor()
	ed.SetText(line)
	if start, total := window(&ed.textCore, 1000); start != 1000 || total != len(line) {
		t.Fatalf("setup: window starts at byte %d of %d columns", start, total)
	}
	if !ed.Replace(0, 2, "я") {
		t.Fatal("setup: replace rejected")
	}
	if len(ed.text) != len(line) {
		t.Fatalf("setup: the edit changed the byte length to %d", len(ed.text))
	}
	start, total := window(&ed.textCore, 2000)
	if start != 2001 {
		t.Errorf("after a same-length edit column 2000 maps to byte %d, want 2001", start)
	}
	if total != len(line)-1 {
		t.Errorf("after a same-length edit the line has %d columns, want %d", total, len(line)-1)
	}

	rv := NewResponseViewer()
	rv.SetText(line)
	if start, _ := window(&rv.textCore, 1000); start != 1000 {
		t.Fatalf("setup: viewer window starts at byte %d", start)
	}
	rv.SetText("я" + line[2:])
	start, total = window(&rv.textCore, 2000)
	if start != 2001 || total != len(line)-1 {
		t.Errorf("a new response of the same byte length reused the old column cache: byte %d, %d columns", start, total)
	}
}
