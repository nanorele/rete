package ui

import (
	"image"
	"image/color"
	"io"

	"rete/internal/browser"
	explorerui "rete/internal/ui/explorer"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/layout"
	"rete/internal/ui/colorpicker"
)

func (ui *AppUI) explorerHost() *explorerui.Host {
	return &explorerui.Host{
		Theme:  ui.Theme,
		Window: ui.Window,
		Native: browser.NativeHost{Handle: ui.winHWND, Run: ui.Window.Run, Wayland: nativeWayland(), Invalidate: ui.Window.Invalidate, Parent: nativeParent()},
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

// explorerVisible reports whether the Explorer content area is on screen.
func (ui *AppUI) explorerVisible() bool {
	return ui.SidebarSection == explorerui.ID && !ui.SettingsOpen && ui.EditingEnv == nil
}

func (ui *AppUI) explorerMenuOpen() bool {
	return ui.SidebarSection == explorerui.ID && ui.Web.MenuOpen()
}

// endExplorerFrame tells the Explorer whether anything the application draws
// covers its content area this frame. Browser pages are native windows and
// always paint above the application's own drawing, so they have to step
// aside for menus, popups and dialogs.
func (ui *AppUI) endExplorerFrame() {
	blocked := ui.popupOpen || ui.modalOpen() || ui.VarPopup.Open || ui.EnvColorPicker.IsOpen() || ui.Drop.Active()
	ui.Web.EndFrame(blocked)
}
