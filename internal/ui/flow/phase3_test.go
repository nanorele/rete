package flow

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
