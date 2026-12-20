package ui

import (
	"strings"
	"testing"

	netui "rete/internal/ui/netlimit"
	netlim "rete/pkg/netlimit"
)

func mcpNetUI(t *testing.T, available bool) (*AppUI, *[]netlim.LimitSpec) {
	t.Helper()
	ui := mcpTabsUI(t, "first")
	var applied []netlim.LimitSpec
	prev := netui.LimitOps
	netui.LimitOps = netui.Ops{
		Apply:  func(_ *netlim.Manager, s netlim.LimitSpec) error { applied = append(applied, s); return nil },
		Pause:  func(*netlim.Manager) error { return nil },
		Resume: func(*netlim.Manager) error { return nil },
		Cancel: func(*netlim.Manager) error { return nil },
		ListProcs: func(*netlim.Manager) ([]netlim.ProcInfo, error) {
			return []netlim.ProcInfo{{PID: 7, Name: "stub.exe", Exe: `C:\stub\stub.exe`}}, nil
		},
		Caps:     func(*netlim.Manager) netlim.Caps { return netlim.Caps{Available: available} },
		Elevated: func() bool { return false },
	}
	t.Cleanup(func() {
		netui.LimitOps = prev
		ui.closeNetlimit()
	})
	return ui, &applied
}

func TestMCPNetLimitNotStarted(t *testing.T) {
	ui, _ := mcpNetUI(t, true)
	ui.closeNetlimit()
	ui.Net = netui.Section{}
	for _, tool := range []string{"netlimit_list_processes", "netlimit_configure", "netlimit_start", "netlimit_stop"} {
		if msg := toolErr(t, ui, tool, map[string]any{}); !strings.Contains(msg, "not running") {
			t.Errorf("%s = %s", tool, msg)
		}
	}
	if st := obj(mustTool(t, ui, "netlimit_status", nil)); st["state"] != "idle" || st["available"] != false {
		t.Errorf("status before init = %v", st)
	}
}

func TestMCPNetLimitFlow(t *testing.T) {
	ui, applied := mcpNetUI(t, true)
	procs := arr(mustTool(t, ui, "netlimit_list_processes", map[string]any{"filter": "STUB"}))
	if len(procs) != 1 || obj(procs[0])["pid"].(float64) != 7 {
		t.Fatalf("procs = %v", procs)
	}
	if len(arr(mustTool(t, ui, "netlimit_list_processes", map[string]any{"filter": "zzz"}))) != 0 {
		t.Error("filter")
	}
	st := obj(mustTool(t, ui, "netlimit_configure", map[string]any{"app": "stub", "in": 1.5, "unit": "mb", "show": true}))
	if st["scope"] != "app" || obj(obj(st["rates"])["in"])["value"] != "1.5" || ui.SidebarSection != "netlimit" {
		t.Fatalf("configure = %v", st)
	}
	toolErr(t, ui, "netlimit_configure", map[string]any{"unit": "tb", "in": 1})
	if len(*applied) != 0 {
		t.Fatal("configure does not apply")
	}
	mustTool(t, ui, "netlimit_start", map[string]any{"out": 64, "unit": "kb"})
	if len(*applied) != 1 || (*applied)[0].AppPID != 7 || (*applied)[0].InBps != 1536*1024 || (*applied)[0].OutBps != 64*1024 {
		t.Fatalf("applied = %+v", *applied)
	}
	if msg := toolErr(t, ui, "netlimit_pause", map[string]any{"paused": true}); !strings.Contains(msg, "no limit") {
		t.Errorf("pause idle = %s", msg)
	}
	mustTool(t, ui, "netlimit_stop", nil)
	mustTool(t, ui, "netlimit_configure", map[string]any{"scope": "system", "in": 0, "out": 0})
	if msg := toolErr(t, ui, "netlimit_start", nil); !strings.Contains(msg, "rate") {
		t.Errorf("no rates = %s", msg)
	}
}

func TestMCPNetLimitUnavailable(t *testing.T) {
	ui, applied := mcpNetUI(t, false)
	if msg := toolErr(t, ui, "netlimit_start", map[string]any{"total": 1}); !strings.Contains(msg, "not available") || len(*applied) != 0 {
		t.Errorf("unavailable = %s", msg)
	}
}
