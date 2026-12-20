package ui

import (
	"context"
	"errors"
	"strings"

	explorerui "rete/internal/ui/explorer"
	"rete/pkg/har"
	"rete/pkg/mcp"
)

type mcpBrowserArgs struct {
	Profile string `json:"profile"`
	URL     string `json:"url"`
	NewTab  *bool  `json:"new_tab"`
	Index   int    `json:"index"`
	Action  string `json:"action"`
	On      bool   `json:"on"`
	Show    *bool  `json:"show"`
}

type mcpBrowserReqArgs struct {
	mcpHARListArgs
	Profile      string `json:"profile"`
	Index        int    `json:"index"`
	MaxBodyBytes int    `json:"max_body_bytes"`
}

type mcpBrowserExportArgs struct {
	Profile string `json:"profile"`
	Path    string `json:"path"`
	Entries []int  `json:"entries"`
}

func (ui *AppUI) browser() *explorerui.Section {
	if !ui.Web.Loaded() {
		ui.Web.Ensure(ui.explorerHost())
	}
	return &ui.Web
}

func (ui *AppUI) showBrowser(show *bool) {
	if !boolOr(show, true) {
		return
	}
	if ui.SettingsOpen {
		ui.toggleSettings()
	}
	ui.SetSidebarSection(explorerui.ID)
	ui.saveState()
}

func (ui *AppUI) browserState() map[string]any {
	b := ui.browser()
	return map[string]any{
		"profiles":           b.ProfileInfos(),
		"tabs":               b.TabInfos(),
		"active_tab":         b.Active,
		"network_panel_open": b.NetOpen,
		"section_shown":      ui.SidebarSection == explorerui.ID,
	}
}

func (ui *AppUI) browserLog(ref string) (*har.HAR, error) {
	b := ui.browser()
	id, err := b.ProfileByRef(ref)
	if err != nil {
		return nil, err
	}
	return b.Requests(id)
}

func browserProfileProp() map[string]any {
	return pStr("Profile id or name; default the active tab's profile")
}

func (ui *AppUI) registerMCPBrowserTools(s *mcp.Server) {
	mcpTool(s, "browser_status", "State of the built-in browser (Browser section): profiles (engine, proxy, running, request recording) and open browser tabs (URL, title, loading).",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) { return ui.browserState(), nil })
		})

	mcpTool(s, "browser_open", "Open a URL (or search text) in the built-in browser: in a new tab of the profile, or in the active tab with new_tab=false. The Browser section is shown so the page can load.",
		mcp.ObjectSchema(map[string]any{
			"url":     pStr("Address or search text; empty opens a blank tab"),
			"profile": browserProfileProp(),
			"new_tab": pBool("Open a new tab (default true)"),
			"show":    pBool("Switch to the Browser section (default true)"),
		}), false, false,
		func(ctx context.Context, a mcpBrowserArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				b := ui.browser()
				id, err := b.ProfileByRef(a.Profile)
				if err != nil {
					return nil, err
				}
				i, err := b.Open(id, a.URL, boolOr(a.NewTab, true))
				if err != nil {
					return nil, err
				}
				ui.showBrowser(a.Show)
				ui.Window.Invalidate()
				out := ui.browserState()
				out["tab"] = i
				return out, nil
			})
		})

	mcpTool(s, "browser_navigate", "Load another address in an open browser tab.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Browser tab index"), "url": pStr("Address or search text"), "show": pBool("Switch to the Browser section (default true)")}, "index", "url"), false, false,
		func(ctx context.Context, a mcpBrowserArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if strings.TrimSpace(a.URL) == "" {
					return nil, errors.New("url must not be empty")
				}
				if err := ui.browser().Navigate(a.Index, a.URL); err != nil {
					return nil, err
				}
				ui.showBrowser(a.Show)
				ui.Window.Invalidate()
				return ui.browserState(), nil
			})
		})

	mcpTool(s, "browser_tab_action", "Act on a browser tab: back, forward, reload, stop (loading), activate or close.",
		mcp.ObjectSchema(map[string]any{
			"index":  pInt("Browser tab index"),
			"action": pEnum("", "back", "forward", "reload", "stop", "activate", "close"),
		}, "index", "action"), false, false,
		func(ctx context.Context, a mcpBrowserArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if err := ui.browser().TabAction(a.Index, a.Action); err != nil {
					return nil, err
				}
				ui.Window.Invalidate()
				return ui.browserState(), nil
			})
		})

	mcpTool(s, "browser_set_recording", "Turn recording of a profile's network requests on or off, and optionally show the network panel.",
		mcp.ObjectSchema(map[string]any{"profile": browserProfileProp(), "on": pBool(""), "show": pBool("Open the network panel")}, "on"), false, false,
		func(ctx context.Context, a mcpBrowserArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				b := ui.browser()
				id, err := b.ProfileByRef(a.Profile)
				if err != nil {
					return nil, err
				}
				if err := b.SetRecording(id, a.On); err != nil {
					return nil, err
				}
				if a.Show != nil {
					b.SetNetOpen(*a.Show)
				}
				ui.Window.Invalidate()
				return ui.browserState(), nil
			})
		})

	mcpTool(s, "browser_list_requests", "List network requests the built-in browser recorded for a profile (index, method, URL, status, MIME type, size, time). Indices shift when old requests are trimmed or cleared.",
		mcp.ObjectSchema(map[string]any{
			"profile": browserProfileProp(),
			"filter":  pStr("Text filter on URL, method, status and MIME type"),
			"offset":  pInt(""),
			"limit":   pInt("Default 100"),
		}), true, false,
		func(ctx context.Context, a mcpBrowserReqArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				doc, err := ui.browserLog(a.Profile)
				if err != nil {
					return nil, err
				}
				idx := make([]int, len(doc.Entries))
				for i := range idx {
					idx[i] = i
				}
				return harEntryRows(doc, idx, a.mcpHARListArgs), nil
			})
		})

	mcpTool(s, "browser_get_request", "Get one recorded browser request with headers, bodies and WebSocket messages.",
		mcp.ObjectSchema(map[string]any{"profile": browserProfileProp(), "index": pInt("Request index"), "max_body_bytes": pInt("Default 1 MiB, max 32 MiB")}, "index"), true, false,
		func(ctx context.Context, a mcpBrowserReqArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				doc, err := ui.browserLog(a.Profile)
				if err != nil {
					return nil, err
				}
				if a.Index < 0 || a.Index >= len(doc.Entries) {
					return nil, errors.New("request index out of range")
				}
				return harEntryDetail(a.Index, &doc.Entries[a.Index], a.MaxBodyBytes), nil
			})
		})

	mcpTool(s, "browser_open_request", "Open a recorded browser request as a new request tab to edit, resend or save it.",
		mcp.ObjectSchema(map[string]any{"profile": browserProfileProp(), "index": pInt("Request index")}, "index"), false, false,
		func(ctx context.Context, a mcpBrowserReqArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				doc, err := ui.browserLog(a.Profile)
				if err != nil {
					return nil, err
				}
				if a.Index < 0 || a.Index >= len(doc.Entries) {
					return nil, errors.New("request index out of range")
				}
				ui.harOpenEntry(&doc.Entries[a.Index])
				return ui.tabInfo(ui.ActiveIdx, mcpTabBodyChars), nil
			})
		})

	mcpTool(s, "browser_clear_requests", "Delete every request recorded for a profile.",
		mcp.ObjectSchema(map[string]any{"profile": browserProfileProp()}), false, true,
		func(ctx context.Context, a mcpBrowserArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				b := ui.browser()
				id, err := b.ProfileByRef(a.Profile)
				if err != nil {
					return nil, err
				}
				if err := b.ClearRequests(id); err != nil {
					return nil, err
				}
				return ui.browserState(), nil
			})
		})

	mcpTool(s, "browser_export_har", "Save a profile's recorded requests as a HAR file (optionally only the given indices); har_load opens it in the HAR viewer.",
		mcp.ObjectSchema(map[string]any{
			"profile": browserProfileProp(),
			"path":    pStr("HAR file to write"),
			"entries": pArr("Request indices; default all", map[string]any{"type": "integer"}),
		}, "path"), false, true,
		func(ctx context.Context, a mcpBrowserExportArgs) (any, error) {
			if strings.TrimSpace(a.Path) == "" {
				return nil, errors.New("path must not be empty")
			}
			v, err := ui.onUI(ctx, func() (any, error) { return ui.browserLog(a.Profile) })
			if err != nil {
				return nil, err
			}
			return writeHARExport(mcpHARExportArgs{HARPath: a.Path, Entries: a.Entries}, v.(*har.HAR), nil)
		})
}
