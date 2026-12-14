package environments

import (
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"

	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

func setupEnvConfig(t *testing.T) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "rete-test")
	persist.SetConfigOverride(dir)
	t.Cleanup(func() { persist.SetConfigOverride("") })
}

func makeGtx() layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         time.Now(),
	}
}

func TestCommit_NilSafe(t *testing.T) {

	var nilUI *EnvironmentUI
	nilUI.Commit(nil)

	ui := &EnvironmentUI{}
	ui.Commit(nil)
}

func TestCommit_WritesNameAndVars(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envA", Name: "Old"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	ui.NameEditor.SetText("New Name")
	ui.Rows = append(ui.Rows,
		&EnvVarRow{},
		&EnvVarRow{},
	)
	ui.Rows[0].KeyEditor.SetText(" key1 ")
	ui.Rows[0].ValEditor.SetText("v1")
	ui.Rows[1].KeyEditor.SetText("key2")
	ui.Rows[1].ValEditor.SetText("v2")

	called := false
	ui.Commit(func() { called = true })

	if env.Name != "New Name" {
		t.Errorf("expected Name=New Name, got %q", env.Name)
	}
	if len(env.Vars) != 2 {
		t.Fatalf("expected 2 vars, got %d", len(env.Vars))
	}
	if env.Vars[0].Key != "key1" {
		t.Errorf("expected key trimmed to %q, got %q", "key1", env.Vars[0].Key)
	}
	if !called {
		t.Errorf("expected onDirty callback invoked")
	}
}

func TestCommit_SkipsEmptyKeys(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envB", Name: "X"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	ui.Rows = append(ui.Rows, &EnvVarRow{}, &EnvVarRow{}, &EnvVarRow{})
	ui.Rows[0].KeyEditor.SetText("   ")
	ui.Rows[0].ValEditor.SetText("v1")
	ui.Rows[1].KeyEditor.SetText("real")
	ui.Rows[1].ValEditor.SetText("v2")
	ui.Rows[2].KeyEditor.SetText("")
	ui.Rows[2].ValEditor.SetText("v3")

	ui.Commit(nil)

	if len(env.Vars) != 1 {
		t.Fatalf("expected 1 var after skipping empties, got %d", len(env.Vars))
	}
	if env.Vars[0].Key != "real" {
		t.Errorf("expected the 'real' key kept, got %q", env.Vars[0].Key)
	}
}

func TestCommit_VarsResetEachCall(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{
		ID:   "envD",
		Name: "X",
		Vars: []model.EnvVar{
			{Key: "stale", Value: "old"},
		},
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	ui.Rows[0].KeyEditor.SetText("")
	ui.Commit(nil)
	if len(env.Vars) != 0 {
		t.Errorf("expected vars cleared when no non-empty rows, got %d", len(env.Vars))
	}
}

func TestLayoutEditor_NilSafe(t *testing.T) {
	var nilUI *EnvironmentUI
	dims := nilUI.LayoutEditor(makeGtx(), &EditorHost{Theme: material.NewTheme()})
	if dims.Size.X != 0 || dims.Size.Y != 0 {
		t.Errorf("expected zero dims for nil receiver, got %+v", dims)
	}
}

func TestLayoutEditor_SmokeRender(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{
		ID:   "envE",
		Name: "Smoke",
		Vars: []model.EnvVar{
			{Key: "a", Value: "1"},
			{Key: "b", Value: "2"},
		},
		HighlightColor: "#abcdef",
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	host := &EditorHost{Theme: material.NewTheme()}
	dims := ui.LayoutEditor(makeGtx(), host)
	if dims.Size.X == 0 && dims.Size.Y == 0 {
		t.Errorf("expected non-zero layout dims for smoke render")
	}
}

func TestLayoutEditor_AddButton(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envF", Name: "X"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	host := &EditorHost{Theme: material.NewTheme()}
	ui.LayoutEditor(makeGtx(), host)

	startRows := len(ui.Rows)
	ui.AddBtn.Click()
	ui.LayoutEditor(makeGtx(), host)
	if len(ui.Rows) != startRows+1 {
		t.Errorf("expected rows to grow by 1 after AddBtn click, got %d→%d", startRows, len(ui.Rows))
	}
}

func TestLayoutEditor_DeleteRow(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{
		ID:   "envG",
		Name: "X",
		Vars: []model.EnvVar{
			{Key: "k1", Value: "v1"},
			{Key: "k2", Value: "v2"},
			{Key: "k3", Value: "v3"},
		},
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	host := &EditorHost{Theme: material.NewTheme()}
	ui.LayoutEditor(makeGtx(), host)

	if len(ui.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(ui.Rows))
	}

	ui.Rows[1].DelBtn.Click()
	ui.LayoutEditor(makeGtx(), host)
	if len(ui.Rows) != 2 {
		t.Errorf("expected 2 rows after delete, got %d", len(ui.Rows))
	}
	if ui.Rows[0].KeyEditor.Text() != "k1" || ui.Rows[1].KeyEditor.Text() != "k3" {
		t.Errorf("unexpected row order after delete: %q, %q",
			ui.Rows[0].KeyEditor.Text(), ui.Rows[1].KeyEditor.Text())
	}
}

func TestLayoutEditor_DeleteLastRow(t *testing.T) {

	setupEnvConfig(t)
	env := &model.ParsedEnvironment{
		ID:   "envH",
		Name: "X",
		Vars: []model.EnvVar{
			{Key: "only", Value: "v"},
		},
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	host := &EditorHost{Theme: material.NewTheme()}
	ui.LayoutEditor(makeGtx(), host)
	ui.Rows[0].DelBtn.Click()
	ui.LayoutEditor(makeGtx(), host)
	if len(ui.Rows) != 0 {
		t.Errorf("expected 0 rows after deleting last, got %d", len(ui.Rows))
	}
}

func TestLayoutEditor_ColorResetClears(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envI", Name: "X", HighlightColor: "#112233"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	if ui.ColorEditor.Text() != "#112233" {
		t.Fatalf("setup: expected color editor to mirror data, got %q", ui.ColorEditor.Text())
	}

	host := &EditorHost{Theme: material.NewTheme()}
	ui.ColorReset.Click()
	ui.LayoutEditor(makeGtx(), host)

	if ui.ColorEditor.Text() != "" {
		t.Errorf("expected ColorEditor cleared, got %q", ui.ColorEditor.Text())
	}
	if env.HighlightColor != "#112233" {
		t.Errorf("reset is a draft change, Data.HighlightColor must stay %q until commit, got %q", "#112233", env.HighlightColor)
	}
	if ui.PreviewColor() != HighlightColor(&model.ParsedEnvironment{}) {
		t.Errorf("swatch preview must already show the default colour, got %v", ui.PreviewColor())
	}
	if err := ui.Commit(nil); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if env.HighlightColor != "" {
		t.Errorf("expected Data.HighlightColor cleared by commit, got %q", env.HighlightColor)
	}
}

func TestLayoutEditor_SaveButtonCommits(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envJ", Name: "OldName"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()
	ui.NameEditor.SetText("Saved")

	dirtyHits := 0
	host := &EditorHost{Theme: material.NewTheme(), OnDirty: func() { dirtyHits++ }}

	ui.SaveBtn.Click()
	ui.LayoutEditor(makeGtx(), host)

	if env.Name != "Saved" {
		t.Errorf("expected Name=Saved, got %q", env.Name)
	}
	if dirtyHits != 1 {
		t.Errorf("expected OnDirty called once, got %d", dirtyHits)
	}
}

func TestLayoutEditor_BackButtonCommitsAndCloses(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envK", Name: "OldName"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()
	ui.NameEditor.SetText("BackSaved")

	closed := false
	dirtyHits := 0
	host := &EditorHost{
		Theme:   material.NewTheme(),
		OnClose: func() { closed = true },
		OnDirty: func() { dirtyHits++ },
	}

	ui.BackBtn.Click()
	dims := ui.LayoutEditor(makeGtx(), host)

	if env.Name != "BackSaved" {
		t.Errorf("expected commit on back, got Name=%q", env.Name)
	}
	if !closed {
		t.Errorf("expected OnClose invoked")
	}
	if dirtyHits != 1 {
		t.Errorf("expected OnDirty called once, got %d", dirtyHits)
	}
	if dims.Size.X != 0 || dims.Size.Y != 0 {
		t.Errorf("expected zero dims when back closes early, got %+v", dims)
	}
}

func TestCommit_AddedVariablePersistsWithValue(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envNew", Name: "New"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	host := &EditorHost{Theme: material.NewTheme()}
	ui.AddBtn.Click()
	ui.LayoutEditor(makeGtx(), host)
	if len(ui.Rows) != 1 {
		t.Fatalf("expected 1 row after add, got %d", len(ui.Rows))
	}
	ui.Rows[0].KeyEditor.SetText("api")
	ui.Rows[0].ValEditor.SetText("http://example.com")

	ui.Commit(nil)

	if len(env.Vars) != 1 || env.Vars[0].Key != "api" || env.Vars[0].Value != "http://example.com" {
		t.Fatalf("unexpected committed vars: %+v", env.Vars)
	}

	loaded := LoadAll()
	var got *model.ParsedEnvironment
	for _, e := range loaded {
		if e.ID == "envNew" {
			got = e
		}
	}
	if got == nil {
		t.Fatalf("environment not persisted to disk")
	}
	if len(got.Vars) != 1 || got.Vars[0].Key != "api" || got.Vars[0].Value != "http://example.com" {
		t.Fatalf("reloaded var wrong (a value-bearing var must survive round-trip): %+v", got.Vars)
	}
}

func TestLayoutEditor_BackReturnsEarlyBeforeOtherEvents(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envBack", Name: "X"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	closed := 0
	host := &EditorHost{Theme: material.NewTheme(), OnClose: func() { closed++ }}

	ui.BackBtn.Click()
	ui.AddBtn.Click()
	dims := ui.LayoutEditor(makeGtx(), host)

	if closed != 1 {
		t.Errorf("expected OnClose invoked exactly once, got %d", closed)
	}
	if len(ui.Rows) != 0 {
		t.Errorf("back must return before the AddBtn handler runs, so no row is added; got %d rows", len(ui.Rows))
	}
	if dims.Size.X != 0 || dims.Size.Y != 0 {
		t.Errorf("expected zero dims when back closes early, got %+v", dims)
	}
}

func TestLayoutEditor_BackProcessedOncePerFrame(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envBack2", Name: "X"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	closed := 0
	host := &EditorHost{Theme: material.NewTheme(), OnClose: func() { closed++ }}

	ui.BackBtn.Click()
	ui.BackBtn.Click()
	ui.LayoutEditor(makeGtx(), host)

	if closed != 1 {
		t.Errorf("multiple queued back clicks must collapse to a single close per frame, got %d", closed)
	}
}

type wordJumpRig struct {
	r    input.Router
	th   *material.Theme
	ui   *EnvironmentUI
	host *EditorHost
	now  time.Time
}

func newWordJumpRig(t *testing.T) *wordJumpRig {
	t.Helper()
	setupEnvConfig(t)
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	env := &model.ParsedEnvironment{
		ID:   "envWJ",
		Name: "WordJump",
		Vars: []model.EnvVar{{Key: "token", Value: "alpha beta gamma"}},
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()
	return &wordJumpRig{
		r:    input.Router{},
		th:   th,
		ui:   ui,
		host: &EditorHost{Theme: th},
		now:  time.Unix(1700000000, 0),
	}
}

func (rg *wordJumpRig) frame(execute func(gtx layout.Context)) {
	rg.now = rg.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
		Now:         rg.now,
		Source:      rg.r.Source(),
	}
	if execute != nil {
		execute(gtx)
	}
	rg.ui.LayoutEditor(gtx, rg.host)
	rg.r.Frame(gtx.Ops)
}

func (rg *wordJumpRig) keyPress(name key.Name, mods key.Modifiers) {
	rg.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rg.frame(nil)
}

func TestLayoutEditor_CtrlArrowMovesByWord(t *testing.T) {
	rg := newWordJumpRig(t)
	rg.frame(nil)
	ed := &rg.ui.Rows[0].ValEditor
	rg.frame(func(gtx layout.Context) {
		gtx.Execute(key.FocusCmd{Tag: ed})
	})
	ed.SetCaret(16, 16)
	rg.frame(nil)

	rg.keyPress(key.NameLeftArrow, key.ModShortcut)
	if s, e := ed.Selection(); s != 11 || e != 11 {
		t.Errorf("Ctrl+Left: caret = (%d,%d), want (11,11)", s, e)
	}

	rg.keyPress(key.NameRightArrow, key.ModShortcut)
	if s, e := ed.Selection(); s != 16 || e != 16 {
		t.Errorf("Ctrl+Right: caret = (%d,%d), want (16,16)", s, e)
	}
}

func TestLayoutEditor_CtrlArrowStopsAtURLPunctuation(t *testing.T) {
	rg := newWordJumpRig(t)
	rg.frame(nil)
	ed := &rg.ui.Rows[0].ValEditor
	ed.SetText("https://3400.api.stub-api.example/")
	rg.frame(func(gtx layout.Context) {
		gtx.Execute(key.FocusCmd{Tag: ed})
	})
	ed.SetCaret(34, 34)
	rg.frame(nil)

	rg.keyPress(key.NameLeftArrow, key.ModShortcut)
	if s, _ := ed.Selection(); s != 26 {
		t.Errorf("Ctrl+Left from end: caret = %d, want 26 (start of \"example/\")", s)
	}

	rg.keyPress(key.NameLeftArrow, key.ModShortcut)
	if s, _ := ed.Selection(); s != 22 {
		t.Errorf("Ctrl+Left again: caret = %d, want 22 (start of \"api\", '-' separates words)", s)
	}

	ed.SetCaret(0, 0)
	rg.frame(nil)
	rg.keyPress(key.NameRightArrow, key.ModShortcut)
	if s, _ := ed.Selection(); s != 5 {
		t.Errorf("Ctrl+Right from start: caret = %d, want 5 (end of \"https\")", s)
	}
}

func TestLayoutEditor_CtrlShiftArrowExtendsByWord(t *testing.T) {
	rg := newWordJumpRig(t)
	rg.frame(nil)
	ed := &rg.ui.Rows[0].ValEditor
	rg.frame(func(gtx layout.Context) {
		gtx.Execute(key.FocusCmd{Tag: ed})
	})
	ed.SetCaret(16, 16)
	rg.frame(nil)

	rg.keyPress(key.NameLeftArrow, key.ModShortcut|key.ModShift)
	s, e := ed.Selection()
	lo, hi := s, e
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo != 11 || hi != 16 {
		t.Errorf("Ctrl+Shift+Left: selection = (%d,%d), want covering [11,16]", s, e)
	}
}

func TestEditorFrameCostManyRows(t *testing.T) {
	vars := make([]model.EnvVar, 3000)
	for i := range vars {
		vars[i] = model.EnvVar{Key: "key" + strconv.Itoa(i), Value: "value-" + strconv.Itoa(i)}
	}
	ui := &EnvironmentUI{Data: &model.ParsedEnvironment{ID: "e", Name: "Big", Vars: vars}}
	ui.InitEditor()
	host := &EditorHost{Theme: material.NewTheme()}
	var r input.Router
	now := time.Unix(1700000000, 0)
	frame := func() {
		now = now.Add(16 * time.Millisecond)
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(900, 700)),
			Source:      r.Source(),
			Now:         now,
		}
		ui.LayoutEditor(gtx, host)
		r.Frame(gtx.Ops)
	}
	for i := 0; i < 3; i++ {
		frame()
	}
	const n = 100
	start := time.Now()
	for i := 0; i < n; i++ {
		frame()
	}
	t.Logf("env editor frame with 3000 variables: %v/frame", time.Since(start)/n)
}

func TestEnvEditorCommitPreservesDisabled(t *testing.T) {
	setupEnvConfig(t)
	env, err := ParseEnvironment(strings.NewReader(disabledEnvJSON), "envDis")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()
	if ui.EditorDirty() {
		t.Fatal("a freshly opened environment with disabled variables must not be dirty")
	}

	ui.Rows[0].ValEditor.SetText("https://stage.example.com")
	if !ui.EditorDirty() {
		t.Fatal("editing a value must mark the editor dirty")
	}
	ui.Commit(nil)
	if ui.EditorDirty() {
		t.Error("editor still dirty after commit")
	}

	data, err := os.ReadFile(filepath.Join(persist.EnvironmentsDir(), "envDis.json"))
	if err != nil {
		t.Fatalf("environment file not written: %v", err)
	}
	values := savedEnvValues(t, data)
	assertDisabledSurvived(t, values)
	if values[0].Value != "https://stage.example.com" {
		t.Errorf("edited value not saved, got %q", values[0].Value)
	}
}

func TestEnvEditorDeleteRowKeepsFlagsOnTheirRows(t *testing.T) {
	setupEnvConfig(t)
	env, err := ParseEnvironment(strings.NewReader(disabledEnvJSON), "envDel")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	host := &EditorHost{Theme: material.NewTheme()}
	ui.Rows[1].DelBtn.Click()
	ui.LayoutEditor(makeGtx(), host)
	ui.Commit(nil)

	data, err := os.ReadFile(filepath.Join(persist.EnvironmentsDir(), "envDel.json"))
	if err != nil {
		t.Fatalf("environment file not written: %v", err)
	}
	values := savedEnvValues(t, data)
	if len(values) != 3 {
		t.Fatalf("expected 3 values after deleting one row, got %d", len(values))
	}
	if values[0].Key != "base" || (values[0].Enabled != nil && !*values[0].Enabled) {
		t.Errorf("first row must stay enabled: %+v", values[0])
	}
	if values[1].Key != "token" || values[1].Enabled == nil || *values[1].Enabled || values[1].Type != "secret" {
		t.Errorf("token row must stay disabled and secret: %+v", values[1])
	}
	if values[2].Key != "legacy" || values[2].Enabled == nil || *values[2].Enabled {
		t.Errorf("legacy row must stay disabled: %+v", values[2])
	}
}

func savedEnvColor(t *testing.T, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(persist.EnvironmentsDir(), id+".json"))
	if err != nil {
		t.Fatalf("environment file not readable: %v", err)
	}
	env, err := ParseEnvironment(strings.NewReader(string(data)), id)
	if err != nil {
		t.Fatalf("saved environment does not parse: %v", err)
	}
	return env.HighlightColor
}

func TestEnvEditorColorResetMarksDirty(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envReset", Name: "X", HighlightColor: "#112233"}
	if err := persist.SaveEnvironment(env); err != nil {
		t.Fatal(err)
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()
	host := &EditorHost{Theme: material.NewTheme()}

	ui.ColorReset.Click()
	ui.LayoutEditor(makeGtx(), host)

	if !ui.EditorDirty() {
		t.Error("resetting the colour is an unsaved change, the editor must be dirty")
	}
	if got := savedEnvColor(t, "envReset"); got != "#112233" {
		t.Fatalf("precondition: file colour = %q before saving", got)
	}

	ui.SaveBtn.Click()
	ui.LayoutEditor(makeGtx(), host)

	if got := savedEnvColor(t, "envReset"); got != "" {
		t.Errorf("file colour = %q after reset and save, want none", got)
	}
	if env.HighlightColor != "" {
		t.Errorf("Data.HighlightColor = %q after reset and save", env.HighlightColor)
	}
	if ui.EditorDirty() {
		t.Error("editor still dirty after saving the reset")
	}
}

func TestEnvEditorCommitSaveErrorKeepsDirty(t *testing.T) {
	setupEnvConfig(t)
	blocker := filepath.Join(persist.EnvironmentsDir(), "envErr.json")
	if err := os.MkdirAll(blocker, 0755); err != nil {
		t.Fatal(err)
	}
	env := &model.ParsedEnvironment{ID: "envErr", Name: "N", Vars: []model.EnvVar{{Key: "k", Value: "v"}}}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()
	ui.Rows[0].ValEditor.SetText("changed")

	dirtyHits := 0
	ui.Commit(func() { dirtyHits++ })

	if env.Vars[0].Value != "changed" {
		t.Errorf("in-memory value = %q, the session must still use the edited value", env.Vars[0].Value)
	}
	if dirtyHits != 1 {
		t.Errorf("onDirty called %d times, want 1", dirtyHits)
	}
	if !ui.EditorDirty() {
		t.Error("the save failed, the editor must stay dirty instead of looking saved")
	}
	if ui.SaveErr() == nil {
		t.Error("the save error must be available to the caller")
	}

	closed := false
	host := &EditorHost{Theme: material.NewTheme(), OnClose: func() { closed = true }}
	ui.BackBtn.Click()
	dims := ui.LayoutEditor(makeGtx(), host)
	if closed {
		t.Error("Back must not close the editor silently while the save keeps failing")
	}
	if dims.Size.X == 0 || dims.Size.Y == 0 {
		t.Errorf("editor must keep rendering after a failed Back, got %+v", dims)
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	ui.SaveBtn.Click()
	ui.LayoutEditor(makeGtx(), host)
	if ui.SaveErr() != nil {
		t.Errorf("retry after the obstacle is gone still fails: %v", ui.SaveErr())
	}
	if ui.EditorDirty() {
		t.Error("editor must be clean once the retry succeeded")
	}
	loaded := LoadAll()
	if len(loaded) != 1 || len(loaded[0].Vars) != 1 || loaded[0].Vars[0].Value != "changed" {
		t.Errorf("retried save did not reach the disk: %+v", loaded)
	}
}

func TestEnvironmentSaveRecordsAndClearsError(t *testing.T) {
	setupEnvConfig(t)
	blocker := filepath.Join(persist.EnvironmentsDir(), "envSave.json")
	if err := os.MkdirAll(blocker, 0755); err != nil {
		t.Fatal(err)
	}
	ui := &EnvironmentUI{Data: &model.ParsedEnvironment{ID: "envSave", Name: "N"}}
	ui.InitEditor()
	if err := ui.RetrySave(); err != nil {
		t.Errorf("RetrySave without a pending failure must do nothing, got %v", err)
	}
	if entries, _ := os.ReadDir(blocker); len(entries) != 0 {
		t.Error("RetrySave wrote although nothing was pending")
	}
	if err := ui.Save(); err == nil || ui.SaveErr() == nil {
		t.Fatal("Save over a directory must fail and record the error")
	}
	if !ui.EditorDirty() {
		t.Error("an environment whose save failed must report dirty")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := ui.RetrySave(); err != nil {
		t.Fatalf("RetrySave: %v", err)
	}
	if ui.SaveErr() != nil || ui.EditorDirty() {
		t.Error("a successful retry must clear the error and the dirty state")
	}
	var nilEnv *EnvironmentUI
	if nilEnv.Save() != nil || nilEnv.SaveErr() != nil || nilEnv.RetrySave() != nil {
		t.Error("nil environment must be a no-op")
	}
}
