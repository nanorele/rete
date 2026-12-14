package ui

import (
	"rete/internal/ui/modal"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
)

func unsavedTabs(tabs []*workspace.RequestTab) []*workspace.RequestTab {
	var dirty []*workspace.RequestTab
	for _, t := range tabs {
		if t == nil {
			continue
		}
		t.RefreshDirty()
		if t.IsDirty && t.LinkedNode != nil {
			dirty = append(dirty, t)
		}
	}
	return dirty
}

func (ui *AppUI) requestCloseTabs(tabs []*workspace.RequestTab) {
	if len(tabs) == 0 {
		return
	}
	dirty := unsavedTabs(tabs)
	if len(dirty) == 0 {
		ui.closeTabsNow(tabs)
		return
	}
	ui.closeConfirm = modal.CloseConfirm{Open: true, Tabs: tabs, Dirty: dirty}
	ui.TabBar.TabCtxMenuOpen = false
	ui.Window.Invalidate()
}

func (ui *AppUI) requestCloseTab(idx int) {
	if idx < 0 || idx >= len(ui.Tabs) {
		return
	}
	ui.requestCloseTabs([]*workspace.RequestTab{ui.Tabs[idx]})
}

func (ui *AppUI) closeTabsNow(tabs []*workspace.RequestTab) {
	var active *workspace.RequestTab
	if ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
		active = ui.Tabs[ui.ActiveIdx]
	}
	closing := make(map[*workspace.RequestTab]struct{}, len(tabs))
	for _, t := range tabs {
		closing[t] = struct{}{}
	}
	for i := len(ui.Tabs) - 1; i >= 0; i-- {
		if _, ok := closing[ui.Tabs[i]]; ok {
			ui.closeTab(i)
		}
	}
	if active != nil {
		if _, closed := closing[active]; !closed {
			for i, t := range ui.Tabs {
				if t == active {
					ui.ActiveIdx = i
					break
				}
			}
			return
		}
	}
	if ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
		ui.revealLinkedNode(ui.Tabs[ui.ActiveIdx])
	}
}

func (ui *AppUI) resolveCloseConfirm(save bool) {
	cc := &ui.closeConfirm
	if !cc.Open {
		return
	}
	if save {
		for _, t := range cc.Dirty {
			if col := t.SaveToCollection(); col != nil {
				ui.markCollectionDirty(col)
			}
		}
	}
	tabs := cc.Tabs
	*cc = modal.CloseConfirm{}
	ui.closeTabsNow(tabs)
	ui.Window.Invalidate()
}

func (ui *AppUI) cancelCloseConfirm() {
	ui.closeConfirm = modal.CloseConfirm{}
	ui.Window.Invalidate()
}

func (ui *AppUI) layoutCloseConfirm(gtx layout.Context) {
	cc := &ui.closeConfirm
	if !cc.Open {
		return
	}
	switch cc.Update(gtx) {
	case modal.CloseSave:
		ui.resolveCloseConfirm(true)
		return
	case modal.CloseDiscard:
		ui.resolveCloseConfirm(false)
		return
	case modal.CloseCancel:
		ui.cancelCloseConfirm()
		return
	}
	cc.Layout(gtx, ui.Theme, ui.takeModalFocus)
}

func (ui *AppUI) closeConfirmKeys(gtx layout.Context) bool {
	name, ok := modal.Keys(gtx)
	if !ok {
		return false
	}
	if name == key.NameEscape {
		ui.cancelCloseConfirm()
	} else {
		ui.resolveCloseConfirm(true)
	}
	return true
}
