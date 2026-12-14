package netlimit

import (
	"encoding/json"
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"rete/internal/persist"
	netlim "rete/pkg/netlimit"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/widget/material"
)

func TestAuditPickerHoverUsesMeasuredRowHeight(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "a.exe"}, {PID: 2, Name: "b.exe"}})
	rg.bodies(2)
	if rg.s.procRowH <= 0 {
		t.Fatal("the picker must record the real row height for hover hit-testing")
	}
}

func setupTestConfigDir(t *testing.T) string {
	tempDir := t.TempDir()

	configPath := filepath.Join(tempDir, "rete-test")
	persist.SetConfigOverride(configPath)

	t.Cleanup(func() {
		persist.SetConfigOverride("")
	})

	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", tempDir)
	case "darwin":
		t.Setenv("HOME", tempDir)
	default:
		t.Setenv("XDG_CONFIG_HOME", tempDir)
	}

	return tempDir
}

func writeConfig(t *testing.T, data []byte) {
	t.Helper()
	p := persist.NetlimitConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScopeAppWithSelectedAppWatchesPID(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.selApp = netlim.ProcInfo{PID: 4242, Name: "app.exe", Exe: "C:/stub/app.exe"}
	rg.s.hasApp = true
	rg.bodies(2)

	rg.s.scopeApp.Click()
	rg.body()
	if rg.s.scope != netlim.ScopeApp {
		t.Fatalf("scope = %v, want ScopeApp", rg.s.scope)
	}
}

func TestUnitSelMulClamps(t *testing.T) {
	cases := []struct {
		idx  int
		want int64
	}{
		{-1, 1024},
		{0, 1024},
		{1, 1024 * 1024},
		{2, 1024 * 1024 * 1024},
		{3, 1024},
		{99, 1024},
	}
	for _, tc := range cases {
		u := unitSel{idx: tc.idx}
		if got := u.mul(); got != tc.want {
			t.Errorf("idx %d: mul = %d, want %d", tc.idx, got, tc.want)
		}
	}
}

func TestPickerRowSelectsProcess(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{
		{PID: 11, Name: "alpha.exe", Exe: "C:/stub/alpha.exe"},
		{PID: 22, Name: "beta.exe", Exe: "C:/stub/beta.exe"},
	})
	rg.bodies(2)
	if len(rg.s.procRows) < 2 {
		t.Fatalf("procRows len = %d, want >=2", len(rg.s.procRows))
	}

	rg.s.procRow(netlim.ProcInfo{PID: 22, Exe: "C:/stub/beta.exe"}).Click()
	rg.body()
	if !rg.s.hasApp {
		t.Fatal("clicking a process row must set hasApp")
	}
	if rg.s.selApp.PID != 22 {
		t.Errorf("selApp.PID = %d, want 22", rg.s.selApp.PID)
	}
	if rg.s.pickerOpen {
		t.Error("selecting a process must close the picker")
	}
}

func TestPickerRowClickBeyondProcListIsNoop(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{{PID: 11, Name: "alpha.exe"}, {PID: 22, Name: "beta.exe"}})
	rg.bodies(2)
	rg.s.setProcs([]netlim.ProcInfo{{PID: 11, Name: "alpha.exe"}})

	rg.s.procRow(netlim.ProcInfo{PID: 22}).Click()
	rg.body()
	if rg.s.hasApp {
		t.Error("clicking a row whose process is gone must not select an application")
	}
}

func TestPickerFiltersBySearch(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.setProcs([]netlim.ProcInfo{
		{PID: 11, Name: "alpha.exe"},
		{PID: 22, Name: "beta.exe"},
		{PID: 33, Name: "gamma.exe"},
	})
	rg.s.searchEd.SetText("  BET  ")
	rg.bodies(2)

	rg.s.searchEd.SetText("no-such-process")
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("an empty filtered picker produced no dimensions")
	}
}

func TestPickerLoadingState(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	rg.s.mu.Lock()
	rg.s.procsLoading = true
	rg.s.procs = nil
	rg.s.mu.Unlock()
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("the loading picker produced no dimensions")
	}
}

func TestPickerHoverHighlightsRow(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.pickerOpen = true
	procs := make([]netlim.ProcInfo, 0, 12)
	for i := range 12 {
		procs = append(procs, netlim.ProcInfo{PID: int32(100 + i), Name: "proc.exe"})
	}
	rg.s.setProcs(procs)
	rg.s.selApp = procs[0]
	rg.s.hasApp = true
	rg.bodies(2)

	hovered := false
	for y := float32(60); y < 320 && !hovered; y += 4 {
		rg.move(180, y)
		rg.body()
		if rg.s.procListHover.Hovered() {
			hovered = true
		}
	}
	if !hovered {
		t.Error("the process list never reported hover")
	}
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("the hovered picker produced no dimensions")
	}
}

func TestLoadProcsIsSingleFlight(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.mu.Lock()
	rg.s.procsLoading = true
	rg.s.mu.Unlock()

	rg.s.loadProcs()
	rg.s.mu.Lock()
	still := rg.s.procsLoading
	procs := rg.s.procs
	rg.s.mu.Unlock()
	if !still {
		t.Error("a second loadProcs must leave the in-flight flag set")
	}
	if procs != nil {
		t.Error("a re-entrant loadProcs must not have populated the list")
	}
}

func TestErrorNoteIsRendered(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.setErr(errors.New("boom"))
	if d := rg.bodies(2); d.Size.Y <= 0 {
		t.Fatal("the error banner produced no dimensions")
	}
	rg.s.setErr(nil)
	if got := rg.s.getErr(); got != "" {
		t.Errorf("setErr(nil) must clear lastErr, got %q", got)
	}
}

func TestBuildSpecParsing(t *testing.T) {
	cases := []struct {
		name              string
		in, out, total    string
		inU, outU, totalU int
		wantIn            int64
		wantOut           int64
		wantTotal         int64
	}{
		{"blank", "", "", "", 1, 1, 1, 0, 0, 0},
		{"kb", "10", "20", "30", 0, 0, 0, 10 * 1024, 20 * 1024, 30 * 1024},
		{"mb", "1", "2", "3", 1, 1, 1, 1 << 20, 2 << 20, 3 << 20},
		{"gb", "1", "1", "1", 2, 2, 2, 1 << 30, 1 << 30, 1 << 30},
		{"fractional", "1.5", "", "", 1, 1, 1, 1024 * 1024 * 3 / 2, 0, 0},
		{"whitespace", "  4  ", "", "", 0, 1, 1, 4 * 1024, 0, 0},
		{"garbage", "abc", "-5", "0", 1, 1, 1, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Section{}
			s.inUnit.idx, s.outUnit.idx, s.totalUnit.idx = tc.inU, tc.outU, tc.totalU
			s.inEd.SetText(tc.in)
			s.outEd.SetText(tc.out)
			s.totalEd.SetText(tc.total)
			spec := s.buildSpec()
			if spec.InBps != tc.wantIn || spec.OutBps != tc.wantOut || spec.TotalBps != tc.wantTotal {
				t.Errorf("spec = {%d,%d,%d}, want {%d,%d,%d}",
					spec.InBps, spec.OutBps, spec.TotalBps, tc.wantIn, tc.wantOut, tc.wantTotal)
			}
		})
	}
}

func TestBuildSpecAppScopeWithoutSelection(t *testing.T) {
	s := &Section{scope: netlim.ScopeApp}
	s.inEd.SetText("1")
	spec := s.buildSpec()
	if spec.AppName != "" || spec.AppPath != "" || spec.AppPID != 0 {
		t.Errorf("no application selected must leave app fields empty: %+v", spec)
	}
}

func TestZeroGraphWindowDefaultsToOneMinute(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.s.graphWindow = 0
	rg.section()
	if rg.s.graphWindow != time.Minute {
		t.Errorf("graphWindow = %v, want 1m", rg.s.graphWindow)
	}
}

func TestBuildDiagnosticsShape(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.s.caps = netlim.Caps{Available: true, NeedsElevation: true, PerAppSpeed: true}
	lines := rg.s.buildDiagnostics()
	labels := map[string]bool{}
	for _, ln := range lines {
		labels[ln.label] = true
		if ln.ok < -1 || ln.ok > 1 {
			t.Errorf("diagLine %q has out-of-range ok=%d", ln.label, ln.ok)
		}
	}
	for _, want := range []string{"Limiter backend", "Privileges", "Per-app monitoring", "Session peak ↓", "Session peak ↑"} {
		if !labels[want] {
			t.Errorf("missing diagnostic %q", want)
		}
	}

	rg.s.caps = netlim.Caps{}
	lines = rg.s.buildDiagnostics()
	for _, ln := range lines {
		if ln.label == "Privileges" {
			t.Error("Privileges must be omitted when elevation is not needed")
		}
		if ln.label == "Per-app monitoring" && ln.ok != 0 {
			t.Errorf("unsupported per-app monitoring must be neutral, got ok=%d", ln.ok)
		}
	}
}

func TestStatusReportsManagerState(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	if !rg.s.Started() {
		t.Error("Started must be true after Init")
	}
	active, paused := rg.s.Status()
	if active || paused {
		t.Errorf("a freshly initialised section must be idle, got active=%v paused=%v", active, paused)
	}
	if (&Section{}).Started() {
		t.Error("Started must be false before Init")
	}
}

func TestToggleAndCancelLimitInvokeCallback(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))

	done := make(chan struct{}, 2)
	rg.s.ToggleLimit(func() { done <- struct{}{} })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ToggleLimit never invoked the callback")
	}

	rg.s.CancelLimit(func() { done <- struct{}{} })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("CancelLimit never invoked the callback")
	}

	if got := rg.s.getErr(); got != "" {
		t.Errorf("idle toggle/cancel must not set an error, got %q", got)
	}
}

func TestLoadConfigMissingFileKeepsDefaults(t *testing.T) {
	setupTestConfigDir(t)
	s := new(Section)
	s.inUnit.idx, s.outUnit.idx, s.totalUnit.idx = 1, 1, 1
	s.loadConfig()
	if s.inUnit.idx != 1 || s.outUnit.idx != 1 || s.totalUnit.idx != 1 {
		t.Errorf("a missing config must not change units: %d/%d/%d", s.inUnit.idx, s.outUnit.idx, s.totalUnit.idx)
	}
	if s.hasApp {
		t.Error("a missing config must not select an application")
	}
}

func TestLoadConfigMalformedJSONKeepsDefaults(t *testing.T) {
	setupTestConfigDir(t)
	writeConfig(t, []byte("{not json"))
	s := new(Section)
	s.inUnit.idx = 2
	s.loadConfig()
	if s.inUnit.idx != 2 {
		t.Errorf("malformed JSON must not change units, got %d", s.inUnit.idx)
	}
}

func TestLoadConfigUnitMigration(t *testing.T) {
	cases := []struct {
		name                   string
		cfg                    config
		wantIn, wantOut, wantT int
	}{
		{"legacy-unit-mb-flag", config{UnitMB: true}, 1, 1, 1},
		{"legacy-unit-index", config{Unit: 2}, 2, 2, 2},
		{"legacy-unit-index-out-of-range", config{Unit: 99}, 0, 0, 0},
		{"legacy-none", config{}, 0, 0, 0},
		{"per-field", config{InUnit: 1, OutUnit: 2, TotUnit: 0}, 1, 2, 0},
		{"per-field-out-of-range", config{InUnit: 99, OutUnit: -3, TotUnit: 2}, 0, 0, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupTestConfigDir(t)
			data, err := json.Marshal(tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			writeConfig(t, data)
			s := new(Section)
			s.loadConfig()
			if s.inUnit.idx != tc.wantIn || s.outUnit.idx != tc.wantOut || s.totalUnit.idx != tc.wantT {
				t.Errorf("units = %d/%d/%d, want %d/%d/%d",
					s.inUnit.idx, s.outUnit.idx, s.totalUnit.idx, tc.wantIn, tc.wantOut, tc.wantT)
			}
		})
	}
}

func TestSaveConfigRoundTripsEveryUnit(t *testing.T) {
	for idx := range units {
		t.Run(units[idx].label, func(t *testing.T) {
			setupTestConfigDir(t)
			s := new(Section)
			s.inUnit.idx, s.outUnit.idx, s.totalUnit.idx = idx, idx, idx
			s.inEd.SetText("7")
			s.saveConfig()

			s2 := new(Section)
			s2.loadConfig()
			if s2.inUnit.idx != idx || s2.outUnit.idx != idx || s2.totalUnit.idx != idx {
				t.Errorf("units = %d/%d/%d, want all %d",
					s2.inUnit.idx, s2.outUnit.idx, s2.totalUnit.idx, idx)
			}
			if s2.inEd.Text() != "7" {
				t.Errorf("in = %q, want \"7\"", s2.inEd.Text())
			}
		})
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	setupTestConfigDir(t)
	s := new(Section)
	s.Init()
	s.Close()
	s.Close()
	(&Section{}).Close()
}

func TestNetlimitLayoutPaths(t *testing.T) {
	setupTestConfigDir(t)
	s := new(Section)
	s.Init()
	defer s.Close()
	host := &Host{
		Theme:  material.NewTheme(),
		Window: new(app.Window),
	}

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(1024, 768)),
	}

	s.LayoutBody(gtx, host)
	s.LayoutSection(gtx, host)

	s.scope = netlim.ScopeApp
	s.pickerOpen = true
	s.procs = []netlim.ProcInfo{{PID: 1, Name: "test.exe", Exe: "C:/stub/test.exe"}}
	s.LayoutBody(gtx, host)

	s.selApp = s.procs[0]
	s.hasApp = true
	s.listProcs = func() ([]netlim.ProcInfo, error) { return s.procs, nil }
	s.inEd.SetText("5")
	s.outEd.SetText("2")
	s.LayoutBody(gtx, host)
	s.LayoutSection(gtx, host)

	if spec := s.buildSpec(); spec.Scope != netlim.ScopeApp || spec.AppPID != 1 {
		t.Fatalf("unexpected spec: %+v", spec)
	}
}

func TestNetConfigRoundTrip(t *testing.T) {
	setupTestConfigDir(t)
	s := new(Section)

	s.scope = netlim.ScopeApp
	s.inUnit.idx = 0
	s.outUnit.idx = 2
	s.totalUnit.idx = 1
	s.inEd.SetText("10")
	s.outEd.SetText("3")
	s.totalEd.SetText("")
	s.selApp = netlim.ProcInfo{Name: "chrome.exe", Exe: "C:/stub/chrome.exe"}
	s.hasApp = true
	s.saveConfig()

	s2 := new(Section)
	s2.Init()
	defer s2.Close()
	if s2.scope != netlim.ScopeApp {
		t.Errorf("scope not restored: %v", s2.scope)
	}
	if s2.inUnit.idx != 0 || s2.outUnit.idx != 2 || s2.totalUnit.idx != 1 {
		t.Errorf("units not restored: in=%d out=%d total=%d",
			s2.inUnit.idx, s2.outUnit.idx, s2.totalUnit.idx)
	}
	if got := s2.inEd.Text(); got != "10" {
		t.Errorf("in not restored: %q", got)
	}
	if !s2.hasApp || s2.selApp.Name != "chrome.exe" {
		t.Errorf("app not restored: %+v", s2.selApp)
	}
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

func TestP4SectionDoesNotRedrawOnABlindTimer(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.s.mgr.SetOnChange(nil)
	rg.sections(3)
	if rg.s.mgr.State() != netlim.StateIdle {
		t.Fatal("setup: the limiter must be idle")
	}
	if at, ok := rg.r.WakeupTime(); ok {
		t.Errorf("an idle Network Limit section must not schedule a timed redraw on every frame, next wakeup in %v", at.Sub(rg.now))
	}
}

func TestP4SectionRedrawsOncePerTrafficSample(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.s.mgr.SetOnChange(nil)
	if rg.s.sampleArrived() {
		t.Error("a sample that arrives while the section is not shown must not redraw the window")
	}
	rg.section()
	if !rg.s.sampleArrived() {
		t.Fatal("the first sample after the section was drawn must request a redraw")
	}
	if rg.s.sampleArrived() {
		t.Error("without a new frame of the section a second sample must not request another redraw")
	}
	rg.section()
	if !rg.s.sampleArrived() {
		t.Error("each drawn frame of the section arms the next data-driven redraw")
	}
}

func TestP4PickerOpensWithSearchFocusedAndWholeStripClickable(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.scope = netlim.ScopeApp
	rg.s.setProcs([]netlim.ProcInfo{{PID: 1, Name: "alpha.exe"}, {PID: 2, Name: "beta.exe"}})
	rg.bodies(2)
	rg.s.pickBtn.Click()
	rg.bodies(3)
	if !rg.s.pickerOpen {
		t.Fatal("setup: the picker must be open")
	}
	if !rg.r.Source().Focused(&rg.s.searchEd) {
		t.Error("opening the process picker must focus its search field, otherwise Enter and typing go nowhere")
	}

	rg.r.Source().Execute(key.FocusCmd{})
	rg.bodies(2)
	pickBottom := float32(-1)
	for y := float32(20); y < 300; y++ {
		rg.move(180, y)
		rg.bodies(2)
		if rg.s.pickBtn.Hovered() {
			pickBottom = y
		}
	}
	if pickBottom < 0 {
		t.Fatal("setup: the application button was not found")
	}
	ringY := float32(-1)
	for y := pickBottom + 1; y < pickBottom+24 && ringY < 0; y++ {
		rg.move(13, y)
		rg.bodies(2)
		if rg.r.Cursor() == pointer.CursorText {
			ringY = y
		}
	}
	if ringY < 0 {
		t.Fatal("the padding around the search field must show the text cursor")
	}
	rg.r.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(13, ringY), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse})
	rg.r.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(13, ringY), Source: pointer.Mouse})
	rg.bodies(3)
	if !rg.r.Source().Focused(&rg.s.searchEd) {
		t.Error("a click on the padding around the search field must focus it")
	}
}

func TestPauseResumeCancelButtonsAreIdleSafe(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.bodies(2)
	rg.s.stopBtn.Click()
	rg.s.resumeBtn.Click()
	rg.s.cancelBtn.Click()
	rg.bodies(3)
	if got := rg.s.getErr(); got != "" {
		t.Errorf("idle pause/resume/cancel must not set an error, got %q", got)
	}
}

func TestGraphWindowChipsSwitchWindow(t *testing.T) {
	rg := newRig(t, image.Pt(900, 700))
	rg.sections(2)

	cases := []struct {
		click func()
		want  time.Duration
	}{
		{rg.s.win30Btn.Click, 30 * time.Second},
		{rg.s.win5mBtn.Click, 5 * time.Minute},
		{rg.s.win1mBtn.Click, time.Minute},
	}
	for _, tc := range cases {
		tc.click()
		rg.section()
		if rg.s.graphWindow != tc.want {
			t.Errorf("graphWindow = %v, want %v", rg.s.graphWindow, tc.want)
		}
	}
}

func TestBuildSpecReresolvesStalePID(t *testing.T) {
	s := &Section{scope: netlim.ScopeApp, hasApp: true}
	s.selApp = netlim.ProcInfo{PID: 4242, Name: "app.exe", Exe: "C:/stub/app.exe"}
	s.outEd.SetText("1")
	var live []netlim.ProcInfo
	var listErr error
	s.listProcs = func() ([]netlim.ProcInfo, error) { return live, listErr }

	live = []netlim.ProcInfo{
		{PID: 1000, Name: "app.exe", Exe: "C:/stub/app.exe"},
		{PID: 4242, Name: "app.exe", Exe: "C:/stub/app.exe"},
	}
	if spec := s.buildSpec(); spec.AppPID != 4242 {
		t.Fatalf("AppPID = %d, want the still running process 4242 the user picked", spec.AppPID)
	}

	live = []netlim.ProcInfo{
		{PID: 4242, Name: "other.exe", Exe: "C:/stub/other.exe"},
		{PID: 5151, Name: "app.exe", Exe: "C:/stub/app.exe"},
	}
	spec := s.buildSpec()
	if spec.AppPID != 5151 {
		t.Fatalf("AppPID = %d, want 5151: the application was restarted and pid 4242 now belongs to another program", spec.AppPID)
	}
	if s.selApp.PID != 5151 || spec.AppName != "app.exe" || spec.AppPath != "C:/stub/app.exe" {
		t.Fatalf("selection not refreshed: %+v spec=%+v", s.selApp, spec)
	}

	live = nil
	if spec := s.buildSpec(); spec.AppPID != 0 {
		t.Fatalf("AppPID = %d for an application that is not running, want 0", spec.AppPID)
	}

	live = []netlim.ProcInfo{{PID: 6000, Name: "app.exe", Exe: "C:/stub/app.exe"}}
	listErr = errors.New("snapshot failed")
	if spec := s.buildSpec(); spec.AppPID != 0 {
		t.Fatalf("AppPID = %d when the process list is unavailable, want 0", spec.AppPID)
	}
}

func TestRunOpRejectsReentry(t *testing.T) {
	s := &Section{}
	release := make(chan struct{})
	done := make(chan struct{}, 1)
	boom := errors.New("boom")

	if !s.runOp(func() { done <- struct{}{} }, func() error { <-release; return boom }) {
		t.Fatal("the first operation was rejected")
	}
	second := false
	if s.runOp(nil, func() error { second = true; return nil }) {
		t.Fatal("a second operation started while the first one was still running")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the operation never finished")
	}
	if second {
		t.Fatal("the rejected operation ran anyway")
	}
	if s.busy.Load() {
		t.Fatal("the section stayed busy after the operation finished")
	}
	if got := s.getErr(); got != "boom" {
		t.Fatalf("lastErr = %q, want the operation error", got)
	}
	finished := make(chan struct{})
	if !s.runOp(func() { close(finished) }, func() error { return nil }) {
		t.Fatal("a new operation was rejected after the previous one finished")
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the follow-up operation never finished")
	}
	if got := s.getErr(); got != "" {
		t.Fatalf("lastErr = %q after a successful operation, want it cleared", got)
	}
}

func TestToggleAndCancelLimitSkipWhileBusy(t *testing.T) {
	rg := newRig(t, image.Pt(360, 800))
	rg.s.busy.Store(true)
	called := make(chan struct{}, 2)
	rg.s.ToggleLimit(func() { called <- struct{}{} })
	rg.s.CancelLimit(func() { called <- struct{}{} })
	select {
	case <-called:
		t.Fatal("a title-bar action ran while another limiter operation was in flight")
	case <-time.After(100 * time.Millisecond):
	}
	rg.s.busy.Store(false)
}
