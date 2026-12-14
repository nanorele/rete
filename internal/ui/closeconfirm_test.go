package ui

import (
	"image"
	"testing"

	"rete/internal/model"
	"rete/internal/ui/collections"
	"rete/internal/ui/environments"
	"rete/internal/ui/modal"
	"rete/internal/ui/tabbar"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/layout"
)

func linkedTab(t *testing.T, u *AppUI, name string) *workspace.RequestTab {
	t.Helper()
	root := &collections.CollectionNode{Name: "col", IsFolder: true, Expanded: true}
	col := &collections.ParsedCollection{ID: "col-" + name, Name: "col", Root: root}
	node := &collections.CollectionNode{Name: name, Depth: 1, Request: &model.ParsedRequest{Name: name, Method: "GET", URL: "https://old.test", Headers: map[string]string{}}}
	root.Children = []*collections.CollectionNode{node}
	collections.AssignParents(root, nil, col)
	u.Collections = append(u.Collections, &collections.CollectionUI{Data: col})
	tab := workspace.NewRequestTab(name)
	tab.LinkedNode = node
	tab.URLInput.SetText("https://new.test")
	u.Tabs = append(u.Tabs, tab)
	return tab
}

func TestCloseDirtyTabAsksBeforeClosing(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	clean := workspace.NewRequestTab("clean")
	u.Tabs = append(u.Tabs, clean)
	dirty := linkedTab(t, u, "dirty")
	dirty.IsDirty = true
	u.ActiveIdx = 1

	u.requestCloseTab(0)
	if u.closeConfirm.Open {
		t.Fatal("closing a clean tab must not ask")
	}
	if len(u.Tabs) != 1 || u.Tabs[0] != dirty {
		t.Fatalf("clean tab not closed: %d", len(u.Tabs))
	}

	u.requestCloseTab(0)
	if !u.closeConfirm.Open {
		t.Fatal("closing a dirty linked tab must open the confirmation")
	}
	if len(u.Tabs) != 1 {
		t.Fatal("tab must stay open until confirmed")
	}
	msg, names := modal.CloseMessage(u.closeConfirm.Dirty)
	if msg != "Do you want to save the changes you made to dirty?" || names != nil {
		t.Errorf("message = %q %v", msg, names)
	}

	u.cancelCloseConfirm()
	if u.closeConfirm.Open || len(u.Tabs) != 1 {
		t.Fatal("cancel must keep the tab")
	}

	u.requestCloseTab(0)
	u.resolveCloseConfirm(false)
	if len(u.Tabs) != 0 {
		t.Fatalf("discard must close the tab: %d", len(u.Tabs))
	}
	if dirty.LinkedNode.Request.URL != "https://old.test" {
		t.Errorf("discard must not save, url = %q", dirty.LinkedNode.Request.URL)
	}
}

func TestCloseDirtyTabSaveWritesCollection(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	dirty := linkedTab(t, u, "dirty")
	dirty.IsDirty = true
	u.ActiveIdx = 0

	u.requestCloseTab(0)
	u.resolveCloseConfirm(true)
	if len(u.Tabs) != 0 {
		t.Fatalf("save must close the tab: %d", len(u.Tabs))
	}
	if got := dirty.LinkedNode.Request.URL; got != "https://new.test" {
		t.Errorf("save must write the tab into the collection, url = %q", got)
	}
	if _, ok := u.dirtyCollections["col-dirty"]; !ok {
		t.Error("saving must mark the collection dirty for flushing")
	}
}

func TestCloseOthersKeepsActiveAndAsksOnce(t *testing.T) {
	rig := newUIRig(t, image.Pt(800, 600))
	u := rig.ui
	u.TabBar = tabbar.NewStrip()
	keep := workspace.NewRequestTab("keep")
	u.Tabs = append(u.Tabs, keep)
	d1 := linkedTab(t, u, "one")
	d2 := linkedTab(t, u, "two")
	d1.IsDirty, d2.IsDirty = true, true
	clean := workspace.NewRequestTab("clean")
	u.Tabs = append(u.Tabs, clean)
	u.ActiveIdx = 0

	u.requestCloseTabs([]*workspace.RequestTab{d1, d2, clean})
	if !u.closeConfirm.Open || len(u.closeConfirm.Dirty) != 2 {
		t.Fatalf("expected one confirmation for two dirty tabs: open=%v dirty=%d", u.closeConfirm.Open, len(u.closeConfirm.Dirty))
	}
	msg, names := modal.CloseMessage(u.closeConfirm.Dirty)
	if msg != "Do you want to save the changes to the following 2 requests?" || len(names) != 2 {
		t.Errorf("message = %q %v", msg, names)
	}
	u.resolveCloseConfirm(false)
	if len(u.Tabs) != 1 || u.Tabs[0] != keep || u.ActiveIdx != 0 {
		t.Fatalf("close others must leave only the kept tab active: %d active=%d", len(u.Tabs), u.ActiveIdx)
	}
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

func review5EnvValue(env *environments.EnvironmentUI, name string) string {
	for _, v := range env.Data.Vars {
		if v.Key == name {
			return v.Value
		}
	}
	return ""
}

func TestReview5ClosingATabKeepsTheValueTypedInTheVarPopup(t *testing.T) {
	rig, env := review5EnvRig(t)
	u := rig.ui
	tab := workspace.NewRequestTab("req")
	tab.URLInput.SetText("https://example.test/{{token}}")
	u.Tabs = append(u.Tabs, tab, workspace.NewRequestTab("other"))
	u.ActiveIdx = 0

	review5TypeInVarPopup(u, tab, "new")
	u.requestCloseTab(0)
	if u.VarPopup.Open {
		t.Fatal("setup: closing the tab must close the popup")
	}
	if got := review5EnvValue(env, "token"); got != "new" {
		t.Fatalf("the value typed into the variable popup was dropped when the tab closed (token = %q); moving the mouse away would have saved it", got)
	}
}
