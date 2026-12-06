package ui

import (
	"image"
	"testing"

	"rete/internal/ui/tabbar"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
)

func press(rig *uiRig, name key.Name, mods key.Modifiers) {
	rig.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
}

func TestCloseConfirmAnswersEscapeAndEnter(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	tab := linkedTab(t, u, "dirty")
	tab.IsDirty = true
	u.ActiveIdx = 0
	draw := func() {
		rig.frame(func(gtx layout.Context) { u.layoutCloseConfirm(gtx) })
	}

	u.requestCloseTab(0)
	if !u.closeConfirm.Open {
		t.Fatal("setup: the confirmation did not open")
	}
	draw()
	draw()
	press(rig, key.NameEscape, 0)
	draw()
	if u.closeConfirm.Open {
		t.Fatal("Escape must cancel the confirmation")
	}
	if len(u.Tabs) != 1 || u.Tabs[0] != tab {
		t.Fatal("Escape must keep the tab open")
	}

	u.requestCloseTab(0)
	draw()
	draw()
	press(rig, key.NameReturn, 0)
	draw()
	if u.closeConfirm.Open {
		t.Fatal("Enter must confirm (Save)")
	}
	if got := tab.LinkedNode.Request.URL; got != "https://new.test" {
		t.Fatalf("Enter must save the request before closing, URL in the collection is %q", got)
	}
}

func TestCloseAsksEvenWhenTheDirtyFlagIsStale(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	tab := linkedTab(t, u, "typed")
	tab.IsDirty = false
	u.ActiveIdx = 0
	u.requestCloseTab(0)
	if !u.closeConfirm.Open {
		t.Fatal("a tab whose content differs from the collection was closed without asking (dirty flag not refreshed yet)")
	}
}

func TestClosingATabClosesItsContextMenu(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	u.Tabs = append(u.Tabs, workspace.NewRequestTab("a"), workspace.NewRequestTab("b"), workspace.NewRequestTab("c"))
	u.TabBar.TabCtxMenuOpen = true
	u.TabBar.TabCtxMenuIdx = 1
	u.requestCloseTab(0)
	if u.TabBar.TabCtxMenuOpen {
		t.Fatal("the tab menu stayed open with an index that now points at another tab")
	}
}

func TestShortcutsLeaveTheHiddenRequestTabAlone(t *testing.T) {
	for _, section := range []string{"flows", "mitm", "har", "netlimit"} {
		rig := newUIRig(t, image.Pt(800, 600))
		u := rig.ui
		u.TabBar = tabbar.NewStrip()
		tab := linkedTab(t, u, "hidden")
		u.ActiveIdx = 0
		u.SidebarSection = section
		rig.frame(func(gtx layout.Context) {
			u.contentShortcut(gtx, "S")
			u.contentShortcut(gtx, "W")
		})
		if got := tab.LinkedNode.Request.URL; got != "https://old.test" {
			t.Errorf("%s: Ctrl+S saved a request tab that is not on screen", section)
		}
		if len(u.Tabs) != 1 || u.Tabs[0] != tab || u.closeConfirm.Open {
			t.Errorf("%s: Ctrl+W acted on a request tab that is not on screen", section)
		}
	}
}

func TestShortcutsAreInertUnderTheCloseConfirmation(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	tab := linkedTab(t, u, "dirty")
	tab.IsDirty = true
	u.ActiveIdx = 0
	u.requestCloseTab(0)
	rig.frame(func(gtx layout.Context) { u.handleContentKeys(gtx) })
	press(rig, "S", key.ModShortcut)
	rig.frame(func(gtx layout.Context) { u.handleContentKeys(gtx) })
	if got := tab.LinkedNode.Request.URL; got != "https://old.test" {
		t.Fatal("Ctrl+S acted behind the open confirmation")
	}
	if !u.closeConfirm.Open {
		t.Fatal("the confirmation must stay open")
	}
}

func TestCloseConfirmListsAtMostAFewNames(t *testing.T) {
	var dirty []*workspace.RequestTab
	for i := 0; i < 40; i++ {
		dirty = append(dirty, workspace.NewRequestTab("req"))
	}
	_, names := closeConfirmMessage(dirty)
	if len(names) > 9 {
		t.Fatalf("%d names listed: the list pushes the Save / Don't Save / Cancel buttons out of the dialog", len(names))
	}
	if last := names[len(names)-1]; last != "…and 32 more" {
		t.Fatalf("the tail must be summarised, got %q", last)
	}
}

func TestClosingTheActiveTabRevealsTheNextTabInTheTree(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	first := linkedTab(t, u, "first")
	first.SaveToCollection()
	second := linkedTab(t, u, "second")
	second.SaveToCollection()
	first.LinkedNode.Collection.Root.Expanded = false
	u.ActiveIdx = 1
	u.requestCloseTab(1)
	if len(u.Tabs) != 1 || u.Tabs[0] != first {
		t.Fatalf("setup: tabs=%d", len(u.Tabs))
	}
	if !first.LinkedNode.Collection.Root.Expanded {
		t.Fatal("the tab that became active is highlighted in a collapsed folder: its row stays hidden")
	}
}

func TestCloseOthersCancelKeepsTheActiveTab(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	a := workspace.NewRequestTab("a")
	u.Tabs = append(u.Tabs, a)
	dirty := linkedTab(t, u, "dirty")
	c := workspace.NewRequestTab("c")
	u.Tabs = append(u.Tabs, c)
	dirty.IsDirty = true
	u.ActiveIdx = 0
	u.TabBar.TabCtxMenuOpen = true
	u.TabBar.TabCtxMenuIdx = 2
	u.TabCtxCloseOthers.Click()
	rig.frame(func(gtx layout.Context) { u.layoutApp(gtx) })
	if !u.closeConfirm.Open {
		t.Fatal("setup: closing a dirty tab must ask")
	}
	u.cancelCloseConfirm()
	if u.ActiveIdx != 0 {
		t.Fatalf("Cancel switched the active tab to %d", u.ActiveIdx)
	}
}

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
