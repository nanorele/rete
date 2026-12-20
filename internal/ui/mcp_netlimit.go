package ui

import (
	"context"
	"strings"

	netui "rete/internal/ui/netlimit"
	"rete/pkg/mcp"
	netlim "rete/pkg/netlimit"
)

type mcpNetLimitArgs struct {
	Scope string   `json:"scope"`
	App   string   `json:"app"`
	PID   int32    `json:"pid"`
	In    *float64 `json:"in"`
	Out   *float64 `json:"out"`
	Total *float64 `json:"total"`
	Unit  string   `json:"unit"`
	Show  *bool    `json:"show"`
}

func (a mcpNetLimitArgs) request() netui.LimitRequest {
	rate := func(v *float64) *netui.Rate {
		if v == nil {
			return nil
		}
		return &netui.Rate{Value: *v, Unit: a.Unit}
	}
	return netui.LimitRequest{Scope: a.Scope, App: a.App, PID: a.PID, In: rate(a.In), Out: rate(a.Out), Total: rate(a.Total)}
}

func netLimitProps() map[string]any {
	return map[string]any{
		"scope": pEnum("Limit the whole system or one application", "system", "app"),
		"app":   pStr("Application to limit: process name (e.g. firefox) or full exe path; implies scope app"),
		"pid":   pInt("Process id instead of app"),
		"in":    map[string]any{"type": "number", "description": "Download limit in unit; 0 removes it"},
		"out":   map[string]any{"type": "number", "description": "Upload limit in unit; 0 removes it"},
		"total": map[string]any{"type": "number", "description": "Combined limit in unit; 0 removes it"},
		"unit":  pEnum("Unit of the given rates per second (base 1024); default the unit set in the app", netui.UnitNames...),
		"show":  pBool("Switch to the network limiter section"),
	}
}

func (ui *AppUI) netStatus() netui.Status {
	ui.wireNetTitlebar()
	return ui.Net.Info()
}

func (ui *AppUI) netChanged(show *bool) {
	if boolOr(show, false) {
		if ui.SettingsOpen {
			ui.toggleSettings()
		}
		ui.SetSidebarSection("netlimit")
		ui.saveState()
	}
	if ui.Window != nil {
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) netOp(ctx context.Context, op func() error) (any, error) {
	if err := op(); err != nil {
		return nil, err
	}
	out, err := ui.onUI(ctx, func() (any, error) {
		ui.netChanged(nil)
		return ui.netStatus(), nil
	})
	if err != nil {
		return map[string]any{"applied": true, "status_unavailable": err.Error()}, nil
	}
	return out, nil
}

func (ui *AppUI) registerMCPNetLimitTools(s *mcp.Server) {
	mcpTool(s, "netlimit_status", "State of the network bandwidth limiter (Network section): whether it is available on this system, active/paused/idle, the configured scope, application and rates, and current traffic speed.",
		mcp.ObjectSchema(nil), true, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.onUI(ctx, func() (any, error) { return ui.netStatus(), nil })
		})

	mcpTool(s, "netlimit_list_processes", "List running applications that can be limited (pid, name, exe path).",
		mcp.ObjectSchema(map[string]any{"filter": pStr("Only names or paths containing this text")}), true, false,
		func(ctx context.Context, a struct {
			Filter string `json:"filter"`
		}) (any, error) {
			v, err := ui.onUI(ctx, func() (any, error) { return ui.Net.Manager() != nil, nil })
			if err != nil {
				return nil, err
			}
			if !v.(bool) {
				return nil, netui.ErrNotStarted
			}
			procs, err := ui.Net.ListProcesses()
			if err != nil {
				return nil, err
			}
			f := strings.ToLower(strings.TrimSpace(a.Filter))
			out := []map[string]any{}
			for _, p := range procs {
				if f == "" || strings.Contains(strings.ToLower(p.Name), f) || strings.Contains(strings.ToLower(p.Exe), f) {
					out = append(out, map[string]any{"pid": p.PID, "name": p.Name, "exe": p.Exe})
				}
			}
			return out, nil
		})

	mcpTool(s, "netlimit_configure", "Set the limiter's scope, application and rates like the form in the Network section, without starting it. Only given fields change.",
		mcp.ObjectSchema(netLimitProps()), false, false,
		func(ctx context.Context, a mcpNetLimitArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				if ui.Net.Manager() == nil {
					return nil, netui.ErrNotStarted
				}
				if err := ui.Net.Configure(a.request()); err != nil {
					return nil, err
				}
				ui.netChanged(a.Show)
				return ui.netStatus(), nil
			})
		})

	mcpTool(s, "netlimit_start", "Start limiting bandwidth (system-wide or for one application) with the configured rates; given fields are set first like netlimit_configure. Applying a new limit replaces the active one. Needs the limiter to be available (on Windows the WinDivert driver and administrator rights).",
		mcp.ObjectSchema(netLimitProps()), false, true,
		func(ctx context.Context, a mcpNetLimitArgs) (any, error) {
			v, err := ui.onUI(ctx, func() (any, error) {
				if ui.Net.Manager() == nil {
					return nil, netui.ErrNotStarted
				}
				if err := ui.Net.Configure(a.request()); err != nil {
					return nil, err
				}
				spec, err := ui.Net.PrepareStart()
				if err != nil {
					return nil, err
				}
				ui.netChanged(a.Show)
				return spec, nil
			})
			if err != nil {
				return nil, err
			}
			return ui.netOp(ctx, func() error { return ui.Net.Apply(v.(netlim.LimitSpec)) })
		})

	mcpTool(s, "netlimit_pause", "Pause (paused=true) or resume (paused=false) the active bandwidth limit.",
		mcp.ObjectSchema(map[string]any{"paused": pBool("")}, "paused"), false, false,
		func(ctx context.Context, a struct {
			Paused bool `json:"paused"`
		}) (any, error) {
			return ui.netOp(ctx, func() error { return ui.Net.SetPaused(a.Paused) })
		})

	mcpTool(s, "netlimit_stop", "Remove the active bandwidth limit.",
		mcp.ObjectSchema(nil), false, false,
		func(ctx context.Context, _ struct{}) (any, error) {
			return ui.netOp(ctx, ui.Net.Cancel)
		})
}
