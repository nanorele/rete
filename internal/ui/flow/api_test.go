package flow

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"rete/internal/persist"
)

func TestKindAndCondKeysRoundTrip(t *testing.T) {
	names := KindNames()
	if len(names) != int(KindWSSend)+1 {
		t.Fatalf("kinds = %v", names)
	}
	for _, n := range names {
		k, ok := KindByKey(" " + n + " ")
		if !ok || k.Key() != n {
			t.Errorf("kind %q round trip = %v %v", n, k, ok)
		}
	}
	if _, ok := KindByKey("bogus"); ok {
		t.Error("unknown kind must fail")
	}
	if NodeKind(99).Key() != "" {
		t.Error("unknown kind key must be empty")
	}
	for _, n := range CondNames() {
		c, ok := CondByKey(n)
		if !ok || c.Key() != n {
			t.Errorf("cond %q round trip", n)
		}
	}
	if _, ok := CondByKey("bogus"); ok {
		t.Error("unknown cond must fail")
	}
	if CondKind(99).Key() != "always" {
		t.Error("unknown cond falls back to always")
	}
}

func TestNewDataHelpers(t *testing.T) {
	n := NewNodeData(KindRequest, 10, 20)
	if n.ID == "" || n.Kind != int(KindRequest) || n.X != 10 || n.Method == "" {
		t.Errorf("node = %+v", n)
	}
	e := NewEdgeData("a", "b")
	if e.ID == "" || e.From != "a" || e.To != "b" || e.Cond != int(CondAlways) {
		t.Errorf("edge = %+v", e)
	}
	s := NewScenarioData("  Demo ")
	if s.Name != "Demo" || len(s.Nodes) != 1 || s.Nodes[0].Kind != int(KindStart) {
		t.Errorf("scenario = %+v", s)
	}
}

func TestNormalizeScenarioAddsStartAndDropsDanglingEdges(t *testing.T) {
	dto := ScenarioData{ID: "s1", Name: "n", View: &ScenarioView{Zoom: 2}}
	req := NewNodeData(KindRequest, 0, 0)
	dto.Nodes = []NodeData{req}
	dto.Edges = []EdgeData{NewEdgeData(req.ID, "missing")}
	out := NormalizeScenario(dto)
	if len(out.Nodes) != 2 || out.Nodes[0].Kind != int(KindStart) {
		t.Errorf("nodes = %+v", out.Nodes)
	}
	if len(out.Edges) != 0 {
		t.Errorf("edges = %+v", out.Edges)
	}
	if out.View == nil || out.View.Zoom != 2 {
		t.Error("view must be kept")
	}
}

func TestReadWriteScenarioData(t *testing.T) {
	setupFlowConfig(t)
	prev := openEditor
	openEditor = nil
	t.Cleanup(func() { openEditor = prev })

	if _, err := ReadScenarioData(persist.NewSeparatorID()); err == nil {
		t.Error("separator must not be readable")
	}
	if _, err := WriteScenarioData(ScenarioData{ID: persist.NewSeparatorID()}); err == nil {
		t.Error("separator must not be writable")
	}
	dto := NewScenarioData("First")
	dto.View = &ScenarioView{Zoom: 1.5}
	saved, err := WriteScenarioData(dto)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadScenarioData(saved.ID)
	if err != nil || got.Name != "First" {
		t.Fatalf("read = %+v %v", got, err)
	}
	got.View = nil
	got.Name = "Second"
	again, err := WriteScenarioData(got)
	if err != nil || again.View == nil || again.View.Zoom != 1.5 {
		t.Errorf("rewrite must keep the stored view: %+v %v", again.View, err)
	}
	fresh, err := WriteScenarioData(ScenarioData{Name: "anon"})
	if err != nil || fresh.ID == "" || len(fresh.Nodes) != 1 {
		t.Errorf("fresh = %+v %v", fresh, err)
	}
	found := false
	for _, inf := range ListScenarios() {
		if inf.ID == fresh.ID {
			found = true
		}
	}
	if !found {
		t.Error("the new scenario must be listed")
	}
	if OpenScenarioID() != "" {
		t.Error("no editor is open")
	}
}

func TestWriteScenarioDataUpdatesOpenEditor(t *testing.T) {
	setupFlowConfig(t)
	ed := NewEditor()
	t.Cleanup(func() { openEditor = nil })
	id := ed.Scenario.ID
	if OpenScenarioID() != id {
		t.Fatal("editor scenario must be the open one")
	}
	dto, err := ReadScenarioData(id)
	if err != nil {
		t.Fatal(err)
	}
	n := NewNodeData(KindDelay, 300, 200)
	dto.Nodes = append(dto.Nodes, n)
	out, err := WriteScenarioData(dto)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Nodes) != len(dto.Nodes) || ed.Scenario.NodeByID(n.ID) == nil {
		t.Error("the open editor must show the new node")
	}
	if len(ed.undoStack) == 0 {
		t.Error("the replacement must be undoable")
	}
	disk, err := readScenarioDTO(id)
	if err != nil || len(disk.Nodes) != len(dto.Nodes) {
		t.Errorf("disk = %+v %v", disk, err)
	}
	if err := ed.ReplaceScenario(ScenarioData{ID: "other"}); err == nil {
		t.Error("replacing a scenario that is not open must fail")
	}
	if ed.Note() != ed.note {
		t.Error("note accessor")
	}
}

func TestStartRunAndRecordState(t *testing.T) {
	setupFlowConfig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	ed := NewEditor()
	t.Cleanup(func() { openEditor = nil })
	host := &Host{Win: testWindow()}
	if ed.StartRun(host) {
		t.Fatal("a lone start node cannot run")
	}
	dto := ed.Scenario.toDTO()
	req := NewNodeData(KindRequest, 300, 200)
	req.URL = srv.URL
	edge := NewEdgeData(dto.Nodes[0].ID, req.ID)
	dto.Nodes = append(dto.Nodes, req)
	dto.Edges = append(dto.Edges, edge)
	if err := ed.ReplaceScenario(dto); err != nil {
		t.Fatal(err)
	}
	if !ed.StartRun(host) {
		t.Fatalf("run must start: %s", ed.Runner.Status())
	}
	if err := ed.ReplaceScenario(dto); err != ErrScenarioRunning {
		t.Errorf("replace while running = %v", err)
	}
	if ed.StartRun(host) {
		t.Error("a running scenario must not start twice")
	}
	deadline := time.Now().Add(10 * time.Second)
	for ed.Runner.Running() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	rec := ed.Runner.LatestRun()
	done, failed, stopped, _ := ed.Runner.RecordState(rec)
	if !done || failed || stopped {
		t.Errorf("state done=%v failed=%v stopped=%v", done, failed, stopped)
	}
	if d, _, _, _ := ed.Runner.RecordState(nil); d {
		t.Error("nil record")
	}
}
