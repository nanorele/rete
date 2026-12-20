package netlimit

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"rete/internal/persist"
	netlim "rete/pkg/netlimit"
)

type fakeOps struct {
	applied []netlim.LimitSpec
	calls   []string
	fail    error
}

func stubOps(t *testing.T, available bool, procs []netlim.ProcInfo) *fakeOps {
	t.Helper()
	f := &fakeOps{}
	prev := LimitOps
	t.Cleanup(func() { LimitOps = prev })
	LimitOps = Ops{
		Apply: func(_ *netlim.Manager, s netlim.LimitSpec) error {
			f.applied = append(f.applied, s)
			return f.fail
		},
		Pause:     func(*netlim.Manager) error { f.calls = append(f.calls, "pause"); return f.fail },
		Resume:    func(*netlim.Manager) error { f.calls = append(f.calls, "resume"); return f.fail },
		Cancel:    func(*netlim.Manager) error { f.calls = append(f.calls, "cancel"); return f.fail },
		ListProcs: func(*netlim.Manager) ([]netlim.ProcInfo, error) { return procs, f.fail },
		Caps: func(*netlim.Manager) netlim.Caps {
			return netlim.Caps{Available: available, AppLimit: true, Note: "stub"}
		},
		Elevated: func() bool { return true },
	}
	return f
}

func apiSection(t *testing.T) *Section {
	t.Helper()
	setupTestConfigDir(t)
	s := new(Section)
	s.Init()
	t.Cleanup(s.Close)
	return s
}

var stubProcs = []netlim.ProcInfo{
	{PID: 10, Name: "alpha.exe", Exe: `C:\stub\alpha.exe`},
	{PID: 11, Name: "beta.exe", Exe: `C:\stub\beta.exe`},
	{PID: 12, Name: "beta.exe", Exe: `C:\other\beta.exe`},
	{PID: 13, Name: "gamma", Exe: "/stub/gamma"},
	{PID: 14, Name: "gamma", Exe: "/stub/gamma"},
}

func TestAPIConfigureAndInfo(t *testing.T) {
	f := stubOps(t, true, stubProcs)
	s := apiSection(t)
	mb := func(v float64) *Rate { return &Rate{Value: v, Unit: "MB/s"} }
	if err := s.Configure(LimitRequest{Scope: "nope"}); err == nil {
		t.Error("bad scope")
	}
	if err := s.Configure(LimitRequest{In: &Rate{Value: 1, Unit: "tb"}}); err == nil {
		t.Error("bad unit")
	}
	if err := s.Configure(LimitRequest{In: &Rate{Value: -1}}); err == nil {
		t.Error("negative rate")
	}
	for app, want := range map[string]error{"beta": ErrAppAmbiguous, "missing": ErrAppNotFound} {
		if err := s.Configure(LimitRequest{App: app}); !errors.Is(err, want) {
			t.Errorf("app %q = %v", app, err)
		}
	}
	if err := s.Configure(LimitRequest{PID: 99}); !errors.Is(err, ErrAppNotFound) {
		t.Errorf("pid = %v", err)
	}
	if err := s.Configure(LimitRequest{App: "gamma"}); err != nil {
		t.Errorf("same exe twice is not ambiguous: %v", err)
	}
	if err := s.Configure(LimitRequest{App: "alpha", In: mb(2.5), Total: &Rate{Value: 100, Unit: "kb"}}); err != nil {
		t.Fatal(err)
	}
	info := s.Info()
	if info.Scope != "app" || info.App == nil || info.App.PID != 10 || info.Rates["in"] != (RateView{"2.5", "mb"}) || info.Rates["total"] != (RateView{"100", "kb"}) {
		t.Fatalf("info = %+v", info)
	}
	if !info.Available || info.Note != "stub" || info.State != "idle" || !info.Elevated {
		t.Errorf("caps = %+v", info)
	}
	data, err := os.ReadFile(persist.NetlimitConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	var c config
	_ = json.Unmarshal(data, &c)
	if c.In != "2.5" || c.AppName != "alpha.exe" || c.Scope != int(netlim.ScopeApp) {
		t.Errorf("saved config = %+v", c)
	}
	if err := s.Configure(LimitRequest{Scope: "system", In: mb(0)}); err != nil || s.Info().Rates["in"].Text != "" || s.Info().Scope != "system" {
		t.Errorf("0 clears a rate: %v %+v", err, s.Info())
	}
	if len(f.applied) != 0 {
		t.Error("configure never applies")
	}
}

func TestAPIStartPauseCancel(t *testing.T) {
	f := stubOps(t, false, stubProcs)
	s := apiSection(t)
	if _, err := s.PrepareStart(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unavailable = %v", err)
	}
	f = stubOps(t, true, stubProcs)
	if _, err := s.PrepareStart(); !errors.Is(err, ErrNoRates) {
		t.Errorf("no rates = %v", err)
	}
	_ = s.Configure(LimitRequest{Scope: "app"})
	s.hasApp = false
	if _, err := s.PrepareStart(); !errors.Is(err, ErrNoApp) {
		t.Errorf("no app = %v", err)
	}
	_ = s.Configure(LimitRequest{App: "alpha", Out: &Rate{Value: 3, Unit: "kb"}})
	spec, err := s.PrepareStart()
	if err != nil || spec.AppPID != 10 || spec.OutBps != 3*1024 || spec.Scope != netlim.ScopeApp {
		t.Fatalf("spec = %+v %v", spec, err)
	}
	if err := s.Apply(spec); err != nil || len(f.applied) != 1 {
		t.Errorf("apply = %v %d", err, len(f.applied))
	}
	f.fail = errors.New("stub failure")
	if err := s.Apply(spec); err == nil || s.LastError() != "stub failure" {
		t.Errorf("apply error kept: %v %q", err, s.LastError())
	}
	f.fail = nil
	if err := s.SetPaused(true); !errors.Is(err, ErrNotLimiting) {
		t.Errorf("pause idle = %v", err)
	}
	if err := s.Cancel(); err != nil || f.calls[len(f.calls)-1] != "cancel" {
		t.Errorf("cancel = %v %v", err, f.calls)
	}
	s.busy.Store(true)
	if err := s.Cancel(); !errors.Is(err, ErrBusy) {
		t.Errorf("busy = %v", err)
	}
	if _, err := s.PrepareStart(); !errors.Is(err, ErrBusy) {
		t.Errorf("busy start = %v", err)
	}
	s.busy.Store(false)

	empty := new(Section)
	if _, err := empty.PrepareStart(); !errors.Is(err, ErrNotStarted) {
		t.Error("not started")
	}
	if err := empty.Cancel(); !errors.Is(err, ErrNotStarted) {
		t.Error("cancel not started")
	}
	if _, err := empty.ListProcesses(); !errors.Is(err, ErrNotStarted) {
		t.Error("procs not started")
	}
	if empty.Info().State != "idle" || ScopeName(netlim.ScopeSystem) != "system" || StateName(netlim.StatePaused) != "paused" || StateName(netlim.StateActive) != "active" {
		t.Error("names")
	}
}
