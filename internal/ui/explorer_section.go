package ui

import (
	"image"
	"image/color"
	"io"

	"rete/internal/browser/embed"
	"rete/internal/ui/colorpicker"
	explorerui "rete/internal/ui/explorer"
	"rete/internal/ui/widgets"
	"rete/internal/ui/winpos"

	"github.com/nanorele/gio/layout"
)

func (ui *AppUI) explorerHost() *explorerui.Host {
	return &explorerui.Host{
		Theme:  ui.Theme,
		Window: ui.Window,
		Native: embed.Host{Handle: ui.winHWND, Run: ui.Window.Run, Wayland: winpos.Wayland(), Invalidate: ui.Window.Invalidate, Parent: winpos.Parent()},
		Origin: image.Pt(ui.contentLeft, ui.Drop.TopY),
		CreateFile: func(name string) (io.WriteCloser, error) {
			if ui.Explorer == nil {
				return nil, nil
			}
			return ui.Explorer.CreateFile(name)
		},
		RunEntry: ui.harRunEntry,
		Confirm:  ui.askDelete,
		PickColor: func(current color.NRGBA, picked func(color.NRGBA)) {
			if ui.EnvColorPicker.IsOpen() {
				ui.EnvColorPicker.Close()
				return
			}
			ui.colorPicked = picked
			ui.EnvColorPicker.Open(colorpicker.KindCustom, 0, current,
				colorpicker.Anchor{X: widgets.GlobalPointerPos.X, Y: widgets.GlobalPointerPos.Y})
		},
		PickingColor: ui.EnvColorPicker.IsOpen() && ui.EnvColorPicker.Kind == colorpicker.KindCustom,
	}
}

func (ui *AppUI) layoutExplorerSection(gtx layout.Context) layout.Dimensions {
	return ui.Web.Layout(gtx, ui.explorerHost())
}

func (ui *AppUI) layoutExplorerSidebar(gtx layout.Context) layout.Dimensions {
	return ui.Web.LayoutSidebar(gtx, ui.explorerHost())
}

func (ui *AppUI) layoutSidebarSectionExplorerBtn(gtx layout.Context) layout.Dimensions {
	return ui.layoutSidebarSectionBtn(gtx, &ui.BtnSecExplorer, widgets.IconWeb, explorerui.ID)
}

func (ui *AppUI) explorerVisible() bool {
	return ui.SidebarSection == explorerui.ID && !ui.SettingsOpen && ui.EditingEnv == nil
}

func (ui *AppUI) explorerMenuOpen() bool {
	return ui.SidebarSection == explorerui.ID && ui.Web.MenuOpen()
}

func (ui *AppUI) endExplorerFrame() {
	blocked := ui.popupOpen || ui.modalOpen() || ui.VarPopup.Open || ui.EnvColorPicker.IsOpen() || ui.Drop.Active()
	ui.Web.EndFrame(blocked)
}
