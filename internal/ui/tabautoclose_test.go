package ui

import (
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/ui/collections"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/app"
)

type autoCloseFixture struct {
	ui                                                    *AppUI
	active, emptyOld, draftOld, cleanOld, dirtyOld, fresh *workspace.RequestTab
	pending                                               *workspace.RequestTab
}

func newAutoCloseFixture(t *testing.T) *autoCloseFixture {
	t.Helper()
	setupTestConfigDir(t)
	ui := NewAppUI()
	ui.Window = new(app.Window)
	col := colWithID("auto-close-col")
	mk := func(name string) *collections.CollectionNode {
		n := &collections.CollectionNode{Name: name, Request: &model.ParsedRequest{Name: name, Method: "GET", URL: "https://example.invalid/" + name}, Parent: col.Root, Collection: col}
		col.Root.Children = append(col.Root.Children, n)
		return n
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	f := &autoCloseFixture{ui: ui}
	f.active = workspace.NewRequestTab("active")
	f.active.LastActive = old
	f.emptyOld = workspace.NewRequestTab("empty")
	f.emptyOld.LastActive = old
	f.draftOld = workspace.NewRequestTab("draft")
	f.draftOld.URLInput.SetText("https://example.invalid/draft")
	f.draftOld.LastActive = old
	f.cleanOld = ui.newRequestTabFor(mk("clean"))
	f.cleanOld.LastActive = old
	f.dirtyOld = ui.newRequestTabFor(mk("dirty"))
	f.dirtyOld.URLInput.SetText("https://example.invalid/edited")
	f.dirtyOld.LastActive = old
	f.fresh = workspace.NewRequestTab("fresh")
	f.pending = workspace.NewRequestTab("pending")
	f.pending.PendingColID = "not-loaded-yet"
	f.pending.LastActive = old
	ui.Tabs = []*workspace.RequestTab{f.active, f.emptyOld, f.draftOld, f.cleanOld, f.dirtyOld, f.fresh, f.pending}
	ui.ActiveIdx = 0
	t.Cleanup(func() {
		for _, tab := range []*workspace.RequestTab{f.active, f.emptyOld, f.draftOld, f.cleanOld, f.dirtyOld, f.fresh, f.pending} {
			tab.CancelRequest()
			tab.MarkClosed()
		}
		waitBackgroundSaves(ui)
	})
	return f
}

func (f *autoCloseFixture) open(tab *workspace.RequestTab) bool {
	for _, t := range f.ui.Tabs {
		if t == tab {
			return true
		}
	}
	return false
}

func TestAutoCloseKeepsUnsavedByDefault(t *testing.T) {
	f := newAutoCloseFixture(t)
	f.ui.Settings.TabAutoClose = "2w"
	closed := f.ui.autoCloseTabs(time.Now())
	if len(closed) != 2 || f.open(f.emptyOld) || f.open(f.cleanOld) {
		t.Fatalf("closed %d tabs; empty open=%v clean open=%v", len(closed), f.open(f.emptyOld), f.open(f.cleanOld))
	}
	for name, tab := range map[string]*workspace.RequestTab{"active": f.active, "draft": f.draftOld, "dirty": f.dirtyOld, "fresh": f.fresh, "pending": f.pending} {
		if !f.open(tab) {
			t.Errorf("%s tab must stay open", name)
		}
	}
	if f.ui.Tabs[f.ui.ActiveIdx] != f.active {
		t.Error("the active tab stays active")
	}
	if !f.ui.saveNeeded {
		t.Error("closing tabs saves the state")
	}
}

func TestAutoCloseUnsavedWhenAllowed(t *testing.T) {
	f := newAutoCloseFixture(t)
	f.ui.Settings.TabAutoCloseUnsaved = true
	f.ui.autoCloseTabs(time.Now())
	if f.open(f.draftOld) || f.open(f.dirtyOld) {
		t.Error("unsaved tabs close when the setting allows it")
	}
	if !f.open(f.active) || !f.open(f.fresh) || !f.open(f.pending) {
		t.Error("active, recent and not yet linked tabs stay")
	}
}

func TestAutoCloseOffAndPeriod(t *testing.T) {
	f := newAutoCloseFixture(t)
	f.ui.Settings.TabAutoClose = "off"
	if len(f.ui.autoCloseTabs(time.Now())) != 0 || len(f.ui.Tabs) != 7 {
		t.Fatal("off closes nothing")
	}
	f.ui.Settings.TabAutoClose = "3m"
	if len(f.ui.autoCloseTabs(time.Now())) != 0 {
		t.Error("a 30-day-old tab survives a 3-month period")
	}
	f.ui.Settings.TabAutoClose = "1w"
	if len(f.ui.autoCloseTabs(time.Now())) != 2 {
		t.Error("a 1-week period closes the old saved tabs")
	}
}

func TestAutoCloseThrottleAndConfirm(t *testing.T) {
	f := newAutoCloseFixture(t)
	now := time.Now()
	f.ui.tabAutoCloseAt = now
	f.ui.maybeAutoCloseTabs(now.Add(time.Minute))
	if len(f.ui.Tabs) != 7 {
		t.Fatal("checks are throttled")
	}
	f.ui.closeConfirm.Open = true
	if len(f.ui.autoCloseTabs(now)) != 0 {
		t.Error("nothing closes while the close-confirm dialog is up")
	}
	f.ui.closeConfirm.Open = false
	f.ui.maybeAutoCloseTabs(now.Add(tabAutoCloseEvery + time.Second))
	if len(f.ui.Tabs) != 5 {
		t.Errorf("the throttled check runs again later, tabs=%d", len(f.ui.Tabs))
	}
}
