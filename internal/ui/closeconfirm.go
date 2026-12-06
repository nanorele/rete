package ui

import (
	"strconv"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type closeConfirm struct {
	Open       bool
	Tabs       []*workspace.RequestTab
	Dirty      []*workspace.RequestTab
	SaveBtn    widget.Clickable
	DiscardBtn widget.Clickable
	CancelBtn  widget.Clickable
	focused    bool
	tag        struct{}
}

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
	ui.closeConfirm = closeConfirm{Open: true, Tabs: tabs, Dirty: dirty}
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
	*cc = closeConfirm{}
	ui.closeTabsNow(tabs)
	ui.Window.Invalidate()
}

func (ui *AppUI) cancelCloseConfirm() {
	ui.closeConfirm = closeConfirm{}
	ui.Window.Invalidate()
}

func closeConfirmMessage(dirty []*workspace.RequestTab) (string, []string) {
	if len(dirty) == 1 {
		return "Do you want to save the changes you made to " + dirty[0].GetCleanTitle() + "?", nil
	}
	const shown = 8
	names := make([]string, 0, shown+1)
	for i, t := range dirty {
		if i == shown {
			names = append(names, "…and "+strconv.Itoa(len(dirty)-shown)+" more")
			break
		}
		names = append(names, t.GetCleanTitle())
	}
	return "Do you want to save the changes to the following " + strconv.Itoa(len(dirty)) + " requests?", names
}

func (ui *AppUI) closeConfirmKeys(gtx layout.Context) bool {
	name, ok := modalKeys(gtx)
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

func (ui *AppUI) layoutCloseConfirm(gtx layout.Context) {
	cc := &ui.closeConfirm
	if !cc.Open {
		return
	}
	for cc.SaveBtn.Clicked(gtx) {
		ui.resolveCloseConfirm(true)
		return
	}
	for cc.DiscardBtn.Clicked(gtx) {
		ui.resolveCloseConfirm(false)
		return
	}
	for cc.CancelBtn.Clicked(gtx) {
		ui.cancelCloseConfirm()
		return
	}
	if ui.closeConfirmKeys(gtx) {
		return
	}
	if !cc.focused {
		cc.focused = true
		gtx.Execute(key.FocusCmd{})
	}
	layoutModal(gtx, &cc.tag, ui.layoutCloseConfirmPanel)
}

func (ui *AppUI) layoutCloseConfirmPanel(gtx layout.Context) layout.Dimensions {
	cc := &ui.closeConfirm
	th := ui.Theme
	title, names := closeConfirmMessage(cc.Dirty)
	return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(13), title)
				lbl.Font.Weight = font.Bold
				return lbl.Layout(gtx)
			}),
		}
		for _, n := range names {
			n := n
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th, unit.Sp(12), "• "+n)
						lbl.MaxLines = 1
						lbl.Truncator = "…"
						return lbl.Layout(gtx)
					})
				}),
			)
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(12), "Your changes will be lost if you don't save them.")
				lbl.Color = theme.FgMuted
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				inset := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(14), Right: unit.Dp(14)}
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.PrimaryButton(th, &cc.SaveBtn, "Save")
						btn.Inset = inset
						return btn.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.OutlineButton(gtx, th, &cc.DiscardBtn, "Don't Save", theme.Danger, theme.BgPopup, inset)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.FilledButton(th, &cc.CancelBtn, "Cancel", theme.BgSecondary, th.Fg)
						btn.Inset = inset
						return btn.Layout(gtx)
					}),
				)
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}
