package ui

import (
	"time"

	"rete/internal/ui/workspace"
)

const tabAutoCloseEvery = 5 * time.Minute

func (ui *AppUI) staleTabs(now time.Time, after time.Duration, unsaved bool) []*workspace.RequestTab {
	if after <= 0 {
		return nil
	}
	var out []*workspace.RequestTab
	for i, t := range ui.Tabs {
		if i == ui.ActiveIdx || t.PendingColID != "" || t.Busy() {
			continue
		}
		if t.LastActive.IsZero() || now.Sub(t.LastActive) < after {
			continue
		}
		if !unsaved && t.Unsaved() {
			continue
		}
		out = append(out, t)
	}
	return out
}

func (ui *AppUI) autoCloseTabs(now time.Time) []*workspace.RequestTab {
	ui.tabAutoCloseAt = now
	if ui.closeConfirm.Open {
		return nil
	}
	tabs := ui.staleTabs(now, ui.Settings.TabAutoCloseAfter(), ui.Settings.TabAutoCloseUnsaved)
	if len(tabs) == 0 {
		return nil
	}
	ui.closeTabsNow(tabs)
	ui.saveState()
	return tabs
}

func (ui *AppUI) maybeAutoCloseTabs(now time.Time) {
	if now.Sub(ui.tabAutoCloseAt) >= tabAutoCloseEvery {
		ui.autoCloseTabs(now)
	}
}
