package flow

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"rete/internal/persist"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
)

func TestAuditClickNearArrowEndKeepsEdge(t *testing.T) {
	for _, at := range []float32{0.85, 0.15} {
		ed := newBlankEditor()
		a := addNodeTo(ed, KindRequest, 100, 100)
		b := addNodeTo(ed, KindDelay, 600, 400)
		e := connect(ed, a, b)
		pt := edgePoint(ed, e, at)
		ed.onPress(press(pt))
		ed.onRelease(pt)
		if len(ed.Scenario.Edges) != 1 {
			t.Fatalf("t=%v: a plain click on an arrow must keep it, edges = %d", at, len(ed.Scenario.Edges))
		}
		if ed.selEdgeID != e.ID {
			t.Errorf("t=%v: a plain click on an arrow must select it, selEdgeID = %q", at, ed.selEdgeID)
		}
	}
}

func TestAuditBodyPressNearBottomPortKeepsEdge(t *testing.T) {
	ed := newBlankEditor()
	n := addNodeTo(ed, KindRequest, 200, 200)
	m := addNodeTo(ed, KindDelay, 500, 450)
	e := connect(ed, n, m)
	e.FromSide = SideBottom
	box, _ := ed.bodyBoxRect(n)
	pt := f32.Pt(float32(box.Min.X+box.Dx()/2), float32(box.Max.Y-7))
	ed.onPress(press(pt))
	if ed.reconnectEdge != nil || len(ed.Scenario.Edges) != 1 {
		t.Fatalf("a press inside the body text must not grab the arrow on the bottom port, edges = %d", len(ed.Scenario.Edges))
	}
	if ed.bodyPressID != n.ID || ed.selNodeID != n.ID {
		t.Errorf("a press inside the body text must be a body press, bodyPressID=%q selNodeID=%q", ed.bodyPressID, ed.selNodeID)
	}
}

func TestAuditFlushSavesPendingContent(t *testing.T) {
	t.Run("flush", func(t *testing.T) {
		rig := newCanvasRig(t)
		ed := rig.ed
		ed.SaveScenario()
		rig.frame()
		id := ed.Scenario.ID
		addNodeTo(ed, KindRequest, 300, 300)
		ed.FlushView()
		s, err := LoadScenario(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Nodes) != 2 {
			t.Errorf("a flush must write pending content, nodes on disk = %d, want 2", len(s.Nodes))
		}
	})
	t.Run("open another scenario", func(t *testing.T) {
		rig := newCanvasRig(t)
		ed := rig.ed
		ed.SaveScenario()
		rig.frame()
		id := ed.Scenario.ID
		other := NewScenario()
		if err := other.Save(); err != nil {
			t.Fatal(err)
		}
		addNodeTo(ed, KindRequest, 300, 300)
		if !ed.OpenScenario(other.ID) {
			t.Fatal("open must succeed")
		}
		s, err := LoadScenario(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Nodes) != 2 {
			t.Errorf("switching scenarios must save the edits of the old one, nodes on disk = %d, want 2", len(s.Nodes))
		}
	})
	t.Run("new scenario", func(t *testing.T) {
		rig := newCanvasRig(t)
		ed := rig.ed
		ed.SaveScenario()
		rig.frame()
		id := ed.Scenario.ID
		addNodeTo(ed, KindRequest, 300, 300)
		ed.CreateNew()
		s, err := LoadScenario(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Nodes) != 2 {
			t.Errorf("New must save the edits of the old scenario, nodes on disk = %d, want 2", len(s.Nodes))
		}
	})
}

func TestAuditLoadLatestSkipsOrderFile(t *testing.T) {
	dir := setupFlowConfig(t)
	s := NewScenario()
	addNodeTo(&Editor{Scenario: s}, KindRequest, 10, 10)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if err := SetScenarioOrder([]string{s.ID}); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, scenarioOrderFile), later, later); err != nil {
		t.Fatal(err)
	}
	if got := LoadLatest(); got.ID != s.ID {
		t.Errorf("LoadLatest must ignore order.json, got scenario %q with %d nodes, want %q", got.ID, len(got.Nodes), s.ID)
	}
}

func TestAuditListScenariosReusesUnchangedFiles(t *testing.T) {
	dir := setupFlowConfig(t)
	s := NewScenario()
	s.NameEd.SetText("Alpha")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, s.ID+".json")
	if got := ListScenarios(); len(got) != 1 || got[0].Name != "Alpha" {
		t.Fatalf("setup: %+v", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), "Alpha", "Bravo", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := ListScenarios(); len(got) != 1 || got[0].Name != "Alpha" {
		t.Errorf("a file with an unchanged size and mod time must not be read again, got %+v", got)
	}
	later := info.ModTime().Add(3 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if got := ListScenarios(); len(got) != 1 || got[0].Name != "Bravo" {
		t.Errorf("a touched file must be read again, got %+v", got)
	}
}

func TestAuditNodeTextNotCopiedEveryFrame(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 150, 100)
	n.HeadersEd.SetText("X-Big: " + strings.Repeat("a", 4<<20) + " {{missing}}")
	ed.mode = modeHistory
	rig.frame()
	rig.frame()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	const frames = 5
	for i := 0; i < frames; i++ {
		rig.frame()
	}
	runtime.ReadMemStats(&after)
	per := (after.TotalAlloc - before.TotalAlloc) / frames
	t.Logf("bytes allocated per frame with a 4 MB header field: %d", per)
	if per > 2<<20 {
		t.Errorf("an unchanged node must not have its text copied every frame, %d bytes per frame", per)
	}
	if got := ed.missingVars(n); len(got) != 1 || got[0] != "missing" {
		t.Errorf("missingVars = %v, want [missing]", got)
	}
	n.HeadersEd.SetText("X: {{other}}")
	if got := ed.missingVars(n); len(got) != 1 || got[0] != "other" {
		t.Errorf("after an edit missingVars = %v, want [other]", got)
	}
}

func TestAuditStaleWarnRectCleared(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 150, 100)
	n.URLEd.SetText("http://{{missing}}/x")
	rig.frame()
	if n.warnRect.Empty() {
		t.Fatal("setup: the warning icon must be drawn")
	}
	n.X = 50000
	rig.frame()
	if !n.warnRect.Empty() {
		t.Errorf("a node that left the canvas must not keep a warning hit rect, got %v", n.warnRect)
	}
}

func TestAuditAutosaveWithWindowWritesInBackground(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	ed.SaveScenario()
	rig.frame()
	id := ed.Scenario.ID
	addNodeTo(ed, KindDelay, 300, 300)
	ed.nextAutosave = time.Now().Add(-time.Second)
	rig.frame()
	if ed.note != "Auto-saved" {
		t.Errorf("note = %q, want Auto-saved", ed.note)
	}
	saveWG.Wait()
	s, err := LoadScenario(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Nodes) != 2 {
		t.Errorf("the background autosave must write the edit, nodes on disk = %d, want 2", len(s.Nodes))
	}
	addNodeTo(ed, KindDelay, 500, 300)
	ed.nextAutosave = time.Now().Add(-time.Second)
	rig.frame()
	if err := DeleteScenario(id); err != nil {
		saveWG.Wait()
		if err := DeleteScenario(id); err != nil {
			t.Fatal(err)
		}
	}
	saveWG.Wait()
	if _, err := os.Stat(filepath.Join(persist.FlowsDir(), id+".json")); err == nil {
		t.Error("an autosave that was still in flight must not bring a deleted scenario back")
	}
}

func TestCanvasBodyEditorTypingAndKeys(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	rig.frame()

	box, ok := ed.bodyBoxRect(n)
	if !ok {
		t.Fatal("request node must expose a body box")
	}
	inBody := f32.Pt(float32(box.Min.X+box.Dx()/2), float32(box.Min.Y+box.Dy()/2))
	rig.click(inBody)
	canvasEd, _ := n.canvasBodyEditor()
	if !rig.r.Source().Focused(canvasEd) {
		t.Fatal("clicking the body box must focus the canvas body editor")
	}
	if !ed.selected[n.ID] {
		t.Error("clicking the body box selects the node")
	}
	if ed.hoverNodeID != n.ID {
		t.Errorf("the body box is part of the node for hovering, hoverNodeID = %q", ed.hoverNodeID)
	}

	rig.r.Queue(key.EditEvent{Text: "abc"})
	rig.frame()
	rig.frame()
	if got := n.BodyEd.Text(); got != "abc" {
		t.Fatalf("typing must reach the body editor, got %q", got)
	}
	canvasEd.SetCaret(canvasEd.Len(), canvasEd.Len())

	rig.key(key.NameDeleteBackward)
	if ed.Scenario.NodeByID(n.ID) == nil {
		t.Fatal("Backspace inside the body editor must edit text, not delete the selected node")
	}
	if got := n.BodyEd.Text(); got != "ab" {
		t.Errorf("Backspace must edit the body, got %q", got)
	}
	rig.key(key.NameDeleteForward)
	if ed.Scenario.NodeByID(n.ID) == nil {
		t.Fatal("Delete inside the body editor must not delete the node")
	}

	header := f32.Pt(float32(box.Min.X+box.Dx()/2), float32(box.Min.Y)-20)
	rig.click(header)
	if !rig.r.Source().Focused(ed) {
		t.Fatal("clicking the node header must move focus to the canvas")
	}
	rig.key(key.NameDeleteForward)
	if ed.Scenario.NodeByID(n.ID) != nil {
		t.Fatal("Delete on the focused canvas must delete the selected node")
	}
}

func TestCanvasBodyPressDoesNotDragNode(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	start := f32.Pt(float32(box.Min.X+10), float32(box.Min.Y+10))
	rig.r.Queue(
		pointer.Event{Kind: pointer.Move, Position: start, Source: pointer.Mouse},
		pointer.Event{Kind: pointer.Press, Position: start, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
		pointer.Event{Kind: pointer.Move, Position: start.Add(f32.Pt(80, 40)), Source: pointer.Mouse, Buttons: pointer.ButtonPrimary},
		pointer.Event{Kind: pointer.Release, Position: start.Add(f32.Pt(80, 40)), Source: pointer.Mouse},
	)
	rig.frame()
	rig.frame()
	if n.X != 200 || n.Y != 200 {
		t.Errorf("dragging inside the body box selects text, it must not move the node, got (%v,%v)", n.X, n.Y)
	}
	if ed.marquee {
		t.Error("no marquee may start from the body box")
	}
}

func TestCanvasBodyEditorShortcuts(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	rig.timedClick(f32.Pt(float32(box.Min.X+10), float32(box.Min.Y+10)))
	canvasEd := n.CanvasBodyEditor()
	if !rig.r.Source().Focused(canvasEd) {
		t.Fatal("setup: body editor must be focused")
	}
	nodes := len(ed.Scenario.Nodes)

	rig.r.Queue(key.EditEvent{Text: "alpha beta"})
	rig.frame()
	rig.frame()
	rig.chord("Z", key.ModShortcut)
	if got := canvasEd.Text(); got != "" {
		t.Errorf("Ctrl+Z in the body must undo typing, got %q", got)
	}
	if got := n.BodyEd.Text(); got != "" {
		t.Errorf("the undo must reach the node body, got %q", got)
	}
	if len(ed.Scenario.Nodes) != nodes {
		t.Fatal("Ctrl+Z inside the body must not undo the scenario")
	}
	rig.chord("Y", key.ModShortcut)
	if got := canvasEd.Text(); got != "alpha beta" {
		t.Errorf("Ctrl+Y in the body must redo typing, got %q", got)
	}
	rig.chord("Z", key.ModShortcut)
	rig.chord("Z", key.ModShortcut|key.ModShift)
	if got := canvasEd.Text(); got != "alpha beta" {
		t.Errorf("Ctrl+Shift+Z in the body must redo typing, got %q", got)
	}

	canvasEd.SetCaret(canvasEd.Len(), canvasEd.Len())
	rig.chord(key.NameLeftArrow, key.ModShortcut)
	if s, _ := canvasEd.Selection(); s != len("alpha ") {
		t.Errorf("Ctrl+Left must jump a word, caret = %d", s)
	}
	rig.chord(key.NameLeftArrow, key.ModShortcut|key.ModShift)
	if s, e := canvasEd.Selection(); s != 0 || e != len("alpha ") {
		t.Errorf("Ctrl+Shift+Left must extend by a word, selection = %d,%d", s, e)
	}
	rig.chord("A", key.ModShortcut)
	if s, e := canvasEd.Selection(); s == e {
		t.Error("Ctrl+A in the body must select the text, not the nodes")
	}
	if len(ed.selected) != 1 {
		t.Errorf("Ctrl+A in the body must not select every node, selected = %d", len(ed.selected))
	}
	canvasEd.SetCaret(0, 0)
	rig.chord(key.NameTab, 0)
	if got := canvasEd.Text(); got != "\talpha beta" {
		t.Errorf("Tab must insert a tab, got %q", got)
	}
	rig.chord(key.NameDeleteBackward, key.ModShortcut)
	if got := canvasEd.Text(); got != "alpha beta" {
		t.Errorf("Ctrl+Backspace must delete a word, got %q", got)
	}

	rig.timedClick(f32.Pt(float32(box.Min.X+10), float32(box.Min.Y)-30))
	if !rig.r.Source().Focused(ed) {
		t.Fatal("clicking the header must focus the canvas")
	}
	ed.pushHistory()
	addNodeTo(ed, KindDelay, 600, 200)
	rig.chord("Z", key.ModShortcut)
	if len(ed.Scenario.Nodes) != nodes {
		t.Errorf("Ctrl+Z on the focused canvas must undo the scenario, nodes = %d", len(ed.Scenario.Nodes))
	}
	rig.chord("Y", key.ModShortcut)
	if len(ed.Scenario.Nodes) != nodes+1 {
		t.Errorf("Ctrl+Y on the focused canvas must redo the scenario, nodes = %d", len(ed.Scenario.Nodes))
	}
}

func TestCanvasPaletteBarAddsAndDropsNodes(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	rig.frame()
	if ed.paletteBar.Empty() || ed.paletteBar.Max.Y < rig.sz.Y-40 {
		t.Fatalf("palette bar must sit at the bottom of the canvas, got %v", ed.paletteBar)
	}
	if ed.fitBadge.Min.Y > 20 {
		t.Errorf("fit view badge must sit at the top, got %v", ed.fitBadge)
	}
	before := len(ed.Scenario.Nodes)

	r0 := ed.paletteRects[0]
	rig.timedClick(f32.Pt(float32(r0.Min.X+r0.Dx()/2), float32(r0.Min.Y+r0.Dy()/2)))
	if len(ed.Scenario.Nodes) != before+1 {
		t.Fatalf("clicking a palette button must add a node, nodes = %d", len(ed.Scenario.Nodes))
	}
	if got := ed.Scenario.Nodes[before].Kind; got != KindRequest {
		t.Errorf("first palette button must add an HTTP request, got %v", got)
	}

	r1 := ed.paletteRects[1]
	start := f32.Pt(float32(r1.Min.X+r1.Dx()/2), float32(r1.Min.Y+r1.Dy()/2))
	target := f32.Pt(500, 250)
	widgets.GlobalPointerPos = start
	rig.r.Queue(rig.timedEvent(pointer.Move, start, 0), rig.timedEvent(pointer.Press, start, pointer.ButtonPrimary))
	rig.frame()
	widgets.GlobalPointerPos = target
	rig.r.Queue(rig.timedEvent(pointer.Move, target, pointer.ButtonPrimary))
	rig.frame()
	if !ed.palDragActive {
		t.Fatal("dragging a palette button over the canvas must arm the drop")
	}
	rig.r.Queue(rig.timedEvent(pointer.Release, target, 0))
	rig.frame()
	rig.frame()
	if len(ed.Scenario.Nodes) != before+2 {
		t.Fatalf("releasing over the canvas must drop a node, nodes = %d", len(ed.Scenario.Nodes))
	}
	n := ed.Scenario.Nodes[before+1]
	if n.Kind != KindWSRequest {
		t.Errorf("second palette button must drop a WebSocket node, got %v", n.Kind)
	}
	sp, w, h := ed.nodeScreenRect(n)
	if target.X < sp.X || target.X > sp.X+w || target.Y < sp.Y || target.Y > sp.Y+h {
		t.Errorf("dropped node %v..%v must be under the pointer %v", sp, sp.Add(f32.Pt(w, h)), target)
	}
}

func TestCanvasMarqueeSelectsWhileDragging(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindDelay, 300, 300)
	rig.frame()
	rig.frame()
	start := f32.Pt(100, 100)
	rig.r.Queue(rig.timedEvent(pointer.Move, start, 0), rig.timedEvent(pointer.Press, start, pointer.ButtonPrimary))
	rig.frame()
	if !ed.marquee {
		t.Fatal("pressing empty canvas must start a marquee")
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, f32.Pt(200, 200), pointer.ButtonPrimary))
	rig.frame()
	if ed.selected[n.ID] {
		t.Error("a marquee that does not reach the node must not select it")
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, f32.Pt(340, 330), pointer.ButtonPrimary))
	rig.frame()
	if !ed.selected[n.ID] {
		t.Error("the node must be selected as soon as the marquee reaches it, before the button is released")
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, f32.Pt(150, 150), pointer.ButtonPrimary))
	rig.frame()
	if ed.selected[n.ID] {
		t.Error("shrinking the marquee away from the node must deselect it live")
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, f32.Pt(340, 330), pointer.ButtonPrimary), rig.timedEvent(pointer.Release, f32.Pt(340, 330), 0))
	rig.frame()
	if !ed.selected[n.ID] || ed.marquee {
		t.Error("release must keep the live selection and end the marquee")
	}
}

func TestCanvasWarningTooltipOnHover(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	n.URLEd.SetText("http://{{nope}}/x")
	rig.frame()
	rig.frame()
	if n.warnRect.Empty() {
		t.Fatal("a node with missing variables must show the warning icon")
	}
	c := f32.Pt(float32(n.warnRect.Min.X+n.warnRect.Dx()/2), float32(n.warnRect.Min.Y+n.warnRect.Dy()/2))
	rig.r.Queue(rig.timedEvent(pointer.Move, c, 0))
	rig.frame()
	rig.frame()
	if ed.warnTipNode != n.ID {
		t.Errorf("hovering the warning icon must show its tooltip, got %q", ed.warnTipNode)
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, f32.Pt(50, 50), 0))
	rig.frame()
	rig.frame()
	if ed.warnTipNode != "" {
		t.Error("moving away must hide the tooltip")
	}
}

func TestValidateScenario(t *testing.T) {
	t.Run("fully connected scenario has no warnings", func(t *testing.T) {
		ed := newTestEditor()
		req := addNodeTo(ed, KindRequest, 300, 0)
		req.URLEd.SetText("http://x")
		connect(ed, ed.Scenario.Nodes[0], req)
		if warns := ed.validateScenario(); len(warns) != 0 {
			t.Errorf("expected no warnings, got %v", warns)
		}
	})

	t.Run("reports empty URLs", func(t *testing.T) {
		ed := newTestEditor()
		req := addNodeTo(ed, KindRequest, 300, 0)
		req.NameEd.SetText("Nameless")
		req.URLEd.SetText("   ")
		connect(ed, ed.Scenario.Nodes[0], req)
		warns := ed.validateScenario()
		if len(warns) != 1 || warns[0] != "empty URL: Nameless" {
			t.Errorf("warns = %v", warns)
		}
	})

	t.Run("counts unreachable nodes", func(t *testing.T) {
		ed := newTestEditor()
		a := addNodeTo(ed, KindDelay, 300, 0)
		addNodeTo(ed, KindDelay, 600, 0)
		connect(ed, ed.Scenario.Nodes[0], a)
		warns := ed.validateScenario()
		if len(warns) != 1 || warns[0] != "1 unreachable" {
			t.Errorf("warns = %v, want [1 unreachable]", warns)
		}
	})

	t.Run("notes are never unreachable", func(t *testing.T) {
		ed := newTestEditor()
		addNodeTo(ed, KindNote, 900, 900)
		if warns := ed.validateScenario(); len(warns) != 0 {
			t.Errorf("notes must not warn, got %v", warns)
		}
	})

	t.Run("loop members count as reachable", func(t *testing.T) {
		ed := newTestEditor()
		loop := addNodeTo(ed, KindLoop, 300, 0)
		loop.W, loop.H = 400, 400
		inner := addNodeTo(ed, KindDelay, 350, 200)
		_ = inner
		connect(ed, ed.Scenario.Nodes[0], loop)
		if warns := ed.validateScenario(); len(warns) != 0 {
			t.Errorf("nodes inside a reachable loop must be reachable, got %v", warns)
		}
	})

	t.Run("scenario without a start node reports everything unreachable", func(t *testing.T) {
		ed := newTestEditor()
		ed.Scenario = &Scenario{Nodes: []*Node{NewNode(KindDelay, 0, 0), NewNode(KindDelay, 100, 0)}}
		warns := ed.validateScenario()
		if len(warns) != 1 || warns[0] != "2 unreachable" {
			t.Errorf("warns = %v, want [2 unreachable]", warns)
		}
	})
}

func TestScenarioViewPersists(t *testing.T) {
	setupFlowConfig(t)
	ed := newTestEditor()
	ed.zoom = 0.75
	ed.pan = f32.Pt(-120, 40)
	ed.SaveScenario()
	id := ed.Scenario.ID

	s, err := LoadScenario(id)
	if err != nil {
		t.Fatal(err)
	}
	if s.View == nil || s.View.Zoom != 0.75 || s.View.PanX != -120 || s.View.PanY != 40 {
		t.Fatalf("saved view = %+v, want zoom 0.75 pan (-120,40)", s.View)
	}
	if ed.encode() == "" || ed.encode() != ed.lastSaved {
		t.Error("the view must not make the scenario dirty")
	}

	t.Run("opening restores the view instead of fitting", func(t *testing.T) {
		other := newTestEditor()
		other.pendingFit = true
		if !other.OpenScenario(id) {
			t.Fatal("open must succeed")
		}
		if other.zoom != 0.75 || other.pan != f32.Pt(-120, 40) {
			t.Errorf("view = zoom %v pan %v, want the saved one", other.zoom, other.pan)
		}
		if other.pendingFit {
			t.Error("a saved view must suppress the fit")
		}
	})

	t.Run("a pending fit never overwrites the saved view", func(t *testing.T) {
		other := newTestEditor()
		other.Scenario, _ = LoadScenario(id)
		other.pendingFit = true
		other.zoom, other.pan = 1, f32.Point{}
		other.FlushView()
		s, _ := LoadScenario(id)
		if s.View == nil || s.View.Zoom != 0.75 {
			t.Errorf("view = %+v, want the saved 0.75 zoom", s.View)
		}
	})

	t.Run("flush writes only a changed view", func(t *testing.T) {
		ed.zoom = 1.5
		if !ed.viewDirty() {
			t.Fatal("a zoom change must mark the view dirty")
		}
		ed.FlushView()
		s, _ := LoadScenario(id)
		if s.View == nil || s.View.Zoom != 1.5 {
			t.Errorf("view = %+v, want zoom 1.5", s.View)
		}
		if ed.viewDirty() {
			t.Error("flush must clear the dirty view")
		}
	})

	t.Run("switching scenarios flushes the old view", func(t *testing.T) {
		second := NewScenario()
		if err := second.Save(); err != nil {
			t.Fatal(err)
		}
		ed.zoom = 0.5
		if !ed.OpenScenario(second.ID) {
			t.Fatal("open must succeed")
		}
		s, _ := LoadScenario(id)
		if s.View == nil || s.View.Zoom != 0.5 {
			t.Errorf("old scenario view = %+v, want zoom 0.5", s.View)
		}
		if !ed.pendingFit {
			t.Error("a scenario without a view must fit")
		}
	})
}

func TestNodeDTONewFieldsRoundTrip(t *testing.T) {
	n := NewNode(KindWSRequest, 10, 20)
	n.URLEd.SetText("wss://x/y")
	n.HeadersEd.SetText("Origin: http://x")
	n.BodyEd.SetText("ping")
	n.SubprotosEd.SetText("a, b")
	n.WSOpcode = "BIN"
	n.WaitMsEd.SetText("250")
	n.InsecureTLS = true
	n.AuthType = "bearer"
	n.AuthTokenEd.SetText("tok")
	n.CookiesEd.SetText("k=v")

	back := nodeFromDTO(nodeToDTO(n))
	if back.Kind != KindWSRequest {
		t.Fatalf("kind = %v", back.Kind)
	}
	if back.SubprotosEd.Text() != "a, b" || back.WSOpcode != "BIN" || back.WaitMsEd.Text() != "250" {
		t.Errorf("ws fields lost: %q %q %q", back.SubprotosEd.Text(), back.WSOpcode, back.WaitMsEd.Text())
	}
	if !back.InsecureTLS || back.AuthType != "bearer" || back.AuthTokenEd.Text() != "tok" || back.CookiesEd.Text() != "k=v" {
		t.Errorf("auth/cookie fields lost")
	}

	g := NewNode(KindGQLRequest, 0, 0)
	g.BodyEd.SetText("query { x }")
	g.VarsEd.SetText(`{"a":1}`)
	gb := nodeFromDTO(nodeToDTO(g))
	if gb.Kind != KindGQLRequest || gb.VarsEd.Text() != `{"a":1}` {
		t.Errorf("gql fields lost: kind=%v vars=%q", gb.Kind, gb.VarsEd.Text())
	}

	h := NewNode(KindRequest, 0, 0)
	h.BodyType = "form"
	h.BinPathEd.SetText("c:/stub/f.bin")
	hb := nodeFromDTO(nodeToDTO(h))
	if hb.BodyType != "form" || hb.BinPathEd.Text() != "c:/stub/f.bin" {
		t.Errorf("http fields lost: %q %q", hb.BodyType, hb.BinPathEd.Text())
	}
}

func TestBuildPlan(t *testing.T) {
	t.Run("maps node fields and finds the start", func(t *testing.T) {
		s := &Scenario{}
		start := NewNode(KindStart, 0, 0)
		req := NewNode(KindRequest, 100, 0)
		req.URLEd.SetText("  http://x  ")
		req.HeadersEd.SetText("A: 1\nbad line\n : novalue\nB:2")
		req.BodyEd.SetText("payload")
		s.Nodes = append(s.Nodes, start, req)
		s.Edges = append(s.Edges, NewEdge(start.ID, req.ID))

		plan, startID := buildPlan(s, nil, nil, 100, 50)
		if startID != start.ID {
			t.Fatalf("startID = %q, want %q", startID, start.ID)
		}
		en := plan[req.ID]
		if en.url != "http://x" {
			t.Errorf("url must be trimmed, got %q", en.url)
		}
		if en.body != "payload" {
			t.Errorf("body = %q", en.body)
		}
		if len(en.headers) != 2 || en.headers[0] != [2]string{"A", "1"} || en.headers[1] != [2]string{"B", "2"} {
			t.Errorf("headers = %v, want A:1 and B:2 only", en.headers)
		}
		if len(plan[start.ID].outs) != 1 || plan[start.ID].outs[0].to != req.ID {
			t.Errorf("start must have one outgoing edge, got %+v", plan[start.ID].outs)
		}
	})

	t.Run("count and delay parsing", func(t *testing.T) {
		s := &Scenario{}
		loop := NewNode(KindLoop, 0, 0)
		loop.CountEd.SetText("4")
		loop.DelayEd.SetText("250")
		zero := NewNode(KindLoop, 0, 0)
		zero.CountEd.SetText("0")
		zero.DelayEd.SetText("-5")
		negative := NewNode(KindLoop, 0, 0)
		negative.CountEd.SetText("-2")
		s.Nodes = append(s.Nodes, NewNode(KindStart, 0, 0), loop, zero, negative)

		plan, _ := buildPlan(s, nil, nil, 100, 50)
		if plan[loop.ID].count != 4 || plan[loop.ID].delay != 250*time.Millisecond {
			t.Errorf("count/delay = %d/%v, want 4/250ms", plan[loop.ID].count, plan[loop.ID].delay)
		}
		if plan[zero.ID].count != 0 {
			t.Errorf("an explicit 0 must plan no iterations, got %d", plan[zero.ID].count)
		}
		if plan[negative.ID].count != 1 {
			t.Errorf("a negative count must fall back to 1, got %d", plan[negative.ID].count)
		}
		if plan[zero.ID].delay != 0 {
			t.Errorf("negative delay must stay 0, got %v", plan[zero.ID].delay)
		}
	})

	t.Run("per node env overrides the active env", func(t *testing.T) {
		s := &Scenario{}
		start := NewNode(KindStart, 0, 0)
		a := NewNode(KindRequest, 0, 0)
		b := NewNode(KindRequest, 0, 0)
		b.EnvID = "custom"
		c := NewNode(KindRequest, 0, 0)
		c.EnvID = "unknown"
		s.Nodes = append(s.Nodes, start, a, b, c)

		active := map[string]string{"k": "active"}
		lookup := func(id string) map[string]string {
			if id == "custom" {
				return map[string]string{"k": "custom"}
			}
			return nil
		}
		plan, _ := buildPlan(s, active, lookup, 100, 50)
		if plan[a.ID].env["k"] != "active" {
			t.Errorf("node without EnvID must use the active env, got %v", plan[a.ID].env)
		}
		if plan[b.ID].env["k"] != "custom" {
			t.Errorf("node with EnvID must use its own env, got %v", plan[b.ID].env)
		}
		if plan[c.ID].env["k"] != "" || !plan[c.ID].envMissing {
			t.Errorf("unresolvable EnvID must be marked missing instead of using the active env, got %v missing=%v", plan[c.ID].env, plan[c.ID].envMissing)
		}
		if plan[a.ID].envMissing || plan[b.ID].envMissing {
			t.Error("nodes with a resolvable or unset environment must not be marked missing")
		}
	})

	t.Run("drops edges with unknown endpoints", func(t *testing.T) {
		s := &Scenario{}
		start := NewNode(KindStart, 0, 0)
		s.Nodes = append(s.Nodes, start)
		s.Edges = append(s.Edges, NewEdge(start.ID, "ghost"), NewEdge("ghost", start.ID))
		plan, _ := buildPlan(s, nil, nil, 100, 50)
		if len(plan[start.ID].outs) != 0 {
			t.Errorf("edges to unknown nodes must be dropped, got %+v", plan[start.ID].outs)
		}
	})

	t.Run("no start node", func(t *testing.T) {
		s := &Scenario{Nodes: []*Node{NewNode(KindRequest, 0, 0)}}
		if _, startID := buildPlan(s, nil, nil, 100, 50); startID != "" {
			t.Errorf("startID = %q, want empty", startID)
		}
	})

	t.Run("loop entries sorted top-down and exclude internally linked nodes", func(t *testing.T) {
		s := &Scenario{}
		start := NewNode(KindStart, -500, 0)
		loop := NewNode(KindLoop, 0, 0)
		loop.W, loop.H = 400, 400
		lower := NewNode(KindRequest, 10, 300)
		upper := NewNode(KindRequest, 10, 100)
		chained := NewNode(KindRequest, 200, 200)
		outside := NewNode(KindRequest, 5000, 5000)
		s.Nodes = append(s.Nodes, start, loop, lower, upper, chained, outside)
		s.Edges = append(s.Edges, NewEdge(upper.ID, chained.ID))

		plan, _ := buildPlan(s, nil, nil, 100, 50)
		got := plan[loop.ID].entries
		if len(got) != 2 {
			t.Fatalf("expected 2 loop entries, got %d (%v)", len(got), got)
		}
		if got[0] != upper.ID || got[1] != lower.ID {
			t.Errorf("entries must be ordered by Y then X, got %v", got)
		}
	})
}

func TestRunnerSetVarNodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Trace", "trace-1")
		_, _ = w.Write([]byte(`{"token":"t-42"}`))
	}))
	defer srv.Close()

	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	req := NewNode(KindRequest, 200, 0)
	req.URLEd.SetText(srv.URL)

	fromPath := NewNode(KindSetVar, 400, 0)
	fromPath.VarNameEd.SetText("tok")
	fromPath.VarValueEd.SetText("$.token")

	fromHeader := NewNode(KindSetVar, 600, 0)
	fromHeader.VarNameEd.SetText("trace")
	fromHeader.VarValueEd.SetText("$header.X-Trace")

	fromStatus := NewNode(KindSetVar, 800, 0)
	fromStatus.VarNameEd.SetText("code")
	fromStatus.VarValueEd.SetText("$status")

	literal := NewNode(KindSetVar, 1000, 0)
	literal.VarNameEd.SetText("greet")
	literal.VarValueEd.SetText("hi {{tok}}")

	missing := NewNode(KindSetVar, 1200, 0)
	missing.VarValueEd.SetText("x")

	badPath := NewNode(KindSetVar, 1400, 0)
	badPath.VarNameEd.SetText("nope")
	badPath.VarValueEd.SetText("$.absent")

	chain := []*Node{start, req, fromPath, fromHeader, fromStatus, literal, missing, badPath}
	s.Nodes = append(s.Nodes, chain...)
	for i := 0; i < len(chain)-1; i++ {
		s.Edges = append(s.Edges, NewEdge(chain[i].ID, chain[i+1].ID))
	}

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	tests := []struct {
		node *Node
		want string
	}{
		{fromPath, "tok set"},
		{fromHeader, "trace set"},
		{fromStatus, "code set"},
		{literal, "greet set"},
		{missing, "no variable name"},
		{badPath, "path not found: $.absent"},
	}
	for _, tt := range tests {
		if got := r.NodeInfo(tt.node.ID); got != tt.want {
			t.Errorf("node %s info = %q, want %q", tt.node.DisplayName(), got, tt.want)
		}
	}
}

func TestRunnerSkipsNoteNodes(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	note := NewNode(KindNote, 200, 0)
	s.Nodes = append(s.Nodes, start, note)
	s.Edges = append(s.Edges, NewEdge(start.ID, note.ID))

	r := NewRunner()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if r.NodeState(note.ID) != StIdle {
		t.Errorf("note nodes must never execute, state = %d", r.NodeState(note.ID))
	}
}

func TestRunnerDelayNode(t *testing.T) {
	s := &Scenario{}
	start := NewNode(KindStart, 0, 0)
	delay := NewNode(KindDelay, 200, 0)
	delay.DelayEd.SetText("10")
	s.Nodes = append(s.Nodes, start, delay)
	s.Edges = append(s.Edges, NewEdge(start.ID, delay.ID))

	r := NewRunner()
	began := time.Now()
	r.Start(context.Background(), testWindow(), s, nil, nil, 100, 50)
	waitRunner(t, r)

	if time.Since(began) < 10*time.Millisecond {
		t.Error("delay node must actually wait")
	}
	if r.NodeState(delay.ID) != StOK {
		t.Errorf("delay node state = %d, want StOK", r.NodeState(delay.ID))
	}
}

func TestLayoutPropsForEveryNodeKind(t *testing.T) {
	setupFlowConfig(t)
	kinds := []NodeKind{KindStart, KindRequest, KindCondition, KindLoop, KindDelay, KindSetVar, KindNote}
	for _, k := range kinds {
		t.Run(k.Title(), func(t *testing.T) {
			ed := newTestEditor()
			n := addNodeTo(ed, k, 300, 0)
			ed.mode = modeProps
			ed.selectOnly(n.ID)
			layoutOnce(t, ed, &Host{WinSize: image.Pt(1200, 800)}, image.Pt(1200, 800))
		})
	}
}

func TestLayoutEdgePropsForEveryCondition(t *testing.T) {
	setupFlowConfig(t)
	for _, cond := range CondKinds {
		t.Run(cond.Title(), func(t *testing.T) {
			ed := newTestEditor()
			a := addNodeTo(ed, KindRequest, 300, 0)
			b := addNodeTo(ed, KindDelay, 600, 0)
			e := connect(ed, a, b)
			e.Cond = cond
			ed.mode = modeProps
			ed.selEdgeID = e.ID
			layoutOnce(t, ed, &Host{WinSize: image.Pt(1200, 800)}, image.Pt(1200, 800))
		})
	}
}

func mkNode(kind NodeKind, x, y float32, set func(*Node)) *Node {
	n := NewNode(kind, x, y)
	if set != nil {
		set(n)
	}
	return n
}

func TestNodeKindTitle(t *testing.T) {
	tests := []struct {
		name string
		kind NodeKind
		want string
	}{
		{"start", KindStart, "Start"},
		{"request", KindRequest, "HTTP Request"},
		{"condition", KindCondition, "Condition"},
		{"loop", KindLoop, "Loop"},
		{"delay", KindDelay, "Delay"},
		{"setvar", KindSetVar, "Set Variable"},
		{"note", KindNote, "Note"},
		{"unknown", NodeKind(99), "Node"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.kind.Title(); got != tt.want {
				t.Errorf("Title() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCondKindTitle(t *testing.T) {
	tests := []struct {
		name string
		cond CondKind
		want string
	}{
		{"always", CondAlways, "Always"},
		{"status", CondStatus, "HTTP status"},
		{"has response", CondHasResponse, "Has response"},
		{"no response", CondNoResponse, "No response"},
		{"body field", CondBodyField, "Body has field"},
		{"array count", CondArrayCount, "Array count"},
		{"body value", CondBodyValue, "Field value"},
		{"unknown", CondKind(42), "Always"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cond.Title(); got != tt.want {
				t.Errorf("Title() = %q, want %q", got, tt.want)
			}
		})
	}
	if len(CondKinds) != 7 {
		t.Errorf("CondKinds should list all 7 kinds, got %d", len(CondKinds))
	}
}

func TestNewNodeDefaults(t *testing.T) {
	tests := []struct {
		name      string
		kind      NodeKind
		wantName  string
		wantMeth  string
		wantCount string
		wantDelay string
	}{
		{"start", KindStart, "Start", "", "", ""},
		{"request", KindRequest, "HTTP Request", "GET", "", ""},
		{"condition", KindCondition, "Condition", "", "", ""},
		{"loop", KindLoop, "Loop", "", "3", "0"},
		{"delay", KindDelay, "Delay", "", "", "1000"},
		{"setvar", KindSetVar, "Set Variable", "", "", ""},
		{"note", KindNote, "Note", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := NewNode(tt.kind, 10, 20)
			if n.ID == "" {
				t.Error("ID must be generated")
			}
			if n.X != 10 || n.Y != 20 {
				t.Errorf("position = (%v,%v), want (10,20)", n.X, n.Y)
			}
			if got := n.NameEd.Text(); got != tt.wantName {
				t.Errorf("name = %q, want %q", got, tt.wantName)
			}
			if n.Method != tt.wantMeth {
				t.Errorf("method = %q, want %q", n.Method, tt.wantMeth)
			}
			if got := n.CountEd.Text(); got != tt.wantCount {
				t.Errorf("count = %q, want %q", got, tt.wantCount)
			}
			if got := n.DelayEd.Text(); got != tt.wantDelay {
				t.Errorf("delay = %q, want %q", got, tt.wantDelay)
			}
			if !n.NameEd.SingleLine || !n.URLEd.SingleLine {
				t.Error("name and url editors must be single line")
			}
		})
	}
}

func TestNodeDisplayName(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"custom", "My node", "My node"},
		{"trimmed", "  spaced  ", "spaced"},
		{"empty falls back to kind", "", "HTTP Request"},
		{"blank falls back to kind", "   ", "HTTP Request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := NewNode(KindRequest, 0, 0)
			n.NameEd.SetText(tt.text)
			if got := n.DisplayName(); got != tt.want {
				t.Errorf("DisplayName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNodeSummary(t *testing.T) {
	tests := []struct {
		name string
		node *Node
		want string
	}{
		{"start", NewNode(KindStart, 0, 0), "entry point"},
		{
			"request with url",
			mkNode(KindRequest, 0, 0, func(n *Node) { n.URLEd.SetText(" http://x ") }),
			"GET http://x",
		},
		{"request without url", NewNode(KindRequest, 0, 0), "GET no url"},
		{"condition", NewNode(KindCondition, 0, 0), "routes by arrow rules"},
		{"loop by count", NewNode(KindLoop, 0, 0), "repeat 3×"},
		{
			"loop with empty count",
			mkNode(KindLoop, 0, 0, func(n *Node) { n.CountEd.SetText("") }),
			"repeat 1×",
		},
		{
			"loop with delay",
			mkNode(KindLoop, 0, 0, func(n *Node) { n.DelayEd.SetText("250") }),
			"repeat 3× | 250 ms",
		},
		{
			"loop over source",
			mkNode(KindLoop, 0, 0, func(n *Node) { n.LoopSrcEd.SetText("$.items") }),
			"for each $.items",
		},
		{"delay", NewNode(KindDelay, 0, 0), "1000 ms"},
		{
			"delay empty",
			mkNode(KindDelay, 0, 0, func(n *Node) { n.DelayEd.SetText("") }),
			"0 ms",
		},
		{
			"setvar",
			mkNode(KindSetVar, 0, 0, func(n *Node) {
				n.VarNameEd.SetText("tok")
				n.VarValueEd.SetText("abc")
			}),
			"tok = abc",
		},
		{"setvar unnamed", NewNode(KindSetVar, 0, 0), "var = "},
		{
			"note first line only",
			mkNode(KindNote, 0, 0, func(n *Node) { n.BodyEd.SetText("first\nsecond") }),
			"first",
		},
		{"unknown kind", &Node{Kind: NodeKind(77)}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.node.Summary(); got != tt.want {
				t.Errorf("Summary() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNodeHasPorts(t *testing.T) {
	for _, k := range []NodeKind{KindStart, KindRequest, KindCondition, KindLoop, KindDelay, KindSetVar} {
		if !NewNode(k, 0, 0).HasPorts() {
			t.Errorf("kind %v must have ports", k)
		}
	}
	if NewNode(KindNote, 0, 0).HasPorts() {
		t.Error("note must not have ports")
	}
}

func TestNodeSizeWorld(t *testing.T) {
	var defW, defH float32 = 100, 50
	tests := []struct {
		name  string
		node  *Node
		wantW float32
		wantH float32
	}{
		{"plain node default size", &Node{Kind: KindDelay}, defW, defH},
		{"plain node explicit size", &Node{Kind: KindDelay, W: 500, H: 500}, 500, 500},
		{"request node grows a body box", &Node{Kind: KindRequest}, defW, defH + bodyBoxH(defH)},
		{"request node explicit size", &Node{Kind: KindRequest, W: 500, H: 500}, 500, 500},
		{"ws message node grows a body box", &Node{Kind: KindWSSend}, defW, defH + bodyBoxH(defH)},
		{"loop default size", &Node{Kind: KindLoop}, defW * 2.4, defH * 4},
		{"loop explicit size", &Node{Kind: KindLoop, W: 300, H: 400}, 300, 400},
		{"loop negative size falls back", &Node{Kind: KindLoop, W: -1, H: -1}, defW * 2.4, defH * 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h := nodeSizeWorld(tt.node, defW, defH)
			if w != tt.wantW || h != tt.wantH {
				t.Errorf("nodeSizeWorld = (%v,%v), want (%v,%v)", w, h, tt.wantW, tt.wantH)
			}
		})
	}
}

func TestLoopContains(t *testing.T) {
	loop := &Node{ID: "loop", Kind: KindLoop, X: 0, Y: 0, W: 400, H: 300}
	tests := []struct {
		name string
		loop *Node
		node *Node
		want bool
	}{
		{"inside body", loop, &Node{ID: "a", Kind: KindRequest, X: 100, Y: 100}, true},
		{"in header band", loop, &Node{ID: "b", Kind: KindDelay, X: 100, Y: 0}, false},
		{"below body", loop, &Node{ID: "c", Kind: KindRequest, X: 100, Y: 400}, false},
		{"left of loop", loop, &Node{ID: "d", Kind: KindRequest, X: -200, Y: 100}, false},
		{"right of loop", loop, &Node{ID: "e", Kind: KindRequest, X: 400, Y: 100}, false},
		{"self", loop, loop, false},
		{"non loop container", &Node{ID: "n", Kind: KindRequest}, &Node{ID: "a", X: 10, Y: 10}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loopContains(tt.loop, tt.node, 100, 50); got != tt.want {
				t.Errorf("loopContains = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEdgeSummary(t *testing.T) {
	build := func(cond CondKind, val, op, count, val2 string) *Edge {
		e := NewEdge("a", "b")
		e.Cond = cond
		e.ValueEd.SetText(val)
		if op != "" {
			e.Op = op
		}
		e.CountEd.SetText(count)
		e.Val2Ed.SetText(val2)
		return e
	}
	tests := []struct {
		name string
		edge *Edge
		want string
	}{
		{"always", build(CondAlways, "", "", "", ""), "Always"},
		{"status explicit", build(CondStatus, "404", "", "", ""), "HTTP 404"},
		{"status default", build(CondStatus, "", "", "", ""), "HTTP 2xx"},
		{"has response", build(CondHasResponse, "", "", "", ""), "Has response"},
		{"no response", build(CondNoResponse, "", "", "", ""), "No response"},
		{"body field", build(CondBodyField, "data.id", "", "", ""), "Has data.id"},
		{"body field default", build(CondBodyField, "", "", "", ""), "Has field"},
		{"array count", build(CondArrayCount, "items", ">", "3", ""), "len(items) > 3"},
		{"array count defaults", build(CondArrayCount, "", "", "", ""), "len(field) > 0"},
		{"body value", build(CondBodyValue, "st", "==", "", "ok"), "st == ok"},
		{"body value default op", func() *Edge {
			e := build(CondBodyValue, "st", "", "", "ok")
			e.Op = ""
			return e
		}(), "st == ok"},
		{"unknown", build(CondKind(55), "", "", "", ""), "Always"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.edge.Summary(); got != tt.want {
				t.Errorf("Summary() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewEdgeDefaults(t *testing.T) {
	e := NewEdge("from", "to")
	if e.ID == "" || e.From != "from" || e.To != "to" {
		t.Errorf("unexpected edge: %+v", e)
	}
	if e.Cond != CondAlways || e.Op != ">" || e.CountEd.Text() != "0" {
		t.Errorf("unexpected defaults: cond=%v op=%q count=%q", e.Cond, e.Op, e.CountEd.Text())
	}
}

func TestNewScenarioHasStart(t *testing.T) {
	s := NewScenario()
	if s.ID == "" {
		t.Error("scenario needs an ID")
	}
	if len(s.Nodes) != 1 || s.Nodes[0].Kind != KindStart {
		t.Fatalf("new scenario must contain exactly one start node, got %d", len(s.Nodes))
	}
}

func TestScenarioLookups(t *testing.T) {
	s := &Scenario{}
	a := NewNode(KindRequest, 0, 0)
	a.ID = "a"
	b := NewNode(KindRequest, 0, 0)
	b.ID = "b"
	s.Nodes = append(s.Nodes, a, b)
	e := NewEdge("a", "b")
	e.ID = "e1"
	s.Edges = append(s.Edges, e)

	if s.NodeByID("a") != a {
		t.Error("NodeByID(a) must return node a")
	}
	if s.NodeByID("missing") != nil {
		t.Error("NodeByID for unknown id must return nil")
	}
	if s.EdgeByID("e1") != e {
		t.Error("EdgeByID(e1) must return edge e1")
	}
	if s.EdgeByID("nope") != nil {
		t.Error("EdgeByID for unknown id must return nil")
	}
	if !s.HasEdge("a", "b") {
		t.Error("HasEdge(a,b) must be true")
	}
	if s.HasEdge("b", "a") {
		t.Error("HasEdge is directional")
	}
}

func TestScenarioRemoveNode(t *testing.T) {
	newScenario := func() *Scenario {
		s := &Scenario{}
		start := NewNode(KindStart, 0, 0)
		start.ID = "start"
		a := NewNode(KindRequest, 0, 0)
		a.ID = "a"
		b := NewNode(KindRequest, 0, 0)
		b.ID = "b"
		s.Nodes = append(s.Nodes, start, a, b)
		e1 := NewEdge("start", "a")
		e1.ID = "e1"
		e2 := NewEdge("a", "b")
		e2.ID = "e2"
		s.Edges = append(s.Edges, e1, e2)
		return s
	}

	t.Run("removes node and its edges", func(t *testing.T) {
		s := newScenario()
		s.RemoveNode("a")
		if s.NodeByID("a") != nil {
			t.Error("node a must be gone")
		}
		if len(s.Edges) != 0 {
			t.Errorf("edges touching a must be dropped, got %d", len(s.Edges))
		}
	})

	t.Run("start node is protected with its edges", func(t *testing.T) {
		s := newScenario()
		s.RemoveNode("start")
		if s.NodeByID("start") == nil {
			t.Error("start node must not be removable")
		}
		if len(s.Edges) != 2 {
			t.Errorf("protecting start must keep all edges, got %d", len(s.Edges))
		}
	})

	t.Run("unknown id still prunes nothing", func(t *testing.T) {
		s := newScenario()
		s.RemoveNode("zzz")
		if len(s.Nodes) != 3 || len(s.Edges) != 2 {
			t.Errorf("unknown id must be a no-op, got %d nodes %d edges", len(s.Nodes), len(s.Edges))
		}
	})
}

func TestScenarioRemoveEdge(t *testing.T) {
	s := &Scenario{}
	e1 := NewEdge("a", "b")
	e1.ID = "e1"
	e2 := NewEdge("b", "c")
	e2.ID = "e2"
	s.Edges = append(s.Edges, e1, e2)

	s.RemoveEdge("e1")
	if len(s.Edges) != 1 || s.Edges[0].ID != "e2" {
		t.Fatalf("expected only e2 left, got %+v", s.Edges)
	}
	s.RemoveEdge("nope")
	if len(s.Edges) != 1 {
		t.Errorf("removing unknown edge must be a no-op, got %d", len(s.Edges))
	}
}

func TestNodeDTORoundTrip(t *testing.T) {
	n := NewNode(KindRequest, 12, 34)
	n.W, n.H = 7, 8
	n.EnvID = "env1"
	n.Method = "POST"
	n.NameEd.SetText("call")
	n.URLEd.SetText("http://x")
	n.HeadersEd.SetText("A: 1")
	n.BodyEd.SetText("{}")
	n.CountEd.SetText("5")
	n.DelayEd.SetText("9")
	n.VarNameEd.SetText("v")
	n.VarValueEd.SetText("w")
	n.LoopSrcEd.SetText("$.a")

	got := nodeFromDTO(nodeToDTO(n))
	if got.ID != n.ID || got.Kind != n.Kind || got.X != 12 || got.Y != 34 {
		t.Errorf("identity/position lost: %+v", got)
	}
	if got.W != 7 || got.H != 8 || got.EnvID != "env1" || got.Method != "POST" {
		t.Errorf("size/env/method lost: w=%v h=%v env=%q m=%q", got.W, got.H, got.EnvID, got.Method)
	}
	fields := map[string][2]string{
		"name":     {got.NameEd.Text(), "call"},
		"url":      {got.URLEd.Text(), "http://x"},
		"headers":  {got.HeadersEd.Text(), "A: 1"},
		"body":     {got.BodyEd.Text(), "{}"},
		"count":    {got.CountEd.Text(), "5"},
		"delay":    {got.DelayEd.Text(), "9"},
		"varname":  {got.VarNameEd.Text(), "v"},
		"varvalue": {got.VarValueEd.Text(), "w"},
		"loopsrc":  {got.LoopSrcEd.Text(), "$.a"},
	}
	for name, pair := range fields {
		if pair[0] != pair[1] {
			t.Errorf("%s = %q, want %q", name, pair[0], pair[1])
		}
	}
}

func TestNodeFromDTOFallbacks(t *testing.T) {
	n := nodeFromDTO(nodeDTO{Kind: int(KindRequest)})
	if n.ID == "" {
		t.Error("empty dto id must get a fresh generated id")
	}
	if n.Method != "GET" {
		t.Errorf("empty dto method must keep the kind default GET, got %q", n.Method)
	}
}

func TestEdgeDTORoundTrip(t *testing.T) {
	e := NewEdge("a", "b")
	e.Cond = CondArrayCount
	e.Op = "<="
	e.ValueEd.SetText("items")
	e.CountEd.SetText("4")
	e.Val2Ed.SetText("x")

	got := edgeFromDTO(edgeToDTO(e))
	if got.ID != e.ID || got.From != "a" || got.To != "b" || got.Cond != CondArrayCount {
		t.Errorf("core fields lost: %+v", got)
	}
	if got.Op != "<=" || got.ValueEd.Text() != "items" || got.CountEd.Text() != "4" || got.Val2Ed.Text() != "x" {
		t.Errorf("value fields lost: op=%q val=%q cnt=%q val2=%q",
			got.Op, got.ValueEd.Text(), got.CountEd.Text(), got.Val2Ed.Text())
	}
}

func TestEdgeFromDTOFallbacks(t *testing.T) {
	e := edgeFromDTO(edgeDTO{From: "a", To: "b"})
	if e.ID == "" {
		t.Error("empty dto id must get a fresh generated id")
	}
	if e.Op != ">" {
		t.Errorf("empty dto op must keep the default, got %q", e.Op)
	}
	if e.CountEd.Text() != "0" {
		t.Errorf("empty dto count must keep the default 0, got %q", e.CountEd.Text())
	}
}

func TestScenarioFromDTO(t *testing.T) {
	t.Run("drops edges with unknown endpoints", func(t *testing.T) {
		dto := scenarioDTO{
			ID:    "s1",
			Nodes: []nodeDTO{{ID: "a", Kind: int(KindStart)}, {ID: "b", Kind: int(KindRequest)}},
			Edges: []edgeDTO{{ID: "ok", From: "a", To: "b"}, {ID: "bad", From: "a", To: "ghost"}},
		}
		s := scenarioFromDTO(dto)
		if len(s.Edges) != 1 || s.Edges[0].ID != "ok" {
			t.Errorf("dangling edge must be dropped, got %+v", s.Edges)
		}
	})

	t.Run("injects a start node when missing", func(t *testing.T) {
		s := scenarioFromDTO(scenarioDTO{ID: "s2", Nodes: []nodeDTO{{ID: "a", Kind: int(KindRequest)}}})
		if len(s.Nodes) != 2 || s.Nodes[0].Kind != KindStart {
			t.Fatalf("start node must be prepended, got %d nodes", len(s.Nodes))
		}
	})

	t.Run("keeps an existing start node", func(t *testing.T) {
		s := scenarioFromDTO(scenarioDTO{ID: "s3", Nodes: []nodeDTO{{ID: "st", Kind: int(KindStart)}}})
		if len(s.Nodes) != 1 {
			t.Errorf("must not add a second start node, got %d", len(s.Nodes))
		}
	})

	t.Run("generates an ID when empty", func(t *testing.T) {
		s := scenarioFromDTO(scenarioDTO{})
		if s.ID == "" {
			t.Error("empty dto ID must be replaced by a generated one")
		}
	})

	t.Run("carries the name", func(t *testing.T) {
		s := scenarioFromDTO(scenarioDTO{ID: "s4", Name: "My flow"})
		if s.NameEd.Text() != "My flow" {
			t.Errorf("name = %q, want %q", s.NameEd.Text(), "My flow")
		}
	})
}

func TestEncodeDecodeScenario(t *testing.T) {
	s := NewScenario()
	s.NameEd.SetText("  Round trip  ")
	n := NewNode(KindRequest, 50, 60)
	n.URLEd.SetText("http://example.test")
	s.Nodes = append(s.Nodes, n)
	s.Edges = append(s.Edges, NewEdge(s.Nodes[0].ID, n.ID))

	data, err := encodeScenario(s)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := decodeScenario(data)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ID != s.ID {
		t.Errorf("ID = %q, want %q", got.ID, s.ID)
	}
	if got.NameEd.Text() != "Round trip" {
		t.Errorf("name must be trimmed on encode, got %q", got.NameEd.Text())
	}
	if len(got.Nodes) != 2 || len(got.Edges) != 1 {
		t.Errorf("expected 2 nodes / 1 edge, got %d / %d", len(got.Nodes), len(got.Edges))
	}
}

func TestDecodeScenarioInvalidJSON(t *testing.T) {
	if _, err := decodeScenario("{not json"); err == nil {
		t.Error("expected an error for malformed JSON")
	}
}

func TestSaveLoadDeleteScenario(t *testing.T) {
	dir := setupFlowConfig(t)
	s := NewScenario()
	s.NameEd.SetText("Persisted")

	before := ChangeSeq()
	if err := s.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if ChangeSeq() <= before {
		t.Error("Save must bump the change sequence")
	}
	if _, err := os.Stat(filepath.Join(dir, s.ID+".json")); err != nil {
		t.Fatalf("scenario file missing: %v", err)
	}

	loaded, err := LoadScenario(s.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.NameEd.Text() != "Persisted" || loaded.ID != s.ID {
		t.Errorf("loaded scenario mismatch: id=%q name=%q", loaded.ID, loaded.NameEd.Text())
	}

	if err := DeleteScenario(s.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := LoadScenario(s.ID); err == nil {
		t.Error("loading a deleted scenario must fail")
	}
	if err := DeleteScenario(s.ID); err == nil {
		t.Error("deleting a missing scenario must fail")
	}
}

func TestLoadScenarioCorrupt(t *testing.T) {
	dir := setupFlowConfig(t)
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadScenario("bad"); err == nil {
		t.Error("corrupt file must produce an error")
	}
}

func writeFlow(t *testing.T, dir string, dto scenarioDTO, mod time.Time) {
	t.Helper()
	data, err := json.MarshalIndent(dto, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, dto.ID+".json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestListScenarios(t *testing.T) {
	dir := setupFlowConfig(t)
	base := time.Now().Add(-time.Hour)
	writeFlow(t, dir, scenarioDTO{ID: "old", Name: "Old"}, base)
	writeFlow(t, dir, scenarioDTO{ID: "new", Name: "New"}, base.Add(30*time.Minute))
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "noid.json"), []byte(`{"name":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub.json"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := ListScenarios()
	if len(got) != 2 {
		t.Fatalf("expected 2 valid scenarios, got %d (%+v)", len(got), got)
	}
	if got[0].ID != "new" || got[1].ID != "old" {
		t.Errorf("expected newest first, got %q then %q", got[0].ID, got[1].ID)
	}
	if got[0].Name != "New" {
		t.Errorf("name = %q, want %q", got[0].Name, "New")
	}
}

func TestListScenariosMissingDir(t *testing.T) {
	persist.SetConfigOverride(filepath.Join(t.TempDir(), "no-such"))
	t.Cleanup(func() { persist.SetConfigOverride("") })
	dir := persist.FlowsDir()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if got := ListScenarios(); got != nil {
		t.Errorf("missing directory must yield nil, got %+v", got)
	}
}

func TestRenameScenario(t *testing.T) {
	dir := setupFlowConfig(t)
	writeFlow(t, dir, scenarioDTO{ID: "s1", Name: "Before"}, time.Now())

	if err := RenameScenario("s1", "  After  "); err != nil {
		t.Fatalf("rename: %v", err)
	}
	dto, err := readScenarioDTO("s1")
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if dto.Name != "After" {
		t.Errorf("name = %q, want trimmed %q", dto.Name, "After")
	}
	if err := RenameScenario("ghost", "X"); err == nil {
		t.Error("renaming a missing scenario must fail")
	}
}

func TestDuplicateScenario(t *testing.T) {
	dir := setupFlowConfig(t)
	writeFlow(t, dir, scenarioDTO{
		ID:    "src",
		Name:  "Original",
		Nodes: []nodeDTO{{ID: "a", Kind: int(KindStart)}},
	}, time.Now())

	newID, err := DuplicateScenario("src")
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if newID == "src" || newID == "" {
		t.Fatalf("duplicate must get a fresh id, got %q", newID)
	}
	dto, err := readScenarioDTO(newID)
	if err != nil {
		t.Fatalf("read copy: %v", err)
	}
	if dto.Name != "Original Copy" {
		t.Errorf("copy name = %q, want %q", dto.Name, "Original Copy")
	}
	if len(dto.Nodes) != 1 {
		t.Errorf("copy must keep nodes, got %d", len(dto.Nodes))
	}
	if _, err := readScenarioDTO("src"); err != nil {
		t.Errorf("original must survive: %v", err)
	}
}

func TestDuplicateScenarioUnnamed(t *testing.T) {
	dir := setupFlowConfig(t)
	writeFlow(t, dir, scenarioDTO{ID: "src"}, time.Now())
	newID, err := DuplicateScenario("src")
	if err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	dto, _ := readScenarioDTO(newID)
	if dto.Name != "Untitled Copy" {
		t.Errorf("unnamed copy = %q, want %q", dto.Name, "Untitled Copy")
	}
}

func TestDuplicateScenarioMissing(t *testing.T) {
	setupFlowConfig(t)
	if _, err := DuplicateScenario("ghost"); err == nil {
		t.Error("duplicating a missing scenario must fail")
	}
}

func TestImportScenario(t *testing.T) {
	setupFlowConfig(t)
	tests := []struct {
		name    string
		data    string
		wantErr bool
	}{
		{"valid", `{"id":"orig","name":"Imported","nodes":[{"id":"a","kind":0}]}`, false},
		{"malformed", `{`, true},
		{"no nodes", `{"id":"x","name":"Empty"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := ImportScenario([]byte(tt.data))
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if id == "orig" {
				t.Error("import must assign a fresh id")
			}
			dto, err := readScenarioDTO(id)
			if err != nil {
				t.Fatalf("read imported: %v", err)
			}
			if dto.Name != "Imported" || len(dto.Nodes) != 1 {
				t.Errorf("imported content wrong: %+v", dto)
			}
		})
	}
}

func TestImportScenarioEmptyError(t *testing.T) {
	setupFlowConfig(t)
	_, err := ImportScenario([]byte(`{"id":"x"}`))
	if err != errEmptyScenario {
		t.Errorf("err = %v, want errEmptyScenario", err)
	}
}

func TestLoadLatest(t *testing.T) {
	t.Run("empty directory yields a fresh scenario", func(t *testing.T) {
		setupFlowConfig(t)
		s := LoadLatest()
		if s == nil || len(s.Nodes) != 1 || s.Nodes[0].Kind != KindStart {
			t.Fatalf("expected a fresh scenario with a start node, got %+v", s)
		}
	})

	t.Run("picks the newest file", func(t *testing.T) {
		dir := setupFlowConfig(t)
		base := time.Now().Add(-2 * time.Hour)
		writeFlow(t, dir, scenarioDTO{ID: "a", Name: "A", Nodes: []nodeDTO{{ID: "n", Kind: int(KindStart)}}}, base)
		writeFlow(t, dir, scenarioDTO{ID: "b", Name: "B", Nodes: []nodeDTO{{ID: "n", Kind: int(KindStart)}}}, base.Add(time.Hour))
		s := LoadLatest()
		if s.ID != "b" {
			t.Errorf("expected newest scenario b, got %q", s.ID)
		}
	})

	t.Run("corrupt newest file falls back to a fresh scenario", func(t *testing.T) {
		dir := setupFlowConfig(t)
		if err := os.WriteFile(filepath.Join(dir, "x.json"), []byte("{{{"), 0o644); err != nil {
			t.Fatal(err)
		}
		s := LoadLatest()
		if len(s.Nodes) != 1 || s.Nodes[0].Kind != KindStart {
			t.Errorf("expected fresh fallback scenario, got %d nodes", len(s.Nodes))
		}
	})

	t.Run("missing directory yields a fresh scenario", func(t *testing.T) {
		persist.SetConfigOverride(filepath.Join(t.TempDir(), "gone"))
		t.Cleanup(func() { persist.SetConfigOverride("") })
		if err := os.RemoveAll(persist.FlowsDir()); err != nil {
			t.Fatal(err)
		}
		if s := LoadLatest(); s == nil || len(s.Nodes) != 1 {
			t.Error("expected a fresh scenario when the flows directory is absent")
		}
	})
}

func TestWriteScenarioDTOBumpsChangeSeq(t *testing.T) {
	setupFlowConfig(t)
	before := ChangeSeq()
	if err := writeScenarioDTO(scenarioDTO{ID: "seq", Name: "n"}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if ChangeSeq() != before+1 {
		t.Errorf("ChangeSeq = %d, want %d", ChangeSeq(), before+1)
	}
}

func TestScenarioToDTO(t *testing.T) {
	s := NewScenario()
	s.NameEd.SetText(" flow ")
	n := NewNode(KindDelay, 1, 2)
	s.Nodes = append(s.Nodes, n)
	s.Edges = append(s.Edges, NewEdge(s.Nodes[0].ID, n.ID))

	dto := s.toDTO()
	if dto.Name != "flow" {
		t.Errorf("name must be trimmed, got %q", dto.Name)
	}
	if len(dto.Nodes) != 2 || len(dto.Edges) != 1 {
		t.Errorf("expected 2 nodes / 1 edge, got %d / %d", len(dto.Nodes), len(dto.Edges))
	}
	if !strings.EqualFold(dto.Nodes[1].DelayMs, "1000") {
		t.Errorf("delay node default must be carried, got %q", dto.Nodes[1].DelayMs)
	}
}

func TestListScenariosHonorsSavedOrder(t *testing.T) {
	dir := setupFlowConfig(t)
	base := time.Now().Add(-time.Hour)
	writeFlow(t, dir, scenarioDTO{ID: "a", Name: "A"}, base)
	writeFlow(t, dir, scenarioDTO{ID: "b", Name: "B"}, base.Add(10*time.Minute))
	writeFlow(t, dir, scenarioDTO{ID: "c", Name: "C"}, base.Add(20*time.Minute))

	if err := SetScenarioOrder([]string{"b", "c", "a", "c", ""}); err != nil {
		t.Fatalf("set order: %v", err)
	}
	ids := func() []string {
		var out []string
		for _, inf := range ListScenarios() {
			out = append(out, inf.ID)
		}
		return out
	}
	if got, want := ids(), []string{"b", "c", "a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}

	if err := RenameScenario("a", "A renamed"); err != nil {
		t.Fatal(err)
	}
	if got, want := ids(), []string{"b", "c", "a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rename must not move the scenario: %v, want %v", got, want)
	}

	writeFlow(t, dir, scenarioDTO{ID: "fresh", Name: "Fresh"}, time.Now())
	writeFlow(t, dir, scenarioDTO{ID: "older", Name: "Older"}, time.Now().Add(-time.Minute))
	if got, want := ids(), []string{"fresh", "older", "b", "c", "a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("unordered scenarios go first, newest first: %v, want %v", got, want)
	}

	if err := DeleteScenario("c"); err != nil {
		t.Fatal(err)
	}
	if got := readScenarioOrder(); !reflect.DeepEqual(got, []string{"fresh", "older", "b", "a"}) {
		t.Errorf("delete must drop the id from the saved order, got %v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, scenarioOrderFile)); err != nil {
		t.Errorf("order file should exist: %v", err)
	}
	for _, inf := range ListScenarios() {
		if inf.ID == "" || inf.Name == "" && inf.ID != "" {
			t.Errorf("order file must never be listed as a scenario: %+v", inf)
		}
	}
}

func TestSetScenarioOrderBumpsChangeSeq(t *testing.T) {
	setupFlowConfig(t)
	before := ChangeSeq()
	if err := SetScenarioOrder([]string{"x"}); err != nil {
		t.Fatal(err)
	}
	if ChangeSeq() == before {
		t.Error("saving the order must bump ChangeSeq so the sidebar rows refresh")
	}
}

func TestCanvasOverlappingNodesKeepInputSeparate(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	under := addNodeTo(ed, KindRequest, 200, 200)
	over := addNodeTo(ed, KindRequest, 240, 230)
	body := "{"
	for i := 0; i < 12; i++ {
		body += "\n  \"k" + itoa(i) + "\": 1,"
	}
	body += "\n}"
	under.BodyEd.SetText(body)
	over.BodyEd.SetText(body)
	rig.frame()
	rig.frame()
	ub := under.CanvasBodyEditor()
	ob := over.CanvasBodyEditor()
	obox, _ := ed.bodyBoxRect(over)
	pt := f32.Pt(float32(obox.Min.X+10), float32(obox.Min.Y+8))
	rig.r.Queue(rig.timedEvent(pointer.Move, pt, 0), pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 40), Time: rig.clock})
	rig.frame()
	rig.frame()
	t.Logf("scroll over top body: top scrollY=%d under scrollY=%d", ob.GetScrollY(), ub.GetScrollY())
	if ub.GetScrollY() != 0 {
		t.Error("wheel over the top node's body must not scroll the node underneath")
	}
	if ob.GetScrollY() == 0 {
		t.Error("wheel over the top node's body must scroll its own text")
	}
	for i := 0; i < 25; i++ {
		rig.r.Queue(rig.timedEvent(pointer.Move, pt, 0), pointer.Event{Kind: pointer.Scroll, Position: pt, Source: pointer.Mouse, Scroll: f32.Pt(0, 200), Time: rig.clock})
		rig.frame()
	}
	rig.frame()
	if ub.GetScrollY() != 0 {
		t.Errorf("wheel past the end of the top body must not leak into the node underneath, its scrollY = %d", ub.GetScrollY())
	}
	if ob.GetScrollY() != ob.GetScrollBounds().Max.Y {
		t.Errorf("top body must be scrolled to its end, got %d of %d", ob.GetScrollY(), ob.GetScrollBounds().Max.Y)
	}

	ubox, _ := ed.bodyBoxRect(under)
	hdr := f32.Pt(float32(over.X)+60, float32(ubox.Min.Y)+8)
	if !image.Pt(int(hdr.X), int(hdr.Y)).In(ubox) || hdr.Y < over.Y || hdr.Y > over.Y+ed.nodeH {
		t.Fatalf("setup: the point %v must lie in the top header and over the body box %v of the node underneath", hdr, ubox)
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, hdr, 0), pointer.Event{Kind: pointer.Scroll, Position: hdr, Source: pointer.Mouse, Scroll: f32.Pt(0, 40), Time: rig.clock})
	rig.frame()
	rig.frame()
	if ub.GetScrollY() != 0 {
		t.Errorf("wheel over the top node's header must not scroll the body of the node underneath, scrollY = %d", ub.GetScrollY())
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, hdr, 0), rig.timedEvent(pointer.Press, hdr, pointer.ButtonPrimary))
	rig.frame()
	if rig.r.Source().Focused(ub) {
		t.Error("pressing the top node's header must not focus the body editor of the node underneath")
	}
	rig.r.Queue(rig.timedEvent(pointer.Move, hdr.Add(f32.Pt(50, 40)), pointer.ButtonPrimary))
	rig.frame()
	rig.r.Queue(rig.timedEvent(pointer.Move, hdr.Add(f32.Pt(100, 80)), pointer.ButtonPrimary))
	rig.frame()
	rig.r.Queue(rig.timedEvent(pointer.Release, hdr.Add(f32.Pt(100, 80)), 0))
	rig.frame()
	t.Logf("after header drag: over=(%v,%v) under=(%v,%v) dragNode=%q", over.X, over.Y, under.X, under.Y, ed.dragNodeID)
	if over.X != 340 || over.Y != 310 {
		t.Errorf("dragging the top node's header must move it by (100,80), got (%v,%v)", over.X, over.Y)
	}
	if under.X != 200 || under.Y != 200 {
		t.Errorf("the node underneath must stay, got (%v,%v)", under.X, under.Y)
	}
}

func TestCanvasCustomWidgetsMenu(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	if err := SaveBlock(scenarioDTO{Name: "Auth pair", Nodes: []nodeDTO{
		{Kind: int(KindRequest), X: 0, Y: 0, Name: "Login", Method: "POST"},
		{Kind: int(KindSetVar), X: 260, Y: 0, Name: "Store token"},
	}}); err != nil {
		t.Fatal(err)
	}
	rig.frame()
	rig.frame()
	if ed.customRect.Empty() {
		t.Fatal("the custom widgets button must be part of the toolbar")
	}
	center := func(r image.Rectangle) f32.Point {
		return f32.Pt(float32(r.Min.X+r.Dx()/2), float32(r.Min.Y+r.Dy()/2))
	}
	rig.timedClick(center(ed.customRect))
	if !ed.customMenuOpen {
		t.Fatal("clicking the custom button must open the menu")
	}
	rig.frame()
	if len(ed.customRows) != 1 || ed.customPopup.Empty() {
		t.Fatalf("the menu must list the saved block, rows=%d popup=%v", len(ed.customRows), ed.customPopup)
	}
	if ed.customRows[0].Max.Y > ed.customRect.Min.Y {
		t.Errorf("the menu must open above the button, row %v button %v", ed.customRows[0], ed.customRect)
	}
	before := len(ed.Scenario.Nodes)
	rig.timedClick(center(ed.customRows[0]))
	if len(ed.Scenario.Nodes) != before+2 {
		t.Fatalf("clicking a block must insert its nodes, nodes = %d", len(ed.Scenario.Nodes))
	}
	if ed.customMenuOpen {
		t.Error("inserting a block must close the menu")
	}

	rig.timedClick(center(ed.customRect))
	rig.frame()
	if !ed.customMenuOpen || len(ed.customRows) != 1 {
		t.Fatal("the menu must reopen")
	}
	row := center(ed.customRows[0])
	target := f32.Pt(450, 200)
	widgets.GlobalPointerPos = f32.Pt(0, 0)
	rig.r.Queue(rig.timedEvent(pointer.Move, row, 0), rig.timedEvent(pointer.Press, row, pointer.ButtonPrimary))
	rig.frame()
	rig.r.Queue(rig.timedEvent(pointer.Move, target, pointer.ButtonPrimary))
	rig.frame()
	if !ed.blockDragActive {
		t.Fatal("dragging a block row over the canvas must arm the drop")
	}
	rig.frame()
	if len(ed.ghostNodes) != 2 {
		t.Errorf("the block ghost must show its 2 nodes, got %d", len(ed.ghostNodes))
	}
	if ed.blockDragWin != target {
		t.Errorf("block drag must track the pointer from its own events, got %v want %v", ed.blockDragWin, target)
	}
	before = len(ed.Scenario.Nodes)
	rig.r.Queue(rig.timedEvent(pointer.Release, target, 0))
	rig.frame()
	rig.frame()
	if len(ed.Scenario.Nodes) != before+2 {
		t.Fatalf("releasing over the canvas must drop the block, nodes = %d", len(ed.Scenario.Nodes))
	}
	if ed.customMenuOpen {
		t.Error("dragging a block out must close the menu")
	}
	w := ed.toWorld(target)
	minX, maxX := ed.Scenario.Nodes[before].X, ed.Scenario.Nodes[before].X
	for _, n := range ed.Scenario.Nodes[before:] {
		if n.X < minX {
			minX = n.X
		}
		if nw, _ := ed.nodeWH(n); n.X+nw > maxX {
			maxX = n.X + nw
		}
	}
	if minX > w.X || maxX < w.X {
		t.Errorf("dropped block %v..%v must span the pointer x %v", minX, maxX, w.X)
	}
}

func TestWSSendModel(t *testing.T) {
	t.Run("dto roundtrip keeps ws fields and edge sides", func(t *testing.T) {
		s := &Scenario{ID: "s1"}
		wsNode := mkNode(KindWSRequest, 10, 20, func(n *Node) {
			n.KeepOpen = true
		})
		send := mkNode(KindWSSend, 300, 20, func(n *Node) {
			n.BodyEd.SetText("ping")
			n.WSClose = true
		})
		s.Nodes = append(s.Nodes, NewNode(KindStart, 0, 0), wsNode, send)
		e := NewEdge(wsNode.ID, send.ID)
		e.FromSide = SideBottom
		e.ToSide = SideTop
		s.Edges = append(s.Edges, e)

		enc, err := encodeScenario(s)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		got, err := decodeScenario(enc)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		gw := got.NodeByID(wsNode.ID)
		if gw == nil || !gw.KeepOpen {
			t.Error("KeepOpen must survive the roundtrip")
		}
		gs := got.NodeByID(send.ID)
		if gs == nil || gs.Kind != KindWSSend || !gs.WSClose {
			t.Errorf("WS send node lost fields: %+v", gs)
		}
		ge := got.EdgeByID(e.ID)
		if ge == nil || ge.FromSide != SideBottom || ge.ToSide != SideTop {
			t.Errorf("edge sides lost: %+v", ge)
		}
	})

	t.Run("buildPlan copies keepOpen and wsClose", func(t *testing.T) {
		s := &Scenario{ID: "s2"}
		wsNode := mkNode(KindWSRequest, 0, 0, func(n *Node) { n.KeepOpen = true })
		send := mkNode(KindWSSend, 0, 0, func(n *Node) { n.WSClose = true })
		s.Nodes = append(s.Nodes, wsNode, send)
		plan, _ := buildPlan(s, nil, nil, 100, 50)
		if !plan[wsNode.ID].keepOpen {
			t.Error("keepOpen not copied into the plan")
		}
		if !plan[send.ID].wsClose {
			t.Error("wsClose not copied into the plan")
		}
	})

	t.Run("validate warns when WS send has no keep-open socket", func(t *testing.T) {
		ed := newBlankEditor()
		addNodeTo(ed, KindStart, 0, 0)
		addNodeTo(ed, KindWSSend, 200, 0)
		warns := ed.validateScenario()
		found := false
		for _, w := range warns {
			if strings.Contains(w, "keep socket open") {
				found = true
			}
			if strings.Contains(w, "empty URL") {
				t.Errorf("WS send must not require a URL, got %q", w)
			}
		}
		if !found {
			t.Errorf("expected keep-open warning, got %v", warns)
		}
	})
}

func TestBlocksSaveInsert(t *testing.T) {
	setupFlowConfig(t)

	ed := newBlankEditor()
	start := addNodeTo(ed, KindStart, 0, 0)
	a := addNodeTo(ed, KindRequest, 100, 100)
	b := addNodeTo(ed, KindDelay, 400, 100)
	connect(ed, a, b)
	ed.selected = map[string]bool{start.ID: true, a.ID: true, b.ID: true}

	if !ed.saveSelectionAsBlock("My combo") {
		t.Fatalf("save failed: %s", ed.note)
	}
	blocks := ListBlocks()
	if len(blocks) != 1 || blocks[0].Name != "My combo" {
		t.Fatalf("ListBlocks = %+v", blocks)
	}
	dto, err := LoadBlock(blocks[0].ID)
	if err != nil {
		t.Fatalf("LoadBlock: %v", err)
	}
	if len(dto.Nodes) != 2 {
		t.Fatalf("block must keep 2 nodes (start excluded), got %d", len(dto.Nodes))
	}
	if len(dto.Edges) != 1 {
		t.Fatalf("block must keep the internal edge, got %d", len(dto.Edges))
	}

	before := len(ed.Scenario.Nodes)
	ed.insertBlockAt(dto, f32.Pt(1000, 1000))
	if got := len(ed.Scenario.Nodes) - before; got != 2 {
		t.Fatalf("insert added %d nodes, want 2", got)
	}
	if len(ed.Scenario.Edges) != 2 {
		t.Fatalf("insert must add the edge, got %d edges total", len(ed.Scenario.Edges))
	}
	if len(ed.selected) != 2 {
		t.Errorf("inserted nodes must be selected, got %d", len(ed.selected))
	}
	for _, nd := range dto.Nodes {
		for id := range ed.selected {
			if id == nd.ID {
				t.Error("inserted nodes must get fresh IDs")
			}
		}
	}

	if err := DeleteBlock(blocks[0].ID); err != nil {
		t.Fatalf("DeleteBlock: %v", err)
	}
	if left := ListBlocks(); len(left) != 0 {
		t.Errorf("blocks after delete = %+v", left)
	}
}

func TestRunHistoryBelongsToItsScenario(t *testing.T) {
	setupFlowConfig(t)
	a := NewScenario()
	a.NameEd.SetText("A")
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}
	b := NewScenario()
	b.NameEd.SetText("B")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	ed := NewEditor()
	if !ed.OpenScenario(a.ID) {
		t.Fatal("open A")
	}
	ed.Runner.mu.Lock()
	ed.Runner.runs = append(ed.Runner.runs, &RunRecord{Label: "Run 1", Seq: 1})
	ed.Runner.runSeq = 1
	ed.Runner.mu.Unlock()
	if !ed.OpenScenario(b.ID) {
		t.Fatal("open B")
	}
	if n := len(ed.Runner.Runs()); n != 0 {
		t.Fatalf("scenario B shows %d run(s) that belong to scenario A", n)
	}
	if !ed.OpenScenario(a.ID) {
		t.Fatal("reopen A")
	}
	if n := len(ed.Runner.Runs()); n != 1 {
		t.Fatalf("scenario A lost its run history after switching away and back: %d runs", n)
	}
}

func listNames(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, inf := range ListScenarios() {
		if !inf.Separator {
			out = append(out, inf.Name)
		}
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestScenarioListOrderIsStableWhenAScenarioIsSaved(t *testing.T) {
	dir := setupFlowConfig(t)
	a := saveNamed(t, "A")
	b := saveNamed(t, "B")
	c := saveNamed(t, "C")
	touch(t, dir, a.ID, -1*time.Hour)
	touch(t, dir, b.ID, -2*time.Hour)
	touch(t, dir, c.ID, -3*time.Hour)
	before := listNames(t)
	touch(t, dir, c.ID, time.Minute)
	listMu.Lock()
	listCache = map[string]scenarioMeta{}
	listMu.Unlock()
	after := listNames(t)
	if !sameStrings(before, after) {
		t.Fatalf("saving a scenario reordered the list: %v -> %v", before, after)
	}
}

func TestDuplicateScenarioGoesRightAfterItsSource(t *testing.T) {
	dir := setupFlowConfig(t)
	a := saveNamed(t, "A")
	b := saveNamed(t, "B")
	c := saveNamed(t, "C")
	touch(t, dir, a.ID, -1*time.Hour)
	touch(t, dir, b.ID, -2*time.Hour)
	touch(t, dir, c.ID, -3*time.Hour)
	if got := listNames(t); !sameStrings(got, []string{"A", "B", "C"}) {
		t.Fatalf("setup order %v", got)
	}
	if _, err := DuplicateScenario(b.ID); err != nil {
		t.Fatal(err)
	}
	if got := listNames(t); !sameStrings(got, []string{"A", "B", "B Copy", "C"}) {
		t.Fatalf("duplicate must appear right after its source, got %v", got)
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

func TestF4BlockDeleteAsksConfirm(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	if err := SaveBlock(scenarioDTO{ID: "blk-a", Name: "Login flow", Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
		t.Fatal(err)
	}
	var title, detail string
	var do func()
	ed.ConfirmDelete = func(tt, dd string, fn func()) { title, detail, do = tt, dd, fn }
	rig.frame()
	ed.customMenuOpen = true
	rig.frame()
	rig.frame()
	if !ed.customMenuOpen || len(ed.customRows) != 1 {
		t.Fatal("setup: the block menu must be open")
	}
	ed.blockRow("blk-a").del.Click()
	rig.frame()
	rig.frame()
	if do == nil {
		t.Fatal("the X of a block row must ask for confirmation through ConfirmDelete")
	}
	if title != `Delete block "Login flow"?` || detail != "This cannot be undone." {
		t.Errorf("confirm text = %q / %q", title, detail)
	}
	if len(ListBlocks()) != 1 {
		t.Fatal("the block must survive until the dialog is confirmed")
	}
	if ed.customMenuOpen {
		t.Error("the block menu must close when the confirmation opens")
	}
	do()
	if len(ListBlocks()) != 0 {
		t.Error("confirming must delete the block")
	}

	ed.ConfirmDelete = nil
	if err := SaveBlock(scenarioDTO{ID: "blk-b", Name: "B", Nodes: []nodeDTO{{Kind: int(KindDelay)}}}); err != nil {
		t.Fatal(err)
	}
	rig.frame()
	ed.blockRow("blk-b").del.Click()
	rig.frame()
	if len(ListBlocks()) != 0 {
		t.Error("without a ConfirmDelete hook the X deletes at once")
	}
}

func TestF4CanvasBinaryPathEnterBlurs(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	n := addNodeTo(ed, KindRequest, 200, 200)
	n.BodyType = "binary"
	rig.frame()
	box, _ := ed.bodyBoxRect(n)
	rig.click(rectCenter(box))
	e := n.CanvasBodyEditor()
	if !e.SingleLine {
		t.Fatal("setup: the binary path field must be single-line")
	}
	if !rig.r.Source().Focused(e) {
		t.Fatal("setup: a click in the body box must focus the field")
	}
	e.SetText("C:/stub/file.bin")
	e.SetCaret(e.Len(), e.Len())
	rig.frame()
	rig.key(key.NameReturn)
	if rig.r.Source().Focused(e) {
		t.Error("Enter in the single-line canvas field must leave the field")
	}
	if got := n.BinPathEd.Text(); got != "C:/stub/file.bin" {
		t.Errorf("Enter must not change the path, got %q", got)
	}
	if !rig.r.Source().Focused(ed) {
		t.Error("after Enter the canvas takes the keyboard back")
	}
}

var allKinds = []NodeKind{KindStart, KindRequest, KindWSRequest, KindWSSend, KindGQLRequest, KindCondition, KindLoop, KindDelay, KindSetVar, KindNote}

func TestF5ChangeSchedulesTheAutosaveFrame(t *testing.T) {
	rig, n := selectedRequestRig(t)
	ed := rig.ed
	ed.SaveScenario()
	rig.settle()
	asked := rig.chipClickFrame(t, "PUT")
	rig.followUp(t, asked)
	rig.r.WakeupTime()
	rig.frame()
	at, ok := rig.r.WakeupTime()
	if !ok {
		t.Fatalf("an unsaved change must leave a frame scheduled for the autosave, none is")
	}
	if limit := time.Now().Add(autosaveEvery + time.Second); at.After(limit) {
		t.Fatalf("the autosave frame is scheduled at %v, later than the autosave period", at)
	}
	ed.nextAutosave = time.Now().Add(-time.Millisecond)
	rig.frame()
	saveWG.Wait()
	s, err := LoadScenario(ed.Scenario.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.NodeByID(n.ID); got == nil || got.Method != "PUT" {
		t.Errorf("the scheduled frame must write the change to disk")
	}
	rig.r.WakeupTime()
	rig.frame()
	if _, ok := rig.r.WakeupTime(); ok {
		t.Errorf("once saved, an idle editor must not keep scheduling frames")
	}
}

func tallRig(t *testing.T) *canvasRig {
	t.Helper()
	rig := newCanvasRig(t)
	rig.sz = image.Pt(900, 1100)
	rig.host.WinSize = rig.sz
	return rig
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

func TestFlowShotStates(t *testing.T) {
	if os.Getenv("RETE_SCREENSHOTS") == "" {
		t.Skip("set RETE_SCREENSHOTS=1 to run")
	}
	setupFlowConfig(t)
	sz := image.Pt(1280, 800)
	ed := NewEditor()
	_ = SaveBlock(scenarioDTO{Name: "Auth combo", Nodes: []nodeDTO{
		{Kind: int(KindRequest), X: 0, Y: 0, Name: "Login", Method: "POST"},
		{Kind: int(KindSetVar), X: 260, Y: 0, Name: "Store token"},
	}})
	buildShotScenario(ed)
	ed.mode = modeProps
	host := &Host{Win: new(app.Window), RootCtx: context.Background(), WinSize: sz}
	renderFlowShot(t, "flow_states", sz, ed, host)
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
		{name: "body binary", setup: reqNode(KindRequest), chip: "binary", group: body, want: []string{"binary"}, shows: []string{binPathHint}, hidden: []string{"{ }"}},
		{name: "body form", setup: reqNode(KindRequest), chip: "form", group: body, want: []string{"form"}, shows: []string{formBodyHint}},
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

func TestEdgeFromDTONormalizesUnsupportedOp(t *testing.T) {
	tests := []struct {
		name string
		cond CondKind
		op   string
		want string
	}{
		{"array count keeps the equality it used to run for a field value operator", CondArrayCount, "contains", "=="},
		{"array count keeps a supported operator", CondArrayCount, "<=", "<="},
		{"field value keeps contains", CondBodyValue, "contains", "contains"},
		{"field value replaces an unknown operator", CondBodyValue, "~=", "=="},
		{"other conditions keep the stored operator", CondAlways, "contains", "contains"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := edgeFromDTO(edgeDTO{From: "a", To: "b", Cond: int(tt.cond), Op: tt.op})
			if e.Op != tt.want {
				t.Errorf("loaded operator = %q, want %q", e.Op, tt.want)
			}
		})
	}
}
