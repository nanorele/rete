package ui

import (
	"rete/internal/model"
	"rete/internal/persist"
	"rete/internal/ui/colorpicker"
	"rete/internal/ui/environments"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/layout"
)

func (ui *AppUI) commitEditingEnv() {
	ui.EditingEnv.Commit(func() { ui.activeEnvDirty = true })
}

func (ui *AppUI) envEditorHost() *environments.EditorHost {
	return &environments.EditorHost{
		Theme:  ui.Theme,
		Window: ui.Window,
		OnClose: func() {
			ui.EditingEnv = nil
		},
		OnDirty: func() {
			ui.activeEnvDirty = true
		},
		OnColorSwatchClick: func(env *environments.EnvironmentUI) {
			if env == nil || env.Data == nil {
				return
			}
			if ui.EnvColorPicker.IsOpen() && ui.EnvColorEnvID == env.Data.ID {
				ui.EnvColorPicker.Close()
				return
			}
			ui.EnvColorEnvID = env.Data.ID
			ui.EnvColorPicker.Open(
				colorpicker.KindEnv,
				0,
				environments.HighlightColor(env.Data),
				colorpicker.Anchor{X: widgets.GlobalPointerPos.X, Y: widgets.GlobalPointerPos.Y},
			)
		},
	}
}

func (ui *AppUI) layoutEnvEditor(gtx layout.Context) layout.Dimensions {
	return ui.EditingEnv.LayoutEditor(gtx, ui.envEditorHost())
}

func (ui *AppUI) ensureDefaultEnvironment() *model.ParsedEnvironment {
	for _, e := range ui.Environments {
		if e != nil && e.Data != nil && !e.IsSeparator {
			return e.Data
		}
	}
	env := &model.ParsedEnvironment{
		ID:   persist.NewRandomID(),
		Name: "Default",
	}
	envUI := &environments.EnvironmentUI{Data: env}
	envUI.InitEditor()
	ui.Environments = append(ui.Environments, envUI)
	ui.EnvsExpanded = true
	return env
}

func (ui *AppUI) commitVarPopup() {
	if ui.VarPopup.Changed() {
		ui.saveVarPopup()
		ui.refreshActiveEnv()
	}
}

func (ui *AppUI) saveVarPopup() {
	if ui.VarPopup.Name == "" {
		return
	}
	if ui.VarPopup.EnvID == "" {
		if ui.VarPopup.Editor.Text() == "" {
			return
		}
		env := ui.ensureDefaultEnvironment()
		ui.VarPopup.EnvID = env.ID
		ui.ActiveEnvID = env.ID
		ui.activeEnvDirty = true
		ui.saveState()
	}
	for _, env := range ui.Environments {
		if env.Data.ID != ui.VarPopup.EnvID {
			continue
		}
		updated := false
		for i, v := range env.Data.Vars {
			if v.Key == ui.VarPopup.Name {
				env.Data.Vars[i].Value = ui.VarPopup.Editor.Text()
				updated = true
				break
			}
		}
		if !updated && ui.VarPopup.Editor.Text() == "" {
			return
		}
		if !updated {
			env.Data.Vars = append(env.Data.Vars, model.EnvVar{
				Key:   ui.VarPopup.Name,
				Value: ui.VarPopup.Editor.Text(),
			})
		}
		_ = persist.SaveEnvironment(env.Data)
		ui.activeEnvDirty = true
		return
	}
}
