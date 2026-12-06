package flow

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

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

func TestF3StatusLineKeepsRunBlockHeight(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	sz := image.Pt(280, 600)
	empty := ed.layoutRunBlock(rig.gtxFor(sz), rig.th)
	ed.note = "Auto-saved"
	one := ed.layoutRunBlock(rig.gtxFor(sz), rig.th)
	ed.note = "Warning: empty URL: HTTP Request · empty URL: Second request · empty URL: Third request · 3 unreachable"
	ed.Runner.mu.Lock()
	ed.Runner.status = "Finished with errors · 0 ok · 3 failed"
	ed.Runner.mu.Unlock()
	two := ed.layoutRunBlock(rig.gtxFor(sz), rig.th)
	if empty.Size.Y != one.Size.Y || one.Size.Y != two.Size.Y {
		t.Errorf("the status line must not change the run block height, got %d (empty) / %d (note) / %d (status + long warning)", empty.Size.Y, one.Size.Y, two.Size.Y)
	}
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

func TestF3ShiftDeselectPromotesAnotherNode(t *testing.T) {
	ed := newBlankEditor()
	a := addNodeTo(ed, KindDelay, 100, 100)
	b := addNodeTo(ed, KindDelay, 400, 100)
	ed.selected = map[string]bool{a.ID: true, b.ID: true}
	ed.selNodeID = b.ID
	sp, nw, nh := ed.nodeScreenRect(b)
	ed.onPress(shiftPress(f32.Pt(sp.X+nw/2, sp.Y+nh/2)))
	if ed.selected[b.ID] || !ed.selected[a.ID] {
		t.Fatalf("setup: shift-click must deselect b only, selected = %v", ed.selected)
	}
	if ed.selNodeID != a.ID {
		t.Errorf("the properties panel must move to a node that is still selected, selNodeID = %q", ed.selNodeID)
	}
}

func TestF3DuplicateScenarioIncludesUnsavedEdits(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	ed.SaveScenario()
	rig.frame()
	addNodeTo(ed, KindDelay, 300, 300)
	id, err := DuplicateScenario(ed.Scenario.ID)
	if err != nil {
		t.Fatal(err)
	}
	s, err := LoadScenario(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Nodes) != 2 {
		t.Errorf("a duplicate of the open scenario must include what is on the canvas, nodes = %d, want 2", len(s.Nodes))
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

func TestF3StepAndNewMatchTheirLook(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	ed.Runner.mu.Lock()
	ed.Runner.running = true
	ed.Runner.stepMode = true
	ed.Runner.paused = false
	ed.Runner.stepCh = make(chan struct{}, 1)
	ch := ed.Runner.stepCh
	ed.Runner.mu.Unlock()
	t.Cleanup(func() {
		ed.Runner.mu.Lock()
		ed.Runner.running = false
		ed.Runner.mu.Unlock()
	})
	ed.BtnStep.Click()
	rig.frame()
	if len(ch) != 0 {
		t.Error("Step while the run is not paused must not queue a step")
	}
	ed.note = ""
	ed.BtnNew.Click()
	rig.frame()
	if ed.note == "" {
		t.Error("New during a run must say why nothing happened")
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

func TestF3EnvChipDrawnForNodeJustBelowCanvas(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.host.EnvOptions = func() []EnvOption {
		return []EnvOption{{ID: "", Name: "Active environment"}, {ID: "e1", Name: "Dev"}}
	}
	rig.frame()
	n := addNodeTo(ed, KindRequest, 150, float32(ed.canvasSize.Y+6))
	n.EnvID = "e1"
	rig.frame()
	if n.chipW <= 0 {
		t.Error("the env chip above a node whose top edge is 6px below the canvas is still on screen and must be drawn")
	}
}

func TestF3PanelButtonsShowHandCursor(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	rig.frame()
	pt := f32.Pt(float32(ed.canvasDrawn+4+60), 26)
	rig.r.Queue(pointer.Event{Kind: pointer.Move, Position: pt, Source: pointer.Mouse})
	rig.frame()
	rig.frame()
	if got := rig.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("the Run button must show the hand cursor, got %v", got)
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

func TestF3BlockRowsKeyedByID(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	if err := SaveBlock(scenarioDTO{ID: "blk-a", Name: "A", Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
		t.Fatal(err)
	}
	if err := SaveBlock(scenarioDTO{ID: "blk-b", Name: "B", Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
		t.Fatal(err)
	}
	rig.frame()
	ed.blockRow("blk-b").del.Click()
	if err := SaveBlock(scenarioDTO{ID: "blk-c", Name: "C", Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
		t.Fatal(err)
	}
	rig.frame()
	rig.frame()
	left := map[string]bool{}
	for _, b := range ListBlocks() {
		left[b.ID] = true
	}
	if left["blk-b"] || !left["blk-a"] || !left["blk-c"] {
		t.Errorf("the delete click must hit the block it was made on even when the list changed, blocks left: %v", left)
	}
}
