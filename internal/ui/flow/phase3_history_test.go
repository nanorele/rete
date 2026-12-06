package flow

import "testing"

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
