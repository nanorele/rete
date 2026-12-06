package netlimit

import (
	"encoding/json"
	"image"
	"os"
	"testing"
	"time"

	netlim "rete/internal/netlimit"
	"rete/internal/persist"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
)

func (rg *rig) later(d time.Duration) {
	rg.now = rg.now.Add(d)
	rg.bodies(2)
}

func TestF3ConfigSavedWithoutStart(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.bodies(2)
	rg.s.inEd.SetText("123")
	rg.s.outUnit.idx = 2
	rg.bodies(2)
	rg.later(2 * time.Second)
	data, err := os.ReadFile(persist.NetlimitConfigPath())
	if err != nil {
		t.Fatalf("an edited limit must be saved without pressing Start: %v", err)
	}
	var c config
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if c.In != "123" || c.OutUnit != 2 {
		t.Errorf("saved config = %+v, want In=123 OutUnit=2", c)
	}
}

func TestF3PickerClosesOnScopeSwitchAndClearsSearch(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "a.exe"}})
	rg.s.searchEd.SetText("zzz")
	rg.bodies(2)
	rg.s.scopeSys.Click()
	rg.bodies(2)
	if rg.s.pickerOpen {
		t.Error("switching to System must close the process picker")
	}
	if got := rg.s.searchEd.Text(); got != "" {
		t.Errorf("closing the picker must clear the search text, got %q", got)
	}
}

func TestF3PickerEnterAndEsc(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "alpha.exe"}, {PID: 2, Name: "beta.exe"}})
	rg.bodies(2)
	rg.s.searchEd.SetText("bet")
	rg.s.searchEd.SetCaret(3, 3)
	rg.r.Source().Execute(key.FocusCmd{Tag: &rg.s.searchEd})
	rg.bodies(2)
	rg.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	rg.bodies(2)
	if rg.s.pickerOpen || !rg.s.hasApp || rg.s.selApp.PID != 2 {
		t.Errorf("Enter in the search field must pick the first match, open=%v hasApp=%v app=%+v search=%q", rg.s.pickerOpen, rg.s.hasApp, rg.s.selApp, rg.s.searchEd.Text())
	}
	rg.s.pickerOpen = true
	rg.bodies(2)
	rg.r.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
	rg.bodies(2)
	if rg.s.pickerOpen {
		t.Error("Esc must close the process picker")
	}
}

func TestF3PickerBoxKeepsItsWidth(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "alpha.exe"}})
	rg.s.searchEd.SetText("no such process")
	rg.bodies(2)
	gtx := rg.gtx()
	gtx.Constraints = layout.Constraints{Max: image.Pt(300, 800)}
	if d := rg.s.procPicker(gtx); d.Size.X != 300 {
		t.Errorf("with no matching rows the picker box must stay 300px wide, got %d", d.Size.X)
	}
}

func TestF3ButtonsShowHandCursor(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.caps.NeedsElevation = false
	rg.s.caps.Available = true
	rg.bodies(2)
	found := false
	for y := float32(10); y < 600 && !found; y += 4 {
		rg.move(180, y)
		rg.bodies(2)
		found = rg.s.startBtn.Hovered()
	}
	if !found {
		t.Fatal("setup: Start limiting not found")
	}
	if got := rg.r.Cursor(); got != pointer.CursorPointer {
		t.Errorf("Start limiting must show the hand cursor, got %v", got)
	}
}

func TestF3PickerRowKeepsItsProcessAcrossRefresh(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "a.exe"}, {PID: 2, Name: "b.exe"}})
	rg.bodies(2)
	rg.s.procRow(netlim.ProcInfo{PID: 2, Name: "b.exe"}).Click()
	rg.s.setProcs([]netlim.ProcInfo{{PID: 3, Name: "c.exe"}, {PID: 1, Name: "a.exe"}, {PID: 2, Name: "b.exe"}})
	rg.bodies(2)
	if !rg.s.hasApp || rg.s.selApp.PID != 2 {
		t.Errorf("a click on b.exe must select b.exe even if the list was refreshed meanwhile, got %+v", rg.s.selApp)
	}
}
