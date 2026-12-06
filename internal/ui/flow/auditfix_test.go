package flow

import (
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rete/internal/persist"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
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

func TestAuditHistoryPanelIsVirtualized(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	const n = 3000
	rec := &RunRecord{Label: "Run 1", Seq: 1, Clock: "10:00:00", Done: true}
	for i := 0; i < n; i++ {
		rec.entries = append(rec.entries, &RunEntry{Node: "node", Detail: "GET http://x", Code: 200, Status: "200 OK", OK: true})
	}
	ed.Runner.runs = []*RunRecord{rec}
	ed.mode = modeHistory
	rig.frame()
	rig.frame()
	allocs := testing.AllocsPerRun(3, rig.frame)
	t.Logf("allocations per frame with %d history entries: %.0f", n, allocs)
	if allocs > n {
		t.Errorf("a frame must lay out only the visible history rows, got %.0f allocations for %d entries", allocs, n)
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

func TestAuditPanelWidthSurvivesNarrowWindow(t *testing.T) {
	rig := newCanvasRig(t)
	ed := rig.ed
	rig.frame()
	wide := ed.canvasDrawn
	rig.sz = image.Pt(400, 600)
	rig.host.WinSize = rig.sz
	rig.frame()
	rig.sz = image.Pt(900, 600)
	rig.host.WinSize = rig.sz
	rig.frame()
	if ed.canvasDrawn != wide {
		t.Errorf("the panel must return to its width once the window grows back, canvas %d, want %d", ed.canvasDrawn, wide)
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
