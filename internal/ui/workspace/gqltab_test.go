package workspace

import (
	"encoding/json"
	"image"
	"io"
	"testing"
	"time"

	"rete/internal/ui/collections"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func (rig *vstackRig) typeText(s string) {
	rig.r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: s})
	rig.frame()
	rig.frame()
}

func (rig *vstackRig) pressKey(name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rig.frame()
	rig.frame()
}

func (rig *vstackRig) focusTag(tag any) {
	rig.r.Source().Execute(key.FocusCmd{Tag: tag})
	rig.frame()
	rig.frame()
}

func (rig *vstackRig) hoverCovers(t *testing.T, y, x0, x1 int, btns ...*widget.Clickable) int {
	t.Helper()
	dead := 0
	for x := x0; x < x1; x++ {
		rig.hoverAt(x, y)
		hit := false
		for _, b := range btns {
			if b.Hovered() {
				hit = true
			}
		}
		if !hit {
			dead++
		}
	}
	rig.hoverAt(-50, -50)
	return dead
}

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

func (rig *vstackRig) p5Find(btn *widget.Clickable, area image.Rectangle) (image.Point, bool) {
	box, ok := rig.hoverBox(btn, area, 3, 6)
	if !ok {
		return image.Point{}, false
	}
	return image.Pt((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2), true
}

func (rig *vstackRig) p5ClickSubTab(t *testing.T, name string, btn *widget.Clickable) {
	t.Helper()
	p, ok := rig.p5Find(btn, p5TabBand(rig))
	if !ok {
		t.Fatalf("the GraphQL pane has no %s sub-tab to click", name)
	}
	rig.clickXY(p.X, p.Y)
	rig.frames(2)
}

func (rig *vstackRig) p5ClickTextField(t *testing.T, name string, x, y0, y1 int) {
	t.Helper()
	runs := rig.cursorRuns(x, y0, y1, pointer.CursorText)
	if len(runs) == 0 {
		t.Fatalf("no %s field under x=%d between y=%d and y=%d", name, x, y0, y1)
	}
	rig.clickXY(x, (runs[0][0]+runs[0][1])/2)
	rig.frames(2)
}

func (rig *vstackRig) p5PickBearer(t *testing.T) {
	t.Helper()
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if rig.tab.ReqSubTab != reqSubAuth {
		t.Fatalf("a click on the Auth sub-tab left the pane on sub-tab %d", rig.tab.ReqSubTab)
	}
	top := rig.paneTop() + 34
	sel, ok := rig.p5Find(&rig.tab.AuthTypeBtn, image.Rect(0, top, 300, top+50))
	if !ok {
		t.Fatalf("the Auth panel shows no type selector")
	}
	rig.clickXY(sel.X, sel.Y)
	if !rig.tab.AuthTypeOpen {
		t.Fatalf("a click on the auth type selector did not open its menu")
	}
	box, ok := rig.hoverBox(&rig.tab.AuthTypeChoices[authBearer], image.Rect(sel.X, 0, sel.X+1, rig.size.Y), 1, 4)
	if !ok {
		t.Fatalf("the Bearer Token item is not reachable in the auth type menu")
	}
	rig.clickXY(sel.X, (box.Min.Y+box.Max.Y)/2)
	rig.frames(2)
	if rig.tab.AuthType != authBearer {
		t.Fatalf("picking Bearer Token left the auth type at %d", rig.tab.AuthType)
	}
	rig.p5ClickTextField(t, "Token", 300, top, top+rig.tab.headersRenderH)
}

func (rig *vstackRig) hoverAt(x, y int) {
	widgets.GlobalPointerPos = f32.Pt(float32(x), float32(y))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
	rig.frame()
}

func (rig *vstackRig) clickXY(x, y int) {
	widgets.GlobalPointerPos = f32.Pt(float32(x), float32(y))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointerPress(x, y))
	rig.frame()
	rig.r.Queue(pointerRelease(x, y))
	rig.frame()
	rig.frame()
}

func (rig *vstackRig) hoverBox(btn *widget.Clickable, area image.Rectangle, stepX, stepY int) (image.Rectangle, bool) {
	var box image.Rectangle
	found := false
	for y := area.Min.Y; y < area.Max.Y; y += stepY {
		for x := area.Min.X; x < area.Max.X; x += stepX {
			rig.hoverAt(x, y)
			if !btn.Hovered() {
				continue
			}
			p := image.Rect(x, y, x+1, y+1)
			if !found {
				box = p
				found = true
			} else {
				box = box.Union(p)
			}
		}
	}
	rig.hoverAt(-50, -50)
	return box, found
}

func (rig *vstackRig) frames(n int) {
	for i := 0; i < n; i++ {
		rig.frame()
	}
}

func (rig *vstackRig) locate(t *testing.T, name string, btn *widget.Clickable, area image.Rectangle, stepX, stepY int) image.Point {
	t.Helper()
	box, ok := rig.hoverBox(btn, area, stepX, stepY)
	if !ok {
		t.Fatalf("setup: %s not found in %v", name, area)
	}
	return image.Pt((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
}

func (rig *vstackRig) hbSliderScreenY() int {
	return rig.paneTop() + rig.tab.reqPaneAboveHeadersPx(rig.gtx()) + rig.tab.headersRenderH + 2
}

func TestGraphQLCopyButtonsRunWithoutPanic(t *testing.T) {
	rig := newGQLRig(image.Pt(1200, 700))
	rig.frame()
	g := rig.tab.GQL
	g.QueryCopyBtn.Click()
	rig.frame()
	g.VarsCopyBtn.Click()
	rig.frame()
	rig.frame()
	if g.Query.Text() != "query { me { id name } }" {
		t.Errorf("copying must not disturb the query: %q", g.Query.Text())
	}
}

func TestHTTPMethod(t *testing.T) {
	cases := []struct{ method, want string }{
		{MethodGraphQL, "POST"},
		{"GET", "GET"},
		{"DELETE", "DELETE"},
		{"", ""},
	}
	for _, c := range cases {
		tab := NewRequestTab("t")
		tab.Method = c.method
		if got := tab.httpMethod(); got != c.want {
			t.Errorf("httpMethod() with Method=%q = %q, want %q", c.method, got, c.want)
		}
	}
}

func TestEnsureGQLIsIdempotent(t *testing.T) {
	tab := NewRequestTab("t")
	if tab.GQL != nil {
		t.Fatal("new tab already has a GQL session")
	}
	g := tab.EnsureGQL()
	if g == nil {
		t.Fatal("EnsureGQL returned nil")
	}
	if g.VarsSplitRatio != 0.6 {
		t.Errorf("VarsSplitRatio = %v, want 0.6", g.VarsSplitRatio)
	}
	if again := tab.EnsureGQL(); again != g {
		t.Error("EnsureGQL created a second session")
	}
}

func TestGraphQLPayload(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		vars      string
		env       map[string]string
		wantQuery string
		wantVars  string
		wantErr   bool
	}{
		{
			name:      "query only",
			query:     "{ me { id } }",
			wantQuery: "{ me { id } }",
		},
		{
			name:      "query with variables",
			query:     "query($id:ID!){ user(id:$id){ name } }",
			vars:      `{"id":"7"}`,
			wantQuery: "query($id:ID!){ user(id:$id){ name } }",
			wantVars:  `{"id":"7"}`,
		},
		{
			name:      "whitespace-only variables omitted",
			query:     "{ me }",
			vars:      "   \n\t ",
			wantQuery: "{ me }",
		},
		{
			name:    "invalid json variables",
			query:   "{ me }",
			vars:    `{"id":}`,
			wantErr: true,
		},
		{
			name:      "env substitution in query and vars",
			query:     "{ user(id:{{uid}}) }",
			vars:      `{"tenant":"{{tenant}}"}`,
			env:       map[string]string{"uid": "42", "tenant": "acme"},
			wantQuery: "{ user(id:42) }",
			wantVars:  `{"tenant":"acme"}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tab := NewRequestTab("t")
			g := tab.EnsureGQL()
			g.Query.SetText(c.query)
			g.Variables.SetText(c.vars)

			data, err := tab.graphQLPayload(c.env)
			if c.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("graphQLPayload error: %v", err)
			}
			var p struct {
				Query     string          `json:"query"`
				Variables json.RawMessage `json:"variables"`
			}
			if err := json.Unmarshal(data, &p); err != nil {
				t.Fatalf("payload is not valid JSON: %v (%s)", err, data)
			}
			if p.Query != c.wantQuery {
				t.Errorf("query = %q, want %q", p.Query, c.wantQuery)
			}
			if c.wantVars == "" {
				if len(p.Variables) != 0 {
					t.Errorf("variables = %s, want omitted", p.Variables)
				}
			} else if string(p.Variables) != c.wantVars {
				t.Errorf("variables = %s, want %s", p.Variables, c.wantVars)
			}
		})
	}
}

func TestBuildGraphQLBody(t *testing.T) {
	tab := NewRequestTab("t")
	g := tab.EnsureGQL()
	g.Query.SetText("{ me }")

	r, ct, err := tab.buildGraphQLBody(nil)
	if err != nil {
		t.Fatalf("buildGraphQLBody error: %v", err)
	}
	if ct != "application/json" {
		t.Errorf("content type = %q, want application/json", ct)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !json.Valid(b) {
		t.Errorf("body is not valid JSON: %s", b)
	}

	g.Variables.SetText(`{"bad":}`)
	if _, _, err := tab.buildGraphQLBody(nil); err == nil {
		t.Error("buildGraphQLBody accepted invalid variables JSON")
	}
}

func (rig *vstackRig) frameScaled(scale float32) {
	rig.now = rig.now.Add(16 * time.Millisecond)
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	rig.tab.Layout(gtx, rig.th, rig.win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	rig.r.Frame(rig.ops)
}

func (rig *vstackRig) gtxScaled(scale float32) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
	}
}

func (rig *vstackRig) paneTopScaled(gtx layout.Context) int {
	urlRow := gtx.Dp(unit.Dp(1)) + gtx.Dp(unit.Dp(28)) + gtx.Dp(unit.Dp(8))
	return urlRow + gtx.Dp(unit.Dp(1)) + rig.tab.layoutModeBarHeight(gtx)
}

func (rig *vstackRig) frameWithSearchShortcut() {
	rig.now = rig.now.Add(16 * time.Millisecond)
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	rig.tab.Layout(gtx, rig.th, rig.win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	rig.tab.HandleSearchShortcut(gtx)
	rig.r.Frame(rig.ops)
}

type vstackRig struct {
	r    input.Router
	ops  *op.Ops
	tab  *RequestTab
	th   *material.Theme
	win  *app.Window
	now  time.Time
	size image.Point
}

func (rig *vstackRig) frame() {
	rig.now = rig.now.Add(16 * time.Millisecond)
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
		Source:      rig.r.Source(),
	}
	rig.tab.Layout(gtx, rig.th, rig.win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	rig.r.Frame(rig.ops)
}

func (rig *vstackRig) gtx() layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.size),
		Now:         rig.now,
	}
}

func (rig *vstackRig) paneTop() int {
	return 37 + 1 + 30
}

func (rig *vstackRig) paneH() int {
	return rig.tab.splitPaneRec
}

func (rig *vstackRig) splitDividerY() int {
	return rig.paneTop() + rig.paneH() + 2
}

func (rig *vstackRig) headersSliderY() int {
	return rig.paneTop() + rig.tab.reqPaneAboveHeadersPx(rig.gtx()) + rig.tab.headersRenderH + 2
}

func (rig *vstackRig) drag(x, y0, y1 int) {
	rig.r.Queue(pointerPress(x, y0))
	rig.frame()
	steps := 4
	for i := 1; i <= steps; i++ {
		y := y0 + (y1-y0)*i/steps
		rig.r.Queue(pointerMove(x, y))
		rig.frame()
	}
	rig.r.Queue(pointerRelease(x, y1))
	rig.frame()
	rig.frame()
}

func (rig *vstackRig) wsExtent() float32 {
	return float32(rig.size.Y - 37 - 2 - 30 - 4)
}

func (rig *vstackRig) wsPaneH() int {
	s := rig.tab.EnsureWS()
	return int(s.ComposerRatio*rig.wsExtent() + 0.5)
}

func (rig *vstackRig) wsDividerY() int {
	return rig.paneTop() + rig.wsPaneH() + 2
}

func (rig *vstackRig) wsHeadersSliderY() int {
	s := rig.tab.EnsureWS()
	return rig.paneTop() + 66 + s.headersRenderH + 2
}
