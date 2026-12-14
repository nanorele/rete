package flow

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/pointer"
)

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

func TestFmtDur(t *testing.T) {
	tests := []struct {
		name string
		in   time.Duration
		want string
	}{
		{"zero", 0, ""},
		{"negative", -time.Second, ""},
		{"sub second", 250 * time.Millisecond, "250ms"},
		{"just under a second", 999 * time.Millisecond, "999ms"},
		{"exactly a second", time.Second, "1.0s"},
		{"seconds", 2500 * time.Millisecond, "2.5s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fmtDur(tt.in); got != tt.want {
				t.Errorf("fmtDur(%v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestJoinComma(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want string
	}{
		{"empty", nil, ""},
		{"single", []string{"a"}, "{{a}}"},
		{"several", []string{"a", "b", "c"}, "{{a}}, {{b}}, {{c}}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := joinComma(tt.in); got != tt.want {
				t.Errorf("joinComma(%v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestPaletteItemsCoverAllInsertableKinds(t *testing.T) {
	ed := newTestEditor()
	items := ed.paletteItems()
	if len(items) != len(ed.addBtns) {
		t.Fatalf("palette has %d items but %d buttons", len(items), len(ed.addBtns))
	}
	seen := map[NodeKind]bool{}
	for _, it := range items {
		if seen[it.kind] {
			t.Errorf("duplicate palette kind %v", it.kind)
		}
		seen[it.kind] = true
		if it.title == "" || it.desc == "" {
			t.Errorf("palette item %v needs a title and description", it.kind)
		}
	}
	if seen[KindStart] {
		t.Error("the start node must not be insertable from the palette")
	}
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

func TestF5MethodChipSwitchesWithoutFurtherInput(t *testing.T) {
	rig, n := selectedRequestRig(t)
	s := rig.screen()
	if got := s.selectedChips(methods...); len(got) != 1 || got[0] != "GET" {
		t.Fatalf("setup: highlighted method chips %v, want [GET]", got)
	}
	if !s.canvasHas("GET https://x.test/a") {
		t.Fatalf("setup: the node card must show the method, canvas shows %q", s.canvasText())
	}

	asked := rig.chipClickFrame(t, "POST")
	if n.Method != "POST" {
		t.Fatalf("the click must set the method, got %q", n.Method)
	}
	if got := rig.screen().selectedChips(methods...); len(got) != 1 || got[0] != "POST" {
		t.Errorf("the click frame still highlights %v, want [POST]", got)
	}
	if !asked {
		t.Errorf("a method change must ask for one more frame: what was laid out before the click may depend on it")
	}
	rig.followUp(t, asked)
	s = rig.screen()
	if got := s.selectedChips(methods...); len(got) != 1 || got[0] != "POST" {
		t.Errorf("after the frames the app gets on its own the highlighted chip is %v, want [POST]", got)
	}
	if !s.canvasHas("POST https://x.test/a") {
		t.Errorf("after the frames the app gets on its own the node card shows %q", strings.Join(s.canvasText(), " | "))
	}
}

func TestF5PanelEnvPickRefreshesMissingVariables(t *testing.T) {
	const warn = "Unknown variables: {{host}}"
	rig := tallRig(t)
	rig.host.EnvOptions = manyEnvs(2)
	rig.host.ActiveEnv = func() map[string]string { return map[string]string{} }
	rig.host.EnvVars = func(id string) map[string]string {
		if id == "e1" {
			return map[string]string{"host": "x.test"}
		}
		return map[string]string{}
	}
	n := addNodeTo(rig.ed, KindRequest, 200, 300)
	n.URLEd.SetText("https://{{host}}/a")
	rig.selectNode(n)
	if s := rig.screen(); !s.panelHas(warn) || n.warnRect.Empty() {
		t.Fatalf("setup: the unknown variable must be flagged, panel %q", s.panelText())
	}
	drop, ok := rig.screen().button("Active environment", false)
	if !ok {
		t.Fatal("setup: no environment dropdown")
	}
	rig.appClick(drop)
	rig.settle()
	item, ok := rig.screen().button("Env 1", false)
	if !ok {
		t.Fatalf("setup: no Env 1 row in the dropdown: %q", rig.screen().panelText())
	}
	frames := rig.appClick(item)
	if n.EnvID != "e1" {
		t.Fatalf("the pick must set the environment, got %q", n.EnvID)
	}
	s := rig.screen()
	if s.panelHas(warn) {
		t.Errorf("%d frame(s) after the pick the panel still warns about a variable the new environment defines", frames)
	}
	if !n.warnRect.Empty() {
		t.Errorf("%d frame(s) after the pick the node card still carries the warning mark", frames)
	}
	if !s.canvasHas("env: Env 1") {
		t.Errorf("the card must show the environment chip, got %q", s.canvasText())
	}
}

func TestF5PanelTabsAndBlockMenuSwitchInTheClickFrame(t *testing.T) {
	rig := tallRig(t)
	rig.settle()
	tab, ok := rig.screen().button("History", false)
	if !ok {
		t.Fatal("setup: no History tab")
	}
	rig.clickFrame(tab)
	if s := rig.screen(); !s.panelHas("No runs yet. Press \"Run scenario\".") {
		t.Errorf("the click frame must already show the history, panel %q", s.panelText())
	}
	rig.clickFrame(rectCenter(rig.ed.customRect))
	if !rig.ed.customMenuOpen {
		t.Fatal("the Custom button must open the block menu")
	}
	if s := rig.screen(); !s.canvasHas("No custom widgets yet. Select nodes and save them as a block.") {
		t.Errorf("the click frame must already show the block menu, canvas %q", s.canvasText())
	}
}

func TestEdgeCondSwitchResetsInvalidOp(t *testing.T) {
	rig := tallRig(t)
	a := addNodeTo(rig.ed, KindRequest, 100, 300)
	b := addNodeTo(rig.ed, KindRequest, 500, 300)
	e := connect(rig.ed, a, b)
	e.Cond = CondBodyValue
	e.Op = "contains"
	e.ValueEd.SetText("items")
	rig.selectEdge(e)

	pt, ok := rig.screen().button("Array count", false)
	if !ok {
		t.Fatalf("setup: no Array count row on the panel: %q", rig.screen().panelText())
	}
	rig.appClick(pt)
	if e.Cond != CondArrayCount {
		t.Fatalf("setup: the click must switch the condition, got %v", e.Cond)
	}
	if e.Op != ">" {
		t.Errorf("switching to Array count must replace the unsupported operator, got %q", e.Op)
	}
	if got := rig.screen().selectedChips(ops...); len(got) != 1 || got[0] != ">" {
		t.Errorf("exactly the active operator chip must be highlighted, got %v", got)
	}
	if got := e.Summary(); got != "len(items) > 0" {
		t.Errorf("arrow label = %q, want %q", got, "len(items) > 0")
	}

	e.Op = "<="
	pt, ok = rig.screen().button("Field value", false)
	if !ok {
		t.Fatalf("setup: no Field value row on the panel: %q", rig.screen().panelText())
	}
	rig.appClick(pt)
	if e.Cond != CondBodyValue || e.Op != "<=" {
		t.Errorf("an operator both conditions support must survive the switch, got cond=%v op=%q", e.Cond, e.Op)
	}
}
