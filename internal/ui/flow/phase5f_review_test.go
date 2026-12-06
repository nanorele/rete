package flow

import (
	"strings"
	"testing"
	"time"

	"github.com/nanorele/gio/f32"
)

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

func TestF5HistoryPanelReadsRunStateUnderTheRunnerLock(t *testing.T) {
	rig := tallRig(t)
	ed := rig.ed
	st := scenarioStart(t, ed)
	prev := st
	for i := 0; i < 3; i++ {
		d := addNodeTo(ed, KindDelay, float32(300+i*200), 300)
		d.DelayEd.SetText("3")
		connect(ed, prev, d)
		prev = d
	}
	ed.mode = modeHistory
	for run := 0; run < 5; run++ {
		ed.ToggleRun(rig.host)
		for ed.Runner.Running() {
			rig.frame()
		}
		rig.frame()
	}
	rig.settle()
	rec := ed.Runner.LatestRun()
	if rec == nil || rec.Seq != 5 {
		t.Fatalf("setup: five runs must be recorded")
	}
	shown := false
	for _, l := range rig.screen().panelText() {
		if strings.HasPrefix(l, rec.Label+" · ") && strings.HasSuffix(l, "ms") {
			shown = true
		}
	}
	if !shown {
		t.Errorf("the finished run must show its duration, panel %q", rig.screen().panelText())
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
