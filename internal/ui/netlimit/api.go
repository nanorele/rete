package netlimit

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"rete/pkg/elevate"
	netlim "rete/pkg/netlimit"
)

var (
	ErrNotStarted   = errors.New("the network limiter is not running")
	ErrUnavailable  = errors.New("the network limiter is not available on this system")
	ErrBusy         = errors.New("the network limiter is busy with another change; retry")
	ErrNoRates      = errors.New("set at least one rate limit")
	ErrNoApp        = errors.New("select an application first")
	ErrAppNotFound  = errors.New("no running application matches")
	ErrAppAmbiguous = errors.New("several running applications match; give pid or the full exe path")
	ErrNotLimiting  = errors.New("no limit is active")
)

type Ops struct {
	Apply     func(*netlim.Manager, netlim.LimitSpec) error
	Pause     func(*netlim.Manager) error
	Resume    func(*netlim.Manager) error
	Cancel    func(*netlim.Manager) error
	ListProcs func(*netlim.Manager) ([]netlim.ProcInfo, error)
	Caps      func(*netlim.Manager) netlim.Caps
	Elevated  func() bool
}

func DefaultOps() Ops {
	return Ops{
		Apply:     (*netlim.Manager).Apply,
		Pause:     (*netlim.Manager).Pause,
		Resume:    (*netlim.Manager).Resume,
		Cancel:    (*netlim.Manager).Cancel,
		ListProcs: (*netlim.Manager).ListProcs,
		Caps:      (*netlim.Manager).Caps,
		Elevated:  elevate.IsElevated,
	}
}

var LimitOps = DefaultOps()

var UnitNames = []string{"kb", "mb", "gb"}

type Rate struct {
	Value float64
	Unit  string
}

type LimitRequest struct {
	Scope string
	App   string
	PID   int32
	In    *Rate
	Out   *Rate
	Total *Rate
}

type RateView struct {
	Text string `json:"value"`
	Unit string `json:"unit"`
}

type Status struct {
	Available      bool                `json:"available"`
	Note           string              `json:"note,omitempty"`
	NeedsElevation bool                `json:"needs_elevation"`
	Elevated       bool                `json:"elevated"`
	AppLimit       bool                `json:"app_limit_supported"`
	InboundLimit   bool                `json:"inbound_limit_supported"`
	State          string              `json:"state"`
	Busy           bool                `json:"busy"`
	Error          string              `json:"error,omitempty"`
	Scope          string              `json:"scope"`
	App            *netlim.ProcInfo    `json:"app,omitempty"`
	Rates          map[string]RateView `json:"rates"`
	ActiveBps      map[string]int64    `json:"active_limit_bps,omitempty"`
	SystemSpeed    netlim.Sample       `json:"system_speed_bps"`
	AppSpeed       *netlim.Sample      `json:"app_speed_bps,omitempty"`
}

func ScopeName(s netlim.Scope) string {
	if s == netlim.ScopeApp {
		return "app"
	}
	return "system"
}

func StateName(s netlim.State) string {
	switch s {
	case netlim.StateActive:
		return "active"
	case netlim.StatePaused:
		return "paused"
	}
	return "idle"
}

func (s *Section) Manager() *netlim.Manager { return s.mgr }

func (s *Section) Busy() bool { return s.busy.Load() }

func (s *Section) LastError() string { return s.getErr() }

func (s *Section) Info() Status {
	st := Status{Scope: ScopeName(s.scope), State: "idle", Rates: map[string]RateView{}}
	for name, r := range map[string]struct {
		text string
		u    *unitSel
	}{"in": {s.inEd.Text(), &s.inUnit}, "out": {s.outEd.Text(), &s.outUnit}, "total": {s.totalEd.Text(), &s.totalUnit}} {
		if t := strings.TrimSpace(r.text); t != "" {
			st.Rates[name] = RateView{t, UnitNames[min(max(r.u.idx, 0), len(UnitNames)-1)]}
		}
	}
	if s.hasApp {
		app := s.selApp
		st.App = &app
	}
	if s.mgr == nil {
		return st
	}
	caps := LimitOps.Caps(s.mgr)
	st.Available = caps.Available
	st.Note = caps.Note
	st.NeedsElevation = caps.NeedsElevation
	st.Elevated = LimitOps.Elevated()
	st.AppLimit = caps.AppLimit
	st.InboundLimit = caps.InboundLimit
	st.State = StateName(s.mgr.State())
	st.Busy = s.Busy()
	st.Error = s.getErr()
	st.SystemSpeed = s.mgr.SystemSpeed()
	if s.mgr.State() != netlim.StateIdle {
		spec := s.mgr.Spec()
		st.ActiveBps = map[string]int64{"in": spec.InBps, "out": spec.OutBps, "total": spec.TotalBps}
		if spec.Scope == netlim.ScopeApp {
			sp := s.mgr.AppSpeed()
			st.AppSpeed = &sp
		}
	}
	return st
}

func (s *Section) ListProcesses() ([]netlim.ProcInfo, error) {
	if s.mgr == nil {
		return nil, ErrNotStarted
	}
	procs, err := LimitOps.ListProcs(s.mgr)
	if err != nil {
		return nil, err
	}
	s.setProcs(procs)
	return procs, nil
}

func matchApp(procs []netlim.ProcInfo, app string, pid int32) (netlim.ProcInfo, error) {
	if pid > 0 {
		i := slices.IndexFunc(procs, func(p netlim.ProcInfo) bool { return p.PID == pid })
		if i < 0 {
			return netlim.ProcInfo{}, ErrAppNotFound
		}
		return procs[i], nil
	}
	app = strings.TrimSpace(app)
	var hits []netlim.ProcInfo
	for _, p := range procs {
		if strings.EqualFold(p.Exe, app) || strings.EqualFold(p.Name, app) || strings.EqualFold(strings.TrimSuffix(p.Name, ".exe"), app) {
			hits = append(hits, p)
		}
	}
	switch {
	case len(hits) == 0:
		return netlim.ProcInfo{}, ErrAppNotFound
	case len(hits) > 1 && slices.ContainsFunc(hits[1:], func(p netlim.ProcInfo) bool { return !strings.EqualFold(p.Exe, hits[0].Exe) }):
		return netlim.ProcInfo{}, ErrAppAmbiguous
	}
	return hits[0], nil
}

func setRate(r *Rate, ed interface{ SetText(string) }, u *unitSel) error {
	if r == nil {
		return nil
	}
	if r.Value < 0 {
		return errors.New("rates must not be negative")
	}
	if r.Unit != "" {
		i := slices.Index(UnitNames, strings.ToLower(strings.TrimSuffix(strings.ToLower(r.Unit), "/s")))
		if i < 0 {
			return errors.New("unit must be kb, mb or gb")
		}
		u.idx = i
	}
	if r.Value == 0 {
		ed.SetText("")
		return nil
	}
	ed.SetText(strconv.FormatFloat(r.Value, 'f', -1, 64))
	return nil
}

func (s *Section) Configure(r LimitRequest) error {
	switch r.Scope {
	case "":
	case "system":
		s.scope = netlim.ScopeSystem
	case "app":
		s.scope = netlim.ScopeApp
	default:
		return errors.New("scope must be system or app")
	}
	if r.App != "" || r.PID > 0 {
		procs, err := s.ListProcesses()
		if err != nil {
			return err
		}
		p, err := matchApp(procs, r.App, r.PID)
		if err != nil {
			return err
		}
		s.selApp = p
		s.hasApp = true
		if r.Scope == "" {
			s.scope = netlim.ScopeApp
		}
	}
	if err := setRate(r.In, &s.inEd, &s.inUnit); err != nil {
		return err
	}
	if err := setRate(r.Out, &s.outEd, &s.outUnit); err != nil {
		return err
	}
	if err := setRate(r.Total, &s.totalEd, &s.totalUnit); err != nil {
		return err
	}
	s.saveConfig()
	return nil
}

func (s *Section) PrepareStart() (netlim.LimitSpec, error) {
	if s.mgr == nil {
		return netlim.LimitSpec{}, ErrNotStarted
	}
	if !LimitOps.Caps(s.mgr).Available {
		return netlim.LimitSpec{}, ErrUnavailable
	}
	if s.Busy() {
		return netlim.LimitSpec{}, ErrBusy
	}
	if s.scope == netlim.ScopeApp && s.hasApp {
		if procs, err := LimitOps.ListProcs(s.mgr); err == nil {
			s.selApp.PID = netlim.MatchProc(procs, s.selApp)
		}
	}
	spec := netlim.LimitSpec{
		Scope:    s.scope,
		InBps:    rateBps(s.inEd.Text(), &s.inUnit),
		OutBps:   rateBps(s.outEd.Text(), &s.outUnit),
		TotalBps: rateBps(s.totalEd.Text(), &s.totalUnit),
	}
	if s.scope == netlim.ScopeApp {
		if !s.hasApp {
			return spec, ErrNoApp
		}
		spec.AppPID, spec.AppName, spec.AppPath = s.selApp.PID, s.selApp.Name, s.selApp.Exe
		if spec.AppPID == 0 {
			return spec, errors.New("the selected application is not running")
		}
	}
	if spec.Unlimited() {
		return spec, ErrNoRates
	}
	s.setErr(nil)
	s.saveConfig()
	s.mgr.SetWatchPID(spec.AppPID)
	return spec, nil
}

func rateBps(text string, u *unitSel) int64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return int64(v * float64(u.mul()))
}

func (s *Section) RunOp(op func() error) error {
	if s.mgr == nil {
		return ErrNotStarted
	}
	if !s.busy.CompareAndSwap(false, true) {
		return ErrBusy
	}
	defer s.busy.Store(false)
	err := op()
	s.setErr(err)
	return err
}

func (s *Section) Apply(spec netlim.LimitSpec) error {
	return s.RunOp(func() error { return LimitOps.Apply(s.mgr, spec) })
}

func (s *Section) SetPaused(paused bool) error {
	return s.RunOp(func() error {
		switch st := s.mgr.State(); {
		case st == netlim.StateIdle:
			return ErrNotLimiting
		case paused && st == netlim.StateActive:
			return LimitOps.Pause(s.mgr)
		case !paused && st == netlim.StatePaused:
			return LimitOps.Resume(s.mgr)
		}
		return nil
	})
}

func (s *Section) Cancel() error {
	return s.RunOp(func() error { return LimitOps.Cancel(s.mgr) })
}
