package workspace

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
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

func TestP8RunnerHasWayBackToConfigAndRerunReruns(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(200)
	}))
	defer srv.Close()

	rig := newRunnerRig()
	rig.tab.URLInput.SetText(srv.URL)
	r := rig.tab.EnsureRun()
	r.IterEditor.SetText("2")
	r.WorkEditor.SetText("1")
	rig.frames(2)
	rig.tab.RunnerAction(context.Background(), rig.win, nil)
	waitRunFinished(t, r, 15*time.Second)
	rig.frames(3)

	area := image.Rect(0, rig.paneTop(), rig.size.X, rig.size.Y)
	cfg, ok := rig.hoverBox(&r.ConfigBtn, area, 6, 4)
	if !ok {
		t.Fatalf("finished run: no reachable Configure button in the results view")
	}
	rig.clickXY((cfg.Min.X+cfg.Max.X)/2, (cfg.Min.Y+cfg.Max.Y)/2)
	rig.frames(2)
	if !r.showConfig {
		t.Fatalf("Configure did not bring the configuration form back")
	}
	if r.completed != 2 {
		t.Errorf("going back to the configuration lost the results (completed=%d, want 2)", r.completed)
	}
	if label, _ := rig.tab.runnerSendLabel(); label != "START" {
		t.Errorf("with the configuration shown the action button reads %q, want START", label)
	}
	res, ok := rig.hoverBox(&r.ResultsBtn, area, 6, 4)
	if !ok {
		t.Fatalf("configuration form after a run: no reachable Results button")
	}
	rig.clickXY((res.Min.X+res.Max.X)/2, (res.Min.Y+res.Max.Y)/2)
	rig.frames(2)
	if r.showConfig {
		t.Errorf("Results did not return to the results view")
	}
	if label, _ := rig.tab.runnerSendLabel(); label != "RERUN" {
		t.Errorf("with results shown the action button reads %q, want RERUN", label)
	}
	before := hits
	rig.tab.RunnerAction(context.Background(), rig.win, nil)
	waitRunFinished(t, r, 15*time.Second)
	if hits != before+2 {
		t.Errorf("RERUN sent %d requests, want 2: it must start a new run", hits-before)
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

func TestH19EnterInURLWhileConnectedDoesNotSubmit(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	rig.frames(2)
	rig.focusTag(&rig.tab.URLInput)
	s.setState(WSStateOpen)
	rig.pressKey(key.NameReturn, 0)
	if rig.tab.URLSubmitted {
		t.Errorf("Enter in the URL field of a connected WS tab raised a submit (the app sends the composer on it)")
	}
	s.setState(WSStateClosed)
	rig.pressKey(key.NameReturn, 0)
	if !rig.tab.URLSubmitted {
		t.Errorf("Enter in the URL field of a disconnected WS tab must still connect")
	}
}

func TestH20WSEditorsUseAppShortcuts(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	s.UseMsgpackProto = true
	s.ComposerEditor.SetText("foo.bar")
	rig.frames(3)

	rig.focusTag(&s.ProtoSeqEditor)
	s.ProtoSeqEditor.SetText("12")
	s.ProtoSeqEditor.SetCaret(2, 2)
	rig.frames(2)
	rig.pressKey(key.NameReturn, 0)
	rig.pressKey(key.NameReturn, key.ModShift)
	if got := s.ProtoSeqEditor.Text(); got != "12" {
		t.Errorf("Enter in the single-line seq field changed it to %q", got)
	}

	rig.focusTag(&s.ComposerEditor)
	s.ComposerEditor.SetCaret(7, 7)
	rig.frames(2)
	rig.pressKey(key.NameLeftArrow, key.ModShortcut)
	if caret, _ := s.ComposerEditor.Selection(); caret != 4 {
		t.Errorf("Ctrl+Left in the composer from the end of foo.bar landed at %d, want 4 (the app's word rules)", caret)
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

func TestL7SelectingExampleCancelsRunningRequest(t *testing.T) {
	tab, _ := p3ExampleTab(t)
	cancelled := false
	tab.isRequesting = true
	tab.cancelFn = func() { cancelled = true }
	id := tab.requestID.Load()
	tab.applyExample(nil, 0)
	if !cancelled {
		t.Errorf("selecting an example did not cancel the request in flight")
	}
	if tab.requestID.Load() == id {
		t.Errorf("selecting an example kept the request id: the late response would overwrite the example view")
	}
	cancelled = false
	tab.isRequesting = true
	tab.cancelFn = func() { cancelled = true }
	id = tab.requestID.Load()
	tab.applyExample(nil, -1)
	if !cancelled || tab.requestID.Load() == id {
		t.Errorf("returning to the base request did not cancel/ignore the request in flight (cancelled=%v)", cancelled)
	}
}

func TestL11ParamsWithReservedCharsRoundTrip(t *testing.T) {
	tab := NewRequestTab("t")
	tab.URLInput.SetText("http://example.com/p#frag")
	tab.syncParamsFromURL()
	tab.addParam("q", "a#b&c")
	tab.addParam("k=x", "v")
	tab.syncURLFromParams()
	if got := tab.URLInput.Text(); got != "http://example.com/p?q=a%23b%26c&k%3Dx=v#frag" {
		t.Errorf("URL after adding params = %q", got)
	}
	tab.syncParamsFromURL()
	if len(tab.Params) != 2 {
		t.Fatalf("reparsed %d params, want 2", len(tab.Params))
	}
	if k, v := tab.Params[0].Key.Text(), tab.Params[0].Value.Text(); k != "q" || v != "a#b&c" {
		t.Errorf("param 0 came back as %q=%q, want q=a#b&c", k, v)
	}
	if k, v := tab.Params[1].Key.Text(), tab.Params[1].Value.Text(); k != "k=x" || v != "v" {
		t.Errorf("param 1 came back as %q=%q, want k=x=v", k, v)
	}
}

func TestL12HeaderRowsKeepOrderAndDuplicates(t *testing.T) {
	req := &model.ParsedRequest{
		Headers:    map[string]string{"Zeta": "1", "Alpha": "2", "Set-Thing": "b", "Mid": "3"},
		RawHeaders: json.RawMessage(`[{"key":"Zeta","value":"1"},{"key":"Off","value":"x","disabled":true},{"key":"Alpha","value":"2"},{"key":"Set-Thing","value":"a"},{"key":"Mid","value":"3"},{"key":"Set-Thing","value":"b"}]`),
	}
	want := "Zeta=1,Alpha=2,Set-Thing=a,Mid=3,Set-Thing=b"
	for i := 0; i < 20; i++ {
		var got []string
		for _, kv := range RequestHeaderRows(req) {
			got = append(got, kv.Key+"="+kv.Value)
		}
		if strings.Join(got, ",") != want {
			t.Fatalf("header rows = %v, want %s", got, want)
		}
	}
	noRaw := &model.ParsedRequest{Headers: map[string]string{"b": "2", "a": "1", "c": "3"}}
	var got []string
	for _, kv := range RequestHeaderRows(noRaw) {
		got = append(got, kv.Key)
	}
	if strings.Join(got, ",") != "a,b,c" {
		t.Errorf("without raw headers the rows are %v, want sorted keys", got)
	}

	tab := NewRequestTab("t")
	tab.Examples = []model.ParsedExample{{URL: "http://x", Headers: map[string]string{"h5": "", "h1": "", "h4": "", "h2": "", "h3": "", "h0": "", "h6": "", "h7": ""}}}
	tab.applyExample(nil, 0)
	var keys []string
	for _, h := range tab.Headers {
		if !h.IsGenerated {
			keys = append(keys, h.Key.Text())
		}
	}
	if strings.Join(keys, ",") != "h0,h1,h2,h3,h4,h5,h6,h7" {
		t.Errorf("example header rows = %v, want a stable sorted order", keys)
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

func TestL14DisabledRowsSurviveRestart(t *testing.T) {
	tab := NewRequestTab("t")
	tab.BodyType = model.BodyFormData
	fp := NewFormPart("a", "1", model.FormPartText, "", 0)
	fp.Disabled = true
	tab.FormParts = append(tab.FormParts, fp, NewFormPart("b", "2", model.FormPartText, "", 0))
	ue := NewURLEncodedPart("x", "1")
	ue.Disabled = true
	tab.URLEncoded = append(tab.URLEncoded, ue, NewURLEncodedPart("y", "2"))

	data, err := json.Marshal(persist.AppState{Tabs: []persist.TabState{StateFromTab(tab)}})
	if err != nil {
		t.Fatal(err)
	}
	var back persist.AppState
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	got := TabFromState(back.Tabs[0])
	if len(got.FormParts) != 2 || !got.FormParts[0].Disabled || got.FormParts[1].Disabled {
		t.Errorf("form-data disabled flags after restart: %v, want [true false]", partFlags(got))
	}
	if len(got.URLEncoded) != 2 || !got.URLEncoded[0].Disabled || got.URLEncoded[1].Disabled {
		t.Errorf("urlencoded disabled flags after restart: %v, want [true false]", ueFlags(got))
	}
}

func partFlags(tab *RequestTab) []bool {
	var out []bool
	for _, p := range tab.FormParts {
		out = append(out, p.Disabled)
	}
	return out
}

func ueFlags(tab *RequestTab) []bool {
	var out []bool
	for _, p := range tab.URLEncoded {
		out = append(out, p.Disabled)
	}
	return out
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

func TestC3SendGroupHasNoDeadColumnAndKeepsItsWidth(t *testing.T) {
	rig := newVStackRig()
	rig.frames(3)
	band := image.Rect(rig.size.X-140, 2, rig.size.X, 30)
	send, ok1 := rig.hoverBox(&rig.tab.SendBtn, band, 1, 4)
	arrow, ok2 := rig.hoverBox(&rig.tab.SendMenuBtn, band, 1, 4)
	if !ok1 || !ok2 {
		t.Fatalf("send group not found")
	}
	if dead := rig.hoverCovers(t, 15, send.Min.X, arrow.Max.X, &rig.tab.SendBtn, &rig.tab.SendMenuBtn); dead > 0 {
		t.Errorf("%d px inside the SEND group react to neither SEND nor the arrow", dead)
	}
	group := arrow.Max.X - send.Min.X
	rig.tab.RunOpen = true
	rig.tab.EnsureRun()
	rig.frames(3)
	run, ok := rig.hoverBox(&rig.tab.SendBtn, band, 1, 4)
	if !ok {
		t.Fatalf("START button not found")
	}
	if run.Dx() < group-2 || run.Dx() > group+2 {
		t.Errorf("the action button is %dpx wide in Multiple mode and %dpx in Single mode: the URL field jumps when switching", run.Dx(), group)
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

func TestC13ClickableBodyControlsShowTheHand(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.BodyType = model.BodyFormData
	rig.tab.FormParts = append(rig.tab.FormParts, NewFormPart("k", "v", model.FormPartText, "", 0))
	rig.frames(3)
	area := image.Rect(0, rig.paneTop(), rig.size.X, rig.paneTop()+rig.paneH())
	for name, btn := range map[string]*widget.Clickable{
		"+ Add part":     &rig.tab.AddFormPartBtn,
		"Text/File cell": &rig.tab.FormParts[0].KindBtn,
		"row delete":     &rig.tab.FormParts[0].DelBtn,
		"active sub-tab": &rig.tab.HeadersTabBtn,
	} {
		box, ok := rig.hoverBox(btn, area, 3, 3)
		if !ok {
			t.Errorf("%s not found", name)
			continue
		}
		rig.hoverAt((box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2)
		if c := rig.r.Cursor(); c != pointer.CursorPointer {
			t.Errorf("%s: cursor over it is %v, want the hand", name, c)
		}
	}
}

func TestF4ScrollbarStripOnlyGrabsOnTheThumb(t *testing.T) {
	rig := newVStackRig()
	rig.tab.HeadersExpanded = false
	rig.tab.ReqEditor.SetText(strings.Repeat("line of body text\n", 400))
	rig.frames(4)
	right := rig.size.X - 4 - 1 - 3
	bottom := rig.paneTop() + rig.paneH() - 30
	drag := func(y0, y1 int) {
		rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(right), float32(y0)), Source: pointer.Mouse})
		rig.frame()
		rig.r.Queue(pointerPress(right, y0))
		rig.frame()
		for i := 1; i <= 4; i++ {
			rig.r.Queue(pointerMove(right, y0+(y1-y0)*i/4))
			rig.frame()
		}
		rig.r.Queue(pointerRelease(right, y1))
		rig.frames(2)
	}
	drag(bottom-60, bottom-20)
	if y := rig.tab.ReqEditor.GetScrollY(); y != 0 {
		t.Errorf("dragging in the right strip far below the thumb scrolled the body by %dpx: the whole 10px column is a grab zone over the text", y)
	}
	top := rig.paneTop() + 2*34 + 8
	drag(top, top+40)
	if y := rig.tab.ReqEditor.GetScrollY(); y == 0 {
		t.Errorf("dragging the scroll thumb itself no longer scrolls the body")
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
