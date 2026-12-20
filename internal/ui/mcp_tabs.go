package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"rete/internal/model"
	"rete/internal/ui/settings"
	"rete/internal/ui/sidebar"
	"rete/internal/ui/workspace"
	"rete/pkg/mcp"
)

const mcpTabBodyChars = 64 << 10

type mcpNewTabArgs struct {
	mcpRequestPatch
	Title    string `json:"title"`
	Activate *bool  `json:"activate"`
}

type mcpUpdateTabArgs struct {
	mcpRequestPatch
	Index int     `json:"index"`
	Title *string `json:"title"`
}

type mcpDuplicateTabArgs struct {
	Index    int   `json:"index"`
	Activate *bool `json:"activate"`
}

type mcpMoveTabArgs struct {
	From int `json:"from"`
	To   int `json:"to"`
}

type mcpCloseTabsArgs struct {
	Indices    []int `json:"indices"`
	OthersThan *int  `json:"others_than"`
	All        bool  `json:"all"`
	Discard    bool  `json:"discard"`
}

type mcpCloseInactiveArgs struct {
	InactiveDays   *float64 `json:"inactive_days"`
	IncludeUnsaved *bool    `json:"include_unsaved"`
	DryRun         bool     `json:"dry_run"`
}

type mcpSaveTabAsArgs struct {
	mcpNodeRef
	Index int    `json:"index"`
	Name  string `json:"name"`
	Pos   *int   `json:"position"`
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func (ui *AppUI) tabsChanged() {
	ui.saveState()
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) addTab(rt *workspace.RequestTab, at int, activate bool) int {
	ui.applySharedLayout(rt)
	at = min(max(at, 0), len(ui.Tabs))
	var active *workspace.RequestTab
	if ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
		active = ui.Tabs[ui.ActiveIdx]
	}
	ui.Tabs = slices.Insert(ui.Tabs, at, rt)
	if activate || active == nil {
		ui.ActiveIdx = at
		ui.SetSidebarSection("requests")
	} else {
		ui.ActiveIdx = slices.Index(ui.Tabs, active)
	}
	ui.tabsChanged()
	return at
}

func (ui *AppUI) tabAutoCloseTime(t *workspace.RequestTab, i int) (time.Time, bool) {
	after := ui.Settings.TabAutoCloseAfter()
	if after <= 0 || i == ui.ActiveIdx || t.LastActive.IsZero() || t.PendingColID != "" {
		return time.Time{}, false
	}
	if !ui.Settings.TabAutoCloseUnsaved && t.Unsaved() {
		return time.Time{}, false
	}
	return t.LastActive.Add(after), true
}

func (ui *AppUI) moveTab(from, to int) error {
	if from < 0 || from >= len(ui.Tabs) || to < 0 || to >= len(ui.Tabs) {
		return errors.New("tab index out of range")
	}
	if from == to {
		return nil
	}
	var active *workspace.RequestTab
	if ui.ActiveIdx >= 0 && ui.ActiveIdx < len(ui.Tabs) {
		active = ui.Tabs[ui.ActiveIdx]
	}
	t := ui.Tabs[from]
	ui.Tabs = slices.Delete(ui.Tabs, from, from+1)
	ui.Tabs = slices.Insert(ui.Tabs, to, t)
	if active != nil {
		ui.ActiveIdx = slices.Index(ui.Tabs, active)
	}
	ui.tabsChanged()
	return nil
}

func (ui *AppUI) tabsToClose(a mcpCloseTabsArgs) ([]*workspace.RequestTab, error) {
	var out []*workspace.RequestTab
	switch {
	case a.All:
		out = append(out, ui.Tabs...)
	case a.OthersThan != nil:
		keep, err := ui.tabAt(*a.OthersThan)
		if err != nil {
			return nil, err
		}
		for _, t := range ui.Tabs {
			if t != keep {
				out = append(out, t)
			}
		}
	case len(a.Indices) > 0:
		for _, i := range a.Indices {
			t, err := ui.tabAt(i)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	default:
		return nil, errors.New("give indices, others_than or all")
	}
	return out, nil
}

func (ui *AppUI) closedTabsResult(closed []*workspace.RequestTab, skipped []string) map[string]any {
	titles := make([]string, len(closed))
	for i, t := range closed {
		titles[i] = t.GetCleanTitle()
	}
	out := map[string]any{"closed": titles, "tabs": len(ui.Tabs), "active_tab": ui.ActiveIdx}
	if len(skipped) > 0 {
		out["kept_unsaved"] = skipped
	}
	return out
}

func (ui *AppUI) ensureOneTab() {
	if len(ui.Tabs) == 0 {
		ui.Tabs = append(ui.Tabs, workspace.NewRequestTab("New request"))
		ui.ActiveIdx = 0
	}
}

func (ui *AppUI) registerMCPTabEditTools(s *mcp.Server) {
	mcpTool(s, "new_tab", "Open a new, unsaved request tab filled with the given request settings (same fields as create_request). save_tab_as stores it in a collection later.",
		mcp.ObjectSchema(requestPatchProps(map[string]any{
			"title":    pStr(`Tab title, default "New request"`),
			"activate": pBool("Make it the active tab (default true)"),
		})), false, false,
		func(ctx context.Context, a mcpNewTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				method := settings.DefaultMethod
				if method == "" {
					method = "GET"
				}
				req := &model.ParsedRequest{Method: method, BodyType: model.BodyNone}
				if err := applyRequestPatch(req, a.mcpRequestPatch); err != nil {
					return nil, err
				}
				title := strings.TrimSpace(a.Title)
				if title == "" {
					title = "New request"
				}
				rt := workspace.NewRequestTab(title)
				ui.loadTabRequest(rt, req)
				i := ui.addTab(rt, len(ui.Tabs), boolOr(a.Activate, true))
				return ui.tabInfo(i, mcpTabBodyChars), nil
			})
		})

	mcpTool(s, "update_tab", "Edit the request in an open tab like typing in it: only the given fields change; lists (headers, params, cookies, form_data, urlencoded) are replaced as a whole. A tab linked to a saved request gets unsaved edits (save_tab stores them). title renames only unsaved tabs.",
		mcp.ObjectSchema(requestPatchProps(map[string]any{
			"index": pInt("Tab index"),
			"title": pStr("New title (tabs not linked to a saved request)"),
		}), "index"), false, false,
		func(ctx context.Context, a mcpUpdateTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				if t.ViewingExample() {
					return nil, errors.New("the tab shows a saved example; switch it back to the request first")
				}
				if a.Title != nil {
					if t.LinkedNode != nil {
						return nil, errors.New("the tab is linked to a saved request; rename it with rename_node")
					}
					if strings.TrimSpace(*a.Title) == "" {
						return nil, errors.New("title must not be empty")
					}
				}
				req := t.RequestModel()
				if err := applyRequestPatch(req, a.mcpRequestPatch); err != nil {
					return nil, err
				}
				ui.loadTabRequest(t, req)
				if a.Title != nil {
					t.Title = strings.TrimSpace(*a.Title)
				}
				t.LastActive = time.Now()
				t.RefreshDirty()
				ui.tabsChanged()
				return ui.tabInfo(a.Index, mcpTabBodyChars), nil
			})
		})

	mcpTool(s, "duplicate_tab", "Open a copy of a tab's request (including unsaved edits) as a new unsaved tab right after it.",
		mcp.ObjectSchema(map[string]any{
			"index":    pInt("Tab to copy"),
			"activate": pBool("Make the copy active (default true)"),
		}, "index"), false, false,
		func(ctx context.Context, a mcpDuplicateTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				rt := workspace.NewRequestTab(t.GetCleanTitle() + " copy")
				ui.loadTabRequest(rt, t.RequestModel())
				i := ui.addTab(rt, a.Index+1, boolOr(a.Activate, true))
				return ui.tabInfo(i, 0), nil
			})
		})

	mcpTool(s, "move_tab", "Move a tab to another position in the tab bar.",
		mcp.ObjectSchema(map[string]any{"from": pInt("Current index"), "to": pInt("New index")}, "from", "to"), false, false,
		func(ctx context.Context, a mcpMoveTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if err := ui.moveTab(a.From, a.To); err != nil {
					return nil, err
				}
				return ui.tabInfo(a.To, 0), nil
			})
		})

	mcpTool(s, "close_tabs", "Close several tabs: the given indices, every tab except others_than, or all. Tabs with unsaved edits are kept unless discard=true. One empty tab remains if everything is closed.",
		mcp.ObjectSchema(map[string]any{
			"indices":     pArr("Tab indices", map[string]any{"type": "integer"}),
			"others_than": pInt("Close every tab except this one"),
			"all":         pBool("Close every tab"),
			"discard":     pBool("Also close tabs with unsaved edits"),
		}), false, true,
		func(ctx context.Context, a mcpCloseTabsArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				tabs, err := ui.tabsToClose(a)
				if err != nil {
					return nil, err
				}
				var closing []*workspace.RequestTab
				var kept []string
				for _, t := range tabs {
					if !a.Discard && t.Unsaved() {
						kept = append(kept, t.GetCleanTitle())
						continue
					}
					closing = append(closing, t)
				}
				ui.closeTabsNow(closing)
				ui.ensureOneTab()
				ui.tabsChanged()
				return ui.closedTabsResult(closing, kept), nil
			})
		})

	mcpTool(s, "close_inactive_tabs", "Close tabs not used for a while, like the automatic tab auto-close (settings tab_auto_close / tab_auto_close_unsaved) but right now. The active tab and tabs with a running request stay. dry_run lists them without closing.",
		mcp.ObjectSchema(map[string]any{
			"inactive_days":   map[string]any{"type": "number", "description": "Unused for at least this many days; default the tab_auto_close setting"},
			"include_unsaved": pBool("Also close tabs with unsaved edits; default the tab_auto_close_unsaved setting"),
			"dry_run":         pBool("Only report what would close"),
		}), false, true,
		func(ctx context.Context, a mcpCloseInactiveArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				after := ui.Settings.TabAutoCloseAfter()
				if a.InactiveDays != nil {
					if *a.InactiveDays < 0 {
						return nil, errors.New("inactive_days must not be negative")
					}
					after = time.Duration(*a.InactiveDays * float64(24*time.Hour))
				}
				if after <= 0 && a.InactiveDays == nil {
					return nil, errors.New("tab auto-close is off; pass inactive_days")
				}
				tabs := ui.staleTabs(time.Now(), max(after, time.Nanosecond), boolOr(a.IncludeUnsaved, ui.Settings.TabAutoCloseUnsaved))
				if !a.DryRun {
					ui.closeTabsNow(tabs)
					ui.tabsChanged()
				}
				out := ui.closedTabsResult(tabs, nil)
				out["dry_run"] = a.DryRun
				return out, nil
			})
		})

	mcpTool(s, "save_tab_as", "Save an open tab as a new request in a collection or folder (path addresses the parent) and link the tab to it.",
		mcp.ObjectSchema(nodeRefProps(map[string]any{
			"index":    pInt("Tab index"),
			"name":     pStr("Request name; default the tab title"),
			"position": pInt("Position among siblings; default last"),
		}), "index", "collection_id"), false, false,
		func(ctx context.Context, a mcpSaveTabAsArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				parent, err := ui.resolveNode(a.mcpNodeRef)
				if err != nil {
					return nil, err
				}
				name := strings.TrimSpace(a.Name)
				if name == "" {
					name = t.GetCleanTitle()
				}
				req := t.RequestModel()
				req.Name = name
				req.Examples = nil
				n := sidebar.AddChild(ui.sidebarHost(), parent, name, false, req, intOr(a.Pos, -1))
				if n == nil {
					return nil, errors.New("the parent must be a collection or folder")
				}
				t.LinkedNode = n
				t.PendingColID, t.PendingNodePath = "", nil
				t.Title = name
				t.Examples = nil
				t.ExampleSel = -1
				t.RefreshDirty()
				ui.afterCollectionChange()
				out := ui.tabInfo(a.Index, 0)
				out["saved"] = ui.nodeResult(n)
				return out, nil
			})
		})

	mcpTool(s, "cancel_request", "Stop the request or WebSocket connection running in a tab.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Tab index")}, "index"), false, false,
		func(ctx context.Context, a mcpTabArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				was := t.Busy()
				t.CancelRequest()
				if t.Busy() && t.WS != nil {
					t.WSDisconnect()
				}
				if ui.Window != nil {
					ui.Window.Invalidate()
				}
				out := ui.tabInfo(a.Index, 0)
				out["cancelled"] = was
				return out, nil
			})
		})
}
