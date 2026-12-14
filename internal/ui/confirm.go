package ui

import (
	"errors"
	"io/fs"

	"rete/internal/ui/flow"
	"rete/internal/ui/modal"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
)

func (ui *AppUI) modalOpen() bool {
	return ui.closeConfirm.Open || ui.confirm.Open
}

func (ui *AppUI) askDelete(title, detail string, do func()) {
	ui.askConfirm(title, detail, "Delete", do)
}

func (ui *AppUI) askConfirm(title, detail, okLabel string, do func()) {
	if do == nil {
		return
	}
	if ui.closeConfirm.Open {
		return
	}
	ui.confirm = modal.Confirm{Open: true, Title: title, Detail: detail, OKLabel: okLabel, Do: do}
	ui.TabBar.TabCtxMenuOpen = false
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) resolveConfirm(ok bool) {
	c := &ui.confirm
	if !c.Open {
		return
	}
	do := c.Do
	*c = modal.Confirm{}
	if ok && do != nil {
		do()
	}
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) scriptIsEmpty(id string) bool {
	if ui.Flow != nil && ui.Flow.Scenario != nil && ui.Flow.Scenario.ID == id {
		return len(ui.Flow.Scenario.Nodes) <= 1
	}
	sc, err := flow.LoadScenario(id)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return len(sc.Nodes) <= 1
}

func (ui *AppUI) takeModalFocus(gtx layout.Context) {
	if ui.Flow != nil && gtx.Focused(ui.Flow) {
		ui.refocusFlow = true
	}
	gtx.Execute(key.FocusCmd{})
}

func (ui *AppUI) restoreModalFocus(gtx layout.Context) {
	if !ui.refocusFlow || ui.modalOpen() {
		return
	}
	ui.refocusFlow = false
	if ui.Flow != nil && ui.SidebarSection == "flows" && !ui.SettingsOpen && ui.EditingEnv == nil {
		gtx.Execute(key.FocusCmd{Tag: ui.Flow})
	}
}

func (ui *AppUI) layoutConfirm(gtx layout.Context) {
	c := &ui.confirm
	if !c.Open {
		return
	}
	if answered, ok := c.Update(gtx); answered {
		ui.resolveConfirm(ok)
		return
	}
	c.Layout(gtx, ui.Theme, ui.takeModalFocus)
}

func (ui *AppUI) newFlowEditor() *flow.Editor {
	ed := flow.NewEditor()
	ed.ConfirmDelete = ui.askDelete
	return ed
}

func (ui *AppUI) confirmKeys(gtx layout.Context) bool {
	name, ok := modal.Keys(gtx)
	if !ok {
		return false
	}
	ui.resolveConfirm(name == key.NameReturn)
	return true
}
