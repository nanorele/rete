package mitm

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

func (rig *uiRig) focus(tag event.Tag) {
	gtx := rig.gtx()
	gtx.Execute(key.FocusCmd{Tag: tag})
	rig.s.Layout(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	rig.frame()
}

func (rig *uiRig) sidebarFocus(tag event.Tag) {
	gtx := rig.gtx()
	gtx.Constraints = layout.Exact(image.Pt(300, rig.sz.Y))
	gtx.Execute(key.FocusCmd{Tag: tag})
	rig.s.LayoutSidebar(gtx, rig.host)
	rig.r.Frame(gtx.Ops)
	rig.sidebarFrame()
}

func (rig *uiRig) pressEnter(sidebar bool) {
	rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	if sidebar {
		rig.sidebarFrames(2)
	} else {
		rig.frames(2)
	}
}

func (rig *uiRig) rightClick(x, y float32) {
	rig.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonSecondary, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse})
	rig.frames(2)
}

func (rig *uiRig) sidebarClick300(x, y float32) {
	rig.sidebarClick(300, x, y)
}

func flowByPath(t *testing.T, s *UIState, path string) *Flow {
	t.Helper()
	for _, f := range s.Store.Snapshot() {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("no flow with path %q", path)
	return nil
}

func TestP16_RightClickOpensRowMenuAtPointer(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	x, y := float32(row.bounds.Min.X+30), float32(row.bounds.Min.Y+6)
	rig.rightClick(x, y)
	want := flowByPath(t, rig.s, "/checkout").ID
	if !rig.s.CtxOpen {
		t.Fatal("right-click on a History row did not open the row menu")
	}
	if rig.s.CtxFlowID != want {
		t.Errorf("row menu targets flow %d, want %d", rig.s.CtxFlowID, want)
	}
	if dx, dy := rig.s.CtxPos.X-int(x), rig.s.CtxPos.Y-int(y); dx < -2 || dx > 2 || dy < -2 || dy > 2 {
		t.Errorf("row menu anchored at %v, pointer at (%v,%v)", rig.s.CtxPos, x, y)
	}
	mustLabel(t, rig.labels(), "Copy URL")
}

func TestP16_RightClickOpensWSRowMenu(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.View = ViewWebSockets
	rig.frames(2)
	row := mustLabel(t, rig.labels(), `{"frame":1}`)
	rig.rightClick(float32(row.bounds.Min.X+30), float32(row.bounds.Min.Y+6))
	if _, ok := findLabel(rig.labels(), "Copy message"); !ok {
		t.Fatal("right-click on a WebSocket row opened no menu")
	}
}

func TestP17_CAStatusLineIsNotCutOff(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.pinFont()
	rig.sidebarFrame()
	lay := func(ca *CA) int {
		gtx := rig.gtx()
		gtx.Constraints = layout.Constraints{Max: image.Pt(173, 1<<20)}
		return rig.s.caStatusLine(gtx, ca, false).Size.Y
	}
	short := lay(nil)
	long := lay(&CA{})
	if long <= short {
		t.Errorf("status %q is forced onto one %dpx line in a 173px card and gets cut off", "Generated — not installed in trust store", long)
	}
}

func pngFlow(rig *uiRig) uint64 {
	f := rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "img.example.com", Path: "/image/png", URL: "https://img.example.com/image/png",
		Version: "HTTP/1.1", Status: "200 OK", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "image/png"}},
		RespBody:    []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0xff, 0xfe},
		Started:     time.Unix(1700000000, 0), Ended: time.Unix(1700000001, 0),
	})
	return f.ID
}

func htmlFlow(rig *uiRig) uint64 {
	f := rig.s.Store.Add(&Flow{
		Kind: FlowHTTP, Method: "GET", Host: "www.example.com", Path: "/", URL: "https://www.example.com/",
		Version: "HTTP/1.1", Status: "200 OK", StatusCode: 200,
		ReqHeaders:  [][2]string{{"Accept", "text/html"}},
		RespHeaders: [][2]string{{"Content-Type", "text/html; charset=utf-8"}},
		RespBody:    []byte("<html><body><h1>Hello page</h1></body></html>"),
		Started:     time.Unix(1700000000, 0), Ended: time.Unix(1700000001, 0),
	})
	return f.ID
}

func TestP18_RenderIsOnlyOfferedForHTML(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	rig.s.Selected = pngFlow(rig)
	rig.s.ActTab = 1
	rig.s.RenderMode = 3
	rig.frames(3)
	ls := rig.labels()
	if _, ok := findLabelPrefix(ls, "Rendered HTML"); ok {
		t.Error("an image/png response is shown as \"Rendered HTML\"")
	}
	if _, ok := findLabel(ls, "Render"); ok {
		t.Error("Render is offered for an image/png response")
	}
	if rig.s.BodyViewer != nil && strings.Contains(rig.s.BodyViewer.Text(), "IHDR") && !strings.Contains(rig.s.BodyViewer.Text(), "00000000") {
		t.Errorf("binary bytes are dumped as text: %q", rig.s.BodyViewer.Text())
	}

	rig.s.Selected = htmlFlow(rig)
	rig.frames(3)
	ls = rig.labels()
	mustLabel(t, ls, "Render")
	if _, ok := findLabelPrefix(ls, "Rendered HTML"); !ok {
		t.Error("Render mode is not shown for a text/html response")
	}
}

func TestB7_RenderModeDoesNotLeakIntoRequestTab(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	rig.s.Selected = htmlFlow(rig)
	rig.s.ActTab = 1
	rig.s.RenderMode = 3
	rig.frames(3)
	rig.s.TabReq.Click()
	rig.frames(3)
	if _, ok := findLabelPrefix(rig.labels(), "Rendered HTML"); ok {
		t.Error("the Request tab still shows the rendered response")
	}
	if _, ok := findLabel(rig.labels(), "Accept"); !ok {
		t.Error("the Request tab does not show the request (its headers) after leaving Render")
	}
}

func TestP19_HideStaticUsesContentType(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	pngFlow(rig)
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/bundle", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "application/javascript; charset=utf-8"}}})
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/theme", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "text/css"}}})
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/f", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "font/woff2"}}})
	rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: "a.example.com", Path: "/api/users", StatusCode: 200,
		RespHeaders: [][2]string{{"Content-Type", "application/json"}}})
	rig.s.HideNoiseSw.Value = true
	var left []string
	for _, f := range rig.s.filteredFlows() {
		left = append(left, f.Path)
	}
	if strings.Join(left, ",") != "/api/users" {
		t.Errorf("Hide static left %v, want only /api/users", left)
	}
}

func holdTwo(t *testing.T, rig *uiRig) (a, b *Held, done chan string) {
	t.Helper()
	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	done = make(chan string, 2)
	hold := func(name string) {
		go func() {
			_, drop := rig.s.Proxy.Manual.Hold(&Held{Kind: HeldRequest, Method: "GET", URL: "https://x/" + name, Raw: []byte("GET /" + name + " HTTP/1.1\r\nHost: x\r\n\r\n")})
			if drop {
				done <- name + ":drop"
			} else {
				done <- name + ":forward"
			}
		}()
	}
	hold("a")
	waitQueue(t, rig.s.Proxy.Manual, 1)
	hold("b")
	waitQueue(t, rig.s.Proxy.Manual, 2)
	q := rig.s.Proxy.Manual.Queue()
	return q[0], q[1], done
}

func TestL15_ForwardAndDropOnlyHitTheRenderedMessage(t *testing.T) {
	for _, action := range []string{"forward", "drop"} {
		t.Run(action, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1200, 800))
			rig.pinFont()
			a, _, done := holdTwo(t, rig)
			rig.s.View = ViewIntercept
			rig.frames(3)
			if rig.s.HeldEditorFor != a.ID {
				t.Fatalf("precondition: editor shows %d, want %d", rig.s.HeldEditorFor, a.ID)
			}
			rig.s.Proxy.Manual.Forward(a.ID, nil)
			<-done
			if action == "forward" {
				rig.s.ForwardBtn.Click()
			} else {
				rig.s.DropBtn.Click()
			}
			rig.frame()
			if n := rig.s.Proxy.Manual.Len(); n != 1 {
				select {
				case got := <-done:
					t.Errorf("the click was meant for message a, but it resolved %s, which was never shown", got)
				case <-time.After(time.Second):
					t.Errorf("queue length %d, want 1", n)
				}
			}
		})
	}
}

func TestL16_InspectorFollowsTheVisibleView(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	flows := rig.s.Store.Snapshot()
	rig.s.Selected = flows[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), flows[0].URL)

	rig.s.View = ViewWebSockets
	rig.s.WSSelected = 0
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), flows[0].URL); ok {
		t.Error("WebSockets view: the inspector still shows the History selection")
	}
	rig.s.StatusBanner = ""
	rig.s.InspCopy.Click()
	rig.frames(2)
	if rig.s.StatusBanner != "" {
		t.Errorf("WebSockets view with nothing selected: Copy copied the hidden History flow (%q)", rig.s.StatusBanner)
	}

	rig.s.WSSelected = rig.s.Proxy.WS.Snapshot()[0].ID
	rig.frames(2)
	mustLabel(t, rig.labels(), "https://ws.example.com/socket")

	rig.s.Proxy.Manual.SetOn(true)
	t.Cleanup(func() { rig.s.Proxy.Manual.SetOn(false) })
	go rig.s.Proxy.Manual.Hold(&Held{FlowID: flows[1].ID, Kind: HeldRequest, Method: "POST", URL: "held", Raw: []byte("POST /checkout HTTP/1.1\r\nHost: shop.example.com\r\n\r\n")})
	waitQueue(t, rig.s.Proxy.Manual, 1)
	rig.s.View = ViewIntercept
	rig.frames(3)
	ls := rig.labels()
	mustLabel(t, ls, flows[1].URL)
	if _, ok := findLabel(ls, flows[0].URL); ok {
		t.Error("Intercept view: the inspector still shows the History selection")
	}
}

func manyHeaderFlow(rig *uiRig, host string) uint64 {
	var hdrs [][2]string
	for i := 0; i < 90; i++ {
		hdrs = append(hdrs, [2]string{"X-H-" + strings.Repeat("a", i%4), "v"})
	}
	f := rig.s.Store.Add(&Flow{Kind: FlowHTTP, Method: "GET", Host: host, Path: "/x?a=1", URL: "https://" + host + "/x?a=1",
		ReqHeaders: hdrs, RespHeaders: hdrs, Status: "200 OK", StatusCode: 200,
		Started: time.Unix(1700000000, 0), Ended: time.Unix(1700000001, 0)})
	return f.ID
}

func TestL17_ListScrollResetsWhenAnotherFlowIsSelected(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	a := manyHeaderFlow(rig, "a.example.com")
	b := manyHeaderFlow(rig, "b.example.com")
	rig.s.Selected = a
	rig.s.RenderMode = 1
	rig.s.SecTab = 0
	rig.frames(2)
	rig.s.ReqHeadersList.Position.First = 40
	rig.s.ReqHeadersList.Position.BeforeEnd = true
	rig.frames(2)
	if rig.s.ReqHeadersList.Position.First != 40 {
		t.Fatalf("precondition: headers list at row %d", rig.s.ReqHeadersList.Position.First)
	}
	rig.s.Selected = b
	rig.frames(2)
	if got := rig.s.ReqHeadersList.Position.First; got != 0 {
		t.Errorf("selecting another flow left its Headers list scrolled to row %d", got)
	}
}

func TestL17_WSDetailScrollResetsWhenAnotherMessageIsSelected(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	long := strings.Repeat("line of text\n", 200)
	rig.s.Proxy.WS.Add(&WSMessage{URL: "wss://x/y", Opcode: 1, Payload: []byte(long)})
	rig.s.Proxy.WS.Add(&WSMessage{URL: "wss://x/y", Opcode: 1, Payload: []byte(long)})
	msgs := rig.s.Proxy.WS.Snapshot()
	rig.s.View = ViewWebSockets
	rig.s.WSSelected = msgs[0].ID
	rig.frames(2)
	rig.s.BodyList.Position.First = 50
	rig.s.BodyList.Position.BeforeEnd = true
	rig.frames(2)
	if rig.s.BodyList.Position.First != 50 {
		t.Fatalf("precondition: detail list at row %d", rig.s.BodyList.Position.First)
	}
	rig.s.WSSelected = msgs[1].ID
	rig.frames(2)
	if got := rig.s.BodyList.Position.First; got != 0 {
		t.Errorf("selecting another message left its text scrolled to line %d", got)
	}
}

func TestL23_AddIgnoresEmptyPattern(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.s.SecIRulesOpen, rig.s.SecScopeOpen = true, true
	rig.sidebarFrames(2)

	rig.s.IRuleFieldSel = 0
	rig.s.IRuleValInput.SetText("   ")
	rig.s.IRuleAddBtn.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(rig.s.IRulesActive); len(conds) != 0 {
		t.Errorf("an intercept condition with an empty value was added: %+v", conds)
	}

	rig.s.ScopePatInput.SetText("")
	rig.s.ScopeAddBtn.Click()
	rig.sidebarFrames(2)
	if n := rig.s.Proxy.ScopeR.Len(); n != 0 {
		t.Errorf("a scope rule with an empty pattern was added (%d rules)", n)
	}

	for i, f := range condFields {
		if f == CondScope {
			rig.s.IRuleFieldSel = i
		}
	}
	rig.s.IRuleValInput.SetText("")
	rig.s.IRuleAddBtn.Click()
	rig.sidebarFrames(2)
	if _, conds := rig.s.Proxy.IRules.Snapshot(rig.s.IRulesActive); len(conds) != 1 {
		t.Errorf("the value-less \"in scope\" condition must still be addable, have %d", len(conds))
	}
}

func TestH15_AnnotateFocusesAndEnterSaves(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	id := rig.s.Store.Snapshot()[1].ID
	rig.s.CtxOpen = true
	rig.s.CtxFlowID = id
	rig.frames(1)
	rig.s.CtxAnnotate.Click()
	rig.frames(3)
	if !rig.s.AnnotateOpen {
		t.Fatal("precondition: annotate popup did not open")
	}
	if !rig.gtx().Focused(&rig.s.AnnotateComment) {
		t.Error("the comment field is not focused when the popup opens")
		rig.focus(&rig.s.AnnotateComment)
	}
	rig.s.AnnotateComment.SetText("look at this")
	rig.pressEnter(false)
	if rig.s.AnnotateOpen {
		t.Error("Enter in the comment field did not save and close the popup")
	}
	if f := rig.s.Store.FindByID(id); f == nil || f.Comment != "look at this" {
		t.Errorf("comment not saved: %+v", f)
	}
}

func TestH10_EnterInFilterDoesNotTypeASpace(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.focus(&rig.s.Filter)
	rig.s.Filter.SetText("api")
	rig.s.Filter.SetCaret(3, 3)
	rig.pressEnter(false)
	if got := rig.s.Filter.Text(); got != "api" {
		t.Errorf("Enter in the flow filter changed %q to %q", "api", got)
	}
}

func TestH10_EnterConfirmsClear(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	rig.s.ClearBtn.Click()
	rig.frames(2)
	if !rig.s.ClearConfirmOpen {
		t.Fatal("precondition: confirm did not open")
	}
	rig.pressEnter(false)
	if rig.s.ClearConfirmOpen || rig.s.Store.Len() != 0 {
		t.Errorf("Enter did not confirm \"Clear N flows?\": open=%v flows=%d", rig.s.ClearConfirmOpen, rig.s.Store.Len())
	}
}

func TestH10_EnterAddsInSidebarForms(t *testing.T) {
	cases := []struct {
		name  string
		open  func(*UIState)
		field func(*UIState) *widget.Editor
		text  string
		count func(*UIState) int
	}{
		{"target", func(s *UIState) { s.SecTargetsOpen = true }, func(s *UIState) *widget.Editor { return &s.TargetInput }, "shop.example.com",
			func(s *UIState) int { return s.Proxy.Targets.Len() }},
		{"intercept", func(s *UIState) { s.SecIRulesOpen = true }, func(s *UIState) *widget.Editor { return &s.IRuleValInput }, "api.example.com",
			func(s *UIState) int { _, c := s.Proxy.IRules.Snapshot(s.IRulesActive); return len(c) }},
		{"match-replace", func(s *UIState) { s.SecMROpen = true }, func(s *UIState) *widget.Editor { return &s.MRPatInput }, "X-Debug",
			func(s *UIState) int { return len(s.Proxy.MR.Snapshot()) }},
		{"scope", func(s *UIState) { s.SecScopeOpen = true }, func(s *UIState) *widget.Editor { return &s.ScopePatInput }, "example.com",
			func(s *UIState) int { return s.Proxy.ScopeR.Len() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newUIRig(t, image.Pt(1300, 900))
			rig.pinFont()
			rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, false
			c.open(rig.s)
			rig.sidebarFrames(2)
			ed := c.field(rig.s)
			rig.sidebarFocus(ed)
			ed.SetText(c.text)
			rig.pressEnter(true)
			if got := c.count(rig.s); got != 1 {
				t.Errorf("Enter in the %s form added %d entries, want 1", c.name, got)
			}
		})
	}
}

func TestB1_RuleCheckboxHitAreaIsTheBox(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen, rig.s.SecScopeOpen = false, false, true
	rig.s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: "example"})
	rig.sidebarFrames(2)
	row := mustLabel(t, rig.labels(), "host: example")
	y := float32(row.bounds.Min.Y + 6)
	rig.sidebarClick300(40, y)
	if !rig.s.Proxy.ScopeR.Snapshot()[0].Enabled {
		t.Error("a click 12px to the right of the checkbox glyph toggled the rule")
	}
	rig.sidebarClick300(20, y)
	if rig.s.Proxy.ScopeR.Snapshot()[0].Enabled {
		t.Error("a click on the checkbox itself did not toggle the rule")
	}
}

func TestB4_DisabledExportDoesNotReact(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrames(2)
	if rig.s.Proxy.CA() != nil {
		t.Skip("a CA is present")
	}
	l := mustLabel(t, rig.labels(), "Export PEM")
	rig.sidebarClick300(float32(l.bounds.Min.X+l.bounds.Dx()/2), float32(l.bounds.Min.Y+5))
	if rig.s.CABanner != "" {
		t.Errorf("the greyed-out Export PEM button reacted to a click: %q", rig.s.CABanner)
	}
}

func TestB14_SwitchLabelsToggle(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen, rig.s.SecMROpen = false, false, true
	rig.sidebarFrames(2)
	l := mustLabel(t, rig.labels(), "regex")
	rig.sidebarClick300(float32(l.bounds.Min.X+6), float32(l.bounds.Min.Y+5))
	if !rig.s.MRRegexSw.Value {
		t.Error("clicking the \"regex\" label did not toggle its switch")
	}

	rig2 := newUIRig(t, image.Pt(1300, 800))
	rig2.pinFont()
	rig2.s.View = ViewIntercept
	rig2.frames(2)
	l = mustLabel(t, rig2.labels(), "intercept responses")
	rig2.click(float32(l.bounds.Min.X+10), float32(l.bounds.Min.Y+5))
	if !rig2.s.InterceptRespSw.Value {
		t.Error("clicking the \"intercept responses\" label did not toggle its switch")
	}
}

func TestB11_ModeChipGapBelongsToNoChip(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	rig.s.Selected = htmlFlow(rig)
	rig.s.RenderMode = 2
	rig.frames(2)
	raw := mustLabel(t, rig.labels(), "Raw")
	edge := raw.bounds.Min.X + textWidth(rig.host.Theme, unit.Sp(11), "Raw", false) + 8
	rig.click(float32(edge+2), float32(raw.bounds.Min.Y+5))
	if rig.s.RenderMode != 2 {
		t.Errorf("a click in the gap after the Raw chip switched the mode to %d", rig.s.RenderMode)
	}
}

func TestB11_TargetRowExpandsFromItsStatusLine(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTLSOpen = false
	rig.s.Proxy.Targets.Add(&Target{Domain: "shop.example.com"})
	rig.sidebarFrames(2)
	l, ok := findLabelPrefix(rig.labels(), "waiting ·")
	if !ok {
		t.Fatal("target status line not on screen")
	}
	rig.sidebarClick300(float32(l.bounds.Min.X+20), float32(l.bounds.Min.Y+5))
	if !rig.s.TargetRows["shop.example.com"].Expanded {
		t.Error("clicking a target's status line did not expand the row; only the domain text does")
	}
}

func TestB12_RowHoverReachesThePaneEdge(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.frames(2)
	row := mustLabel(t, rig.labels(), "shop.example.com/checkout")
	rig.move(float32(rig.s.LeftDrawn-4), float32(row.bounds.Min.Y+6))
	rig.frames(2)
	if c := rig.s.RowClicks[1]; c == nil || !c.Hovered() {
		t.Error("the last 10px of a History row are a dead strip: the row is not hovered there")
	}
}

func TestB18_PendingSaveSchedulesOneWakeup(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.frames(2)
	rig.s.MarkDirty()
	rig.frame()
	at, ok := rig.r.WakeupTime()
	if !ok {
		t.Fatal("a pending config save does not schedule a frame through the frame clock (it arms a new timer every frame)")
	}
	if d := at.Sub(rig.now); d <= 0 || d > 700*time.Millisecond {
		t.Errorf("wakeup scheduled %v ahead, want about half a second", d)
	}
}

func TestB19_ControlsWithoutEffectAreNotOffered(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.View = ViewWebSockets
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), "Hide static"); ok {
		t.Error("\"Hide static\" is shown in the WebSockets view where it filters nothing")
	}
	rig.s.View = ViewHistory
	for _, f := range rig.s.Store.Snapshot() {
		if f.Kind == FlowTunnel {
			rig.s.Selected = f.ID
		}
	}
	rig.frames(2)
	ls := rig.labels()
	mustLabel(t, ls, "Hide static")
	for _, tab := range []string{"Request", "Response"} {
		if _, ok := findLabel(ls, tab); ok {
			t.Errorf("the %s tab is offered for a CONNECT tunnel, where it changes nothing", tab)
		}
	}
}

func TestB19_BindAddressLooksReadOnlyWhileRunning(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.s.BindAddr.SetText("127.0.0.1:0")
	rig.frames(2)
	if err := rig.s.Proxy.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	rig.frames(2)
	if _, ok := findLabel(rig.labels(), rig.s.Proxy.Addr()); !ok {
		t.Error("while the proxy runs the Bind field is still drawn as an editable field instead of the address it listens on")
	}
}

func TestB5B6_ClickableBarsShowTheHandCursor(t *testing.T) {
	rig := newUIRig(t, image.Pt(1400, 800))
	rig.pinFont()
	seedFlows(rig.s)
	rig.s.Selected = rig.s.Store.Snapshot()[0].ID
	rig.frames(2)
	for _, name := range []string{"History", "Response", "Headers"} {
		rig.s.RenderMode = 1
		rig.frames(1)
		l := mustLabel(t, rig.labels(), name)
		rig.move(float32(l.bounds.Min.X+4), float32(l.bounds.Min.Y+5))
		rig.frames(1)
		if got := rig.r.Cursor(); got != pointer.CursorPointer {
			t.Errorf("%q: cursor is %v over a clickable tab, want the hand", name, got)
		}
	}
}

func TestB4_DisabledRemoveCADoesNothing(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrames(2)
	rig.s.RemoveCABtn.Click()
	rig.sidebarFrames(2)
	waitCAIdle(t, rig)
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("Remove is drawn disabled (nothing installed) but its handler ran: %v", calls)
	}

	testTrustByCN.Store(true)
	rig.sidebarFrames(2)
	rig.s.RemoveCABtn.Click()
	rig.sidebarFrames(2)
	waitCAIdle(t, rig)
	if got := strings.Join(trustCalls(), ","); got != "remove" {
		t.Errorf("an enabled Remove must still run once, calls = %q", got)
	}
}

func TestB4_CAButtonsIgnoreClicksWhileAJobRuns(t *testing.T) {
	resetTrustFakes()
	t.Cleanup(resetTrustFakes)
	testAdmin.Store(true)
	testTrustByCN.Store(true)
	rig := newUIRig(t, image.Pt(1300, 900))
	rig.pinFont()
	rig.s.SecTargetsOpen, rig.s.SecTLSOpen = false, true
	rig.sidebarFrames(2)
	block := make(chan struct{})
	if !rig.s.startCAJob("Working…", func() caJobResult { <-block; return caJobResult{banner: "done"} }) {
		t.Fatal("precondition: job did not start")
	}
	rig.sidebarFrames(1)
	rig.s.RemoveCABtn.Click()
	rig.s.InstallCABtn.Click()
	rig.s.GenCABtn.Click()
	rig.sidebarFrames(2)
	close(block)
	waitCAIdle(t, rig)
	if calls := trustCalls(); len(calls) != 0 {
		t.Errorf("clicks during a running CA job reached the trust store: %v", calls)
	}
	if rig.s.Proxy.CA() != nil {
		t.Error("a Generate click during a running CA job was queued and executed")
	}
	if rig.s.CABanner != "done" {
		t.Errorf("banner = %q, want the running job's own result", rig.s.CABanner)
	}
}

func TestP17_StatusStripSchedulesItsOwnExpiry(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.s.StatusBanner = "Copied to clipboard"
	rig.frame()
	at, ok := rig.r.WakeupTime()
	if !ok {
		t.Fatal("a non-error status message schedules no frame for its own expiry")
	}
	if d := at.Sub(rig.now); d <= 0 || d > statusTTL+time.Second {
		t.Errorf("expiry frame scheduled %v ahead, want about %v", d, statusTTL)
	}
	rig.now = rig.now.Add(statusTTL + time.Second)
	rig.frames(2)
	if rig.s.StatusBanner != "" {
		t.Errorf("status message %q did not expire", rig.s.StatusBanner)
	}
}

func TestB11_FilterBoxFocusesFromItsIconAndPadding(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	hint := mustLabel(t, rig.labels(), "filter flows…")
	rig.click(float32(hint.bounds.Min.X-12), float32(hint.bounds.Min.Y+4))
	if !rig.gtx().Focused(&rig.s.Filter) {
		t.Error("clicking the magnifier zone of the filter box does not focus the filter")
	}
}

func TestH20_FilterUsesAppWordRules(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.pinFont()
	rig.frames(2)
	rig.focus(&rig.s.Filter)
	rig.s.Filter.SetText("alpha beta-gamma")
	rig.s.Filter.SetCaret(16, 16)
	rig.r.Queue(key.Event{Name: key.NameDeleteBackward, Modifiers: key.ModShortcut, State: key.Press})
	rig.frames(2)
	if got := rig.s.Filter.Text(); got != "alpha beta-" {
		t.Errorf("Ctrl+Backspace in the filter left %q, want %q", got, "alpha beta-")
	}
}
