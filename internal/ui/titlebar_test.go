package ui

import (
	"image"
	"testing"

	"rete/internal/ui/settings"
)

func TestSettingsReopenOnTheLastCategory(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	u := rig.ui
	u.toggleSettings()
	u.SettingsState.Category = 2
	u.settingsHost().OnClose()
	u.toggleSettings()
	if got := u.SettingsState.Category; got != 2 {
		t.Fatalf("closed with Back on category 2, reopened on %d", got)
	}
	u.SettingsState.Category = 1
	u.toggleSettings()
	u.toggleSettings()
	if got := u.SettingsState.Category; got != 1 {
		t.Fatalf("closed with the title-bar button on category 1, reopened on %d", got)
	}
}

func TestMITMBadgeFollowsTheRunningProxyIntoEverySection(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	u := rig.ui
	u.MITM.Ensure()
	if err := u.MITM.Proxy.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	t.Cleanup(u.MITM.Proxy.Stop)

	for _, sec := range []string{"requests", "envs", "flows", "har", "explorer", "mitm"} {
		u.SidebarSection = sec
		u.wireMITMTitlebar()
		if !u.TitleBar.MITMShow || !u.TitleBar.MITMActive {
			t.Errorf("section %q: the running proxy is not shown in the title bar", sec)
		}
	}
	u.SidebarSection = "requests"
	u.SettingsOpen = true
	u.wireMITMTitlebar()
	if !u.TitleBar.MITMShow {
		t.Error("with Settings open the running proxy is not shown in the title bar")
	}

	if !u.TitleBar.MITMLink {
		t.Fatal("outside the Proxy section the badge must be a link to it")
	}
	u.TitleBar.OnMITMOpen()
	if !u.MITM.Proxy.Running() {
		t.Fatal("a click on the badge stopped the proxy")
	}
	if u.SidebarSection != "mitm" || u.SettingsOpen {
		t.Fatalf("a click on the badge must open the Proxy section (section=%q settings=%v)", u.SidebarSection, u.SettingsOpen)
	}

	u.wireMITMTitlebar()
	if !u.TitleBar.MITMShow || u.TitleBar.MITMLink {
		t.Fatalf("inside the Proxy section the badge is a plain status (show=%v link=%v)", u.TitleBar.MITMShow, u.TitleBar.MITMLink)
	}
	u.MITM.Proxy.Stop()
	for _, sec := range []string{"requests", "mitm"} {
		u.SidebarSection = sec
		u.wireMITMTitlebar()
		if u.TitleBar.MITMShow {
			t.Errorf("section %q: the badge stays although the proxy is stopped", sec)
		}
	}
}

func TestToggleSettings_DiscardsEditorStateOnClose(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	ui.toggleSettings()
	if !ui.SettingsOpen || ui.SettingsState == nil {
		t.Fatal("first toggle must open settings with a fresh editor")
	}
	ui.toggleSettings()
	if ui.SettingsOpen {
		t.Fatal("second toggle must close settings")
	}
	if ui.SettingsState != nil {
		t.Fatal("closing with the title-bar gear must discard the editor state, a stale draft overwrites later changes")
	}
}

func TestSettingsHost_Wiring(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui
	ui.SettingsOpen = true
	ui.SettingsState = settings.NewEditor(ui.Settings)

	h := ui.settingsHost()

	if h.Theme != ui.Theme {
		t.Error("settingsHost did not pass the app theme")
	}
	if h.Window != ui.Window {
		t.Error("settingsHost did not pass the app window")
	}
	if h.Current != &ui.Settings {
		t.Error("settingsHost Current does not alias the live settings")
	}
	if h.Open != &ui.SettingsOpen {
		t.Error("settingsHost Open does not alias the live open flag")
	}
	if h.OnSave == nil {
		t.Error("settingsHost OnSave is nil")
	}

	h.OnClose()
	if ui.SettingsOpen {
		t.Error("OnClose did not clear SettingsOpen")
	}
	if ui.SettingsState != nil {
		t.Error("OnClose did not discard the editor state")
	}
}

func TestSettingsHost_OnSaveMarksState(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	ui := rig.ui

	ui.settingsHost().OnSave()

	if !ui.saveNeeded {
		t.Error("settingsHost OnSave did not mark state save needed")
	}
}
