package ui

import (
	"image"
	"testing"

	"rete/internal/ui/tabbar"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/layout"
)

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

func TestEverySectionSurvivesARestart(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	u := rig.ui
	for _, sec := range []string{"requests", "flows", "har", "mitm", "netlimit", "explorer"} {
		u.SidebarSection = sec
		u.saveStateSync()
		again := &AppUI{
			Theme:            u.Theme,
			Window:           u.Window,
			SidebarSection:   "requests",
			dirtyCollections: make(map[string]*dirtyCollection),
			Settings:         u.Settings,
		}
		again.loadState()
		if again.SidebarSection != sec {
			t.Errorf("closed on section %q, reopened on %q", sec, again.SidebarSection)
		}
	}
	if restorableSection("bogus") {
		t.Error("an unknown section id from a damaged state file must not be restored")
	}
}

func TestSavedWindowSizeFollowsTheUIScaleMinimum(t *testing.T) {
	for _, tc := range []struct {
		w, h  int
		scale float32
		want  bool
	}{
		{1280, 720, 1, true},
		{480, 360, 1, true},
		{400, 300, 1, false},
		{400, 300, 0.75, true},
		{360, 270, 0.75, true},
		{300, 200, 0.75, false},
		{0, 0, 1, false},
		{700, 500, 1.5, false},
		{720, 540, 1.5, true},
	} {
		if got := savedWindowSizeUsable(tc.w, tc.h, tc.scale); got != tc.want {
			t.Errorf("saved %dx%d dp at UI scale %.2f: usable=%v, want %v (the window can be made that small at that scale)", tc.w, tc.h, tc.scale, got, tc.want)
		}
	}
}

func TestMenusOfATabCloseWhenAnotherTabBecomesActive(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 700))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	a, b := workspace.NewRequestTab("a"), workspace.NewRequestTab("b")
	u.Tabs = append(u.Tabs, a, b)
	u.ActiveIdx = 0
	t.Cleanup(func() {
		for _, tab := range u.Tabs {
			tab.CancelRequest()
			tab.MarkClosed()
		}
	})
	draw := func() { rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) }) }
	draw()
	a.MethodListOpen = true
	a.RespCtxOpen = true
	draw()
	if !u.popupOpen {
		t.Fatal("setup: an open tab menu must count as a popup")
	}
	u.ActiveIdx = 1
	draw()
	draw()
	if u.popupOpen {
		t.Error("the popup backdrop stays after the tab with the open menu was left")
	}
	u.ActiveIdx = 0
	draw()
	if a.MethodListOpen || a.RespCtxOpen {
		t.Errorf("coming back to the tab its menus are open again (method=%v response=%v): they must close when the tab is left", a.MethodListOpen, a.RespCtxOpen)
	}
}
