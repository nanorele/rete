package flow

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
)

func (rig *canvasRig) appEvent(e event.Event) int {
	rig.r.Queue(e)
	frames := 0
	at, ok := rig.r.WakeupTime()
	for ok && !at.After(time.Now()) && frames < 2 {
		rig.frame()
		frames++
		at, ok = rig.r.WakeupTime()
	}
	return frames
}

func (rig *canvasRig) settle() {
	for i := 0; i < 4; i++ {
		rig.frame()
	}
	rig.r.WakeupTime()
}

func (rig *canvasRig) appClick(pt f32.Point) int {
	rig.appEvent(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.appEvent(pointer.Event{Kind: pointer.Press, Position: pt, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.settle()
	return rig.appEvent(pointer.Event{Kind: pointer.Release, Position: pt, Source: pointer.Mouse})
}

func (rig *canvasRig) clickFrame(pt f32.Point) bool {
	rig.appEvent(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.appEvent(pointer.Event{Kind: pointer.Press, Position: pt, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.settle()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: pt, Source: pointer.Mouse})
	rig.frame()
	at, ok := rig.r.WakeupTime()
	return ok && !at.After(time.Now())
}

func (rig *canvasRig) appKey(name key.Name, mods key.Modifiers) int {
	n := rig.appEvent(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Release})
	return n
}

type screen struct {
	nodes  []input.SemanticNode
	canvas int
}

func (rig *canvasRig) screen() screen {
	return screen{nodes: rig.r.AppendSemantics(nil), canvas: rig.ed.canvasDrawn}
}

func (s screen) parent(n input.SemanticNode) (input.SemanticNode, bool) {
	for _, p := range s.nodes {
		if p.ID == n.ParentID {
			return p, true
		}
	}
	return input.SemanticNode{}, false
}

func (s screen) onCanvas(n input.SemanticNode) bool {
	return n.Desc.Bounds.Min.X < s.canvas
}

func (s screen) panelLabel(txt string) (input.SemanticNode, bool) {
	for _, n := range s.nodes {
		if n.Desc.Label == txt && !s.onCanvas(n) {
			return n, true
		}
	}
	return input.SemanticNode{}, false
}

func (s screen) panelText() []string {
	var out []string
	for _, n := range s.nodes {
		if n.Desc.Label != "" && !s.onCanvas(n) {
			out = append(out, n.Desc.Label)
		}
	}
	return out
}

func (s screen) canvasText() []string {
	var out []string
	for _, n := range s.nodes {
		if n.Desc.Label != "" && s.onCanvas(n) {
			out = append(out, n.Desc.Label)
		}
	}
	return out
}

func (s screen) canvasHas(txt string) bool {
	for _, l := range s.canvasText() {
		if l == txt {
			return true
		}
	}
	return false
}

func (s screen) chip(txt string) (center f32.Point, selected, ok bool) {
	for _, n := range s.nodes {
		if n.Desc.Label != txt || s.onCanvas(n) {
			continue
		}
		p, found := s.parent(n)
		if !found || p.Desc.Gestures&input.ClickGesture == 0 {
			continue
		}
		return rectCenter(p.Desc.Bounds), p.Desc.Selected, true
	}
	return f32.Point{}, false, false
}

func (s screen) selectedChips(among ...string) []string {
	var out []string
	for _, txt := range among {
		if _, sel, ok := s.chip(txt); ok && sel {
			out = append(out, txt)
		}
	}
	return out
}

func (s screen) panelHas(txt string) bool {
	_, ok := s.panelLabel(txt)
	return ok
}

func (s screen) canvasButton(txt string) (f32.Point, bool) {
	for _, n := range s.nodes {
		if n.Desc.Label != txt || !s.onCanvas(n) {
			continue
		}
		p, ok := s.parent(n)
		if !ok || p.Desc.Gestures&input.ClickGesture == 0 {
			continue
		}
		return rectCenter(p.Desc.Bounds.Intersect(n.Desc.Bounds)), true
	}
	return f32.Point{}, false
}

func (s screen) button(txt string, last bool) (f32.Point, bool) {
	var pt f32.Point
	found := false
	for _, n := range s.nodes {
		if n.Desc.Label != txt || s.onCanvas(n) {
			continue
		}
		p, ok := s.parent(n)
		if !ok || p.Desc.Gestures&input.ClickGesture == 0 {
			continue
		}
		pt, found = rectCenter(p.Desc.Bounds.Intersect(n.Desc.Bounds)), true
		if !last {
			break
		}
	}
	return pt, found
}

func (rig *canvasRig) chipClickFrame(t *testing.T, txt string) bool {
	t.Helper()
	pt, _, ok := rig.screen().chip(txt)
	if !ok {
		t.Fatalf("no %q chip on the panel; panel shows %q", txt, rig.screen().panelText())
	}
	return rig.clickFrame(pt)
}

func (rig *canvasRig) followUp(t *testing.T, asked bool) {
	t.Helper()
	if !asked {
		return
	}
	rig.frame()
}

func (rig *canvasRig) selectNode(n *Node) {
	rig.ed.selectOnly(n.ID)
	rig.ed.mode = modeProps
	rig.settle()
}

func (rig *canvasRig) selectEdge(e *Edge) {
	rig.ed.clearSelection()
	rig.ed.selEdgeID = e.ID
	rig.ed.mode = modeProps
	rig.settle()
}

func tallRig(t *testing.T) *canvasRig {
	t.Helper()
	rig := newCanvasRig(t)
	rig.sz = image.Pt(900, 1100)
	rig.host.WinSize = rig.sz
	return rig
}

func selectedRequestRig(t *testing.T) (*canvasRig, *Node) {
	t.Helper()
	rig := tallRig(t)
	n := addNodeTo(rig.ed, KindRequest, 200, 200)
	n.URLEd.SetText("https://x.test/a")
	rig.selectNode(n)
	return rig, n
}

func TestF5MethodChipSwitchesWithoutFurtherInput(t *testing.T) {
	rig, n := selectedRequestRig(t)
	s := rig.screen()
	if got := s.selectedChips(methods...); len(got) != 1 || got[0] != "GET" {
		t.Fatalf("setup: highlighted method chips %v, want [GET]", got)
	}
	if !s.canvasHas("GET https://x.test/a") {
		t.Fatalf("setup: the node card must show the method, canvas shows %q", s.canvasText())
	}

	asked := rig.chipClickFrame(t, "POST")
	if n.Method != "POST" {
		t.Fatalf("the click must set the method, got %q", n.Method)
	}
	if got := rig.screen().selectedChips(methods...); len(got) != 1 || got[0] != "POST" {
		t.Errorf("the click frame still highlights %v, want [POST]", got)
	}
	if !asked {
		t.Errorf("a method change must ask for one more frame: what was laid out before the click may depend on it")
	}
	rig.followUp(t, asked)
	s = rig.screen()
	if got := s.selectedChips(methods...); len(got) != 1 || got[0] != "POST" {
		t.Errorf("after the frames the app gets on its own the highlighted chip is %v, want [POST]", got)
	}
	if !s.canvasHas("POST https://x.test/a") {
		t.Errorf("after the frames the app gets on its own the node card shows %q", strings.Join(s.canvasText(), " | "))
	}
}

func TestF5ChipRowsShowTheirNewStateInTheClickFrame(t *testing.T) {
	type check struct {
		name   string
		setup  func(rig *canvasRig)
		chip   string
		group  []string
		want   []string
		shows  []string
		hidden []string
	}
	reqNode := func(kind NodeKind) func(rig *canvasRig) {
		return func(rig *canvasRig) {
			rig.selectNode(addNodeTo(rig.ed, kind, 200, 200))
		}
	}
	edgeWith := func(c CondKind) func(rig *canvasRig) {
		return func(rig *canvasRig) {
			a := addNodeTo(rig.ed, KindRequest, 100, 100)
			b := addNodeTo(rig.ed, KindRequest, 100, 400)
			e := connect(rig.ed, a, b)
			e.Cond = c
			rig.selectEdge(e)
		}
	}
	auth := []string{"none", "bearer", "basic"}
	body := []string{"raw", "urlencoded", "form", "binary"}
	checks := []check{
		{name: "auth bearer", setup: reqNode(KindRequest), chip: "bearer", group: auth, want: []string{"bearer"}, shows: []string{"token or {{token}}"}},
		{name: "auth basic", setup: reqNode(KindGQLRequest), chip: "basic", group: auth, want: []string{"basic"}, shows: []string{"username", "password"}},
		{name: "body binary", setup: reqNode(KindRequest), chip: "binary", group: body, want: []string{"binary"}, shows: []string{`C:\path\to\file.bin`}, hidden: []string{"{ }"}},
		{name: "body form", setup: reqNode(KindRequest), chip: "form", group: body, want: []string{"form"}, shows: []string{`field=value or file=@C:\path\file.png`}},
		{name: "ws opcode", setup: reqNode(KindWSRequest), chip: "BIN", group: []string{"TEXT", "BIN"}, want: []string{"BIN"}},
		{name: "ws skip tls", setup: reqNode(KindWSRequest), chip: "skip TLS verify", group: []string{"skip TLS verify"}, want: []string{"skip TLS verify"}},
		{name: "ws keep open", setup: reqNode(KindWSRequest), chip: "keep socket open", group: []string{"keep socket open"}, want: []string{"keep socket open"}},
		{name: "ws message opcode", setup: reqNode(KindWSSend), chip: "BIN", group: []string{"TEXT", "BIN"}, want: []string{"BIN"}},
		{name: "ws message close", setup: reqNode(KindWSSend), chip: "close socket after", group: []string{"close socket after"}, want: []string{"close socket after"}},
		{name: "arrow count comparison", setup: edgeWith(CondArrayCount), chip: "<=", group: ops, want: []string{"<="}},
		{name: "arrow value comparison", setup: edgeWith(CondBodyValue), chip: "contains", group: valueOps, want: []string{"contains"}},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			rig := tallRig(t)
			c.setup(rig)
			asked := rig.chipClickFrame(t, c.chip)
			s := rig.screen()
			got := s.selectedChips(c.group...)
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Errorf("the click frame highlights %v, want %v", got, c.want)
			}
			for _, txt := range c.shows {
				if !s.panelHas(txt) {
					t.Errorf("the click frame does not show %q yet", txt)
				}
			}
			for _, txt := range c.hidden {
				if s.panelHas(txt) {
					t.Errorf("the click frame still shows %q", txt)
				}
			}
			if !asked {
				t.Errorf("the change must ask for one more frame")
			}
		})
	}
}

func TestF5ToggleChipSwitchesBackInTheClickFrame(t *testing.T) {
	rig := tallRig(t)
	n := addNodeTo(rig.ed, KindWSRequest, 200, 200)
	n.KeepOpen = true
	rig.selectNode(n)
	if got := rig.screen().selectedChips("keep socket open"); len(got) != 1 {
		t.Fatalf("setup: the toggle must be lit")
	}
	rig.chipClickFrame(t, "keep socket open")
	if n.KeepOpen {
		t.Fatal("the click must switch the option off")
	}
	if got := rig.screen().selectedChips("keep socket open"); len(got) != 0 {
		t.Errorf("the click frame still shows the toggle lit")
	}
}

func TestF5DeleteButtonEmptiesThePanelInTheClickFrame(t *testing.T) {
	const idle = "Select a node or an arrow on the canvas"
	t.Run("node", func(t *testing.T) {
		rig, n := selectedRequestRig(t)
		pt, ok := rig.screen().button("Delete node", false)
		if !ok {
			t.Fatalf("no delete button, panel shows %q", rig.screen().panelText())
		}
		asked := rig.clickFrame(pt)
		if rig.ed.Scenario.NodeByID(n.ID) != nil {
			t.Fatal("the click must delete the node")
		}
		s := rig.screen()
		if !s.panelHas(idle) || s.panelHas("Method") {
			t.Errorf("the click frame still lays out the deleted node's properties: %q", s.panelText())
		}
		if !asked {
			t.Errorf("a delete must ask for one more frame")
		}
	})
	t.Run("arrow", func(t *testing.T) {
		rig := tallRig(t)
		a := addNodeTo(rig.ed, KindRequest, 100, 100)
		b := addNodeTo(rig.ed, KindRequest, 100, 400)
		e := connect(rig.ed, a, b)
		rig.selectEdge(e)
		pt, ok := rig.screen().button("Delete arrow", false)
		if !ok {
			t.Fatalf("no delete button, panel shows %q", rig.screen().panelText())
		}
		rig.clickFrame(pt)
		if rig.ed.Scenario.EdgeByID(e.ID) != nil {
			t.Fatal("the click must delete the arrow")
		}
		s := rig.screen()
		if !s.panelHas(idle) || s.panelHas("Condition") {
			t.Errorf("the click frame still lays out the deleted arrow's properties: %q", s.panelText())
		}
	})
}

func TestF5CanvasPressShowsPropertiesBeforeRelease(t *testing.T) {
	rig := tallRig(t)
	n := addNodeTo(rig.ed, KindRequest, 200, 200)
	rig.settle()
	if rig.screen().panelHas("Method") {
		t.Fatal("setup: nothing is selected yet")
	}
	pt := f32.Pt(n.X+20, n.Y+12)
	rig.appEvent(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	frames := rig.appEvent(pointer.Event{Kind: pointer.Press, Position: pt, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	if rig.ed.selNodeID != n.ID {
		t.Fatalf("the press must select the node")
	}
	if s := rig.screen(); !s.panelHas("Method") {
		t.Errorf("%d frame(s) after the press the panel still shows %q", frames, s.panelText())
	}
}

func TestF5PaletteClickShowsTheNewNodeProperties(t *testing.T) {
	rig := tallRig(t)
	rig.settle()
	var delay image.Rectangle
	for i, it := range rig.ed.paletteItems() {
		if it.kind == KindDelay {
			delay = rig.ed.paletteRects[i]
		}
	}
	if delay.Empty() {
		t.Fatal("no Delay button in the palette")
	}
	frames := rig.appClick(rectCenter(delay))
	sel := rig.ed.selectedNode()
	if sel == nil || sel.Kind != KindDelay {
		t.Fatalf("the palette click must add and select a Delay node")
	}
	s := rig.screen()
	if !s.panelHas("Delay, ms") {
		t.Errorf("%d frame(s) after the click the panel still shows %q", frames, s.panelText())
	}
	if !s.canvasHas("1000 ms") {
		t.Errorf("the new node must be on the canvas, got %q", s.canvasText())
	}
}

func (rig *canvasRig) focusCanvas(t *testing.T) {
	t.Helper()
	rig.ed.wantFocus = true
	rig.settle()
	if !rig.r.Source().Focused(rig.ed) {
		t.Fatal("setup: the canvas must hold the keyboard focus")
	}
}

func TestF5CanvasKeysRefreshThePanelOnKeyDown(t *testing.T) {
	const idle = "Select a node or an arrow on the canvas"
	t.Run("delete", func(t *testing.T) {
		rig, n := selectedRequestRig(t)
		rig.focusCanvas(t)
		frames := rig.appKey(key.NameDeleteForward, 0)
		if rig.ed.Scenario.NodeByID(n.ID) != nil {
			t.Fatal("Delete must remove the node")
		}
		if s := rig.screen(); !s.panelHas(idle) || s.panelHas("Method") {
			t.Errorf("%d frame(s) after key down the panel still shows the deleted node: %q", frames, s.panelText())
		}
	})
	t.Run("undo", func(t *testing.T) {
		rig, n := selectedRequestRig(t)
		rig.ed.pushHistory()
		n.Method = "POST"
		rig.focusCanvas(t)
		if got := rig.screen().selectedChips(methods...); len(got) != 1 || got[0] != "POST" {
			t.Fatalf("setup: highlighted chips %v", got)
		}
		frames := rig.appKey("Z", key.ModShortcut)
		if m := rig.ed.selectedNode().Method; m != "GET" {
			t.Fatalf("undo must bring GET back, got %q", m)
		}
		s := rig.screen()
		if got := s.selectedChips(methods...); len(got) != 1 || got[0] != "GET" {
			t.Errorf("%d frame(s) after key down the panel highlights %v, want [GET]", frames, got)
		}
		if !s.canvasHas("GET https://x.test/a") {
			t.Errorf("the card must show the restored method, got %q", s.canvasText())
		}
		frames = rig.appKey("Y", key.ModShortcut)
		if got := rig.screen().selectedChips(methods...); len(got) != 1 || got[0] != "POST" {
			t.Errorf("%d frame(s) after redo key down the panel highlights %v, want [POST]", frames, got)
		}
	})
	t.Run("select all", func(t *testing.T) {
		rig, _ := selectedRequestRig(t)
		addNodeTo(rig.ed, KindRequest, 200, 500)
		rig.focusCanvas(t)
		frames := rig.appKey("A", key.ModShortcut)
		if s := rig.screen(); !s.panelHas("HTTP Request · 3 selected") {
			t.Errorf("%d frame(s) after key down the panel shows %q", frames, s.panelText())
		}
	})
	t.Run("duplicate", func(t *testing.T) {
		rig, _ := selectedRequestRig(t)
		rig.focusCanvas(t)
		before := len(rig.screen().canvasText())
		frames := rig.appKey("D", key.ModShortcut)
		if len(rig.ed.Scenario.Nodes) != 3 {
			t.Fatalf("Ctrl+D must add a copy, have %d nodes", len(rig.ed.Scenario.Nodes))
		}
		if after := len(rig.screen().canvasText()); after <= before {
			t.Errorf("%d frame(s) after key down the copy is not on the canvas", frames)
		}
	})
}

func TestF5CanvasEnvMenuPickShowsOnChipAndPanel(t *testing.T) {
	rig := tallRig(t)
	rig.host.EnvOptions = manyEnvs(3)
	n := addNodeTo(rig.ed, KindRequest, 200, 300)
	n.EnvID = "e0"
	rig.selectNode(n)
	s := rig.screen()
	if !s.canvasHas("env: Env 0") || !s.panelHas("Env 0") {
		t.Fatalf("setup: chip %q, panel %q", s.canvasText(), s.panelText())
	}
	c0, c1 := rig.ed.envChipRect(n)
	rig.appClick(f32.Pt(c0.X+6, (c0.Y+c1.Y)/2))
	rig.settle()
	if rig.ed.envMenuNodeID != n.ID {
		t.Fatal("setup: the chip click must open its menu")
	}
	item, ok := rig.screen().canvasButton("Env 2")
	if !ok {
		t.Fatalf("setup: no Env 2 row in the chip menu: %q", rig.screen().canvasText())
	}
	frames := rig.appClick(item)
	if n.EnvID != "e2" {
		t.Fatalf("the pick must set the environment, got %q", n.EnvID)
	}
	s = rig.screen()
	if !s.canvasHas("env: Env 2") {
		t.Errorf("%d frame(s) after the pick the chip still shows %q", frames, s.canvasText())
	}
	if !s.panelHas("Env 2") || s.panelHas("Env 0") {
		t.Errorf("%d frame(s) after the pick the panel dropdown still shows %q", frames, s.panelText())
	}
}

func TestF5PanelEnvPickRefreshesMissingVariables(t *testing.T) {
	const warn = "Unknown variables: {{host}}"
	rig := tallRig(t)
	rig.host.EnvOptions = manyEnvs(2)
	rig.host.ActiveEnv = func() map[string]string { return map[string]string{} }
	rig.host.EnvVars = func(id string) map[string]string {
		if id == "e1" {
			return map[string]string{"host": "x.test"}
		}
		return map[string]string{}
	}
	n := addNodeTo(rig.ed, KindRequest, 200, 300)
	n.URLEd.SetText("https://{{host}}/a")
	rig.selectNode(n)
	if s := rig.screen(); !s.panelHas(warn) || n.warnRect.Empty() {
		t.Fatalf("setup: the unknown variable must be flagged, panel %q", s.panelText())
	}
	drop, ok := rig.screen().button("Active environment", false)
	if !ok {
		t.Fatal("setup: no environment dropdown")
	}
	rig.appClick(drop)
	rig.settle()
	item, ok := rig.screen().button("Env 1", false)
	if !ok {
		t.Fatalf("setup: no Env 1 row in the dropdown: %q", rig.screen().panelText())
	}
	frames := rig.appClick(item)
	if n.EnvID != "e1" {
		t.Fatalf("the pick must set the environment, got %q", n.EnvID)
	}
	s := rig.screen()
	if s.panelHas(warn) {
		t.Errorf("%d frame(s) after the pick the panel still warns about a variable the new environment defines", frames)
	}
	if !n.warnRect.Empty() {
		t.Errorf("%d frame(s) after the pick the node card still carries the warning mark", frames)
	}
	if !s.canvasHas("env: Env 1") {
		t.Errorf("the card must show the environment chip, got %q", s.canvasText())
	}
}

func TestF5TypingRefreshesTheRunWarning(t *testing.T) {
	const stale = "empty URL: HTTP Request"
	rig := tallRig(t)
	st := scenarioStart(t, rig.ed)
	n := addNodeTo(rig.ed, KindRequest, 300, 300)
	connect(rig.ed, st, n)
	rig.ed.note = warnNote + "x"
	rig.selectNode(n)
	if s := rig.screen(); !s.panelHas(stale) {
		t.Fatalf("setup: the run warning must list the empty URL, panel %q", s.panelText())
	}
	field, ok := rig.screen().panelLabel("https://example.com/api or {{base_url}}/path")
	if !ok {
		t.Fatal("setup: no URL field")
	}
	rig.appClick(f32.Pt(float32(field.Desc.Bounds.Min.X+20), float32(field.Desc.Bounds.Min.Y+4)))
	rig.settle()
	if !rig.r.Source().Focused(&n.URLEd) {
		t.Fatal("setup: the URL field must take the focus")
	}
	frames := rig.appEvent(key.EditEvent{Text: "h"})
	if n.URLEd.Text() != "h" {
		t.Fatalf("typing must reach the URL field, got %q", n.URLEd.Text())
	}
	s := rig.screen()
	if s.panelHas(stale) {
		t.Errorf("%d frame(s) after the keystroke the status line still says %q", frames, stale)
	}
	if !s.canvasHas("GET h") {
		t.Errorf("the card must show the typed URL, got %q", s.canvasText())
	}
}

func TestF5SetVarNameTypingClearsOtherNodesWarning(t *testing.T) {
	rig := tallRig(t)
	rig.host.ActiveEnv = func() map[string]string { return map[string]string{} }
	req := addNodeTo(rig.ed, KindRequest, 300, 100)
	req.URLEd.SetText("https://x.test/{{t}}")
	sv := addNodeTo(rig.ed, KindSetVar, 300, 400)
	rig.selectNode(sv)
	if req.warnRect.Empty() {
		t.Fatal("setup: {{t}} is unknown, the request card must carry the warning mark")
	}
	field, ok := rig.screen().panelLabel("token")
	if !ok {
		t.Fatalf("setup: no variable name field: %q", rig.screen().panelText())
	}
	rig.appClick(f32.Pt(float32(field.Desc.Bounds.Min.X+20), float32(field.Desc.Bounds.Min.Y+4)))
	rig.settle()
	if !rig.r.Source().Focused(&sv.VarNameEd) {
		t.Fatal("setup: the variable name field must take the focus")
	}
	frames := rig.appEvent(key.EditEvent{Text: "t"})
	if !req.warnRect.Empty() {
		t.Errorf("%d frame(s) after naming the variable the request card still carries the warning mark", frames)
	}
}

func TestF5BlockSaveNoteShowsAtOnce(t *testing.T) {
	rig, _ := selectedRequestRig(t)
	save, ok := rig.screen().button("Save", true)
	if !ok {
		t.Fatal("setup: no block save button")
	}
	frames := rig.appClick(save)
	if !strings.HasPrefix(rig.ed.note, "Block saved") {
		t.Fatalf("the click must save the block, note %q", rig.ed.note)
	}
	if s := rig.screen(); !s.panelHas("Block saved: Block") {
		t.Errorf("%d frame(s) after the click the status line shows %q", frames, s.panelText())
	}
}

func TestF5RunButtonTurnsIntoStopInTheClickFrame(t *testing.T) {
	rig := tallRig(t)
	st := scenarioStart(t, rig.ed)
	d := addNodeTo(rig.ed, KindDelay, 300, 300)
	d.DelayEd.SetText("600000")
	connect(rig.ed, st, d)
	rig.settle()
	run, ok := rig.screen().button("Run scenario", false)
	if !ok {
		t.Fatal("setup: no run button")
	}
	rig.clickFrame(run)
	defer func() {
		rig.ed.Runner.Stop()
		waitRunner(t, rig.ed.Runner)
	}()
	if !rig.ed.Runner.Running() {
		t.Fatal("the click must start the run")
	}
	s := rig.screen()
	if !s.panelHas("Stop") || s.panelHas("Run scenario") {
		t.Errorf("the click frame must already show Stop, panel %q", s.panelText())
	}
	if !s.panelHas("Runs") {
		t.Errorf("the click frame must already show the run history, panel %q", s.panelText())
	}
}

func TestF5HistoryEntryExpandsInTheClickFrame(t *testing.T) {
	rig := tallRig(t)
	rec := &RunRecord{Label: "Run 1 · 10:00:00", Seq: 1, Clock: "10:00:00", Done: true}
	rec.entries = []*RunEntry{{Node: "Login", Detail: "GET https://x.test", Code: 200, Status: "200 OK", OK: true, Body: "hello-body"}}
	rig.ed.Runner.SwapHistory([]*RunRecord{rec})
	rig.ed.mode = modeHistory
	rig.settle()
	row, ok := rig.screen().button("Login", false)
	if !ok {
		t.Fatalf("setup: no history entry, panel %q", rig.screen().panelText())
	}
	rig.clickFrame(row)
	if s := rig.screen(); !s.panelHas("hello-body") {
		t.Errorf("the click frame must already show the response body, panel %q", s.panelText())
	}
	rig.clickFrame(row)
	if s := rig.screen(); s.panelHas("hello-body") {
		t.Errorf("the second click frame must already hide the response body")
	}
}

func TestF5PanelTabsAndBlockMenuSwitchInTheClickFrame(t *testing.T) {
	rig := tallRig(t)
	rig.settle()
	tab, ok := rig.screen().button("History", false)
	if !ok {
		t.Fatal("setup: no History tab")
	}
	rig.clickFrame(tab)
	if s := rig.screen(); !s.panelHas("No runs yet. Press \"Run scenario\".") {
		t.Errorf("the click frame must already show the history, panel %q", s.panelText())
	}
	rig.clickFrame(rectCenter(rig.ed.customRect))
	if !rig.ed.customMenuOpen {
		t.Fatal("the Custom button must open the block menu")
	}
	if s := rig.screen(); !s.canvasHas("No custom widgets yet. Select nodes and save them as a block.") {
		t.Errorf("the click frame must already show the block menu, canvas %q", s.canvasText())
	}
}

func TestF5IdleEditorAsksForNoFrames(t *testing.T) {
	rig, _ := selectedRequestRig(t)
	rig.settle()
	for i := 0; i < 3; i++ {
		rig.frame()
		if at, ok := rig.r.WakeupTime(); ok && !at.After(time.Now()) {
			t.Fatalf("frame %d of an idle editor asked for another frame: the redraw request must follow a change only", i)
		}
	}
}
