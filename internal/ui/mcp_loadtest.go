package ui

import (
	"context"
	"errors"
	"time"

	"rete/internal/ui/workspace"
	"rete/pkg/mcp"
)

type mcpRunVar struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type mcpLoadTestArgs struct {
	Index         int          `json:"index"`
	Mode          string       `json:"mode"`
	Iterations    *int         `json:"iterations"`
	DurationSec   *int         `json:"duration_sec"`
	DelayMs       *int         `json:"delay_ms"`
	Workers       *int         `json:"workers"`
	Variables     *[]mcpRunVar `json:"variables"`
	EnvironmentID *string      `json:"environment_id"`
	Wait          *bool        `json:"wait"`
	TimeoutMs     int          `json:"timeout_ms"`
}

func msf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func loadTestView(i int, st workspace.RunStats) map[string]any {
	mode := "iterations"
	if st.ByDuration {
		mode = "duration"
	}
	vars := []map[string]any{}
	for _, v := range st.Variables {
		vars = append(vars, map[string]any{"name": v.Name, "values": v.Values})
	}
	out := map[string]any{
		"index": i, "started": st.Started, "running": st.Running,
		"config": map[string]any{
			"mode": mode, "iterations": st.Iterations, "duration_sec": st.DurationSec,
			"delay_ms": st.DelayMs, "workers": st.Workers, "variables": vars,
		},
	}
	if st.Error != "" {
		out["error"] = st.Error
	}
	if !st.Started {
		return out
	}
	statuses := []map[string]any{}
	for _, s := range st.Statuses {
		statuses = append(statuses, map[string]any{
			"status": s.Code, "count": s.Count, "avg_ms": msf(s.Avg), "min_ms": msf(s.Min), "max_ms": msf(s.Max),
		})
	}
	out["stopped"] = st.Stopped
	out["completed"] = st.Completed
	out["succeeded"] = st.Success
	out["failed"] = st.Failed
	out["elapsed_ms"] = st.Elapsed.Milliseconds()
	if st.Planned > 0 {
		out["planned"] = st.Planned
	}
	if st.Completed > 0 {
		out["latency_ms"] = map[string]float64{
			"min": msf(st.Min), "avg": msf(st.Avg), "max": msf(st.Max),
			"p50": msf(st.P50), "p90": msf(st.P90), "p99": msf(st.P99),
		}
		if sec := st.Elapsed.Seconds(); sec > 0 {
			out["requests_per_sec"] = float64(st.Completed) / sec
		}
	}
	out["statuses"] = statuses
	return out
}

func (a mcpLoadTestArgs) config() (workspace.RunConfig, error) {
	c := workspace.RunConfig{Iterations: a.Iterations, DurationSec: a.DurationSec, DelayMs: a.DelayMs, Workers: a.Workers}
	switch a.Mode {
	case "":
		if a.DurationSec != nil && a.Iterations == nil {
			c.ByDuration = ptr(true)
		} else if a.Iterations != nil && a.DurationSec == nil {
			c.ByDuration = ptr(false)
		}
	case "iterations":
		c.ByDuration = ptr(false)
	case "duration":
		c.ByDuration = ptr(true)
	default:
		return c, errors.New("mode must be iterations or duration")
	}
	if a.Variables != nil {
		vars := make([]workspace.RunVar, len(*a.Variables))
		for i, v := range *a.Variables {
			vars[i] = workspace.RunVar{Name: v.Name, Values: v.Values}
		}
		c.Variables = &vars
	}
	return c, nil
}

func (ui *AppUI) registerMCPLoadTestTools(s *mcp.Server) {
	mcpTool(s, "run_load_test", "Run the tab's request many times (the Multiple mode): a number of iterations or for a duration, with parallel workers, a delay between requests per worker and per-iteration variables (values cycle). Waits for the result unless wait=false; returns counts, latency percentiles and status codes.",
		mcp.ObjectSchema(map[string]any{
			"index":          pInt("Tab index"),
			"mode":           pEnum("Default: from the given iterations/duration_sec, else the tab's setting", "iterations", "duration"),
			"iterations":     pInt("Requests to send in iterations mode"),
			"duration_sec":   pInt("Seconds to run in duration mode"),
			"delay_ms":       pInt("Pause after each request per worker"),
			"workers":        pInt("Parallel workers; each keeps its own connection, so tens of thousands need a few GB of memory"),
			"variables":      pArr("Per-iteration {{variables}}; iteration i uses values[i % len]; values must not be empty or contain commas", pObj("", map[string]any{"name": pStr(""), "values": pArr("", map[string]any{"type": "string"})})),
			"environment_id": pStr(`Environment id or name; "" for none; default the active one`),
			"wait":           pBool("Wait until the run ends (default true)"),
			"timeout_ms":     pInt("Longest wait, default 120000; the run keeps going after it"),
		}, "index"), false, false,
		func(ctx context.Context, a mcpLoadTestArgs) (any, error) {
			cfg, err := a.config()
			if err != nil {
				return nil, err
			}
			v, err := ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				env, err := ui.execEnv(a.EnvironmentID, nil)
				if err != nil {
					return nil, err
				}
				if err := t.ConfigureRun(cfg); err != nil {
					return nil, err
				}
				t.StartRun(ui.rootCtx, ui.Window, env)
				t.LastActive = time.Now()
				ui.tabsChanged()
				return t, nil
			})
			if err != nil {
				return nil, err
			}
			t := v.(*workspace.RequestTab)
			wait := 120 * time.Second
			if a.TimeoutMs > 0 {
				wait = time.Duration(a.TimeoutMs) * time.Millisecond
			}
			deadline := time.Now().Add(wait)
			for {
				res, err := ui.onUI(ctx, func() (any, error) {
					i := ui.tabIndexOf(t)
					if i < 0 {
						return nil, errors.New("the tab was closed")
					}
					st := t.RunStats()
					if !boolOr(a.Wait, true) || !st.Running || !time.Now().Before(deadline) {
						return loadTestView(i, st), nil
					}
					return nil, nil
				})
				if err != nil || res != nil {
					return res, err
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(mcpPollEvery):
				}
			}
		})

	mcpTool(s, "get_load_test", "Current settings and results of a tab's load test (Multiple mode).",
		mcp.ObjectSchema(map[string]any{"index": pInt("Tab index")}, "index"), true, false,
		func(ctx context.Context, a mcpLoadTestArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				return loadTestView(a.Index, t.RunStats()), nil
			})
		})

	mcpTool(s, "stop_load_test", "Stop a running load test; results so far stay.",
		mcp.ObjectSchema(map[string]any{"index": pInt("Tab index")}, "index"), false, false,
		func(ctx context.Context, a mcpLoadTestArgs) (any, error) {
			return ui.onUI(ctx, func() (any, error) {
				t, err := ui.tabAt(a.Index)
				if err != nil {
					return nil, err
				}
				was := t.StopRun()
				out := loadTestView(a.Index, t.RunStats())
				out["was_running"] = was
				return out, nil
			})
		})
}
