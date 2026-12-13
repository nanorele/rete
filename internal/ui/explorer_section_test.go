package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"rete/internal/persist"
	explorerui "rete/internal/ui/explorer"
	"rete/internal/ui/settings"
	"rete/internal/ui/tabbar"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
)

func TestExplorerSectionIsRestoredOnStartup(t *testing.T) {
	cfg := isolateConfig(t)
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "state.json"), []byte(`{"sidebar_section":"explorer"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if persist.Load().SidebarSection != explorerui.ID {
		t.Fatalf("precondition: the saved section did not load")
	}
	rig := newUIRig(t, image.Pt(800, 600))
	persist.SetConfigOverride(cfg)
	rig.ui.loadState()
	if rig.ui.SidebarSection != explorerui.ID {
		t.Fatalf("section after restart = %q, want the Explorer the app was closed on", rig.ui.SidebarSection)
	}
	if got := rig.ui.buildStateSnapshot().SidebarSection; got != explorerui.ID {
		t.Fatalf("saved section = %q", got)
	}
}

func TestExplorerHidesTheRequestWorkspace(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.SidebarSection = explorerui.ID
	if u.requestsVisible() {
		t.Fatalf("the request workspace counts as visible under the Explorer")
	}
	if !u.explorerVisible() {
		t.Fatalf("the Explorer is not visible in its own section")
	}
	u.SettingsOpen = true
	if u.explorerVisible() {
		t.Fatalf("the Explorer counts as visible under the settings screen")
	}
	u.SettingsOpen = false
	u.SidebarSection = "requests"
	if u.explorerVisible() || u.explorerMenuOpen() {
		t.Fatalf("the Explorer counts as visible in another section")
	}
}

func TestExplorerShortcutsLeaveTheHiddenRequestTabAlone(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	tab := linkedTab(t, u, "hidden")
	u.ActiveIdx = 0
	u.SidebarSection = explorerui.ID
	rig.frame(func(gtx layout.Context) {
		for _, name := range []key.Name{"S", "W", "T", "N", "L", "R", "F", key.NameReturn} {
			u.contentShortcut(gtx, name)
		}
	})
	if got := tab.LinkedNode.Request.URL; got != "https://old.test" {
		t.Errorf("Ctrl+S saved a request tab that is not on screen")
	}
	if len(u.Tabs) != 1 || u.Tabs[0] != tab || u.closeConfirm.Open {
		t.Errorf("a shortcut acted on a request tab that is not on screen")
	}
	if tab.ReqSearch.Open || tab.RespSearch.Open {
		t.Errorf("Ctrl+F opened the search of a request tab that is not on screen")
	}
}

func TestExplorerShortcutsAreOnlyClaimedInTheExplorer(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	count := func() int { return len(u.contentKeyFilters()) }
	base := count()
	u.SidebarSection = explorerui.ID
	if got := count(); got != base+4 {
		t.Fatalf("filters in the Explorer = %d, want %d: Ctrl+T, Ctrl+N, Ctrl+L and Ctrl+R", got, base+4)
	}
	u.SettingsOpen = true
	if got := count(); got != base {
		t.Fatalf("the Explorer shortcuts stay claimed under the settings screen")
	}
}

func TestExplorerFrameLaysOutAndPlacesNothingWithoutAWindow(t *testing.T) {
	rig := newUIRig(t, image.Pt(1000, 700))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	settings.Apply(u.Theme, u.Settings)
	u.initDropzones()
	u.SidebarSection = explorerui.ID
	for i := 0; i < 3; i++ {
		rig.frame(func(gtx layout.Context) {
			u.layoutApp(gtx)
			u.endExplorerFrame()
		})
	}
	if len(u.Web.Profiles) != 1 {
		t.Fatalf("the Explorer did not create its first profile: %d", len(u.Web.Profiles))
	}
	u.Web.NewTab("https://example.com/")
	u.SettingsOpen = true
	rig.frame(func(gtx layout.Context) {
		u.layoutApp(gtx)
		u.endExplorerFrame()
	})
	u.Web.Close()
}
