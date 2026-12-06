package workspace

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/internal/ws"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

func (rig *vstackRig) cursorAt(x, y int) pointer.Cursor {
	rig.hoverAt(x, y)
	return rig.r.Cursor()
}

func (rig *vstackRig) cursorRuns(x, y0, y1 int, c pointer.Cursor) [][2]int {
	var runs [][2]int
	start := -1
	for y := y0; y < y1; y++ {
		if rig.cursorAt(x, y) == c {
			if start < 0 {
				start = y
			}
			continue
		}
		if start >= 0 {
			runs = append(runs, [2]int{start, y})
			start = -1
		}
	}
	if start >= 0 {
		runs = append(runs, [2]int{start, y1})
	}
	rig.hoverAt(-50, -50)
	return runs
}

func (rig *vstackRig) cursorBox(x, y int, c pointer.Cursor) image.Rectangle {
	box := image.Rect(x, y, x+1, y+1)
	for box.Min.X > 0 && rig.cursorAt(box.Min.X-1, y) == c {
		box.Min.X--
	}
	for box.Max.X < rig.size.X && rig.cursorAt(box.Max.X, y) == c {
		box.Max.X++
	}
	for box.Min.Y > 0 && rig.cursorAt(x, box.Min.Y-1) == c {
		box.Min.Y--
	}
	for box.Max.Y < rig.size.Y && rig.cursorAt(x, box.Max.Y) == c {
		box.Max.Y++
	}
	rig.hoverAt(-50, -50)
	return box
}

func longestRun(runs [][2]int) (int, int, bool) {
	best := -1
	for i, r := range runs {
		if best < 0 || r[1]-r[0] > runs[best][1]-runs[best][0] {
			best = i
		}
	}
	if best < 0 {
		return 0, 0, false
	}
	return runs[best][0], runs[best][1], true
}

func TestP4L28DeletedAutoHeaderSurvivesRestart(t *testing.T) {
	rig := newVStackRig()
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	ua := generatedHeader(rig.tab, "User-Agent")
	if ua == nil {
		t.Fatalf("setup: no generated User-Agent row")
	}
	ua.DelBtn.Click()
	rig.frames(2)
	if generatedHeader(rig.tab, "User-Agent") != nil {
		t.Fatalf("setup: delete did not remove the row")
	}

	data, err := json.Marshal(persist.AppState{Tabs: []persist.TabState{StateFromTab(rig.tab)}})
	if err != nil {
		t.Fatal(err)
	}
	var back persist.AppState
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	got := TabFromState(back.Tabs[0])
	if generatedHeader(got, "User-Agent") != nil {
		t.Errorf("after a restart the deleted auto User-Agent row is back")
	}
	got.ReqEditor.Insert(0, " ")
	got.UpdateSystemHeaders()
	if generatedHeader(got, "User-Agent") != nil {
		t.Errorf("after a restart and a body edit the deleted auto User-Agent row is back")
	}
	if generatedHeader(got, "Content-Type") == nil {
		t.Errorf("the auto Content-Type row was not deleted and must survive the restart")
	}
	req, _, cancel, err := got.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if v, ok := req.Header["User-Agent"]; !ok || len(v) != 1 || v[0] != "" {
		t.Errorf("restored tab sends User-Agent %v (present=%v), want the explicit empty value", v, ok)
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

func TestP4C10HeaderLabelTogglesItsPane(t *testing.T) {
	rig := newVStackRig()
	rig.frames(3)
	area := image.Rect(rig.size.X-60, rig.paneTop(), rig.size.X, rig.size.Y)
	labelX := 4 + 1 + 9 + 6

	chev := rig.locate(t, "request chevron", &rig.tab.ReqCollapseBtn, area, 2, 2)
	if c := rig.cursorAt(labelX, chev.Y); c != pointer.CursorPointer {
		t.Errorf("cursor over the Request label is %v, want the hand", c)
	}
	rig.clickXY(labelX, chev.Y)
	rig.frames(2)
	if !rig.tab.ReqBodyCollapsed {
		t.Errorf("a click on the Request label did not collapse the request body")
	}
	chev = rig.locate(t, "request chevron", &rig.tab.ReqCollapseBtn, area, 2, 2)
	rig.clickXY(labelX, chev.Y)
	rig.frames(2)
	if rig.tab.ReqBodyCollapsed {
		t.Errorf("a second click on the Request label did not expand the request body")
	}

	chev = rig.locate(t, "response chevron", &rig.tab.RespCollapseBtn, area, 2, 2)
	if c := rig.cursorAt(labelX, chev.Y); c != pointer.CursorPointer {
		t.Errorf("cursor over the response status label is %v, want the hand", c)
	}
	rig.clickXY(labelX, chev.Y)
	rig.frames(2)
	if !rig.tab.RespBodyCollapsed {
		t.Errorf("a click on the response status label did not collapse the response")
	}
	chev = rig.locate(t, "response chevron", &rig.tab.RespCollapseBtn, area, 2, 2)
	rig.clickXY(labelX, chev.Y)
	rig.frames(2)
	if rig.tab.RespBodyCollapsed {
		t.Errorf("a second click on the response status label did not expand the response")
	}

	rig.clickXY(labelX+300, chev.Y)
	rig.frames(2)
	if rig.tab.RespBodyCollapsed {
		t.Errorf("a click on the empty part of the response header toggled the pane")
	}
}

func TestP4F19ExamplesMenuKeepsItsWidthInsideTheWindow(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(330, 600)
	fixWindow(t, rig)
	rig.frames(3)
	band := image.Rect(0, rig.paneTop()-30, rig.size.X, rig.paneTop())
	btn := rig.locate(t, "Examples selector", &rig.tab.ExampleBtn, band, 2, 2)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.ExampleListOpen {
		t.Fatalf("setup: the Examples menu did not open")
	}
	box, ok := rig.hoverBox(&rig.tab.ExampleChoices[0], image.Rect(-200, rig.paneTop()-10, rig.size.X+300, rig.paneTop()+60), 2, 2)
	if !ok {
		t.Fatalf("the 'Base request' row of the Examples menu is not reachable")
	}
	if box.Dx() < 180 {
		t.Errorf("the Examples menu row is %dpx wide: the menu is squeezed into the mode bar's free room, want its 200dp minimum", box.Dx())
	}
	if box.Min.X < 0 || box.Max.X > rig.size.X {
		t.Errorf("the Examples menu row spans x=%d..%d, outside the %dpx window", box.Min.X, box.Max.X, rig.size.X)
	}
}

func TestP4H22TabTypesInMultilineEditors(t *testing.T) {
	cases := []struct {
		name string
		rig  func() (*vstackRig, *widget.Editor)
	}{
		{"graphql query", func() (*vstackRig, *widget.Editor) {
			rig := newGQLRig(image.Pt(1000, 700))
			return rig, &rig.tab.EnsureGQL().Query
		}},
		{"graphql variables", func() (*vstackRig, *widget.Editor) {
			rig := newGQLRig(image.Pt(1000, 700))
			return rig, &rig.tab.EnsureGQL().Variables
		}},
		{"ws composer", func() (*vstackRig, *widget.Editor) {
			rig := newWSVRig()
			rig.tab.EnsureWS().HeadersCollapsed = true
			return rig, &rig.tab.EnsureWS().ComposerEditor
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig, ed := c.rig()
			ed.SetText("ab")
			rig.frames(3)
			rig.focusTag(ed)
			ed.SetCaret(2, 2)
			rig.frames(2)
			rig.pressKey(key.NameTab, 0)
			if got := ed.Text(); got != "ab\t" {
				t.Errorf("Tab gave %q, want a tab character typed after ab", got)
			}
			if !rig.r.Source().Focused(ed) {
				t.Errorf("Tab moved the focus out of the editor")
			}
			rig.focusTag(ed)
			before := ed.Text()
			rig.pressKey(key.NameTab, key.ModShift)
			if got := ed.Text(); got != before {
				t.Errorf("Shift+Tab changed the text from %q to %q", before, got)
			}
		})
	}
}

func (rig *vstackRig) checkRingFocuses(t *testing.T, name string, ed *widget.Editor, y0, y1 int) {
	t.Helper()
	rig.r.Source().Execute(key.FocusCmd{})
	rig.frame()
	mid := (y0 + y1) / 2
	ringX := 4 + 1 + 2
	if c := rig.cursorAt(ringX, mid); c != pointer.CursorText {
		t.Errorf("%s: cursor over the padding ring is %v, want the I-beam", name, c)
	}
	rig.clickXY(ringX, mid)
	if !rig.r.Source().Focused(ed) {
		t.Errorf("%s: a click on the padding ring did not focus the editor", name)
	}
}

func TestP4F19EditorBoxesFocusFromThePaddingRing(t *testing.T) {
	t.Run("ws composer", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+s.splitPaneRec, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: composer editor not found")
		}
		rig.checkRingFocuses(t, "Compose", &s.ComposerEditor, y0, y1)
	})
	t.Run("ws detail", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("hello")})
		s.Selected = 0
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop()+s.splitPaneRec, rig.size.Y, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: detail editor not found")
		}
		rig.checkRingFocuses(t, "Detail", &s.DetailEditor, y0, y1)
	})
	t.Run("graphql", func(t *testing.T) {
		rig := newGQLRig(image.Pt(1000, 700))
		rig.tab.HeadersExpanded = false
		g := rig.tab.EnsureGQL()
		rig.frames(3)
		runs := rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+rig.tab.splitPaneRec, pointer.CursorText)
		if len(runs) != 2 {
			t.Fatalf("setup: found %d text areas in the GraphQL composer, want Query and Variables", len(runs))
		}
		rig.checkRingFocuses(t, "Query", &g.Query, runs[0][0], runs[0][1])
		rig.checkRingFocuses(t, "Variables", &g.Variables, runs[1][0], runs[1][1])
	})
}

func (rig *vstackRig) dragXY(x, y0, y1 int) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y0)), Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointerPress(x, y0))
	rig.frame()
	for i := 1; i <= 4; i++ {
		rig.r.Queue(pointerMove(x, y0+(y1-y0)*i/4))
		rig.frame()
	}
	rig.r.Queue(pointerRelease(x, y1))
	rig.frames(2)
}

func TestP4F19EditorBoxesHaveScrollThumb(t *testing.T) {
	long := strings.Repeat("line of text\n", 300)
	check := func(t *testing.T, rig *vstackRig, name string, ed *widget.Editor, y0, y1 int) {
		t.Helper()
		x := rig.size.X - 4 - 1 - 4
		rig.dragXY(x, y1-50, y1-20)
		if y := ed.GetScrollY(); y != 0 {
			t.Errorf("%s: dragging in the right strip far below the thumb scrolled by %dpx", name, y)
		}
		rig.dragXY(x, y0+4, y0+44)
		if y := ed.GetScrollY(); y == 0 {
			t.Errorf("%s: no scroll thumb: dragging at the top of the right edge did not scroll the text", name)
		}
	}
	t.Run("ws composer", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		s.ComposerEditor.SetText(long)
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+s.splitPaneRec, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: composer editor not found")
		}
		check(t, rig, "Compose", &s.ComposerEditor, y0, y1)
	})
	t.Run("ws detail", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = true
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte(long)})
		s.Selected = 0
		rig.frames(3)
		y0, y1, ok := longestRun(rig.cursorRuns(300, rig.paneTop()+s.splitPaneRec, rig.size.Y, pointer.CursorText))
		if !ok {
			t.Fatalf("setup: detail editor not found")
		}
		check(t, rig, "Detail", &s.DetailEditor, y0, y1)
	})
	t.Run("graphql query", func(t *testing.T) {
		rig := newGQLRig(image.Pt(1000, 700))
		rig.tab.HeadersExpanded = false
		g := rig.tab.EnsureGQL()
		g.Query.SetText(long)
		rig.frames(3)
		runs := rig.cursorRuns(300, rig.paneTop(), rig.paneTop()+rig.tab.splitPaneRec, pointer.CursorText)
		if len(runs) != 2 {
			t.Fatalf("setup: found %d text areas, want 2", len(runs))
		}
		check(t, rig, "Query", &g.Query, runs[0][0], runs[0][1])
	})
}

func TestP4F19ProtoFieldsFocusFromTheWholeFrame(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	s.UseMsgpackProto = true
	rig.frames(3)
	y0, _, ok := longestRun(rig.cursorRuns(600, rig.paneTop(), rig.paneTop()+s.splitPaneRec, pointer.CursorText))
	if !ok {
		t.Fatalf("setup: composer editor not found")
	}
	var hit image.Point
	found := false
	for y := y0 - 40; y < y0-2 && !found; y += 2 {
		for x := 8; x < 120; x += 3 {
			if rig.cursorAt(x, y) == pointer.CursorText {
				hit, found = image.Pt(x, y), true
				break
			}
		}
	}
	if !found {
		t.Fatalf("setup: cmd field not found above the composer")
	}
	box := rig.cursorBox(hit.X, hit.Y, pointer.CursorText)
	if box.Dx() < 48 || box.Dy() < 22 {
		t.Errorf("the cmd field takes the I-beam in a %dx%d box, its frame is 48x22", box.Dx(), box.Dy())
	}
	rig.r.Source().Execute(key.FocusCmd{})
	rig.frame()
	rig.clickXY(box.Min.X, box.Min.Y)
	if !rig.r.Source().Focused(&s.ProtoCmdEditor) {
		t.Errorf("a click in the corner of the cmd frame did not focus the field")
	}
}

func TestP4F19SubprotocolListHasScrollbar(t *testing.T) {
	rig := newWSRig()
	s := rig.tab.EnsureWS()
	for i := 0; i < 9; i++ {
		s.AddSubprotocol("proto" + itoa(i))
	}
	rig.frames(3)
	area := image.Rect(rig.size.X-80, rig.paneTop(), rig.size.X, rig.paneTop()+s.splitPaneRec)
	first, ok := rig.hoverBox(&s.Subprotocols[0].DelBtn, area, 2, 2)
	if !ok {
		t.Fatalf("setup: first subprotocol row not found")
	}
	listRight := rig.size.X - 4 - 1 - 4
	rig.clickXY(listRight-3, first.Min.Y+70)
	rig.frames(3)
	if n := len(s.Subprotocols); n != 10 {
		t.Fatalf("a click at the right edge of the overflowing Subprotocols list deleted a row (%d left): there is no scrollbar there", n)
	}
	if pos := s.SubprotosList.Position; pos.First == 0 && pos.Offset == 0 {
		t.Errorf("a click on the Subprotocols scrollbar track did not scroll the list")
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

func TestP4P8RunnerButtonsWorkByPointer(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	for _, c := range []struct {
		name string
		mode int
		size image.Point
	}{
		{"stacked", LayoutModeVert, image.Pt(1100, 700)},
		{"side by side", LayoutModeHoriz, image.Pt(1300, 700)},
		{"narrow stacked", LayoutModeVert, image.Pt(420, 640)},
	} {
		t.Run(c.name, func(t *testing.T) {
			rig := newRunnerRig()
			rig.size = c.size
			rig.tab.LayoutMode = c.mode
			rig.tab.URLInput.SetText(srv.URL)
			r := rig.tab.EnsureRun()
			r.IterEditor.SetText("2")
			r.WorkEditor.SetText("1")
			rig.frames(3)
			area := image.Rect(0, rig.paneTop()+rig.tab.splitPaneRec, rig.size.X, rig.size.Y)
			if c.mode == LayoutModeHoriz {
				area = image.Rect(rig.tab.splitPaneRec, rig.paneTop(), rig.size.X, rig.size.Y)
			}
			area.Max.Y = min(area.Max.Y, area.Min.Y+120)

			click := func(name string, btn *widget.Clickable) {
				t.Helper()
				box, ok := rig.hoverBox(btn, area, 12, 6)
				if !ok {
					t.Fatalf("%s button is not reachable by the pointer", name)
				}
				rig.clickXY((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
				rig.frames(2)
			}
			run := func() {
				t.Helper()
				before := hits.Load()
				send, ok := rig.hoverBox(&rig.tab.SendBtn, image.Rect(rig.size.X-140, 2, rig.size.X, 30), 3, 4)
				if !ok {
					t.Fatalf("action button not found")
				}
				x, y := (send.Min.X+send.Max.X)/2, (send.Min.Y+send.Max.Y)/2
				rig.hoverAt(x, y)
				rig.r.Queue(pointerPress(x, y))
				rig.frame()
				rig.r.Queue(pointerRelease(x, y))
				if !rig.hostFrame() {
					t.Fatalf("the action button did not take the click")
				}
				rig.tab.RunnerAction(context.Background(), rig.win, nil)
				waitRunFinished(t, r, 15*time.Second)
				rig.frames(3)
				if got := hits.Load() - before; got != 2 {
					t.Fatalf("run sent %d requests, want 2", got)
				}
			}

			if _, ok := rig.hoverBox(&r.ResultsBtn, area, 12, 6); ok {
				t.Errorf("Results is offered before any run")
			}
			run()
			for round := 1; round <= 2; round++ {
				if r.showConfig {
					t.Fatalf("round %d: after a run the results must be shown", round)
				}
				click("Configure", &r.ConfigBtn)
				if !r.showConfig {
					t.Fatalf("round %d: a pointer click on Configure did not show the configuration", round)
				}
				if label, _ := rig.tab.runnerSendLabel(); label != "START" {
					t.Errorf("round %d: with the configuration shown the action reads %q, want START", round, label)
				}
				if round == 1 {
					if _, ok := rig.hoverBox(&r.ConfigBtn, area, 12, 6); ok {
						t.Errorf("Configure is still reachable while the configuration is shown")
					}
				}
				click("Results", &r.ResultsBtn)
				if r.showConfig {
					t.Fatalf("round %d: a pointer click on Results did not return to the results", round)
				}
				if label, _ := rig.tab.runnerSendLabel(); label != "RERUN" {
					t.Errorf("round %d: with results shown the action reads %q, want RERUN", round, label)
				}
				click("Configure", &r.ConfigBtn)
				if !r.showConfig {
					t.Fatalf("round %d: second pointer click on Configure did nothing", round)
				}
				run()
			}
		})
	}
}

func (rig *vstackRig) hostFrame() bool {
	rig.now = rig.now.Add(16 * time.Millisecond)
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	sent := false
	for rig.tab.SendBtn.Clicked(gtx) {
		sent = true
	}
	rig.tab.Layout(gtx, rig.th, rig.win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	rig.r.Frame(rig.ops)
	return sent
}

func TestP4N2FilterHidingTheSelectedMessageClosesDetail(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("one")})
	s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpPing, Payload: []byte("ping")})
	s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("two")})
	rig.frames(3)
	s.Selected = 1
	rig.frames(2)
	if s.DetailEditor.Text() != "ping" {
		t.Fatalf("setup: detail shows %q", s.DetailEditor.Text())
	}
	s.FilterPingBtn.Click()
	rig.frames(3)
	if !s.Filter.HidePing {
		t.Fatalf("setup: filter not applied")
	}
	if s.Selected != -1 {
		t.Errorf("hiding PING left the hidden message %d selected: the detail shows a row that is not in the list", s.Selected)
	}

	s.Selected = 2
	rig.frames(2)
	s.FilterPongBtn.Click()
	rig.frames(3)
	if s.Selected != 2 {
		t.Errorf("a filter change that keeps the selected message visible moved the selection to %d", s.Selected)
	}
}

func TestP4N3MessageClickSurvivesLogTrim(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 40; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("msg" + itoa(i))})
	}
	rig.frames(3)
	s.followTail = false
	s.MessagesList.Position.First = 10
	s.MessagesList.Position.Offset = 0
	s.MessagesList.Position.BeforeEnd = true
	rig.frames(3)
	if s.MessagesList.Position.First != 10 {
		t.Fatalf("setup: list at %d", s.MessagesList.Position.First)
	}
	area := image.Rect(100, rig.paneTop()+s.splitPaneRec, 101, rig.size.Y)
	row, ok := rig.hoverBox(s.RowClicks[12], area, 1, 2)
	if !ok {
		t.Fatalf("setup: row 12 not on screen")
	}
	x, y := 100, (row.Min.Y+row.Max.Y)/2
	rig.hoverAt(x, y)
	rig.r.Queue(pointerPress(x, y))
	rig.frame()

	s.sessionMu.Lock()
	rest := make([]WSDisplayMessage, len(s.Messages)-5)
	copy(rest, s.Messages[5:])
	s.Messages = rest
	s.dropped += 5
	s.sessionMu.Unlock()

	rig.r.Queue(pointerRelease(x, y))
	rig.frames(3)
	msgs := wsMessages(s)
	if s.Selected < 0 || s.Selected >= len(msgs) {
		t.Fatalf("no message selected after the click (Selected=%d)", s.Selected)
	}
	if got := string(msgs[s.Selected].Payload); got != "msg12" {
		t.Errorf("the click on the msg12 row selected %q: the log was trimmed between press and release", got)
	}
	if first := s.MessagesList.Position.First; first != 5 {
		t.Errorf("after 5 old messages were trimmed the list starts at view row %d, want 5 (the same message stays on top)", first)
	}
}

func TestP4N4ProtocolSwitchLeavesExampleView(t *testing.T) {
	tab, _ := p3ExampleTab(t)
	rig := newVStackRig()
	rig.tab = tab
	rig.frames(2)
	tab.applyExample(nil, 0)
	rig.frames(2)
	tab.ProtocolClickables[1].Click()
	rig.frames(2)
	if tab.Method != MethodWS {
		t.Fatalf("setup: protocol not switched (%q)", tab.Method)
	}
	if tab.viewingExample() {
		t.Errorf("switching the protocol kept the example view: edits in the WebSocket tab are not saved")
	}
	if got := tab.URLInput.Text(); got != "http://example.com" {
		t.Errorf("after the switch the URL is %q, want the base request's URL", got)
	}
	if st := StateFromTab(tab); st.Kind != TabKindWebSocket {
		t.Errorf("the tab is persisted as %q after switching to WS while an example was shown", st.Kind)
	}
}

func TestP4N5GraphQLAutoContentTypeMatchesWhatIsSent(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	rig.tab.ReqEditor.SetText("plain text")
	rig.frames(3)
	rig.tab.UpdateSystemHeaders()
	h := generatedHeader(rig.tab, "Content-Type")
	if h == nil {
		t.Fatalf("setup: no auto Content-Type row")
	}
	req, _, cancel, err := rig.tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if sent := req.Header.Get("Content-Type"); h.Value.Text() != sent {
		t.Errorf("the GraphQL Headers list shows the auto row Content-Type: %s, the request is sent with %s", h.Value.Text(), sent)
	}

	http := newVStackRig()
	http.tab.ReqEditor.SetText("plain")
	http.frames(2)
	http.tab.ProtocolClickables[2].Click()
	http.frames(2)
	if h := generatedHeader(http.tab, "Content-Type"); h == nil || h.Value.Text() != "application/json" {
		t.Errorf("after switching HTTP -> GraphQL the auto Content-Type row is not application/json")
	}
	http.tab.ProtocolClickables[0].Click()
	http.frames(2)
	if h := generatedHeader(http.tab, "Content-Type"); h == nil || h.Value.Text() != "text/plain" {
		t.Errorf("after switching back to HTTP the auto Content-Type row does not follow the body again")
	}
}

func TestP4N6GraphQLAddHeaderFitsTheRows(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 900))
	rig.tab.ReqSubTab = reqSubParams
	rig.tab.Headers = rig.tab.Headers[:0]
	for i := 0; i < 6; i++ {
		rig.tab.AddHeader("X-H"+itoa(i), "v")
	}
	rig.tab.HeadersAbsHeight = 60
	rig.frames(3)
	rig.tab.AddHeaderBtn.Click()
	rig.frames(3)
	rows := len(rig.tab.Headers)
	if want := rows*28 + 4; rig.tab.HeadersAbsHeight < want {
		t.Errorf("after + in the GraphQL Headers list the pane is %ddp for %d rows, want %ddp (it was sized for the HTTP Params sub-tab)", rig.tab.HeadersAbsHeight, rows, want)
	}
}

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

func TestP4C10LayoutModeButtonShowsPinnedState(t *testing.T) {
	cases := []struct {
		name              string
		mode              int
		vertical, stacked bool
		active, pinned    bool
	}{
		{"auto, side by side: horizontal button", LayoutModeAuto, false, false, true, false},
		{"auto, side by side: vertical button", LayoutModeAuto, true, false, false, false},
		{"auto, stacked: vertical button", LayoutModeAuto, true, true, true, false},
		{"pinned horizontal: horizontal button", LayoutModeHoriz, false, false, true, true},
		{"pinned horizontal: vertical button", LayoutModeHoriz, true, false, false, false},
		{"pinned horizontal but too narrow: horizontal button", LayoutModeHoriz, false, true, false, true},
		{"pinned horizontal but too narrow: vertical button", LayoutModeHoriz, true, true, true, false},
		{"pinned vertical: vertical button", LayoutModeVert, true, true, true, true},
		{"pinned vertical: horizontal button", LayoutModeVert, false, true, false, false},
	}
	for _, c := range cases {
		active, pinned := layoutModeBtnLook(c.mode, c.vertical, c.stacked)
		if active != c.active || pinned != c.pinned {
			t.Errorf("%s: drawn active=%v pinned=%v, want active=%v pinned=%v", c.name, active, pinned, c.active, c.pinned)
		}
	}

	rig := newVStackRig()
	rig.tab.LayoutMode = LayoutModeAuto
	rig.size = image.Pt(1300, 600)
	rig.frames(3)
	rig.tab.LayoutHorizBtn.Click()
	rig.frames(2)
	if rig.tab.LayoutMode != LayoutModeHoriz {
		t.Fatalf("a click on the horizontal button did not pin the layout")
	}
	rig.tab.LayoutHorizBtn.Click()
	rig.frames(2)
	if rig.tab.LayoutMode != LayoutModeAuto {
		t.Errorf("a second click on the pinned button must release it back to auto")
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

func TestP4X1WSActionButtonSaysWhatItDoes(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	rig.frames(2)
	for _, c := range []struct {
		state   WSState
		label   string
		enabled bool
		cancel  bool
	}{
		{WSStateIdle, "CONNECT", true, false},
		{WSStateClosed, "CONNECT", true, false},
		{WSStateConnecting, "CANCEL", true, true},
		{WSStateOpen, "SEND", true, false},
		{WSStateClosing, "CLOSING", false, false},
	} {
		s.setState(c.state)
		a := rig.tab.actionButton()
		if a.label != c.label || a.enabled != c.enabled || a.cancel != c.cancel {
			t.Errorf("socket %v: the action button reads %q (enabled=%v cancel=%v), want %q (enabled=%v cancel=%v)", c.state, a.label, a.enabled, a.cancel, c.label, c.enabled, c.cancel)
		}
	}
	s.setState(WSStateIdle)
	rig.tab.RunOpen = true
	if a := rig.tab.actionButton(); a.label != "CONNECT" {
		t.Errorf("a WS tab whose HTTP side was left in Multiple mode reads %q, want CONNECT", a.label)
	}
	rig.tab.RunOpen = false

	band := image.Rect(rig.size.X-140, 2, rig.size.X, 30)
	rig.frames(2)
	idle, ok := rig.hoverBox(&rig.tab.SendBtn, band, 1, 4)
	if !ok {
		t.Fatalf("setup: action button not found")
	}
	s.setState(WSStateOpen)
	rig.frames(2)
	if open, ok := rig.hoverBox(&rig.tab.SendBtn, band, 1, 4); !ok || open.Dx() != idle.Dx() {
		t.Errorf("the action button is %dpx wide while connected and %dpx while closed", open.Dx(), idle.Dx())
	}
	s.setState(WSStateConnecting)
	rig.frames(2)
	cancel, ok := rig.hoverBox(&rig.tab.CancelBtn, band, 1, 4)
	if !ok {
		t.Fatalf("while connecting the action button is not the CANCEL control")
	}
	if cancel.Dx() != idle.Dx() {
		t.Errorf("the action button is %dpx wide while connecting and %dpx while closed", cancel.Dx(), idle.Dx())
	}
	rig.tab.CancelRequest()
	if st := s.State(); st == WSStateConnecting {
		t.Errorf("CANCEL while connecting left the socket in %v", st)
	}

	s.setState(WSStateClosing)
	rig.tab.WSConnect(context.Background(), nil, nil, nil)
	if st := s.State(); st != WSStateClosing {
		t.Errorf("a click while the socket is closing started a new connection (state %v)", st)
	}
	s.setState(WSStateClosed)
}

func TestP4X2DetailFollowsTheClickedRowInTheSameFrame(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 5; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("msg" + itoa(i))})
	}
	rig.frames(3)
	click := func(i int) {
		t.Helper()
		area := image.Rect(100, rig.paneTop()+s.splitPaneRec, 101, rig.size.Y)
		row, ok := rig.hoverBox(s.RowClicks[i], area, 1, 2)
		if !ok {
			t.Fatalf("setup: row %d not on screen", i)
		}
		y := (row.Min.Y + row.Max.Y) / 2
		rig.hoverAt(100, y)
		rig.r.Queue(pointerPress(100, y))
		rig.frame()
		rig.r.Queue(pointerRelease(100, y))
		rig.frame()
	}
	listH := s.lastListH
	click(1)
	if s.Selected != 1 {
		t.Fatalf("a click on row 1 selected %d", s.Selected)
	}
	if got := s.DetailEditor.Text(); got != "msg1" {
		t.Errorf("in the frame of the click Detail holds %q, want msg1", got)
	}
	if s.lastListH >= listH {
		t.Errorf("a single click did not open Detail in its own frame (the list is still %dpx tall): it only shows up on the next input", s.lastListH)
	}
	click(3)
	if got := s.DetailEditor.Text(); s.Selected != 3 || got != "msg3" {
		t.Errorf("with Detail open a single click on another row left Detail on %q (selected %d), want msg3", got, s.Selected)
	}
	s.ClearBtn.Click()
	rig.frame()
	if s.Selected != -1 {
		t.Errorf("Clear left message %d selected", s.Selected)
	}
}

func TestP4X3ConnectionRowsAskForAFrameAndShowOnIt(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, echoUntilClosed)
	rig := newWSVRig()
	rig.tab.URLInput.SetText(url)
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	rig.frames(2)
	if s.notify == nil {
		t.Fatalf("setup: no debouncer")
	}
	var fired, seen atomic.Int32
	s.notify.fire = func() {
		seen.Store(int32(len(wsMessages(s))))
		fired.Add(1)
	}
	asked := func(what string) {
		t.Helper()
		time.Sleep(80 * time.Millisecond)
		if n := len(wsMessages(s)); fired.Load() == 0 || int(seen.Load()) != n {
			t.Errorf("%s: the window was last asked for a frame when the log had %d rows (asked %d times), it has %d now", what, seen.Load(), fired.Load(), n)
		}
		fired.Store(0)
	}
	tailShown := func(what, want string) {
		t.Helper()
		rig.frame()
		msgs := wsMessages(s)
		last := msgs[len(msgs)-1]
		if !strings.Contains(last.Note, want) {
			t.Fatalf("%s: last log row is %q, want %q", what, last.Note, want)
		}
		if p := s.MessagesList.Position; p.First+p.Count != len(s.viewIdx) {
			t.Errorf("%s: one frame later the %q row is not on screen (rows %d..%d of %d shown)", what, want, p.First, p.First+p.Count, len(s.viewIdx))
		}
	}

	go s.appendNote(1, "note from the connection goroutine")
	asked("a note appended by the connection goroutine")

	rig.tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	asked("connect")
	tailShown("connect", "Connected")
	if text, _ := s.statusSnapshot(); text != "Connected" {
		t.Fatalf("setup: status %q", text)
	}

	for i := 0; i < 30; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("m")})
	}
	rig.frames(3)
	s.MessagesList.Position.First = 0
	s.MessagesList.Position.Offset = 0
	s.MessagesList.Position.BeforeEnd = true
	s.followTail = false
	rig.frames(2)
	if s.followTail {
		t.Fatalf("setup: the list is still following the tail")
	}

	rig.tab.WSDisconnect()
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
	asked("disconnect")
	rig.frames(2)

	rig.tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	asked("reconnect")
	tailShown("reconnect", "Connected")
	rig.tab.WSDisconnect()
	waitWS(t, s, func() bool { return s.State() == WSStateClosed })
}

func TestP4X4LogRowsSpanThePane(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 3; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("m")})
	}
	rig.frames(3)
	area := image.Rect(100, rig.paneTop()+s.splitPaneRec, 101, rig.size.Y)
	row, ok := rig.hoverBox(s.RowClicks[0], area, 1, 2)
	if !ok {
		t.Fatalf("setup: first row not found")
	}
	y := (row.Min.Y + row.Max.Y) / 2
	paneRight := rig.size.X - 4
	rig.hoverAt(paneRight-3, y)
	if !s.RowClicks[0].Hovered() {
		t.Errorf("3px from the pane's right edge the log row does not react: its fill stops before the edge (scrollbar gutter)")
	}
	rig.hoverAt(4+2, y)
	if !s.RowClicks[0].Hovered() {
		t.Errorf("the log row does not reach the pane's left edge")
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
		t.Errorf("runner status colours differ from the MITM history list (2xx MethodGet, 3xx Accent, 4xx MethodPost, 5xx Danger)")
	}
}

func TestP4X6ProtocolSwitchClosesTheSocket(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, echoUntilClosed)
	rig := newWSVRig()
	rig.tab.URLInput.SetText(url)
	s := rig.tab.EnsureWS()
	rig.frames(2)
	rig.tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	rig.tab.ProtocolClickables[2].Click()
	rig.frames(2)
	if rig.tab.Method != MethodGraphQL {
		t.Fatalf("setup: protocol not switched (%q)", rig.tab.Method)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && s.State() != WSStateClosed {
		time.Sleep(5 * time.Millisecond)
	}
	if st := s.State(); st != WSStateClosed {
		t.Errorf("the socket is still %v behind a tab that now shows GraphQL", st)
		rig.tab.WSDisconnect()
	}
}

func TestP4X7HeadersPaneFitsTallerRows(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(800, 900)
	rig.tab.AddHeader("X-One", "1")
	rig.tab.AddHeader("X-Two", "2")
	metric := unit.Metric{PxPerDp: 1, PxPerSp: 2}
	frame := func() layout.Context {
		rig.now = rig.now.Add(16 * time.Millisecond)
		rig.ops.Reset()
		gtx := layout.Context{Ops: rig.ops, Metric: metric, Constraints: layout.Exact(rig.size), Now: rig.now, Source: rig.r.Source()}
		rig.tab.Layout(gtx, rig.th, rig.win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
		rig.r.Frame(rig.ops)
		return gtx
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	rig.tab.AddHeaderBtn.Click()
	var gtx layout.Context
	for i := 0; i < 3; i++ {
		gtx = frame()
	}
	rowH := widgets.KVRowHeight(gtx, rig.th)
	if rowH <= 26 {
		t.Fatalf("setup: row height %d did not grow with the text size", rowH)
	}
	rows := len(rig.tab.Headers)
	need := rows*(rowH+2) + 4
	if rig.tab.HeadersAbsHeight < need {
		t.Errorf("after + the Headers pane is %dpx for %d rows of %dpx, want at least %dpx: the last rows are clipped", rig.tab.HeadersAbsHeight, rows, rowH, need)
	}
}

func (rig *vstackRig) kvDividerFollowsAllRows(t *testing.T, top, bottom int) {
	t.Helper()
	var ys []int
	x0 := -1
	for y := top; y < bottom; y += 4 {
		for x := 40; x < 500; x += 3 {
			if rig.cursorAt(x, y) == pointer.CursorColResize {
				if x0 < 0 {
					x0 = x
				}
				ys = append(ys, y)
				break
			}
		}
	}
	if len(ys) < 12 {
		t.Fatalf("setup: Key|Value divider found on %d scan lines, want at least 3 rows", len(ys))
	}
	y0, yN := ys[1], ys[len(ys)-2]
	box := rig.cursorBox(x0, y0, pointer.CursorColResize)
	x0 = (box.Min.X + box.Max.X) / 2
	rig.hoverAt(x0, yN)
	rig.r.Queue(pointerPress(x0, yN))
	rig.frame()
	rig.r.Queue(pointerMove(x0+40, yN))
	rig.frame()
	rig.r.Queue(pointerRelease(x0+40, yN))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x0+40), float32(y0)), Source: pointer.Mouse})
	if c := rig.r.Cursor(); c != pointer.CursorColResize {
		t.Errorf("in the frame of the drag the first row's divider did not follow the grabbed row (cursor at its new place is %v): rows above lag one frame", c)
	}
	rig.frames(2)
}

func TestP4X8HeaderDividerDragMovesAllRowsAtOnce(t *testing.T) {
	t.Run("ws", func(t *testing.T) {
		rig := newWSVRig()
		rig.size = image.Pt(800, 800)
		s := rig.tab.EnsureWS()
		rig.tab.AddHeader("Origin", "http://a")
		rig.tab.AddHeader("Cookie", "c=1")
		rig.tab.AddHeader("X-Three", "3")
		rig.frames(3)
		rig.kvDividerFollowsAllRows(t, rig.paneTop(), rig.paneTop()+s.splitPaneRec)
	})
	t.Run("graphql", func(t *testing.T) {
		rig := newGQLRig(image.Pt(1000, 800))
		rig.tab.AddHeader("X-Two", "2")
		rig.tab.AddHeader("X-Three", "3")
		rig.frames(3)
		rig.kvDividerFollowsAllRows(t, rig.paneTop(), rig.paneTop()+rig.tab.splitPaneRec)
	})
}
