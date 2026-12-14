package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/environments"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
)

type envKeysRig struct {
	t   *testing.T
	ui  *AppUI
	env *environments.EnvironmentUI
	r   input.Router
}

func newEnvKeysRig(t *testing.T) *envKeysRig {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	env := &environments.EnvironmentUI{Data: &model.ParsedEnvironment{
		ID:   "env1",
		Name: "Test Env",
		Vars: []model.EnvVar{{Key: "k1", Value: "v1"}},
	}}
	env.InitEditor()
	ui.Environments = append(ui.Environments, env)
	ui.EditingEnv = env
	rig := &envKeysRig{t: t, ui: ui, env: env}
	rig.frame(nil)
	rig.frame(nil)
	return rig
}

func (rig *envKeysRig) frame(before func(gtx layout.Context)) {
	gtx := layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800)),
		Now:         time.Now(),
		Source:      rig.r.Source(),
	}
	if before != nil {
		before(gtx)
	}
	rig.ui.layoutApp(gtx)
	rig.r.Frame(gtx.Ops)
}

func (rig *envKeysRig) focus(ed *widget.Editor) {
	rig.frame(func(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: ed}) })
	rig.frame(nil)
	if !rig.r.Source().Focused(ed) {
		rig.t.Fatal("setup: editor did not take focus")
	}
}

func (rig *envKeysRig) pressAt(name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	rig.frame(nil)
	rig.frame(nil)
}

func TestEnvEditorCtrlEnterSavesAndBlurs(t *testing.T) {
	rig := newEnvKeysRig(t)
	row := rig.env.Rows[0]
	rig.focus(&row.KeyEditor)
	row.KeyEditor.SetText("renamed")
	rig.frame(nil)

	rig.pressAt(key.NameReturn, key.ModShortcut)

	if rig.r.Source().Focused(&row.KeyEditor) {
		t.Error("Ctrl+Enter must leave the field")
	}
	if got := rig.env.Data.Vars[0].Key; got != "renamed" {
		t.Errorf("Ctrl+Enter must save the rename, got %q", got)
	}
	if rig.ui.EditingEnv == nil {
		t.Error("env editor must stay open")
	}
}

func TestEnvEditorCtrlSSavesAndBlurs(t *testing.T) {
	rig := newEnvKeysRig(t)
	row := rig.env.Rows[0]
	rig.focus(&row.ValEditor)
	row.ValEditor.SetText("changed")
	rig.frame(nil)

	rig.pressAt("S", key.ModShortcut)

	if rig.r.Source().Focused(&row.ValEditor) {
		t.Error("Ctrl+S must leave the field")
	}
	if got := rig.env.Data.Vars[0].Value; got != "changed" {
		t.Errorf("Ctrl+S must save the value, got %q", got)
	}
}

func TestEnvEditorEnterBlursWithoutSaving(t *testing.T) {
	rig := newEnvKeysRig(t)
	row := rig.env.Rows[0]
	rig.focus(&row.KeyEditor)
	row.KeyEditor.SetText("renamed")
	rig.frame(nil)

	rig.pressAt(key.NameReturn, 0)

	if rig.r.Source().Focused(&row.KeyEditor) {
		t.Error("Enter must leave the field")
	}
	if got := rig.env.Data.Vars[0].Key; got != "k1" {
		t.Errorf("plain Enter must not commit, got %q", got)
	}
	if !rig.env.EditorDirty() {
		t.Error("the edit must stay pending in the editor")
	}
}

func TestEnvEditorNameFieldEnterBlurs(t *testing.T) {
	rig := newEnvKeysRig(t)
	rig.focus(&rig.env.NameEditor)
	rig.pressAt(key.NameReturn, 0)
	if rig.r.Source().Focused(&rig.env.NameEditor) {
		t.Error("Enter in the name field must leave it")
	}
}

func TestEnsureDefaultEnvironment(t *testing.T) {
	ui := &AppUI{}
	env := ui.ensureDefaultEnvironment()
	if env == nil {
		t.Fatal("ensureDefaultEnvironment returned nil")
	}
	if env.Name != "Default" {
		t.Errorf("name = %q, want Default", env.Name)
	}
	if env.ID == "" {
		t.Error("created environment has empty ID")
	}
	if len(ui.Environments) != 1 {
		t.Fatalf("len(Environments) = %d, want 1", len(ui.Environments))
	}
	if !ui.EnvsExpanded {
		t.Error("EnvsExpanded not set after creating default env")
	}

	again := ui.ensureDefaultEnvironment()
	if again != env {
		t.Error("ensureDefaultEnvironment created a second environment")
	}
	if len(ui.Environments) != 1 {
		t.Errorf("len(Environments) = %d, want 1", len(ui.Environments))
	}
}

func TestSaveVarPopup(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	env := &model.ParsedEnvironment{ID: "e1", Name: "E1"}
	ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: env})

	ui.VarPopup.EnvID = "e1"
	ui.VarPopup.Name = "newVar"
	ui.VarPopup.Editor.SetText("val")
	ui.saveVarPopup()

	if len(env.Vars) != 1 || env.Vars[0].Key != "newVar" || env.Vars[0].Value != "val" {
		t.Errorf("var not saved to env")
	}

	ui.VarPopup.Editor.SetText("newVal")
	ui.saveVarPopup()
	if env.Vars[0].Value != "newVal" {
		t.Errorf("var not updated")
	}
}

func TestSaveVarPopupLeavesDisabledVariableUntouched(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	env := &model.ParsedEnvironment{ID: "e1", Name: "E1", Vars: []model.EnvVar{
		{Key: "token", Value: "parked", Disabled: true},
		{Key: "token", Value: "live"},
	}}
	ui.Environments = append(ui.Environments, &environments.EnvironmentUI{Data: env})

	ui.VarPopup.EnvID = "e1"
	ui.VarPopup.Name = "token"
	ui.VarPopup.Editor.SetText("edited")
	ui.saveVarPopup()

	if len(env.Vars) != 2 {
		t.Fatalf("len(Vars) = %d, want 2", len(env.Vars))
	}
	if env.Vars[0].Value != "parked" || !env.Vars[0].Disabled {
		t.Errorf("disabled variable was modified: %+v", env.Vars[0])
	}
	if env.Vars[1].Value != "edited" || env.Vars[1].Disabled {
		t.Errorf("enabled variable not updated: %+v", env.Vars[1])
	}
}

func TestSaveVarPopupRemembersFailedSaveAndExitRetriesIt(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()
	env := &model.ParsedEnvironment{ID: "e1", Name: "E1"}
	envUI := &environments.EnvironmentUI{Data: env}
	ui.Environments = append(ui.Environments, envUI)
	blocker := filepath.Join(persist.EnvironmentsDir(), "e1.json")
	if err := os.MkdirAll(blocker, 0755); err != nil {
		t.Fatal(err)
	}

	ui.VarPopup.EnvID = "e1"
	ui.VarPopup.Name = "token"
	ui.VarPopup.Editor.SetText("val")
	ui.saveVarPopup()

	if len(env.Vars) != 1 || env.Vars[0].Value != "val" {
		t.Fatalf("value not applied in memory: %+v", env.Vars)
	}
	if envUI.SaveErr() == nil {
		t.Fatal("the failed write must be remembered on the environment instead of being swallowed")
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	ui.persistNow()
	if envUI.SaveErr() != nil {
		t.Errorf("exit did not retry the pending environment save: %v", envUI.SaveErr())
	}
	data, err := os.ReadFile(blocker)
	if err != nil || !strings.Contains(string(data), `"val"`) {
		t.Errorf("retried save did not reach the disk: %v %s", err, data)
	}
}

func TestSaveVarPopup_NoEnvironmentAutoCreates(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()

	ui.VarPopup.EnvID = ""
	ui.ActiveEnvID = ""
	ui.VarPopup.Name = "token"
	ui.VarPopup.Editor.SetText("secret")
	ui.saveVarPopup()

	if len(ui.Environments) != 1 {
		t.Fatalf("expected a default environment to be auto-created, got %d", len(ui.Environments))
	}
	env := ui.Environments[0].Data
	if ui.ActiveEnvID != env.ID {
		t.Errorf("auto-created environment should become active, got %q", ui.ActiveEnvID)
	}
	if len(env.Vars) != 1 || env.Vars[0].Key != "token" || env.Vars[0].Value != "secret" {
		t.Errorf("variable not saved into default environment: %+v", env.Vars)
	}

	ui.activeEnvDirty = true
	ui.refreshActiveEnv()
	if ui.activeEnvVars["token"] != "secret" {
		t.Errorf("variable should resolve after auto-create, got %q", ui.activeEnvVars["token"])
	}
}

func TestSaveVarPopup_NoEnvironmentEmptyValueNoop(t *testing.T) {
	setupTestConfigDir(t)
	ui := NewAppUI()

	ui.VarPopup.EnvID = ""
	ui.ActiveEnvID = ""
	ui.VarPopup.Name = "token"
	ui.VarPopup.Editor.SetText("")
	ui.saveVarPopup()

	if len(ui.Environments) != 0 {
		t.Errorf("empty value with no environment should not create one, got %d", len(ui.Environments))
	}
}
