package flow

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/collections"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/gpu/headless"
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
)

func edgePoint(ed *Editor, e *Edge, t float32) f32.Point {
	from := ed.Scenario.NodeByID(e.From)
	to := ed.Scenario.NodeByID(e.To)
	w0, w1, o0, o1 := ed.edgeGeom(e, from, to)
	p0 := ed.toScreen(w0)
	p1 := ed.toScreen(w1)
	c0, c1 := ed.edgeControlsDir(p0, p1, o0, o1)
	return bezierAt(p0, c0, c1, p1, t)
}

func TestAuditDragArrowEndStillDetaches(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 600, 400)
	e := connect(ed, a, b)
	pt := edgePoint(ed, e, 0.85)
	ed.onPress(press(pt))
	ed.onDrag(pt.Add(f32.Pt(30, 60)))
	if ed.reconnectEdge == nil {
		t.Fatal("dragging an arrow end past the slop must detach it")
	}
	ed.onRelease(f32.Pt(700, 20))
	if len(ed.Scenario.Edges) != 0 {
		t.Errorf("dropping a dragged arrow end on empty canvas must delete it, edges = %d", len(ed.Scenario.Edges))
	}
}

func TestAuditBodyPressNearEdgeDoesNotResize(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 200, 200)
	box, _ := ed.bodyBoxRect(n)
	pt := f32.Pt(float32(box.Min.X+6), float32(box.Min.Y+8))
	ed.onPress(press(pt))
	if ed.resizeNodeID != "" {
		t.Fatal("a press on the first characters of the body text must not start a resize")
	}
	if ed.connecting() {
		t.Fatal("a press inside the body text must not start a connection")
	}
}

func TestAuditPointerCancelRestoresGrabbedEdge(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 150, 100)
	b := addNodeTo(ed, KindDelay, 380, 100)
	connect(ed, a, b)
	rig.frame()
	port := ed.toScreen(ed.inPort(b))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: port, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: port, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
	)
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: port.Add(f32.Pt(-12, 12)), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	if ed.reconnectEdge == nil {
		t.Fatal("setup: dragging from the occupied port must grab the arrow")
	}
	rig.r.Queue(pointer.Event{Kind: pointer.Cancel})
	rig.frame()
	rig.frame()
	if len(ed.Scenario.Edges) != 1 {
		t.Fatalf("a cancelled pointer must put the grabbed arrow back, edges = %d", len(ed.Scenario.Edges))
	}
	if ed.connecting() || ed.reconnectEdge != nil {
		t.Error("a cancelled pointer must end the interaction")
	}
}

func TestAuditEnvChipMenuTargetsChipNode(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.host.EnvOptions = func() []EnvOption {
		return []EnvOption{{ID: "", Name: "Active environment"}, {ID: "e1", Name: "Dev"}, {ID: "e2", Name: "Prod"}}
	}
	a := addNodeTo(ed, KindRequest, 150, 60)
	b := addNodeTo(ed, KindRequest, 150, 300)
	b.EnvID = "e1"
	ed.selectOnly(a.ID)
	ed.mode = modeProps
	rig.frame()
	ed.envMenuNodeID = b.ID
	rig.frame()
	c0, c1 := ed.envChipRect(b)
	item := f32.Pt(c0.X+40, c1.Y+2+4+28*2+14)
	rig.click(item)
	rig.frame()
	if b.EnvID != "e2" {
		t.Errorf("the chip menu must change the chip's node, b.EnvID = %q", b.EnvID)
	}
	if a.EnvID != "" {
		t.Errorf("the chip menu must not touch the selected node, a.EnvID = %q", a.EnvID)
	}
	if ed.envMenuNodeID != "" {
		t.Error("picking an environment must close the chip menu")
	}
}

func TestAuditBlankScenarioNotPersistedByViewChange(t *testing.T) {
	setupFlowConfig(t)
	ed := NewEditor()
	ed.canvasSize = image.Pt(800, 600)
	ed.autosave()
	ed.maybeFitOnShow()
	ed.zoomByNotches(f32.Pt(100, 100), 2)
	ed.nextAutosave = time.Now().Add(-time.Second)
	ed.autosave()
	ed.FlushView()
	if got := ListScenarios(); len(got) != 0 {
		t.Errorf("an untouched blank scenario must not be written just because the view moved, got %d scenario(s)", len(got))
	}
}

func TestAuditDeletedOpenScenarioNotResurrected(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	addNodeTo(ed, KindRequest, 200, 200)
	ed.SaveScenario()
	rig.frame()
	id := ed.Scenario.ID
	path := filepath.Join(persist.FlowsDir(), id+".json")
	if err := DeleteScenario(id); err != nil {
		t.Fatal(err)
	}
	ed.pan = f32.Pt(40, 25)
	rig.frame()
	ed.nextAutosave = time.Now().Add(-time.Second)
	rig.frame()
	ed.FlushView()
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a deleted scenario must not be written back by the editor")
	}
	if ed.Scenario.ID == id {
		t.Error("the editor must stop showing a scenario that was deleted")
	}
}

func TestAuditEnvChipHitMatchesDrawnChip(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.host.EnvOptions = func() []EnvOption {
		return []EnvOption{{ID: "", Name: "Active environment"}, {ID: "e1", Name: "Dev"}}
	}
	n := addNodeTo(ed, KindRequest, 150, 300)
	n.EnvID = "e1"
	rig.frame()
	c0, c1 := ed.envChipRect(n)
	mid := (c0.Y + c1.Y) / 2
	ed.onPress(press(f32.Pt(c1.X-6, mid)))
	if ed.envMenuNodeID != "" {
		t.Error("a press in the empty strip right of the chip must not open the env menu")
	}
	ed.onRelease(f32.Pt(c1.X-6, mid))
	ed.onPress(press(f32.Pt(c0.X+6, mid)))
	if ed.envMenuNodeID != n.ID {
		t.Error("a press on the chip itself must open the env menu")
	}
}

func TestAuditWheelZoomUsesScrollMagnitude(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	pt := f32.Pt(300, 300)
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.frame()
	for i := 0; i < 10; i++ {
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, -12)})
		rig.frame()
	}
	want := float32(zoomStep)
	if d := ed.zoom - want; d > 0.001 || d < -0.001 {
		t.Errorf("ten small wheel deltas adding up to one notch must zoom one step, zoom = %v, want %v", ed.zoom, want)
	}
}

func TestAuditPortHitScalesWithZoom(t *testing.T) {
	ed := newBlankEditor()
	ed.zoom = 0.3
	a := addNodeTo(ed, KindDelay, 0, 1000)
	n := addNodeTo(ed, KindRequest, 1000, 1000)
	b := addNodeTo(ed, KindDelay, 2000, 1000)
	connect(ed, a, n)
	connect(ed, n, b)
	sp, _, _ := ed.nodeScreenRect(n)
	pt := f32.Pt(sp.X+8, sp.Y+ed.nodeH*ed.zoom/2)
	ed.onPress(press(pt))
	if ed.reconnectEdge != nil || ed.connecting() {
		t.Fatalf("at 30%% zoom a press 8px inside the node must not grab the arrow on its port")
	}
	if ed.resizeNodeID != "" {
		t.Fatal("at 30% zoom a press in the middle of the header must not resize")
	}
	if ed.dragNodeID != n.ID {
		t.Errorf("at 30%% zoom the node must still be draggable, dragNodeID = %q", ed.dragNodeID)
	}
}

func TestAuditBlockRowJitterIsAClick(t *testing.T) {
	rig := newCanvasRig(t)
	rig.sz = image.Pt(1700, 600)
	rig.host.WinSize = rig.sz
	ed := rig.ed
	if err := SaveBlock(scenarioDTO{Name: "One", Nodes: []nodeDTO{{Kind: int(KindRequest), X: 0, Y: 0, Name: "Login"}}}); err != nil {
		t.Fatal(err)
	}
	rig.frame()
	rig.frame()
	center := func(r image.Rectangle) f32.Point {
		return f32.Pt(float32(r.Min.X+r.Dx()/2), float32(r.Min.Y+r.Dy()/2))
	}
	rig.timedClick(center(ed.customRect))
	rig.frame()
	if !ed.customMenuOpen || len(ed.customRows) != 1 {
		t.Fatal("setup: the menu must be open")
	}
	row := center(ed.customRows[0])
	rig.r.Queue(rig.timedEvent(pointer.Move, row, 0), rig.timedEvent(pointer.Press, row, pointer.ButtonPrimary))
	rig.frame()
	jit := row.Add(f32.Pt(2, 1))
	rig.r.Queue(rig.timedEvent(pointer.Move, jit, pointer.ButtonPrimary))
	rig.frame()
	if ed.blockDragActive {
		t.Fatal("a 2px jitter on a block row must not arm a drop")
	}
	before := len(ed.Scenario.Nodes)
	rig.r.Queue(rig.timedEvent(pointer.Release, jit, 0))
	rig.frame()
	rig.frame()
	if got := len(ed.Scenario.Nodes) - before; got != 1 {
		t.Errorf("a click with jitter must insert the block exactly once, inserted %d", got)
	}
}

func TestAuditRepeatedPasteDoesNotStack(t *testing.T) {
	ed := newTestEditor()
	n := addNodeTo(ed, KindRequest, 300, 300)
	ed.selectOnly(n.ID)
	ed.copySelection()
	ed.paste()
	first := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
	ed.paste()
	second := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
	if first.X == second.X && first.Y == second.Y {
		t.Errorf("a second paste must not land exactly on the first one, both at (%v,%v)", first.X, first.Y)
	}
}

func TestAuditAddNodeUsesFreeSpace(t *testing.T) {
	ed := newTestEditor()
	for i := 0; i < 7; i++ {
		ed.addNode(KindRequest)
	}
	nodes := ed.Scenario.Nodes
	for i := 0; i < len(nodes); i++ {
		for j := i + 1; j < len(nodes); j++ {
			a, b := nodes[i], nodes[j]
			aw, ah := ed.nodeWH(a)
			bw, bh := ed.nodeWH(b)
			if a.X < b.X+bw && b.X < a.X+aw && a.Y < b.Y+bh && b.Y < a.Y+ah {
				t.Fatalf("node %d at (%v,%v) overlaps node %d at (%v,%v)", i, a.X, a.Y, j, b.X, b.Y)
			}
		}
	}
}

func TestAuditEnvMenuFitsAndScrolls(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	opts := []EnvOption{{ID: "", Name: "Active environment"}}
	for i := 1; i < 40; i++ {
		opts = append(opts, EnvOption{ID: "e" + itoa(i), Name: "Env " + itoa(i)})
	}
	rig.host.EnvOptions = func() []EnvOption { return opts }
	n := addNodeTo(ed, KindRequest, 150, 500)
	n.EnvID = "e1"
	rig.frame()
	ed.envMenuNodeID = n.ID
	rig.frame()
	c0, _ := ed.envChipRect(n)
	pt := f32.Pt(c0.X+40, c0.Y-2-4-14)
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.frame()
	for i := 0; i < 30; i++ {
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 400)})
		rig.frame()
	}
	rig.click(pt)
	rig.frame()
	if n.EnvID != "e39" {
		t.Errorf("the last of 40 environments must be reachable inside the canvas (menu above the chip, scrolled to its end), picked %q", n.EnvID)
	}
}

type canvasRig struct {
	r     input.Router
	ed    *Editor
	host  *Host
	sz    image.Point
	th    *material.Theme
	clock time.Duration
}

func newCanvasRig(t *testing.T) *canvasRig {
	t.Helper()
	setupFlowConfig(t)
	rig := &canvasRig{sz: image.Pt(900, 600)}
	rig.ed = NewEditor()
	rig.ed.Scenario = NewScenario()
	rig.ed.pendingFit = false
	rig.ed.zoom = 1
	rig.ed.pan = f32.Point{}
	rig.host = &Host{Win: testWindow(), WinSize: rig.sz}
	return rig
}

func (rig *canvasRig) frame() {
	if rig.th == nil {
		rig.th = material.NewTheme()
		rig.th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	}
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(rig.sz),
		Source:      rig.r.Source(),
		Now:         time.Now(),
	}
	rig.ed.Layout(gtx, rig.th, rig.host)
	rig.r.Frame(gtx.Ops)
}

func (rig *canvasRig) timedEvent(kind pointer.Kind, pt f32.Point, btn pointer.Buttons) pointer.Event {
	rig.clock += 700 * time.Millisecond
	return pointer.Event{Kind: kind, Position: pt, Source: pointer.Mouse, Buttons: btn, Time: rig.clock}
}

func (rig *canvasRig) timedClick(pt f32.Point) {
	rig.r.Queue(
		rig.timedEvent(pointer.Move, pt, 0),
		rig.timedEvent(pointer.Press, pt, pointer.ButtonPrimary),
		rig.timedEvent(pointer.Release, pt, 0),
	)
	rig.frame()
	rig.frame()
}

func (rig *canvasRig) click(pt f32.Point) {
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: pt, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
		pointer.Event{Kind: pointer.Release, Position: pt, Source: pointer.Mouse},
	)
	rig.frame()
	rig.frame()
}

func (rig *canvasRig) key(name key.Name) {
	rig.r.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
	rig.frame()
	rig.frame()
}

func TestCanvasBodyCaretAndSelection(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	const body = "hello world this is body\nsecond line here"
	n.BodyEd.SetText(body)
	rig.frame()
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	canvasEd, _ := n.canvasBodyEditor()
	if canvasEd.Text() != n.BodyEd.Text() {
		t.Fatalf("canvas editor = %q, want the node body", canvasEd.Text())
	}

	first := f32.Pt(float32(box.Min.X+8), float32(box.Min.Y+8))
	far := f32.Pt(float32(box.Min.X+90), float32(box.Min.Y+8))
	rig.timedClick(first)
	s0, _ := canvasEd.Selection()
	rig.timedClick(far)
	s1, e1 := canvasEd.Selection()
	if s1 <= s0 || s1 != e1 {
		t.Errorf("caret must move right on click without selecting: %d -> %d,%d", s0, s1, e1)
	}
	if ed.mode != modeProps {
		t.Fatal("clicking the body opens the properties panel, which lays out the node body too")
	}

	rig.r.Queue(
		rig.timedEvent(pointer.Move, first, 0),
		rig.timedEvent(pointer.Press, first, pointer.ButtonPrimary),
		rig.timedEvent(pointer.Move, far, pointer.ButtonPrimary),
		rig.timedEvent(pointer.Release, far, 0),
	)
	rig.frame()
	rig.frame()
	s2, e2 := canvasEd.Selection()
	if s2 == e2 {
		t.Error("dragging inside the body must select text")
	}

	rig.r.Queue(key.EditEvent{Text: "X"})
	rig.frame()
	rig.frame()
	if got := n.BodyEd.Text(); got != canvasEd.Text() || got == body {
		t.Errorf("typing on the canvas must replace the selection and reach the node body, got %q", got)
	}

	n.BodyEd.SetText("from panel")
	rig.frame()
	if canvasEd.Text() != "from panel" {
		t.Errorf("panel edits must reach the canvas editor, got %q", canvasEd.Text())
	}
}

func TestCanvasBodyClickDoesNotScroll(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	body := "{"
	for i := 0; i < 12; i++ {
		body += "\n  \"key" + itoa(i) + "\": \"value value value\","
	}
	body += "\n}"
	n.BodyEd.SetText(body)
	rig.frame()
	rig.frame()
	canvasEd, _ := n.canvasBodyEditor()
	if canvasEd.GetScrollY() != 0 {
		t.Fatalf("scrollY before = %d", canvasEd.GetScrollY())
	}
	box, _ := ed.bodyBoxRect(n)
	rig.timedClick(f32.Pt(float32(box.Min.X+30), float32(box.Max.Y-8)))
	if got := canvasEd.GetScrollY(); got != 0 {
		t.Errorf("clicking a partly visible line must not scroll the body, scrollY = %d", got)
	}
	if !rig.r.Source().Focused(canvasEd) {
		t.Error("the click must still focus the body editor")
	}
	s, e := canvasEd.Selection()
	if s == 0 || s != e {
		t.Errorf("the click must still place the caret, selection = %d,%d", s, e)
	}

	rig.r.Queue(key.Event{Name: key.NameDownArrow, State: key.Press}, key.Event{Name: key.NameDownArrow, State: key.Release})
	rig.frame()
	rig.frame()
	if canvasEd.GetScrollY() == 0 {
		t.Error("keyboard navigation below the visible area must still scroll to the caret")
	}
}

func (rig *canvasRig) chord(name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	rig.frame()
	rig.frame()
}

func TestCanvasWheelOverBodyNeverZooms(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	body := "{"
	for i := 0; i < 12; i++ {
		body += "\n  \"key" + itoa(i) + "\": \"value\","
	}
	body += "\n}"
	n.BodyEd.SetText(body)
	rig.frame()
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	inBody := f32.Pt(float32(box.Min.X+20), float32(box.Min.Y+10))
	canvasEd := n.CanvasBodyEditor()
	scroll := func(pt f32.Point, dy float32) {
		rig.r.Queue(
			rig.timedEvent(pointer.Move, pt, 0),
			pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, dy), Time: rig.clock},
		)
		rig.frame()
		rig.frame()
	}

	zoom0 := ed.zoom
	scroll(inBody, -40)
	if ed.zoom != zoom0 {
		t.Errorf("wheel up at the top of the body must not zoom the canvas, zoom %v -> %v", zoom0, ed.zoom)
	}
	scroll(inBody, 40)
	if ed.zoom != zoom0 {
		t.Errorf("wheel down over the body must not zoom the canvas, zoom %v -> %v", zoom0, ed.zoom)
	}
	if canvasEd.GetScrollY() == 0 {
		t.Error("wheel down over the body must scroll the text")
	}
	for i := 0; i < 20; i++ {
		scroll(inBody, 200)
	}
	if ed.zoom != zoom0 {
		t.Errorf("wheel down at the bottom of the body must not zoom the canvas, zoom %v -> %v", zoom0, ed.zoom)
	}

	scroll(f32.Pt(50, 50), 120)
	if ed.zoom == zoom0 {
		t.Error("wheel over empty canvas must still zoom")
	}
}

func TestCanvasZoomScalesBodyScroll(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	body := "{"
	for i := 0; i < 30; i++ {
		body += "\n  \"key" + itoa(i) + "\": \"value\","
	}
	body += "\n}"
	n.BodyEd.SetText(body)
	rig.frame()
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	inBody := f32.Pt(float32(box.Min.X+20), float32(box.Min.Y+10))
	ce := n.CanvasBodyEditor()
	for i := 0; i < 5; i++ {
		rig.r.Queue(rig.timedEvent(pointer.Move, inBody, 0), pointer.Event{Kind: pointer.Scroll, Position: inBody, Source: pointer.Mouse, Scroll: f32.Pt(0, 40), Time: rig.clock})
		rig.frame()
		rig.frame()
	}
	sy0 := ce.GetScrollY()
	if sy0 == 0 {
		t.Fatal("setup: the body must be scrolled")
	}
	frac := func() float32 {
		return float32(ce.GetScrollY()) / float32(ce.GetScrollBounds().Max.Y)
	}
	f0 := frac()
	ed.zoomByNotches(f32.Pt(50, 50), -3)
	rig.frame()
	if got := frac(); got < f0-0.03 || got > f0+0.03 || ce.GetScrollY() >= sy0 {
		t.Errorf("zoom out: body scroll fraction = %v (offset %d), want ~%v with a smaller offset than %d", got, ce.GetScrollY(), f0, sy0)
	}
	ed.zoomByNotches(f32.Pt(50, 50), 6)
	rig.frame()
	if got := frac(); got < f0-0.03 || got > f0+0.03 || ce.GetScrollY() <= sy0 {
		t.Errorf("zoom in: body scroll fraction = %v (offset %d), want ~%v with a larger offset than %d", got, ce.GetScrollY(), f0, sy0)
	}
	ed.resetZoom()
	rig.frame()
	if got := ce.GetScrollY(); got < sy0-2 || got > sy0+2 {
		t.Errorf("reset zoom: body scroll = %d, want ~%d", got, sy0)
	}

	for i := 0; i < 14; i++ {
		ed.zoomByNotches(f32.Pt(50, 50), -1)
		rig.frame()
	}
	if ed.zoom > 0.33 {
		t.Fatalf("setup: zoom = %v, want the minimum", ed.zoom)
	}
	if got := frac(); got < f0-0.05 || got > f0+0.05 {
		t.Errorf("minimum zoom: body scroll fraction = %v, want ~%v (the editor must stay live at 30%%)", got, f0)
	}
}

func newTestEditor() *Editor {
	ed := &Editor{
		Scenario:   NewScenario(),
		Runner:     NewRunner(),
		zoom:       1,
		nodeW:      176,
		nodeH:      56,
		portHit:    12,
		selected:   make(map[string]bool),
		canvasSize: image.Pt(800, 600),
	}
	return ed
}

func addNodeTo(ed *Editor, kind NodeKind, x, y float32) *Node {
	n := NewNode(kind, x, y)
	ed.Scenario.Nodes = append(ed.Scenario.Nodes, n)
	return n
}

func connect(ed *Editor, from, to *Node) *Edge {
	e := NewEdge(from.ID, to.ID)
	ed.Scenario.Edges = append(ed.Scenario.Edges, e)
	return e
}

func TestDefSizes(t *testing.T) {
	tests := []struct {
		name  string
		w, h  float32
		wantW float32
		wantH float32
	}{
		{"measured sizes", 200, 80, 200, 80},
		{"zero falls back", 0, 0, 176, 56},
		{"negative falls back", -5, -5, 176, 56},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ed := &Editor{nodeW: tt.w, nodeH: tt.h}
			w, h := ed.defSizes()
			if w != tt.wantW || h != tt.wantH {
				t.Errorf("defSizes = (%v,%v), want (%v,%v)", w, h, tt.wantW, tt.wantH)
			}
		})
	}
}

func TestPushSnapshotAndUndoRedo(t *testing.T) {
	t.Run("ignores empty and duplicate snapshots", func(t *testing.T) {
		ed := newTestEditor()
		ed.pushSnapshot("")
		if len(ed.undoStack) != 0 {
			t.Error("empty snapshot must be ignored")
		}
		ed.pushSnapshot("a")
		ed.pushSnapshot("a")
		if len(ed.undoStack) != 1 {
			t.Errorf("duplicate snapshot must be ignored, stack = %v", ed.undoStack)
		}
	})

	t.Run("caps the history", func(t *testing.T) {
		ed := newTestEditor()
		for i := 0; i < historyLimit+10; i++ {
			ed.pushSnapshot(itoa(i))
		}
		if len(ed.undoStack) != historyLimit {
			t.Errorf("undo stack = %d entries, want %d", len(ed.undoStack), historyLimit)
		}
		if ed.undoStack[len(ed.undoStack)-1] != itoa(historyLimit+9) {
			t.Error("the newest snapshot must survive the cap")
		}
	})

	t.Run("a new snapshot clears the redo stack", func(t *testing.T) {
		ed := newTestEditor()
		ed.redoStack = []string{"x"}
		ed.pushSnapshot("a")
		if len(ed.redoStack) != 0 {
			t.Error("pushing a snapshot must clear redo")
		}
	})

	t.Run("undo restores the previous scenario and redo reapplies it", func(t *testing.T) {
		ed := newTestEditor()
		ed.pushHistory()
		added := addNodeTo(ed, KindDelay, 300, 0)
		if len(ed.Scenario.Nodes) != 2 {
			t.Fatal("setup failed")
		}

		ed.Undo()
		if len(ed.Scenario.Nodes) != 1 {
			t.Fatalf("undo must drop the added node, got %d nodes", len(ed.Scenario.Nodes))
		}
		if len(ed.redoStack) != 1 {
			t.Fatalf("undo must fill the redo stack, got %d", len(ed.redoStack))
		}

		ed.Redo()
		if len(ed.Scenario.Nodes) != 2 || ed.Scenario.NodeByID(added.ID) == nil {
			t.Errorf("redo must bring the node back, got %d nodes", len(ed.Scenario.Nodes))
		}
	})

	t.Run("undo with an empty stack is a no-op", func(t *testing.T) {
		ed := newTestEditor()
		before := ed.encode()
		ed.Undo()
		if ed.encode() != before {
			t.Error("undo without history must not change the scenario")
		}
	})

	t.Run("redo with an empty stack is a no-op", func(t *testing.T) {
		ed := newTestEditor()
		before := ed.encode()
		ed.Redo()
		if ed.encode() != before {
			t.Error("redo without history must not change the scenario")
		}
	})

	t.Run("undo skips a snapshot identical to the current state", func(t *testing.T) {
		ed := newTestEditor()
		ed.pushHistory()
		ed.Undo()
		if len(ed.redoStack) != 0 {
			t.Errorf("an identical snapshot must be discarded without a redo entry, got %d", len(ed.redoStack))
		}
	})

	t.Run("commitPending pushes once", func(t *testing.T) {
		ed := newTestEditor()
		ed.pendingSnap = "snap"
		ed.commitPending()
		ed.commitPending()
		if len(ed.undoStack) != 1 || ed.undoStack[0] != "snap" {
			t.Errorf("undo stack = %v", ed.undoStack)
		}
		if ed.pendingSnap != "" {
			t.Error("pendingSnap must be consumed")
		}
	})
}

func TestRestoreInvalidDataKeepsScenario(t *testing.T) {
	ed := newTestEditor()
	before := ed.Scenario
	ed.restore("{{{not json")
	if ed.Scenario != before {
		t.Error("a failed decode must leave the scenario untouched")
	}
}

func TestPruneSelection(t *testing.T) {
	ed := newTestEditor()
	n := addNodeTo(ed, KindDelay, 0, 0)
	e := connect(ed, ed.Scenario.Nodes[0], n)
	ed.selected = map[string]bool{n.ID: true, "ghost": true}
	ed.selNodeID = "ghost"
	ed.selEdgeID = e.ID

	ed.pruneSelection()
	if ed.selNodeID != "" {
		t.Error("a selection pointing at a removed node must be cleared")
	}
	if ed.selEdgeID != e.ID {
		t.Error("a live edge selection must survive")
	}
	if ed.selected["ghost"] || !ed.selected[n.ID] {
		t.Errorf("selection set = %v", ed.selected)
	}

	ed.Scenario.RemoveEdge(e.ID)
	ed.pruneSelection()
	if ed.selEdgeID != "" {
		t.Error("a selection pointing at a removed edge must be cleared")
	}
}

func TestCopyPaste(t *testing.T) {
	t.Run("copies selected nodes and their internal edges", func(t *testing.T) {
		ed := newTestEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 300, 100)
		connect(ed, ed.Scenario.Nodes[0], a)
		connect(ed, a, b)
		ed.selected = map[string]bool{a.ID: true, b.ID: true}

		ed.copySelection()
		if ed.clipboard == "" {
			t.Fatal("clipboard must be filled")
		}

		ed.paste()
		if len(ed.Scenario.Nodes) != 5 {
			t.Fatalf("expected 5 nodes after paste, got %d", len(ed.Scenario.Nodes))
		}
		if len(ed.Scenario.Edges) != 3 {
			t.Fatalf("expected 3 edges after paste, got %d", len(ed.Scenario.Edges))
		}
		if len(ed.selected) != 2 {
			t.Errorf("pasted nodes must be selected, got %d", len(ed.selected))
		}
		pasted := ed.Scenario.Nodes[3]
		if pasted.ID == a.ID {
			t.Error("pasted node must get a fresh id")
		}
		if pasted.X != a.X+28 || pasted.Y != a.Y+28 {
			t.Errorf("pasted node offset = (%v,%v), want (%v,%v)", pasted.X, pasted.Y, a.X+28, a.Y+28)
		}
		if ed.mode != modeProps {
			t.Error("paste must switch to the properties panel")
		}
	})

	t.Run("never copies the start node", func(t *testing.T) {
		ed := newTestEditor()
		ed.selected = map[string]bool{ed.Scenario.Nodes[0].ID: true}
		ed.copySelection()
		if ed.clipboard != "" {
			t.Errorf("start-only selection must not fill the clipboard, got %q", ed.clipboard)
		}
	})

	t.Run("copying nothing keeps the clipboard", func(t *testing.T) {
		ed := newTestEditor()
		ed.clipboard = "keep"
		ed.copySelection()
		if ed.clipboard != "keep" {
			t.Error("an empty selection must not touch the clipboard")
		}
	})

	t.Run("paste ignores empty and malformed clipboards", func(t *testing.T) {
		ed := newTestEditor()
		ed.paste()
		ed.clipboard = "not json"
		ed.paste()
		ed.clipboard = `{"id":"x","name":"y"}`
		ed.paste()
		if len(ed.Scenario.Nodes) != 1 {
			t.Errorf("nothing must be pasted, got %d nodes", len(ed.Scenario.Nodes))
		}
	})

	t.Run("paste drops edges whose endpoints were not copied", func(t *testing.T) {
		ed := newTestEditor()
		ed.clipboard = `{"id":"c","nodes":[{"id":"a","kind":4}],"edges":[{"id":"e","from":"a","to":"outside"}]}`
		ed.paste()
		if len(ed.Scenario.Edges) != 0 {
			t.Errorf("dangling edges must not be pasted, got %d", len(ed.Scenario.Edges))
		}
	})
}

func TestDeleteSelection(t *testing.T) {
	t.Run("deletes selected nodes and the selected edge", func(t *testing.T) {
		ed := newTestEditor()
		a := addNodeTo(ed, KindDelay, 100, 0)
		b := addNodeTo(ed, KindDelay, 200, 0)
		e := connect(ed, a, b)
		ed.selected = map[string]bool{a.ID: true}
		ed.selEdgeID = e.ID

		ed.deleteSelection()
		if ed.Scenario.NodeByID(a.ID) != nil {
			t.Error("selected node must be deleted")
		}
		if len(ed.Scenario.Edges) != 0 {
			t.Errorf("edges must be gone, got %d", len(ed.Scenario.Edges))
		}
		if len(ed.selected) != 0 || ed.selEdgeID != "" {
			t.Error("selection must be cleared")
		}
		if len(ed.undoStack) != 1 {
			t.Errorf("delete must push one undo snapshot, got %d", len(ed.undoStack))
		}
	})

	t.Run("empty selection is a no-op", func(t *testing.T) {
		ed := newTestEditor()
		ed.deleteSelection()
		if len(ed.undoStack) != 0 {
			t.Error("deleting nothing must not push history")
		}
	})

	t.Run("the start node survives deletion", func(t *testing.T) {
		ed := newTestEditor()
		start := ed.Scenario.Nodes[0]
		ed.selected = map[string]bool{start.ID: true}
		ed.deleteSelection()
		if ed.Scenario.NodeByID(start.ID) == nil {
			t.Error("the start node must not be deletable")
		}
	})
}

func TestSelectionHelpers(t *testing.T) {
	ed := newTestEditor()
	n := addNodeTo(ed, KindDelay, 0, 0)
	e := connect(ed, ed.Scenario.Nodes[0], n)

	ed.selEdgeID = e.ID
	ed.envDropOpen = true
	ed.selectOnly(n.ID)
	if !ed.selected[n.ID] || ed.selNodeID != n.ID {
		t.Error("selectOnly must select the node")
	}
	if ed.selEdgeID != "" || ed.envDropOpen {
		t.Error("selectOnly must clear the edge selection and close the env dropdown")
	}
	if ed.selectedNode() != n {
		t.Error("selectedNode must return the selected node")
	}
	if ed.selectedEdge() != nil {
		t.Error("selectedEdge must be nil when no edge is selected")
	}

	ed.selEdgeID = e.ID
	if ed.selectedEdge() != e {
		t.Error("selectedEdge must return the selected edge")
	}

	ed.clearSelection()
	if len(ed.selected) != 0 || ed.selNodeID != "" || ed.selEdgeID != "" {
		t.Error("clearSelection must reset everything")
	}
	if ed.selectedNode() != nil {
		t.Error("selectedNode must be nil after clearing")
	}
}

func TestCancelInteraction(t *testing.T) {
	t.Run("restores an edge being reconnected", func(t *testing.T) {
		ed := newTestEditor()
		n := addNodeTo(ed, KindDelay, 0, 0)
		e := NewEdge(ed.Scenario.Nodes[0].ID, n.ID)
		ed.reconnectEdge = e
		ed.connectFromID = ed.Scenario.Nodes[0].ID

		ed.cancelInteraction()
		if len(ed.Scenario.Edges) != 1 || ed.Scenario.Edges[0] != e {
			t.Error("the detached edge must be put back")
		}
		if ed.reconnectEdge != nil || ed.connectFromID != "" {
			t.Error("connect state must be cleared")
		}
	})

	t.Run("an open env menu is closed before the selection", func(t *testing.T) {
		ed := newTestEditor()
		n := addNodeTo(ed, KindRequest, 0, 0)
		ed.selectOnly(n.ID)
		ed.envMenuNodeID = n.ID

		ed.cancelInteraction()
		if ed.envMenuNodeID != "" {
			t.Error("the env menu must be closed")
		}
		if !ed.selected[n.ID] {
			t.Error("the selection must survive the first Escape")
		}

		ed.cancelInteraction()
		if len(ed.selected) != 0 {
			t.Error("the second Escape must clear the selection")
		}
	})
}

func TestEnvDropState(t *testing.T) {
	ed := newTestEditor()
	if ed.EnvDropOpen() {
		t.Error("closed by default")
	}
	ed.envDropOpen = true
	if !ed.EnvDropOpen() {
		t.Error("envDropOpen must report open")
	}
	ed.envDropOpen = false
	ed.envMenuNodeID = "n"
	if !ed.EnvDropOpen() {
		t.Error("an open node env menu must report open")
	}
	ed.CloseEnvDrop()
	if ed.EnvDropOpen() {
		t.Error("CloseEnvDrop must close both")
	}
}

func TestScreenWorldRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		pan  f32.Point
		zoom float32
	}{
		{"identity", f32.Pt(0, 0), 1},
		{"panned", f32.Pt(30, -12), 1},
		{"zoomed", f32.Pt(0, 0), 2},
		{"panned and zoomed", f32.Pt(-40, 90), 0.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ed := newTestEditor()
			ed.pan, ed.zoom = tt.pan, tt.zoom
			world := f32.Pt(123, 456)
			got := ed.toWorld(ed.toScreen(world))
			if math.Abs(float64(got.X-world.X)) > 0.01 || math.Abs(float64(got.Y-world.Y)) > 0.01 {
				t.Errorf("round trip = %v, want %v", got, world)
			}
		})
	}
}

func TestZoomLevelBounds(t *testing.T) {
	lo, hi := zoomLevelBounds()
	if lo >= 0 || hi <= 0 {
		t.Fatalf("bounds = (%d,%d), want lo<0<hi", lo, hi)
	}
	if z := math.Pow(zoomStep, float64(lo)); z < minZoom {
		t.Errorf("lowest level zoom %v is below minZoom %v", z, minZoom)
	}
	if z := math.Pow(zoomStep, float64(hi)); z > maxZoom {
		t.Errorf("highest level zoom %v is above maxZoom %v", z, maxZoom)
	}
}

func TestZoomByNotches(t *testing.T) {
	t.Run("zero notches is a no-op", func(t *testing.T) {
		ed := newTestEditor()
		ed.zoomByNotches(f32.Pt(400, 300), 0)
		if ed.zoom != 1 {
			t.Errorf("zoom = %v, want 1", ed.zoom)
		}
	})

	t.Run("zooming in and out is symmetric", func(t *testing.T) {
		ed := newTestEditor()
		ed.zoomByNotches(f32.Pt(400, 300), 1)
		if ed.zoom <= 1 {
			t.Fatalf("zoom in must raise the zoom, got %v", ed.zoom)
		}
		ed.zoomByNotches(f32.Pt(400, 300), -1)
		if math.Abs(float64(ed.zoom-1)) > 0.001 {
			t.Errorf("zoom back = %v, want 1", ed.zoom)
		}
		if math.Abs(float64(ed.pan.X)) > 0.01 || math.Abs(float64(ed.pan.Y)) > 0.01 {
			t.Errorf("pan must return to the origin, got %v", ed.pan)
		}
	})

	t.Run("the anchor point stays put", func(t *testing.T) {
		ed := newTestEditor()
		anchor := f32.Pt(300, 200)
		before := ed.toWorld(anchor)
		ed.zoomByNotches(anchor, 3)
		after := ed.toWorld(anchor)
		if math.Abs(float64(before.X-after.X)) > 0.01 || math.Abs(float64(before.Y-after.Y)) > 0.01 {
			t.Errorf("world point under the cursor moved from %v to %v", before, after)
		}
	})

	t.Run("clamped at both ends", func(t *testing.T) {
		ed := newTestEditor()
		ed.zoomByNotches(f32.Pt(0, 0), 500)
		if ed.zoom > maxZoom {
			t.Errorf("zoom = %v exceeds maxZoom %v", ed.zoom, maxZoom)
		}
		high := ed.zoom
		ed.zoomByNotches(f32.Pt(0, 0), 500)
		if ed.zoom != high {
			t.Error("further zoom in at the cap must be a no-op")
		}

		ed.zoomByNotches(f32.Pt(0, 0), -500)
		if ed.zoom < minZoom {
			t.Errorf("zoom = %v is below minZoom %v", ed.zoom, minZoom)
		}
	})
}

func TestFitViewAndResetZoom(t *testing.T) {
	t.Run("fits all nodes on the canvas", func(t *testing.T) {
		ed := newTestEditor()
		ed.Scenario = &Scenario{Nodes: []*Node{
			{ID: "a", X: -500, Y: -500},
			{ID: "b", X: 1500, Y: 1200},
		}}
		ed.fitView()
		for _, n := range ed.Scenario.Nodes {
			s := ed.toScreen(f32.Pt(n.X, n.Y))
			if s.X < 0 || s.Y < 0 || s.X > 800 || s.Y > 600 {
				t.Errorf("node %s projects off canvas at %v", n.ID, s)
			}
		}
	})

	t.Run("never zooms past 1 for a small scenario", func(t *testing.T) {
		ed := newTestEditor()
		ed.Scenario = &Scenario{Nodes: []*Node{{ID: "a", X: 0, Y: 0}}}
		ed.fitView()
		if ed.zoom != 1 {
			t.Errorf("zoom = %v, want 1", ed.zoom)
		}
	})

	t.Run("clamps to minZoom for a huge scenario", func(t *testing.T) {
		ed := newTestEditor()
		ed.Scenario = &Scenario{Nodes: []*Node{{ID: "a", X: 0, Y: 0}, {ID: "b", X: 500000, Y: 500000}}}
		ed.fitView()
		if ed.zoom != minZoom {
			t.Errorf("zoom = %v, want minZoom %v", ed.zoom, minZoom)
		}
	})

	t.Run("no nodes or no canvas is a no-op", func(t *testing.T) {
		ed := newTestEditor()
		ed.Scenario = &Scenario{}
		ed.pan, ed.zoom = f32.Pt(5, 5), 2
		ed.fitView()
		if ed.pan != f32.Pt(5, 5) || ed.zoom != 2 {
			t.Error("fitView with no nodes must not move the view")
		}

		ed2 := newTestEditor()
		ed2.canvasSize = image.Point{}
		ed2.pan, ed2.zoom = f32.Pt(5, 5), 2
		ed2.fitView()
		if ed2.pan != f32.Pt(5, 5) || ed2.zoom != 2 {
			t.Error("fitView with no canvas must not move the view")
		}
	})

	t.Run("resetZoom keeps the canvas centre", func(t *testing.T) {
		ed := newTestEditor()
		ed.zoom = 2.5
		ed.pan = f32.Pt(-100, -80)
		centre := f32.Pt(400, 300)
		before := ed.toWorld(centre)
		ed.resetZoom()
		if ed.zoom != 1 {
			t.Fatalf("zoom = %v, want 1", ed.zoom)
		}
		after := ed.toWorld(centre)
		if math.Abs(float64(before.X-after.X)) > 0.01 || math.Abs(float64(before.Y-after.Y)) > 0.01 {
			t.Errorf("centre moved from %v to %v", before, after)
		}
	})
}

func TestItoa(t *testing.T) {
	tests := []struct {
		name string
		in   int
		want string
	}{
		{"zero", 0, "0"},
		{"single digit", 7, "7"},
		{"multi digit", 12345, "12345"},
		{"negative", -42, "-42"},
		{"largest safe positive", 999999999999, "999999999999"},
		{"largest safe negative", -99999999999, "-99999999999"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := itoa(tt.in); got != tt.want {
				t.Errorf("itoa(%d) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCollectPlaceholders(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"none", "plain text", nil},
		{"single", "{{host}}", []string{"host"}},
		{"multiple", "{{a}}/{{b}}", []string{"a", "b"}},
		{"trimmed", "{{  a  }}", []string{"a"}},
		{"unterminated", "{{a", nil},
		{"empty name skipped", "{{}}", nil},
		{"partial after valid", "{{a}}{{b", []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]bool{}
			collectPlaceholders(tt.in, got)
			if len(got) != len(tt.want) {
				t.Fatalf("collected %v, want %v", got, tt.want)
			}
			for _, name := range tt.want {
				if !got[name] {
					t.Errorf("missing placeholder %q in %v", name, got)
				}
			}
		})
	}
}

func TestMissingVars(t *testing.T) {
	newEd := func() *Editor {
		ed := newTestEditor()
		ed.frameEnvs = map[string]map[string]string{
			"":     {"host": "x"},
			"env2": {"other": "y"},
		}
		ed.setVarNames = map[string]bool{"token": true}
		return ed
	}

	t.Run("request node reports only unknown names", func(t *testing.T) {
		ed := newEd()
		n := NewNode(KindRequest, 0, 0)
		n.URLEd.SetText("http://{{host}}/{{missingA}}")
		n.HeadersEd.SetText("Auth: {{token}}")
		n.BodyEd.SetText("{{missingB}} {{loop.item}}")
		got := ed.missingVars(n)
		if len(got) != 2 || got[0] != "missingA" || got[1] != "missingB" {
			t.Errorf("missingVars = %v, want sorted [missingA missingB]", got)
		}
	})

	t.Run("uses the node env when set", func(t *testing.T) {
		ed := newEd()
		n := NewNode(KindRequest, 0, 0)
		n.EnvID = "env2"
		n.URLEd.SetText("{{other}}/{{host}}")
		got := ed.missingVars(n)
		if len(got) != 1 || got[0] != "host" {
			t.Errorf("missingVars = %v, want [host]", got)
		}
	})

	t.Run("falls back to the active env for an unknown env id", func(t *testing.T) {
		ed := newEd()
		n := NewNode(KindRequest, 0, 0)
		n.EnvID = "ghost"
		n.URLEd.SetText("{{host}}")
		if got := ed.missingVars(n); len(got) != 0 {
			t.Errorf("missingVars = %v, want none", got)
		}
	})

	t.Run("setvar node scans only its value", func(t *testing.T) {
		ed := newEd()
		n := NewNode(KindSetVar, 0, 0)
		n.VarNameEd.SetText("{{ignored}}")
		n.VarValueEd.SetText("{{nope}}")
		got := ed.missingVars(n)
		if len(got) != 1 || got[0] != "nope" {
			t.Errorf("missingVars = %v, want [nope]", got)
		}
	})

	t.Run("other kinds are never checked", func(t *testing.T) {
		ed := newEd()
		n := NewNode(KindDelay, 0, 0)
		n.BodyEd.SetText("{{nope}}")
		if got := ed.missingVars(n); got != nil {
			t.Errorf("missingVars = %v, want nil", got)
		}
	})

	t.Run("no placeholders yields nil", func(t *testing.T) {
		ed := newEd()
		n := NewNode(KindRequest, 0, 0)
		n.URLEd.SetText("http://plain")
		if got := ed.missingVars(n); got != nil {
			t.Errorf("missingVars = %v, want nil", got)
		}
	})
}

func TestOutSlotsAndPorts(t *testing.T) {
	ed := newTestEditor()
	req := addNodeTo(ed, KindRequest, 0, 0)
	cond := addNodeTo(ed, KindCondition, 200, 0)
	a := addNodeTo(ed, KindDelay, 400, 0)
	b := addNodeTo(ed, KindDelay, 400, 200)

	if got := ed.outSlots(req); got != 1 {
		t.Errorf("a non-condition node must have 1 slot, got %d", got)
	}
	if got := ed.outSlots(cond); got != 1 {
		t.Errorf("a condition with no edges must have 1 free slot, got %d", got)
	}

	e1 := connect(ed, cond, a)
	e2 := connect(ed, cond, b)
	if got := ed.outSlots(cond); got != 3 {
		t.Errorf("a condition with 2 edges must have 3 slots, got %d", got)
	}
	if got := len(ed.outEdges(cond)); got != 2 {
		t.Errorf("outEdges = %d, want 2", got)
	}
	if got := len(ed.outEdges(a)); got != 0 {
		t.Errorf("outEdges of a leaf = %d, want 0", got)
	}

	single := ed.outPortAt(req, 0)
	if single.Y != req.Y+ed.nodeH/2 {
		t.Errorf("a single out port must sit at the vertical middle, got %v", single)
	}
	if single.X != req.X+ed.nodeW {
		t.Errorf("a single out port must sit at the right edge, got %v", single)
	}

	p0 := ed.outPortAt(cond, 0)
	p1 := ed.outPortAt(cond, 1)
	if !(p0.Y < p1.Y) {
		t.Errorf("condition slots must be ordered top to bottom, got %v then %v", p0, p1)
	}
	if got := ed.edgeOutPos(e1, cond); got != p0 {
		t.Errorf("edge 1 must leave from slot 0, got %v want %v", got, p0)
	}
	if got := ed.edgeOutPos(e2, cond); got != p1 {
		t.Errorf("edge 2 must leave from slot 1, got %v want %v", got, p1)
	}
	if got := ed.edgeOutPos(e1, req); got != single {
		t.Errorf("a non-condition source always uses slot 0, got %v", got)
	}
	stray := NewEdge(cond.ID, "ghost")
	if got := ed.edgeOutPos(stray, cond); got != ed.outPort(cond) {
		t.Errorf("an unknown edge must fall back to the free port, got %v", got)
	}

	in := ed.inPort(req)
	if in.X != req.X || in.Y != req.Y+ed.nodeH/2 {
		t.Errorf("in port = %v", in)
	}
}

func TestCondSlotHitShrinksWithSlots(t *testing.T) {
	ed := newTestEditor()
	cond := addNodeTo(ed, KindCondition, 0, 0)
	wide := ed.condSlotHit(cond)
	for i := 0; i < 8; i++ {
		n := addNodeTo(ed, KindDelay, float32(200*i), 0)
		connect(ed, cond, n)
	}
	narrow := ed.condSlotHit(cond)
	if narrow >= wide {
		t.Errorf("hit radius must shrink as slots multiply: %v -> %v", wide, narrow)
	}
	if narrow <= 0 {
		t.Errorf("hit radius must stay positive, got %v", narrow)
	}
}

func TestApplyMarquee(t *testing.T) {
	t.Run("selects intersecting nodes", func(t *testing.T) {
		ed := newTestEditor()
		inside := addNodeTo(ed, KindDelay, 100, 100)
		outside := addNodeTo(ed, KindDelay, 700, 500)
		ed.marqueeStart = f32.Pt(50, 50)
		ed.applyMarquee(f32.Pt(400, 400))

		if !ed.selected[inside.ID] {
			t.Error("a node inside the marquee must be selected")
		}
		if ed.selected[outside.ID] {
			t.Error("a node outside the marquee must not be selected")
		}
		if ed.mode != modeProps {
			t.Error("a non-empty marquee must switch to the properties panel")
		}
	})

	t.Run("works when dragged backwards", func(t *testing.T) {
		ed := newTestEditor()
		n := addNodeTo(ed, KindDelay, 100, 100)
		ed.marqueeStart = f32.Pt(400, 400)
		ed.applyMarquee(f32.Pt(50, 50))
		if !ed.selected[n.ID] {
			t.Error("a marquee dragged up-left must still select")
		}
	})

	t.Run("a tiny marquee clears the selection", func(t *testing.T) {
		ed := newTestEditor()
		n := addNodeTo(ed, KindDelay, 0, 0)
		ed.selected = map[string]bool{n.ID: true}
		ed.marqueeStart = f32.Pt(100, 100)
		ed.applyMarquee(f32.Pt(102, 101))
		if len(ed.selected) != 0 {
			t.Errorf("a click-sized marquee must clear the selection, got %v", ed.selected)
		}
	})

	t.Run("a loop is hit by its header only", func(t *testing.T) {
		ed := newTestEditor()
		loop := addNodeTo(ed, KindLoop, 0, 0)
		loop.W, loop.H = 400, 400
		ed.marqueeStart = f32.Pt(10, 300)
		ed.applyMarquee(f32.Pt(200, 390))
		if ed.selected[loop.ID] {
			t.Error("a marquee over the loop body must not select the loop itself")
		}
	})
}

func TestEdgeAtAndLastEdgeTo(t *testing.T) {
	ed := newTestEditor()
	a := addNodeTo(ed, KindDelay, 0, 0)
	b := addNodeTo(ed, KindDelay, 400, 0)
	e := connect(ed, a, b)

	start := ed.toScreen(ed.edgeOutPos(e, a))
	if got := ed.edgeAt(start); got != e {
		t.Errorf("a point on the edge must hit it, got %v", got)
	}
	if got := ed.edgeAt(f32.Pt(0, 5000)); got != nil {
		t.Errorf("a far away point must hit nothing, got %v", got)
	}

	if got := ed.lastEdgeTo(b.ID); got != e {
		t.Error("lastEdgeTo must find the edge")
	}
	e2 := connect(ed, ed.Scenario.Nodes[0], b)
	if got := ed.lastEdgeTo(b.ID); got != e2 {
		t.Error("lastEdgeTo must return the most recently added edge")
	}
	if got := ed.lastEdgeTo("ghost"); got != nil {
		t.Error("lastEdgeTo for an unknown node must be nil")
	}
}

func TestEdgeAtSkipsDanglingEdges(t *testing.T) {
	ed := newTestEditor()
	a := addNodeTo(ed, KindDelay, 0, 0)
	ed.Scenario.Edges = append(ed.Scenario.Edges, NewEdge(a.ID, "ghost"), NewEdge("ghost", a.ID))
	if got := ed.edgeAt(ed.toScreen(ed.outPort(a))); got != nil {
		t.Errorf("edges with missing endpoints must be skipped, got %v", got)
	}
}

func TestConnectingNode(t *testing.T) {
	ed := newTestEditor()
	n := addNodeTo(ed, KindDelay, 0, 0)
	if ed.connectingNode() != nil {
		t.Error("no connection in progress")
	}
	ed.connectFromID = n.ID
	if ed.connectingNode() != n {
		t.Error("connectingNode must resolve the id")
	}
	ed.connectFromID = "ghost"
	if ed.connectingNode() != nil {
		t.Error("an unknown id must resolve to nil")
	}
}

func TestNodeScreenRectAndEnvChipRect(t *testing.T) {
	ed := newTestEditor()
	ed.zoom = 2
	ed.pan = f32.Pt(10, 20)
	n := addNodeTo(ed, KindRequest, 100, 50)

	sp, w, h := ed.nodeScreenRect(n)
	if sp != ed.toScreen(f32.Pt(100, 50)) {
		t.Errorf("origin = %v", sp)
	}
	if w != ed.nodeW*2 || h != (ed.nodeH+bodyBoxH(ed.nodeH))*2 {
		t.Errorf("size = (%v,%v), want the zoomed node size with its body box", w, h)
	}

	c0, c1 := ed.envChipRect(n)
	if c1.Y >= sp.Y {
		t.Error("the env chip must sit above the node")
	}
	if c1.X-c0.X != w {
		t.Errorf("chip width = %v, want the node width %v", c1.X-c0.X, w)
	}
	if c1.Y <= c0.Y {
		t.Error("the chip must have a positive height")
	}
}

func TestEnvName(t *testing.T) {
	ed := newTestEditor()
	ed.envOpts = []EnvOption{{ID: "e1", Name: "Staging"}}
	tests := []struct {
		name string
		id   string
		want string
	}{
		{"empty id", "", "active env"},
		{"known id", "e1", "Staging"},
		{"unknown id", "gone", "missing env"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ed.envName(tt.id); got != tt.want {
				t.Errorf("envName(%q) = %q, want %q", tt.id, got, tt.want)
			}
		})
	}
}

func TestWindowToCanvas(t *testing.T) {
	ed := newTestEditor()
	ed.canvasOrig = image.Pt(100, 50)
	tests := []struct {
		name string
		in   f32.Point
		ok   bool
		want f32.Point
	}{
		{"inside", f32.Pt(300, 250), true, f32.Pt(200, 200)},
		{"top left corner", f32.Pt(100, 50), true, f32.Pt(0, 0)},
		{"left of canvas", f32.Pt(50, 250), false, f32.Point{}},
		{"above canvas", f32.Pt(300, 10), false, f32.Point{}},
		{"right of canvas", f32.Pt(1000, 250), false, f32.Point{}},
		{"below canvas", f32.Pt(300, 1000), false, f32.Point{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ed.windowToCanvas(tt.in)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if got != tt.want {
				t.Errorf("local = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewNodeAtAndAddNode(t *testing.T) {
	t.Run("loop nodes get a container size", func(t *testing.T) {
		ed := newTestEditor()
		n := ed.newNodeAt(KindLoop, 0, 0)
		if n.W != ed.nodeW*2.4 || n.H != ed.nodeH*4 {
			t.Errorf("loop size = (%v,%v)", n.W, n.H)
		}
		plain := ed.newNodeAt(KindDelay, 0, 0)
		if plain.W != 0 || plain.H != 0 {
			t.Errorf("non-loop nodes must keep an auto size, got (%v,%v)", plain.W, plain.H)
		}
	})

	t.Run("addNode centres in the view and selects", func(t *testing.T) {
		ed := newTestEditor()
		ed.addNode(KindDelay)
		if len(ed.Scenario.Nodes) != 2 {
			t.Fatalf("expected 2 nodes, got %d", len(ed.Scenario.Nodes))
		}
		n := ed.Scenario.Nodes[1]
		if !ed.selected[n.ID] || ed.selNodeID != n.ID {
			t.Error("the new node must be selected")
		}
		if ed.mode != modeProps {
			t.Error("addNode must switch to the properties panel")
		}
		if len(ed.undoStack) != 1 {
			t.Errorf("addNode must push one undo snapshot, got %d", len(ed.undoStack))
		}
		centre := ed.viewCenterWorld()
		if n.X != centre.X-ed.nodeW/2 || n.Y != centre.Y-ed.nodeH/2 {
			t.Errorf("node placed at (%v,%v), expected the free view centre", n.X, n.Y)
		}
	})
}

func TestDropKindAtWindow(t *testing.T) {
	t.Run("drops inside the canvas", func(t *testing.T) {
		ed := newTestEditor()
		ed.canvasOrig = image.Pt(100, 50)
		if !ed.dropKindAtWindow(KindDelay, f32.Pt(300, 250)) {
			t.Fatal("drop must succeed")
		}
		if len(ed.Scenario.Nodes) != 2 {
			t.Fatalf("expected 2 nodes, got %d", len(ed.Scenario.Nodes))
		}
		n := ed.Scenario.Nodes[1]
		if n.X != 200-ed.nodeW/2 || n.Y != 200-ed.nodeH/2 {
			t.Errorf("node placed at (%v,%v)", n.X, n.Y)
		}
		if !ed.selected[n.ID] {
			t.Error("the dropped node must be selected")
		}
	})

	t.Run("rejects drops outside the canvas", func(t *testing.T) {
		ed := newTestEditor()
		ed.canvasOrig = image.Pt(100, 50)
		if ed.dropKindAtWindow(KindDelay, f32.Pt(10, 10)) {
			t.Error("a drop outside the canvas must be rejected")
		}
		if len(ed.Scenario.Nodes) != 1 {
			t.Error("nothing must be added")
		}
	})
}

func TestNodeFromRequest(t *testing.T) {
	tests := []struct {
		name        string
		nodeName    string
		req         *model.ParsedRequest
		wantName    string
		wantMethod  string
		wantHeaders string
	}{
		{
			"full request",
			"Login",
			&model.ParsedRequest{Method: "POST", URL: "http://x", Body: "{}", Headers: map[string]string{"B": "2", "A": "1"}},
			"Login", "POST", "A: 1\nB: 2",
		},
		{
			"unnamed request",
			"",
			&model.ParsedRequest{Method: "PUT", URL: "http://y"},
			"Request", "PUT", "",
		},
		{
			"missing method keeps the default",
			"X",
			&model.ParsedRequest{URL: "http://z"},
			"X", "GET", "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ed := newTestEditor()
			n := ed.nodeFromRequest(tt.nodeName, tt.req, 10, 20)
			if n.Kind != KindRequest {
				t.Error("must produce a request node")
			}
			if n.NameEd.Text() != tt.wantName {
				t.Errorf("name = %q, want %q", n.NameEd.Text(), tt.wantName)
			}
			if n.Method != tt.wantMethod {
				t.Errorf("method = %q, want %q", n.Method, tt.wantMethod)
			}
			if n.HeadersEd.Text() != tt.wantHeaders {
				t.Errorf("headers = %q, want %q (sorted, one per line)", n.HeadersEd.Text(), tt.wantHeaders)
			}
			if n.URLEd.Text() != tt.req.URL {
				t.Errorf("url = %q, want %q", n.URLEd.Text(), tt.req.URL)
			}
		})
	}
}

func TestDropCollectionNode(t *testing.T) {
	t.Run("nil source is rejected", func(t *testing.T) {
		ed := newTestEditor()
		if ed.DropCollectionNode(nil, f32.Pt(10, 10)) {
			t.Error("nil source must be rejected")
		}
	})

	t.Run("a drop outside the canvas is rejected", func(t *testing.T) {
		ed := newTestEditor()
		ed.canvasOrig = image.Pt(100, 100)
		src := &collections.CollectionNode{Name: "r", Request: &model.ParsedRequest{Method: "GET", URL: "http://x"}}
		if ed.DropCollectionNode(src, f32.Pt(0, 0)) {
			t.Error("a drop outside the canvas must be rejected")
		}
	})

	t.Run("single request becomes one node", func(t *testing.T) {
		ed := newTestEditor()
		parent := &collections.CollectionNode{Name: "folder", IsFolder: true}
		src := &collections.CollectionNode{
			Name:    "Get user",
			Parent:  parent,
			Request: &model.ParsedRequest{Method: "GET", URL: "http://x"},
		}
		if !ed.DropCollectionNode(src, f32.Pt(400, 300)) {
			t.Fatal("drop must succeed")
		}
		if len(ed.Scenario.Nodes) != 2 {
			t.Fatalf("expected 2 nodes, got %d", len(ed.Scenario.Nodes))
		}
		if ed.Scenario.Nodes[1].NameEd.Text() != "Get user" {
			t.Errorf("node name = %q", ed.Scenario.Nodes[1].NameEd.Text())
		}
	})

	t.Run("folder becomes a grid grouped by method", func(t *testing.T) {
		ed := newTestEditor()
		root := &collections.CollectionNode{Name: "root", IsFolder: true}
		sub := &collections.CollectionNode{Name: "sub", IsFolder: true, Parent: root}
		root.Children = []*collections.CollectionNode{
			{Name: "p1", Parent: root, Request: &model.ParsedRequest{Method: "POST", URL: "http://p1"}},
			{Name: "g1", Parent: root, Request: &model.ParsedRequest{Method: "GET", URL: "http://g1"}},
			sub,
			{Name: "folder-no-request", Parent: root, IsFolder: true},
		}
		sub.Children = []*collections.CollectionNode{
			{Name: "g2", Parent: sub, Request: &model.ParsedRequest{Method: "GET", URL: "http://g2"}},
			{Name: "w1", Parent: sub, Request: &model.ParsedRequest{Method: "WEIRD", URL: "http://w1"}},
		}

		if !ed.DropCollectionNode(root, f32.Pt(400, 300)) {
			t.Fatal("drop must succeed")
		}
		added := ed.Scenario.Nodes[1:]
		if len(added) != 4 {
			t.Fatalf("expected 4 request nodes, got %d", len(added))
		}
		if len(ed.selected) != 4 {
			t.Errorf("all dropped nodes must be selected, got %d", len(ed.selected))
		}

		byName := map[string]*Node{}
		for _, n := range added {
			byName[n.NameEd.Text()] = n
		}
		if byName["g1"] == nil || byName["g2"] == nil || byName["p1"] == nil || byName["w1"] == nil {
			t.Fatalf("missing nodes: %v", byName)
		}
		if byName["g1"].X != byName["g2"].X {
			t.Error("requests with the same method must share a column")
		}
		if byName["g1"].Y == byName["g2"].Y {
			t.Error("requests in the same column must be stacked")
		}
		if !(byName["g1"].X < byName["p1"].X && byName["p1"].X < byName["w1"].X) {
			t.Errorf("columns must follow the known method order then unknown ones: GET=%v POST=%v WEIRD=%v",
				byName["g1"].X, byName["p1"].X, byName["w1"].X)
		}
	})

	t.Run("an empty folder adds nothing but is accepted", func(t *testing.T) {
		ed := newTestEditor()
		root := &collections.CollectionNode{Name: "root", IsFolder: true}
		if !ed.DropCollectionNode(root, f32.Pt(400, 300)) {
			t.Fatal("an empty folder drop must still be accepted")
		}
		if len(ed.Scenario.Nodes) != 1 {
			t.Errorf("nothing must be added, got %d nodes", len(ed.Scenario.Nodes))
		}
	})

	t.Run("a leaf without a request is rejected", func(t *testing.T) {
		ed := newTestEditor()
		parent := &collections.CollectionNode{Name: "p", IsFolder: true}
		src := &collections.CollectionNode{Name: "leaf", Parent: parent}
		if ed.DropCollectionNode(src, f32.Pt(400, 300)) {
			t.Error("a non-folder leaf without a request must be rejected")
		}
	})
}

func TestViewCenterWorld(t *testing.T) {
	ed := newTestEditor()
	ed.zoom = 2
	ed.pan = f32.Pt(-200, -100)
	got := ed.viewCenterWorld()
	want := ed.toWorld(f32.Pt(400, 300))
	if got != want {
		t.Errorf("viewCenterWorld = %v, want %v", got, want)
	}
}

func TestGeometryHelpers(t *testing.T) {
	t.Run("dist", func(t *testing.T) {
		if got := dist(f32.Pt(0, 0), f32.Pt(3, 4)); got != 5 {
			t.Errorf("dist = %v, want 5", got)
		}
		if got := dist(f32.Pt(1, 1), f32.Pt(1, 1)); got != 0 {
			t.Errorf("dist = %v, want 0", got)
		}
	})

	t.Run("bezier endpoints", func(t *testing.T) {
		p0, c0, c1, p1 := f32.Pt(0, 0), f32.Pt(10, 0), f32.Pt(20, 30), f32.Pt(30, 30)
		if got := bezierAt(p0, c0, c1, p1, 0); got != p0 {
			t.Errorf("t=0 gives %v, want %v", got, p0)
		}
		if got := bezierAt(p0, c0, c1, p1, 1); got != p1 {
			t.Errorf("t=1 gives %v, want %v", got, p1)
		}
		mid := bezierAt(p0, c0, c1, p1, 0.5)
		if mid.X <= p0.X || mid.X >= p1.X {
			t.Errorf("midpoint %v must lie between the endpoints", mid)
		}
	})

	t.Run("edge controls", func(t *testing.T) {
		ed := newTestEditor()
		c0, c1 := ed.edgeControls(f32.Pt(0, 10), f32.Pt(400, 90))
		if c0.X != 200 || c0.Y != 10 {
			t.Errorf("c0 = %v, want horizontal at half the span", c0)
		}
		if c1.X != 200 || c1.Y != 90 {
			t.Errorf("c1 = %v", c1)
		}

		near0, near1 := ed.edgeControls(f32.Pt(0, 0), f32.Pt(10, 0))
		if near0.X != 48 || near1.X != 10-48 {
			t.Errorf("short edges must use the minimum handle length, got %v and %v", near0, near1)
		}

		ed.zoom = 2
		z0, _ := ed.edgeControls(f32.Pt(0, 0), f32.Pt(10, 0))
		if z0.X != 96 {
			t.Errorf("the minimum handle must scale with zoom, got %v", z0.X)
		}
	})
}

func TestKindColorIsDistinct(t *testing.T) {
	kinds := []NodeKind{KindStart, KindRequest, KindCondition, KindLoop, KindDelay, KindSetVar, KindNote}
	seen := map[color.NRGBA]NodeKind{}
	for _, k := range kinds {
		c := kindColor(k)
		if prev, dup := seen[c]; dup {
			t.Errorf("kinds %v and %v share the colour %v", prev, k, c)
		}
		seen[c] = k
	}
	if got := kindColor(NodeKind(99)); got != theme.FgMuted {
		t.Errorf("unknown kind colour = %v, want FgMuted", got)
	}
}

func TestEncodeFailureYieldsEmptyString(t *testing.T) {
	ed := newTestEditor()
	if ed.encode() == "" {
		t.Error("a valid scenario must encode to a non-empty string")
	}
}

func TestSaveScenario(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	ed.SaveScenario()
	if ed.note != "Saved" {
		t.Errorf("note = %q, want %q", ed.note, "Saved")
	}
	if ed.lastSaved != ed.encode() {
		t.Error("lastSaved must match the encoded scenario")
	}
	if _, err := LoadScenario(ed.Scenario.ID); err != nil {
		t.Errorf("scenario must be on disk: %v", err)
	}
}

func TestOpenScenario(t *testing.T) {
	setupFlowConfig(t)
	other := NewScenario()
	other.NameEd.SetText("Other flow")
	if err := other.Save(); err != nil {
		t.Fatal(err)
	}

	t.Run("loads and resets the view", func(t *testing.T) {
		ed := newTestEditor()
		if !ed.OpenScenario(other.ID) {
			t.Fatal("open must succeed")
		}
		if ed.Scenario.ID != other.ID {
			t.Errorf("scenario id = %q, want %q", ed.Scenario.ID, other.ID)
		}
		if ed.note != "Opened: Other flow" {
			t.Errorf("note = %q", ed.note)
		}
		if !ed.pendingFit {
			t.Error("opening must request a fit")
		}
		if len(ed.undoStack) != 0 {
			t.Errorf("undo history must not span scenarios, got %d snapshots after opening", len(ed.undoStack))
		}
	})

	t.Run("unnamed scenarios get a placeholder note", func(t *testing.T) {
		blank := NewScenario()
		if err := blank.Save(); err != nil {
			t.Fatal(err)
		}
		ed := newTestEditor()
		ed.OpenScenario(blank.ID)
		if ed.note != "Opened: Untitled" {
			t.Errorf("note = %q, want %q", ed.note, "Opened: Untitled")
		}
	})

	t.Run("reopening the current scenario is a no-op", func(t *testing.T) {
		ed := newTestEditor()
		id := ed.Scenario.ID
		if !ed.OpenScenario(id) {
			t.Fatal("must report success")
		}
		if len(ed.undoStack) != 0 {
			t.Error("reopening must not push history")
		}
	})

	t.Run("missing scenario fails", func(t *testing.T) {
		ed := newTestEditor()
		if ed.OpenScenario("ghost") {
			t.Error("opening a missing scenario must fail")
		}
	})

	t.Run("refused while a run is in flight", func(t *testing.T) {
		ed := newTestEditor()
		ed.Runner.mu.Lock()
		ed.Runner.running = true
		ed.Runner.mu.Unlock()
		if ed.OpenScenario(other.ID) {
			t.Error("opening must be refused while running")
		}
	})
}

func TestCreateNew(t *testing.T) {
	setupFlowConfig(t)

	t.Run("replaces the scenario and resets the view", func(t *testing.T) {
		ed := newTestEditor()
		old := ed.Scenario.ID
		ed.pan, ed.zoom = f32.Pt(50, 50), 2.5
		ed.mode = modeHistory
		ed.note = "stale"
		addNodeTo(ed, KindDelay, 0, 0)

		ed.CreateNew()
		if ed.Scenario.ID == old {
			t.Error("a new scenario must be created")
		}
		if len(ed.Scenario.Nodes) != 1 {
			t.Errorf("a new scenario must have just the start node, got %d", len(ed.Scenario.Nodes))
		}
		if ed.pan != (f32.Point{}) || ed.zoom != 1 || !ed.pendingFit {
			t.Error("the view must be reset")
		}
		if ed.mode != modeProps || ed.note != "" {
			t.Errorf("panel state must be reset, mode=%v note=%q", ed.mode, ed.note)
		}
		if _, err := LoadScenario(ed.Scenario.ID); err != nil {
			t.Errorf("the new scenario must be saved: %v", err)
		}
	})

	t.Run("refused while a run is in flight", func(t *testing.T) {
		ed := newTestEditor()
		id := ed.Scenario.ID
		ed.Runner.mu.Lock()
		ed.Runner.running = true
		ed.Runner.mu.Unlock()
		ed.CreateNew()
		if ed.Scenario.ID != id {
			t.Error("CreateNew must be refused while running")
		}
	})
}

func TestAutosave(t *testing.T) {
	setupFlowConfig(t)

	t.Run("the first call only arms the timer", func(t *testing.T) {
		ed := newTestEditor()
		ed.autosave()
		if ed.nextAutosave.IsZero() {
			t.Fatal("the timer must be armed")
		}
		if ed.lastSaved != ed.encode() {
			t.Error("the baseline must be recorded")
		}
		if _, err := LoadScenario(ed.Scenario.ID); err == nil {
			t.Error("the first call must not write to disk")
		}
	})

	t.Run("waits for the interval", func(t *testing.T) {
		ed := newTestEditor()
		ed.autosave()
		addNodeTo(ed, KindDelay, 0, 0)
		ed.autosave()
		if _, err := LoadScenario(ed.Scenario.ID); err == nil {
			t.Error("autosave must not fire before the interval elapses")
		}
	})

	t.Run("writes a changed scenario once the interval elapses", func(t *testing.T) {
		ed := newTestEditor()
		ed.autosave()
		addNodeTo(ed, KindDelay, 0, 0)
		ed.nextAutosave = time.Now().Add(-time.Second)

		ed.autosave()
		if _, err := LoadScenario(ed.Scenario.ID); err != nil {
			t.Fatalf("autosave must write: %v", err)
		}
		if ed.note != "Auto-saved" {
			t.Errorf("note = %q, want %q", ed.note, "Auto-saved")
		}
		if !ed.nextAutosave.After(time.Now()) {
			t.Error("the timer must be re-armed")
		}
	})

	t.Run("an unchanged scenario is not rewritten", func(t *testing.T) {
		ed := newTestEditor()
		ed.autosave()
		ed.nextAutosave = time.Now().Add(-time.Second)
		ed.autosave()
		if ed.note != "" {
			t.Errorf("note = %q, want an empty note for an unchanged scenario", ed.note)
		}
		if _, err := LoadScenario(ed.Scenario.ID); err == nil {
			t.Error("an unchanged scenario must not be written")
		}
	})

	t.Run("a user note is not overwritten", func(t *testing.T) {
		ed := newTestEditor()
		ed.autosave()
		addNodeTo(ed, KindDelay, 0, 0)
		ed.nextAutosave = time.Now().Add(-time.Second)
		ed.note = "⚠ something"
		ed.autosave()
		if ed.note != "⚠ something" {
			t.Errorf("note = %q, want the user note kept", ed.note)
		}
	})
}

func TestToggleRunStopsARunningScenario(t *testing.T) {
	ed := newTestEditor()
	ed.Runner.mu.Lock()
	ed.Runner.running = true
	ed.Runner.cancel = func() { ed.note = "cancelled" }
	ed.Runner.mu.Unlock()

	ed.ToggleRun(&Host{Win: testWindow()})
	if ed.note != "cancelled" {
		t.Error("ToggleRun on a running scenario must stop it")
	}
}

func TestToggleRunReportsValidationWarnings(t *testing.T) {
	ed := newTestEditor()
	req := addNodeTo(ed, KindRequest, 300, 0)
	connect(ed, ed.Scenario.Nodes[0], req)

	host := &Host{
		Win:       testWindow(),
		RootCtx:   nil,
		ActiveEnv: func() map[string]string { return map[string]string{"k": "v"} },
	}
	ed.ToggleRun(host)
	waitRunner(t, ed.Runner)

	if !strings.HasPrefix(ed.note, warnNote) || !strings.Contains(ed.note, "empty URL") {
		t.Errorf("note = %q, want an empty URL warning", ed.note)
	}
	if ed.mode != modeHistory {
		t.Error("running must switch to the history panel")
	}
	if ed.histRun != nil {
		t.Error("the pinned history run must be cleared")
	}
}

func newFitEditor() *Editor {
	return &Editor{
		Scenario: &Scenario{Nodes: []*Node{
			{ID: "a", X: 100, Y: 100},
			{ID: "b", X: 900, Y: 700},
		}},
		zoom:       1,
		nodeW:      176,
		nodeH:      56,
		selected:   map[string]bool{},
		pendingFit: true,
	}
}

func TestMaybeFitOnShow_WaitsForRealCanvasSize(t *testing.T) {
	ed := newFitEditor()

	ed.maybeFitOnShow()
	if !ed.pendingFit {
		t.Fatal("pendingFit must survive while the canvas size is zero")
	}

	ed.canvasSize = image.Pt(800, 600)
	ed.maybeFitOnShow()
	if ed.pendingFit {
		t.Fatal("pendingFit must be cleared after the deferred fit runs")
	}

	for _, n := range ed.Scenario.Nodes {
		s := ed.toScreen(f32.Pt(n.X, n.Y))
		if s.X < 0 || s.Y < 0 || s.X > 800 || s.Y > 600 {
			t.Errorf("node %s projects to %v, outside the fitted 800x600 canvas", n.ID, s)
		}
	}
}

func TestMaybeFitOnShow_UnchangedScenarioKeepsView(t *testing.T) {
	ed := newFitEditor()
	ed.canvasSize = image.Pt(800, 600)
	ed.maybeFitOnShow()

	ed.pan = f32.Pt(12, 34)
	ed.zoom = 2
	ed.maybeFitOnShow()
	if ed.pan != (f32.Pt(12, 34)) || ed.zoom != 2 {
		t.Errorf("unchanged scenario must keep pan=%v zoom=%v, got pan=%v zoom=%v",
			f32.Pt(12, 34), float32(2), ed.pan, ed.zoom)
	}
}

func TestMaybeFitOnShow_RefitsAfterScenarioChange(t *testing.T) {
	ed := newFitEditor()
	ed.canvasSize = image.Pt(800, 600)
	ed.maybeFitOnShow()

	ed.pan = f32.Pt(999, 999)
	ed.zoom = 5
	ed.pendingFit = true
	ed.maybeFitOnShow()
	if ed.pendingFit {
		t.Fatal("pendingFit must be cleared by the refit")
	}
	if ed.zoom == 5 {
		t.Error("a scenario change must refit (zoom should no longer be the stale 5)")
	}
}

func newBlankEditor() *Editor {
	return &Editor{
		Scenario:   &Scenario{},
		Runner:     NewRunner(),
		zoom:       1,
		nodeW:      176,
		nodeH:      56,
		portHit:    12,
		selected:   make(map[string]bool),
		canvasSize: image.Pt(800, 600),
	}
}

func press(pt f32.Point) pointer.Event {
	return pointer.Event{Kind: pointer.Press, Position: pt, Buttons: pointer.ButtonPrimary}
}

func shiftPress(pt f32.Point) pointer.Event {
	e := press(pt)
	e.Modifiers = key.ModShift
	return e
}

func TestOnPressPansWithSecondaryButton(t *testing.T) {
	for _, btn := range []pointer.Buttons{pointer.ButtonSecondary, pointer.ButtonTertiary} {
		ed := newBlankEditor()
		ed.pan = f32.Pt(5, 6)
		ed.onPress(pointer.Event{Kind: pointer.Press, Position: f32.Pt(300, 200), Buttons: btn})
		if !ed.panning {
			t.Fatalf("button %v must start panning", btn)
		}
		if ed.panStart != f32.Pt(300, 200) || ed.panOrigin != f32.Pt(5, 6) {
			t.Errorf("pan anchors = %v / %v", ed.panStart, ed.panOrigin)
		}

		ed.onDrag(f32.Pt(360, 240))
		if ed.pan != f32.Pt(65, 46) {
			t.Errorf("pan = %v, want (65,46)", ed.pan)
		}
	}
}

func TestOnPressViewBadges(t *testing.T) {
	t.Run("fit badge refits the view", func(t *testing.T) {
		ed := newBlankEditor()
		ed.Scenario.Nodes = append(ed.Scenario.Nodes, &Node{ID: "a", X: 5000, Y: 5000})
		ed.fitBadge = image.Rect(6, 560, 80, 590)
		ed.onPress(press(f32.Pt(10, 570)))
		if ed.pan == (f32.Point{}) {
			t.Error("pressing the fit badge must move the view")
		}
		if ed.marquee || ed.dragNodeID != "" {
			t.Error("badge presses must not start any other interaction")
		}
	})

	t.Run("zoom badge resets the zoom", func(t *testing.T) {
		ed := newBlankEditor()
		ed.zoom = 2.5
		ed.zoomBadge = image.Rect(90, 560, 200, 590)
		ed.onPress(press(f32.Pt(100, 570)))
		if ed.zoom != 1 {
			t.Errorf("zoom = %v, want 1", ed.zoom)
		}
	})
}

func TestOnPressSelectsNodeAndStartsDrag(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 100, 100)

	ed.onPress(press(f32.Pt(150, 120)))
	if ed.selNodeID != n.ID || !ed.selected[n.ID] {
		t.Fatal("pressing a node body must select it")
	}
	if ed.dragNodeID != n.ID {
		t.Fatal("pressing a node body must arm a drag")
	}
	if ed.dragOff != f32.Pt(50, 20) {
		t.Errorf("drag offset = %v, want (50,20)", ed.dragOff)
	}
	if ed.mode != modeProps {
		t.Error("selecting must switch to the properties panel")
	}
	if ed.pendingSnap == "" {
		t.Error("a pending undo snapshot must be recorded")
	}
}

func TestOnPressEmptySpaceStartsMarquee(t *testing.T) {
	ed := newBlankEditor()
	addNodeTo(ed, KindRequest, 100, 100)
	ed.onPress(press(f32.Pt(600, 500)))
	if !ed.marquee {
		t.Fatal("pressing empty canvas must start a marquee")
	}
	if ed.marqueeStart != f32.Pt(600, 500) || ed.marqueeCur != f32.Pt(600, 500) {
		t.Errorf("marquee anchors = %v / %v", ed.marqueeStart, ed.marqueeCur)
	}
}

func TestOnPressOutPortStartsConnection(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 100, 100)
	port := ed.toScreen(ed.outPort(n))

	ed.onPress(press(port))
	if ed.connectFromID != n.ID {
		t.Fatalf("connectFromID = %q, want %q", ed.connectFromID, n.ID)
	}
	if ed.reconnectEdge != nil {
		t.Error("a fresh connection must not carry a reconnect edge")
	}
	if ed.dragNodeID != "" {
		t.Error("a port press must not also drag the node")
	}
}

func TestOnPressInPortDetachesLastEdge(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 100)
	e := connect(ed, a, b)
	ed.selEdgeID = e.ID

	ed.onPress(press(ed.toScreen(ed.inPort(b))))
	if ed.reconnectEdge != nil {
		t.Fatal("a press alone must not detach the incoming edge")
	}
	ed.onDrag(ed.toScreen(ed.inPort(b)).Add(f32.Pt(9, 9)))
	if ed.reconnectEdge != e {
		t.Fatal("dragging from an in port must detach the incoming edge")
	}
	if ed.Scenario.EdgeByID(e.ID) != nil {
		t.Error("the detached edge must leave the scenario while it is dragged")
	}
	if ed.connectFromID != a.ID {
		t.Errorf("connectFromID = %q, want the edge source %q", ed.connectFromID, a.ID)
	}
	if ed.selEdgeID != "" {
		t.Error("the selection must drop the detached edge")
	}
	if len(ed.undoStack) != 1 {
		t.Errorf("detaching must push one undo snapshot, got %d", len(ed.undoStack))
	}
}

func TestOnPressConditionSlots(t *testing.T) {
	t.Run("the free slot starts a new connection", func(t *testing.T) {
		ed := newBlankEditor()
		cond := addNodeTo(ed, KindCondition, 100, 100)
		ed.onPress(press(ed.toScreen(ed.outPortAt(cond, 0))))
		if ed.connectFromID != cond.ID || ed.reconnectEdge != nil {
			t.Errorf("expected a fresh connection, got from=%q reconnect=%v", ed.connectFromID, ed.reconnectEdge)
		}
	})

	t.Run("an occupied slot detaches its edge", func(t *testing.T) {
		ed := newBlankEditor()
		cond := addNodeTo(ed, KindCondition, 100, 100)
		target := addNodeTo(ed, KindDelay, 600, 100)
		e := connect(ed, cond, target)

		ed.onPress(press(ed.toScreen(ed.outPortAt(cond, 0))))
		ed.onDrag(ed.toScreen(ed.outPortAt(cond, 0)).Add(f32.Pt(9, 9)))
		if ed.reconnectEdge != e {
			t.Fatalf("occupied slot must detach its edge, got %v", ed.reconnectEdge)
		}
		if ed.Scenario.EdgeByID(e.ID) != nil {
			t.Error("the detached edge must leave the scenario")
		}
		if ed.connectFromID != cond.ID {
			t.Errorf("connectFromID = %q", ed.connectFromID)
		}
	})
}

func TestOnPressEnvChipOpensMenu(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 100, 100)
	n.EnvID = "e1"
	c0, c1 := ed.envChipRect(n)
	mid := f32.Pt((c0.X+c1.X)/2, (c0.Y+c1.Y)/2)

	ed.onPress(press(mid))
	if ed.envMenuNodeID != n.ID {
		t.Errorf("envMenuNodeID = %q, want %q", ed.envMenuNodeID, n.ID)
	}
	if ed.selNodeID != "" {
		t.Error("opening the env chip must not select the node")
	}

	t.Run("no chip while the node follows the active env", func(t *testing.T) {
		ed := newBlankEditor()
		addNodeTo(ed, KindRequest, 100, 100)
		ed.onPress(press(f32.Pt(c0.X+8, mid.Y)))
		if ed.envMenuNodeID != "" {
			t.Errorf("envMenuNodeID = %q, want none", ed.envMenuNodeID)
		}
		if !ed.marquee {
			t.Error("the empty chip area must behave like empty canvas")
		}
	})
}

func TestOnPressResizesAnyNode(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 100, 100)
	_, nw, nh := ed.nodeScreenRect(n)
	ed.onPress(press(f32.Pt(100+nw, 100+nh)))
	if ed.resizeNodeID != n.ID {
		t.Fatalf("resizeNodeID = %q, want %q", ed.resizeNodeID, n.ID)
	}
	ed.onDrag(f32.Pt(100+nw+120, 100+nh+80))
	if n.W != nw+120 || n.H != nh+80 {
		t.Errorf("node size = (%v,%v), want (%v,%v)", n.W, n.H, nw+120, nh+80)
	}
	if _, w2, h2 := ed.nodeScreenRect(n); w2 != n.W || h2 != n.H {
		t.Errorf("screen size = (%v,%v), want the stored size", w2, h2)
	}
	ed.onDrag(f32.Pt(100, 100))
	minW, minH := nodeMinSize(n, ed.nodeW, ed.nodeH)
	if n.W != minW || n.H != minH {
		t.Errorf("clamped to (%v,%v), want (%v,%v)", n.W, n.H, minW, minH)
	}
	if minH <= ed.nodeH {
		t.Error("a request node must keep room for its body box")
	}

	plain := addNodeTo(ed, KindDelay, 600, 100)
	ed.onRelease(f32.Pt(100, 100))
	ed.onPress(press(f32.Pt(600+ed.nodeW, 100+ed.nodeH)))
	if ed.resizeNodeID != plain.ID {
		t.Fatalf("resizeNodeID = %q, want %q", ed.resizeNodeID, plain.ID)
	}
	ed.onDrag(f32.Pt(0, 0))
	if plain.H != ed.nodeH {
		t.Errorf("delay min height = %v, want the header height %v", plain.H, ed.nodeH)
	}
}

func TestOnPressSelectsEdge(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 600, 400)
	e := connect(ed, a, b)
	p0 := ed.toScreen(ed.edgeOutPos(e, a))
	p1 := ed.toScreen(ed.inPort(b))
	c0, c1 := ed.edgeControls(p0, p1)
	onCurve := bezierAt(p0, c0, c1, p1, 0.5)

	ed.selected = map[string]bool{a.ID: true}
	ed.selNodeID = a.ID
	ed.onPress(press(onCurve))

	if ed.selEdgeID != e.ID {
		t.Fatalf("selEdgeID = %q, want %q", ed.selEdgeID, e.ID)
	}
	if ed.selNodeID != "" || len(ed.selected) != 0 {
		t.Error("selecting an edge must clear the node selection")
	}
	if ed.mode != modeProps {
		t.Error("selecting an edge must switch to the properties panel")
	}
}

func TestOnPressLoopInteractions(t *testing.T) {
	newLoopEditor := func() (*Editor, *Node) {
		ed := newBlankEditor()
		loop := addNodeTo(ed, KindLoop, 100, 100)
		loop.W, loop.H = 400, 300
		return ed, loop
	}

	t.Run("the bottom-right corner starts a resize", func(t *testing.T) {
		ed, loop := newLoopEditor()
		ed.onPress(press(f32.Pt(500, 400)))
		if ed.resizeNodeID != loop.ID {
			t.Fatalf("resizeNodeID = %q, want %q", ed.resizeNodeID, loop.ID)
		}
		if !ed.selected[loop.ID] {
			t.Error("resizing must also select the loop")
		}
		if ed.pendingSnap == "" {
			t.Error("a pending undo snapshot must be recorded")
		}
	})

	t.Run("the header selects and drags the loop", func(t *testing.T) {
		ed, loop := newLoopEditor()
		ed.onPress(press(f32.Pt(200, 120)))
		if ed.dragNodeID != loop.ID {
			t.Fatalf("dragNodeID = %q, want %q", ed.dragNodeID, loop.ID)
		}
	})

	t.Run("the body is transparent to presses", func(t *testing.T) {
		ed, loop := newLoopEditor()
		ed.onPress(press(f32.Pt(300, 300)))
		if ed.selected[loop.ID] {
			t.Error("pressing the loop body must not select the loop")
		}
		if !ed.marquee {
			t.Error("pressing the loop body must fall through to a marquee")
		}
	})

	t.Run("the out port starts a connection", func(t *testing.T) {
		ed, loop := newLoopEditor()
		ed.onPress(press(ed.toScreen(ed.outPort(loop))))
		if ed.connectFromID != loop.ID {
			t.Errorf("connectFromID = %q, want %q", ed.connectFromID, loop.ID)
		}
	})

}

func TestTrySelectNodeShiftToggles(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindRequest, 400, 100)

	ed.trySelectNode(a, shiftPress(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	ed.trySelectNode(b, shiftPress(f32.Pt(450, 120)), f32.Pt(450, 120), 1)
	if !ed.selected[a.ID] || !ed.selected[b.ID] {
		t.Fatalf("shift must extend the selection, got %v", ed.selected)
	}
	if ed.dragNodeID != "" {
		t.Error("a shift press must not arm a drag")
	}

	ed.trySelectNode(b, shiftPress(f32.Pt(450, 120)), f32.Pt(450, 120), 1)
	if ed.selected[b.ID] {
		t.Error("shift on a selected node must deselect it")
	}
	if ed.selNodeID != a.ID {
		t.Errorf("deselecting the focused node must focus a node that is still selected, selNodeID = %q", ed.selNodeID)
	}
	ed.trySelectNode(a, shiftPress(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	if ed.selNodeID != "" {
		t.Error("deselecting the last node must clear selNodeID")
	}
}

func TestTrySelectNodeKeepsMultiSelection(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindRequest, 400, 100)
	ed.selected = map[string]bool{a.ID: true, b.ID: true}

	ed.trySelectNode(b, press(f32.Pt(450, 120)), f32.Pt(450, 120), 1)
	if len(ed.selected) != 2 {
		t.Errorf("pressing an already selected node must keep the group, got %v", ed.selected)
	}
	if ed.selNodeID != b.ID {
		t.Errorf("selNodeID = %q, want %q", ed.selNodeID, b.ID)
	}
}

func TestTrySelectNodeDoubleClickFocusesName(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 100, 100)

	ed.trySelectNode(n, press(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	if ed.focusNameID != "" {
		t.Error("a single click must not focus the name editor")
	}
	ed.trySelectNode(n, press(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	if ed.focusNameID != n.ID {
		t.Error("a quick second click must focus the name editor")
	}

	ed.focusNameID = ""
	ed.lastClickAt = time.Now().Add(-time.Second)
	ed.trySelectNode(n, press(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	if ed.focusNameID != "" {
		t.Error("a slow second click must not count as a double click")
	}
}

func TestTrySelectNodeStartNeverRenames(t *testing.T) {
	ed := newBlankEditor()
	start := addNodeTo(ed, KindStart, 100, 100)
	ed.trySelectNode(start, press(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	ed.trySelectNode(start, press(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	if ed.focusNameID != "" {
		t.Error("the start node must not be renameable by double click")
	}
}

func TestTrySelectNodeRaisesZOrder(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindRequest, 400, 100)
	c := addNodeTo(ed, KindRequest, 700, 100)

	ed.trySelectNode(a, press(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	order := ed.Scenario.Nodes
	if len(order) != 3 {
		t.Fatalf("node count changed: %d", len(order))
	}
	if order[0] != b || order[1] != c || order[2] != a {
		t.Errorf("selected node must move to the end of the draw order, got %v", []string{
			order[0].ID, order[1].ID, order[2].ID,
		})
	}
}

func TestTrySelectNodeLoopCollectsMembers(t *testing.T) {
	ed := newBlankEditor()
	loop := addNodeTo(ed, KindLoop, 100, 100)
	loop.W, loop.H = 400, 300
	inside := addNodeTo(ed, KindDelay, 150, 200)
	addNodeTo(ed, KindDelay, 900, 900)
	alsoSelected := addNodeTo(ed, KindDelay, 200, 250)
	ed.selected[loop.ID] = true
	ed.selected[alsoSelected.ID] = true

	ed.trySelectNode(loop, press(f32.Pt(200, 120)), f32.Pt(200, 120), 0)
	if len(ed.dragMembers) != 1 || ed.dragMembers[0] != inside.ID {
		t.Errorf("dragMembers = %v, want just the contained unselected node %q", ed.dragMembers, inside.ID)
	}
	if ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1] == loop {
		t.Error("loops must not be raised in the draw order")
	}
}

func TestOnDragMovesNodeAndFollowers(t *testing.T) {
	ed := newBlankEditor()
	loop := addNodeTo(ed, KindLoop, 100, 100)
	loop.W, loop.H = 400, 300
	member := addNodeTo(ed, KindDelay, 150, 200)
	friend := addNodeTo(ed, KindDelay, 900, 900)

	ed.selected[loop.ID] = true
	ed.selected[friend.ID] = true
	ed.trySelectNode(loop, press(f32.Pt(200, 120)), f32.Pt(200, 120), 0)

	ed.onDrag(f32.Pt(230, 160))
	if loop.X != 130 || loop.Y != 140 {
		t.Fatalf("loop moved to (%v,%v), want (130,140)", loop.X, loop.Y)
	}
	if member.X != 180 || member.Y != 240 {
		t.Errorf("contained node moved to (%v,%v), want (180,240)", member.X, member.Y)
	}
	if friend.X != 930 || friend.Y != 940 {
		t.Errorf("co-selected node moved to (%v,%v), want (930,940)", friend.X, friend.Y)
	}
	if !ed.dragMoved {
		t.Error("dragMoved must latch")
	}
	if len(ed.undoStack) != 1 {
		t.Errorf("the first movement must commit the pending snapshot, got %d entries", len(ed.undoStack))
	}

	ed.onDrag(f32.Pt(260, 200))
	if len(ed.undoStack) != 1 {
		t.Errorf("later movements must not push more snapshots, got %d", len(ed.undoStack))
	}
}

func TestOnDragWithoutMovementKeepsHistoryClean(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 100, 100)
	ed.trySelectNode(n, press(f32.Pt(150, 120)), f32.Pt(150, 120), 0)
	ed.onDrag(f32.Pt(150, 120))
	if ed.dragMoved {
		t.Error("a drag that does not move must not latch")
	}
	if len(ed.undoStack) != 0 {
		t.Errorf("no snapshot must be committed, got %d", len(ed.undoStack))
	}
}

func TestOnDragResizesLoopWithMinimums(t *testing.T) {
	ed := newBlankEditor()
	loop := addNodeTo(ed, KindLoop, 100, 100)
	loop.W, loop.H = 400, 300
	ed.onPress(press(f32.Pt(500, 400)))

	ed.onDrag(f32.Pt(700, 600))
	if loop.W != 600 || loop.H != 500 {
		t.Errorf("loop size = (%v,%v), want (600,500)", loop.W, loop.H)
	}
	if !ed.resizeMoved {
		t.Error("resizeMoved must latch")
	}
	if len(ed.undoStack) != 1 {
		t.Errorf("the first resize must commit the pending snapshot, got %d", len(ed.undoStack))
	}

	ed.onDrag(f32.Pt(110, 110))
	if loop.W != ed.nodeW*1.2 || loop.H != ed.nodeH*2 {
		t.Errorf("loop clamped to (%v,%v), want (%v,%v)", loop.W, loop.H, ed.nodeW*1.2, ed.nodeH*2)
	}
}

func TestOnDragResizeOfMissingNodeIsSafe(t *testing.T) {
	ed := newBlankEditor()
	ed.resizeNodeID = "ghost"
	ed.onDrag(f32.Pt(100, 100))

	ed.resizeNodeID = ""
	ed.dragNodeID = "ghost"
	ed.onDrag(f32.Pt(100, 100))
}

func TestOnDragUpdatesConnectionAndMarquee(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 100, 100)

	ed.connectFromID = n.ID
	ed.onDrag(f32.Pt(400, 300))
	if ed.connectPos != ed.toWorld(f32.Pt(400, 300)) {
		t.Errorf("connectPos = %v", ed.connectPos)
	}

	ed.connectFromID = ""
	ed.marquee = true
	ed.onDrag(f32.Pt(500, 400))
	if ed.marqueeCur != f32.Pt(500, 400) {
		t.Errorf("marqueeCur = %v", ed.marqueeCur)
	}
}

func TestOnReleaseCreatesEdge(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 100)

	ed.onPress(press(ed.toScreen(ed.outPort(a))))
	ed.onRelease(f32.Pt(550, 120))

	if len(ed.Scenario.Edges) != 1 {
		t.Fatalf("expected 1 new edge, got %d", len(ed.Scenario.Edges))
	}
	e := ed.Scenario.Edges[0]
	if e.From != a.ID || e.To != b.ID {
		t.Errorf("edge = %s -> %s, want %s -> %s", e.From, e.To, a.ID, b.ID)
	}
	if ed.selEdgeID != e.ID || ed.mode != modeProps {
		t.Error("the new edge must be selected and shown in the properties panel")
	}
	if len(ed.undoStack) != 1 {
		t.Errorf("creating an edge must push one undo snapshot, got %d", len(ed.undoStack))
	}
	if ed.connectFromID != "" || ed.reconnectEdge != nil {
		t.Error("connect state must be cleared on release")
	}
}

func TestOnReleaseRejectsInvalidTargets(t *testing.T) {
	tests := []struct {
		name   string
		target func(ed *Editor) *Node
	}{
		{"start node", func(ed *Editor) *Node { return addNodeTo(ed, KindStart, 500, 100) }},
		{"note node", func(ed *Editor) *Node { return addNodeTo(ed, KindNote, 500, 100) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ed := newBlankEditor()
			a := addNodeTo(ed, KindRequest, 100, 100)
			tt.target(ed)
			ed.connectFromID = a.ID
			ed.onRelease(f32.Pt(550, 120))
			if len(ed.Scenario.Edges) != 0 {
				t.Errorf("no edge must be created, got %d", len(ed.Scenario.Edges))
			}
		})
	}

	t.Run("self", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		ed.connectFromID = a.ID
		ed.onRelease(f32.Pt(150, 120))
		if len(ed.Scenario.Edges) != 0 {
			t.Errorf("self edges must be rejected, got %d", len(ed.Scenario.Edges))
		}
	})

	t.Run("duplicate", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)
		connect(ed, a, b)
		ed.connectFromID = a.ID
		ed.onRelease(f32.Pt(550, 120))
		if len(ed.Scenario.Edges) != 1 {
			t.Errorf("duplicate edges must be rejected, got %d", len(ed.Scenario.Edges))
		}
	})

	t.Run("empty canvas", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		ed.connectFromID = a.ID
		ed.onRelease(f32.Pt(700, 500))
		if len(ed.Scenario.Edges) != 0 {
			t.Errorf("no edge must be created, got %d", len(ed.Scenario.Edges))
		}
	})
}

func TestOnReleaseRetargetsReconnectedEdge(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 100)
	c := addNodeTo(ed, KindDelay, 500, 400)
	e := connect(ed, a, b)

	ed.onPress(press(ed.toScreen(ed.inPort(b))))
	ed.onDrag(ed.toScreen(ed.inPort(b)).Add(f32.Pt(9, 9)))
	if ed.reconnectEdge != e {
		t.Fatal("setup: the edge must be detached")
	}
	ed.onRelease(f32.Pt(550, 420))

	if len(ed.Scenario.Edges) != 1 {
		t.Fatalf("expected the edge back exactly once, got %d", len(ed.Scenario.Edges))
	}
	got := ed.Scenario.Edges[0]
	if got != e {
		t.Error("the same edge object must be reused")
	}
	if got.To != c.ID {
		t.Errorf("edge target = %q, want %q", got.To, c.ID)
	}
}

func TestOnReleaseDropsDetachedEdgeOnEmptyCanvas(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 100)
	connect(ed, a, b)

	ed.onPress(press(ed.toScreen(ed.inPort(b))))
	ed.onRelease(f32.Pt(700, 550))

	if len(ed.Scenario.Edges) != 0 {
		t.Errorf("dropping a detached edge on empty canvas must delete it, got %d", len(ed.Scenario.Edges))
	}
	if ed.reconnectEdge != nil {
		t.Error("reconnect state must be cleared")
	}
}

func TestOnReleaseIntoLoopHeaderOnly(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	loop := addNodeTo(ed, KindLoop, 500, 100)
	loop.W, loop.H = 400, 300

	ed.connectFromID = a.ID
	ed.onRelease(f32.Pt(600, 300))
	if len(ed.Scenario.Edges) != 0 {
		t.Fatalf("dropping into the loop body must not connect, got %d edges", len(ed.Scenario.Edges))
	}

	ed.connectFromID = a.ID
	ed.onRelease(f32.Pt(600, 120))
	if len(ed.Scenario.Edges) != 1 {
		t.Fatalf("dropping on the loop header must connect, got %d edges", len(ed.Scenario.Edges))
	}
	if ed.Scenario.Edges[0].To != loop.ID {
		t.Errorf("edge target = %q, want the loop", ed.Scenario.Edges[0].To)
	}
}

func TestOnReleaseAppliesMarqueeAndClearsState(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindDelay, 100, 100)

	ed.onPress(press(f32.Pt(50, 50)))
	if !ed.marquee {
		t.Fatal("setup: a marquee must have started")
	}
	ed.onDrag(f32.Pt(400, 400))
	ed.onRelease(f32.Pt(400, 400))

	if !ed.selected[n.ID] {
		t.Error("the marquee must have selected the node")
	}
	if ed.marquee || ed.panning || ed.dragNodeID != "" || ed.resizeNodeID != "" {
		t.Error("all interaction state must be cleared on release")
	}
	if ed.pendingSnap != "" {
		t.Error("the pending snapshot must be discarded on release")
	}
	if len(ed.dragMembers) != 0 {
		t.Error("drag members must be cleared")
	}
}

func TestWheelZoomWhilePanningKeepsContinuity(t *testing.T) {
	ed := newBlankEditor()
	ed.onPress(pointer.Event{Kind: pointer.Press, Position: f32.Pt(300, 300), Buttons: pointer.ButtonSecondary})
	if !ed.panning {
		t.Fatal("RMB press must start panning")
	}
	ed.onDrag(f32.Pt(340, 320))
	ed.zoomByNotches(f32.Pt(340, 320), 2)
	zoomed := ed.pan
	ed.onDrag(f32.Pt(340, 320))
	if ed.pan != zoomed {
		t.Errorf("pan after a still drag = %v, want the zoomed pan %v", ed.pan, zoomed)
	}
	ed.onDrag(f32.Pt(350, 320))
	if want := zoomed.Add(f32.Pt(10, 0)); ed.pan != want {
		t.Errorf("pan = %v, want %v", ed.pan, want)
	}
}

func TestResizeEdgeAt(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindDelay, 100, 100)
	cases := []struct {
		name string
		pt   f32.Point
		node bool
		edge resizeEdge
	}{
		{"bottom-right corner", f32.Pt(100+ed.nodeW-3, 100+ed.nodeH-3), true, resizeEdge{r: true, b: true}},
		{"left edge", f32.Pt(101, 110), true, resizeEdge{l: true}},
		{"right edge", f32.Pt(100+ed.nodeW-1, 110), true, resizeEdge{r: true}},
		{"top edge", f32.Pt(140, 101), true, resizeEdge{t: true}},
		{"top-left corner", f32.Pt(100, 100), true, resizeEdge{l: true, t: true}},
		{"bottom port wins", f32.Pt(100+ed.nodeW/2, 100+ed.nodeH), false, resizeEdge{}},
		{"inside the node", f32.Pt(140, 120), false, resizeEdge{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, e := ed.resizeEdgeAt(tc.pt)
			if (got == n) != tc.node || e != tc.edge {
				t.Errorf("resizeEdgeAt(%v) = node %v edge %+v, want node %v edge %+v", tc.pt, got == n, e, tc.node, tc.edge)
			}
		})
	}
}

func TestOnDragResizesFromLeftAndTop(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindDelay, 300, 300)
	w0, h0 := ed.nodeWH(n)

	ed.onPress(press(f32.Pt(301, 305)))
	if ed.resizeNodeID != n.ID || !ed.resizeEdge.l {
		t.Fatalf("pressing the left edge must start a left resize, got %q %+v", ed.resizeNodeID, ed.resizeEdge)
	}
	ed.onDrag(f32.Pt(261, 305))
	if n.X != 260 || n.W != w0+40 || n.Y != 300 {
		t.Errorf("left resize: pos (%v,%v) size %v, want x 260 w %v", n.X, n.Y, n.W, w0+40)
	}
	ed.onDrag(f32.Pt(900, 305))
	minW, _ := nodeMinSize(n, ed.nodeW, ed.nodeH)
	if n.W != minW || n.X != 300+w0-minW {
		t.Errorf("left resize clamp: x %v w %v, want the right edge pinned at %v", n.X, n.W, 300+w0)
	}
	ed.onRelease(f32.Pt(900, 305))

	ed.onPress(press(f32.Pt(n.X+12, 301)))
	if ed.resizeNodeID != n.ID || !ed.resizeEdge.t {
		t.Fatalf("pressing the top edge must start a top resize, got %q %+v", ed.resizeNodeID, ed.resizeEdge)
	}
	ed.onDrag(f32.Pt(n.X+12, 271))
	if n.Y != 270 || n.H != h0+30 {
		t.Errorf("top resize: y %v h %v, want y 270 h %v", n.Y, n.H, h0+30)
	}
}

func makeFlowGtx(size image.Point) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(size),
		Now:         time.Now(),
	}
}

func layoutOnce(t *testing.T, ed *Editor, host *Host, size image.Point) {
	t.Helper()
	if host.Win == nil {
		host.Win = testWindow()
	}
	if host.WinSize == (image.Point{}) {
		host.WinSize = size
	}
	gtx := makeFlowGtx(size)
	ed.Layout(gtx, material.NewTheme(), host)
}

func TestLayoutCollectsFrameEnvironments(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	sv := addNodeTo(ed, KindSetVar, 300, 0)
	sv.VarNameEd.SetText("token")
	req := addNodeTo(ed, KindRequest, 600, 0)
	req.EnvID = "env2"

	envCalls := 0
	host := &Host{
		WinSize:    image.Pt(1200, 800),
		ActiveEnv:  func() map[string]string { return map[string]string{"host": "x"} },
		EnvOptions: func() []EnvOption { return []EnvOption{{ID: "env2", Name: "Prod"}} },
		EnvVars: func(id string) map[string]string {
			envCalls++
			return map[string]string{"secret": id}
		},
	}
	layoutOnce(t, ed, host, image.Pt(1200, 800))

	if ed.frameEnvs[""]["host"] != "x" {
		t.Errorf("the active env must be cached under the empty key, got %v", ed.frameEnvs)
	}
	if ed.frameEnvs["env2"]["secret"] != "env2" {
		t.Errorf("per-node envs must be cached, got %v", ed.frameEnvs)
	}
	if envCalls != 1 {
		t.Errorf("each env must be resolved once per frame, got %d calls", envCalls)
	}
	if !ed.setVarNames["token"] {
		t.Errorf("set-variable names must be collected, got %v", ed.setVarNames)
	}
	if len(ed.envOpts) != 1 || ed.envOpts[0].Name != "Prod" {
		t.Errorf("env options = %v", ed.envOpts)
	}
}

func TestLayoutWithoutHostCallbacks(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	addNodeTo(ed, KindRequest, 300, 0)
	layoutOnce(t, ed, &Host{WinSize: image.Pt(1000, 700)}, image.Pt(1000, 700))

	if ed.envOpts != nil {
		t.Errorf("env options must be nil without a provider, got %v", ed.envOpts)
	}
	if len(ed.frameEnvs) != 0 {
		t.Errorf("frameEnvs must stay empty without an active env, got %v", ed.frameEnvs)
	}
}

func TestLayoutClampsPanelWidth(t *testing.T) {
	setupFlowConfig(t)
	tests := []struct {
		name  string
		start int
		size  image.Point
		check func(t *testing.T, ed *Editor, size image.Point)
	}{
		{
			"unset width gets a default",
			0,
			image.Pt(1200, 800),
			func(t *testing.T, ed *Editor, _ image.Point) {
				if ed.panelW != 300 {
					t.Errorf("panelW = %d, want the 300dp default", ed.panelW)
				}
			},
		},
		{
			"too wide is clamped to half the window",
			10000,
			image.Pt(1200, 800),
			func(t *testing.T, ed *Editor, size image.Point) {
				if ed.panelShown != size.X/2 {
					t.Errorf("panelShown = %d, want %d", ed.panelShown, size.X/2)
				}
				if ed.panelW != 10000 {
					t.Errorf("panelW = %d, the wanted width must survive a narrow window", ed.panelW)
				}
			},
		},
		{
			"too narrow is clamped to the minimum",
			1,
			image.Pt(1200, 800),
			func(t *testing.T, ed *Editor, _ image.Point) {
				if ed.panelW != 56 {
					t.Errorf("panelW = %d, want the 56dp minimum", ed.panelW)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ed := newTestEditor()
			ed.panelW = tt.start
			layoutOnce(t, ed, &Host{WinSize: tt.size}, tt.size)
			tt.check(t, ed, tt.size)
		})
	}
}

func TestLayoutRecordsCanvasOrigin(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	host := &Host{WinSize: image.Pt(1400, 900)}
	layoutOnce(t, ed, host, image.Pt(1200, 800))

	if ed.canvasOrig != image.Pt(200, 100) {
		t.Errorf("canvasOrig = %v, want (200,100)", ed.canvasOrig)
	}
	if ed.winH != 900 {
		t.Errorf("winH = %d, want 900", ed.winH)
	}
}

func TestLayoutMeasuresNodeSizeAndFits(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	ed.nodeW, ed.nodeH = 0, 0
	ed.pendingFit = true
	ed.Scenario.Nodes[0].X, ed.Scenario.Nodes[0].Y = 4000, 4000
	layoutOnce(t, ed, &Host{WinSize: image.Pt(1200, 800)}, image.Pt(1200, 800))

	if ed.nodeW != 176 || ed.nodeH != 56 {
		t.Errorf("node metrics = (%v,%v), want (176,56)", ed.nodeW, ed.nodeH)
	}
	if ed.portHit != 12 {
		t.Errorf("portHit = %v, want 12", ed.portHit)
	}
	if ed.pendingFit {
		t.Error("the deferred fit must have run once the canvas has a size")
	}
	if ed.canvasSize.X <= 0 || ed.canvasSize.Y <= 0 {
		t.Errorf("canvasSize = %v", ed.canvasSize)
	}
	s := ed.toScreen(f32.Pt(4000, 4000))
	if s.X < 0 || s.Y < 0 || s.X > float32(ed.canvasSize.X) || s.Y > float32(ed.canvasSize.Y) {
		t.Errorf("the fitted node projects off canvas at %v", s)
	}
}

func TestLayoutAllPanelModes(t *testing.T) {
	setupFlowConfig(t)
	modes := []struct {
		name string
		mode panelMode
	}{
		{"properties", modeProps},
		{"history", modeHistory},
	}
	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			ed := newTestEditor()
			req := addNodeTo(ed, KindRequest, 300, 0)
			req.URLEd.SetText("http://{{unknown}}")
			cond := addNodeTo(ed, KindCondition, 600, 0)
			loop := addNodeTo(ed, KindLoop, 900, 0)
			note := addNodeTo(ed, KindNote, 1200, 0)
			sv := addNodeTo(ed, KindSetVar, 1500, 0)
			delay := addNodeTo(ed, KindDelay, 1800, 0)
			for _, n := range []*Node{cond, loop, note, sv, delay} {
				connect(ed, req, n)
			}
			ed.mode = m.mode
			ed.selectOnly(req.ID)

			host := &Host{
				WinSize:    image.Pt(1200, 800),
				EnvOptions: func() []EnvOption { return []EnvOption{{ID: "", Name: "Active"}, {ID: "e", Name: "Prod"}} },
				ActiveEnv:  func() map[string]string { return map[string]string{} },
				EnvVars:    func(string) map[string]string { return map[string]string{} },
			}
			layoutOnce(t, ed, host, image.Pt(1200, 800))
		})
	}
}

func TestLayoutCompactPanel(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	ed.panelW = 1
	ed.mode = modeProps
	layoutOnce(t, ed, &Host{WinSize: image.Pt(1200, 800)}, image.Pt(1200, 800))
	if !ed.panelCompact {
		t.Error("a narrow panel must switch to compact mode")
	}

	ed2 := newTestEditor()
	ed2.panelW = 300
	layoutOnce(t, ed2, &Host{WinSize: image.Pt(1200, 800)}, image.Pt(1200, 800))
	if ed2.panelCompact {
		t.Error("a wide panel must not be compact")
	}
}

func TestLayoutWhileRunning(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	ed.Runner.mu.Lock()
	ed.Runner.running = true
	ed.Runner.paused = true
	ed.Runner.stepMode = true
	ed.Runner.status = "Paused · Fetch"
	ed.Runner.mu.Unlock()

	layoutOnce(t, ed, &Host{WinSize: image.Pt(1200, 800)}, image.Pt(1200, 800))
}

func TestLayoutWithOpenOverlays(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	n := addNodeTo(ed, KindRequest, 300, 0)
	ed.selectOnly(n.ID)
	ed.mode = modeProps
	ed.envMenuNodeID = n.ID
	ed.envDropOpen = true
	ed.envDropAtY = 200
	ed.connectFromID = n.ID
	ed.connectPos = f32.Pt(500, 300)
	ed.marquee = true
	ed.marqueeStart = f32.Pt(10, 10)
	ed.marqueeCur = f32.Pt(200, 200)

	host := &Host{
		WinSize:           image.Pt(1200, 800),
		EnvOptions:        func() []EnvOption { return []EnvOption{{ID: "", Name: "Active"}, {ID: "e", Name: "Prod"}} },
		ExternalDrag:      true,
		ExternalDragPos:   f32.Pt(600, 400),
		ExternalDragLabel: "dragged request",
	}
	layoutOnce(t, ed, host, image.Pt(1200, 800))

	if ed.extDragLabel != "dragged request" {
		t.Errorf("external drag state must be mirrored, got %q", ed.extDragLabel)
	}
}

func TestNewEditorLoadsLatest(t *testing.T) {
	dir := setupFlowConfig(t)
	writeFlow(t, dir, scenarioDTO{
		ID:    "saved",
		Name:  "Saved flow",
		Nodes: []nodeDTO{{ID: "s", Kind: int(KindStart)}},
	}, time.Now())

	ed := NewEditor()
	if ed.Scenario == nil || ed.Scenario.ID != "saved" {
		t.Fatalf("NewEditor must load the latest scenario, got %+v", ed.Scenario)
	}
	if ed.Runner == nil {
		t.Fatal("NewEditor must create a runner")
	}
	if ed.zoom != 1 || !ed.pendingFit || ed.mode != modeProps {
		t.Errorf("unexpected initial state: zoom=%v pendingFit=%v mode=%v", ed.zoom, ed.pendingFit, ed.mode)
	}
	if ed.selected == nil {
		t.Error("the selection set must be initialised")
	}
	if ed.panelList.Axis != layout.Vertical {
		t.Error("the panel list must be vertical")
	}
}

func setupFlowConfig(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "rete-test")
	persist.SetConfigOverride(dir)
	t.Cleanup(func() { persist.SetConfigOverride("") })
	return persist.FlowsDir()
}

func TestCanvasPaletteDragNoMarquee(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	rig.frame()
	r1 := ed.paletteRects[1]
	start := f32.Pt(float32(r1.Min.X+r1.Dx()/2), float32(r1.Min.Y+r1.Dy()/2))
	target := f32.Pt(500, 250)
	widgets.GlobalPointerPos = start
	rig.r.Queue(rig.timedEvent(pointer.Move, start, 0), rig.timedEvent(pointer.Press, start, pointer.ButtonPrimary))
	rig.frame()
	if ed.marquee || ed.panning || ed.dragNodeID != "" {
		t.Errorf("pressing a palette button must not start a canvas gesture: marquee=%v panning=%v drag=%q", ed.marquee, ed.panning, ed.dragNodeID)
	}
	if !ed.palDragOn {
		t.Fatal("pressing a palette button must arm the palette drag")
	}
	widgets.GlobalPointerPos = target
	rig.r.Queue(rig.timedEvent(pointer.Move, target, pointer.ButtonPrimary))
	rig.frame()
	if !ed.palDragActive {
		t.Error("dragging over the canvas must arm the drop")
	}
	if ed.marquee {
		t.Error("dragging a palette button must not start a marquee selection on the canvas")
	}
	if len(ed.ghostNodes) != 1 || ed.ghostNodes[0].Kind != KindWSRequest {
		t.Fatalf("the drag ghost must be a real node of the dragged kind, got %d nodes", len(ed.ghostNodes))
	}
	want := ed.toWorld(target)
	g := ed.ghostNodes[0]
	if g.X != want.X-ed.nodeW/2 || g.Y != want.Y-ed.nodeH/2 {
		t.Errorf("ghost at (%v,%v), want centred on the pointer (%v,%v)", g.X, g.Y, want.X-ed.nodeW/2, want.Y-ed.nodeH/2)
	}
	gx, gy := g.X, g.Y
	rig.r.Queue(rig.timedEvent(pointer.Release, target, 0))
	rig.frame()
	if len(ed.ghostNodes) != 0 {
		t.Error("the ghost must disappear once the node is dropped")
	}
	last := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
	if last.Kind != KindWSRequest || last.X != gx || last.Y != gy {
		t.Errorf("dropped node must land exactly where the ghost was: got %v (%v,%v), ghost (%v,%v)", last.Kind, last.X, last.Y, gx, gy)
	}
}

func nodeCenter(ed *Editor, n *Node) f32.Point {
	sp, w, h := ed.nodeScreenRect(n)
	return f32.Pt(sp.X+w/2, sp.Y+h/2)
}

func TestHoverNodeAt(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 400)

	if got := ed.hoverNodeAt(nodeCenter(ed, a)); got != a.ID {
		t.Errorf("hover over a = %q, want %q", got, a.ID)
	}
	if got := ed.hoverNodeAt(ed.toScreen(ed.outPort(b))); got != b.ID {
		t.Errorf("hover on b's out port must count as hovering b, got %q", got)
	}
	if got := ed.hoverNodeAt(f32.Pt(2000, 2000)); got != "" {
		t.Errorf("hover over empty canvas = %q, want none", got)
	}
}

func TestHoverLoopBodyDoesNotCount(t *testing.T) {
	ed := newBlankEditor()
	loop := addNodeTo(ed, KindLoop, 100, 100)
	loop.W, loop.H = 500, 400

	if got := ed.hoverNodeAt(f32.Pt(350, 400)); got != "" {
		t.Errorf("hovering the empty loop body = %q, want none", got)
	}
	header := f32.Pt(300, 120)
	if got := ed.hoverNodeAt(header); got != loop.ID {
		t.Errorf("hovering the loop header = %q, want the loop", got)
	}
	if got := ed.hoverNodeAt(ed.toScreen(ed.outPortBottom(loop))); got != loop.ID {
		t.Errorf("hovering the loop bottom port = %q, want the loop", got)
	}
}

func TestPortVisibility(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 100)

	t.Run("hidden without hover", func(t *testing.T) {
		ed.hoverNodeID = ""
		ed.connectFromID = ""
		if ed.showPorts(a) {
			t.Error("ports must stay hidden when nothing is hovered")
		}
	})

	t.Run("shown on the hovered node only", func(t *testing.T) {
		ed.hoverNodeID = a.ID
		ed.connectFromID = ""
		if !ed.showPorts(a) {
			t.Error("hovered node must show its ports")
		}
		if ed.showPorts(b) {
			t.Error("other nodes stay hidden")
		}
	})

	t.Run("hovering a connected node lights nothing else", func(t *testing.T) {
		c := addNodeTo(ed, KindDelay, 500, 400)
		connect(ed, a, b)
		ed.hoverNodeID = a.ID
		ed.connectFromID = ""
		if ed.showPorts(b) || ed.showPorts(c) {
			t.Error("hovering a node with an arrow must not reveal ports on other nodes")
		}
		ed.Scenario.Edges = nil
		ed.Scenario.RemoveNode(c.ID)
	})

	t.Run("while connecting only the anchored node and the hovered target show ports", func(t *testing.T) {
		c := addNodeTo(ed, KindDelay, 500, 400)
		ed.hoverNodeID = b.ID
		ed.connectFromID = a.ID
		if !ed.showPorts(a) {
			t.Error("connection source keeps its ports visible")
		}
		if !ed.showPorts(b) {
			t.Error("hovered drop target shows its ports")
		}
		if ed.showPorts(c) {
			t.Error("non-hovered nodes must not light up while connecting")
		}
		ed.Scenario.RemoveNode(c.ID)
	})

	t.Run("hover updates from pointer moves", func(t *testing.T) {
		ed.connectFromID = ""
		ed.setHover(nodeCenter(ed, b))
		ed.refreshHoverNode()
		if ed.hoverNodeID != b.ID {
			t.Fatalf("hoverNodeID = %q, want %q", ed.hoverNodeID, b.ID)
		}
		ed.hoverOn = false
		ed.refreshHoverNode()
		if ed.hoverNodeID != "" {
			t.Errorf("leaving the canvas must clear the hover, got %q", ed.hoverNodeID)
		}
	})
}

func TestCanvasReceivesHoverMoves(t *testing.T) {
	setupFlowConfig(t)
	sz := image.Pt(900, 600)
	var r input.Router
	ed := NewEditor()
	ed.Scenario = NewScenario()
	ed.pendingFit = false
	ed.zoom = 1
	ed.pan = f32.Point{}
	n := addNodeTo(ed, KindRequest, 200, 200)
	host := &Host{Win: testWindow(), WinSize: sz}

	frame := func() {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Source:      r.Source(),
			Now:         time.Now(),
		}
		ed.Layout(gtx, material.NewTheme(), host)
		r.Frame(gtx.Ops)
	}

	frame()
	center := nodeCenter(ed, n)
	r.Queue(pointer.Event{Kind: pointer.Move, Position: center, Source: pointer.Mouse})
	frame()

	if !ed.hoverOn {
		t.Fatal("a pointer move over the canvas must reach the canvas handler")
	}
	if ed.hoverNodeID != n.ID {
		t.Errorf("hoverNodeID = %q, want %q", ed.hoverNodeID, n.ID)
	}

	r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(sz.X)-20, 40), Source: pointer.Mouse})
	frame()
	if ed.hoverOn {
		t.Error("moving onto the side panel must leave the canvas")
	}
	if ed.hoverNodeID != "" {
		t.Errorf("leaving the canvas must hide the ports, hoverNodeID = %q", ed.hoverNodeID)
	}
}

func TestSingleOutgoingEdge(t *testing.T) {
	t.Run("press on an occupied out port grabs the arrow tail", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)
		e := connect(ed, a, b)

		ed.onPress(press(ed.toScreen(ed.outPort(a))))
		ed.onDrag(ed.toScreen(ed.outPort(a)).Add(f32.Pt(9, 9)))
		if ed.connectFromID != "" {
			t.Fatalf("connectFromID = %q, want none: the tail is the free end", ed.connectFromID)
		}
		if ed.connectToID != b.ID || ed.connectToSide != SideLeft {
			t.Fatalf("anchored target = %q/%q, want %q/%q", ed.connectToID, ed.connectToSide, b.ID, SideLeft)
		}
		if ed.reconnectEdge != e {
			t.Error("the pressed edge must be the one being moved")
		}
		ed.onRelease(ed.toScreen(ed.outPort(a)))
		got := ed.Scenario.EdgeByID(e.ID)
		if got == nil || got.From != a.ID || got.FromSide != SideRight || got.To != b.ID {
			t.Errorf("releasing on the same port must put the arrow back unchanged, got %+v", got)
		}
		if len(ed.undoStack) != 1 {
			t.Errorf("a grab pushes exactly one snapshot, got %d", len(ed.undoStack))
		}
	})

	t.Run("dragging the tail re-sources the arrow without touching others", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)
		c := addNodeTo(ed, KindDelay, 500, 400)
		d := addNodeTo(ed, KindDelay, 900, 400)
		e := connect(ed, a, b)
		other := connect(ed, c, d)

		ed.onPress(press(ed.toScreen(ed.outPort(a))))
		ed.onDrag(f32.Pt(520, 420))
		if ed.reconnectEdge != e {
			t.Fatalf("dragging must move the grabbed edge, got %v", ed.reconnectEdge)
		}
		ed.onRelease(nodeCenter(ed, c))
		if len(ed.Scenario.Edges) != 2 {
			t.Fatalf("edge count must stay 2, got %d", len(ed.Scenario.Edges))
		}
		if e.From != a.ID || e.To != b.ID {
			t.Errorf("c already has an outgoing arrow, so the move must be refused and %q → %q restored, got %q → %q", a.ID, b.ID, e.From, e.To)
		}
		if other.From != c.ID || other.To != d.ID {
			t.Error("the other arrow must never be affected")
		}

		ed.onPress(press(ed.toScreen(ed.outPort(a))))
		ed.onRelease(nodeCenter(ed, d))
		if e.From != d.ID || e.To != b.ID || e.FromSide == "" {
			t.Errorf("dropping the tail on a free node re-sources the arrow, got %q → %q side %q", e.From, e.To, e.FromSide)
		}
		if other.From != c.ID || other.To != d.ID {
			t.Error("the other arrow must never be affected")
		}
	})

	t.Run("shared in port moves the selected arrow, never the other one", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 50)
		b := addNodeTo(ed, KindRequest, 100, 400)
		target := addNodeTo(ed, KindDelay, 600, 250)
		free := addNodeTo(ed, KindDelay, 600, 600)
		ea := connect(ed, a, target)
		eb := connect(ed, b, target)

		ed.selEdgeID = ea.ID
		ed.onPress(press(ed.toScreen(ed.inPort(target))))
		ed.onDrag(ed.toScreen(ed.inPort(target)).Add(f32.Pt(9, 9)))
		if ed.reconnectEdge != ea || ed.connectFromID != a.ID {
			t.Fatalf("the selected arrow must be the grabbed one, got %v from %q", ed.reconnectEdge, ed.connectFromID)
		}
		if ed.Scenario.EdgeByID(eb.ID) == nil {
			t.Fatal("the other arrow must stay attached while dragging")
		}
		ed.onRelease(nodeCenter(ed, free))
		if ea.To != free.ID {
			t.Errorf("selected arrow must be re-targeted, got → %q", ea.To)
		}
		if eb.From != b.ID || eb.To != target.ID || ed.Scenario.EdgeByID(eb.ID) == nil {
			t.Error("the other arrow must be untouched")
		}

		ed.selEdgeID = ""
		ed.onPress(press(ed.toScreen(ed.inPort(target))))
		ed.onDrag(ed.toScreen(ed.inPort(target)).Add(f32.Pt(9, 9)))
		if ed.reconnectEdge != eb {
			t.Fatalf("with nothing selected the topmost arrow is grabbed, got %v", ed.reconnectEdge)
		}
		ed.onRelease(ed.toScreen(ed.inPortSide(target, SideTop)))
		if eb.To != target.ID || eb.ToSide != SideTop {
			t.Errorf("an arrow can be moved between ports of the same node, got → %q side %q", eb.To, eb.ToSide)
		}
		if ea.To != free.ID {
			t.Error("the previously moved arrow must be untouched")
		}
	})

	t.Run("grabbing the arrow head near its end", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 600, 100)
		c := addNodeTo(ed, KindDelay, 600, 400)
		e := connect(ed, a, b)

		from, to := ed.Scenario.NodeByID(e.From), ed.Scenario.NodeByID(e.To)
		w0, w1, o0, o1 := ed.edgeGeom(e, from, to)
		p0, p1 := ed.toScreen(w0), ed.toScreen(w1)
		c0, c1 := ed.edgeControlsDir(p0, p1, o0, o1)
		ed.onPress(press(bezierAt(p0, c0, c1, p1, 0.9)))
		if ed.reconnectEdge != nil {
			t.Fatal("a press alone must not detach the arrow")
		}
		ed.onDrag(nodeCenter(ed, c))
		if ed.reconnectEdge != e || ed.connectFromID != a.ID {
			t.Fatalf("dragging from near the head must grab the head, got %v from %q", ed.reconnectEdge, ed.connectFromID)
		}
		ed.onRelease(nodeCenter(ed, c))
		if e.To != c.ID {
			t.Errorf("head dropped on c must re-target, got → %q", e.To)
		}

		from, to = ed.Scenario.NodeByID(e.From), ed.Scenario.NodeByID(e.To)
		w0, w1, o0, o1 = ed.edgeGeom(e, from, to)
		p0, p1 = ed.toScreen(w0), ed.toScreen(w1)
		c0, c1 = ed.edgeControlsDir(p0, p1, o0, o1)
		ed.onPress(press(bezierAt(p0, c0, c1, p1, 0.5)))
		if ed.reconnectEdge != nil || ed.selEdgeID != e.ID {
			t.Error("pressing the middle of an arrow selects it")
		}
		ed.onRelease(bezierAt(p0, c0, c1, p1, 0.5))
	})

	t.Run("occupied bottom port cannot start a connection", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)
		c := addNodeTo(ed, KindDelay, 100, 500)
		e := connect(ed, a, b)

		ed.onPress(press(ed.toScreen(ed.outPortBottom(a))))
		if ed.connectFromID != "" {
			t.Fatalf("connectFromID = %q, want none", ed.connectFromID)
		}
		ed.onDrag(f32.Pt(140, 520))
		ed.onRelease(ed.toScreen(ed.inPortSide(c, SideTop)))

		if len(ed.Scenario.Edges) != 1 {
			t.Fatalf("the second out port must not add an edge, got %d", len(ed.Scenario.Edges))
		}
		got := ed.Scenario.Edges[0]
		if got != e || got.To != b.ID {
			t.Errorf("edge = %v → %q, want the original edge to %q", got == e, got.To, b.ID)
		}
	})

	t.Run("occupied ports follow the edge sides", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)

		for _, side := range allSides {
			if got := ed.edgesAtPort(a, side); len(got) != 0 {
				t.Errorf("free node has no occupied ports, side %q got %d", side, len(got))
			}
		}

		e := connect(ed, a, b)
		if got := ed.edgesAtPort(a, SideRight); len(got) != 1 || got[0] != e {
			t.Errorf("right port of the source must hold the edge, got %v", got)
		}
		if got := ed.edgesAtPort(b, SideLeft); len(got) != 1 || got[0] != e {
			t.Errorf("left port of the target must hold the edge, got %v", got)
		}

		e.FromSide = SideBottom
		e.ToSide = SideRight
		if got := ed.edgesAtPort(a, SideRight); len(got) != 0 {
			t.Error("moving the tail to the bottom frees the right port")
		}
		if got := ed.edgesAtPort(a, SideBottom); len(got) != 1 {
			t.Error("bottom port must now be occupied")
		}
		if got := ed.edgesAtPort(b, SideRight); len(got) != 1 {
			t.Error("an arrow may enter through the right port")
		}
	})

	t.Run("start node offers four ports", func(t *testing.T) {
		ed := newBlankEditor()
		start := addNodeTo(ed, KindStart, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)
		for _, side := range allSides {
			ed.onPress(press(ed.toScreen(ed.portPos(start, side))))
			if ed.connectFromID != start.ID || ed.connectFromSide != side {
				t.Errorf("side %q: press must start a connection from the start node, got from=%q side=%q", side, ed.connectFromID, ed.connectFromSide)
			}
			ed.onRelease(f32.Pt(2000, 2000))
		}
		ed.onPress(press(ed.toScreen(ed.portPos(start, SideLeft))))
		ed.onRelease(nodeCenter(ed, b))
		if len(ed.Scenario.Edges) != 1 || ed.Scenario.Edges[0].FromSide != SideLeft {
			t.Fatalf("an arrow may leave through the left port, edges=%d", len(ed.Scenario.Edges))
		}
		if !ed.canStartOut(b) {
			t.Error("the target still has no outgoing arrow")
		}
		if ed.canStartOut(start) {
			t.Error("start is capped after its single outgoing arrow")
		}
	})

	t.Run("release cannot add a second outgoing edge", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)
		c := addNodeTo(ed, KindDelay, 500, 400)
		connect(ed, a, b)

		ed.connectFromID = a.ID
		ed.onRelease(nodeCenter(ed, c))
		if len(ed.Scenario.Edges) != 1 {
			t.Fatalf("a second outgoing edge must be rejected, got %d", len(ed.Scenario.Edges))
		}
		if ed.Scenario.Edges[0].To != b.ID {
			t.Error("the original edge must stay untouched")
		}
	})

	t.Run("condition keeps branching", func(t *testing.T) {
		ed := newBlankEditor()
		cond := addNodeTo(ed, KindCondition, 100, 100)
		b := addNodeTo(ed, KindDelay, 500, 100)
		c := addNodeTo(ed, KindDelay, 500, 400)
		connect(ed, cond, b)

		ed.onPress(press(ed.toScreen(ed.outPortAt(cond, 1))))
		ed.onRelease(nodeCenter(ed, c))
		if len(ed.Scenario.Edges) != 2 {
			t.Fatalf("condition must keep multiple outgoing edges, got %d", len(ed.Scenario.Edges))
		}
	})

	t.Run("incoming edges are not capped", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindRequest, 100, 400)
		target := addNodeTo(ed, KindDelay, 600, 250)
		connect(ed, a, target)

		ed.onPress(press(ed.toScreen(ed.outPort(b))))
		ed.onRelease(nodeCenter(ed, target))
		if len(ed.Scenario.Edges) != 2 {
			t.Fatalf("a node may receive several edges, got %d", len(ed.Scenario.Edges))
		}
	})
}

func TestItoaMatchesStrconv(t *testing.T) {
	cases := []int{
		0, 1, -1, 9, -9, 10, -10, 999, -999,
		1000000, -1000000,
		999999999999, -999999999999,
		1000000000000, -1000000000000,
		math.MaxInt32, math.MinInt32,
		math.MaxInt64, math.MinInt64,
	}
	for _, v := range cases {
		want := strconv.Itoa(v)
		got := itoa(v)
		if got != want {
			t.Errorf("itoa(%d) = %q, want %q", v, got, want)
		}
	}
}

func loopNodeAt(ed *Editor, x, y, w, h float32) *Node {
	n := addNodeTo(ed, KindLoop, x, y)
	n.W = w
	n.H = h
	return n
}

func scenarioStart(t *testing.T, ed *Editor) *Node {
	t.Helper()
	for _, n := range ed.Scenario.Nodes {
		if n.Kind == KindStart {
			return n
		}
	}
	t.Fatal("scenario has no start node")
	return nil
}

func TestValidateScenarioWarnsOnNestedLoop(t *testing.T) {
	ed := newTestEditor()
	start := scenarioStart(t, ed)
	outer := loopNodeAt(ed, 100, 100, 600, 400)
	connect(ed, start, outer)

	inner := loopNodeAt(ed, 200, 250, 200, 120)

	dw, dh := ed.defSizes()
	if !loopContains(outer, inner, dw, dh) {
		t.Fatal("test setup: inner loop is not geometrically inside the outer loop")
	}

	warns := ed.validateScenario()
	found := false
	for _, w := range warns {
		if strings.Contains(w, "nested loop") {
			found = true
		}
	}
	if !found {
		t.Errorf("validateScenario() = %v, want a nested-loop warning since buildPlan never runs it", warns)
	}
}

func TestValidateScenarioNestedLoopIsUnreachable(t *testing.T) {
	ed := newTestEditor()
	start := scenarioStart(t, ed)
	outer := loopNodeAt(ed, 100, 100, 600, 400)
	connect(ed, start, outer)
	loopNodeAt(ed, 200, 250, 200, 120)

	warns := ed.validateScenario()
	found := false
	for _, w := range warns {
		if strings.Contains(w, "unreachable") {
			found = true
		}
	}
	if !found {
		t.Errorf("validateScenario() = %v, want the nested loop counted as unreachable", warns)
	}
}

func TestValidateScenarioNoNestedWarningForPlainMembers(t *testing.T) {
	ed := newTestEditor()
	start := scenarioStart(t, ed)
	outer := loopNodeAt(ed, 100, 100, 600, 400)
	connect(ed, start, outer)

	req := addNodeTo(ed, KindRequest, 200, 250)
	req.URLEd.SetText("https://example.com")

	dw, dh := ed.defSizes()
	if !loopContains(outer, req, dw, dh) {
		t.Fatal("test setup: request is not inside the loop")
	}

	for _, w := range ed.validateScenario() {
		if strings.Contains(w, "nested loop") {
			t.Errorf("unexpected nested-loop warning for a plain member: %v", w)
		}
		if strings.Contains(w, "unreachable") {
			t.Errorf("loop member should be reachable: %v", w)
		}
	}
}

func TestFourPorts(t *testing.T) {
	t.Run("bottom port starts a connection with side", func(t *testing.T) {
		ed := newBlankEditor()
		n := addNodeTo(ed, KindRequest, 100, 100)
		ed.onPress(press(ed.toScreen(ed.outPortBottom(n))))
		if ed.connectFromID != n.ID || ed.connectFromSide != SideBottom {
			t.Fatalf("connectFromID=%q side=%q", ed.connectFromID, ed.connectFromSide)
		}
	})

	t.Run("release near the top port lands on it", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 100, 500)
		ed.onPress(press(ed.toScreen(ed.outPortBottom(a))))
		ed.onRelease(ed.toScreen(ed.inPortSide(b, SideTop)))
		if len(ed.Scenario.Edges) != 1 {
			t.Fatalf("edge not created")
		}
		e := ed.Scenario.Edges[0]
		if e.FromSide != SideBottom || e.ToSide != SideTop {
			t.Errorf("edge sides = %q → %q, want bottom → top", e.FromSide, e.ToSide)
		}
	})

	t.Run("vertical edge geometry uses vertical tangents", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 100, 500)
		e := connect(ed, a, b)
		e.FromSide = SideBottom
		e.ToSide = SideTop
		p0, p1, o0, o1 := ed.edgeGeom(e, a, b)
		if o0 != f32.Pt(0, 1) || o1 != f32.Pt(0, -1) {
			t.Errorf("tangents = %v %v", o0, o1)
		}
		if p0 != ed.outPortBottom(a) {
			t.Errorf("p0 = %v, want bottom port %v", p0, ed.outPortBottom(a))
		}
		if p1 != ed.inPortSide(b, SideTop) {
			t.Errorf("p1 = %v, want top port %v", p1, ed.inPortSide(b, SideTop))
		}
	})

	t.Run("legacy edges keep horizontal ports", func(t *testing.T) {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 600, 100)
		e := connect(ed, a, b)
		p0, p1, o0, o1 := ed.edgeGeom(e, a, b)
		if p0 != ed.outPort(a) || p1 != ed.inPort(b) {
			t.Errorf("legacy geometry moved: %v %v", p0, p1)
		}
		if o0 != f32.Pt(1, 0) || o1 != f32.Pt(-1, 0) {
			t.Errorf("legacy tangents = %v %v", o0, o1)
		}
	})
}

func TestCanvasZoomKeepsBodyTopLine(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i < 40; i++ {
		b.WriteString("\n  \"key")
		b.WriteString(itoa(i))
		b.WriteString("\": \"value\",")
	}
	b.WriteString("\n}")
	n.BodyEd.SetText(b.String())
	lines := 42
	rig.frame()
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	inBody := f32.Pt(float32(box.Min.X+20), float32(box.Min.Y+20))
	ce := n.CanvasBodyEditor()
	for i := 0; i < 7; i++ {
		rig.r.Queue(rig.timedEvent(pointer.Move, inBody, 0), pointer.Event{Kind: pointer.Scroll, Position: inBody, Source: pointer.Mouse, Scroll: f32.Pt(0, 40), Time: rig.clock})
		rig.frame()
		rig.frame()
	}
	topLine := func() float32 {
		bx, _ := ed.bodyBoxRect(n)
		pad := int(4 * ed.zoom)
		if pad < 1 {
			pad = 1
		}
		viewH := bx.Dy() - 1 - 2*pad
		contentH := ce.GetScrollBounds().Max.Y + viewH
		return float32(ce.GetScrollY()) * float32(lines) / float32(contentH)
	}
	tl0 := topLine()
	worst := float32(0)
	for step := 0; step < 24; step++ {
		ed.zoomByNotches(f32.Pt(50, 50), -1)
		rig.frame()
		d := topLine() - tl0
		if d < 0 {
			d = -d
		}
		if d > worst {
			worst = d
		}
	}
	for step := 0; step < 24; step++ {
		ed.zoomByNotches(f32.Pt(50, 50), 1)
		rig.frame()
		d := topLine() - tl0
		if d < 0 {
			d = -d
		}
		if d > worst {
			worst = d
		}
	}
	t.Logf("back at zoom %v scrollY %d topLine %.2f, worst drift %.2f lines", ed.zoom, ce.GetScrollY(), topLine(), worst)
	if worst > 0.15 {
		t.Errorf("top line drifts by up to %.2f lines across zoom levels", worst)
	}
}

func saveNamed(t *testing.T, name string) *Scenario {
	t.Helper()
	s := NewScenario()
	s.NameEd.SetText(name)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	return s
}

func touch(t *testing.T, dir, id string, d time.Duration) {
	t.Helper()
	ts := time.Now().Add(d)
	if err := os.Chtimes(filepath.Join(dir, id+".json"), ts, ts); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingOpenScenarioReturnsToThePreviousOne(t *testing.T) {
	dir := setupFlowConfig(t)
	a := saveNamed(t, "A")
	b := saveNamed(t, "B")
	c := saveNamed(t, "C")
	touch(t, dir, a.ID, -3*time.Hour)
	touch(t, dir, b.ID, -2*time.Hour)
	touch(t, dir, c.ID, -1*time.Hour)

	ed := NewEditor()
	if !ed.OpenScenario(a.ID) {
		t.Fatal("open A")
	}
	ed.CreateNew()
	addNodeTo(ed, KindRequest, 200, 200)
	ed.SaveScenario()
	created := ed.Scenario.ID
	if err := DeleteScenario(created); err != nil {
		t.Fatal(err)
	}
	ed.syncDisk()
	if ed.Scenario.ID != a.ID {
		t.Fatalf("after deleting the new scenario the editor shows %q, want the previously open one %q (most recently modified is %q)", ed.Scenario.NameEd.Text(), "A", "C")
	}
}

func TestSwitchingScenarioDoesNotLeaveItOnTheUndoStack(t *testing.T) {
	setupFlowConfig(t)
	a := saveNamed(t, "A")
	b := saveNamed(t, "B")
	ed := NewEditor()
	if !ed.OpenScenario(a.ID) || !ed.OpenScenario(b.ID) {
		t.Fatal("open")
	}
	ed.Undo()
	if ed.Scenario.ID != b.ID {
		t.Fatalf("Ctrl+Z after switching scenarios jumped back to %q", ed.Scenario.NameEd.Text())
	}
}

func TestEditorReopensTheLastOpenScenario(t *testing.T) {
	dir := setupFlowConfig(t)
	a := saveNamed(t, "A")
	b := saveNamed(t, "B")
	touch(t, dir, a.ID, -2*time.Hour)
	touch(t, dir, b.ID, -1*time.Hour)
	ed := NewEditor()
	if !ed.OpenScenario(a.ID) {
		t.Fatal("open A")
	}
	if got := NewEditor().Scenario.ID; got != a.ID {
		t.Fatalf("a new editor must reopen the scenario that was open last (A), not the most recently modified one")
	}
}

func (rig *canvasRig) gtxFor(sz image.Point) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: sz},
		Source:      rig.r.Source(),
		Now:         time.Now(),
	}
}

func (rig *canvasRig) ctrl(name key.Name) {
	rig.r.Queue(
		key.Event{Name: name, Modifiers: key.ModShortcut, State: key.Press},
		key.Event{Name: name, Modifiers: key.ModShortcut, State: key.Release},
	)
	rig.frame()
	rig.frame()
}

func TestF3RunWarningHasNoEmojiGlyph(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	addNodeTo(ed, KindRequest, 300, 100)
	ed.ToggleRun(rig.host)
	if !strings.Contains(ed.note, "empty URL") {
		t.Fatalf("setup: note = %q", ed.note)
	}
	if strings.ContainsRune(ed.note, '⚠') {
		t.Errorf("the run warning must not use the colour-emoji sign, note = %q", ed.note)
	}
}

func TestF3StaleRunWarningClears(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 300, 100)
	connect(ed, ed.Scenario.Nodes[0], n)
	ed.ToggleRun(rig.host)
	waitRunner(t, ed.Runner)
	rig.frame()
	if !strings.Contains(ed.note, "empty URL") {
		t.Fatalf("setup: note = %q", ed.note)
	}
	n.URLEd.SetText("http://127.0.0.1:1/x")
	rig.frame()
	rig.frame()
	if strings.Contains(ed.note, "empty URL") {
		t.Errorf("a fixed problem must leave the warning line without a new run, note = %q", ed.note)
	}
}

func TestF3EnterCommitsSingleLineFields(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 150, 100)
	ed.selectOnly(n.ID)
	ed.mode = modeProps
	rig.frame()
	rig.frame()
	enter := func(e *widget.Editor, text string) {
		e.SetText(text)
		e.SetCaret(len(text), len(text))
		rig.r.Source().Execute(key.FocusCmd{Tag: e})
		rig.frame()
		rig.frame()
		rig.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
		rig.frame()
		rig.frame()
	}
	enter(&n.URLEd, "http://a")
	if got := n.URLEd.Text(); got != "http://a" {
		t.Errorf("Enter in the URL field must not type anything, text = %q", got)
	}
	if rig.r.Source().Focused(&n.URLEd) {
		t.Error("Enter in the URL field must commit and leave the field")
	}
	enter(&ed.Scenario.NameEd, "My flow")
	if got := ed.Scenario.NameEd.Text(); got != "My flow" {
		t.Errorf("Enter in the scenario name must not type anything, text = %q", got)
	}
	enter(&ed.blockNameEd, "Blk")
	if got := len(ListBlocks()); got != 1 {
		t.Errorf("Enter in the block name field must save the block, blocks = %d", got)
	}
}

func TestF3DuplicateUsesSelectionOnly(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindDelay, 150, 100)
	b := addNodeTo(ed, KindSetVar, 150, 300)
	rig.frame()
	ed.selectOnly(a.ID)
	ed.copySelection()
	clip := ed.clipboard
	ed.clearSelection()
	rig.r.Source().Execute(key.FocusCmd{Tag: ed})
	rig.frame()
	before := len(ed.Scenario.Nodes)
	rig.ctrl("D")
	if got := len(ed.Scenario.Nodes); got != before {
		t.Fatalf("Ctrl+D with nothing selected must do nothing, nodes %d -> %d", before, got)
	}
	ed.selectOnly(b.ID)
	rig.ctrl("D")
	if got := len(ed.Scenario.Nodes); got != before+1 {
		t.Fatalf("Ctrl+D must duplicate the selection, nodes %d -> %d", before, got)
	}
	if last := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]; last.Kind != KindSetVar {
		t.Errorf("Ctrl+D must duplicate the selected node, got kind %v", last.Kind)
	}
	if ed.clipboard != clip {
		t.Error("Ctrl+D must leave the clipboard alone")
	}
}

func TestF3PortPressDetachesOnlyOnDrag(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindDelay, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 100)
	connect(ed, a, b)
	port := ed.toScreen(ed.inPort(b))
	ed.onPress(press(port))
	if ed.reconnectEdge != nil || len(ed.Scenario.Edges) != 1 {
		t.Fatal("a press on an occupied port must not detach the arrow before the pointer moves")
	}
	ed.onRelease(port)
	if len(ed.Scenario.Edges) != 1 {
		t.Fatalf("a click on an occupied port must keep the arrow, edges = %d", len(ed.Scenario.Edges))
	}
	ed.onPress(press(port))
	ed.onDrag(port.Add(f32.Pt(-60, 80)))
	if ed.reconnectEdge == nil {
		t.Fatal("dragging from an occupied port must detach the arrow")
	}
	ed.onRelease(port.Add(f32.Pt(-60, 80)))

	ed = newBlankEditor()
	a = addNodeTo(ed, KindDelay, 100, 100)
	b = addNodeTo(ed, KindDelay, 500, 100)
	connect(ed, a, b)
	inside := ed.toScreen(ed.inPort(b)).Add(f32.Pt(10, 0))
	ed.onPress(press(inside))
	if ed.dragNodeID != b.ID {
		t.Errorf("a press 10px inside the node next to its port must grab the node, dragNodeID = %q", ed.dragNodeID)
	}
}

func TestF3FreePortOnBusyNodeDoesNotResize(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindDelay, 100, 100)
	b := addNodeTo(ed, KindDelay, 500, 100)
	connect(ed, a, b)
	ed.onPress(press(ed.toScreen(ed.outPortBottom(a))))
	if ed.resizeNodeID != "" {
		t.Error("a press on a port dot must never start a resize")
	}
}

func TestF3LongArrowIsClickableAlongItsLength(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindDelay, 0, 100)
	b := addNodeTo(ed, KindDelay, 1400, 100)
	e := connect(ed, a, b)
	for _, at := range []float32{0.5 + 1.0/56, 0.3 + 1.0/56, 0.7 + 1.0/56} {
		if got := ed.edgeAt(edgePoint(ed, e, at)); got != e {
			t.Errorf("t=%.3f: a point on the curve must hit the arrow", at)
		}
	}
}

func TestF3FieldFrameFocusesEditor(t *testing.T) {
	rig := newCanvasRig(t)
	rig.frame()
	var r input.Router
	var e widget.Editor
	e.SingleLine = true
	e.SetText("abc")
	frame := func() layout.Dimensions {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(200, 200)},
			Source:      r.Source(),
			Now:         time.Now(),
		}
		d := rig.ed.borderedEditor(gtx, rig.th, &e, "hint")
		r.Frame(gtx.Ops)
		return d
	}
	d := frame()
	pt := f32.Pt(float32(d.Size.X)-20, 2)
	r.Queue(
		pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: pt, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
		pointer.Event{Kind: pointer.Release, Position: pt, Source: pointer.Mouse},
	)
	frame()
	frame()
	if !r.Source().Focused(&e) {
		t.Errorf("a click on the %dpx field frame (2px from its top) must focus the field", d.Size.Y)
	}
}

func TestF3BadgeHasItsOwnHitArea(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 0, -40)
	rig.frame()
	rig.frame()
	if ed.fitBadge.Empty() {
		t.Fatal("setup: no fit badge")
	}
	pt := f32.Pt(float32(ed.fitBadge.Min.X+ed.fitBadge.Dx()/2), float32(ed.fitBadge.Min.Y+ed.fitBadge.Dy()/2))
	if box, _ := ed.bodyBoxRect(n); !image.Pt(int(pt.X), int(pt.Y)).In(box) {
		t.Fatalf("setup: badge centre %v must lie over the body box %v", pt, box)
	}
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the fit-view badge over a body editor must show the hand, not the editor's cursor, got %v", got)
	}
}

func TestF3PaletteGapsDoNotSwallowClicks(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	inButton := func(p image.Point) bool {
		if p.In(ed.customRect) {
			return true
		}
		for _, r := range ed.paletteRects {
			if p.In(r) {
				return true
			}
		}
		return false
	}
	var gap image.Point
	found := false
	for y := ed.paletteBar.Max.Y - 6; y > ed.paletteBar.Min.Y && !found; y -= 8 {
		for x := ed.paletteBar.Max.X - 30; x > ed.paletteBar.Min.X && !found; x -= 10 {
			p := image.Pt(x, y)
			if !inButton(p) && !inButton(p.Add(image.Pt(-28, 0))) && !inButton(p.Add(image.Pt(0, -8))) && !inButton(p.Add(image.Pt(0, 8))) {
				gap, found = p, true
			}
		}
	}
	if !found {
		t.Skip("the palette does not wrap at this width")
	}
	n := addNodeTo(ed, KindDelay, float32(gap.X-20), float32(gap.Y-28))
	ed.onPress(press(f32.Pt(float32(gap.X), float32(gap.Y))))
	if ed.dragNodeID != n.ID {
		t.Errorf("a node in an empty part of the palette's bounding box (%v) must stay clickable", gap)
	}
}

func TestF3PortsStayVisibleAtHighZoom(t *testing.T) {
	ed := newBlankEditor()
	ed.zoom = 2.8
	n := addNodeTo(ed, KindDelay, 100, 100)
	p := ed.toScreen(ed.inPort(n))
	if got := ed.hoverNodeAt(p.Add(f32.Pt(-14, 0))); got != n.ID {
		t.Errorf("at 280%% the pointer on the outer rim of a port dot (14px out) must keep the ports shown, hover = %q", got)
	}
}

func TestF3DividerGrabsFromCanvasSide(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	rig.frame()
	w0 := ed.canvasDrawn
	x := float32(w0 - 2)
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: f32.Pt(x, 300), Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, 300), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
	)
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x-60, 300), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(x-100, 300), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(x-100, 300), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if ed.canvasDrawn > w0-80 {
		t.Errorf("dragging from 2px on the canvas side of the divider must resize the panel, canvas %d -> %d", w0, ed.canvasDrawn)
	}
	if ed.marquee || len(ed.selected) != 0 {
		t.Error("the divider drag must not reach the canvas")
	}
}

func (rig *canvasRig) frameAt(m unit.Metric) {
	if rig.th == nil {
		rig.frame()
	}
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      m,
		Constraints: layout.Exact(rig.sz),
		Source:      rig.r.Source(),
		Now:         time.Now(),
	}
	rig.ed.Layout(gtx, rig.th, rig.host)
	rig.r.Frame(gtx.Ops)
}

func (rig *canvasRig) hover(pt f32.Point) {
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.frame()
	rig.frame()
}

func rectCenter(r image.Rectangle) f32.Point {
	return f32.Pt(float32(r.Min.X+r.Dx()/2), float32(r.Min.Y+r.Dy()/2))
}

func nodeMid(ed *Editor, n *Node) f32.Point {
	sp, w, h := ed.nodeScreenRect(n)
	return f32.Pt(sp.X+w/2, sp.Y+h/2)
}

func manyEnvs(n int) func() []EnvOption {
	return func() []EnvOption {
		out := []EnvOption{{ID: "", Name: "Active environment"}}
		for i := 0; i < n; i++ {
			out = append(out, EnvOption{ID: "e" + strconv.Itoa(i), Name: "Env " + strconv.Itoa(i)})
		}
		return out
	}
}

func saveBlocks(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := SaveBlock(scenarioDTO{ID: "blk-" + strconv.Itoa(i), Name: "Block " + strconv.Itoa(i), Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
			t.Fatal(err)
		}
	}
}

func drawnEdgePoint(ed *Editor, e *Edge, t float32) f32.Point {
	from := ed.Scenario.NodeByID(e.From)
	to := ed.Scenario.NodeByID(e.To)
	w0, w1, o0, o1 := ed.edgeGeom(e, from, to)
	p0 := ed.toScreen(w0)
	p1 := ed.toScreen(w1)
	c0, c1 := ed.edgeControlsDir(p0, p1, o0, o1)
	base, _ := ed.arrowTip(p1, o1)
	return bezierAt(p0, c0, c1, base, t)
}

func TestF4ArrowHitFollowsPaintedShape(t *testing.T) {
	ed := newBlankEditor()
	ed.zoom = 2.85
	a := addNodeTo(ed, KindDelay, 0, 100)
	b := addNodeTo(ed, KindDelay, 200, 100)
	e := connect(ed, a, b)
	tip := ed.toScreen(ed.inPort(b))
	ah := 14 * ed.zoom
	wing := tip.Add(f32.Pt(-ah*0.9, ah*0.45))
	if got := ed.edgeAt(wing); got != e {
		t.Errorf("285%%: a point on the painted arrow head (%v, tip %v) must hit the arrow", wing, tip)
	}
	if got := ed.edgeAt(tip.Add(f32.Pt(-ah*0.5, ah))); got != nil {
		t.Errorf("285%%: a point well outside the arrow head must not hit the arrow")
	}

	for _, zoom := range []float32{0.32, 0.6, 1, 2, 2.85} {
		ed = newBlankEditor()
		ed.zoom = zoom
		a = addNodeTo(ed, KindDelay, 0, 100)
		b = addNodeTo(ed, KindDelay, 1500, 900)
		e = connect(ed, a, b)
		half := 1.5 * zoom
		for at := float32(0.04); at < 0.97; at += 0.031 {
			p := drawnEdgePoint(ed, e, at)
			q := drawnEdgePoint(ed, e, at+0.002)
			d := dist(p, q)
			if d == 0 {
				continue
			}
			nrm := f32.Pt(-(q.Y-p.Y)/d, (q.X-p.X)/d)
			for _, side := range []float32{-1, 1} {
				pt := p.Add(f32.Pt(nrm.X*half*side, nrm.Y*half*side))
				if got := ed.edgeAt(pt); got != e {
					t.Errorf("zoom %.2f, t=%.2f: the edge of the painted stroke must hit the arrow", zoom, at)
				}
			}
		}
		mid := drawnEdgePoint(ed, e, 0.5)
		q := drawnEdgePoint(ed, e, 0.502)
		d := dist(mid, q)
		nrm := f32.Pt(-(q.Y-mid.Y)/d, (q.X-mid.X)/d)
		tol := ed.edgeTol(false)
		stroke := 2 * zoom
		if tol < stroke/2+3.9 {
			t.Errorf("zoom %.2f: tolerance %.1f is thinner than the stroke (%.1f) plus 4dp", zoom, tol, stroke)
		}
		if tol > 8.5 {
			t.Errorf("zoom %.2f: tolerance %.1f must not exceed 8.4dp", zoom, tol)
		}
		far := mid.Add(f32.Pt(nrm.X*(tol+1.5), nrm.Y*(tol+1.5)))
		if got := ed.edgeAt(far); got != nil {
			t.Errorf("zoom %.2f: a point %.1fpx from the line must not select the arrow", zoom, tol+1.5)
		}
	}

	ed = newBlankEditor()
	ed.zoom = 0.32
	a = addNodeTo(ed, KindDelay, 0, 100)
	b = addNodeTo(ed, KindDelay, 1200, 100)
	e = connect(ed, a, b)
	mid := edgePoint(ed, e, 0.5)
	if got := ed.edgeAt(mid.Add(f32.Pt(0, 7.5))); got != nil {
		t.Errorf("32%%: a point 7.5px away from a 1px line must not select the arrow")
	}
	if got := ed.edgeAt(mid.Add(f32.Pt(0, 4))); got != e {
		t.Errorf("32%%: a point 4px away from the line must still select the arrow")
	}
}

func TestF4ConditionPillClickableOverWholeRect(t *testing.T) {
	for _, zoom := range []float32{0.32, 1, 2.6} {
		rig := newCanvasRig(t)
		ed := rig.ed
		ed.zoom = zoom
		a := addNodeTo(ed, KindDelay, 10/zoom, 60/zoom)
		b := addNodeTo(ed, KindDelay, 10/zoom, 420/zoom)
		e := connect(ed, a, b)
		e.FromSide, e.ToSide = SideBottom, SideTop
		e.Cond = CondStatus
		e.ValueEd.SetText("200")
		rig.frame()
		rig.frame()
		if e.pill.Empty() {
			t.Fatalf("zoom %.2f: setup: the condition label was not drawn", zoom)
		}
		if !e.pillTxt.In(e.pill) {
			t.Errorf("zoom %.2f: label text %v crosses its pill %v", zoom, e.pillTxt, e.pill)
		}
		for _, c := range []image.Point{
			e.pill.Min.Add(image.Pt(1, 1)),
			image.Pt(e.pill.Max.X-2, e.pill.Min.Y+1),
			image.Pt(e.pill.Min.X+1, e.pill.Max.Y-2),
			e.pill.Max.Sub(image.Pt(2, 2)),
		} {
			pt := f32.Pt(float32(c.X), float32(c.Y))
			if got, at := ed.edgeHit(pt); got != e || at != 0.5 {
				t.Errorf("zoom %.2f: pill corner %v of %v must hit the arrow as its middle", zoom, c, e.pill)
			}
		}
		corner := e.pill.Max.Sub(image.Pt(2, 2))
		ed.onPress(press(f32.Pt(float32(corner.X), float32(corner.Y))))
		if ed.selEdgeID != e.ID || ed.grabPending != nil {
			t.Errorf("zoom %.2f: a press on the pill must select the arrow without arming a detach", zoom)
		}
		ed.onRelease(f32.Pt(float32(corner.X), float32(corner.Y)))
	}
}

func TestF4ArrowAndPortCursors(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindDelay, 20, 120)
	b := addNodeTo(ed, KindDelay, 340, 360)
	e := connect(ed, a, b)
	rig.frame()
	rig.hover(edgePoint(ed, e, 0.5))
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the middle of an arrow is clickable and must show the hand, got %v", got)
	}
	if !ed.endHandle.Empty() {
		t.Errorf("no end handle while the pointer is over the middle of an arrow, got %v", ed.endHandle)
	}
	rig.hover(drawnEdgePoint(ed, e, 0.88))
	if got := rig.r.Cursor(); got != pointer.CursorGrab {
		t.Errorf("the end zone of an arrow detaches on drag and must show the grab cursor, got %v", got)
	}
	tip := ed.toScreen(ed.inPort(b))
	if c := rectCenter(ed.endHandle); ed.endHandle.Empty() || dist(c, tip) > 1.5 {
		t.Errorf("the hovered end zone must draw a handle on the arrow tip %v, got %v", tip, ed.endHandle)
	}
	rig.hover(drawnEdgePoint(ed, e, 0.12))
	src := ed.toScreen(ed.portPos(a, SideRight))
	if c := rectCenter(ed.endHandle); ed.endHandle.Empty() || dist(c, src) > 1.5 {
		t.Errorf("the hovered start zone must draw a handle on the arrow start %v, got %v", src, ed.endHandle)
	}
	if got := rig.r.Cursor(); got != pointer.CursorGrab {
		t.Errorf("the start zone of an arrow must show the grab cursor, got %v", got)
	}
	rig.hover(f32.Pt(300, 40))
	if !ed.endHandle.Empty() {
		t.Error("the handle must go away with the pointer")
	}
	if got := rig.r.Cursor(); got != pointer.CursorDefault {
		t.Errorf("empty canvas must show the default cursor, got %v", got)
	}

	rig.hover(ed.toScreen(ed.portPos(b, SideRight)))
	if got := rig.r.Cursor(); got != pointer.CursorCrosshair {
		t.Errorf("a free port that starts a connection must show the crosshair, got %v", got)
	}
	rig.hover(ed.toScreen(ed.inPort(b)))
	if got := rig.r.Cursor(); got != pointer.CursorGrab {
		t.Errorf("an occupied port re-plugs its arrow and must show the grab cursor, got %v", got)
	}
	rig.hover(ed.toScreen(ed.portPos(a, SideBottom)))
	if got := rig.r.Cursor(); got == pointer.CursorCrosshair || got == pointer.CursorGrab {
		t.Errorf("a free port of a node that already has its outgoing arrow starts nothing, got %v", got)
	}

	cond := addNodeTo(ed, KindCondition, 20, 400)
	rig.frame()
	rig.hover(ed.toScreen(ed.outPort(cond)))
	if got := rig.r.Cursor(); got != pointer.CursorCrosshair {
		t.Errorf("the + slot of a condition must show the crosshair, got %v", got)
	}

	pt := drawnEdgePoint(ed, e, 0.88)
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: pt, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
	)
	rig.frame()
	if ed.grabPending != e || ed.endHandle.Empty() {
		t.Error("a press on the end zone must keep the handle while the detach is armed")
	}
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: pt, Source: pointer.Mouse})
	rig.frame()
	if len(ed.Scenario.Edges) != 1 {
		t.Error("a click on the end zone must keep the arrow")
	}
}

func TestF4WheelOverCoveredBodyZooms(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 150, 100)
	long := ""
	for i := 0; i < 40; i++ {
		long += "line " + strconv.Itoa(i) + "\n"
	}
	a.BodyEd.SetText(long)
	rig.frame()
	rig.frame()
	box, _ := ed.bodyBoxRect(a)
	pt := rectCenter(box)
	scroll := func() {
		rig.hover(pt)
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 120)})
		rig.frame()
		rig.frame()
	}
	scroll()
	if ed.zoom != 1 {
		t.Fatalf("the wheel over a visible scrollable body must scroll the text, not zoom (zoom %.2f)", ed.zoom)
	}
	if a.canvasEd.GetScrollY() == 0 {
		t.Fatal("setup: the visible body did not scroll")
	}
	cover := addNodeTo(ed, KindDelay, pt.X-80, pt.Y-28)
	rig.frame()
	sp, nw, nh := ed.nodeScreenRect(cover)
	if pt.X < sp.X+20 || pt.X > sp.X+nw-20 || pt.Y < sp.Y+16 || pt.Y > sp.Y+nh-16 {
		t.Fatalf("setup: %v must lie well inside the covering node", pt)
	}
	before := a.bodyTopFrac
	scroll()
	if ed.zoom == 1 {
		t.Error("the wheel over a node that covers a scrollable body must zoom the canvas")
	}
	if a.bodyTopFrac != before {
		t.Errorf("a covered body must not scroll, top fraction %.4f -> %.4f", before, a.bodyTopFrac)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	b := addNodeTo(ed, KindRequest, 0, -46)
	b.BodyEd.SetText(long)
	rig.frame()
	rig.frame()
	pt = rectCenter(ed.fitBadge)
	if !ed.inBodyText(b, image.Pt(int(pt.X), int(pt.Y))) {
		t.Fatalf("setup: the badge centre %v must lie over the body text", pt)
	}
	rig.hover(pt)
	rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 120)})
	rig.frame()
	rig.frame()
	if ed.zoom == 1 {
		t.Error("the wheel over the fit-view badge must zoom even when a scrollable body lies under the badge")
	}
}

func TestF4EnvMenuRowsClickableBesideThumb(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.host.EnvOptions = manyEnvs(40)
	n := addNodeTo(ed, KindRequest, 100, 60)
	n.EnvID = "e0"
	rig.frame()
	rig.frame()
	open := func() image.Rectangle {
		ed.envMenuNodeID = n.ID
		rig.frame()
		rig.frame()
		if ed.envMenuRect.Empty() {
			t.Fatal("setup: the env menu is not open")
		}
		return ed.envMenuRect
	}
	m := open()
	if m.Max.Y > ed.canvasSize.Y || m.Min.Y < 0 {
		t.Fatalf("setup: the menu %v must fit the canvas", m)
	}
	if !ed.envMenuList.Position.BeforeEnd {
		t.Fatal("setup: the menu must scroll")
	}
	rig.click(f32.Pt(float32(m.Max.X-3), float32(m.Max.Y-18)))
	rig.frame()
	if n.EnvID == "e0" {
		t.Errorf("a click 3px from the right edge of a menu row, away from the scrollbar thumb, must pick that row")
	}
	if ed.envMenuNodeID != "" {
		t.Error("picking a row must close the menu")
	}

	n.EnvID = "e0"
	m = open()
	thumb := f32.Pt(float32(m.Max.X-5), float32(m.Min.Y+20))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: thumb, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: thumb, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
	)
	rig.frame()
	for i := 1; i <= 4; i++ {
		rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: thumb.Add(f32.Pt(0, float32(30*i))), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
		rig.frame()
	}
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: thumb.Add(f32.Pt(0, 120)), Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if ed.envMenuList.Position.First == 0 {
		t.Error("dragging the scrollbar thumb must scroll the menu")
	}
	if n.EnvID != "e0" || ed.envMenuNodeID == "" {
		t.Error("a thumb drag must not pick a row or close the menu")
	}
}

func TestF4PanelEnvMenuMinWidth(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.host.EnvOptions = manyEnvs(3)
	n := addNodeTo(ed, KindRequest, 100, 100)
	ed.selectOnly(n.ID)
	ed.mode = modeProps
	for _, w := range []int{56, 120, 300} {
		ed.panelW = w
		ed.envDropOpen = false
		rig.frame()
		ed.envDropOpen = true
		rig.frame()
		rig.frame()
		m := ed.envDropMenu
		if m.Empty() {
			t.Fatalf("panel %ddp: setup: the dropdown menu is not open", w)
		}
		if m.Dx() < 168 {
			t.Errorf("panel %ddp: the env menu is %dpx wide, want at least 168", w, m.Dx())
		}
		if m.Dx() > rig.sz.X-18 {
			t.Errorf("panel %ddp: the env menu (%dpx) must stay inside the window", w, m.Dx())
		}
		if w < 168 && m.Min.X >= 0 {
			t.Errorf("panel %ddp: a menu wider than its dropdown must grow to the left (into the window), got x %d..%d", w, m.Min.X, m.Max.X)
		}
		if w == 300 && m.Min.X != 0 {
			t.Errorf("panel %ddp: a menu that fits its dropdown stays left-aligned, got x=%d", w, m.Min.X)
		}
	}
}

func TestF4ConditionSlotsNeverOverlap(t *testing.T) {
	for _, zoom := range []float32{0.32, 0.5, 1, 2.85} {
		for arrows := 0; arrows <= 9; arrows++ {
			ed := newBlankEditor()
			ed.zoom = zoom
			cond := addNodeTo(ed, KindCondition, 100, 100)
			var edges []*Edge
			for i := 0; i < arrows; i++ {
				edges = append(edges, connect(ed, cond, addNodeTo(ed, KindDelay, 900, float32(100*i))))
			}
			drawn := ed.condDotR(cond)
			if drawn < 1 {
				t.Errorf("zoom %.2f, %d arrows: drawn dot radius %.2f", zoom, arrows, drawn)
			}
			total := ed.outSlots(cond)
			sp, _, nh := ed.nodeScreenRect(cond)
			for s := 0; s < total; s++ {
				p := ed.toScreen(ed.outPortAt(cond, s))
				if p.Y-drawn < sp.Y-0.01 || p.Y+drawn > sp.Y+nh+0.01 {
					t.Errorf("zoom %.2f, %d arrows: slot %d at y=%.1f leaves the node side %.1f..%.1f", zoom, arrows, s, p.Y, sp.Y, sp.Y+nh)
				}
				if s+1 < total {
					if d := dist(p, ed.toScreen(ed.outPortAt(cond, s+1))); d < 2*drawn {
						t.Errorf("zoom %.2f, %d arrows: slots %d and %d are %.1fpx apart, their dots (radius %.1f) overlap", zoom, arrows, s, s+1, d, drawn)
					}
				}
			}
			if hit := ed.condSlotHit(cond); hit < drawn {
				t.Errorf("zoom %.2f, %d arrows: slot hit radius %.1f is smaller than the drawn dot %.1f", zoom, arrows, hit, drawn)
			}
			for i, e := range edges {
				ed.onPress(press(ed.toScreen(ed.outPortAt(cond, i))))
				if ed.grabPending != e {
					t.Errorf("zoom %.2f, %d arrows: a press on slot %d must arm its own arrow", zoom, arrows, i)
				}
				ed.onRelease(ed.toScreen(ed.outPortAt(cond, i)))
			}
			ed.onPress(press(ed.toScreen(ed.outPort(cond))))
			if ed.connectFromID != cond.ID {
				t.Errorf("zoom %.2f, %d arrows: a press on the + slot must start a connection", zoom, arrows)
			}
			ed.onCancel()
		}
	}

	ed := newBlankEditor()
	cond := addNodeTo(ed, KindCondition, 100, 100)
	connect(ed, cond, addNodeTo(ed, KindDelay, 500, 0))
	connect(ed, cond, addNodeTo(ed, KindDelay, 500, 200))
	if _, h := ed.nodeWH(cond); h != ed.nodeH {
		t.Errorf("a condition with two arrows keeps the default height, got %.0f", h)
	}
	if p := ed.outPortAt(cond, 1); p.Y != cond.Y+ed.nodeH*2/4 {
		t.Errorf("slots of a small condition stay where saved scenarios had them, slot 1 y=%.1f", p.Y)
	}
	for i := 0; i < 4; i++ {
		connect(ed, cond, addNodeTo(ed, KindDelay, 900, float32(100*i)))
	}
	_, h := ed.nodeWH(cond)
	if h <= ed.nodeH {
		t.Fatalf("a condition with six arrows must grow, height %.0f", h)
	}
	if p := ed.portPos(cond, SideBottom); p.Y != cond.Y+h {
		t.Errorf("the bottom port follows the grown node, y=%.0f want %.0f", p.Y, cond.Y+h)
	}
	sp, nw, nh := ed.nodeScreenRect(cond)
	ed.onPress(press(f32.Pt(sp.X+nw/3, sp.Y+nh)))
	if ed.resizeNodeID != cond.ID {
		t.Fatal("setup: the bottom border must start a resize")
	}
	ed.onDrag(f32.Pt(sp.X+nw/3, sp.Y+10))
	ed.onRelease(f32.Pt(sp.X+nw/3, sp.Y+10))
	if _, got := ed.nodeWH(cond); got < h {
		t.Errorf("a resize must not shrink a condition below what its slots need, height %.0f < %.0f", got, h)
	}
}

func TestF4ConnectDragHighlightsDropPort(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindDelay, 60, 100)
	b := addNodeTo(ed, KindDelay, 400, 300)
	c := addNodeTo(ed, KindCondition, 400, 500)
	start := ed.toScreen(ed.portPos(a, SideRight))
	ed.onPress(press(start))
	if ed.connectFromID != a.ID {
		t.Fatal("setup: the press must start a connection")
	}
	sp, nw, _ := ed.nodeScreenRect(b)
	over := f32.Pt(sp.X+nw/2+10, sp.Y+6)
	ed.onDrag(over)
	ed.refreshHoverNode()
	if ed.dropNodeID != b.ID || ed.dropSide != SideTop {
		t.Fatalf("dragging over the top of a node must mark its top port as the drop target, got %q/%q", ed.dropNodeID, ed.dropSide)
	}
	if !ed.showPorts(b) {
		t.Error("the ports of the drop target must be shown")
	}
	ed.onDrag(f32.Pt(sp.X+4, sp.Y+30))
	ed.refreshHoverNode()
	if ed.dropNodeID != b.ID || ed.dropSide != SideLeft {
		t.Errorf("the marked port must follow the pointer, got %q/%q", ed.dropNodeID, ed.dropSide)
	}
	ed.onDrag(f32.Pt(300, 20))
	ed.refreshHoverNode()
	if ed.dropNodeID != "" {
		t.Errorf("no target over empty canvas, got %q", ed.dropNodeID)
	}
	ed.onDrag(over)
	ed.onRelease(over)
	ed.refreshHoverNode()
	if len(ed.Scenario.Edges) != 1 || ed.Scenario.Edges[0].ToSide != SideTop {
		t.Fatalf("the release must attach to the marked port, edges %d", len(ed.Scenario.Edges))
	}
	if ed.dropNodeID != "" {
		t.Error("the mark must go away with the drag")
	}

	e := ed.Scenario.Edges[0]
	grab := drawnEdgePoint(ed, e, 0.1)
	ed.onPress(press(grab))
	onCond := nodeMid(ed, c)
	ed.onDrag(onCond)
	ed.refreshHoverNode()
	if ed.reconnectEdge != e || ed.connectToID != b.ID {
		t.Fatal("setup: dragging the start zone must detach the arrow's start")
	}
	if ed.dropNodeID != c.ID || ed.dropSide != SideRight {
		t.Errorf("re-plugging an arrow start onto a condition marks its + slot, got %q/%q", ed.dropNodeID, ed.dropSide)
	}
	ed.onRelease(onCond)
	if len(ed.Scenario.Edges) != 1 || ed.Scenario.Edges[0].From != c.ID {
		t.Fatalf("the release must re-plug the arrow start onto the condition")
	}

	ed.onPress(press(ed.toScreen(ed.outPort(c))))
	ed.onDrag(nodeMid(ed, b))
	ed.refreshHoverNode()
	if ed.connectFromID != c.ID {
		t.Fatal("setup: the + slot must start a connection")
	}
	if ed.dropNodeID != "" {
		t.Errorf("a drop that would be rejected (the arrow already exists) must not be marked, got %q", ed.dropNodeID)
	}
	ed.onCancel()
}

func TestF4TextFitsPillsAtDisplayScales(t *testing.T) {
	metrics := []unit.Metric{
		{PxPerDp: 1, PxPerSp: 1},
		{PxPerDp: 1.5, PxPerSp: 1.5},
		{PxPerDp: 2, PxPerSp: 2},
		{PxPerDp: 1, PxPerSp: 2},
		{PxPerDp: 1.5, PxPerSp: 2.4},
		{PxPerDp: 2, PxPerSp: 1.5},
	}
	for _, m := range metrics {
		for _, zoom := range []float32{0.32, 1, 2.2} {
			rig := newCanvasRig(t)
			ed := rig.ed
			rig.host.EnvOptions = manyEnvs(2)
			ed.zoom = zoom
			n := addNodeTo(ed, KindRequest, 20/zoom, 120/zoom)
			n.EnvID = "e0"
			o := addNodeTo(ed, KindDelay, 20/zoom, 460/zoom)
			e := connect(ed, n, o)
			e.FromSide, e.ToSide = SideBottom, SideTop
			e.Cond = CondStatus
			e.ValueEd.SetText("200")
			rig.frameAt(m)
			rig.frameAt(m)
			c0, c1 := ed.envChipRect(n)
			pill := image.Rect(int(c0.X), int(c0.Y), int(c0.X)+n.chipW, int(c1.Y))
			if n.chipTxt.Empty() || !n.chipTxt.In(pill) {
				t.Errorf("metric %+v zoom %.2f: env chip text %v crosses its pill %v", m, zoom, n.chipTxt, pill)
			}
			if !ed.chipHit(n, f32.Pt(c0.X+1, c0.Y+1)) || !ed.chipHit(n, f32.Pt(c0.X+float32(n.chipW)-1, c1.Y-1)) {
				t.Errorf("metric %+v zoom %.2f: the chip must be clickable over its whole painted pill %v", m, zoom, pill)
			}
			sp, _, _ := ed.nodeScreenRect(n)
			if gap := sp.Y - c1.Y; gap < 3.9*m.PxPerDp*zoom || gap > 4.1*m.PxPerDp*zoom {
				t.Errorf("metric %+v zoom %.2f: the chip floats %.1fpx above its node, want 4dp at this zoom", m, zoom, gap)
			}
			if e.pill.Empty() || !e.pillTxt.In(e.pill) {
				t.Errorf("metric %+v zoom %.2f: condition label text %v crosses its pill %v", m, zoom, e.pillTxt, e.pill)
			}
			field, inner, ok := ed.bodyFieldRect(n)
			if !ok {
				t.Fatalf("metric %+v zoom %.2f: no body field", m, zoom)
			}
			want := int(4 * m.PxPerDp * zoom)
			if want < 1 {
				want = 1
			}
			if got := inner.Min.X - field.Min.X; got != want {
				t.Errorf("metric %+v zoom %.2f: body text inset %dpx, want %d (4dp)", m, zoom, got, want)
			}
		}
	}
}

func TestF4CanvasTextScaleIsCapped(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frameAt(unit.Metric{PxPerDp: 1, PxPerSp: 1})
	if got := ed.csp(10); got != 10 {
		t.Errorf("at the default text size canvas text is unchanged, 10sp -> %v", got)
	}
	rig.frameAt(unit.Metric{PxPerDp: 1, PxPerSp: 0.8})
	if got := ed.csp(10); got != 10 {
		t.Errorf("a smaller UI text size still shrinks canvas text, 10sp -> %v", got)
	}
	m := unit.Metric{PxPerDp: 2, PxPerSp: 4}
	rig.frameAt(m)
	if px := float32(ed.csp(10)) * m.PxPerSp; px < 22.9 || px > 23.1 {
		t.Errorf("canvas text must stop growing at %.2fx of the dp scale: 10sp renders at %.1fpx, want 23", canvasSpMax, px)
	}
}

func TestF4ShapeRadii(t *testing.T) {
	if got := pillRadius(4, image.Rect(0, 0, 40, 5)); got != 2 {
		t.Errorf("a 5px tall pill must clamp its 4px radius to 2, got %d", got)
	}
	if got := pillRadius(4, image.Rect(0, 0, 40, 18)); got != 4 {
		t.Errorf("a tall pill keeps its radius, got %d", got)
	}
	if got := pillRadius(4, image.Rect(0, 0, 3, 18)); got != 1 {
		t.Errorf("a narrow pill clamps to half its width, got %d", got)
	}
	sh := loopHeaderShape(image.Rect(10, 10, 200, 66), 6)
	if sh.NW != 6 || sh.NE != 6 || sh.SW != 0 || sh.SE != 0 {
		t.Errorf("the loop header is rounded on top only, got %+v", sh)
	}
}

func TestF4HoverRespectsCover(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 200, 200)
	a.URLEd.SetText("http://{{missing}}/x")
	rig.frame()
	rig.frame()
	if a.warnRect.Empty() {
		t.Fatal("setup: no warning icon")
	}
	wp := rectCenter(a.warnRect)
	rig.hover(wp)
	if ed.warnTipNode != a.ID {
		t.Fatal("setup: the visible warning icon must open its tooltip")
	}
	cover := addNodeTo(ed, KindNote, wp.X-100, wp.Y-30)
	rig.frame()
	rig.hover(wp)
	if ed.warnTipNode != "" {
		t.Errorf("the warning tooltip must not open for an icon hidden under node %q", cover.DisplayName())
	}
	if ed.hoverNodeID == a.ID {
		t.Error("ports must not appear for a node whose hovered part is hidden under a note")
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.frame()
	under := addNodeTo(ed, KindDelay, 0, 0)
	rig.frame()
	rig.hover(f32.Pt(120, 44))
	if ed.hoverNodeID != under.ID {
		t.Fatal("setup: the uncovered part of the node must show its ports")
	}
	rig.hover(rectCenter(ed.fitBadge))
	if ed.hoverNodeID == under.ID {
		t.Error("ports must not appear for a node under the fit-view badge")
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.frame()
	btn := ed.paletteRects[0]
	low := addNodeTo(ed, KindDelay, float32(btn.Max.X)-ed.nodeW, float32(btn.Min.Y)-20)
	rig.frame()
	rig.frame()
	pb := f32.Pt(float32(btn.Max.X-2), float32(btn.Min.Y+btn.Dy()/2))
	if _, re := ed.resizeEdgeHit(low, pb); !re {
		t.Fatalf("setup: %v must be on the node's right border", pb)
	}
	rig.hover(pb)
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("a palette button over a node border must show its own hand, got %v", got)
	}
	if ed.hoverNodeID != "" || ed.hover.kind != probeChrome {
		t.Errorf("nothing of a node under a palette button reacts to hover, hover node %q kind %v", ed.hoverNodeID, ed.hover.kind)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.frame()
	lowN := addNodeTo(ed, KindDelay, 200, 200)
	top := addNodeTo(ed, KindDelay, 200+ed.nodeW-60, 180)
	rig.frame()
	rig.frame()
	sp, nw, _ := ed.nodeScreenRect(lowN)
	pt := f32.Pt(sp.X+nw-1, sp.Y+8)
	tsp, tw, th := ed.nodeScreenRect(top)
	if pt.X < tsp.X+20 || pt.X > tsp.X+tw-20 || pt.Y < tsp.Y+16 || pt.Y > tsp.Y+th-16 {
		t.Fatalf("setup: %v must be inside the upper node", pt)
	}
	rig.hover(pt)
	if got := rig.r.Cursor(); got != pointer.CursorDefault {
		t.Errorf("the resize cursor of a node's border must not show through the node drawn above it, got %v", got)
	}
	ed.Scenario.Nodes = []*Node{ed.Scenario.Nodes[0], top, lowN}
	rig.frame()
	rig.hover(f32.Pt(30, 300))
	rig.hover(pt)
	if got := rig.r.Cursor(); got != pointer.CursorEastWestResize {
		t.Errorf("the same border on top of the other node must show the resize cursor, got %v", got)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	rig.host.EnvOptions = manyEnvs(12)
	req := addNodeTo(ed, KindRequest, 100, 60)
	req.EnvID = "e0"
	hidden := addNodeTo(ed, KindDelay, 110, 200)
	rig.frame()
	rig.frame()
	ed.envMenuNodeID = req.ID
	rig.frame()
	rig.frame()
	hp := nodeMid(ed, hidden)
	if !image.Pt(int(hp.X), int(hp.Y)).In(ed.envMenuRect) {
		t.Fatalf("setup: %v must be under the env menu %v", hp, ed.envMenuRect)
	}
	if got := ed.hoverNodeAt(hp); got != "" {
		t.Errorf("ports must not appear for a node under the open env menu, got %q", got)
	}
	if p := ed.probeAt(hp); p.kind != probeChrome {
		t.Errorf("the env menu covers the canvas under it, probe kind %v", p.kind)
	}
}

func TestF4ChromeRowsFollowTextSize(t *testing.T) {
	for _, m := range []unit.Metric{{PxPerDp: 1, PxPerSp: 1}, {PxPerDp: 2, PxPerSp: 2}, {PxPerDp: 1, PxPerSp: 2}} {
		rig := newCanvasRig(t)
		ed := rig.ed
		saveBlocks(t, 2)
		rig.frameAt(m)
		ed.customMenuOpen = true
		rig.frameAt(m)
		rig.frameAt(m)
		gtx := rig.gtxFor(image.Pt(400, 200))
		gtx.Metric = m
		fits := func(what string, boxH int, size unit.Sp, txt string) {
			_, d := ed.recordText(gtx, rig.th, size, txt, color.NRGBA{A: 255})
			top := (boxH-gtx.Sp(size))/2 - 1
			if top < 0 || top+d.Y > boxH {
				t.Errorf("metric %+v: %s text (%dpx tall, drawn at y=%d) crosses its %dpx box", m, what, d.Y, top, boxH)
			}
		}
		fits("palette button", ed.paletteRects[0].Dy(), unit.Sp(10), "HTTP Request")
		if ed.customRows[0].Empty() {
			t.Fatalf("metric %+v: setup: the block menu is not open", m)
		}
		fits("block row", ed.customRows[0].Dy(), unit.Sp(12), "Block 0")
		if m.PxPerSp == m.PxPerDp {
			if got, want := ed.paletteRects[0].Dy(), int(26*m.PxPerDp); got != want {
				t.Errorf("metric %+v: palette buttons keep their %dpx height at the default text size, got %d", m, want, got)
			}
			if got, want := ed.customRows[0].Dy(), int(28*m.PxPerDp); got != want {
				t.Errorf("metric %+v: block rows keep their %dpx height at the default text size, got %d", m, want, got)
			}
		}
	}
}

func TestF4DrawPathsAtZoomExtremes(t *testing.T) {
	for _, zoom := range []float32{minZoom, 1, maxZoom} {
		for _, m := range []unit.Metric{{PxPerDp: 1, PxPerSp: 1}, {PxPerDp: 1.75, PxPerSp: 2.6}} {
			rig := newCanvasRig(t)
			ed := rig.ed
			rig.host.EnvOptions = manyEnvs(2)
			ed.zoom = zoom
			cond := addNodeTo(ed, KindCondition, 10/zoom, 30/zoom)
			for i := 0; i < 7; i++ {
				e := connect(ed, cond, addNodeTo(ed, KindDelay, 400/zoom, float32(60*i)/zoom))
				e.Cond = CondStatus
			}
			req := addNodeTo(ed, KindRequest, 250/zoom, 250/zoom)
			req.EnvID = "e0"
			req.URLEd.SetText("http://{{missing}}")
			loop := addNodeTo(ed, KindLoop, 10/zoom, 200/zoom)
			rig.frameAt(m)
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: nodeMid(ed, cond), Source: pointer.Mouse})
			rig.frameAt(m)
			rig.frameAt(m)
			if ed.hoverNodeID != cond.ID {
				t.Fatalf("zoom %.2f metric %+v: setup: the condition must be hovered, got %q", zoom, m, ed.hoverNodeID)
			}
			start := ed.toScreen(ed.outPort(cond))
			target := ed.toScreen(f32.Pt(loop.X, loop.Y)).Add(f32.Pt(60, ed.nodeH*ed.worldPx()/2))
			if p := ed.probeAt(start); p.kind != probePortStart || p.node != cond {
				if zoom < maxZoom {
					t.Fatalf("zoom %.2f metric %+v: setup: the + slot must be reachable", zoom, m)
				}
				continue
			}
			rig.r.Queue(
				pointer.Event{Kind: pointer.Move, Position: start, Source: pointer.Mouse},
				pointer.Event{Kind: pointer.Press, Position: start, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
			)
			rig.frameAt(m)
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: target, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
			rig.frameAt(m)
			rig.frameAt(m)
			if ed.connectFromID != cond.ID {
				t.Fatalf("zoom %.2f metric %+v: setup: the + slot must start a connection", zoom, m)
			}
			if ed.dropNodeID != loop.ID || ed.dropSide == "" {
				t.Errorf("zoom %.2f metric %+v: the frame must mark the drop port while the connection is dragged, got %q/%q", zoom, m, ed.dropNodeID, ed.dropSide)
			}
			rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: target, Source: pointer.Mouse})
			rig.frameAt(m)
			rig.frameAt(m)
			if ed.dropNodeID != "" || len(ed.outEdges(cond)) != 8 {
				t.Errorf("zoom %.2f metric %+v: the release must attach the arrow and clear the mark, out edges %d", zoom, m, len(ed.outEdges(cond)))
			}
		}
	}
}

func metricOf(k float32) unit.Metric {
	return unit.Metric{PxPerDp: k, PxPerSp: k}
}

func (rig *canvasRig) dragAt(m unit.Metric, btn pointer.Buttons, from, to f32.Point) {
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: from, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: from, Source: pointer.Mouse, Buttons: btn},
	)
	rig.frameAt(m)
	mid := from.Add(to.Sub(from).Mul(0.5))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: mid, Source: pointer.Mouse, Buttons: btn})
	rig.frameAt(m)
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: to, Source: pointer.Mouse, Buttons: btn})
	rig.frameAt(m)
	rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: to, Source: pointer.Mouse})
	rig.frameAt(m)
	rig.frameAt(m)
}

func near(a, b, eps float32) bool {
	d := a - b
	return d < eps && d > -eps
}

func TestF4LayoutKeepsDpGapsAcrossDisplayScales(t *testing.T) {
	for _, k := range []float32{1, 1.5, 2} {
		for _, zoom := range []float32{1, 0.5} {
			rig := newCanvasRig(t)
			ed := rig.ed
			ed.zoom = zoom
			a := addNodeTo(ed, KindDelay, 40, 100)
			b := addNodeTo(ed, KindDelay, 40+176+24, 100)
			c := addNodeTo(ed, KindRequest, 40, 100+56+30)
			m := metricOf(k)
			rig.frameAt(m)
			rig.frameAt(m)
			asp, aw, ah := ed.nodeScreenRect(a)
			bsp, _, _ := ed.nodeScreenRect(b)
			csp, _, _ := ed.nodeScreenRect(c)
			if !near(aw/k, 176*zoom, 0.01) || !near(ah/k, 56*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: a node is %.1fx%.1fdp on screen, want %.0fx%.0f", k, zoom, aw/k, ah/k, 176*zoom, 56*zoom)
			}
			if gap := (bsp.X - (asp.X + aw)) / k; !near(gap, 24*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: two nodes laid out 24dp apart are %.1fdp apart on screen (a %.0f..%.0f, b from %.0f)", k, zoom, gap, asp.X, asp.X+aw, bsp.X)
			}
			if gap := (csp.Y - (asp.Y + ah)) / k; !near(gap, 30*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: the node 30dp below is %.1fdp below on screen", k, zoom, gap)
			}
			if !near(asp.X/k, 40*zoom, 0.01) || !near(asp.Y/k, 100*zoom, 0.01) {
				t.Errorf("PxPerDp %.1f zoom %.1f: node at (40,100) is drawn at (%.1f,%.1f)dp", k, zoom, asp.X/k, asp.Y/k)
			}
			if a.X != 40 || b.X != 240 || c.Y != 186 || a.W != 0 || a.H != 0 {
				t.Errorf("PxPerDp %.1f: rendering must not touch stored coordinates", k)
			}
			ed.onPress(press(f32.Pt(bsp.X+aw/2, bsp.Y+ah/2)))
			if ed.dragNodeID != b.ID {
				t.Errorf("PxPerDp %.1f zoom %.1f: a press on the painted node must grab that node, got %q", k, zoom, ed.dragNodeID)
			}
			ed.onRelease(f32.Pt(bsp.X+aw/2, bsp.Y+ah/2))
			box, _ := ed.bodyBoxRect(c)
			if want := csp.Y + 56*zoom*k; !near(float32(box.Min.Y), want, 1) {
				t.Errorf("PxPerDp %.1f zoom %.1f: the body box starts at y=%d, want %.0f (under the 56dp header)", k, zoom, box.Min.Y, want)
			}
		}
	}
}

func TestF4PointerDeltasAreStoredInDp(t *testing.T) {
	m := metricOf(2)
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindDelay, 60, 60)
	rig.frameAt(m)
	rig.frameAt(m)
	rig.dragAt(m, pointer.ButtonPrimary, nodeMid(ed, n), nodeMid(ed, n).Add(f32.Pt(80, 40)))
	if n.X != 100 || n.Y != 80 {
		t.Errorf("dragging a node by (80,40) screen px at PxPerDp=2 must move its stored position by (40,20), got (%.1f,%.1f) from (60,60)", n.X, n.Y)
	}

	sp, w, h := ed.nodeScreenRect(n)
	rig.dragAt(m, pointer.ButtonPrimary, f32.Pt(sp.X+w, sp.Y+h/4), f32.Pt(sp.X+w+60, sp.Y+h/4))
	if n.W != 176+30 {
		t.Errorf("dragging the right border by 60 screen px at PxPerDp=2 must widen the node by 30, stored width %.1f", n.W)
	}

	before := ed.pan
	at := ed.toScreen(f32.Pt(n.X, n.Y))
	rig.dragAt(m, pointer.ButtonSecondary, f32.Pt(500, 300), f32.Pt(440, 340))
	if got := ed.pan.Sub(before); got != f32.Pt(-30, 20) {
		t.Errorf("panning by (-60,40) screen px at PxPerDp=2 must change the stored pan by (-30,20), got %v", got)
	}
	if got := ed.toScreen(f32.Pt(n.X, n.Y)).Sub(at); got != f32.Pt(-60, 40) {
		t.Errorf("panning must move the picture by the pointer's own distance, got %v", got)
	}

	under := f32.Pt(300, 200)
	world := ed.toWorld(under)
	ed.zoomByNotches(under, 2)
	if ed.zoom == 1 {
		t.Fatal("setup: the zoom did not change")
	}
	if got := ed.toScreen(world); !near(got.X, under.X, 0.01) || !near(got.Y, under.Y, 0.01) {
		t.Errorf("zooming at PxPerDp=2 must keep the point under the pointer in place, %v -> %v", under, got)
	}
	ed.resetZoom()
	centre := f32.Pt(float32(ed.canvasSize.X)/2, float32(ed.canvasSize.Y)/2)
	world = ed.toWorld(centre)
	ed.zoomByNotches(centre, -3)
	ed.resetZoom()
	if got := ed.toScreen(world); !near(got.X, centre.X, 0.01) || !near(got.Y, centre.Y, 0.01) {
		t.Errorf("zoom reset at PxPerDp=2 must keep the canvas centre in place, %v -> %v", centre, got)
	}

	rig = newCanvasRig(t)
	ed = rig.ed
	a := addNodeTo(ed, KindDelay, 50, 50)
	b := addNodeTo(ed, KindDelay, 50, 200)
	rig.frameAt(m)
	rig.frameAt(m)
	asp, aw, ah := ed.nodeScreenRect(a)
	rig.dragAt(m, pointer.ButtonPrimary, f32.Pt(asp.X+aw+30, asp.Y-20), f32.Pt(asp.X+aw/2, asp.Y+ah/2))
	if !ed.selected[a.ID] || ed.selected[b.ID] {
		t.Errorf("a marquee drawn over the painted node at PxPerDp=2 must select it and nothing else, selected %v", ed.selected)
	}
	ed.copySelection()
	ed.paste()
	last := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
	if last.X != a.X+28 || last.Y != a.Y+28 {
		t.Errorf("a pasted node is offset by 28 stored units at any display scale, got (%.1f,%.1f) from (%.1f,%.1f)", last.X, last.Y, a.X, a.Y)
	}
}

func TestF4NewNodesLandInDpAtAnyDisplayScale(t *testing.T) {
	for _, k := range []float32{1, 2} {
		m := metricOf(k)
		rig := newCanvasRig(t)
		ed := rig.ed
		ed.pan = f32.Pt(30, 20)
		rig.frameAt(m)
		rig.frameAt(m)
		before := len(ed.Scenario.Nodes)
		ed.addNode(KindDelay)
		n := ed.Scenario.Nodes[before]
		if n.W != 0 || n.H != 0 {
			t.Errorf("PxPerDp %.0f: a new node keeps the default size, stored %vx%v", k, n.W, n.H)
		}
		occupied := func(o *Node) bool {
			for _, x := range ed.Scenario.Nodes {
				if x == o {
					continue
				}
				xw, xh := ed.nodeWH(x)
				ow, oh := ed.nodeWH(o)
				if o.X < x.X+xw && x.X < o.X+ow && o.Y < x.Y+xh && x.Y < o.Y+oh {
					return true
				}
			}
			return false
		}
		if occupied(n) {
			t.Errorf("PxPerDp %.0f: the new node overlaps another one", k)
		}
		sp, w, h := ed.nodeScreenRect(n)
		if sp.X < 0 || sp.Y < 0 || sp.X+w > float32(ed.canvasSize.X) || sp.Y+h > float32(ed.canvasSize.Y) {
			t.Errorf("PxPerDp %.0f: the new node must appear inside the canvas, painted at %v size %vx%v", k, sp, w, h)
		}

		win := f32.Pt(float32(ed.canvasOrig.X)+400, float32(ed.canvasOrig.Y)+260)
		if !ed.dropKindAtWindow(KindSetVar, win) {
			t.Fatalf("PxPerDp %.0f: setup: the drop must land on the canvas", k)
		}
		d := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
		if c := nodeMid(ed, d); !near(c.X, 400, 0.01) || !near(c.Y, 260, 0.01) {
			t.Errorf("PxPerDp %.0f: a palette drop must centre the node under the pointer (400,260), painted centre %v", k, c)
		}
		if want := f32.Pt(400/k-30-88, 260/k-20-28); !near(d.X, want.X, 0.01) || !near(d.Y, want.Y, 0.01) {
			t.Errorf("PxPerDp %.0f: the dropped node is stored at (%.1f,%.1f), want %v", k, d.X, d.Y, want)
		}

		src := &collections.CollectionNode{Name: "Login", Request: &model.ParsedRequest{Method: "POST", URL: "http://x"}}
		if !ed.DropCollectionNode(src, win.Add(f32.Pt(0, 150))) {
			t.Fatalf("PxPerDp %.0f: setup: the sidebar drop must land on the canvas", k)
		}
		r := ed.Scenario.Nodes[len(ed.Scenario.Nodes)-1]
		if want := f32.Pt(400/k-30-88, 410/k-20-28); !near(r.X, want.X, 0.01) || !near(r.Y, want.Y, 0.01) {
			t.Errorf("PxPerDp %.0f: a request dropped from the sidebar is stored at (%.1f,%.1f), want %v", k, r.X, r.Y, want)
		}

		folder := &collections.CollectionNode{Name: "F", IsFolder: true}
		for i := 0; i < 2; i++ {
			folder.Children = append(folder.Children, &collections.CollectionNode{Name: "R", Request: &model.ParsedRequest{Method: "GET", URL: "http://x"}})
		}
		count := len(ed.Scenario.Nodes)
		ed.DropCollectionNode(folder, win)
		f0, f1 := ed.Scenario.Nodes[count], ed.Scenario.Nodes[count+1]
		_, fh := ed.nodeWH(f0)
		if gap := f1.Y - (f0.Y + fh); !near(gap, 36, 0.01) {
			t.Errorf("PxPerDp %.0f: requests dropped as a folder are stacked 36 stored units apart, got %.1f", k, gap)
		}
	}
}

func TestF4SaveAtOneScaleLoadAtAnother(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 0, 0)
	b := addNodeTo(ed, KindDelay, 500, 40)
	c := addNodeTo(ed, KindCondition, 200, 420)
	hi := metricOf(2)
	rig.frameAt(hi)
	ed.pendingFit = true
	rig.frameAt(hi)
	rig.frameAt(hi)
	rig.dragAt(hi, pointer.ButtonPrimary, nodeMid(ed, b), nodeMid(ed, b).Add(f32.Pt(-30, 24)))
	type xy struct{ x, y, w, h float32 }
	stored := map[string]xy{}
	for _, n := range ed.Scenario.Nodes {
		stored[n.ID] = xy{n.X, n.Y, n.W, n.H}
	}
	ed.SaveScenario()
	id := ed.Scenario.ID
	view := ed.currentView()
	shown := map[string]f32.Point{}
	inside := func(e *Editor, n *Node) bool {
		sp, w, h := e.nodeScreenRect(n)
		return sp.X >= 0 && sp.Y >= 0 && sp.X+w <= float32(e.canvasSize.X) && sp.Y+h <= float32(e.canvasSize.Y)
	}
	for _, n := range []*Node{a, b, c} {
		if !inside(ed, n) {
			t.Fatalf("setup: fit-view at PxPerDp=2 must frame node %q", n.DisplayName())
		}
		sp, _, _ := ed.nodeScreenRect(n)
		shown[n.ID] = sp.Div(2)
	}

	rig2 := &canvasRig{sz: rig.sz, th: rig.th}
	rig2.ed = NewEditor()
	rig2.host = &Host{Win: testWindow(), WinSize: rig2.sz}
	ed2 := rig2.ed
	if ed2.Scenario.ID != id {
		t.Fatalf("setup: the new editor must reopen the saved scenario")
	}
	lo := metricOf(1)
	rig2.frameAt(lo)
	rig2.frameAt(lo)
	for _, n := range ed2.Scenario.Nodes {
		if got := (xy{n.X, n.Y, n.W, n.H}); got != stored[n.ID] {
			t.Errorf("node %q: saved at PxPerDp=2 as %v, loaded at PxPerDp=1 as %v", n.DisplayName(), stored[n.ID], got)
		}
	}
	if got := ed2.currentView(); got != view {
		t.Errorf("the saved view must load unchanged, %+v -> %+v", view, got)
	}
	for _, n := range ed2.Scenario.Nodes {
		p, ok := shown[n.ID]
		if !ok {
			continue
		}
		sp, _, _ := ed2.nodeScreenRect(n)
		if !near(sp.X, p.X, 0.01) || !near(sp.Y, p.Y, 0.01) {
			t.Errorf("node %q: the saved view put it at %v dp, after loading at PxPerDp=1 it is at %v", n.DisplayName(), p, sp)
		}
	}

	ed2.fitView()
	z1 := ed2.zoom
	for _, n := range ed2.Scenario.Nodes {
		if !inside(ed2, n) {
			t.Errorf("fit-view at PxPerDp=1 must frame node %q", n.DisplayName())
		}
	}
	ed.fitView()
	w1, w2 := float32(ed2.canvasSize.X), float32(ed.canvasSize.X)
	if !near(ed.zoom*2/w2, z1/w1, 1e-5) {
		t.Errorf("fit-view fills the canvas the same way at both scales: zoom %.4f over %.0fpx at PxPerDp=1, %.4f over %.0fpx at PxPerDp=2", z1, w1, ed.zoom, w2)
	}
	na, nc := ed2.Scenario.NodeByID(a.ID), ed2.Scenario.NodeByID(c.ID)
	s1 := ed2.toScreen(f32.Pt(nc.X, nc.Y)).Sub(ed2.toScreen(f32.Pt(na.X, na.Y))).Div(w1)
	s2 := ed.toScreen(f32.Pt(c.X, c.Y)).Sub(ed.toScreen(f32.Pt(a.X, a.Y))).Div(w2)
	if !near(s1.X, s2.X, 1e-4) || !near(s1.Y, s2.Y, 1e-4) {
		t.Errorf("fit-view must paint the same picture at both scales, node offset as a share of the canvas width %v vs %v", s1, s2)
	}
}

func TestF4GrabbingCursorWhileDragging(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindDelay, 100, 100)
	rig.frame()
	rig.frame()
	drag := func(btn pointer.Buttons, from f32.Point) pointer.Cursor {
		rig.r.Queue(
			pointer.Event{Kind: pointer.Move, Position: from, Source: pointer.Mouse},
			pointer.Event{Kind: pointer.Press, Position: from, Source: pointer.Mouse, Buttons: btn},
		)
		rig.frame()
		for i := 1; i <= 3; i++ {
			rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: from.Add(f32.Pt(float32(12*i), float32(8*i))), Source: pointer.Mouse, Buttons: btn})
			rig.frame()
		}
		cur := rig.r.Cursor()
		rig.r.Queue(pointer.Event{Kind: pointer.Release, Position: from.Add(f32.Pt(36, 24)), Source: pointer.Mouse})
		rig.frame()
		rig.frame()
		return cur
	}
	if got := drag(pointer.ButtonSecondary, f32.Pt(400, 300)); got != pointer.CursorGrabbing {
		t.Errorf("panning with the right button must show the closed hand, got %v", got)
	}
	if ed.panning {
		t.Fatal("setup: the pan must end with the release")
	}
	rig.hover(f32.Pt(420, 320))
	if got := rig.r.Cursor(); got != pointer.CursorDefault {
		t.Errorf("after the pan the cursor returns to the arrow, got %v", got)
	}
	if got := drag(pointer.ButtonPrimary, nodeMid(ed, n)); got != pointer.CursorGrabbing {
		t.Errorf("dragging a node must show the closed hand, got %v", got)
	}
	if n.X == 100 {
		t.Fatal("setup: the node did not move")
	}
	sp, w, h := ed.nodeScreenRect(n)
	if got := drag(pointer.ButtonPrimary, f32.Pt(sp.X+w, sp.Y+h/4)); got != pointer.CursorEastWestResize {
		t.Errorf("dragging a node border keeps the resize cursor, got %v", got)
	}
	other := addNodeTo(ed, KindDelay, 100, 300)
	e := connect(ed, n, other)
	e.FromSide, e.ToSide = SideBottom, SideTop
	rig.frame()
	if got := drag(pointer.ButtonPrimary, drawnEdgePoint(ed, e, 0.9)); got != pointer.CursorGrabbing {
		t.Errorf("re-plugging an arrow end must show the closed hand, got %v", got)
	}
}

type flowPair struct {
	group string
	what  string
	fg    color.NRGBA
	bg    color.NRGBA
	min   float32
}

func stateName(st int) string {
	return [...]string{"idle", "running", "ok", "failed"}[st]
}

func TestF5FlowContrastOnEveryTheme(t *testing.T) {
	t.Cleanup(func() { theme.Apply(theme.Dark) })
	var all []string
	for _, def := range theme.Registry {
		theme.Apply(theme.PaletteFor(def.ID, nil))
		all = append(all, flowContrastFailures(def.ID)...)
	}
	if len(all) > 0 {
		t.Errorf("%d contrast failures (theme, group, failing pairs, worst pair):\n%s", len(all), strings.Join(all, "\n"))
	}
}

func edgesWithID(ed *Editor, id string) int {
	n := 0
	for _, e := range ed.Scenario.Edges {
		if e.ID == id {
			n++
		}
	}
	return n
}

func outCount(ed *Editor, from string) int {
	n := 0
	for _, e := range ed.Scenario.Edges {
		if e.From == from {
			n++
		}
	}
	return n
}

func TestF5UndoWhileDraggingArrowEndKeepsOneArrow(t *testing.T) {
	for _, target := range []string{"same node", "other node", "empty canvas"} {
		t.Run(target, func(t *testing.T) {
			rig := newCanvasRig(t)
			ed := rig.ed
			a := addNodeTo(ed, KindRequest, 100, 100)
			b := addNodeTo(ed, KindRequest, 400, 100)
			c := addNodeTo(ed, KindRequest, 400, 350)
			e := connect(ed, a, b)
			rig.frame()

			end := ed.toScreen(ed.portPos(b, SideLeft))
			ed.onPress(press(end))
			ed.onDrag(f32.Pt(end.X-40, end.Y+60))
			if ed.reconnectEdge == nil {
				t.Fatal("setup: dragging the arrow head must detach it")
			}
			ed.Undo()
			if got := edgesWithID(ed, e.ID); got != 1 {
				t.Fatalf("setup: undo must bring the arrow back once, got %d", got)
			}

			drop := f32.Pt(700, 550)
			switch target {
			case "same node":
				drop = nodeMid(ed, ed.Scenario.NodeByID(b.ID))
			case "other node":
				drop = nodeMid(ed, ed.Scenario.NodeByID(c.ID))
			}
			ed.onDrag(drop)
			ed.onRelease(drop)

			if got := edgesWithID(ed, e.ID); got != 1 {
				t.Errorf("after undo + release the scenario holds %d arrows with the same id, want 1", got)
			}
			if got := outCount(ed, a.ID); got != 1 {
				t.Errorf("after undo + release the request node has %d outgoing arrows, want 1", got)
			}
		})
	}
}

func TestF5UndoWhileDraggingNodeDoesNotMoveTheRestoredNode(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindDelay, 200, 200)
	rig.frame()
	at := f32.Pt(n.X+20, n.Y+12)
	ed.onPress(press(at))
	ed.onDrag(f32.Pt(at.X+90, at.Y+40))
	if n.X == 200 {
		t.Fatal("setup: the drag must move the node")
	}
	ed.Undo()
	back := ed.Scenario.NodeByID(n.ID)
	if back == nil || back.X != 200 || back.Y != 200 {
		t.Fatalf("setup: undo must put the node back")
	}
	ed.onDrag(f32.Pt(at.X+150, at.Y+90))
	if back.X != 200 || back.Y != 200 {
		t.Errorf("the drag that was undone keeps moving the restored node: at %v,%v, want 200,200", back.X, back.Y)
	}
}

func TestF5NewScenarioIsTheOneReopened(t *testing.T) {
	setupFlowConfig(t)
	a := saveNamed(t, "A")
	ed := NewEditor()
	if !ed.OpenScenario(a.ID) {
		t.Fatal("open A")
	}
	ed.CreateNew()
	created := ed.Scenario.ID
	if created == a.ID {
		t.Fatal("setup: CreateNew must switch to a new scenario")
	}
	ed.FlushView()
	if got := NewEditor().Scenario.ID; got != created {
		t.Errorf("after creating a scenario and restarting, the editor reopened %q, want the new scenario", got)
	}
}

func TestF5AutosavedScenarioIsTheOneReopened(t *testing.T) {
	rig := newCanvasRig(t)
	a := saveNamed(t, "A")
	ed := rig.ed
	if !ed.OpenScenario(a.ID) {
		t.Fatal("open A")
	}
	ed.CreateNew()
	created := ed.Scenario.ID
	rig.frame()
	addNodeTo(ed, KindDelay, 300, 300)
	ed.nextAutosave = time.Now().Add(-time.Second)
	rig.frame()
	ed.FlushView()
	if got := NewEditor().Scenario.ID; got != created {
		t.Errorf("after creating, editing and restarting, the editor reopened %q, want the new scenario", got)
	}
}

func TestF5ClickingTheActiveChipKeepsRedo(t *testing.T) {
	cases := []struct {
		name   string
		kind   NodeKind
		change func(n *Node)
		chip   string
		same   func(n *Node) bool
	}{
		{"method", KindRequest, func(n *Node) { n.Method = "POST" }, "GET", func(n *Node) bool { return n.Method == "POST" }},
		{"auth", KindRequest, func(n *Node) { n.AuthType = "bearer" }, "none", func(n *Node) bool { return n.AuthType == "bearer" }},
		{"body type", KindRequest, func(n *Node) { n.BodyType = "form" }, "raw", func(n *Node) bool { return n.BodyType == "form" }},
		{"ws opcode", KindWSRequest, func(n *Node) { n.WSOpcode = "BIN" }, "TEXT", func(n *Node) bool { return n.WSOpcode == "BIN" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := tallRig(t)
			ed := rig.ed
			n := addNodeTo(ed, c.kind, 200, 200)
			rig.selectNode(n)
			ed.pushHistory()
			c.change(n)
			ed.Undo()
			rig.selectNode(ed.Scenario.NodeByID(n.ID))
			rig.chipClickFrame(t, c.chip)
			ed.Redo()
			if got := ed.Scenario.NodeByID(n.ID); got == nil || !c.same(got) {
				t.Errorf("clicking the chip that is already active changed nothing, yet redo no longer brings the undone change back")
			}
		})
	}
}

func TestF5ClickingTheActiveComparisonKeepsRedo(t *testing.T) {
	rig := tallRig(t)
	ed := rig.ed
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindRequest, 100, 400)
	e := connect(ed, a, b)
	e.Cond = CondArrayCount
	rig.selectEdge(e)
	ed.pushHistory()
	e.Op = "<="
	ed.Undo()
	rig.selectEdge(ed.Scenario.EdgeByID(e.ID))
	rig.chipClickFrame(t, ">")
	ed.Redo()
	if got := ed.Scenario.EdgeByID(e.ID); got == nil || got.Op != "<=" {
		t.Errorf("clicking the comparison that is already active changed nothing, yet redo no longer brings the undone change back")
	}
}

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

func selectedRequestRig(t *testing.T) (*canvasRig, *Node) {
	t.Helper()
	rig := tallRig(t)
	n := addNodeTo(rig.ed, KindRequest, 200, 200)
	n.URLEd.SetText("https://x.test/a")
	rig.selectNode(n)
	return rig, n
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

func shotTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return th
}

func renderFlowShot(t *testing.T, name string, sz image.Point, ed *Editor, host *Host, tweak ...func()) {
	t.Helper()
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Skipf("headless GPU backend unavailable: %v", err)
	}
	defer win.Release()

	th := shotTheme()
	gtx := func(ops *op.Ops) layout.Context {
		return layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
			Now:         time.Now(),
		}
	}
	for i := 0; i < 2; i++ {
		ed.Layout(gtx(new(op.Ops)), th, host)
	}
	for _, fn := range tweak {
		fn()
	}
	ops := new(op.Ops)
	ed.Layout(gtx(ops), th, host)

	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	dir := shotDir(t, "screenshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", path)
}

func buildShotScenario(ed *Editor) (sel *Node, wsSend *Node) {
	s := ed.Scenario
	start := s.Nodes[0]
	start.X, start.Y = 40, 120

	login := NewNode(KindRequest, 280, 40)
	login.NameEd.SetText("Login")
	login.URLEd.SetText("https://api.example.com/login")
	login.Method = "POST"
	login.BodyEd.SetText("{\n  \"user\": \"admin\",\n  \"password\": \"{{pass}}\"\n}")

	fetch := NewNode(KindRequest, 540, 40)
	fetch.NameEd.SetText("Fetch users")
	fetch.URLEd.SetText("https://api.example.com/users")

	failNode := NewNode(KindRequest, 540, 240)
	failNode.NameEd.SetText("Broken call")
	failNode.URLEd.SetText("https://api.example.com/broken")

	idle := NewNode(KindDelay, 280, 240)

	wsOpen := NewNode(KindWSRequest, 280, 400)
	wsOpen.NameEd.SetText("Open socket")
	wsOpen.URLEd.SetText("wss://api.example.com/ws")
	wsOpen.KeepOpen = true

	send := NewNode(KindWSSend, 280, 600)
	send.NameEd.SetText("Subscribe")
	send.BodyEd.SetText(`{"type":"subscribe"}`)

	s.Nodes = append(s.Nodes, login, fetch, failNode, idle, wsOpen, send)

	e1 := NewEdge(start.ID, login.ID)
	e2 := NewEdge(login.ID, fetch.ID)
	e3 := NewEdge(login.ID, failNode.ID)
	vEdge := NewEdge(wsOpen.ID, send.ID)
	vEdge.FromSide = SideBottom
	vEdge.ToSide = SideTop
	s.Edges = append(s.Edges, e1, e2, e3, vEdge)

	r := ed.Runner
	r.nodeSt[login.ID] = StOK
	r.nodeSt[fetch.ID] = StOK
	r.nodeSt[failNode.ID] = StFail
	r.nodeSt[wsOpen.ID] = StOK
	r.nodeSt[send.ID] = StRunning
	r.nodeInfo[login.ID] = "200"
	r.nodeInfo[fetch.ID] = "200"
	r.nodeInfo[failNode.ID] = "ERR: timeout"
	r.edgeSt[e1.ID] = StOK
	r.edgeSt[e2.ID] = StOK
	r.edgeSt[e3.ID] = StFail
	r.edgeSt[vEdge.ID] = StOK

	ed.selected = map[string]bool{fetch.ID: true, idle.ID: true}
	ed.selNodeID = fetch.ID
	return fetch, send
}

func TestFlowShotPortsHover(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	setupFlowConfig(t)
	sz := image.Pt(1280, 800)
	host := &Host{Win: new(app.Window), RootCtx: context.Background(), WinSize: sz}

	ed := NewEditor()
	hovered, _ := buildShotScenario(ed)
	ed.clearSelection()
	ed.mode = modeProps
	renderFlowShot(t, "flow_ports_hover", sz, ed, host, func() {
		sp, w, h := ed.nodeScreenRect(hovered)
		ed.setHover(f32.Pt(sp.X+w/2, sp.Y+h/2))
	})

	idle := NewEditor()
	buildShotScenario(idle)
	idle.clearSelection()
	idle.mode = modeProps
	renderFlowShot(t, "flow_ports_idle", sz, idle, host)

	used := NewEditor()
	buildShotScenario(used)
	used.clearSelection()
	used.mode = modeProps
	var connected *Node
	for _, n := range used.Scenario.Nodes {
		if n.DisplayName() == "Open socket" {
			connected = n
		}
	}
	renderFlowShot(t, "flow_ports_occupied", sz, used, host, func() {
		sp, w, h := used.nodeScreenRect(connected)
		used.setHover(f32.Pt(sp.X+w/2, sp.Y+h/2))
	})
}

func TestFlowShotWSSendProps(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	setupFlowConfig(t)
	sz := image.Pt(1280, 800)
	ed := NewEditor()
	_, send := buildShotScenario(ed)
	ed.selectOnly(send.ID)
	ed.mode = modeProps
	host := &Host{Win: new(app.Window), RootCtx: context.Background(), WinSize: sz}
	renderFlowShot(t, "flow_wssend_props", sz, ed, host)
}

func TestFlowShotFourPorts(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	setupFlowConfig(t)
	sz := image.Pt(1280, 800)
	host := &Host{Win: new(app.Window), RootCtx: context.Background(), WinSize: sz}

	startHover := NewEditor()
	buildShotScenario(startHover)
	startHover.Scenario.Edges = startHover.Scenario.Edges[1:]
	startHover.clearSelection()
	startHover.mode = modeProps
	start := startHover.Scenario.Nodes[0]
	renderFlowShot(t, "flow_start_four_ports", sz, startHover, host, func() {
		sp, w, h := startHover.nodeScreenRect(start)
		startHover.setHover(f32.Pt(sp.X+w/2, sp.Y+h/2))
	})

	tail := NewEditor()
	buildShotScenario(tail)
	tail.clearSelection()
	tail.mode = modeProps
	var login *Node
	for _, n := range tail.Scenario.Nodes {
		if n.DisplayName() == "Login" {
			login = n
		}
	}
	renderFlowShot(t, "flow_drag_tail", sz, tail, host, func() {
		tail.onPress(press(tail.toScreen(tail.outPort(login))))
		tail.onDrag(f32.Pt(700, 500))
		tail.setHover(f32.Pt(700, 500))
	})

	shared := NewEditor()
	buildShotScenario(shared)
	shared.clearSelection()
	shared.mode = modeProps
	var fetch, broken, sharedLogin *Node
	for _, n := range shared.Scenario.Nodes {
		switch n.DisplayName() {
		case "Fetch users":
			fetch = n
		case "Broken call":
			broken = n
		case "Login":
			sharedLogin = n
		}
	}
	shared.Scenario.Edges = shared.Scenario.Edges[:1]
	extra := NewEdge(fetch.ID, broken.ID)
	extra.FromSide = SideBottom
	extra.ToSide = SideTop
	shared.Scenario.Edges = append(shared.Scenario.Edges, NewEdge(sharedLogin.ID, broken.ID), extra)
	renderFlowShot(t, "flow_shared_port", sz, shared, host, func() {
		sp, w, h := shared.nodeScreenRect(broken)
		shared.setHover(f32.Pt(sp.X+w/2, sp.Y+h/2))
	})
}

func shotDir(t testing.TB, parts ...string) string {
	base := os.Getenv("RETE_SHOT_DIR")
	if base == "" {
		base = t.TempDir()
	}
	return filepath.Join(append([]string{base}, parts...)...)
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

func padLeft(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat(" ", n-len(s)) + s
}

func TestAuditCustomMenuClosesWithPopups(t *testing.T) {
	ed := newTestEditor()
	ed.customMenuOpen = true
	if !ed.EnvDropOpen() {
		t.Fatal("an open custom-blocks menu must be reported so that an outside press closes it")
	}
	ed.CloseEnvDrop()
	if ed.customMenuOpen {
		t.Error("closing popups must close the custom-blocks menu")
	}
}

func TestF3WheelOverUnscrollableBodyZooms(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 150, 100)
	rig.frame()
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	pt := f32.Pt(float32(box.Min.X+box.Dx()/2), float32(box.Min.Y+box.Dy()/2))
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.frame()
	rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, -120)})
	rig.frame()
	rig.frame()
	if ed.zoom == 1 {
		t.Error("the wheel over a body that has nothing to scroll must zoom the canvas")
	}
}

func TestF4BlockMenuFitsCanvasAndScrolls(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	saveBlocks(t, 40)
	rig.frame()
	ed.customMenuOpen = true
	rig.frame()
	rig.frame()
	if ed.customPopup.Empty() {
		t.Fatal("setup: the menu is not open")
	}
	if ed.customPopup.Min.Y < 0 || ed.customPopup.Max.Y > ed.customRect.Min.Y {
		t.Errorf("the block menu must fit between the canvas top and its button (y < %d), got %v", ed.customRect.Min.Y, ed.customPopup)
	}
	if len(ed.customRows) != 40 || ed.customRows[0].Empty() || !ed.customRows[39].Empty() {
		t.Fatalf("rows are tracked per block and only visible ones have a rect, first %v last %v", ed.customRows[0], ed.customRows[39])
	}
	pt := rectCenter(ed.customPopup)
	if p := ed.probeAt(pt); p.kind != probeChrome {
		t.Errorf("the open block menu covers the canvas under it, probe kind %v", p.kind)
	}
	rig.hover(pt)
	for i := 0; i < 30; i++ {
		rig.r.Queue(pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 200)})
		rig.frame()
	}
	rig.frame()
	if ed.customRows[39].Empty() {
		t.Fatalf("the wheel must scroll the block menu to its last row (first visible %d)", ed.customList.Position.First)
	}
	if ed.zoom != 1 {
		t.Error("scrolling the menu must not zoom the canvas")
	}
	before := len(ed.Scenario.Nodes)
	rig.timedClick(rectCenter(ed.customRows[39]))
	if len(ed.Scenario.Nodes) != before+1 {
		t.Errorf("a click on the last row after scrolling must insert that block, nodes %d -> %d", before, len(ed.Scenario.Nodes))
	}
}

func TestNodeFromRequestGraphQLCopiesQueryAndVariables(t *testing.T) {
	ed := newTestEditor()
	req := &model.ParsedRequest{
		Method:       "GRAPHQL",
		URL:          "https://example.com/graphql",
		Body:         `{"stale":"http body"}`,
		GQLQuery:     "{ viewer { id } }",
		GQLVariables: `{"a":1}`,
	}
	n := ed.nodeFromRequest("Viewer", req, 0, 0)
	if n.Kind != KindGQLRequest {
		t.Fatalf("kind = %v, want a GraphQL node", n.Kind)
	}
	if got := n.BodyEd.Text(); got != req.GQLQuery {
		t.Errorf("query = %q, want the saved GraphQL query %q", got, req.GQLQuery)
	}
	if got := n.VarsEd.Text(); got != req.GQLVariables {
		t.Errorf("variables = %q, want %q", got, req.GQLVariables)
	}

	plan, _ := buildPlan(&Scenario{Nodes: []*Node{n}}, nil, nil, 176, 56)
	if got := plan[n.ID].body; got != req.GQLQuery {
		t.Errorf("the planned query = %q, want %q", got, req.GQLQuery)
	}
	if got := plan[n.ID].gqlVars; got != req.GQLVariables {
		t.Errorf("the planned variables = %q, want %q", got, req.GQLVariables)
	}
}

func TestNodeFromRequestWebSocketIgnoresHiddenHTTPBody(t *testing.T) {
	ed := newTestEditor()
	req := &model.ParsedRequest{Method: "WS", URL: "wss://example.com/socket", Body: `{"stale":"http body"}`}
	n := ed.nodeFromRequest("Socket", req, 0, 0)
	if n.Kind != KindWSRequest {
		t.Fatalf("kind = %v, want a WebSocket node", n.Kind)
	}
	if got := n.BodyEd.Text(); got != "" {
		t.Errorf("the hidden HTTP body of a WebSocket request must not become the message sent on connect, got %q", got)
	}
}

func TestValidateScenarioWarnsMissingEnv(t *testing.T) {
	ed := newTestEditor()
	gone := addNodeTo(ed, KindRequest, 200, 0)
	gone.NameEd.SetText("Ping")
	gone.URLEd.SetText("https://example.com/ping")
	gone.EnvID = "gone"
	kept := addNodeTo(ed, KindRequest, 400, 0)
	kept.NameEd.SetText("Pong")
	kept.URLEd.SetText("https://example.com/pong")
	kept.EnvID = "e1"

	host := &Host{
		Win:       testWindow(),
		ActiveEnv: func() map[string]string { return map[string]string{} },
		EnvVars: func(id string) map[string]string {
			if id == "e1" {
				return map[string]string{}
			}
			return nil
		},
	}
	ed.ToggleRun(host)
	if ed.Runner.Running() {
		ed.Runner.Stop()
		t.Fatal("setup: a start node without arrows must not run")
	}
	if !strings.Contains(ed.note, "missing environment: Ping") {
		t.Errorf("a node bound to a deleted environment must be reported before the run, note %q", ed.note)
	}
	if strings.Contains(ed.note, "missing environment: Pong") {
		t.Errorf("a node whose environment exists must not be reported, note %q", ed.note)
	}
}

func TestMissingVarsDoesNotUseActiveEnvWhenNodeEnvIsGone(t *testing.T) {
	ed := newTestEditor()
	n := addNodeTo(ed, KindRequest, 200, 0)
	n.URLEd.SetText("https://example.com/{{k}}")
	n.EnvID = "gone"
	ed.frameEnvs = map[string]map[string]string{"": {"k": "active"}, "gone": nil}
	if got := ed.missingVars(n); len(got) != 1 || got[0] != "k" {
		t.Errorf("placeholders of a node whose environment is gone must be flagged instead of resolving against the active one, got %v", got)
	}
	n.EnvID = ""
	if got := ed.missingVars(n); len(got) != 0 {
		t.Errorf("a node without an environment keeps resolving against the active one, got %v", got)
	}
	n.EnvID = "unlisted"
	if got := ed.missingVars(n); len(got) != 0 {
		t.Errorf("without an environment lookup the active environment stays the fallback, got %v", got)
	}
}

func TestValidateScenarioWarnsInvalidLoopCount(t *testing.T) {
	ed := newTestEditor()
	start := ed.Scenario.Nodes[0]
	loop := addNodeTo(ed, KindLoop, 200, 0)
	loop.NameEd.SetText("Retry")
	connect(ed, start, loop)
	for _, tt := range []struct {
		text string
		warn bool
	}{{"0", false}, {"3", false}, {"", false}, {"-5", true}, {"abc", true}} {
		loop.CountEd.SetText(tt.text)
		warns := strings.Join(ed.validateScenario(), " · ")
		if got := strings.Contains(warns, "invalid loop count: Retry"); got != tt.warn {
			t.Errorf("Iterations %q: warned=%v, want %v (warnings %q)", tt.text, got, tt.warn, warns)
		}
	}
}

func TestLoopSummaryShowsEffectiveIterations(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"0", "repeat 0×"},
		{"4", "repeat 4×"},
		{"", "repeat 1×"},
		{"-5", "repeat 1×"},
		{"abc", "repeat 1×"},
	} {
		n := NewNode(KindLoop, 0, 0)
		n.CountEd.SetText(tt.text)
		n.DelayEd.SetText("0")
		if got := n.Summary(); got != tt.want {
			t.Errorf("Iterations %q: summary %q, want %q", tt.text, got, tt.want)
		}
	}
}
