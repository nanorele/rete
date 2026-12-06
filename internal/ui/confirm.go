package ui

import (
	"errors"
	"image"
	"image/color"
	"io/fs"

	"rete/internal/ui/flow"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type actionConfirm struct {
	Open      bool
	Title     string
	Detail    string
	OKLabel   string
	Do        func()
	OKBtn     widget.Clickable
	CancelBtn widget.Clickable
	focused   bool
	tag       struct{}
}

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
	ui.confirm = actionConfirm{Open: true, Title: title, Detail: detail, OKLabel: okLabel, Do: do}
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
	*c = actionConfirm{}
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

func modalKeys(gtx layout.Context) (key.Name, bool) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NameReturn},
			key.Filter{Name: key.NameEnter},
			key.Filter{Name: key.NameTab, Optional: key.ModShift},
		)
		if !ok {
			return "", false
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			return key.NameEscape, true
		case key.NameReturn, key.NameEnter:
			return key.NameReturn, true
		}
	}
}

func (ui *AppUI) confirmKeys(gtx layout.Context) bool {
	name, ok := modalKeys(gtx)
	if !ok {
		return false
	}
	ui.resolveConfirm(name == key.NameReturn)
	return true
}

func layoutModal(gtx layout.Context, tag event.Tag, panel layout.Widget) {
	size := gtx.Constraints.Max
	macro := op.Record(gtx.Ops)
	paint.FillShape(gtx.Ops, color.NRGBA{A: 120}, clip.Rect{Max: size}.Op())
	scrim := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	pointer.CursorDefault.Add(gtx.Ops)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll}); !ok {
			break
		}
	}
	scrim.Pop()

	panelW := gtx.Dp(unit.Dp(400))
	if maxW := size.X - gtx.Dp(unit.Dp(32)); panelW > maxW {
		panelW = maxW
	}
	pGtx := gtx
	pGtx.Constraints.Min = image.Pt(panelW, 0)
	pGtx.Constraints.Max = image.Pt(panelW, size.Y-gtx.Dp(unit.Dp(32)))
	rec := op.Record(gtx.Ops)
	dims := panel(pGtx)
	call := rec.Stop()

	pos := image.Pt((size.X-dims.Size.X)/2, (size.Y-dims.Size.Y)/2)
	if pos.Y < 0 {
		pos.Y = 0
	}
	off := op.Offset(pos).Push(gtx.Ops)
	widgets.MenuShadow(gtx, dims.Size)
	widgets.PaintPopupSurface(gtx, dims.Size, 6, theme.BgPopup, widgets.MenuBorderColor())
	call.Add(gtx.Ops)
	off.Pop()
	op.Defer(gtx.Ops, macro.Stop())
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
	for c.OKBtn.Clicked(gtx) {
		ui.resolveConfirm(true)
		return
	}
	for c.CancelBtn.Clicked(gtx) {
		ui.resolveConfirm(false)
		return
	}
	if ui.confirmKeys(gtx) {
		return
	}
	if !c.focused {
		c.focused = true
		ui.takeModalFocus(gtx)
	}
	layoutModal(gtx, &c.tag, ui.layoutConfirmPanel)
}

func (ui *AppUI) layoutConfirmPanel(gtx layout.Context) layout.Dimensions {
	c := &ui.confirm
	th := ui.Theme
	return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th, unit.Sp(13), c.Title)
				lbl.Font.Weight = font.Bold
				lbl.MaxLines = 3
				lbl.Truncator = "…"
				return lbl.Layout(gtx)
			}),
		}
		if c.Detail != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th, unit.Sp(12), c.Detail)
					lbl.Color = theme.FgMuted
					return lbl.Layout(gtx)
				}),
			)
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				inset := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(14), Right: unit.Dp(14)}
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.DangerButton(th, &c.OKBtn, c.OKLabel)
						btn.Inset = inset
						return btn.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := widgets.FilledButton(th, &c.CancelBtn, "Cancel", theme.BgSecondary, th.Fg)
						btn.Inset = inset
						return btn.Layout(gtx)
					}),
				)
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (ui *AppUI) newFlowEditor() *flow.Editor {
	ed := flow.NewEditor()
	ed.ConfirmDelete = ui.askDelete
	return ed
}
