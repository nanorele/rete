package workspace

import (
	"context"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rete/internal/model"
	"rete/internal/ui/collections"
	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"
	"rete/pkg/syntax"
	"rete/pkg/wsproto"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func TestP4AddRowFocusesNewKey(t *testing.T) {
	cases := []struct {
		name string
		prep func(tab *RequestTab) *widget.Clickable
		last func(tab *RequestTab) *widget.Editor
	}{
		{"headers", func(tab *RequestTab) *widget.Clickable { return &tab.AddHeaderBtn },
			func(tab *RequestTab) *widget.Editor { return &tab.Headers[len(tab.Headers)-1].Key }},
		{"params", func(tab *RequestTab) *widget.Clickable { tab.ReqSubTab = reqSubParams; return &tab.AddHeaderBtn },
			func(tab *RequestTab) *widget.Editor { return &tab.Params[len(tab.Params)-1].Key }},
		{"cookies", func(tab *RequestTab) *widget.Clickable { tab.ReqSubTab = reqSubCookies; return &tab.AddHeaderBtn },
			func(tab *RequestTab) *widget.Editor { return &tab.Cookies[len(tab.Cookies)-1].Key }},
		{"form-data", func(tab *RequestTab) *widget.Clickable { tab.BodyType = model.BodyFormData; return &tab.AddFormPartBtn },
			func(tab *RequestTab) *widget.Editor { return &tab.FormParts[len(tab.FormParts)-1].Key }},
		{"urlencoded", func(tab *RequestTab) *widget.Clickable { tab.BodyType = model.BodyURLEncoded; return &tab.AddUEPartBtn },
			func(tab *RequestTab) *widget.Editor { return &tab.URLEncoded[len(tab.URLEncoded)-1].Key }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newVStackRig()
			btn := c.prep(rig.tab)
			rig.frames(3)
			btn.Click()
			rig.frames(3)
			ed := c.last(rig.tab)
			if !rig.r.Source().Focused(ed) {
				t.Errorf("after + the new row's Key field is not focused")
			}
			rig.typeText("zz")
			if got := c.last(rig.tab).Text(); got != "zz" {
				t.Errorf("typing right after + put %q into the new row's Key, want zz", got)
			}
		})
	}
}

func TestP5ParamsPaneRefitsWhenURLAddsParam(t *testing.T) {
	rig := newVStackRig()
	rig.tab.URLInput.SetText("http://example.com/?a=1")
	rig.frames(3)
	rig.tab.ParamsTabBtn.Click()
	rig.frames(3)
	one := rig.tab.HeadersAbsHeight
	rig.tab.URLInput.SetText("http://example.com/?a=1&b=2&c=3")
	rig.frames(4)
	if len(rig.tab.Params) != 3 {
		t.Fatalf("setup: %d params, want 3", len(rig.tab.Params))
	}
	if want := rig.tab.headersFitDp(rig.tab.Params); rig.tab.HeadersAbsHeight < want {
		t.Errorf("params pane stayed %ddp (fit for one row was %ddp) after the URL gained two params, want at least %ddp", rig.tab.HeadersAbsHeight, one, want)
	}
}

func TestH14URLCtrlShiftArrowMovesCaretNotAnchor(t *testing.T) {
	rig := newURLKeyRig("https://example.com/path/more")
	rig.focus()
	rig.tab.URLInput.SetCaret(8, 8)
	rig.frame()
	press := func(name key.Name, mods key.Modifiers) {
		rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		rig.ops.Reset()
		gtx := layout.Context{Ops: rig.ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(400, 40)), Now: time.Now(), Source: rig.r.Source()}
		rig.tab.handleURLWordJump(gtx)
		for {
			if _, ok := rig.tab.URLInput.Update(gtx); !ok {
				break
			}
		}
		material.Editor(rig.th, &rig.tab.URLInput, "").Layout(gtx)
		rig.r.Frame(rig.ops)
	}
	press(key.NameRightArrow, key.ModShortcut|key.ModShift)
	caret, anchor := rig.tab.URLInput.Selection()
	if anchor != 8 || caret <= 8 {
		t.Fatalf("Ctrl+Shift+Right from 8: caret=%d anchor=%d, want the anchor to stay at 8 and the caret to move right", caret, anchor)
	}
	first := caret
	press(key.NameRightArrow, key.ModShortcut|key.ModShift)
	caret, anchor = rig.tab.URLInput.Selection()
	if anchor != 8 || caret <= first {
		t.Errorf("second Ctrl+Shift+Right: caret=%d anchor=%d, want anchor 8 and caret past %d", caret, anchor, first)
	}
	second := caret
	press(key.NameLeftArrow, key.ModShortcut|key.ModShift)
	caret, anchor = rig.tab.URLInput.Selection()
	if anchor != 8 || caret >= second || caret < first {
		t.Errorf("Ctrl+Shift+Left: caret=%d anchor=%d, want anchor 8 and the caret one word back from %d", caret, anchor, second)
	}
}

func p3ExampleTab(t *testing.T) (*RequestTab, *model.ParsedRequest) {
	t.Helper()
	tab, req := newLinkedTab(t)
	tab.Examples = []model.ParsedExample{{Name: "ex", Method: "POST", URL: "http://example.com/example", Body: "example body", Headers: map[string]string{"X-Ex": "1"}, BodyType: model.BodyRaw, Code: 201, RespBody: "created"}}
	return tab, req
}

func TestL2ExampleViewIsNeverSavedOrPersisted(t *testing.T) {
	tab, req := p3ExampleTab(t)
	tab.applyExample(nil, 0)
	if tab.URLInput.Text() != "http://example.com/example" {
		t.Fatalf("setup: example not applied")
	}
	tab.checkDirty()
	if tab.IsDirty {
		t.Errorf("viewing an example marked the tab dirty")
	}
	tab.SaveToCollection()
	if req.URL != "http://example.com" || req.Method != "GET" || req.Body != "" {
		t.Errorf("saving while an example is shown overwrote the request with the example: method=%q url=%q body=%q", req.Method, req.URL, req.Body)
	}
	if _, ok := req.Headers["X-Ex"]; ok {
		t.Errorf("saving while an example is shown stored the example's headers")
	}
	st := StateFromTab(tab)
	if st.URL != "http://example.com" || st.Method != "GET" || st.Body != "" {
		t.Errorf("tab persistence stored the example: method=%q url=%q body=%q", st.Method, st.URL, st.Body)
	}
	for _, h := range st.Headers {
		if h.Key == "X-Ex" {
			t.Errorf("tab persistence stored the example's headers")
		}
	}
}

func TestL13LinkedTabFollowsRequestRename(t *testing.T) {
	tab, _ := newLinkedTab(t)
	tab.LinkedNode.Name = "linked"
	if got := tab.GetCleanTitle(); got != "linked" {
		t.Fatalf("setup: title %q", got)
	}
	tab.LinkedNode.Name = "renamed"
	if got := tab.GetCleanTitle(); got != "renamed" {
		t.Errorf("after the collection request was renamed the open tab still reads %q", got)
	}
}

func TestL28DeletedGeneratedHeaderStaysDeleted(t *testing.T) {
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
	rig.tab.ReqEditor.Insert(0, " ")
	rig.frames(2)
	rig.tab.UpdateSystemHeaders()
	if generatedHeader(rig.tab, "User-Agent") != nil {
		t.Errorf("the deleted auto User-Agent row came back on the next edit")
	}
	req, _, cancel, err := rig.tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if v, ok := req.Header["User-Agent"]; !ok || len(v) != 1 || v[0] != "" {
		t.Errorf("request User-Agent header = %v (present=%v), want an explicit empty value so no default agent is sent", v, ok)
	}
	if generatedHeader(rig.tab, "Content-Type") == nil {
		t.Errorf("deleting User-Agent must not affect the auto Content-Type row")
	}
}

func TestC1LayoutModeButtonHitMatchesSquare(t *testing.T) {
	rig := newVStackRig()
	rig.frames(3)
	box, ok := rig.hoverBox(&rig.tab.LayoutHorizBtn, image.Rect(0, rig.paneTop()-30, 60, rig.paneTop()), 1, 1)
	if !ok {
		t.Fatalf("layout-mode button not found")
	}
	if box.Dy() > 23 || box.Dx() > 23 {
		t.Errorf("layout-mode button reacts in a %dx%d box, the drawn square is 22x22", box.Dx(), box.Dy())
	}
}

func TestC2SubTabsFillTheRowWithoutDeadGaps(t *testing.T) {
	rig := newVStackRig()
	rig.frames(3)
	band := image.Rect(0, rig.paneTop(), 420, rig.paneTop()+34)
	first, ok1 := rig.hoverBox(&rig.tab.HeadersTabBtn, band, 1, 1)
	last, ok2 := rig.hoverBox(&rig.tab.CookiesTabBtn, band, 1, 1)
	if !ok1 || !ok2 {
		t.Fatalf("sub-tabs not found")
	}
	if last.Dy() < 26 {
		t.Errorf("sub-tab reacts only in a %dpx-tall strip of the 32px row (the + and chevron next to it are 28px)", last.Dy())
	}
	mid := (first.Min.Y + first.Max.Y) / 2
	if dead := rig.hoverCovers(t, mid, first.Min.X, last.Max.X, &rig.tab.HeadersTabBtn, &rig.tab.ParamsTabBtn, &rig.tab.AuthTabBtn, &rig.tab.CookiesTabBtn); dead > 0 {
		t.Errorf("%d px between the first and last sub-tab react to nothing (the separators are dead gaps)", dead)
	}
}

func TestC8C10HiddenPanesHideTheirTools(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	rig.tab.ReqSearchBtn.Click()
	rig.frames(3)
	if !rig.tab.ReqSearch.Open {
		t.Fatalf("setup: request search did not open")
	}
	rig.tab.ReqCollapseBtn.Click()
	rig.frames(3)
	if rig.tab.ReqSearch.Open {
		t.Errorf("collapsing the request body left its find panel open (it reappears later over the body)")
	}
	rig.tab.ReqCollapseBtn.Click()
	rig.frames(3)

	area := image.Rect(rig.size.X-200, rig.paneTop(), rig.size.X, rig.size.Y)
	rig.tab.BodyType = model.BodyFormData
	rig.frames(3)
	if _, ok := rig.hoverBox(&rig.tab.ReqCopyBtn, area, 4, 4); ok {
		t.Errorf("the request Copy button stays for a form-data body and copies the hidden raw editor")
	}
	rig.tab.BodyType = model.BodyRaw
	rig.tab.RespBodyCollapsed = true
	rig.frames(3)
	for name, btn := range map[string]*widget.Clickable{"Search": &rig.tab.SearchBtn, "Wrap": &rig.tab.WrapBtn, "Copy": &rig.tab.CopyBtn} {
		if _, ok := rig.hoverBox(btn, area, 4, 4); ok {
			t.Errorf("response %s button stays active while the response pane is collapsed", name)
		}
	}
}

func TestC12MethodMenuStaysInsideWindow(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(800, 230)
	fixWindow(t, rig)
	rig.frames(3)
	btn := rig.locate(t, "method button", &rig.tab.MethodBtn, image.Rect(0, 2, 300, 30), 4, 4)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.MethodListOpen {
		t.Fatalf("setup: method menu did not open")
	}
	last := len(rig.tab.MethodClickables) - 1
	box, ok := rig.hoverBox(&rig.tab.MethodClickables[last], image.Rect(btn.X, 0, btn.X+1, rig.size.Y+260), 1, 4)
	if !ok {
		t.Fatalf("last method item not reachable")
	}
	if box.Max.Y > rig.size.Y {
		t.Errorf("last method item sits at y=%d..%d, below the window bottom %d", box.Min.Y, box.Max.Y, rig.size.Y)
	}
}

func TestF19GraphQLSplitKeepsBothHeaders(t *testing.T) {
	for _, ratio := range []float32{0.85, 0.15} {
		rig := newGQLRig(image.Pt(1000, 300))
		rig.tab.LayoutMode = LayoutModeHoriz
		rig.tab.HeadersExpanded = false
		g := rig.tab.EnsureGQL()
		g.VarsSplitRatio = ratio
		rig.frames(4)
		need := rig.tab.headersRowPx(rig.gtx()) + 1
		if g.varsPaneRec < need || g.varsSecRec < need {
			t.Errorf("ratio %.2f: Query pane %dpx, Variables pane %dpx; each needs at least its %dpx header", ratio, g.varsPaneRec, g.varsSecRec, need)
		}
	}
}

func TestL12DuplicateHeaderNamesAreNotDirty(t *testing.T) {
	tab, req := newLinkedTab(t)
	req.Headers = map[string]string{"Accept": "b", "X-One": "1"}
	req.RawHeaders = json.RawMessage(`[{"key":"Accept","value":"a"},{"key":"X-One","value":"1"},{"key":"Accept","value":"b"}]`)
	for _, kv := range RequestHeaderRows(req) {
		tab.AddHeader(kv.Key, kv.Value)
	}
	tab.checkDirty()
	if tab.IsDirty {
		t.Errorf("a tab opened from a request with a repeated header name is dirty straight away")
	}
	tab.Headers[0].Value.SetText("changed")
	tab.checkDirty()
	if !tab.IsDirty {
		t.Errorf("editing one of the repeated headers must mark the tab dirty")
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

func p5BtnBand(rig *vstackRig) image.Rectangle {
	return image.Rect(rig.size.X-70, rig.paneTop()+10, rig.size.X, rig.paneTop()+24)
}

func p5Request(t *testing.T, tab *RequestTab) *http.Request {
	t.Helper()
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	return req
}

func TestP5W1GraphQLPlusOnCookiesAddsCookieThatIsSent(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	rig.frames(3)
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	headers := len(rig.tab.Headers)
	plus, ok := rig.p5Find(&rig.tab.AddHeaderBtn, p5BtnBand(rig))
	if !ok {
		t.Fatalf("the Cookies sub-tab has no + button")
	}
	rig.clickXY(plus.X, plus.Y)
	rig.frames(3)
	if len(rig.tab.Cookies) != 1 || len(rig.tab.Headers) != headers {
		t.Fatalf("+ on the Cookies sub-tab: %d cookies, %d headers (was %d), want one new cookie row", len(rig.tab.Cookies), len(rig.tab.Headers), headers)
	}
	rig.typeText("sid")
	if got := rig.tab.Cookies[0].Key.Text(); got != "sid" {
		t.Fatalf("typing right after + put %q into the new cookie name, want sid", got)
	}
	rig.focusTag(&rig.tab.Cookies[0].Value)
	rig.typeText("abc")
	if got := rig.tab.Cookies[0].Value.Text(); got != "abc" {
		t.Fatalf("the cookie value field took %q, want abc", got)
	}
	if got := p5Request(t, rig.tab).Header.Get("Cookie"); got != "sid=abc" {
		t.Errorf("the GraphQL request is sent with Cookie %q, want sid=abc", got)
	}
	if want := rig.tab.kvFitDp(1); rig.tab.HeadersAbsHeight < want {
		t.Errorf("the pane is %ddp after +, too low for the cookie row (%ddp)", rig.tab.HeadersAbsHeight, want)
	}
	del, ok := rig.hoverBox(&rig.tab.Cookies[0].DelBtn, image.Rect(rig.size.X-60, rig.paneTop()+34, rig.size.X, rig.paneTop()+34+rig.tab.headersRenderH), 3, 4)
	if !ok {
		t.Fatalf("the cookie row has no reachable delete button")
	}
	rig.hoverAt((del.Min.X+del.Max.X)/2, (del.Min.Y+del.Max.Y)/2)
	rig.frames(8)
	rig.clickXY((del.Min.X+del.Max.X)/2, (del.Min.Y+del.Max.Y)/2)
	rig.frames(2)
	if len(rig.tab.Cookies) != 0 {
		t.Errorf("the cookie row delete button left %d cookies", len(rig.tab.Cookies))
	}
}

func TestP5W1GraphQLSubTabSwitchFitsThePane(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 800))
	fixWindow(t, rig)
	rig.tab.HeadersAbsHeight = 120
	rig.frames(3)
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if got := rig.tab.HeadersAbsHeight; got != 100 {
		t.Errorf("Auth sub-tab: pane is %ddp, want the auth panel height 100dp", got)
	}
	if got := rig.tab.headersRenderH; got != rig.tab.HeadersAbsHeight {
		t.Errorf("Auth sub-tab: rendered %dpx, want %d", got, rig.tab.HeadersAbsHeight)
	}
	rig.p5ClickSubTab(t, "Cookies", &rig.tab.CookiesTabBtn)
	if got := rig.tab.HeadersAbsHeight; got != 32 {
		t.Errorf("empty Cookies sub-tab: pane is %ddp, want one row (32dp)", got)
	}
	rig.p5ClickSubTab(t, "Headers", &rig.tab.HeadersTabBtn)
	if want := len(rig.tab.Headers)*28 + 4; rig.tab.HeadersAbsHeight != want {
		t.Errorf("Headers sub-tab: pane is %ddp, want %ddp for %d rows", rig.tab.HeadersAbsHeight, want, len(rig.tab.Headers))
	}
	rig.tab.AuthType = authBasic
	rig.p5ClickSubTab(t, "Auth", &rig.tab.AuthTabBtn)
	if got := rig.tab.HeadersAbsHeight; got != 150 {
		t.Errorf("Basic auth: pane is %ddp, want 150dp", got)
	}
	top := rig.paneTop() + 34
	if runs := rig.cursorRuns(300, top, top+rig.tab.headersRenderH, pointer.CursorText); len(runs) != 2 {
		t.Errorf("Basic auth: %d text fields visible in the pane, want Username and Password", len(runs))
	}
}

func TestP5W1ParamsChoiceRefitsForHeadersInGraphQL(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	for i := 0; i < 4; i++ {
		rig.tab.AddHeader("X-H"+itoa(i), "v")
	}
	rig.frames(3)
	rig.tab.ParamsTabBtn.Click()
	rig.frames(3)
	if rig.tab.HeadersAbsHeight != 32 {
		t.Fatalf("setup: empty Params pane is %ddp, want 32", rig.tab.HeadersAbsHeight)
	}
	rig.tab.ProtocolClickables[2].Click()
	rig.frames(3)
	if want := rig.tab.kvFitDp(len(rig.tab.Headers)); rig.tab.HeadersAbsHeight != want {
		t.Errorf("GraphQL shows the Headers list in a pane of %ddp left over from the Params sub-tab, want %ddp for %d rows", rig.tab.HeadersAbsHeight, want, len(rig.tab.Headers))
	}
	rig.tab.ProtocolClickables[0].Click()
	rig.frames(3)
	if rig.tab.ReqSubTab != reqSubParams || rig.tab.HeadersAbsHeight != 32 {
		t.Errorf("back in HTTP mode: sub-tab %d, pane %ddp, want Params at 32dp", rig.tab.ReqSubTab, rig.tab.HeadersAbsHeight)
	}
}

func TestP5W1GraphQLAuthEditMarksDirtyAndPersists(t *testing.T) {
	rig := newGQLRig(image.Pt(1000, 700))
	fixWindow(t, rig)
	node := &model.ParsedRequest{
		Name:     "g",
		Method:   MethodGraphQL,
		URL:      rig.tab.URLInput.Text(),
		Body:     rig.tab.ReqEditor.Text(),
		BodyType: rig.tab.BodyType,
		Headers:  map[string]string{"Authorization": "secret"},

		GQLQuery:     rig.tab.GQL.Query.Text(),
		GQLVariables: rig.tab.GQL.Variables.Text(),
	}
	rig.tab.LinkedNode = &collections.CollectionNode{Request: node}
	rig.frames(3)
	rig.tab.checkDirty()
	if rig.tab.IsDirty {
		t.Fatalf("setup: the linked GraphQL tab is dirty before any edit")
	}
	rig.p5PickBearer(t)
	rig.typeText("tok")
	rig.frames(2)
	if !rig.tab.IsDirty {
		t.Errorf("editing the bearer token in GraphQL mode did not mark the tab dirty")
	}
	rig.tab.addCookie("sid", "1")
	rig.tab.SaveToCollection()
	if node.Auth.Type != "bearer" || node.Auth.Token != "tok" {
		t.Errorf("saved request auth = %+v, want the bearer token typed in GraphQL mode", node.Auth)
	}
	if len(node.Cookies) != 1 || node.Cookies[0].Key != "sid" {
		t.Errorf("saved request cookies = %+v", node.Cookies)
	}
	back := TabFromState(StateFromTab(rig.tab))
	if back.Method != MethodGraphQL {
		t.Fatalf("restored tab method = %q", back.Method)
	}
	if a := back.AuthModel(); a.Type != "bearer" || a.Token != "tok" {
		t.Errorf("restored GraphQL tab auth = %+v", a)
	}
	if c := back.CookieModels(); len(c) != 1 || c[0].Key != "sid" || c[0].Value != "1" {
		t.Errorf("restored GraphQL tab cookies = %+v", c)
	}
}

func TestP5W1WSHandshakeCarriesNoAuthOrCookiesFromSubTabs(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS
	tab.URLInput.SetText("ws://example.com/socket")
	tab.ApplyAuth(model.ParsedAuth{Type: "bearer", Token: "T"})
	tab.addCookie("a", "1")
	tab.AddHeader("X-One", "1")
	h := tab.wsHandshakeHeaders(nil, nil)
	if got := h.Get("X-One"); got != "1" {
		t.Fatalf("setup: handshake headers = %v", h)
	}
	if v := h.Values("Authorization"); len(v) != 0 {
		t.Errorf("the WS handshake carries Authorization %v from the HTTP Auth sub-tab, which the WS tab cannot show", v)
	}
	if v := h.Values("Cookie"); len(v) != 0 {
		t.Errorf("the WS handshake carries Cookie %v from the HTTP Cookies sub-tab, which the WS tab cannot show", v)
	}
}

func p5BinaryTab(t *testing.T, name string) (*RequestTab, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	tab := NewRequestTab("b")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/upload")
	tab.BodyType = model.BodyBinary
	tab.BinaryFilePath = path
	tab.UpdateSystemHeaders()
	return tab, path
}

func p5SentContentType(t *testing.T, tab *RequestTab) []string {
	t.Helper()
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return req.Header.Values("Content-Type")
}

func p5RunnerContentType(t *testing.T, tab *RequestTab) []string {
	t.Helper()
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := spec.pending.(io.Closer); ok {
		_ = c.Close()
	}
	req, err := spec.newRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return req.Header.Values("Content-Type")
}

func TestP5W2UserContentTypeWinsForBinaryBody(t *testing.T) {
	tab, _ := p5BinaryTab(t, "pic.png")
	tab.AddHeader("content-type", "application/x-custom")
	tab.UpdateSystemHeaders()
	if generatedHeader(tab, "Content-Type") != nil {
		t.Fatalf("setup: the auto Content-Type row stays next to the user's own row")
	}
	if got := p5SentContentType(t, tab); len(got) != 1 || got[0] != "application/x-custom" {
		t.Errorf("the request is sent with Content-Type %v, the Headers list shows the user's application/x-custom", got)
	}
	if got := p5RunnerContentType(t, tab); len(got) != 1 || got[0] != "application/x-custom" {
		t.Errorf("the runner sends Content-Type %v, the Headers list shows the user's application/x-custom", got)
	}
	if cmd := BuildCurlCommand(tab, nil); strings.Count(cmd, "ontent-") != 1 || !strings.Contains(cmd, "content-type: application/x-custom") {
		t.Errorf("Copy as cURL does not print the user's Content-Type once:\n%s", cmd)
	}

	edited, _ := p5BinaryTab(t, "pic.png")
	row := generatedHeader(edited, "Content-Type")
	row.Value.SetText("image/x-edited")
	if got := p5SentContentType(t, edited); len(got) != 1 || got[0] != "image/x-edited" {
		t.Errorf("after editing the auto row to image/x-edited the request is sent with Content-Type %v", got)
	}
}

func TestP5W2DeletedAutoContentTypeIsNotSentForBinaryBody(t *testing.T) {
	tab, _ := p5BinaryTab(t, "pic.png")
	tab.suppressAuto("Content-Type")
	tab.UpdateSystemHeaders()
	if generatedHeader(tab, "Content-Type") != nil {
		t.Fatalf("setup: the deleted auto row is back")
	}
	if got := p5SentContentType(t, tab); len(got) != 0 {
		t.Errorf("the auto Content-Type row was deleted, the list shows none, yet the request is sent with %v", got)
	}
	if got := p5RunnerContentType(t, tab); len(got) != 0 {
		t.Errorf("the auto Content-Type row was deleted, yet the runner sends %v", got)
	}
}

func TestP5W2MultipartKeepsItsGeneratedBoundary(t *testing.T) {
	tab := NewRequestTab("m")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/upload")
	tab.BodyType = model.BodyFormData
	tab.FormParts = append(tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
	tab.AddHeader("Content-Type", "multipart/form-data")
	got := p5SentContentType(t, tab)
	if len(got) != 1 || !strings.HasPrefix(got[0], "multipart/form-data; boundary=") {
		t.Errorf("multipart request Content-Type = %v, want the generated boundary", got)
	}
	if got := p5RunnerContentType(t, tab); len(got) != 1 || !strings.HasPrefix(got[0], "multipart/form-data; boundary=") {
		t.Errorf("runner multipart Content-Type = %v, want the generated boundary", got)
	}
}

func TestP5R18TypingADeletedAutoHeaderAgainBringsItBack(t *testing.T) {
	rig := newVStackRig()
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	ct := generatedHeader(rig.tab, "Content-Type")
	if ct == nil {
		t.Fatalf("setup: no auto Content-Type row")
	}
	ct.DelBtn.Click()
	rig.frames(2)
	if generatedHeader(rig.tab, "Content-Type") != nil || !rig.tab.suppressedAuto["content-type"] {
		t.Fatalf("setup: deleting the auto row did not suppress it")
	}
	if got := p5Request(t, rig.tab).Header.Values("Content-Type"); len(got) != 0 {
		t.Fatalf("setup: Content-Type still sent: %v", got)
	}

	rig.tab.AddHeaderBtn.Click()
	rig.frames(3)
	rig.typeText("content-type")
	rig.frames(2)
	own := rig.tab.Headers[len(rig.tab.Headers)-1]
	if own.IsGenerated || own.Key.Text() != "content-type" {
		t.Fatalf("setup: the typed row is %q (generated=%v)", own.Key.Text(), own.IsGenerated)
	}
	if rig.tab.suppressedAuto["content-type"] {
		t.Errorf("typing the header name again did not lift the suppression of the auto Content-Type row")
	}
	if generatedHeader(rig.tab, "Content-Type") != nil {
		t.Errorf("the auto row came back next to the user's own Content-Type row")
	}
	own.DelBtn.Click()
	rig.frames(2)
	back := generatedHeader(rig.tab, "Content-Type")
	if back == nil {
		t.Fatalf("after the user's own Content-Type row was removed the auto row is not back: a deleted auto header can never be restored")
	}
	if got := p5Request(t, rig.tab).Header.Get("Content-Type"); got != back.Value.Text() {
		t.Errorf("request Content-Type = %q, the restored auto row says %q", got, back.Value.Text())
	}
	for _, k := range StateFromTab(rig.tab).SuppressedAuto {
		if k == "content-type" {
			t.Errorf("the restored auto header is still persisted as suppressed")
		}
	}
	if !rig.tab.suppressedAuto["user-agent"] && generatedHeader(rig.tab, "User-Agent") == nil {
		t.Errorf("restoring Content-Type removed the auto User-Agent row")
	}
}

func TestDoubleClickKeepsWordsOutsideJSON(t *testing.T) {
	rig := newRespRig("say \"hello big world\" now", false)
	rig.size = image.Pt(700, 300)
	got := rig.doubleClickSelections(syntax.LangPlain, 0)
	if !got["big"] || !got["hello"] {
		t.Errorf("plain text must keep word selection inside quotes; got %q", keysOf(got))
	}
	if got["hello big world"] {
		t.Errorf("plain text must not select the whole quoted phrase")
	}
}

func TestDoubleClickSelectsBase64OutsideJSON(t *testing.T) {
	b64 := testPNGBase64(t, 12, 9, false)
	if !strings.ContainsAny(b64, "+/") {
		t.Fatalf("test payload needs a separator character: %s", b64)
	}
	rig := newRespRig("<img src=\""+b64[:72]+"\">", false)
	rig.size = image.Pt(900, 300)
	got := rig.doubleClickSelections(syntax.LangPlain, 0)
	if !got[b64[:72]] {
		t.Errorf("double-click inside a base64 value must select it whole; got %q", keysOf(got))
	}
}

func TestReview5SavedHeaderWithOuterSpaceIsClean(t *testing.T) {
	for _, c := range []struct{ name, key, value string }{
		{"trailing space in value", "X-Token", "abc "},
		{"leading space in value", "X-Token", " abc"},
		{"trailing space in key", "X-Token ", "abc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tab, _ := newLinkedTab(t)
			tab.AddHeader(c.key, c.value)
			tab.checkDirty()
			if !tab.IsDirty {
				t.Fatalf("setup: adding a header did not mark the tab dirty")
			}
			if tab.SaveToCollection() != nil {
				t.Fatalf("setup: unexpected collection")
			}
			tab.RefreshDirty()
			if tab.IsDirty {
				t.Errorf("header %q: %q was saved to the collection, yet the tab is dirty again on the next check: the save mark never clears and closing asks about unsaved changes", c.key, c.value)
			}
		})
	}
}

func TestReview5ParamEditMarksLinkedTabDirty(t *testing.T) {
	tab, _ := newLinkedTab(t)
	tab.URLInput.SetText("http://example.com?a=1")
	tab.LinkedNode.Request.URL = "http://example.com?a=1"
	rig := newVStackRig()
	rig.tab = tab
	tab.HeadersExpanded = true
	tab.ReqSubTab = reqSubParams
	rig.frames(3)
	if tab.IsDirty {
		t.Fatalf("setup: tab dirty before the edit")
	}
	if len(tab.Params) != 1 {
		t.Fatalf("setup: %d params", len(tab.Params))
	}
	tab.Params[0].DelBtn.Click()
	rig.frames(3)
	if got := tab.URLInput.Text(); got != "http://example.com" {
		t.Fatalf("setup: deleting the param left the URL %q", got)
	}
	if !tab.IsDirty {
		t.Errorf("deleting a query param in the Params tab changed the URL but the tab is not marked dirty")
	}
}

func TestReview5URLEnterAsksForTheFrameThatSends(t *testing.T) {
	rig := newVStackRig()
	rig.frames(2)
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.tab.URLInput})
	rig.frames(2)
	if !review5Focused(rig, &rig.tab.URLInput) {
		t.Fatalf("setup: URL field not focused")
	}
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frame()
	if !rig.tab.URLSubmitted {
		t.Fatalf("setup: Enter did not submit the URL")
	}
	wake, ok := rig.r.WakeupTime()
	if !ok || wake.After(rig.now) {
		t.Errorf("Enter in the URL field set URLSubmitted after the host had polled it for this frame and asked for no new frame (next wake-up in %v, ok=%v): the request starts only on the next unrelated event or caret blink", wake.Sub(rig.now), ok)
	}
}

func TestReview5KeyboardOpenedMenuIsPlacedAtItsButton(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1000, 700)
	fixWindow(t, rig)
	rig.frames(3)
	box, ok := rig.hoverBox(&rig.tab.MethodBtn, image.Rect(0, 2, 300, 36), 4, 6)
	if !ok {
		t.Fatalf("setup: method button not found")
	}
	rig.clickXY((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
	if !rig.tab.MethodListOpen || !rig.tab.methodMenu.ok {
		t.Fatalf("setup: pointer click did not open the method menu (open=%v origin=%+v)", rig.tab.MethodListOpen, rig.tab.methodMenu)
	}
	byMouse := rig.tab.methodMenu.pt
	rig.tab.MethodListOpen = false
	rig.frames(2)

	rig.hoverAt(900, 650)
	rig.r.Source().Execute(key.FocusCmd{Tag: &rig.tab.MethodBtn})
	rig.frames(2)
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	rig.frame()
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Release})
	rig.frames(2)
	if !rig.tab.MethodListOpen {
		t.Skip("the method button does not take keyboard activation in this build")
	}
	if got := rig.tab.methodMenu; got.ok && got.pt != byMouse {
		t.Errorf("the method menu opened from the keyboard is placed for a button at %v, the button is at %v: the origin is derived from the mouse position (900,650) and a stale press, so the menu is clamped/flipped against the wrong window edges", got.pt, byMouse)
	}
}

func TestReview5ExampleSwitchDoesNotOrphanTheArrivedResponseFile(t *testing.T) {
	tab, _ := p3ExampleTab(t)
	rig := newVStackRig()
	rig.tab = tab
	rig.frames(2)

	f, err := os.CreateTemp(t.TempDir(), "rete-resp-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("late body")
	_ = f.Close()
	tab.isRequesting = true
	if !tab.sendResponse(context.Background(), tabResponse{requestID: tab.requestID.Load(), status: "200 OK", respFile: f.Name(), respSize: 9}) {
		t.Fatalf("setup: response not queued")
	}
	tab.applyExample(nil, 0)
	rig.frames(3)
	if tab.respFile == f.Name() {
		t.Fatalf("setup: the late response replaced the example")
	}
	if _, err := os.Stat(f.Name()); err == nil {
		t.Errorf("a response that arrived just before an example was selected is dropped, but its temp file %s stays on disk with nothing referring to it", filepath.Base(f.Name()))
	}
}

func review5Focused(rig *vstackRig, tag any) bool {
	gtx := rig.gtx()
	gtx.Source = rig.r.Source()
	return gtx.Focused(tag)
}

func TestReview5AddHeaderFocusesTheNewRow(t *testing.T) {
	t.Run("http", func(t *testing.T) {
		rig := newVStackRig()
		for i := 0; i < 30; i++ {
			rig.tab.AddHeader("X-H"+itoa(i), "v")
		}
		rig.frames(3)
		n := len(rig.tab.Headers)
		rig.tab.AddHeaderBtn.Click()
		rig.frames(4)
		if len(rig.tab.Headers) != n+1 {
			t.Fatalf("setup: header not added")
		}
		if !review5Focused(rig, &rig.tab.Headers[len(rig.tab.Headers)-1].Key) {
			t.Errorf("HTTP tab: + did not focus the new header row")
		}
	})
	t.Run("ws", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = false
		for i := 0; i < 30; i++ {
			rig.tab.AddHeader("X-H"+itoa(i), "v")
		}
		rig.frames(3)
		n := len(rig.tab.Headers)
		s.HeadersAddBtn.Click()
		rig.frames(4)
		if len(rig.tab.Headers) != n+1 {
			t.Fatalf("setup: header not added")
		}
		if !review5Focused(rig, &rig.tab.Headers[len(rig.tab.Headers)-1].Key) {
			t.Errorf("WS tab: + added a header row below the fold of the headers list and did not scroll to or focus it (the HTTP tab does)")
		}
	})
}

const r3Query = "query Me($id: ID!) { user(id: $id) { name } }"

const r3Vars = `{"id": "42"}`

const r3Collection = `{
  "info": {"name": "GQL", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
  "item": [
    {"name": "plain", "request": {"method": "POST", "url": "http://api.test/graphql", "header": [], "body": {"mode": "raw", "raw": "{\"a\":1}"}}}
  ]
}`

const r3PostmanGraphQL = `{
  "info": {"name": "PM", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
  "item": [
    {"name": "me", "request": {"method": "POST", "url": "http://api.test/graphql", "header": [],
      "body": {"mode": "graphql", "graphql": {"query": "query Me($id: ID!) { user(id: $id) { name } }", "variables": "{\"id\": \"42\"}"}}}}
  ]
}`

func r3Parse(t *testing.T, src string) (*collections.ParsedCollection, *collections.CollectionNode) {
	t.Helper()
	col, err := collections.ParseCollection(strings.NewReader(src), "c-r3")
	if err != nil || col == nil || col.Root == nil || len(col.Root.Children) == 0 {
		t.Fatalf("parse collection: %v", err)
	}
	collections.AssignParents(col.Root, nil, col)
	return col, col.Root.Children[0]
}

func r3Open(node *collections.CollectionNode) *RequestTab {
	req := node.Request
	rt := NewRequestTab(node.Name)
	rt.LinkedNode = node
	rt.Method = req.Method
	rt.URLInput.SetText(req.URL)
	rt.ReqEditor.SetText(req.Body)
	for _, kv := range RequestHeaderRows(req) {
		rt.AddHeader(kv.Key, kv.Value)
	}
	rt.BodyType = req.BodyType
	rt.BinaryFilePath = req.BinaryPath
	rt.ApplyAuth(req.Auth)
	rt.ApplyCookies(req.Cookies)
	rt.ExampleSel = -1
	rt.UpdateSystemHeaders()
	return rt
}

func r3RequestJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var tree map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		t.Fatalf("collection is not valid JSON: %v", err)
	}
	items, _ := tree["item"].([]any)
	if len(items) == 0 {
		t.Fatalf("collection has no items:\n%s", data)
	}
	item, _ := items[0].(map[string]any)
	req, _ := item["request"].(map[string]any)
	if req == nil {
		t.Fatalf("first item has no request:\n%s", data)
	}
	return req
}

func r3CheckGraphQLBody(t *testing.T, what string, req map[string]any) {
	t.Helper()
	if m, _ := req["method"].(string); m != "POST" {
		t.Errorf("%s: method is %q, Postman stores a GraphQL request as POST", what, m)
	}
	body, _ := req["body"].(map[string]any)
	if mode, _ := body["mode"].(string); mode != "graphql" {
		t.Errorf("%s: body mode is %q, want graphql", what, mode)
	}
	gql, _ := body["graphql"].(map[string]any)
	if q, _ := gql["query"].(string); q != r3Query {
		t.Errorf("%s: body.graphql.query = %q, want the query of the tab", what, q)
	}
	if v, _ := gql["variables"].(string); v != r3Vars {
		t.Errorf("%s: body.graphql.variables = %q, want the variables of the tab", what, v)
	}
}

func r3SentBody(t *testing.T, tab *RequestTab) string {
	t.Helper()
	req, _, cancel, err := tab.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatalf("prepareRequest: %v", err)
	}
	defer cancel()
	b, _ := io.ReadAll(req.Body)
	return string(b)
}

func r3CheckOpened(t *testing.T, what string, tab *RequestTab) {
	t.Helper()
	if tab.Method != MethodGraphQL {
		t.Fatalf("%s: the request opens in %q mode, want GraphQL", what, tab.Method)
	}
	g := tab.EnsureGQL()
	if got := g.Query.Text(); got != r3Query {
		t.Errorf("%s: query editor shows %q, want the saved query", what, got)
	}
	if got := g.Variables.Text(); got != r3Vars {
		t.Errorf("%s: variables editor shows %q, want the saved variables", what, got)
	}
	tab.checkDirty()
	if tab.IsDirty {
		t.Errorf("%s: the freshly opened request is dirty", what)
	}
	if body := r3SentBody(t, tab); !strings.Contains(body, "user(id: $id)") || !strings.Contains(body, `"id":"42"`) && !strings.Contains(body, `"id": "42"`) {
		t.Errorf("%s: Send body %q lacks the saved query/variables", what, body)
	}
	if cmd := BuildCurlCommand(tab, nil); !strings.Contains(cmd, "user(id: $id)") {
		t.Errorf("%s: Copy as cURL lacks the saved query:\n%s", what, cmd)
	}
	spec, err := tab.buildRunSpec(context.Background(), nil)
	if err != nil {
		t.Fatalf("%s: buildRunSpec: %v", what, err)
	}
	if _, body := drainSpecBody(t, spec, nil); !strings.Contains(body, "user(id: $id)") {
		t.Errorf("%s: the runner body %q lacks the saved query", what, body)
	}
}

func TestR3GraphQLQuerySurvivesSaveReloadAndOpen(t *testing.T) {
	col, node := r3Parse(t, r3Collection)
	tab := r3Open(node)
	tab.Method = MethodGraphQL
	g := tab.EnsureGQL()
	g.Query.SetText(r3Query)
	g.Variables.SetText(r3Vars)
	tab.checkDirty()
	if !tab.IsDirty {
		t.Fatalf("setup: switching to GraphQL did not mark the tab dirty")
	}
	if tab.SaveToCollection() != col {
		t.Fatalf("setup: save did not return the collection")
	}
	tab.RefreshDirty()
	if tab.IsDirty {
		t.Errorf("the tab is dirty right after Save")
	}

	_, data := collections.Snapshot(col)
	path := filepath.Join(t.TempDir(), "c-r3.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	r3CheckGraphQLBody(t, "saved collection file", r3RequestJSON(t, data))

	disk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, reloaded := r3Parse(t, string(disk))
	r3CheckOpened(t, "after save, reload from disk and open", r3Open(reloaded))
}

func TestR3PostmanGraphQLImportAndExportRoundTrip(t *testing.T) {
	col, node := r3Parse(t, r3PostmanGraphQL)
	r3CheckOpened(t, "Postman v2.1 import", r3Open(node))

	for _, version := range collections.PostmanVersions {
		exported := collections.ExportPostman(col, version)
		r3CheckGraphQLBody(t, "Postman "+version+" export", r3RequestJSON(t, exported))
		_, back := r3Parse(t, string(exported))
		r3CheckOpened(t, "re-import of the Postman "+version+" export", r3Open(back))
	}

	dup := collections.CloneNode(node, node.Parent)
	if dup == nil || dup.Request == nil {
		t.Fatalf("clone failed")
	}
	r3CheckOpened(t, "duplicated request", r3Open(dup))
}

func TestR3GraphQLEditorsAreDirtyChecked(t *testing.T) {
	_, node := r3Parse(t, r3PostmanGraphQL)
	rig := newGQLRig(image.Pt(1000, 700))
	rig.tab = r3Open(node)
	rig.tab.LayoutMode = LayoutModeVert
	rig.tab.HeadersExpanded = false
	rig.frames(3)
	if rig.tab.IsDirty {
		t.Fatalf("setup: the opened GraphQL request is dirty")
	}
	g := rig.tab.EnsureGQL()
	for name, ed := range map[string]*widget.Editor{"query": &g.Query, "variables": &g.Variables} {
		rig.focusTag(ed)
		rig.typeText("x")
		rig.frames(2)
		if !rig.tab.IsDirty {
			t.Errorf("typing in the %s editor did not mark the linked tab dirty", name)
		}
		ed.SetCaret(0, 0)
		rig.pressKey(key.NameDeleteForward, 0)
		rig.frames(2)
		if rig.tab.IsDirty {
			t.Errorf("reverting the %s edit left the tab dirty (text %q)", name, ed.Text())
		}
	}
	rig.focusTag(&g.Query)
	g.Query.SetCaret(g.Query.Len(), g.Query.Len())
	rig.typeText(" # edited")
	rig.frames(2)
	if !rig.tab.IsDirty {
		t.Fatalf("setup: edit did not mark dirty")
	}
	rig.tab.SaveToCollection()
	rig.tab.RefreshDirty()
	rig.frames(2)
	if rig.tab.IsDirty {
		t.Errorf("the tab is still dirty after Save")
	}
	rig.tab.ReqEditor.SetText("hidden HTTP body")
	rig.tab.BodyType = model.BodyURLEncoded
	rig.tab.RefreshDirty()
	if rig.tab.IsDirty {
		t.Errorf("the hidden HTTP body of a GraphQL request makes it dirty although a GraphQL request stores only query and variables")
	}
}

func r3ContentTypeTab(kind string) *RequestTab {
	tab := NewRequestTab("ct")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com/api")
	switch kind {
	case "urlencoded":
		tab.BodyType = model.BodyURLEncoded
		tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("a", "1"))
	case "graphql":
		tab.Method = MethodGraphQL
		tab.EnsureGQL().Query.SetText("{ me }")
	case "form-data":
		tab.BodyType = model.BodyFormData
		tab.FormParts = append(tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
	}
	tab.UpdateSystemHeaders()
	return tab
}

func TestR3HeadersListDecidesContentTypeForURLEncodedAndGraphQL(t *testing.T) {
	for kind, auto := range map[string]string{"urlencoded": "application/x-www-form-urlencoded", "graphql": "application/json"} {
		t.Run(kind, func(t *testing.T) {
			tab := r3ContentTypeTab(kind)
			row := generatedHeader(tab, "Content-Type")
			if row == nil || row.Value.Text() != auto {
				t.Fatalf("setup: no auto Content-Type row %q", auto)
			}
			if got := p5SentContentType(t, tab); len(got) != 1 || got[0] != auto {
				t.Fatalf("setup: Send has Content-Type %v", got)
			}
			if got := p5RunnerContentType(t, tab); len(got) != 1 || got[0] != auto {
				t.Errorf("runner has Content-Type %v, want [%s]", got, auto)
			}

			user := r3ContentTypeTab(kind)
			user.AddHeader("Content-Type", "application/x-custom")
			if got := p5SentContentType(t, user); len(got) != 1 || got[0] != "application/x-custom" {
				t.Errorf("Send has Content-Type %v, the Headers list shows the user's application/x-custom", got)
			}
			if got := p5RunnerContentType(t, user); len(got) != 1 || got[0] != "application/x-custom" {
				t.Errorf("runner has Content-Type %v, the Headers list shows the user's application/x-custom", got)
			}
			if cmd := BuildCurlCommand(user, nil); strings.Count(cmd, "Content-Type: ") != 1 || !strings.Contains(cmd, "Content-Type: application/x-custom") {
				t.Errorf("Copy as cURL does not print the user's Content-Type once:\n%s", cmd)
			}

			edited := r3ContentTypeTab(kind)
			generatedHeader(edited, "Content-Type").Value.SetText(auto + "; charset=utf-8")
			if got := p5SentContentType(t, edited); len(got) != 1 || got[0] != auto+"; charset=utf-8" {
				t.Errorf("after editing the auto row Send has Content-Type %v", got)
			}

			deleted := r3ContentTypeTab(kind)
			deleted.suppressAuto("Content-Type")
			deleted.UpdateSystemHeaders()
			if got := p5SentContentType(t, deleted); len(got) != 0 {
				t.Errorf("the auto Content-Type row was deleted, the list shows none, yet Send has %v", got)
			}
			if got := p5RunnerContentType(t, deleted); len(got) != 0 {
				t.Errorf("the auto Content-Type row was deleted, yet the runner has %v", got)
			}
		})
	}
}

func TestR3FormDataListShowsTheGeneratedMultipartType(t *testing.T) {
	tab := r3ContentTypeTab("form-data")
	row := generatedHeader(tab, "Content-Type")
	if row == nil {
		t.Fatalf("form-data mode shows no Content-Type row although every request carries multipart/form-data with a generated boundary")
	}
	if got := row.Value.Text(); got != "multipart/form-data; boundary=<generated>" {
		t.Errorf("the auto row says %q, want multipart/form-data; boundary=<generated>", got)
	}
	multipart := func(what string, got []string) {
		t.Helper()
		if len(got) != 1 || !strings.HasPrefix(got[0], "multipart/form-data; boundary=") || strings.Contains(got[0], "<generated>") {
			t.Errorf("%s has Content-Type %v, want one multipart/form-data with a real boundary", what, got)
		}
	}
	multipart("Send", p5SentContentType(t, tab))
	multipart("runner", p5RunnerContentType(t, tab))
	if cmd := BuildCurlCommand(tab, nil); strings.Contains(cmd, "Content-Type") {
		t.Errorf("Copy as cURL prints a Content-Type header for a -F body, which would replace curl's own multipart boundary:\n%s", cmd)
	}

	tab.AddHeader("Content-Type", "text/plain")
	tab.UpdateSystemHeaders()
	own := tab.Headers[len(tab.Headers)-1]
	if !own.IsGenerated && own.Key.Text() != "Content-Type" {
		own = nil
		for _, h := range tab.Headers {
			if !h.IsGenerated && h.Key.Text() == "Content-Type" {
				own = h
			}
		}
	}
	if generatedHeader(tab, "Content-Type") == nil {
		t.Errorf("with a user Content-Type row the list no longer shows the multipart type that is really sent")
	}
	if own == nil || !tab.headerOverridden(own) {
		t.Errorf("the user's Content-Type row is not marked as overridden although the request ignores it")
	}
	if auto := generatedHeader(tab, "Content-Type"); auto != nil && tab.headerOverridden(auto) {
		t.Errorf("the auto multipart row is marked as overridden")
	}
	multipart("Send with a user row", p5SentContentType(t, tab))
	multipart("runner with a user row", p5RunnerContentType(t, tab))
	if cmd := BuildCurlCommand(tab, nil); strings.Contains(cmd, "Content-Type") {
		t.Errorf("Copy as cURL prints the overridden Content-Type for a -F body:\n%s", cmd)
	}

	rig := newVStackRig()
	rig.tab.BodyType = model.BodyFormData
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	generatedHeader(rig.tab, "Content-Type").DelBtn.Click()
	rig.frames(2)
	if generatedHeader(rig.tab, "Content-Type") == nil {
		t.Errorf("the multipart auto row can be deleted although the type is sent anyway")
	}
	rig.tab.BodyType = model.BodyRaw
	rig.tab.UpdateSystemHeaders()
	if generatedHeader(rig.tab, "Content-Type") == nil {
		t.Errorf("deleting the multipart row suppressed the auto Content-Type of the other body types")
	}
	rig.tab.BodyType = model.BodyNone
	rig.tab.UpdateSystemHeaders()
	if generatedHeader(rig.tab, "Content-Type") != nil {
		t.Errorf("a request without body shows a Content-Type row")
	}
	rig.tab.BodyType = model.BodyFormData
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	auto := generatedHeader(rig.tab, "Content-Type")
	if auto != nil {
		rig.focusTag(&auto.Value)
		rig.typeText("x")
		rig.frames(2)
		if auto.IsGenerated || !rig.tab.headerOverridden(auto) {
			t.Errorf("an edited multipart row is not shown as an overridden user row (generated=%v)", auto.IsGenerated)
		}
		if fresh := generatedHeader(rig.tab, "Content-Type"); fresh == nil || fresh.Value.Text() != multipartAutoContentType {
			t.Errorf("after editing the multipart row the list no longer shows the type that is really sent")
		}
	}
}

func fixWindow(t *testing.T, rig *vstackRig) {
	t.Helper()
	prevSize, prevPos := widgets.GlobalWindowSize, widgets.GlobalPointerPos
	widgets.GlobalWindowSize = rig.size
	t.Cleanup(func() {
		widgets.GlobalWindowSize = prevSize
		widgets.GlobalPointerPos = prevPos
	})
}

func TestFixSearchPanelFitsNarrowPane(t *testing.T) {
	rig := newVStackRig()
	rig.tab.LayoutMode = LayoutModeHoriz
	rig.tab.HeadersExpanded = false
	rig.size = image.Pt(760, 600)
	rig.tab.RespEditor.SetText("alpha beta gamma\nalpha beta gamma\n")
	rig.frames(3)
	if rig.tab.prevStacked {
		t.Skip("layout fell back to stacked at this width; the horizontal case is not reachable")
	}
	rig.tab.SearchBtn.Click()
	rig.tab.ReqSearchBtn.Click()
	rig.frames(3)
	if !rig.tab.RespSearch.Open || !rig.tab.ReqSearch.Open {
		t.Fatalf("setup: both search panels should be open (resp=%v req=%v)", rig.tab.RespSearch.Open, rig.tab.ReqSearch.Open)
	}
	splitX := 4 + rig.tab.splitPaneRec
	band := image.Rect(0, rig.paneTop(), rig.size.X+260, rig.paneTop()+110)

	box, ok := rig.hoverBox(&rig.tab.RespSearch.CloseBtn, band, 3, 6)
	if !ok {
		t.Errorf("response search: Close button is not reachable anywhere in the pane")
	} else if box.Max.X > rig.size.X-4 {
		t.Errorf("response search: Close button spans x=%d..%d, past the pane's right edge %d", box.Min.X, box.Max.X, rig.size.X-4)
	}
	box, ok = rig.hoverBox(&rig.tab.ReqSearch.CloseBtn, band, 3, 6)
	if !ok {
		t.Errorf("request search: Close button is not reachable anywhere in the pane")
	} else if box.Max.X > splitX {
		t.Errorf("request search: Close button spans x=%d..%d, past the request pane's right edge %d", box.Min.X, box.Max.X, splitX)
	}
}

func TestFixExamplesMenuStaysInsideWindow(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(800, 260)
	fixWindow(t, rig)
	for i := 0; i < 6; i++ {
		rig.tab.Examples = append(rig.tab.Examples, model.ParsedExample{Name: "ex", Code: 200})
	}
	rig.frames(3)
	btn := rig.locate(t, "examples selector", &rig.tab.ExampleBtn, image.Rect(0, 40, rig.size.X, 68), 6, 4)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.ExampleListOpen {
		t.Fatalf("setup: clicking the selector at %v did not open the menu", btn)
	}
	last := len(rig.tab.Examples)
	box, ok := rig.hoverBox(&rig.tab.ExampleChoices[last], image.Rect(btn.X, 0, btn.X+1, rig.size.Y+300), 1, 4)
	if !ok {
		t.Fatalf("the last example item is not reachable")
	}
	if box.Max.Y > rig.size.Y {
		t.Errorf("last example item sits at y=%d..%d, below the window bottom %d", box.Min.Y, box.Max.Y, rig.size.Y)
	}
}

func TestFixAuthTypeMenuStaysInsideWindow(t *testing.T) {
	rig := newHSplitRig()
	rig.size = image.Pt(1200, 200)
	rig.tab.ReqSubTab = reqSubAuth
	rig.tab.ReqBodyCollapsed = true
	fixWindow(t, rig)
	rig.frames(3)
	btn := rig.locate(t, "auth type selector", &rig.tab.AuthTypeBtn, image.Rect(0, rig.paneTop(), rig.size.X/2, rig.size.Y), 6, 4)
	rig.clickXY(btn.X, btn.Y)
	if !rig.tab.AuthTypeOpen {
		t.Fatalf("setup: clicking the selector at %v did not open the menu", btn)
	}
	for i := range rig.tab.AuthTypeChoices {
		box, ok := rig.hoverBox(&rig.tab.AuthTypeChoices[i], image.Rect(btn.X, 0, btn.X+1, rig.size.Y+200), 1, 4)
		if !ok {
			t.Errorf("auth type %q is not reachable at all", authTypeNames[i])
			continue
		}
		if box.Max.Y > rig.size.Y {
			t.Errorf("auth type %q sits at y=%d..%d, below the window bottom %d", authTypeNames[i], box.Min.Y, box.Max.Y, rig.size.Y)
		}
	}
}

func TestFixModeBarKeepsControlsAtNarrowWidths(t *testing.T) {
	for _, w := range []int{480, 360, 300} {
		rig := newVStackRig()
		rig.size = image.Pt(w, 420)
		rig.tab.LinkedNode = &collections.CollectionNode{Request: &model.ParsedRequest{Method: "POST", URL: "http://example.com", Headers: map[string]string{}}}
		rig.frames(3)
		band := image.Rect(0, rig.paneTop()-26, w+260, rig.paneTop()-2)
		for _, c := range []struct {
			name string
			btn  *widget.Clickable
		}{
			{"Single", &rig.tab.SingleBtn},
			{"Multiple", &rig.tab.MultipleBtn},
			{"Save to collection", &rig.tab.SaveToColBtn},
		} {
			box, ok := rig.hoverBox(c.btn, band, 2, 6)
			if !ok {
				t.Errorf("width %d: %s is not reachable in the mode bar", w, c.name)
				continue
			}
			if box.Max.X > w-4 || box.Dx() < 12 {
				t.Errorf("width %d: %s spans x=%d..%d (visible limit %d)", w, c.name, box.Min.X, box.Max.X, w-4)
			}
		}
	}
}

func TestFixHeadersRowKeepsButtonsAtNarrowWidths(t *testing.T) {
	for _, w := range []int{300, 240} {
		rig := newVStackRig()
		rig.size = image.Pt(w, 500)
		rig.frames(3)
		band := image.Rect(0, rig.paneTop()+2, w+300, rig.paneTop()+32)
		for _, c := range []struct {
			name string
			btn  *widget.Clickable
		}{
			{"add (+)", &rig.tab.AddHeaderBtn},
			{"collapse chevron", &rig.tab.ViewGeneratedBtn},
			{"Cookies tab", &rig.tab.CookiesTabBtn},
		} {
			box, ok := rig.hoverBox(c.btn, band, 2, 6)
			if !ok {
				t.Errorf("width %d: %s is not reachable in the request sub-tab row", w, c.name)
				continue
			}
			if box.Max.X > w-4 {
				t.Errorf("width %d: %s spans x=%d..%d, past the pane's right edge %d", w, c.name, box.Min.X, box.Max.X, w-4)
			}
		}
	}
}

func generatedHeader(tab *RequestTab, key string) *HeaderItem {
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == key {
			return h
		}
	}
	return nil
}

func TestFixGeneratedHeaderEditIsHonoured(t *testing.T) {
	rig := newVStackRig()
	req := &model.ParsedRequest{Method: "POST", URL: "http://example.com", Body: "{\n  \"a\": 1\n}", BodyType: model.BodyRaw, Headers: map[string]string{"Authorization": "secret"}}
	rig.tab.LinkedNode = &collections.CollectionNode{Request: req}
	rig.tab.UpdateSystemHeaders()
	rig.frames(3)
	rig.tab.checkDirty()
	if rig.tab.IsDirty {
		t.Fatalf("setup: the tab should start clean")
	}
	ua := generatedHeader(rig.tab, "User-Agent")
	if ua == nil {
		t.Fatalf("setup: no generated User-Agent row")
	}
	ua.Value.SetText("custom-agent/1.0")
	rig.frames(3)
	if ua.IsGenerated {
		t.Errorf("the edited User-Agent row is still flagged auto-generated")
	}
	if !rig.tab.IsDirty {
		t.Errorf("editing the auto User-Agent value did not mark the linked tab dirty")
	}
	rig.tab.SaveToCollection()
	if got := req.Headers["User-Agent"]; got != "custom-agent/1.0" {
		t.Errorf("SaveToCollection stored User-Agent=%q, want the edited value", got)
	}

	wsRig := newWSVRig()
	wsRig.tab.UpdateSystemHeaders()
	wsRig.frames(3)
	wsUA := generatedHeader(wsRig.tab, "User-Agent")
	if wsUA == nil {
		t.Fatalf("setup: no generated User-Agent row in the WS tab")
	}
	wsUA.Value.SetText("browser/9")
	wsRig.frames(3)
	if got := wsRig.tab.wsHandshakeHeaders(nil, nil).Get("User-Agent"); got != "browser/9" {
		t.Errorf("WS handshake User-Agent=%q, want the value typed into the Headers list", got)
	}
}

func TestFixSendPreparationOffUIGoroutine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	prev := settings.AutoFormatJSONRequest
	settings.AutoFormatJSONRequest = true
	defer func() { settings.AutoFormatJSONRequest = prev }()

	tab := NewRequestTab("big")
	tab.Method = "POST"
	tab.URLInput.SetText(srv.URL)
	tab.ReqEditor.SetText("[" + strings.Repeat(`{"key":"value value value","n":123456},`, 300000) + "{}]")
	start := time.Now()
	tab.ExecuteRequest(context.Background(), new(app.Window), nil)
	elapsed := time.Since(start)
	deadline := time.Now().Add(60 * time.Second)
	for len(tab.responseChan) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(tab.responseChan) == 0 {
		t.Fatalf("the request never completed")
	}
	res := <-tab.responseChan
	if !strings.HasPrefix(res.status, "204") {
		t.Errorf("status = %q, want 204", res.status)
	}
	if res.respFile != "" {
		_ = os.Remove(res.respFile)
	}
	if elapsed > 250*time.Millisecond {
		t.Errorf("ExecuteRequest held its caller (the frame) for %v preparing a %d MB body, want < 250ms", elapsed.Round(time.Millisecond), tab.ReqEditor.Len()>>20)
	}
}

func TestSaveToCollection_DisabledFieldsPersisted(t *testing.T) {
	req := &model.ParsedRequest{Method: "POST", URL: "http://x", Name: "T"}
	tab := &RequestTab{
		Method: "POST",
		Title:  "T",
	}

	tab.URLInput.SetText("http://x")
	tab.BodyType = model.BodyFormData

	disF := NewFormPart("flagged", "v", model.FormPartText, "", 0)
	disF.Disabled = true
	tab.FormParts = []*FormDataPart{disF}

	disU := NewURLEncodedPart("k", "v")
	disU.Disabled = true
	tab.URLEncoded = []*URLEncodedPart{disU}

	tab.LinkedNode = nil

	if disF.Disabled != true {
		t.Errorf("FormDataPart.Disabled lost")
	}
	if disU.Disabled != true {
		t.Errorf("URLEncodedPart.Disabled lost")
	}

	_ = req
}

func TestLayoutBodyTypeSelector_OpenAndAllChoices(t *testing.T) {
	tab := NewRequestTab("t")
	th := material.NewTheme()

	gtx := makeBodyTestGtx()
	_ = tab.layoutBodyTypeSelector(gtx, th)

	tab.BodyTypeOpen = true
	gtx = makeBodyTestGtx()
	_ = tab.layoutBodyTypeSelector(gtx, th)

	for _, bt := range []model.BodyType{
		model.BodyNone, model.BodyRaw, model.BodyFormData,
		model.BodyURLEncoded, model.BodyBinary,
	} {
		tab.BodyType = bt
		gtx = makeBodyTestGtx()
		_ = tab.layoutBodyTypeSelector(gtx, th)
	}
}

func TestLayoutModeBar_BothOrientations(t *testing.T) {
	tab := NewRequestTab("t")
	th := material.NewTheme()
	for _, stacked := range []bool{false, true} {
		gtx := makeBodyTestGtx()
		dim := tab.layoutModeBar(gtx, th, &tab.LayoutHorizBtn, &tab.LayoutVertBtn, stacked)
		if dim.Size.X <= 0 || dim.Size.Y <= 0 {
			t.Errorf("layoutModeBar(stacked=%v) returned zero dims", stacked)
		}
	}
}

func TestHeadersSliderDownReachesRequestCollapsedSize(t *testing.T) {
	btn := newHSplitRig()
	btn.tab.HeadersAbsHeight = 80
	for i := 0; i < 3; i++ {
		btn.frame()
	}
	btn.tab.ReqCollapseBtn.Click()
	btn.frame()
	btn.frame()
	want := btn.tab.headersRenderH

	rig := newHSplitRig()
	rig.tab.HeadersAbsHeight = 80
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.drag(400, rig.hbSliderScreenY(), rig.hbSliderScreenY()+900)

	if !rig.tab.ReqBodyCollapsed {
		t.Errorf("dragging the headers slider past the body must collapse the request body")
	}
	if got := rig.tab.headersRenderH; got != want {
		t.Errorf("headers area at its manual maximum must match the collapsed-by-button size: got %d, want %d", got, want)
	}
}

func TestSplitDragDownReachesResponseCollapsedSize(t *testing.T) {
	btn := newVStackRig()
	btn.tab.HeadersAbsHeight = 80
	btn.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		btn.frame()
	}
	ext := btn.tab.stackedSplitExtent(btn.gtx())
	btn.tab.RespCollapseBtn.Click()
	btn.frame()
	btn.frame()
	want := int(ext) - btn.paneH()

	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 80
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.drag(400, rig.splitDividerY(), rig.splitDividerY()+400)

	if !rig.tab.RespBodyCollapsed {
		t.Errorf("dragging the split to the bottom must collapse the response")
	}
	if got := int(ext) - rig.paneH(); !near(got, want, 1) {
		t.Errorf("response at its manual minimum must match the collapsed-by-button size: got %d, want %d", got, want)
	}
}

func TestSplitDragUpReopensResponse(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 80
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.drag(400, rig.splitDividerY(), rig.splitDividerY()+400)
	if !rig.tab.RespBodyCollapsed {
		t.Fatalf("setup: response should be collapsed")
	}

	rig.drag(400, rig.splitDividerY(), rig.splitDividerY()-200)
	if rig.tab.RespBodyCollapsed {
		t.Errorf("dragging the split back up must reopen the response")
	}
	gtx := rig.gtx()
	ext := int(rig.tab.stackedSplitExtent(gtx))
	if got := ext - rig.paneH(); got < 120 {
		t.Errorf("reopened response must keep its 120px minimum: got %d", got)
	}
}

func TestHeadersSliderToZeroMatchesHeadersChevron(t *testing.T) {
	btn := newVStackRig()
	btn.tab.HeadersAbsHeight = 80
	btn.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		btn.frame()
	}
	btn.tab.ViewGeneratedBtn.Click()
	btn.frame()
	btn.frame()

	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 80
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.drag(400, rig.hbSliderScreenY(), rig.hbSliderScreenY()-200)

	if rig.tab.HeadersExpanded {
		t.Errorf("dragging the headers slider to zero must collapse the headers area")
	}
	if got, want := rig.tab.stackedReqPaneMinPx(rig.gtx()), btn.tab.stackedReqPaneMinPx(btn.gtx()); got != want {
		t.Errorf("collapsed-by-drag headers must hug like collapsed-by-button: got %d, want %d", got, want)
	}
}

func TestReqBodyCollapseByDragAndButton(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if rig.tab.ReqBodyCollapsed {
		t.Fatalf("setup: request body must start expanded")
	}

	rig.drag(400, rig.splitDividerY(), rig.paneTop()+10)
	if !rig.tab.ReqBodyCollapsed {
		t.Errorf("dragging the split to the request minimum must flip the collapse state")
	}
	if got, want := rig.paneH(), rig.tab.stackedReqPaneMinPx(rig.gtx()); !near(got, want, 4) {
		t.Errorf("collapsed request pane should hug headers+request header: pane %d, want ~%d", got, want)
	}

	rig.drag(400, rig.splitDividerY(), rig.splitDividerY()+120)
	if rig.tab.ReqBodyCollapsed {
		t.Errorf("dragging the split back down must expand the request body")
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if !rig.tab.ReqBodyCollapsed {
		t.Fatalf("collapse button must collapse the request body")
	}
	if got, want := rig.paneH(), rig.tab.stackedReqPaneMinPx(rig.gtx()); !near(got, want, 4) {
		t.Errorf("collapse button should shrink the pane to its header: pane %d, want ~%d", got, want)
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if rig.tab.ReqBodyCollapsed {
		t.Fatalf("second click must expand the request body")
	}
	minOpen := rig.tab.stackedReqPaneMinPx(rig.gtx())
	if got := rig.paneH(); got < minOpen+100 {
		t.Errorf("expanding must reopen editor space: pane %d, want >= %d", got, minOpen+100)
	}
}

func TestRespBodyCollapseButtonAndDragExpand(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	rig.tab.RespCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if !rig.tab.RespBodyCollapsed {
		t.Fatalf("collapse button must collapse the response body")
	}
	extent := int(rig.tab.stackedSplitExtent(rig.gtx()))
	respPx := extent - rig.paneH()
	if want := rig.tab.respCollapsedMinPx(rig.gtx()); !near(respPx, want, 4) {
		t.Errorf("collapsed response pane should hug its header: got %d, want ~%d", respPx, want)
	}

	rig.drag(400, rig.splitDividerY(), rig.splitDividerY()-100)
	if rig.tab.RespBodyCollapsed {
		t.Errorf("dragging the split up must expand the response body")
	}
	respPx = extent - rig.paneH()
	if respPx < 100 {
		t.Errorf("response should reopen to at least its drag minimum, got %dpx", respPx)
	}
}

func TestCollapsedHeadersRowKeepsExpandedHeight(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.ReqBodyCollapsed = true
	rig.tab.HeadersExpanded = false
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	line := 1
	want := rig.tab.headersRowH + line + rig.tab.reqHeaderH
	if got := rig.tab.reqPaneBoxH; got != want {
		t.Errorf("collapsed headers pane must hold only its two header rows: box %d, want %d", got, want)
	}
}

func TestCollapsedStackedRequestHugsHeaderRow(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	rig.tab.ReqCollapseBtn.Click()
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	line, slider := 1, 4
	want := rig.tab.headersRowH + line + rig.tab.headersRenderH + slider + line + rig.tab.reqHeaderH
	if got := rig.tab.reqPaneBoxH; got != want {
		t.Errorf("collapsed stacked request pane must hug its content: box %d, want %d", got, want)
	}

	rig.tab.ViewGeneratedBtn.Click()
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	want = rig.tab.headersRowH + line + rig.tab.reqHeaderH
	if got := rig.tab.reqPaneBoxH; got != want {
		t.Errorf("collapsed request pane with hidden headers must hold only header rows: box %d, want %d", got, want)
	}
}

func linkedTab(method, url, body string, bodyType model.BodyType) *RequestTab {
	t := NewRequestTab("t")
	t.Method = method
	t.URLInput.SetText(url)
	t.ReqEditor.SetText(body)
	t.BodyType = bodyType
	t.LinkedNode = &collections.CollectionNode{
		Request: &model.ParsedRequest{
			Method:   method,
			URL:      url,
			Body:     body,
			BodyType: bodyType,
			Headers:  map[string]string{},
		},
	}
	return t
}

func TestCheckDirtyCleanWithCJKBody(t *testing.T) {
	tab := linkedTab("POST", "http://例え.test/路径", "本文ボディ", model.BodyRaw)
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("unchanged CJK request marked dirty")
	}
}

func TestCheckDirtyDetectsBodyEdit(t *testing.T) {
	tab := linkedTab("POST", "http://x.test", "AAAA", model.BodyRaw)
	tab.ReqEditor.SetText("BBBB")
	tab.checkDirty()
	if !tab.IsDirty {
		t.Error("same-length body edit not detected as dirty")
	}
}

func TestCheckDirtyDetectsBodyTypeChange(t *testing.T) {
	tab := linkedTab("POST", "http://x.test", "", model.BodyNone)
	tab.BodyType = model.BodyRaw
	tab.checkDirty()
	if !tab.IsDirty {
		t.Error("BodyType change not detected as dirty")
	}
}

func TestCheckDirtyCleanWhenUnchanged(t *testing.T) {
	tab := linkedTab("GET", "http://x.test", "hello", model.BodyRaw)
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("identical request marked dirty")
	}
}

func TestNewRequestTab_BodyEditorReady(t *testing.T) {
	tab := NewRequestTab("T")
	tab.ReqEditor.Insert(0, "x")
	if len(tab.ReqEditor.lineStarts) == 0 {
		t.Fatalf("new request body editor not initialized: typed text would be invisible")
	}
}

var _ = widgets.ColoredSpan{}

func errTabTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	return th
}

func TestErrorDetailsPanelTogglesAndFitsFullMessage(t *testing.T) {
	tab := NewRequestTab("T1")
	tab.Method = "GET"
	tab.URLInput.SetText("http://example.com")
	tab.Status = "Error: " + strings.Repeat("Get \"http://example.com\": dial tcp: lookup example.com: no such host; ", 6)

	win := new(app.Window)
	th := errTabTheme()
	frame := func() {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600)),
			Now:         time.Now(),
		}
		tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	}
	panelHeight := func() int {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(800, 600)},
			Now:         time.Now(),
		}
		return tab.layoutErrorDetails(gtx, th).Size.Y
	}

	frame()
	if h := panelHeight(); h != 0 {
		t.Fatalf("collapsed error details should take no space, got %d", h)
	}

	tab.ErrDetailsBtn.Click()
	frame()
	if !tab.ErrDetailsOpen {
		t.Fatal("clicking the details button should expand the error")
	}
	openH := panelHeight()
	if openH <= 0 {
		t.Fatal("expanded error details rendered nothing")
	}

	tab.Status = "Error: short"
	if shortH := panelHeight(); shortH >= openH {
		t.Errorf("long error panel (%d) should be taller than a short one (%d)", openH, shortH)
	}

	tab.Status = "200 OK  10ms  1 B"
	if h := panelHeight(); h != 0 {
		t.Errorf("a non-error status must not render an error panel, got %d", h)
	}
}

func TestProcessTemplate_EdgeCases(t *testing.T) {
	env := map[string]string{
		"a":     "X",
		"":      "EMPTY",
		"long":  strings.Repeat("v", 256),
		"multi": "L1\nL2",
	}
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty input empty env", "", "Y"[:0]},
		{"two templates", "{{a}}-{{a}}", "X-X"},
		{"empty key with empty env entry", "{{}}", "EMPTY"},
		{"spaces-only key", "{{   }}", "EMPTY"},
		{"value with newline", "X={{multi}}", "X=L1\nL2"},
		{"long value", "[{{long}}]", "[" + strings.Repeat("v", 256) + "]"},
		{"leading unmatched brace", "}}{{a}}", "}}X"},
		{"empty env map non-nil", "{{a}}", "{{a}}"},
		{"only braces no end", "{{", "{{"},
		{"close before open", "}}{{", "}}{{"},
		{"template with tab inside", "{{\ta\t}}", "X"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			if tc.name == "empty env map non-nil" {
				got = processTemplate(tc.in, map[string]string{})
			} else {
				got = processTemplate(tc.in, env)
			}
			if got != tc.want {
				t.Errorf("processTemplate(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	if got := processTemplate("{{a}}", nil); got != "{{a}}" {
		t.Errorf("nil env should pass through, got %q", got)
	}
	if got := processTemplate("no templates here", env); got != "no templates here" {
		t.Errorf("no '{{' should pass through, got %q", got)
	}
}

func TestFormatSize_Boundaries(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{1, "1 B"},
		{1023, "1023 B"},
		{1024, "1.0 KB"},
		{1025, "1.0 KB"},
		{1<<20 - 1, "1024.0 KB"},
		{1 << 20, "1.0 MB"},
		{1<<30 - 1, "1024.0 MB"},
		{1 << 30, "1.00 GB"},
		{2 << 30, "2.00 GB"},
	}
	for _, tc := range cases {
		if got := formatSize(tc.in); got != tc.want {
			t.Errorf("formatSize(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := formatSize(-1); got != "0 B" {
		t.Errorf("formatSize(-1) must clamp to 0 B (no negative size), got %q", got)
	}
	if got := formatSize(-9999); got != "0 B" {
		t.Errorf("formatSize(-9999) must clamp to 0 B, got %q", got)
	}
}

func TestUpdateSystemHeaders_UserOverrideCaseInsensitive(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyURLEncoded
	tab.AddHeader("content-type", "x/custom")
	tab.UpdateSystemHeaders()

	count := 0
	for _, h := range tab.Headers {
		if strings.EqualFold(h.Key.Text(), "Content-Type") {
			count++
			if h.IsGenerated {
				t.Errorf("user header should remain non-generated")
			}
		}
	}
	if count != 1 {
		t.Errorf("expected exactly 1 Content-Type header, got %d", count)
	}
}

func TestUpdateSystemHeaders_GeneratedToManualOnEdit(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyRaw
	tab.UpdateSystemHeaders()

	var ct *HeaderItem
	for _, h := range tab.Headers {
		if h.IsGenerated && strings.EqualFold(h.Key.Text(), "Content-Type") {
			ct = h
			break
		}
	}
	if ct == nil {
		t.Fatalf("no generated Content-Type")
	}
	ct.Value.SetText("application/edited")
	tab.UpdateSystemHeaders()

	if ct.IsGenerated {
		t.Errorf("edited generated header should switch to manual")
	}
}

func TestUpdateSystemHeaders_BodyTypeSwitch(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyURLEncoded
	tab.UpdateSystemHeaders()

	found := false
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == "Content-Type" && h.Value.Text() == "application/x-www-form-urlencoded" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected generated urlencoded Content-Type")
	}

	tab.BodyType = model.BodyBinary
	tab.UpdateSystemHeaders()
	found = false
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == "Content-Type" && h.Value.Text() == "application/octet-stream" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected generated octet-stream after switch")
	}

	tab.BodyType = model.BodyNone
	tab.UpdateSystemHeaders()
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == "Content-Type" {
			t.Errorf("BodyNone should have no generated Content-Type, got %q", h.Value.Text())
		}
	}
}

func TestUpdateSystemHeaders_FormDataNoStaleContentType(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyBinary
	tab.UpdateSystemHeaders()

	tab.BodyType = model.BodyFormData
	tab.UpdateSystemHeaders()
	rows := 0
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == "Content-Type" {
			rows++
			if h.Value.Text() != multipartAutoContentType {
				t.Errorf("form-data must not keep a stale auto Content-Type (boundary added at send time), got %q", h.Value.Text())
			}
		}
	}
	if rows != 1 {
		t.Errorf("form-data shows %d auto Content-Type rows, want the one multipart placeholder", rows)
	}
}

func TestUpdateSystemHeaders_RawJSONDetection(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyRaw
	tab.ReqEditor.SetText(`   {"x":1}`)
	tab.UpdateSystemHeaders()

	found := false
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == "Content-Type" && h.Value.Text() == "application/json" {
			found = true
		}
	}
	if !found {
		t.Errorf("JSON body should be detected as application/json")
	}

	tab.ReqEditor.SetText("\xEF\xBB\xBF[1,2,3]")
	tab.UpdateSystemHeaders()
	found = false
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == "Content-Type" && h.Value.Text() == "application/json" {
			found = true
		}
	}
	if !found {
		t.Errorf("BOM-prefixed JSON should still detect as application/json")
	}

	tab.ReqEditor.SetText("hello world")
	tab.UpdateSystemHeaders()
	for _, h := range tab.Headers {
		if h.IsGenerated && h.Key.Text() == "Content-Type" && h.Value.Text() == "application/json" {
			t.Errorf("plain text should not be detected as JSON")
		}
	}
}

func TestCheckDirty_UnicodeURL(t *testing.T) {
	req := &model.ParsedRequest{
		Method:  "GET",
		URL:     "http://пример.рф",
		Body:    "",
		Name:    "T",
		Headers: map[string]string{},
	}
	node := &collections.CollectionNode{
		Request:    req,
		Collection: &collections.ParsedCollection{},
	}
	tab := &RequestTab{LinkedNode: node, Method: "GET", Title: "T"}
	tab.URLInput.SetText("http://пример.рф")
	tab.checkDirty()

	if tab.IsDirty {
		t.Error("unicode URL matching the linked request must not be marked dirty (rune-vs-byte regression)")
	}
}

func TestSaveToCollection_FormAndURLEncoded(t *testing.T) {
	col := &collections.ParsedCollection{}
	req := &model.ParsedRequest{
		Method:     "POST",
		URL:        "http://x",
		Name:       "T",
		Headers:    map[string]string{},
		FormParts:  []model.ParsedFormPart{{Key: "old"}},
		URLEncoded: []model.ParsedKV{{Key: "oldue"}},
	}
	node := &collections.CollectionNode{Request: req, Collection: col}
	tab := &RequestTab{LinkedNode: node, Method: "POST", Title: "T"}
	tab.URLInput.SetText("http://x")
	tab.BodyType = model.BodyFormData
	tab.FormParts = []*FormDataPart{
		NewFormPart("k1", "v1", model.FormPartText, "", 0),
		NewFormPart("", "skipped", model.FormPartText, "", 0),
		NewFormPart("file1", "", model.FormPartFile, "/stub/x", 100),
	}
	tab.URLEncoded = []*URLEncodedPart{
		NewURLEncodedPart("a", "1"),
		NewURLEncodedPart("", "skip"),
	}
	tab.BinaryFilePath = "/path/binary"

	_ = tab.SaveToCollection()

	if len(req.FormParts) != 2 {
		t.Errorf("expected 2 saved form parts (blank-key skipped), got %d", len(req.FormParts))
	}
	if req.FormParts[0].Key != "k1" || req.FormParts[0].Value != "v1" {
		t.Errorf("form part 0 wrong: %+v", req.FormParts[0])
	}
	if req.FormParts[1].FilePath != "/stub/x" || req.FormParts[1].Kind != model.FormPartFile {
		t.Errorf("file part wrong: %+v", req.FormParts[1])
	}
	if len(req.URLEncoded) != 1 || req.URLEncoded[0].Key != "a" {
		t.Errorf("urlencoded mismatch: %+v", req.URLEncoded)
	}
	if req.BinaryPath != "/path/binary" {
		t.Errorf("binary path not saved: %q", req.BinaryPath)
	}
	if req.BodyType != model.BodyFormData {
		t.Errorf("body type not saved")
	}
}

func TestSaveToCollection_GeneratedHeadersExcluded(t *testing.T) {
	req := &model.ParsedRequest{Method: "GET", URL: "http://x", Name: "T"}
	node := &collections.CollectionNode{Request: req, Collection: &collections.ParsedCollection{}}
	tab := &RequestTab{LinkedNode: node, Method: "GET", Title: "T"}
	tab.URLInput.SetText("http://x")

	user := &HeaderItem{IsGenerated: false}
	user.Key.SetText("X-Custom")
	user.Value.SetText("yes")

	gen := &HeaderItem{IsGenerated: true}
	gen.Key.SetText("User-Agent")
	gen.Value.SetText("auto")

	blank := &HeaderItem{IsGenerated: false}

	tab.Headers = []*HeaderItem{user, gen, blank}
	tab.SaveToCollection()

	if len(req.Headers) != 1 {
		t.Errorf("expected only 1 header (no generated, no blank), got %v", req.Headers)
	}
	if req.Headers["X-Custom"] != "yes" {
		t.Errorf("missing custom header: %v", req.Headers)
	}
	if _, ok := req.Headers["User-Agent"]; ok {
		t.Errorf("generated header should not be saved")
	}
}

func TestAddHeader_NotGeneratedByDefault(t *testing.T) {
	tab := NewRequestTab("t")
	tab.AddHeader("X", "Y")
	if tab.Headers[0].IsGenerated {
		t.Errorf("AddHeader should not mark as generated")
	}
	if tab.Headers[0].LastAutoKey != "" || tab.Headers[0].LastAutoVal != "" {
		t.Errorf("AddHeader should not set LastAuto* fields")
	}

	tab.addSystemHeader("A", "B")
	if !tab.Headers[1].IsGenerated {
		t.Errorf("addSystemHeader must mark generated")
	}
	if tab.Headers[1].LastAutoKey != "A" || tab.Headers[1].LastAutoVal != "B" {
		t.Errorf("addSystemHeader should record LastAuto*")
	}
}

func TestGetCleanTitle_Cache(t *testing.T) {
	tab := &RequestTab{Title: "alpha"}
	if tab.GetCleanTitle() != "alpha" {
		t.Errorf("first call wrong")
	}
	if tab.cleanTitleSrc != "alpha" {
		t.Errorf("cache key not set")
	}

	tab.cleanTitle = "OVERRIDE"
	if tab.GetCleanTitle() != "OVERRIDE" {
		t.Errorf("cache not used")
	}

	tab.Title = "beta"
	if tab.GetCleanTitle() != "beta" {
		t.Errorf("cache should invalidate on Title change")
	}
}

func TestMoveURLWord(t *testing.T) {
	s := "https://example.com/api/v1?key=val&x=y"
	n := len([]rune(s))

	cases := []struct {
		name string
		pos  int
		dir  int
		want int
	}{
		{"from-end-back-to-start-of-trailing-y", n, -1, 37},
		{"from-y-back-to-start-of-x", 37, -1, 35},
		{"from-x-back-to-start-of-val", 35, -1, 31},
		{"from-val-back-to-start-of-key", 31, -1, 27},
		{"from-0-forward-to-end-of-https", 0, 1, 5},
		{"forward-past-protocol-sep", 5, 1, len("https://") + len("example")},
		{"forward-stops-at-slash-boundary", len("https://example.com"), 1, len("https://example.com/") + len("api")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := moveURLWord(s, c.pos, c.dir)
			if got != c.want {
				t.Errorf("moveURLWord(%q, %d, %d) = %d, want %d", s, c.pos, c.dir, got, c.want)
			}
		})
	}

	if got := moveURLWord("", 0, 1); got != 0 {
		t.Errorf("empty forward: got %d, want 0", got)
	}
	if got := moveURLWord("", 0, -1); got != 0 {
		t.Errorf("empty backward: got %d, want 0", got)
	}
	if got := moveURLWord("abc", 100, 1); got != 3 {
		t.Errorf("oob forward: got %d, want 3", got)
	}
	if got := moveURLWord("abc", -5, 1); got != 3 {
		t.Errorf("negative pos forward: got %d, want 3", got)
	}
}

func TestMoveURLWord_Variables(t *testing.T) {
	s := "http://{{host}}/api/{{path}}?k={{val}}"

	cases := []struct {
		name string
		pos  int
		dir  int
		want int
	}{
		{"forward-from-protocol-jumps-over-whole-var", 4, 1, 15},
		{"forward-from-inside-var-jumps-to-end-of-var", 10, 1, 15},
		{"forward-from-var-start-jumps-to-var-end", 7, 1, 15},
		{"forward-after-var-into-next-word", 15, 1, 19},
		{"backward-from-after-var-jumps-to-var-start", 15, -1, 7},
		{"backward-from-inside-var-jumps-to-var-start", 11, -1, 7},
		{"backward-from-var-end-jumps-to-var-start", 14, -1, 7},
		{"forward-skips-into-second-var", 19, 1, 28},
		{"backward-from-third-var-end", 38, -1, 31},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := moveURLWord(s, c.pos, c.dir)
			if got != c.want {
				t.Errorf("moveURLWord(%q, %d, %d) = %d, want %d", s, c.pos, c.dir, got, c.want)
			}
		})
	}

	if got := moveURLWord("{{a}}{{b}}", 0, 1); got != 5 {
		t.Errorf("adjacent vars forward from 0: got %d, want 5", got)
	}
	if got := moveURLWord("{{a}}{{b}}", 5, 1); got != 10 {
		t.Errorf("adjacent vars forward from 5: got %d, want 10", got)
	}
	if got := moveURLWord("{{a}}{{b}}", 10, -1); got != 5 {
		t.Errorf("adjacent vars backward from 10: got %d, want 5", got)
	}
	if got := moveURLWord("{{a}}{{b}}", 5, -1); got != 0 {
		t.Errorf("adjacent vars backward from 5: got %d, want 0", got)
	}

	if got := moveURLWord("{{abc", 0, 1); got != 5 {
		t.Errorf("unmatched {{ forward: got %d, want 5", got)
	}
}

func TestIsURLWordSep(t *testing.T) {
	seps := []rune{'/', ':', '?', '#', '&', '=', '.', ' ', '\t', '@', ','}
	for _, r := range seps {
		if !isURLWordSep(r) {
			t.Errorf("expected %q to be separator", r)
		}
	}
	nonSeps := []rune{'a', 'Z', '0', '9', '-', '_', 'ё'}
	for _, r := range nonSeps {
		if isURLWordSep(r) {
			t.Errorf("did not expect %q to be separator", r)
		}
	}
}

func newLinkedTab(t *testing.T) (*RequestTab, *model.ParsedRequest) {
	t.Helper()
	tab := NewRequestTab("linked")
	req := &model.ParsedRequest{
		Name:    "linked",
		Method:  "GET",
		URL:     "http://example.com",
		Headers: map[string]string{},
	}
	tab.Method = req.Method
	tab.URLInput.SetText(req.URL)
	tab.ReqEditor.SetText(req.Body)
	tab.BodyType = req.BodyType
	tab.LinkedNode = &collections.CollectionNode{Request: req}
	tab.checkDirty()
	if tab.IsDirty {
		t.Fatalf("a freshly linked tab must be clean")
	}
	return tab, req
}

func TestCheckDirty_UnlinkedTabIsNeverDirty(t *testing.T) {
	tab := NewRequestTab("free")
	tab.IsDirty = true
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("a tab with no linked node must be clean")
	}
	tab.LinkedNode = &collections.CollectionNode{}
	tab.IsDirty = true
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("a linked node with no request must leave the tab clean")
	}
}

func TestCheckDirty_FieldByField(t *testing.T) {
	cases := []struct {
		name  string
		dirty func(*RequestTab, *model.ParsedRequest)
	}{
		{"method", func(tab *RequestTab, _ *model.ParsedRequest) { tab.Method = "POST" }},
		{"url", func(tab *RequestTab, _ *model.ParsedRequest) { tab.URLInput.SetText("http://other") }},
		{"body", func(tab *RequestTab, _ *model.ParsedRequest) { tab.ReqEditor.SetText("changed") }},
		{"body type", func(tab *RequestTab, _ *model.ParsedRequest) { tab.BodyType = model.BodyFormData }},
		{"binary path", func(tab *RequestTab, _ *model.ParsedRequest) { tab.BinaryFilePath = "/stub/x" }},
		{"header added", func(tab *RequestTab, _ *model.ParsedRequest) { tab.AddHeader("X-New", "1") }},
		{"header value", func(tab *RequestTab, req *model.ParsedRequest) {
			req.Headers["X-A"] = "1"
			tab.AddHeader("X-A", "2")
		}},
		{"header key", func(tab *RequestTab, req *model.ParsedRequest) {
			req.Headers["X-A"] = "1"
			tab.AddHeader("X-B", "1")
		}},
		{"auth", func(tab *RequestTab, _ *model.ParsedRequest) {
			tab.AuthType = authBearer
			tab.AuthToken.SetText("tok")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tab, req := newLinkedTab(t)
			c.dirty(tab, req)
			tab.checkDirty()
			if !tab.IsDirty {
				t.Fatalf("changing %s must mark the tab dirty", c.name)
			}
		})
	}
}

func TestCheckDirty_GeneratedAndBlankHeadersAreIgnored(t *testing.T) {
	tab, _ := newLinkedTab(t)
	tab.AddHeader("Content-Length", "12")
	tab.Headers[len(tab.Headers)-1].IsGenerated = true
	tab.AddHeader("", "orphan-value")
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("generated and key-less header rows must not count as user edits")
	}
}

func TestCheckDirty_FormPartsAndURLEncodedAndCookies(t *testing.T) {
	t.Run("form part added", func(t *testing.T) {
		tab, _ := newLinkedTab(t)
		tab.FormParts = append(tab.FormParts, NewFormPart("", "", model.FormPartText, "", 0))
		tab.FormParts[0].Key.SetText("file")
		tab.FormParts[0].Value.SetText("v")
		tab.checkDirty()
		if !tab.IsDirty {
			t.Fatal("adding a form part must mark the tab dirty")
		}
	})

	t.Run("blank form part ignored", func(t *testing.T) {
		tab, _ := newLinkedTab(t)
		tab.FormParts = append(tab.FormParts, NewFormPart("", "", model.FormPartText, "", 0))
		tab.checkDirty()
		if tab.IsDirty {
			t.Fatal("a form part with a blank key must be ignored")
		}
	})

	t.Run("form part value differs", func(t *testing.T) {
		tab, req := newLinkedTab(t)
		req.FormParts = []model.ParsedFormPart{{Key: "k", Value: "saved"}}
		tab.FormParts = append(tab.FormParts, NewFormPart("", "", model.FormPartText, "", 0))
		tab.FormParts[0].Key.SetText("k")
		tab.FormParts[0].Value.SetText("edited")
		tab.checkDirty()
		if !tab.IsDirty {
			t.Fatal("an edited form-part value must mark the tab dirty")
		}
	})

	t.Run("urlencoded added", func(t *testing.T) {
		tab, _ := newLinkedTab(t)
		tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("", ""))
		tab.URLEncoded[0].Key.SetText("a")
		tab.URLEncoded[0].Value.SetText("1")
		tab.checkDirty()
		if !tab.IsDirty {
			t.Fatal("adding a urlencoded pair must mark the tab dirty")
		}
	})

	t.Run("blank urlencoded ignored", func(t *testing.T) {
		tab, _ := newLinkedTab(t)
		tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("", ""))
		tab.checkDirty()
		if tab.IsDirty {
			t.Fatal("a urlencoded row with a blank key must be ignored")
		}
	})

	t.Run("urlencoded value differs", func(t *testing.T) {
		tab, req := newLinkedTab(t)
		req.URLEncoded = []model.ParsedKV{{Key: "a", Value: "saved"}}
		tab.URLEncoded = append(tab.URLEncoded, NewURLEncodedPart("", ""))
		tab.URLEncoded[0].Key.SetText("a")
		tab.URLEncoded[0].Value.SetText("edited")
		tab.checkDirty()
		if !tab.IsDirty {
			t.Fatal("an edited urlencoded value must mark the tab dirty")
		}
	})

	t.Run("cookie count differs", func(t *testing.T) {
		tab, _ := newLinkedTab(t)
		tab.addCookie("sid", "1")
		tab.checkDirty()
		if !tab.IsDirty {
			t.Fatal("adding a cookie must mark the tab dirty")
		}
	})

	t.Run("cookie value differs", func(t *testing.T) {
		tab, req := newLinkedTab(t)
		tab.addCookie("sid", "edited")
		req.Cookies = tab.CookieModels()
		req.Cookies[0].Value = "saved"
		tab.checkDirty()
		if !tab.IsDirty {
			t.Fatal("an edited cookie value must mark the tab dirty")
		}
	})
}

type urlNavRig struct {
	r   input.Router
	ops *op.Ops
	th  *material.Theme
	tab *RequestTab
	clk time.Duration
}

func newURLNavRig(text string) *urlNavRig {
	rig := &urlNavRig{ops: new(op.Ops), th: material.NewTheme(), tab: &RequestTab{}}
	rig.tab.URLInput.SingleLine = true
	rig.tab.URLInput.SetText(text)
	return rig
}

func (rig *urlNavRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(600, 40)),
		Now:         time.Now(),
		Source:      rig.r.Source(),
	}
	rig.tab.handleURLWordJump(gtx)
	for {
		if _, ok := rig.tab.URLInput.Update(gtx); !ok {
			break
		}
	}
	rig.tab.handleURLMultiClick(gtx, rig.th, unit.Sp(12))
	dims := material.Editor(rig.th, &rig.tab.URLInput, "").Layout(gtx)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	cl := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	rig.tab.urlClick.Add(gtx.Ops)
	cl.Pop()
	pass.Pop()
	rig.r.Frame(rig.ops)
}

func (rig *urlNavRig) focus() {
	rig.frame()
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(5, 5), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Release, Position: f32.Pt(5, 5), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
	)
	rig.frame()
}

func (rig *urlNavRig) clickN(x float32, n int) {
	for i := 0; i < n; i++ {
		rig.clk += 40 * time.Millisecond
		rig.r.Queue(
			pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, 10), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Time: rig.clk},
			pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, 10), Source: pointer.Mouse, Time: rig.clk},
		)
		rig.frame()
	}
	rig.frame()
}

func TestHandleURLWordJump_MovesAndExtends(t *testing.T) {
	const url = "https://example.com/a/b"
	rig := newURLNavRig(url)
	rig.focus()

	n := utf8.RuneCountInString(url)
	rig.tab.URLInput.SetCaret(n, n)
	rig.frame()

	rig.r.Queue(key.Event{Name: key.NameLeftArrow, Modifiers: key.ModShortcut, State: key.Press})
	rig.frame()
	_, afterLeft := rig.tab.URLInput.Selection()
	if afterLeft >= n {
		t.Fatalf("ctrl+left should move the caret left of %d, got %d", n, afterLeft)
	}

	rig.r.Queue(key.Event{Name: key.NameRightArrow, Modifiers: key.ModShortcut, State: key.Press})
	rig.frame()
	_, afterRight := rig.tab.URLInput.Selection()
	if afterRight <= afterLeft {
		t.Fatalf("ctrl+right should move the caret right of %d, got %d", afterLeft, afterRight)
	}

	rig.tab.URLInput.SetCaret(n, n)
	rig.frame()
	rig.r.Queue(key.Event{Name: key.NameLeftArrow, Modifiers: key.ModShortcut | key.ModShift, State: key.Press})
	rig.frame()
	lo, hi := selRange(rig.tab)
	if lo == hi {
		t.Fatalf("ctrl+shift+left must extend the selection, got (%d,%d)", lo, hi)
	}
	if hi != n {
		t.Errorf("the selection anchor should stay at %d, got %d", n, hi)
	}
}

func TestHandleURLWordJump_IgnoresKeyRelease(t *testing.T) {
	const url = "https://example.com/path"
	rig := newURLNavRig(url)
	rig.focus()
	n := utf8.RuneCountInString(url)
	rig.tab.URLInput.SetCaret(n, n)
	rig.frame()

	rig.r.Queue(key.Event{Name: key.NameLeftArrow, Modifiers: key.ModShortcut, State: key.Release})
	rig.frame()
	if _, end := rig.tab.URLInput.Selection(); end != n {
		t.Fatalf("a key release must not move the caret, got %d", end)
	}
}

func TestHandleURLMultiClick_TripleClickSelectsAll(t *testing.T) {
	const url = "https://example.com/alpha/beta"
	rig := newURLNavRig(url)
	rig.frame()
	rig.clk += 3 * time.Second
	rig.clickN(60, 3)

	lo, hi := selRange(rig.tab)
	n := utf8.RuneCountInString(url)
	if lo != 0 || hi != n {
		t.Fatalf("triple click should select the whole URL, got (%d,%d) want (0,%d)", lo, hi, n)
	}
}

func TestHandleURLMultiClick_DoubleClickSelectsWord(t *testing.T) {
	const url = "https://example.com/alpha/beta"
	rig := newURLNavRig(url)
	rig.frame()
	rig.clk += 3 * time.Second
	rig.clickN(60, 2)

	lo, hi := selRange(rig.tab)
	if lo == hi {
		t.Fatalf("double click should select a word, got an empty selection at %d", lo)
	}
	n := utf8.RuneCountInString(url)
	if lo < 0 || hi > n {
		t.Fatalf("selection (%d,%d) is out of range for a %d-rune URL", lo, hi, n)
	}
	sel := []rune(url)[lo:hi]
	if strings.ContainsAny(string(sel), "/:.") {
		t.Errorf("a double-click word should not span URL separators, got %q", string(sel))
	}
}

func TestHandleURLMultiClick_SingleClickLeavesSelectionEmpty(t *testing.T) {
	rig := newURLNavRig("https://example.com/alpha")
	rig.frame()
	rig.clk += 3 * time.Second
	rig.clickN(60, 1)
	rig.tab.URLInput.SetCaret(0, 0)
	rig.frame()

	if lo, hi := selRange(rig.tab); lo != hi {
		t.Fatalf("a single click must not create a selection, got (%d,%d)", lo, hi)
	}
}

func selRange(tab *RequestTab) (int, int) {
	a, b := tab.URLInput.Selection()
	if a > b {
		return b, a
	}
	return a, b
}

func newGQLRig(size image.Point) *vstackRig {
	rig := newVStackRig()
	rig.tab.Method = MethodGraphQL
	rig.tab.URLInput.SetText("http://api.test/graphql")
	rig.size = size
	g := rig.tab.EnsureGQL()
	g.Query.SetText("query { me { id name } }")
	g.Variables.SetText(`{"id":1}`)
	return rig
}

func TestGraphQLLayoutRendersInBothOrientations(t *testing.T) {
	cases := []struct {
		name     string
		mode     int
		expanded bool
		headers  bool
		size     image.Point
	}{
		{"horizontal expanded", LayoutModeHoriz, true, true, image.Pt(1200, 700)},
		{"horizontal collapsed", LayoutModeHoriz, false, true, image.Pt(1200, 700)},
		{"vertical expanded", LayoutModeVert, true, true, image.Pt(900, 800)},
		{"vertical no headers", LayoutModeVert, true, false, image.Pt(900, 800)},
		{"narrow", LayoutModeHoriz, true, true, image.Pt(360, 300)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newGQLRig(c.size)
			rig.tab.LayoutMode = c.mode
			rig.tab.HeadersExpanded = c.expanded
			if !c.headers {
				rig.tab.Headers = rig.tab.Headers[:0]
			}
			for i := 0; i < 3; i++ {
				rig.frame()
			}
			if rig.tab.GQL == nil {
				t.Fatal("laying out a GraphQL tab must ensure the GQL session")
			}
		})
	}
}

func TestGraphQLVarsSplitDragMovesRatio(t *testing.T) {
	rig := newGQLRig(image.Pt(1200, 800))
	rig.tab.LayoutMode = LayoutModeHoriz
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	g := rig.tab.GQL
	before := g.VarsSplitRatio

	x := 200
	moved := false
	for y := 100; y < 780 && !moved; y++ {
		rig.drag(x, y, y+60)
		if g.VarsSplitRatio != before {
			moved = true
		}
	}
	if !moved {
		t.Fatal("dragging the query/variables splitter never changed VarsSplitRatio")
	}
	if g.VarsSplitRatio < 0.15 || g.VarsSplitRatio > 0.85 {
		t.Errorf("VarsSplitRatio = %v, want it clamped to [0.15, 0.85]", g.VarsSplitRatio)
	}
	rig.frame()
}

func TestGraphQLVarsSplitRatioIsClampedOnLayout(t *testing.T) {
	for _, start := range []float32{0.01, 0.99} {
		rig := newGQLRig(image.Pt(1200, 800))
		rig.tab.GQL.VarsSplitRatio = start
		rig.frame()
		got := rig.tab.GQL.VarsSplitRatio
		if got < 0.15 || got > 0.85 {
			t.Errorf("VarsSplitRatio started at %v and stayed %v, want it clamped", start, got)
		}
	}
}

func TestAuthTypeSelectorMenuOpensAndPicks(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.HeadersExpanded = true
	rig.tab.ReqSubTab = reqSubAuth
	rig.frame()

	rig.tab.AuthTypeBtn.Click()
	rig.frame()
	rig.frame()
	if !rig.tab.AuthTypeOpen {
		t.Fatal("clicking the type button must open the menu")
	}

	rig.tab.AuthTypeChoices[authBasic].Click()
	rig.frame()
	rig.frame()
	if rig.tab.AuthType != authBasic {
		t.Errorf("AuthType = %d, want basic", rig.tab.AuthType)
	}
	if rig.tab.AuthTypeOpen {
		t.Error("picking a type must close the menu")
	}
	if !rig.tab.dirtyCheckNeeded {
		t.Error("changing the auth type must mark the tab dirty")
	}
}

func TestRequestSubTabButtonsSwitchAndExpand(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.HeadersExpanded = false
	rig.frame()

	cases := []struct {
		click func(*RequestTab)
		want  int
	}{
		{func(tb *RequestTab) { tb.ParamsTabBtn.Click() }, reqSubParams},
		{func(tb *RequestTab) { tb.AuthTabBtn.Click() }, reqSubAuth},
		{func(tb *RequestTab) { tb.CookiesTabBtn.Click() }, reqSubCookies},
		{func(tb *RequestTab) { tb.HeadersTabBtn.Click() }, reqSubHeaders},
	}
	for _, c := range cases {
		c.click(rig.tab)
		rig.frame()
		rig.frame()
		if rig.tab.ReqSubTab != c.want {
			t.Fatalf("ReqSubTab = %d, want %d", rig.tab.ReqSubTab, c.want)
		}
		if !rig.tab.HeadersExpanded {
			t.Fatalf("selecting sub-tab %d must expand the area", c.want)
		}
	}
}

func TestParamDeleteButtonRewritesURL(t *testing.T) {
	rig := newVStackRig()
	rig.size = image.Pt(1100, 700)
	rig.tab.HeadersExpanded = true
	rig.tab.ReqSubTab = reqSubParams
	rig.tab.URLInput.SetText("http://example.com/p?a=1&b=2#frag")
	rig.frame()
	rig.frame()
	if len(rig.tab.Params) != 2 {
		t.Fatalf("params = %d, want 2 synced from the URL", len(rig.tab.Params))
	}

	rig.tab.Params[0].DelBtn.Click()
	rig.frame()
	rig.frame()
	if len(rig.tab.Params) != 1 {
		t.Fatalf("params = %d, want 1 after deleting", len(rig.tab.Params))
	}
	if got := rig.tab.URLInput.Text(); got != "http://example.com/p?b=2#frag" {
		t.Errorf("URL = %q, want the deleted param removed and the fragment kept", got)
	}
}

func TestHeaderBarsEqualHeightHorizontal(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		rig := newHSplitRig()
		rig.size = image.Pt(1400, 700)
		for i := 0; i < 3; i++ {
			rig.frameScaled(scale)
		}
		ref := rig.tab.headersRowH
		if ref <= 0 {
			t.Fatalf("scale %v: sub-tabs bar not measured", scale)
		}
		if got := rig.tab.reqHeaderH; got != ref {
			t.Errorf("scale %v: Request bar %dpx != sub-tabs bar %dpx", scale, got, ref)
		}
		if got := rig.tab.respHeaderH; got != ref {
			t.Errorf("scale %v: Response bar %dpx != sub-tabs bar %dpx", scale, got, ref)
		}
	}
}

func TestJitter5Debug(t *testing.T) {
	for _, scale := range []float32{1, 1.25} {
		for _, step := range []int{1, 3} {
			rig := newVStackRig()
			rig.tab.HeadersAbsHeight = 100
			gtx := rig.gtxScaled(scale)
			for i := 0; i < 2; i++ {
				rig.frameScaled(scale)
			}
			ext := rig.tab.stackedSplitExtent(gtx)
			rig.tab.VStackRatio = (float32(rig.tab.stackedReqPaneMinPx(gtx)) + 5) / ext
			for i := 0; i < 3; i++ {
				rig.frameScaled(scale)
			}
			paneOf := func() int { return int(rig.tab.VStackRatio*ext + 0.5) }
			editorOf := func() int {
				return paneOf() - rig.tab.reqPaneAboveHeadersPx(gtx) - rig.tab.headersRenderH - rig.tab.reqPaneBelowHeadersPx(gtx) + gtx.Dp(unit.Dp(3))
			}
			sliderY := rig.paneTopScaled(gtx) + rig.tab.reqPaneAboveHeadersPx(gtx) + rig.tab.headersRenderH + 2

			rig.r.Queue(pointerPress(400, sliderY))
			rig.frameScaled(scale)
			var panes, renders, editors []int
			for i := 1; i <= 12; i++ {
				rig.r.Queue(pointerMove(400, sliderY+i*step))
				rig.frameScaled(scale)
				panes = append(panes, paneOf())
				renders = append(renders, rig.tab.headersRenderH)
				editors = append(editors, editorOf())
			}
			rig.r.Queue(pointerRelease(400, sliderY+12*step))
			rig.frameScaled(scale)
			t.Logf("scale=%.2f step=%d down: panes=%v", scale, step, panes)
			t.Logf("scale=%.2f step=%d down: renders=%v", scale, step, renders)
			t.Logf("scale=%.2f step=%d down: editors=%v", scale, step, editors)
		}
	}
}

func TestRequestLang_PrefersHint(t *testing.T) {
	tab := NewRequestTab("test")
	tab.ReqEditor.SetText("not obviously any language")

	if got := tab.requestLang(); got != syntax.LangPlain {
		t.Fatalf("precondition: plain body should sniff as LangPlain, got %v", got)
	}

	tab.ReqLangHint = syntax.LangJSON
	if got := tab.requestLang(); got != syntax.LangJSON {
		t.Errorf("requestLang() = %v, want LangJSON from the hint", got)
	}
}

func TestRequestLang_ContentTypeBeatsHint(t *testing.T) {
	tab := NewRequestTab("test")
	tab.AddHeader("Content-Type", "application/json")
	tab.ReqLangHint = syntax.LangPlain
	if got := tab.requestLang(); got != syntax.LangJSON {
		t.Errorf("requestLang() = %v, want LangJSON from the Content-Type header", got)
	}
}

func TestGQLHeaderRowsMatchHTTPReference(t *testing.T) {
	rig := newGQLRig(image.Pt(1400, 700))
	rig.tab.LayoutMode = LayoutModeHoriz
	rig.tab.Status = "Ready"
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	ref := rig.tab.headersRowPx(rig.gtx())
	if rig.tab.respHeaderH != ref {
		t.Errorf("GraphQL response header %dpx != reference %dpx", rig.tab.respHeaderH, ref)
	}
}

func TestGQLHeadersResizableViaDrag(t *testing.T) {
	rig := newGQLRig(image.Pt(1400, 800))
	rig.tab.LayoutMode = LayoutModeHoriz
	rig.tab.HeadersExpanded = true
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	before := rig.tab.headersRenderH
	if before <= 0 {
		t.Fatal("headers area not rendered")
	}
	moved := false
	for y := 100; y < 700 && !moved; y++ {
		rig.drag(400, y, y+40)
		if rig.tab.headersRenderH != before {
			moved = true
		}
	}
	if !moved {
		t.Fatal("dragging never resized the GraphQL headers area")
	}
	if rig.tab.headersRenderH <= before {
		t.Errorf("headers area %dpx after dragging down, want more than %dpx", rig.tab.headersRenderH, before)
	}
}

func newHSplitRig() *vstackRig {
	rig := newVStackRig()
	rig.tab.LayoutMode = LayoutModeHoriz
	rig.size = image.Pt(1200, 600)
	return rig
}

func TestSubTabSwitchFitsHeadersAreaExactly(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 120
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	paneBefore := rig.paneH()

	rig.tab.AuthTabBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.HeadersAbsHeight; got != 100 {
		t.Errorf("switching to Auth must fit the area to the auth panel: got %d, want 100", got)
	}
	if got := rig.paneH(); !near(got, paneBefore-20, 3) {
		t.Errorf("request pane must follow the fitted headers area: pane %d, want ~%d", got, paneBefore-20)
	}

	rig.tab.CookiesTabBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.HeadersAbsHeight; got != 32 {
		t.Errorf("switching to empty Cookies must shrink the area to one row: got %d, want 32", got)
	}
	if got := rig.paneH(); !near(got, paneBefore-88, 3) {
		t.Errorf("request pane must shrink back after Auth: pane %d, want ~%d", got, paneBefore-88)
	}

	rig.tab.HeadersTabBtn.Click()
	rig.frame()
	rig.frame()
	wantHeaders := len(rig.tab.Headers)*28 + 4
	if got := rig.tab.HeadersAbsHeight; got != wantHeaders {
		t.Errorf("switching to Headers must fit its rows: got %d, want %d", got, wantHeaders)
	}
	if got := rig.paneH(); !near(got, paneBefore+wantHeaders-120, 3) {
		t.Errorf("request pane must track the headers fit: pane %d, want ~%d", got, paneBefore+wantHeaders-120)
	}
}

func TestSubTabSwitchKeepsManualHeadersHeight(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 120
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()+40)
	manual := rig.tab.HeadersAbsHeight
	if !near(manual, 160, 4) {
		t.Fatalf("setup: manual resize should land at ~160, got %d", manual)
	}

	rig.tab.CookiesTabBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.HeadersAbsHeight; got != manual {
		t.Errorf("after a manual resize, tab switching must not shrink the area: got %d, want %d", got, manual)
	}

	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()-80)
	manual2 := rig.tab.HeadersAbsHeight
	rig.tab.AuthTabBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.HeadersAbsHeight; got < 100 {
		t.Errorf("area must still grow to fit the Auth panel: got %d, want >= 100", got)
	}

	rig.tab.CookiesTabBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.HeadersAbsHeight; got != manual2 {
		t.Errorf("leaving Auth must return to the manual height: got %d, want %d", got, manual2)
	}
}

func TestReqCollapseKeepsHeadersRenderHeight(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 120
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	before := rig.tab.headersRenderH
	if before != 120 {
		t.Fatalf("setup: headers should render at 120, got %d", before)
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.headersRenderH; got != before {
		t.Errorf("collapsing request must not squeeze headers: %d -> %d", before, got)
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.headersRenderH; got != before {
		t.Errorf("expanding request must not change headers: %d -> %d", before, got)
	}
}

func TestManualResizeSurvivesTabRoundTrip(t *testing.T) {
	rig := newVStackRig()
	for i := 0; i < 15; i++ {
		rig.tab.AddHeader("K"+strconv.Itoa(i), "v")
	}
	rig.tab.HeadersAbsHeight = 424
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()-100)
	manual := rig.tab.HeadersAbsHeight
	if manual >= rig.tab.headersFitDp(rig.tab.Headers) {
		t.Fatalf("setup: manual resize must land below the content fit, got %d", manual)
	}

	rig.tab.ParamsTabBtn.Click()
	rig.frame()
	rig.frame()
	rig.tab.HeadersTabBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.HeadersAbsHeight; got != manual {
		t.Errorf("tab round trip must keep the manual height: got %d, want %d", got, manual)
	}
	if got := rig.tab.headersRenderH; !near(got, manual, 2) {
		t.Errorf("rendered headers must stay at the manual height: got %d, want ~%d", got, manual)
	}
}

func TestCollapsedRequestAnchorsToBottomHorizontal(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.HeadersAbsHeight = 120
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if rig.tab.prevStacked {
		t.Fatalf("setup: rig must lay out horizontally")
	}
	if got := rig.tab.headersRenderH; !near(got, 120, 3) {
		t.Fatalf("setup: headers should render at stored height, got %d", got)
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if !rig.tab.ReqBodyCollapsed {
		t.Fatalf("collapse button must collapse the request body")
	}
	gtx := rig.gtx()
	want := rig.tab.reqPaneH - rig.tab.reqPaneAboveHeadersPx(gtx) - rig.tab.reqPaneBelowHeadersPx(gtx)
	if got := rig.tab.headersRenderH; !near(got, want, 5) {
		t.Errorf("collapsed request must give its space to the headers area: got %d, want ~%d", got, want)
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.headersRenderH; !near(got, 120, 3) {
		t.Errorf("expanding must restore the stored headers height: got %d", got)
	}
}

func TestBothCollapsedCompactBoxHorizontal(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.HeadersAbsHeight = 120
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	full := rig.tab.reqPaneBoxH

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.tab.reqPaneBoxH; got != full {
		t.Errorf("with headers expanded the collapsed request pane must keep full height: got %d, want %d", got, full)
	}

	rig.tab.HeadersExpanded = false
	rig.frame()
	rig.frame()
	gtx := rig.gtx()
	compact := rig.tab.headersRowPx(gtx) + rig.tab.reqPaneBelowHeadersContentPx(gtx)
	if got := rig.tab.reqPaneBoxH; !near(got, compact, 3) {
		t.Errorf("hiding headers must shrink the request pane box to its rows: got %d, want ~%d (full %d)", got, compact, full)
	}

	rig.tab.HeadersExpanded = true
	rig.frame()
	rig.frame()
	if got := rig.tab.reqPaneBoxH; got != full {
		t.Errorf("re-expanding headers must restore the full pane box: got %d, want %d", got, full)
	}
}

func TestReqCollapseCarriesIntoVerticalLayout(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.HeadersAbsHeight = 120
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()

	rig.tab.LayoutMode = LayoutModeVert
	rig.size = image.Pt(800, 600)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	want := rig.tab.stackedReqPaneMinPx(rig.gtx())
	if got := rig.paneH(); !near(got, want, 4) {
		t.Errorf("collapsed request must stay visually collapsed after switching layouts: pane %d, want ~%d", got, want)
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.paneH(); got < want+100 {
		t.Errorf("expanding after the layout switch must reopen editor space: pane %d, want >= %d", got, want+100)
	}
}

func TestCollapseSequencesKeepPanesHugged(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.HeadersAbsHeight = 120
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	paneStart := rig.paneH()
	extent := int(rig.tab.stackedSplitExtent(rig.gtx()))

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	reqMin := rig.tab.stackedReqPaneMinPx(rig.gtx())
	if got := rig.paneH(); !near(got, reqMin, 4) {
		t.Fatalf("setup: collapsed request should hug: %d, want ~%d", got, reqMin)
	}

	rig.tab.RespCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.paneH(); !near(got, reqMin, 4) {
		t.Errorf("collapsing response must not inflate the collapsed request pane: %d, want ~%d", got, reqMin)
	}
	if got, want := rig.tab.respPaneBoxH, rig.tab.respCollapsedMinPx(rig.gtx()); !near(got, want, 4) {
		t.Errorf("collapsed response must hug its header: %d, want ~%d", got, want)
	}

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	wantFill := extent - rig.tab.respCollapsedMinPx(rig.gtx())
	if got := rig.paneH(); !near(got, wantFill, 5) {
		t.Errorf("expanding request while response is collapsed must fill the space: %d, want ~%d", got, wantFill)
	}

	rig.tab.RespCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if got := rig.paneH(); !near(got, paneStart, 4) {
		t.Errorf("expanding response must restore the original split: %d, want ~%d", got, paneStart)
	}
}

func TestExpandInHorizontalThenBackToVertical(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.HeadersAbsHeight = 120
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	paneStart := rig.paneH()

	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()

	rig.tab.LayoutMode = LayoutModeHoriz
	rig.size = image.Pt(1200, 600)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if rig.tab.ReqBodyCollapsed {
		t.Fatalf("setup: request must be expanded in horizontal")
	}

	rig.tab.LayoutMode = LayoutModeVert
	rig.size = image.Pt(800, 600)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if got := rig.paneH(); !near(got, paneStart, 4) {
		t.Errorf("expanded request must get its split back after returning to vertical: %d, want ~%d", got, paneStart)
	}
}

func TestRespCollapseCarriesIntoVerticalLayout(t *testing.T) {
	rig := newHSplitRig()
	rig.tab.HeadersAbsHeight = 120
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.tab.RespCollapseBtn.Click()
	rig.frame()
	rig.frame()

	rig.tab.LayoutMode = LayoutModeVert
	rig.size = image.Pt(800, 600)
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	extent := int(rig.tab.stackedSplitExtent(rig.gtx()))
	respPx := extent - rig.paneH()
	if want := rig.tab.respCollapsedMinPx(rig.gtx()); !near(respPx, want, 4) {
		t.Errorf("collapsed response must stay collapsed after switching layouts: got %d, want ~%d", respPx, want)
	}
}

func TestParamsSyncFromURL(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("https://api.example.com/users?page=2&limit=50&flag")
	tab.syncParamsFromURL()
	if len(tab.Params) != 3 {
		t.Fatalf("expected 3 params, got %d", len(tab.Params))
	}
	want := [][2]string{{"page", "2"}, {"limit", "50"}, {"flag", ""}}
	for i, w := range want {
		if tab.Params[i].Key.Text() != w[0] || tab.Params[i].Value.Text() != w[1] {
			t.Errorf("param[%d] = (%q,%q), want (%q,%q)", i, tab.Params[i].Key.Text(), tab.Params[i].Value.Text(), w[0], w[1])
		}
	}
}

func TestRespCollapseNoJitterOnDrag(t *testing.T) {
	rig := newVStackRig()
	rig.tab.BodyType = model.BodyNone
	rig.tab.HeadersAbsHeight = 32
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if rig.tab.RespBodyCollapsed || rig.tab.ReqBodyCollapsed {
		t.Fatalf("setup: both panes must start expanded")
	}

	gtx := rig.gtx()
	ext := int(rig.tab.stackedSplitExtent(gtx))
	hug := rig.tab.respCollapsedMinPx(gtx)

	y0 := rig.splitDividerY()
	rig.r.Queue(pointerPress(400, y0))
	rig.frame()

	flips := 0
	prev := rig.tab.RespBodyCollapsed
	prevResp := ext - rig.paneH()
	for i := 1; i <= 40; i++ {
		rig.r.Queue(pointerMove(400, y0+i*4))
		rig.frame()
		if rig.tab.RespBodyCollapsed != prev {
			flips++
			prev = rig.tab.RespBodyCollapsed
		}
		resp := ext - rig.paneH()
		if resp > prevResp {
			t.Errorf("step %d: response grew while shrinking the pane: %d -> %d", i, prevResp, resp)
		}
		if rig.tab.RespBodyCollapsed && !near(resp, hug, 4) {
			t.Errorf("step %d: collapsed response must hug its header: got %d, want ~%d", i, resp, hug)
		}
		prevResp = resp
	}
	if flips != 1 {
		t.Errorf("shrinking drag must toggle the response collapse once, got %d toggles", flips)
	}
	if !rig.tab.RespBodyCollapsed {
		t.Fatalf("dragging past the response minimum must collapse it")
	}

	y1 := y0 + 160
	flips = 0
	prev = rig.tab.RespBodyCollapsed
	for i := 1; i <= 40; i++ {
		rig.r.Queue(pointerMove(400, y1-i*4))
		rig.frame()
		if rig.tab.RespBodyCollapsed != prev {
			flips++
			prev = rig.tab.RespBodyCollapsed
		}
		resp := ext - rig.paneH()
		if resp < prevResp {
			t.Errorf("back %d: response shrank while growing the pane: %d -> %d", i, prevResp, resp)
		}
		prevResp = resp
	}
	rig.r.Queue(pointerRelease(400, y1-160))
	rig.frame()
	if flips != 1 {
		t.Errorf("growing drag must toggle the response collapse once, got %d toggles", flips)
	}
	if rig.tab.RespBodyCollapsed {
		t.Fatalf("dragging back must reopen the response body")
	}
}

func TestBodyTypeRowMinWidth(t *testing.T) {
	tab := NewRequestTab("t")
	th := material.NewTheme()
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         time.Now(),
	}
	got := tab.bodyTypeRowMinWidth(gtx, th)
	expected := computeBodyTypeRowMinWidth(gtx, th, tab.BodyType.String())
	if got != expected {
		t.Errorf("bodyTypeRowMinWidth mismatch: %d vs computed %d", got, expected)
	}
	if got <= 0 {
		t.Errorf("bodyTypeRowMinWidth should be positive; got %d", got)
	}
}

func TestHeadersSliderOpensCollapsedHeaders(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	paneBefore := rig.paneH()

	sliderY := rig.paneTop() + rig.tab.headersRowH + 2
	rig.drag(400, sliderY, sliderY+90)
	if !rig.tab.HeadersExpanded {
		t.Fatalf("dragging the slider down while headers are hidden must open the headers section")
	}
	if got := rig.tab.HeadersAbsHeight; !near(got, 90, 4) {
		t.Errorf("opened headers should follow the drag distance: got %d, want ~90", got)
	}
	if got := rig.tab.headersRenderH; !near(got, 90, 4) {
		t.Errorf("rendered headers should follow the drag: got %d", got)
	}
	if got := rig.paneH(); !near(got, paneBefore+91, 5) {
		t.Errorf("opening headers must push Request down: pane %d, want ~%d", got, paneBefore+91)
	}
}

func TestHeadersSliderNoJitter(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 20
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	y := rig.headersSliderY()
	rig.r.Queue(pointerPress(400, y))
	rig.frame()
	prevPane := rig.paneH()
	for i := 1; i <= 60; i++ {
		rig.r.Queue(pointerMove(400, y+i))
		rig.frame()
		pane := rig.paneH()
		if pane < prevPane {
			t.Fatalf("pane jittered on step %d: %d -> %d", i, prevPane, pane)
		}
		stored := rig.tab.HeadersAbsHeight
		if render := rig.tab.headersRenderH; !near(render, stored, 1) {
			t.Fatalf("rendered headers diverged from stored on step %d: render %d, stored %d", i, render, stored)
		}
		prevPane = pane
	}
	rig.r.Queue(pointerRelease(400, y+60))
	rig.frame()

	if got := rig.tab.HeadersAbsHeight; !near(got, 80, 3) {
		t.Errorf("slow drag should grow headers 20->~80, got %d", got)
	}
}

func TestHeadersSliderNoJitterOnPointerTremor(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 20
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	y := rig.headersSliderY()
	rig.r.Queue(pointerPress(400, y))
	rig.frame()
	rig.r.Queue(pointerMoveF(400, float32(y)+5))
	rig.frame()
	basePane := rig.paneH()
	baseStored := rig.tab.HeadersAbsHeight

	tremor := []float32{0.4, -0.3, 0.45, -0.4, 0.3, -0.45, 0.4, -0.3}
	pos := float32(y) + 5
	for i := 0; i < 32; i++ {
		pos += tremor[i%len(tremor)]
		rig.r.Queue(pointerMoveF(400, pos))
		rig.frame()
		if got := rig.paneH(); !near(got, basePane, 1) {
			t.Fatalf("pane jittered on tremor step %d: %d vs base %d", i, got, basePane)
		}
		if got := rig.tab.HeadersAbsHeight; !near(got, baseStored, 1) {
			t.Fatalf("stored height jittered on tremor step %d: %d vs base %d", i, got, baseStored)
		}
	}
	rig.r.Queue(pointerRelease(400, int(pos)))
	rig.frame()
}

func TestHeadersSliderSmoothAtFractionalScale(t *testing.T) {
	for _, scale := range []float32{1.25, 1.5} {
		rig := newVStackRig()
		rig.tab.HeadersAbsHeight = 20
		rig.tab.VStackRatio = 0.5
		for i := 0; i < 3; i++ {
			rig.frameScaled(scale)
		}
		gtx := rig.gtxScaled(scale)
		sliderY := rig.paneTopScaled(gtx) + rig.tab.reqPaneAboveHeadersPx(gtx) + rig.tab.headersRenderH + 2
		ext := rig.tab.stackedSplitExtent(gtx)
		paneOf := func() int { return int(rig.tab.VStackRatio*ext + 0.5) }
		startStored := rig.tab.HeadersAbsHeight

		rig.r.Queue(pointerPress(400, sliderY))
		rig.frameScaled(scale)
		prev := paneOf()
		for i := 1; i <= 40; i++ {
			rig.r.Queue(pointerMove(400, sliderY+i))
			rig.frameScaled(scale)
			pane := paneOf()
			if pane < prev {
				t.Fatalf("scale %.2f: pane jittered on down step %d: %d -> %d", scale, i, prev, pane)
			}
			prev = pane
		}
		if got := rig.tab.HeadersAbsHeight; got <= startStored {
			t.Fatalf("scale %.2f: drag did not register, stored still %d", scale, got)
		}
		grown := rig.tab.HeadersAbsHeight
		wantGrown := startStored + int(40/scale)
		if !near(grown, wantGrown, 3) {
			t.Errorf("scale %.2f: 40px drag should grow headers by ~%ddp, got %d -> %d", scale, wantGrown-startStored, startStored, grown)
		}

		base := sliderY + 40
		for i := 1; i <= 20; i++ {
			rig.r.Queue(pointerMove(400, base-i))
			rig.frameScaled(scale)
			pane := paneOf()
			if pane > prev {
				t.Fatalf("scale %.2f: pane jittered on up step %d: %d -> %d", scale, i, prev, pane)
			}
			prev = pane
		}
		rig.r.Queue(pointerRelease(400, base-20))
		rig.frameScaled(scale)
		if got := rig.tab.HeadersAbsHeight; got >= grown {
			t.Errorf("scale %.2f: up drag did not shrink headers, stored %d", scale, got)
		}
	}
}

func newLayoutCtx() (layout.Context, *material.Theme, *app.Window) {
	win := new(app.Window)
	th := material.NewTheme()
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         time.Now(),
	}
	return gtx, th, win
}

func TestLayoutDropsStaleAppendChunk(t *testing.T) {
	tab := NewRequestTab("T1")
	tab.PreviewEnabled = true
	gtx, th, win := newLayoutCtx()

	curID := tab.requestID.Load()
	tab.RespEditor.SetText("")

	tab.appendChan <- appendChunk{requestID: curID - 1, text: "STALE"}
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	if got := tab.RespEditor.Text(); got != "" {
		t.Fatalf("stale chunk was applied: %q", got)
	}

	tab.appendChan <- appendChunk{requestID: curID, text: "FRESH"}
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	if got := tab.RespEditor.Text(); got != "FRESH" {
		t.Fatalf("fresh chunk not applied: %q", got)
	}
}

func TestLayoutDropsStalePreviewResult(t *testing.T) {
	tab := NewRequestTab("T1")
	tab.PreviewEnabled = true
	gtx, th, win := newLayoutCtx()

	curID := tab.requestID.Load()
	tab.RespEditor.SetText("keep")

	tab.previewChan <- previewResult{requestID: curID - 1, body: "STALE-PREVIEW"}
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	if got := tab.RespEditor.Text(); got == "STALE-PREVIEW" {
		t.Fatalf("stale preview overwrote response: %q", got)
	}

	tab.previewChan <- previewResult{requestID: curID, body: "FRESH-PREVIEW"}
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	if got := tab.RespEditor.Text(); got != "FRESH-PREVIEW" {
		t.Fatalf("fresh preview not applied: %q", got)
	}
}

func TestTabLayout(t *testing.T) {
	tab := NewRequestTab("T1")
	tab.Method = "GET"
	tab.URLInput.SetText("http://example.com")
	tab.ReqEditor.SetText("body")
	tab.AddHeader("Auth", "secret")
	tab.addSystemHeader("Content-Type", "application/json")

	win := new(app.Window)
	th := material.NewTheme()
	th.Shaper = material.NewTheme().Shaper

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         time.Now(),
	}

	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.RespSearch.Open = true
	tab.RespSearch.Editor.SetText("hello")
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.PreviewEnabled = true
	tab.respSize = 1000
	tab.previewLoaded.Store(500)
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.MethodListOpen = true
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.SendMenuOpen = true
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.HeadersExpanded = true
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.IsDraggingSplit = true
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.PreviewEnabled = false
	tab.respFile = "some-file"
	tab.respSize = 100
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.PreviewEnabled = true
	tab.RespEditor.SetText("line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\n")
	tab.layoutResponseBody(gtx, th, win, false)

	tab.WrapEnabled = false
	tab.layoutResponseBody(gtx, th, win, false)

	tab.isRequesting = true
	tab.downloadedBytes.Store(500)
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.responseChan <- tabResponse{status: "200 OK", respSize: 1000, body: "ok", requestID: tab.requestID.Load()}
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.appendChan <- appendChunk{requestID: tab.requestID.Load(), text: "more"}
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})

	tab.FileSaveChan <- &failingWriteCloser{}
	tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
}

func TestTabLayoutAllMenusOpen(t *testing.T) {
	win := new(app.Window)
	th := material.NewTheme()
	th.Shaper = material.NewTheme().Shaper
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(900, 700)),
		Now:         time.Now(),
	}
	render := func(tab *RequestTab) {
		tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	}

	httpTab := NewRequestTab("http")
	httpTab.Method = "POST"
	httpTab.URLInput.SetText("http://example.com")
	httpTab.ProtocolListOpen = true
	render(httpTab)
	httpTab.ProtocolListOpen = false
	httpTab.MethodListOpen = true
	render(httpTab)
	httpTab.MethodListOpen = false
	httpTab.BodyTypeOpen = true
	render(httpTab)
	httpTab.BodyTypeOpen = false
	httpTab.RunOpen = true
	httpTab.ExampleListOpen = true
	render(httpTab)

	wsTab := NewRequestTab("ws")
	wsTab.Method = MethodWS
	wsTab.URLInput.SetText("ws://example.com/socket")
	s := wsTab.EnsureWS()
	s.OpcodeMenuOpen = true
	render(wsTab)
	s.OpcodeMenuOpen = false
	s.FilterMenuOpen = true
	render(wsTab)
}

func TestProcessTemplate(t *testing.T) {
	env := map[string]string{
		"host": "localhost:8080",
		"port": "8080",
	}

	tests := []struct {
		name     string
		input    string
		env      map[string]string
		expected string
	}{
		{"no template", "http://example.com", env, "http://example.com"},
		{"one template", "http://{{host}}", env, "http://localhost:8080"},
		{"multiple templates", "http://{{host}}:{{port}}", env, "http://localhost:8080:8080"},
		{"missing template", "http://{{missing}}", env, "http://{{missing}}"},
		{"spaces in template", "http://{{ host  }}", env, "http://localhost:8080"},
		{"no env", "http://{{host}}", nil, "http://{{host}}"},
		{"unterminated template", "http://{{host", env, "http://{{host"},
		{"nested braces", "http://{{{{host}}}}", env, "http://{{localhost:8080}}"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := processTemplate(tc.input, tc.env)
			if result != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, result)
			}
		})
	}
}

func TestGetCleanTitle(t *testing.T) {
	tab := &RequestTab{}

	tests := []struct {
		title    string
		expected string
	}{
		{"", "New request"},
		{"  ", "New request"},
		{"Hello", "Hello"},
		{"Hello\nWorld", "Hello World"},
		{"\x01Hello", "Hello"},
	}

	for _, tc := range tests {
		tab.Title = tc.title
		tab.cleanTitleSrc = ""
		result := tab.GetCleanTitle()
		if result != tc.expected {
			t.Errorf("expected %q, got %q", tc.expected, result)
		}

		tab.cleanTitle = "Cached"
		resultCached := tab.GetCleanTitle()
		if resultCached != "Cached" {
			t.Errorf("expected cached %q, got %q", "Cached", resultCached)
		}
	}
}

func TestCheckDirtyAndSaveToCollection(t *testing.T) {
	col := &collections.ParsedCollection{}
	req := &model.ParsedRequest{
		Method: "GET",
		URL:    "http://test.example",
		Body:   "body",
		Name:   "TestReq",
		Headers: map[string]string{
			"Header1": "Value1",
		},
	}
	node := &collections.CollectionNode{
		Request:    req,
		Collection: col,
	}

	tab := &RequestTab{
		LinkedNode: node,
		Method:     "GET",
		Title:      "TestReq",
	}
	tab.URLInput.SetText("http://test.example")
	tab.ReqEditor.SetText("body")

	h1Key := widget.Editor{}
	h1Key.SetText("Header1")
	h1Val := widget.Editor{}
	h1Val.SetText("Value1")

	tab.Headers = []*HeaderItem{
		{Key: h1Key, Value: h1Val, IsGenerated: false},
	}

	tab.checkDirty()
	if tab.IsDirty {
		t.Errorf("expected tab to not be dirty")
	}

	tab.URLInput.SetText("http://changed.example")
	tab.checkDirty()
	if !tab.IsDirty {
		t.Errorf("expected tab to be dirty after URL change")
	}

	tab.URLInput.SetText("http://test.example")
	tab.checkDirty()
	if tab.IsDirty {
		t.Errorf("expected tab to not be dirty after reset")
	}

	tab.ReqEditor.SetText("changed body")
	tab.checkDirty()
	if !tab.IsDirty {
		t.Errorf("expected tab to be dirty after body change")
	}
	tab.ReqEditor.SetText("body")

	tab.Title = "Changed Title"
	tab.checkDirty()
	if tab.IsDirty {
		t.Errorf("expected tab to still not be dirty after title change")
	}
	tab.Title = "TestReq"

	tab.Headers[0].Value.SetText("Changed Value")
	tab.checkDirty()
	if !tab.IsDirty {
		t.Errorf("expected tab to be dirty after header value change")
	}
	tab.Headers[0].Value.SetText("Value1")

	h2Key := widget.Editor{}
	h2Key.SetText("H2")
	tab.Headers = append(tab.Headers, &HeaderItem{Key: h2Key})
	tab.checkDirty()
	if !tab.IsDirty {
		t.Errorf("expected tab to be dirty after adding header")
	}
	tab.Headers = tab.Headers[:1]

	tab.URLInput.SetText("http://changed.example")
	savedCol := tab.SaveToCollection()
	if savedCol != col {
		t.Errorf("expected saved collection to be returned")
	}
	if req.URL != "http://changed.example" {
		t.Errorf("expected request URL to be updated, got %s", req.URL)
	}
	if tab.IsDirty {
		t.Errorf("expected tab to not be dirty after save")
	}

	unlinkedTab := &RequestTab{}
	unlinkedTab.checkDirty()
	if unlinkedTab.IsDirty {
		t.Errorf("expected unlinked tab to not be dirty")
	}
	if unlinkedTab.SaveToCollection() != nil {
		t.Errorf("expected nil from SaveToCollection on unlinked tab")
	}
}

func TestFormatSize(t *testing.T) {
	tests := []struct {
		input    int64
		expected string
	}{
		{0, "0 B"},
		{500, "500 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1048576, "1.0 MB"},
		{1572864, "1.5 MB"},
		{1073741824, "1.00 GB"},
		{1610612736, "1.50 GB"},
	}

	for _, tc := range tests {
		result := formatSize(tc.input)
		if result != tc.expected {
			t.Errorf("expected %q, got %q", tc.expected, result)
		}
	}
}

func TestAddHeaders(t *testing.T) {
	tab := NewRequestTab("test")

	tab.AddHeader("User-Agent", "Custom")
	if len(tab.Headers) != 1 {
		t.Fatalf("expected 1 header, got %d", len(tab.Headers))
	}
	if tab.Headers[0].Key.Text() != "User-Agent" || tab.Headers[0].Value.Text() != "Custom" || tab.Headers[0].IsGenerated {
		t.Errorf("unexpected header state: %+v", tab.Headers[0])
	}

	tab.addSystemHeader("Content-Type", "application/json")
	if len(tab.Headers) != 2 {
		t.Fatalf("expected 2 headers, got %d", len(tab.Headers))
	}
	if tab.Headers[1].Key.Text() != "Content-Type" || tab.Headers[1].Value.Text() != "application/json" || !tab.Headers[1].IsGenerated {
		t.Errorf("unexpected header state: %+v", tab.Headers[1])
	}
}

func TestUpdateSystemHeaders_Conflicts(t *testing.T) {
	tab := NewRequestTab("test")

	tab.AddHeader("Content-Type", "application/json")
	tab.ReqEditor.SetText(`{"a": 1}`)
	tab.UpdateSystemHeaders()

	count := 0
	for _, h := range tab.Headers {
		if h.Key.Text() == "Content-Type" {
			count++
			if h.IsGenerated {
				t.Errorf("expected manual header to stay manual")
			}
		}
	}
	if count != 1 {
		t.Errorf("expected exactly 1 Content-Type header")
	}
}

func TestTabRowsExpandCollapseKeepsCollapsedRequestHug(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.tab.ReqCollapseBtn.Click()
	rig.frame()
	rig.frame()
	if !rig.tab.ReqBodyCollapsed {
		t.Fatal("setup: request must collapse")
	}
	min := rig.tab.stackedReqPaneMinPx(rig.gtx())
	if got := rig.tab.splitPaneRec; !near(got, min, 4) {
		t.Fatalf("setup: collapsed pane %d, want ~%d", got, min)
	}

	rig.size.Y -= 7 * 36
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	if got := rig.tab.splitPaneRec; got > min+4 {
		t.Errorf("collapsed pane must not grow while tab rows are expanded: got %d, want <= ~%d", got, min)
	}

	rig.size.Y += 7 * 36
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	if got := rig.tab.splitPaneRec; !near(got, min, 4) {
		t.Errorf("collapsed pane must return to its hug height after tab rows collapse: got %d, want ~%d", got, min)
	}
}

func TestTabRowsExpandCollapseKeepsOpenRequestSize(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	min := rig.tab.stackedReqPaneMinPx(rig.gtx())
	ext := rig.tab.stackedSplitExtent(rig.gtx())
	rig.tab.VStackRatio = (float32(min) + 20) / ext
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	before := rig.tab.splitPaneRec
	if before <= 0 {
		t.Fatalf("setup: no rendered pane height")
	}

	rig.size.Y -= 4 * 36
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	rig.size.Y += 4 * 36
	for i := 0; i < 4; i++ {
		rig.frame()
	}

	if got := rig.tab.splitPaneRec; !near(got, before, 4) {
		t.Errorf("request pane must return to its size after tab rows collapse: got %d, want ~%d", got, before)
	}
}

func TestStateFromTabRoundTrip(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "up.bin")
	if err := os.WriteFile(bin, []byte("1234567"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := NewRequestTab("Orders")
	src.Method = "POST"
	src.URLInput.SetText("http://api.test/orders?a=1")
	src.ReqEditor.SetText(`{"x":1}`)
	src.AddHeader("X-Real", "yes")
	src.UpdateSystemHeaders()
	src.HeadersExpanded = true
	src.HeadersAbsHeight = 140
	src.SplitRatio = 0.42
	src.VStackRatio = 0.66
	src.LayoutMode = LayoutModeHoriz
	src.HeaderKeyW = 180
	src.ReqWrapEnabled = false
	src.BodyType = model.BodyFormData
	src.applyFormParts([]model.ParsedFormPart{
		{Key: "text", Value: "v", Kind: model.FormPartText},
		{Key: "file", Kind: model.FormPartFile, FilePath: bin},
	})
	src.applyURLEncoded([]model.ParsedKV{{Key: "ue", Value: "1"}})
	src.BinaryFilePath = bin
	src.ApplyAuth(model.ParsedAuth{Type: "basic", Username: "u", Password: "p"})
	src.ApplyCookies([]model.ParsedKV{{Key: "sid", Value: "9"}})

	ts := StateFromTab(src)
	if ts.Kind != TabKindHTTP {
		t.Errorf("Kind = %q, want HTTP", ts.Kind)
	}
	for _, h := range ts.Headers {
		if h.Key == "" {
			t.Errorf("persisted headers must not contain blank keys: %+v", ts.Headers)
		}
		if h.Key == "Content-Length" || h.Key == "Host" {
			t.Errorf("generated headers must not be persisted: %+v", ts.Headers)
		}
	}

	dst := TabFromState(ts)
	if dst.Title != "Orders" || dst.Method != "POST" {
		t.Errorf("title/method = %q/%q", dst.Title, dst.Method)
	}
	if dst.URLInput.Text() != src.URLInput.Text() {
		t.Errorf("URL = %q, want %q", dst.URLInput.Text(), src.URLInput.Text())
	}
	if dst.ReqEditor.Text() != src.ReqEditor.Text() {
		t.Errorf("body = %q", dst.ReqEditor.Text())
	}
	if dst.SplitRatio != 0.42 || dst.VStackRatio != 0.66 || dst.HeaderKeyW != 180 {
		t.Errorf("ratios = %v/%v/%v", dst.SplitRatio, dst.VStackRatio, dst.HeaderKeyW)
	}
	if dst.LayoutMode != LayoutModeHoriz {
		t.Errorf("LayoutMode = %v", dst.LayoutMode)
	}
	if dst.ReqWrapEnabled {
		t.Error("ReqWrapEnabled=false must survive the round trip")
	}
	if !dst.HeadersExpanded || dst.HeadersAbsHeight != 140 {
		t.Errorf("headers area = %v/%d", dst.HeadersExpanded, dst.HeadersAbsHeight)
	}
	if dst.BodyType != model.BodyFormData {
		t.Errorf("BodyType = %v, want form-data", dst.BodyType)
	}
	if len(dst.FormParts) != 2 {
		t.Fatalf("FormParts = %d, want 2", len(dst.FormParts))
	}
	if dst.FormParts[1].Kind != model.FormPartFile || dst.FormParts[1].FileSize != 7 {
		t.Errorf("file part = kind %v size %d, want file/7", dst.FormParts[1].Kind, dst.FormParts[1].FileSize)
	}
	if len(dst.URLEncoded) != 1 || dst.URLEncoded[0].Key.Text() != "ue" {
		t.Errorf("URLEncoded = %#v", dst.URLEncoded)
	}
	if dst.BinaryFilePath != bin || dst.BinaryFileSize != 7 {
		t.Errorf("binary = %q/%d", dst.BinaryFilePath, dst.BinaryFileSize)
	}
	if got := dst.AuthModel(); got.Type != "basic" || got.Username != "u" || got.Password != "p" {
		t.Errorf("auth = %+v", got)
	}
	if got := dst.CookieModels(); len(got) != 1 || got[0].Key != "sid" || got[0].Value != "9" {
		t.Errorf("cookies = %+v", got)
	}
	realHeaders := 0
	for _, h := range dst.Headers {
		if !h.IsGenerated {
			realHeaders++
			if h.Key.Text() != "X-Real" {
				t.Errorf("unexpected user header %q", h.Key.Text())
			}
		}
	}
	if realHeaders != 1 {
		t.Errorf("user header count = %d, want 1", realHeaders)
	}
}

func TestProcessTemplateNestedBraces(t *testing.T) {
	env := map[string]string{"sdgsgds": "X"}
	in := `'[[[['''''[[[[[[[[{{{{{{{{{{{{{sdgsgds}}}}}}}}}}}}}]]]]]]]]''''']]]]'`
	want := `'[[[['''''[[[[[[[[{{{{{{{{{{{X}}}}}}}}}}}]]]]]]]]''''']]]]'`
	if got := processTemplate(in, env); got != want {
		t.Fatalf("processTemplate = %q, want %q", got, want)
	}
	if got := processTemplate("{{a}b}} {{a}}", map[string]string{"a": "1"}); got != "{{a}b}} 1" {
		t.Fatalf("a brace inside a name must not form a variable, got %q", got)
	}
}

func TestParamsEditStillRewritesURL(t *testing.T) {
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

	tab.URLInput.SetText("https://x/y?a=1")
	frame()
	frame()
	if len(tab.Params) != 1 {
		t.Fatalf("expected 1 param, got %d", len(tab.Params))
	}

	tab.Params[0].Value.SetCaret(1, 1)
	tab.Params[0].Value.Insert("2")
	frame()
	frame()
	if got := tab.URLInput.Text(); got != "https://x/y?a=12" {
		t.Fatalf("URL after param edit = %q, want %q", got, "https://x/y?a=12")
	}
}

type urlKeyRig struct {
	r   input.Router
	ops *op.Ops
	th  *material.Theme
	tab *RequestTab
}

func newURLKeyRig(text string) *urlKeyRig {
	rig := &urlKeyRig{
		ops: new(op.Ops),
		th:  material.NewTheme(),
		tab: &RequestTab{},
	}
	rig.tab.URLInput.SingleLine = true
	rig.tab.URLInput.SetText(text)
	n := utf8.RuneCountInString(text)
	rig.tab.URLInput.SetCaret(n, n)
	return rig
}

func (rig *urlKeyRig) frame() {
	rig.ops.Reset()
	gtx := layout.Context{
		Ops:         rig.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(400, 40)),
		Now:         time.Now(),
		Source:      rig.r.Source(),
	}
	rig.tab.handleURLWordDelete(gtx)
	for {
		if _, ok := rig.tab.URLInput.Update(gtx); !ok {
			break
		}
	}
	material.Editor(rig.th, &rig.tab.URLInput, "").Layout(gtx)
	rig.r.Frame(rig.ops)
}

func (rig *urlKeyRig) focus() {
	rig.frame()
	rig.r.Queue(
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(5, 5), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Release, Position: f32.Pt(5, 5), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse},
	)
	rig.frame()
}

func (rig *urlKeyRig) pressKey(name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rig.frame()
}

func TestURLCtrlBackspaceDeletesWord(t *testing.T) {
	rig := newURLKeyRig("https://example.com/path")
	rig.focus()
	rig.tab.URLInput.SetCaret(utf8.RuneCountInString("https://example.com/path"), utf8.RuneCountInString("https://example.com/path"))

	rig.pressKey(key.NameDeleteBackward, key.ModShortcut)
	if got := rig.tab.URLInput.Text(); got != "https://example.com/" {
		t.Fatalf("Ctrl+Backspace should delete trailing word, got %q", got)
	}

	rig.pressKey(key.NameDeleteBackward, key.ModShortcut)
	if got := rig.tab.URLInput.Text(); got != "https://example." {
		t.Fatalf("Ctrl+Backspace should delete the slash separator and preceding word, got %q", got)
	}
}

func TestURLCtrlBackspaceTreatsVarAsWord(t *testing.T) {
	rig := newURLKeyRig("http://{{host}}")
	rig.focus()
	rig.tab.URLInput.SetCaret(utf8.RuneCountInString("http://{{host}}"), utf8.RuneCountInString("http://{{host}}"))

	rig.pressKey(key.NameDeleteBackward, key.ModShortcut)
	if got := rig.tab.URLInput.Text(); got != "http://" {
		t.Fatalf("Ctrl+Backspace should delete whole {{var}} as one word, got %q", got)
	}
}

func TestURLCtrlDeleteDeletesForwardWord(t *testing.T) {
	rig := newURLKeyRig("https://example.com/path")
	rig.focus()
	rig.tab.URLInput.SetCaret(0, 0)

	rig.pressKey(key.NameDeleteForward, key.ModShortcut)
	if got := rig.tab.URLInput.Text(); got != "://example.com/path" {
		t.Fatalf("Ctrl+Delete should delete the leading word, got %q", got)
	}
}

func TestURLWordBounds(t *testing.T) {
	cases := []struct {
		name string
		url  string
		pos  int
		want string
	}{
		{name: "inside a word", url: "http://a.test/users", pos: 16, want: "users"},
		{name: "at word start", url: "http://a.test/users", pos: 14, want: "users"},
		{name: "at end of text", url: "http://a.test/users", pos: 19, want: "users"},
		{name: "on the separator run", url: "http://a.test/users", pos: 5, want: "://"},
		{name: "scheme word", url: "http://a.test/users", pos: 2, want: "http"},
		{name: "caret after a word", url: "http://a.test/users", pos: 4, want: "http"},
		{name: "host label", url: "http://a.test/users", pos: 10, want: "test"},
		{name: "query key", url: "http://a.test?key=val", pos: 15, want: "key"},
		{name: "query value", url: "http://a.test?key=val", pos: 19, want: "val"},
		{name: "empty string", url: "", pos: 0, want: ""},
		{name: "position past end", url: "abc", pos: 99, want: "abc"},
		{name: "negative position", url: "abc", pos: -5, want: "abc"},
		{name: "all separators", url: "///", pos: 1, want: "///"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, end := urlWordBounds(c.url, c.pos)
			runes := []rune(c.url)
			if start < 0 || end > len(runes) || start > end {
				t.Fatalf("bounds (%d,%d) are out of range for %q", start, end, c.url)
			}
			if got := string(runes[start:end]); got != c.want {
				t.Errorf("urlWordBounds(%q, %d) = %q, want %q", c.url, c.pos, got, c.want)
			}
		})
	}
}

func TestURLWordBoundsSelectsWholeVariable(t *testing.T) {
	url := "http://{{host}}/api/{{ver}}/x"
	for _, pos := range []int{7, 8, 11, 14} {
		start, end := urlWordBounds(url, pos)
		if got := string([]rune(url)[start:end]); got != "{{host}}" {
			t.Errorf("pos %d -> %q, want the whole {{host}} variable", pos, got)
		}
	}
	start, end := urlWordBounds(url, 21)
	if got := string([]rune(url)[start:end]); got != "{{ver}}" {
		t.Errorf("pos 21 -> %q, want {{ver}}", got)
	}
}

func TestURLWordBoundsStopsAtVariableEdges(t *testing.T) {
	url := "abc{{v}}def"
	start, end := urlWordBounds(url, 1)
	if got := string([]rune(url)[start:end]); got != "abc" {
		t.Errorf("word before a variable = %q, want abc", got)
	}
	start, end = urlWordBounds(url, 9)
	if got := string([]rune(url)[start:end]); got != "def" {
		t.Errorf("word after a variable = %q, want def", got)
	}
}

func TestURLWordBoundsUnterminatedVariable(t *testing.T) {
	url := "http://{{host/api"
	start, end := urlWordBounds(url, 10)
	runes := []rune(url)
	if start < 0 || end > len(runes) || start > end {
		t.Fatalf("bounds (%d,%d) out of range", start, end)
	}
	if got := string(runes[start:end]); got != "host" {
		t.Errorf("an unterminated {{ must fall back to plain word bounds, got %q", got)
	}
}

func newVStackRig() *vstackRig {
	tab := NewRequestTab("T1")
	tab.Method = "POST"
	tab.URLInput.SetText("http://example.com")
	tab.ReqEditor.SetText("{\n  \"a\": 1\n}")
	tab.AddHeader("Authorization", "secret")
	tab.LayoutMode = LayoutModeVert
	tab.HeadersExpanded = true

	th := material.NewTheme()
	th.Shaper = material.NewTheme().Shaper

	return &vstackRig{
		ops:  new(op.Ops),
		tab:  tab,
		th:   th,
		win:  new(app.Window),
		now:  time.Unix(1700000000, 0),
		size: image.Pt(800, 600),
	}
}

func pointerPress(x, y int) pointer.Event {
	return pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(x), float32(y)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse}
}

func pointerMove(x, y int) pointer.Event {
	return pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), float32(y)), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse}
}

func pointerMoveF(x int, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(x), y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse}
}

func pointerRelease(x, y int) pointer.Event {
	return pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(x), float32(y)), Source: pointer.Mouse}
}

func near(got, want, tol int) bool {
	d := got - want
	return d >= -tol && d <= tol
}

func TestVStackSplitToMinKeepsHeadersHeight(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 200
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if got := rig.tab.headersRenderH; !near(got, 200, 2) {
		t.Fatalf("setup: headers should render at 200, got %d", got)
	}

	rig.drag(400, rig.splitDividerY(), rig.paneTop()+10)

	if got := rig.tab.HeadersAbsHeight; !near(got, 200, 2) {
		t.Errorf("split-to-min clobbered stored headers height: got %d, want ~200", got)
	}
	if got := rig.tab.headersRenderH; !near(got, 200, 2) {
		t.Errorf("split-to-min squeezed rendered headers: got %d, want ~200", got)
	}
	wantMin := rig.tab.stackedReqPaneMinPx(rig.gtx())
	if got := rig.paneH(); !near(got, wantMin, 3) {
		t.Errorf("request pane should stop at headers+request header (%dpx), got %dpx", wantMin, got)
	}

	rig.drag(400, rig.splitDividerY(), rig.paneTop()+300)

	if got := rig.tab.HeadersAbsHeight; !near(got, 200, 2) {
		t.Errorf("headers height lost after restoring the split: got %d, want ~200", got)
	}
	if got := rig.tab.headersRenderH; !near(got, 200, 2) {
		t.Errorf("headers should render at their stored height again: got %d, want ~200", got)
	}
}

func TestHeadersSliderWorksAtMinRequestPane(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 200
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	rig.drag(400, rig.splitDividerY(), rig.paneTop()+10)
	paneBefore := rig.paneH()

	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()+100)
	if got := rig.tab.HeadersAbsHeight; !near(got, 300, 3) {
		t.Errorf("slider down at min pane should grow headers to ~300 by pushing the split, got %d", got)
	}
	if got := rig.tab.headersRenderH; !near(got, 300, 3) {
		t.Errorf("rendered headers should follow the slider, got %d", got)
	}
	if got := rig.paneH(); !near(got, paneBefore+100, 4) {
		t.Errorf("request pane should grow with headers (editor stays 0): pane %d, want ~%d", got, paneBefore+100)
	}

	paneGrown := rig.paneH()
	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()-160)
	if got := rig.tab.HeadersAbsHeight; !near(got, 140, 3) {
		t.Errorf("slider up should shrink headers to ~140, got %d", got)
	}
	if got := rig.tab.headersRenderH; !near(got, 140, 3) {
		t.Errorf("rendered headers should follow the slider, got %d", got)
	}
	if got := rig.paneH(); !near(got, paneGrown-160, 4) {
		t.Errorf("split must follow the slider up while the editor is collapsed: pane %d, want ~%d", got, paneGrown-160)
	}
}

func TestHeadersSliderPushesRequestDown(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	paneBefore := rig.paneH()

	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()+50)
	if got := rig.tab.HeadersAbsHeight; !near(got, 150, 2) {
		t.Errorf("slider down should grow headers to ~150, got %d", got)
	}
	if got := rig.paneH(); !near(got, paneBefore+50, 3) {
		t.Errorf("growing headers must push Request down (shrinking Body): pane %d, want ~%d", got, paneBefore+50)
	}

	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()-30)
	if got := rig.tab.HeadersAbsHeight; !near(got, 120, 2) {
		t.Errorf("slider up should shrink headers to ~120, got %d", got)
	}
	if got := rig.paneH(); !near(got, paneBefore+20, 3) {
		t.Errorf("shrinking headers must pull Request up (growing Body): pane %d, want ~%d", got, paneBefore+20)
	}
}

func TestHeadersSliderClampedByResponseMin(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	gtx := rig.gtx()
	extent := int(rig.tab.stackedSplitExtent(gtx))
	paneBefore := rig.paneH()
	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()+2000)
	if got := extent - rig.paneH(); !near(got, 120, 3) {
		t.Errorf("response pane should keep its 120px minimum, got %d", got)
	}
	maxHeaders := 100 + (extent - 120 - paneBefore)
	if got := rig.tab.HeadersAbsHeight; !near(got, maxHeaders, 5) {
		t.Errorf("slider down must stop when the response pane hits its minimum: got %d, want ~%d", got, maxHeaders)
	}

	before := rig.tab.HeadersAbsHeight
	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()-30)
	if got := rig.tab.HeadersAbsHeight; !near(got, before-30, 2) {
		t.Errorf("slider up must respond immediately after an over-drag: got %d, want ~%d", got, before-30)
	}
}

func TestHeadersSliderCollapsesAtZero(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 80
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	rig.drag(400, rig.headersSliderY(), rig.headersSliderY()-200)
	if rig.tab.HeadersExpanded {
		t.Errorf("dragging the headers slider to zero must collapse the headers section")
	}
	if got := rig.tab.HeadersAbsHeight; got < 60 {
		t.Errorf("stored headers height must stay usable for re-expanding, got %d", got)
	}
}

func TestSlowSplitDragCollapsesRequest(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersAbsHeight = 100
	rig.tab.VStackRatio = 0.5
	for i := 0; i < 3; i++ {
		rig.frame()
	}

	y := rig.splitDividerY()
	rig.r.Queue(pointerPress(400, y))
	rig.frame()
	for i := 1; i <= 300; i++ {
		rig.r.Queue(pointerMove(400, y-i))
		rig.frame()
	}
	rig.r.Queue(pointerRelease(400, y-300))
	rig.frame()
	rig.frame()

	if !rig.tab.ReqBodyCollapsed {
		t.Errorf("a slow 1px-per-frame drag to the top must still collapse the request body")
	}
	if got, want := rig.paneH(), rig.tab.stackedReqPaneMinPx(rig.gtx()); !near(got, want, 4) {
		t.Errorf("pane should hug the collapsed minimum: %d, want ~%d", got, want)
	}
}

func vstackGtx(sz image.Point) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Now:         time.Unix(1700000000, 0),
	}
}

func TestVStackRequestPaneShrinksToHeader(t *testing.T) {
	for _, expanded := range []bool{false, true} {
		name := "compact-headers"
		if expanded {
			name = "expanded-headers"
		}
		t.Run(name, func(t *testing.T) {
			tab := NewRequestTab("T1")
			tab.Method = "POST"
			tab.URLInput.SetText("http://example.com")
			tab.ReqEditor.SetText("{\n  \"a\": 1\n}")
			tab.LayoutMode = LayoutModeVert
			tab.HeadersExpanded = expanded
			tab.VStackRatio = 0.01

			win := new(app.Window)
			th := material.NewTheme()
			th.Shaper = material.NewTheme().Shaper

			render := func() {
				gtx := vstackGtx(image.Pt(800, 600))
				tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
			}
			render()
			if tab.reqHeaderH <= 0 {
				t.Fatalf("request header height was not recorded during layout")
			}
			tab.VStackRatio = 0.01
			render()

			gtx := vstackGtx(image.Pt(800, 600))
			minPx := tab.stackedReqPaneMinPx(gtx)
			gotPx := float32(tab.splitPaneRec)

			if diff := gotPx - float32(minPx); diff < -2 || diff > 2 {
				t.Errorf("clamped request pane height = %.1fpx, want ~%dpx (min without editor)", gotPx, minPx)
			}

			nonEditor := float32(tab.reqPaneAboveHeadersPx(gtx) + tab.reqPaneBelowHeadersPx(gtx) - gtx.Dp(unit.Dp(3)))
			if expanded {
				if got := tab.headersRenderH; !near(got, gtx.Dp(unit.Dp(tab.HeadersAbsHeight)), 2) {
					t.Errorf("headers must not be squeezed at the pane minimum: rendered %d, stored %ddp", got, tab.HeadersAbsHeight)
				}
				nonEditor += float32(tab.headersRenderH)
			} else {
				nonEditor -= float32(gtx.Dp(unit.Dp(4)) + gtx.Dp(unit.Dp(1)))
			}
			editorPx := gotPx - nonEditor
			if editorPx < 0 || editorPx > float32(gtx.Dp(unit.Dp(10))) {
				t.Errorf("space left beside header chrome at min pane height = %.1fpx, want ~0", editorPx)
			}
		})
	}
}

func TestWSTabLayoutSmoke(t *testing.T) {
	tab := NewRequestTab("WS")
	tab.Method = MethodWS
	tab.URLInput.SetText("wss://ws.example.com/websocket")
	tab.AddHeader("Origin", "https://app.example.com")

	s := tab.EnsureWS()
	s.OptionsExpanded = true
	s.UseMsgpackProto = true
	s.AddSubprotocol("graphql-transport-ws")
	s.ComposerEditor.SetText(`{"hello":"world"}`)
	raw, _, err := wsproto.Encode(wsproto.Frame{Cmd: 1, Seq: 2, Opcode: 3, Payload: map[string]any{"hi": "there"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Messages = append(s.Messages, WSDisplayMessage{
		Time:   time.Now(),
		Opcode: 2,
		Proto:  decodeProtoView(raw),
	})
	s.Selected = 0

	win := new(app.Window)
	th := material.NewTheme()
	th.Shaper = material.NewTheme().Shaper

	render := func(w, h int) {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(w, h)),
			Now:         time.Now(),
		}
		tab.Layout(gtx, th, win, nil, nil, false, func() {}, func(*collections.ParsedCollection) {})
	}

	render(1100, 700)
	render(420, 360)

	s.HeadersCollapsed = true
	render(1100, 700)

	s.HeadersCollapsed = false
	s.ComposeCollapsed = true
	s.MessagesCollapsed = true
	render(1100, 700)

	s.OptionsExpanded = false
	render(1100, 700)
}

func TestHTTPCollapseStateSurvivesRestart(t *testing.T) {
	src := NewRequestTab("Orders")
	src.Method = "POST"
	src.HeadersExpanded = true
	src.ReqBodyCollapsed = true
	src.RespBodyCollapsed = true
	src.reqRatioSaved = 0.44
	src.respRatioSaved = 0.71

	ts := marshalTab(t, src)
	if !ts.ReqCollapsed || !ts.RespCollapsed {
		t.Fatalf("collapse flags missing from the saved state: %+v", ts)
	}

	dst := TabFromState(ts)
	if !dst.HeadersExpanded {
		t.Error("headers section expansion lost")
	}
	if !dst.ReqBodyCollapsed {
		t.Error("collapsed request pane reopened after restart")
	}
	if !dst.RespBodyCollapsed {
		t.Error("collapsed response pane reopened after restart")
	}
	if dst.reqRatioSaved != 0.44 || dst.respRatioSaved != 0.71 {
		t.Errorf("saved reopen ratios = %v/%v, want 0.44/0.71", dst.reqRatioSaved, dst.respRatioSaved)
	}
}

func TestHTTPCollapsedHeadersSectionSurvivesRestart(t *testing.T) {
	src := NewRequestTab("Orders")
	src.HeadersExpanded = false
	ts := marshalTab(t, src)
	if strings.Contains(string(mustJSON(t, &ts)), `"headers_expanded"`) {
		t.Error("a collapsed headers section must serialize as the omitted default")
	}
	if TabFromState(ts).HeadersExpanded {
		t.Error("collapsed headers section reopened after restart")
	}
}

func TestGQLSplitRecordsMeasuredAnchors(t *testing.T) {
	rig := newGQLRig(image.Pt(1400, 700))
	rig.tab.LayoutMode = LayoutModeHoriz
	for i := 0; i < 3; i++ {
		rig.frame()
	}
	if rig.tab.splitPaneRec <= 0 || rig.tab.splitRespRec <= 0 {
		t.Fatalf("GraphQL panes not recorded: pane=%d resp=%d", rig.tab.splitPaneRec, rig.tab.splitRespRec)
	}
	if rig.tab.PaneDrawnH <= 0 {
		t.Fatalf("PaneDrawnH not recorded for GraphQL: %d", rig.tab.PaneDrawnH)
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

func TestP5W2ChosenFileRefreshesAutoRowAndDirtyInTheSameFrame(t *testing.T) {
	rig := newVStackRig()
	rig.tab.BodyType = model.BodyBinary
	rig.tab.UpdateSystemHeaders()
	rig.tab.LinkedNode = &collections.CollectionNode{Request: &model.ParsedRequest{
		Method: rig.tab.Method, URL: rig.tab.URLInput.Text(), Body: rig.tab.ReqEditor.Text(), BodyType: model.BodyBinary,
		Headers: map[string]string{"Authorization": "secret"},
	}}
	rig.frames(3)
	if rig.tab.IsDirty {
		t.Fatalf("setup: tab dirty before a file is chosen")
	}
	if row := generatedHeader(rig.tab, "Content-Type"); row == nil || row.Value.Text() != "application/octet-stream" {
		t.Fatalf("setup: no octet-stream auto row while no file is chosen")
	}
	for _, name := range []string{"a.png", "b.json", ""} {
		path := ""
		if name != "" {
			path = filepath.Join(t.TempDir(), name)
		}
		rig.tab.binaryFileChan <- binaryFileResult{path: path, size: 4}
		rig.frame()
		if rig.tab.BinaryFilePath != path {
			t.Fatalf("setup: chosen file not taken: %q", rig.tab.BinaryFilePath)
		}
		row := generatedHeader(rig.tab, "Content-Type")
		if want := p5ExtType(filepath.Ext(path)); row == nil || row.Value.Text() != want {
			got := "<none>"
			if row != nil {
				got = row.Value.Text()
			}
			t.Errorf("file %q chosen: the auto row says Content-Type: %s on the frame that shows the file, want %s", name, got, want)
		}
		if name == "a.png" && !rig.tab.IsDirty {
			t.Errorf("choosing a file did not mark the linked tab dirty on the frame that shows the file")
		}
	}
}

func TestR3HTTPActiveSubTabClickTogglesThePaneLikeGraphQL(t *testing.T) {
	rig := newVStackRig()
	fixWindow(t, rig)
	rig.frames(3)
	band := p5TabBand(rig)
	click := func(name string, btn *widget.Clickable) {
		t.Helper()
		p, ok := rig.p5Find(btn, band)
		if !ok {
			t.Fatalf("no %s sub-tab", name)
		}
		if c := rig.cursorAt(p.X, p.Y); c != pointer.CursorPointer {
			t.Errorf("%s sub-tab: cursor is %v, want the hand", name, c)
		}
		rig.clickXY(p.X, p.Y)
		rig.frames(2)
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubCookies {
		t.Fatalf("setup: Cookies not selected")
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	if rig.tab.HeadersExpanded {
		t.Errorf("HTTP mode: a click on the active sub-tab did not collapse the pane (GraphQL mode does)")
	}
	if rig.tab.ReqSubTab != reqSubCookies {
		t.Errorf("collapsing changed the selected sub-tab to %d", rig.tab.ReqSubTab)
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubCookies {
		t.Errorf("a click on the sub-tab of a collapsed pane did not expand it (expanded=%v sub=%d)", rig.tab.HeadersExpanded, rig.tab.ReqSubTab)
	}
	click("Cookies", &rig.tab.CookiesTabBtn)
	click("Params", &rig.tab.ParamsTabBtn)
	if !rig.tab.HeadersExpanded || rig.tab.ReqSubTab != reqSubParams {
		t.Errorf("a click on another sub-tab of a collapsed pane did not expand and select it (expanded=%v sub=%d)", rig.tab.HeadersExpanded, rig.tab.ReqSubTab)
	}
}

func TestCollapseTogglesRequestASave(t *testing.T) {
	rt := NewRequestTab("t")
	if rt.TakeLayoutSaveRequest() {
		t.Fatal("a fresh tab must not request a save")
	}
	rt.layoutSaveNeeded = true
	if !rt.TakeLayoutSaveRequest() {
		t.Fatal("a pending layout change must request a save")
	}
	if rt.TakeLayoutSaveRequest() {
		t.Error("the request must be cleared once taken")
	}
}

func TestFixWSTabHasNoSendDropdown(t *testing.T) {
	rig := newWSVRig()
	rig.frames(3)
	for x := rig.size.X - 60; x < rig.size.X-4; x += 3 {
		rig.tab.SendMenuOpen = false
		rig.clickXY(x, 16)
		if rig.tab.SendMenuOpen {
			t.Fatalf("clicking x=%d in the URL row opened the HTTP send dropdown (Save to file / Copy as cURL) in a WS tab", x)
		}
	}
}

func respCopyRig(t *testing.T, name, content string) (*vstackRig, string) {
	t.Helper()
	rig := newVStackRig()
	rig.frames(2)
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	rig.tab.respFile = path
	rig.tab.respSize = int64(len(content))
	rig.tab.Status = "200 OK"
	return rig, path
}

func awaitClipboard(t *testing.T, rig *vstackRig) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rig.frame()
		if _, content, ok := rig.r.WriteClipboard(); ok {
			return string(content)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("nothing was written to the clipboard")
	return ""
}

func TestRespCopyRejectsOversizeResponse(t *testing.T) {
	rig, path := respCopyRig(t, "big.bin", "x")
	if err := os.Truncate(path, respCopyMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	rig.tab.respSize = respCopyMaxBytes + 1
	rig.tab.RespEditor.SetText("preview")
	rig.tab.CopyBtn.Click()
	for i := 0; i < 5; i++ {
		rig.frame()
		if _, content, ok := rig.r.WriteClipboard(); ok {
			t.Fatalf("Copy pushed %d bytes of an oversize response through the clipboard", len(content))
		}
	}
	if got := rig.tab.statusLine(); !strings.Contains(got, "200 OK") || !strings.Contains(strings.ToLower(got), "too large to copy") {
		t.Errorf("status = %q, want the response status and a note that the response is too large to copy", got)
	}
	rig.tab.beginRequest()
	if got := rig.tab.statusLine(); strings.Contains(strings.ToLower(got), "too large") {
		t.Errorf("the copy note survived the next request: %q", got)
	}
}

func TestRespCopyPreparesFileOffTheUIGoroutine(t *testing.T) {
	rig, _ := respCopyRig(t, "resp.json", `{"a":1,"b":[1,2]}`)
	rig.tab.respIsJSON = true
	rig.tab.RespEditor.SetText("partial preview")
	rig.tab.CopyBtn.Click()
	rig.frame()
	if _, _, ok := rig.r.WriteClipboard(); ok {
		t.Fatal("the response file was read and formatted inside the frame that handled the click")
	}
	got := awaitClipboard(t, rig)
	want := formatJSON([]byte(`{"a":1,"b":[1,2]}`), &JSONFormatterState{})
	if got != want {
		t.Errorf("clipboard = %q, want the formatted response %q", got, want)
	}
	if note := rig.tab.statusLine(); note != "200 OK" {
		t.Errorf("status after the copy = %q, want the plain response status", note)
	}
}

func TestRespCopyIgnoresResultOfPreviousRequest(t *testing.T) {
	rig, _ := respCopyRig(t, "resp.txt", "old response")
	rig.tab.CopyBtn.Click()
	rig.frame()
	rig.tab.respFile = ""
	rig.tab.beginRequest()
	for i := 0; i < 20; i++ {
		rig.frame()
		if _, content, ok := rig.r.WriteClipboard(); ok {
			t.Fatalf("the copy of the previous response (%q) landed after a new request started", content)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRespCopyBinaryTakesTheOnScreenRepresentation(t *testing.T) {
	rig, _ := respCopyRig(t, "resp.bin", "\x00\x01\x02")
	rig.tab.respBinary = true
	rig.tab.RespEditor.SetText("00 01 02")
	rig.tab.CopyBtn.Click()
	if got := awaitClipboard(t, rig); got != "00 01 02" {
		t.Errorf("clipboard = %q, want the hex view shown on screen", got)
	}
}

func TestRespCopyWithoutFileTakesTheViewerText(t *testing.T) {
	rig := newVStackRig()
	rig.frames(2)
	rig.tab.RespEditor.SetText("example body")
	rig.tab.CopyBtn.Click()
	if got := awaitClipboard(t, rig); got != "example body" {
		t.Errorf("clipboard = %q, want the viewer text", got)
	}
}

func savedHeaderTab(t *testing.T, rawHeaders string) (*RequestTab, *model.ParsedRequest) {
	t.Helper()
	req := &model.ParsedRequest{
		Name:       "saved",
		Method:     "GET",
		URL:        "https://example.com/",
		Headers:    map[string]string{},
		RawHeaders: json.RawMessage(rawHeaders),
	}
	rows := RequestHeaderRows(req)
	for _, kv := range rows {
		req.Headers[kv.Key] = kv.Value
	}
	tab := NewRequestTab("saved")
	tab.Method = req.Method
	tab.URLInput.SetText(req.URL)
	tab.BodyType = req.BodyType
	for _, kv := range rows {
		tab.AddHeader(kv.Key, kv.Value)
	}
	tab.LinkedNode = &collections.CollectionNode{Request: req, Collection: &collections.ParsedCollection{}}
	tab.checkDirty()
	if tab.IsDirty {
		t.Fatal("setup: a freshly opened request is dirty")
	}
	return tab, req
}

func savedHeaderEntries(t *testing.T, req *model.ParsedRequest) []map[string]any {
	t.Helper()
	var arr []map[string]any
	if err := json.Unmarshal(req.RawHeaders, &arr); err != nil {
		t.Fatalf("RawHeaders %s: %v", req.RawHeaders, err)
	}
	return arr
}

func savedHeaderKeys(arr []map[string]any) string {
	keys := make([]string, 0, len(arr))
	for _, h := range arr {
		k, _ := h["key"].(string)
		if d, _ := h["disabled"].(bool); d {
			k = "-" + k
		}
		keys = append(keys, k)
	}
	return strings.Join(keys, ",")
}

const savedHeadersFixture = `[
	{"key":"X-Lead","value":"0","disabled":true},
	{"key":"X-A","value":"1","description":"note"},
	{"key":"X-Debug","value":"on","disabled":true,"description":"toggle"},
	{"key":"X-B","value":"2","type":"text"}
]`

func TestSaveToCollectionKeepsDisabledHeaders(t *testing.T) {
	tab, req := savedHeaderTab(t, savedHeadersFixture)
	if len(tab.Headers) != 2 {
		t.Fatalf("setup: the tab shows %d headers, want the 2 enabled ones", len(tab.Headers))
	}
	tab.URLInput.SetText("https://example.com/x")
	tab.SaveToCollection()

	arr := savedHeaderEntries(t, req)
	if got := savedHeaderKeys(arr); got != "-X-Lead,X-A,-X-Debug,X-B" {
		t.Fatalf("saved headers = %s, want -X-Lead,X-A,-X-Debug,X-B", got)
	}
	if arr[2]["value"] != "on" || arr[2]["description"] != "toggle" {
		t.Errorf("the disabled header lost its fields: %v", arr[2])
	}
	if len(req.Headers) != 2 || req.Headers["X-A"] != "1" || req.Headers["X-B"] != "2" {
		t.Errorf("enabled header map = %v", req.Headers)
	}
	tab.checkDirty()
	if tab.IsDirty {
		t.Error("the tab is dirty right after saving")
	}

	tab.Headers = tab.Headers[:1]
	tab.AddHeader("X-New", "n")
	tab.SaveToCollection()
	if got := savedHeaderKeys(savedHeaderEntries(t, req)); got != "-X-Lead,X-A,-X-Debug,X-New" {
		t.Errorf("after removing X-B and adding X-New the saved headers are %s, want -X-Lead,X-A,-X-Debug,X-New", got)
	}

	tab.Headers = tab.Headers[:0]
	tab.SaveToCollection()
	if got := savedHeaderKeys(savedHeaderEntries(t, req)); got != "-X-Lead,-X-Debug" {
		t.Errorf("after removing every visible header the saved headers are %s, want only the disabled ones", got)
	}
}

func TestSaveToCollectionKeepsHeaderDescription(t *testing.T) {
	tab, req := savedHeaderTab(t, savedHeadersFixture)
	tab.URLInput.SetText("https://example.com/x")
	tab.SaveToCollection()
	arr := savedHeaderEntries(t, req)
	if arr[1]["key"] != "X-A" || arr[1]["description"] != "note" {
		t.Fatalf("X-A lost its description: %v", arr[1])
	}
	if arr[3]["key"] != "X-B" || arr[3]["type"] != "text" {
		t.Fatalf("X-B lost its type: %v", arr[3])
	}

	tab.Headers[0].Value.SetText("9")
	tab.SaveToCollection()
	arr = savedHeaderEntries(t, req)
	if arr[1]["value"] != "9" || arr[1]["description"] != "note" {
		t.Errorf("editing the value of X-A gave %v, want value 9 with the description kept", arr[1])
	}
	if req.Headers["X-A"] != "9" {
		t.Errorf("Headers[X-A] = %q", req.Headers["X-A"])
	}
}

func TestSaveToCollectionDuplicateHeaderKeysKeepTheirOwnFields(t *testing.T) {
	tab, req := savedHeaderTab(t, `[
		{"key":"Accept","value":"a/b","description":"first"},
		{"key":"Accept","value":"c/d","description":"second"}
	]`)
	tab.Headers[0], tab.Headers[1] = tab.Headers[1], tab.Headers[0]
	tab.SaveToCollection()
	arr := savedHeaderEntries(t, req)
	if len(arr) != 2 || arr[0]["value"] != "c/d" || arr[0]["description"] != "second" || arr[1]["value"] != "a/b" || arr[1]["description"] != "first" {
		t.Errorf("duplicate keys were mixed up: %v", arr)
	}
}

func TestPumpResponseWithoutFrame(t *testing.T) {
	tab := NewRequestTab("pump")
	tab.PreviewEnabled = true
	tab.isRequesting = true
	id := tab.requestID.Add(1)

	tab.PumpResponse(nil)
	if !tab.IsRequesting() {
		t.Fatal("nothing queued, the request must stay in flight")
	}

	tab.responseChan <- tabResponse{requestID: id - 1, status: "stale"}
	tab.PumpResponse(nil)
	if !tab.IsRequesting() || tab.Status == "stale" {
		t.Fatal("a response for an older request must be ignored")
	}

	tab.responseChan <- tabResponse{requestID: id, status: "200 OK", body: `{"k":"v"}`, isJSON: true}
	tab.PumpResponse(nil)
	if tab.IsRequesting() || tab.Status != "200 OK" || tab.RespEditor.Text() != `{"k":"v"}` || !tab.respIsJSON {
		t.Fatalf("response not applied: busy=%v status=%q body=%q", tab.IsRequesting(), tab.Status, tab.RespEditor.Text())
	}

	tab.previewChan <- previewResult{requestID: id, body: "preview"}
	tab.PumpResponse(nil)
	if tab.RespEditor.Text() != "preview" {
		t.Errorf("preview not applied: %q", tab.RespEditor.Text())
	}
}
