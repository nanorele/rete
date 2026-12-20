package workspace

import (
	"image"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"
	"rete/pkg/syntax"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/gpu/headless"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"golang.org/x/image/math/fixed"
)

func TestFrameTime(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	settings.SyntaxHighlightMaxMB = 100
	sz := image.Pt(900, 700)
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	for _, c := range []struct {
		name string
		wrap bool
		gen  func(int) string
	}{
		{"pretty wrap=on ", true, genPrettyJSON},
		{"pretty wrap=off", false, genPrettyJSON},
		{"min    wrap=on ", true, genMinifiedJSON},
	} {
		body := c.gen(benchTarget)
		v := NewResponseViewer()
		v.SetText(body)
		shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
		var r input.Router
		ops := new(op.Ops)
		now := time.Unix(1700000000, 0)

		frame := func() {
			ops.Reset()
			gtx := layout.Context{
				Ops:         ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(sz),
				Now:         now,
				Source:      r.Source(),
			}
			ResponseViewerStyle{
				Viewer: v, Shaper: shaper, TextSize: unit.Sp(13),
				Wrap: c.wrap, Padding: unit.Dp(4), Lang: syntax.LangJSON,
			}.Layout(gtx)
			r.Frame(ops)
			now = now.Add(16 * time.Millisecond)
		}

		for i := 0; i < 3; i++ {
			frame()
		}
		time.Sleep(tokenizeDebounce + 20*time.Millisecond)
		for i := 0; i < 3; i++ {
			frame()
		}

		const steps = 60
		total := v.lastTotalH
		if total <= 0 {
			total = 1
		}
		var layoutNs, gpuNs int64
		for i := 0; i < steps; i++ {
			v.SetScrollY(total * i / steps)
			t0 := time.Now()
			frame()
			t1 := time.Now()
			if err := win.Frame(ops); err != nil {
				t.Fatalf("frame: %v", err)
			}
			layoutNs += t1.Sub(t0).Nanoseconds()
			gpuNs += time.Since(t1).Nanoseconds()
		}
		t.Logf("%s  layout=%6.2fms/frame  gpu=%6.2fms/frame", c.name, float64(layoutNs)/float64(steps)/1e6, float64(gpuNs)/float64(steps)/1e6)
	}
}

func TestMemBenchResponse(t *testing.T) {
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
		{"resp_pretty_wrapON_json", "resp pretty  wrap=on   lang=json ", true, syntax.LangJSON, genPrettyJSON},
		{"resp_pretty_wrapOFF_json", "resp pretty  wrap=off  lang=json ", false, syntax.LangJSON, genPrettyJSON},
		{"resp_pretty_wrapON_plain", "resp pretty  wrap=on   lang=plain", true, syntax.LangPlain, genPrettyJSON},
		{"resp_min_wrapON_json", "resp minified wrap=on  lang=json ", true, syntax.LangJSON, genMinifiedJSON},
		{"resp_min_wrapOFF_json", "resp minified wrap=off lang=json ", false, syntax.LangJSON, genMinifiedJSON},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			body := c.text(benchTarget)
			rig := newBenchRig(c.wrap, c.lang)
			empty := sampleMem()
			rig.resp.SetText(body)
			afterSet := sampleMem()
			settleTokens(t, rig.frameResp)
			afterTok := sampleMem()

			const steps = 40
			before := sampleMem()
			scrollSweep(rig, &rig.resp.textCore, rig.frameResp, steps)
			after := sampleMem()

			os.Stdout.WriteString(c.name + " bytes=" + strconv.Itoa(len(body)>>20) + "MB lines=" + strconv.Itoa(len(rig.resp.lineStarts)) + " tokens=" + strconv.Itoa(len(rig.resp.tokens)) + "\n")
			os.Stdout.WriteString("   empty heap=" + strconv.FormatFloat(mb(empty.heapAlloc), 'f', 1, 64) + "MB  afterSetText=" + strconv.FormatFloat(mb(afterSet.heapAlloc), 'f', 1, 64) + "MB  afterTokenize=" + strconv.FormatFloat(mb(afterTok.heapAlloc), 'f', 1, 64) + "MB\n")
			report(t, "   scrolling: ", before, after, steps)
			runtime.KeepAlive(rig)
		})
	}
}

func TestFixLargeResponseTokenizesOffFrame(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("[\n" + strings.Repeat("  {\"key\": \"value\", \"n\": 12345},\n", 200000) + "  {}\n]")
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(600, 400)), Now: time.Now()}
		ResponseViewerStyle{Viewer: v, Shaper: shaper, TextSize: unit.Sp(13), Lang: syntax.LangJSON}.Layout(gtx)
	}
	frame()
	if v.tokens != nil {
		t.Errorf("the first frame tokenized all %d MB of the response before returning", v.Len()>>20)
	}
	deadline := time.Now().Add(20 * time.Second)
	for v.tokens == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		frame()
	}
	if len(v.tokens) == 0 || v.tokensTxt != v.Len() {
		t.Fatalf("tokens never arrived for the whole document (tokens=%d covered=%d of %d)", len(v.tokens), v.tokensTxt, v.Len())
	}
	v.Append("\n{\"more\": true}")
	deadline = time.Now().Add(20 * time.Second)
	for v.tokensTxt != v.Len() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		frame()
	}
	if v.tokensTxt != v.Len() {
		t.Errorf("appended text was never tokenized (covered %d of %d)", v.tokensTxt, v.Len())
	}
	v.SetText("{}")
	frame()
	if len(v.tokens) == 0 || v.tokensTxt != 2 {
		t.Errorf("a small replacement body must be tokenized in the same frame (tokens=%d covered=%d)", len(v.tokens), v.tokensTxt)
	}
}

func bigTextGtx() layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(900, 700)),
		Now:         time.Unix(1700000000, 0),
	}
}

func TestWrapPlanWindowingMatchesWholeLineShaping(t *testing.T) {
	const innerW = 892
	const lineH = 18
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	gtx := bigTextGtx()

	for _, n := range []int{20 << 10, 100 << 10, 300 << 10} {
		line := strings.Repeat("abcdefghij0123456789", n/20)
		v := &textCore{lineStarts: []int{0}}
		v.text = []byte(line)
		v.padWrapPlans()

		want := widgets.WrapLineStarts(
			widgets.ShapeChunkForWrap(shaper, font.Font{}, unit.Sp(13), gtx, v.text, innerW),
		)
		p := v.ensureWrapPlan(0, 0, len(v.text), shaper, font.Font{}, unit.Sp(13), gtx, innerW, lineH)

		if got := planTotalSubLines(p); got != len(want) {
			t.Errorf("n=%d: sub-lines = %d, want %d", n, got, len(want))
		}
		if p.height != len(want)*lineH {
			t.Errorf("n=%d: height = %d, want %d", n, p.height, len(want)*lineH)
		}
		for i, start := range p.starts {
			wantIdx := i * subLinesPerWrapChunk
			if wantIdx >= len(want) {
				t.Fatalf("n=%d: chunk %d has no matching wrap line", n, i)
			}
			if start != want[wantIdx] {
				t.Errorf("n=%d: chunk %d starts at byte %d, want %d", n, i, start, want[wantIdx])
			}
		}
	}
}

func TestMonoWrapPlanRejectsProportionalFont(t *testing.T) {
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	if adv := measureMonoAdvance(shaper, font.Font{}, unit.Sp(13), bigTextGtx()); adv != 0 {
		t.Errorf("proportional face measured as monospaced (advance %v)", adv)
	}
}

func TestWrapPlanExtendsOnAppend(t *testing.T) {
	const innerW = 492
	const lineH = 18
	shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
	gtx := bigTextGtx()

	full := strings.Repeat("abcdefghij0123456789", 30000)
	grown := &textCore{lineStarts: []int{0}}
	grown.padWrapPlans()
	for _, cut := range []int{len(full) / 3, 2 * len(full) / 3, len(full)} {
		grown.text = []byte(full[:cut])
		grown.ensureWrapPlan(0, 0, cut, shaper, font.Font{}, unit.Sp(13), gtx, innerW, lineH)
	}

	fresh := &textCore{lineStarts: []int{0}}
	fresh.text = []byte(full)
	fresh.padWrapPlans()
	want := fresh.ensureWrapPlan(0, 0, len(full), shaper, font.Font{}, unit.Sp(13), gtx, innerW, lineH)
	got := grown.wrapPlans[0]

	if got.subTotal != want.subTotal || got.height != want.height {
		t.Fatalf("grown plan = %d sub-lines/%dpx, rebuilt = %d/%dpx",
			got.subTotal, got.height, want.subTotal, want.height)
	}
	if len(got.starts) != len(want.starts) {
		t.Fatalf("grown plan has %d chunks, rebuilt has %d", len(got.starts), len(want.starts))
	}
	for i := range got.starts {
		if got.starts[i] != want.starts[i] {
			t.Fatalf("chunk %d: grown start %d, rebuilt %d", i, got.starts[i], want.starts[i])
		}
	}
}

func TestViewerDoubleClickSelectsURLPathSegment(t *testing.T) {
	const url = "{{apiUrl}}/account{{accountId}}/getAccountStatus/{{accessToken}}"
	v := NewResponseViewer()
	v.SetText(url)

	cases := []struct {
		word string
		off  int
	}{
		{"getAccountStatus", 3},
		{"account", 2},
		{"apiUrl", 1},
		{"accountId", 0},
		{"accessToken", 8},
	}
	for _, c := range cases {
		at := strings.Index(url, c.word) + c.off
		s, e := v.wordBoundsAt(at)
		if got := url[s:e]; got != c.word {
			t.Errorf("wordBoundsAt(%d) = %q, want %q", at, got, c.word)
		}
	}
	slash := strings.Index(url, "/getAccountStatus")
	if s, e := v.wordBoundsAt(slash); url[s:e] != "/" {
		t.Errorf("double-click on the slash must select just the slash, got %q", url[s:e])
	}

	rig := newRespRig("x/getAccountStatus/y", true)
	for i := 0; i < 3; i++ {
		rig.frame(time.Unix(1700000000, 0))
	}
	x, y := 60, 4+rig.v.lastLineHeight/2
	rig.click(x, y, time.Second)
	rig.click(x, y, time.Second+80*time.Millisecond)
	if got := string(rig.v.text[rig.v.selStart:rig.v.selEnd]); got != "getAccountStatus" {
		t.Errorf("double-click in the viewer selected %q, want getAccountStatus", got)
	}
}

type blurRespRig struct {
	r      input.Router
	ops    *op.Ops
	shaper *text.Shaper
	v      *ResponseViewer
}

func newBlurRespRig(txt string) *blurRespRig {
	rig := &blurRespRig{
		ops:    new(op.Ops),
		shaper: text.NewShaper(text.WithCollection(gofont.Collection())),
		v:      NewResponseViewer(),
	}
	rig.v.SetText(txt)
	return rig
}

func (rig *blurRespRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(400, 300)),
		Now:         time.Now(),
		Source:      rig.r.Source(),
	}
	ResponseViewerStyle{
		Viewer:   rig.v,
		Shaper:   rig.shaper,
		TextSize: unit.Sp(13),
		Wrap:     true,
		Padding:  unit.Dp(4),
	}.Layout(gtx)
	rig.r.Frame(rig.ops)
}

func TestResponseViewerFocusMoveCollapsesSelection(t *testing.T) {
	rig := newBlurRespRig("hello world")
	rig.frame()
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(10, 10), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Release, Position: f32.Pt(10, 10), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
	)
	rig.frame()
	rig.r.Queue(key.Event{Name: "A", Modifiers: key.ModShortcut, State: key.Press})
	rig.frame()
	if rig.v.selStart == rig.v.selEnd {
		t.Fatal("setup: Ctrl+A should select the text")
	}

	rig.r.Queue(key.FocusEvent{Focus: false})
	rig.frame()
	if rig.v.selStart == rig.v.selEnd {
		t.Fatal("window deactivation must keep the response selection")
	}

	other := new(int)
	rig.r.Source().Execute(key.FocusCmd{Tag: other})
	rig.frame()
	rig.frame()
	if rig.v.selStart != rig.v.selEnd {
		t.Fatalf("selection must collapse when focus moves elsewhere, got [%d,%d]", rig.v.selStart, rig.v.selEnd)
	}
}

func TestGraphQLResponsePaneRendersLargeBody(t *testing.T) {
	rig := newGQLRig(image.Pt(1200, 700))
	rig.tab.RespEditor.SetText(strings.Repeat(`{"data":{"me":{"id":1}}}`+"\n", 300))
	rig.tab.respIsJSON = true
	rig.tab.Status = "200 OK"
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if rig.tab.RespEditor.Text() == "" {
		t.Fatal("response editor is empty")
	}
}

func TestResponseSelection_SetCaretSyncsBoth(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("hello world")
	v.SetCaret(2, 7)
	s, e := v.Selection()
	if s != 2 || e != 7 {
		t.Errorf("Selection = (%d,%d), want (2,7)", s, e)
	}
	if got := v.SelectedText(); got != "llo w" {
		t.Errorf("SelectedText must reflect the selection set via SetCaret, got %q", got)
	}
}

func revealNoWrap(v *ResponseViewer, lineH, innerW, innerH int) {
	v.applyReveal(layout.Context{}, fixed.I(8), lineH, innerW, innerH, false)
}

func TestReveal_StaysPendingWithoutLayout(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("hello")
	v.scrollY = 42
	v.SetCaret(2, 3)
	v.applyReveal(layout.Context{}, fixed.I(8), 0, 200, 100, false)
	if v.scrollY != 42 {
		t.Errorf("without a line height the reveal must not scroll; got %d", v.scrollY)
	}
	if !v.revealPending {
		t.Errorf("reveal must stay pending until metrics are known")
	}
}

func TestReveal_CentersOffscreenLine(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2\nL3\nL4\nL5\nL6")
	v.lastViewportH = 40
	v.lastTotalH = 70
	v.padChunkHeights()

	v.SetCaret(12, 14)
	revealNoWrap(v, 10, 200, 40)
	if v.scrollY != 25 {
		t.Errorf("expected line 4 (y=40) centred at scrollY=25, got %d", v.scrollY)
	}
}

func TestReveal_KeepsScrollWhenAlreadyVisible(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2\nL3\nL4\nL5\nL6")
	v.lastViewportH = 40
	v.lastTotalH = 70
	v.padChunkHeights()
	v.scrollY = 20

	v.SetCaret(21, 23)
	v.SetCaret(9, 11)
	revealNoWrap(v, 10, 200, 40)
	if v.scrollY != 20 {
		t.Errorf("a match already on screen must not move the viewport, got %d", v.scrollY)
	}
}

func TestReveal_ClampsToMax(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2\nL3")
	v.lastViewportH = 5
	v.lastTotalH = 40
	v.padChunkHeights()

	v.SetCaret(len(v.text), len(v.text))
	revealNoWrap(v, 10, 200, 5)
	if v.scrollY < 0 || v.scrollY > 35 {
		t.Errorf("scrollY %d outside the clamped range [0,35]", v.scrollY)
	}
}

func TestReveal_NegativeTargetClampsToZero(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("abc")
	v.lastViewportH = 100
	v.lastTotalH = 10
	v.padChunkHeights()

	v.SetCaret(0, 1)
	revealNoWrap(v, 10, 200, 100)
	if v.scrollY != 0 {
		t.Errorf("expected clamp to 0, got %d", v.scrollY)
	}
}

func TestReveal_UsesPerChunkHeight(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("L0\nL1\nL2")
	v.lastViewportH = 0
	v.lastTotalH = 200
	v.padChunkHeights()
	v.chunkHeights[0] = 100
	v.chunkHeights[1] = 5

	v.SetCaret(6, 8)
	revealNoWrap(v, 10, 200, 0)
	if v.scrollY != 105 {
		t.Errorf("expected scrollY=105 from the measured chunk heights, got %d", v.scrollY)
	}
}

func TestReveal_ScrollsHorizontallyWhenNotWrapped(t *testing.T) {
	v := NewResponseViewer()
	v.SetText("x" + strings.Repeat("y", 600) + "MATCH" + strings.Repeat("z", 600))
	v.lastViewportH = 100
	v.lastTotalH = 100
	v.padChunkHeights()

	v.SetCaret(601, 606)
	revealNoWrap(v, 10, 200, 100)
	x1 := colPx(fixed.I(8), 601)
	if v.scrollX > x1 || x1 > v.scrollX+200 {
		t.Errorf("match column %d not inside the horizontal window [%d,%d]", x1, v.scrollX, v.scrollX+200)
	}
}

func TestByteToRuneIdx(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		byteIdx int
		want    int
	}{
		{"ascii start", "abcdef", 0, 0},
		{"ascii mid", "abcdef", 3, 3},
		{"ascii end", "abcdef", 6, 6},
		{"cyrillic start", "привет", 0, 0},
		{"cyrillic after first rune (2 bytes)", "привет", 2, 1},
		{"cyrillic after third rune (6 bytes)", "привет", 6, 3},
		{"cyrillic full (12 bytes)", "привет", 12, 6},
		{"mixed: ab + 'и' (2 bytes) at byte 4", "abиcd", 4, 3},
		{"emoji 4-byte", "a\xf0\x9f\x98\x80b", 5, 2},
		{"past end clamps", "ab", 10, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := byteToRuneIdx([]byte(tc.text), tc.byteIdx)
			if got != tc.want {
				t.Errorf("byteToRuneIdx(%q, %d) = %d, want %d", tc.text, tc.byteIdx, got, tc.want)
			}
		})
	}
}

func TestRuneIdxToByte(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		runeIdx int
		want    int
	}{
		{"ascii zero", "abcdef", 0, 0},
		{"ascii mid", "abcdef", 3, 3},
		{"ascii past end clamps", "abcdef", 100, 6},
		{"cyrillic 1 rune = 2 bytes", "привет", 1, 2},
		{"cyrillic 3 runes = 6 bytes", "привет", 3, 6},
		{"cyrillic 6 runes = 12 bytes", "привет", 6, 12},
		{"emoji 1 rune = 4 bytes", "\xf0\x9f\x98\x80x", 1, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runeIdxToByte([]byte(tc.text), tc.runeIdx)
			if got != tc.want {
				t.Errorf("runeIdxToByte(%q, %d) = %d, want %d", tc.text, tc.runeIdx, got, tc.want)
			}
		})
	}
}

func TestByteToRuneIdxRoundTrip(t *testing.T) {
	inputs := []string{
		"hello",
		"Привет мир",
		"🚀🔥",
		"👨‍👩‍👧‍👦",
		"你好",
		"Mixed: abc Привет 🚀 你好",
		"\xef\xbb\xbfBOM at start",
		"",
	}
	for _, s := range inputs {
		t.Run(s, func(t *testing.T) {
			b := []byte(s)
			totalRunes := 0
			byteOf := []int{}
			for i := 0; i < len(b); {
				byteOf = append(byteOf, i)
				_, sz := decodeOne(b[i:])
				if sz < 1 {
					sz = 1
				}
				i += sz
				totalRunes++
			}
			byteOf = append(byteOf, len(b))

			for r := 0; r <= totalRunes; r++ {
				bi := runeIdxToByte(b, r)
				if bi != byteOf[r] {
					t.Errorf("runeIdxToByte(%q, %d) = %d, want %d", s, r, bi, byteOf[r])
				}
			}
			for r := 0; r <= totalRunes; r++ {
				bi := byteOf[r]
				got := byteToRuneIdx(b, bi)
				if got != r {
					t.Errorf("byteToRuneIdx(%q, %d) = %d, want %d", s, bi, got, r)
				}
			}
		})
	}
}

func TestRuneByteRoundTrip(t *testing.T) {
	texts := []string{"abc", "привет мир", "a\xf0\x9f\x98\x80b\xf0\x9f\x98\x81c", "{\"имя\":\"значение\"}"}
	for _, txt := range texts {
		bs := []byte(txt)
		for r := 0; ; r++ {
			b := runeIdxToByte(bs, r)
			gotR := byteToRuneIdx(bs, b)
			if gotR != r && b < len(bs) {
				t.Errorf("round-trip mismatch on %q at rune %d: byte=%d back-rune=%d", txt, r, b, gotR)
			}
			if b >= len(bs) {
				break
			}
		}
	}
}

func genPrettyJSON(n int) string {
	var b strings.Builder
	b.Grow(n + 1024)
	b.WriteString("{\n  \"items\": [\n")
	i := 0
	for b.Len() < n {
		io.WriteString(&b, "    {\"id\": "+strconv.Itoa(i)+", \"name\": \"item-"+strconv.Itoa(i)+"\", \"email\": \"user"+strconv.Itoa(i)+"@example.com\", \"active\": true, \"score\": "+strconv.Itoa(i%1000)+"."+padZero(strconv.Itoa(i%100), 2)+", \"tags\": [\"alpha\", \"beta\", \"gamma\"], \"note\": null},\n")
		i++
	}
	b.WriteString("    {\"id\": -1}\n  ]\n}\n")
	return b.String()
}

func genMinifiedJSON(n int) string {
	var b strings.Builder
	b.Grow(n + 1024)
	b.WriteString(`{"items":[`)
	i := 0
	for b.Len() < n {
		io.WriteString(&b, "{\"id\":"+strconv.Itoa(i)+",\"name\":\"item-"+strconv.Itoa(i)+"\",\"email\":\"user"+strconv.Itoa(i)+"@example.com\",\"active\":true,\"score\":"+strconv.Itoa(i%1000)+"."+padZero(strconv.Itoa(i%100), 2)+",\"tags\":[\"alpha\",\"beta\",\"gamma\"],\"note\":null},")
		i++
	}
	b.WriteString(`{"id":-1}]}`)
	return b.String()
}

func TestSelectionChurn(t *testing.T) {
	if raceDetectorEnabled() {
		t.Skip("allocation budgets are not comparable under -race: instrumentation blocks inlining and pushes otherwise stack-local values onto the heap (2-4x the plain numbers)")
	}
	prevMax := settings.SyntaxHighlightMaxMB
	settings.SyntaxHighlightMaxMB = 200
	defer func() { settings.SyntaxHighlightMaxMB = prevMax }()

	limits := map[string]float64{
		"pretty/wrap=true":  125,
		"pretty/wrap=false": 235,
		"min/wrap=true":     285,
		"min/wrap=false":    10,
	}

	for _, gen := range []struct {
		name string
		fn   func(int) string
	}{{"pretty", genPrettyJSON}, {"min", genMinifiedJSON}} {
		body := gen.fn(10 << 20)
		for _, wrap := range []bool{true, false} {
			for _, sel := range []int{0, 20000} {
				v := NewResponseViewer()
				v.SetText(body)
				shaper := text.NewShaper(text.WithCollection(gofont.Collection()))
				var r input.Router
				ops := new(op.Ops)
				now := time.Unix(1700000000, 0)
				sz := image.Pt(900, 700)

				frame := func() {
					ops.Reset()
					gtx := layout.Context{
						Ops:         ops,
						Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
						Constraints: layout.Exact(sz),
						Now:         now,
						Source:      r.Source(),
					}
					ResponseViewerStyle{
						Viewer: v, Shaper: shaper, Font: font.Font{Typeface: "Go Mono"},
						TextSize: unit.Sp(13), Wrap: wrap, Padding: unit.Dp(4),
						Lang: syntax.LangJSON,
					}.Layout(gtx)
					r.Frame(ops)
					now = now.Add(16 * time.Millisecond)
				}

				for i := 0; i < 3; i++ {
					frame()
				}
				time.Sleep(tokenizeDebounce + 20*time.Millisecond)
				if sel > 0 {
					v.selStart, v.selEnd = 0, sel
				}
				for i := 0; i < 5; i++ {
					frame()
				}
				var a, b runtime.MemStats
				runtime.ReadMemStats(&a)
				const frames = 30
				for i := 0; i < frames; i++ {
					frame()
				}
				runtime.ReadMemStats(&b)
				perFrameKB := float64(b.TotalAlloc-a.TotalAlloc) / frames / 1024

				key := gen.name + "/wrap=" + strconv.FormatBool(wrap)
				t.Logf("%-7s wrap=%-5v selection=%6d bytes  %10.1f KB/frame (limit %.0f)",
					gen.name, wrap, sel, perFrameKB, limits[key])
				if perFrameKB > limits[key] {
					t.Errorf("%s selection=%d: %.1f KB/frame exceeds %.0f KB/frame",
						key, sel, perFrameKB, limits[key])
				}
				runtime.KeepAlive(v)
			}
		}
	}
}

func raceDetectorEnabled() bool {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, s := range info.Settings {
		if s.Key == "-race" {
			return s.Value == "true"
		}
	}
	return false
}

func TestP5W4ContextMenuFlagClearsWhenTheViewerIsHidden(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.tab.RespEditor.SetText("{\n  \"a\": 1\n}")
	rig.frames(3)
	x, y := 300, rig.size.Y-40
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x), float32(y)), Buttons: pointer.ButtonSecondary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointerRelease(x, y))
	rig.frames(2)
	if !rig.tab.RespCtx.Open {
		t.Fatalf("setup: a right-click at %d,%d did not open the response context menu", x, y)
	}
	rig.tab.PreviewEnabled = false
	rig.tab.respSize = 10
	rig.frames(2)
	if rig.tab.respViewerShown() {
		t.Fatalf("setup: the response viewer is still shown")
	}
	if rig.tab.RespCtx.Open {
		t.Errorf("the response viewer is gone (response saved to a file) but its context menu still counts as open, so the app keeps a popup backdrop that eats the next click")
	}
}
