package ui

import (
	"rete/internal/ui/settings"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/layout"
)

func (ui *AppUI) layoutTitleBar(gtx layout.Context) layout.Dimensions {
	ui.wireNetTitlebar()
	ui.wireMITMTitlebar()
	ui.wireMCPTitlebar()
	return ui.TitleBar.Layout(gtx, ui.Theme, ui.Window, ui.Title, ui.SettingsOpen, ui.toggleSettings)
}

func (ui *AppUI) toggleSettings() {
	ui.SettingsOpen = !ui.SettingsOpen
	if ui.SettingsOpen && ui.SettingsState == nil {
		ui.SettingsState = settings.NewEditor(ui.Settings)
		ui.SettingsState.Category = ui.settingsCategory
	}
	if !ui.SettingsOpen {
		if ui.SettingsState != nil {
			ui.settingsCategory = ui.SettingsState.Category
		}
		ui.SettingsState = nil
	}

	ui.commitVarPopup()
	ui.VarPopup.Close()
	ui.EnvColorPicker.Close()
	widgets.GlobalVarHover = nil
	widgets.GlobalVarClick = nil
}

func (ui *AppUI) mitmSectionShown() bool {
	return ui.SidebarSection == "mitm" && !ui.SettingsOpen
}

func (ui *AppUI) wireMITMTitlebar() {
	shown := ui.mitmSectionShown()
	st := &ui.MITM
	st.SetSectionVisible(shown)
	if shown {
		st.Ensure()
	}
	running := st.Proxy != nil && st.Proxy.Running()
	st.SetStatusVisible(running)
	if !running {
		ui.TitleBar.MITMShow = false
		return
	}
	ui.TitleBar.MITMShow = true
	ui.TitleBar.MITMActive = true
	ui.TitleBar.MITMAddr = st.Proxy.Addr()
	if ui.TitleBar.MITMAddr == "" {
		ui.TitleBar.MITMAddr = st.BindAddr.Text()
	}
	ui.TitleBar.MITMFlows = st.Store.Len()
	ui.TitleBar.MITMLink = !shown
	ui.TitleBar.OnMITMOpen = func() {
		if ui.SettingsOpen {
			ui.toggleSettings()
		}
		ui.SetSidebarSection("mitm")
		ui.saveState()
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) settingsHost() *settings.Host {
	return &settings.Host{
		Theme:   ui.Theme,
		Window:  ui.Window,
		Current: &ui.Settings,
		Open:    &ui.SettingsOpen,
		OnClose: func() {
			ui.SettingsOpen = false
			if ui.SettingsState != nil {
				ui.settingsCategory = ui.SettingsState.Category
			}
			ui.SettingsState = nil
		},
		OnSave: ui.saveState,
	}
}
