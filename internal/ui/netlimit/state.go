package netlimit

import (
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rete/internal/persist"
	"rete/internal/ui/widgets"
	"rete/pkg/elevate"
	netlim "rete/pkg/netlimit"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/widget"
)

type Section struct {
	host *Host
	mgr  *netlim.Manager

	caps netlim.Caps

	scope    netlim.Scope
	scopeSys widget.Clickable
	scopeApp widget.Clickable

	inEd      widget.Editor
	outEd     widget.Editor
	totalEd   widget.Editor
	inUnit    unitSel
	outUnit   unitSel
	totalUnit unitSel

	startBtn  widget.Clickable
	stopBtn   widget.Clickable
	resumeBtn widget.Clickable
	cancelBtn widget.Clickable
	relaunch  widget.Clickable

	pickBtn       widget.Clickable
	pickerOpen    bool
	searchEd      widget.Editor
	searchFrame   struct{}
	focusSearch   bool
	procList      widget.List
	procRows      map[procKey]*widget.Clickable
	savedCfg      config
	pendingCfg    config
	cfgDirty      bool
	cfgDirtyAt    time.Time
	procListHover widgets.Hover
	procRowH      int
	bodyList      widget.List
	selApp        netlim.ProcInfo
	hasApp        bool

	orphan         bool
	clearOrphanBtn widget.Clickable

	secList     widget.List
	graphWindow time.Duration
	win30Btn    widget.Clickable
	win1mBtn    widget.Clickable
	win5mBtn    widget.Clickable

	diagBtn     widget.Clickable
	diagRunning bool
	diagLines   []diagLine

	tickArmed atomic.Bool
	tickWin   atomic.Pointer[app.Window]

	busy      atomic.Bool
	listProcs func() ([]netlim.ProcInfo, error)

	mu           sync.Mutex
	procs        []netlim.ProcInfo
	procsLoading bool
	lastErr      string
}

type procKey struct {
	pid int32
	exe string
}

func (s *Section) procRow(p netlim.ProcInfo) *widget.Clickable {
	if s.procRows == nil {
		s.procRows = make(map[procKey]*widget.Clickable)
	}
	k := procKey{p.PID, p.Exe}
	c := s.procRows[k]
	if c == nil {
		c = new(widget.Clickable)
		s.procRows[k] = c
	}
	return c
}

func (s *Section) sampleArrived() bool {
	if !s.tickArmed.Swap(false) {
		return false
	}
	if w := s.tickWin.Load(); w != nil {
		w.Invalidate()
	}
	return true
}

func (s *Section) closePicker() {
	s.pickerOpen = false
	s.focusSearch = false
	s.searchEd.SetText("")
}

type diagLine struct {
	label string
	value string
	ok    int8
}

var units = []struct {
	label string
	mul   int64
}{
	{"KB/s", 1024},
	{"MB/s", 1024 * 1024},
	{"GB/s", 1024 * 1024 * 1024},
}

type unitSel struct {
	idx    int
	clicks []widget.Clickable
}

func (u *unitSel) ensure() {
	if len(u.clicks) < len(units) {
		u.clicks = make([]widget.Clickable, len(units))
	}
}

func (u *unitSel) mul() int64 {
	if u.idx < 0 || u.idx >= len(units) {
		return units[0].mul
	}
	return units[u.idx].mul
}

type config struct {
	Scope   int    `json:"scope"`
	AppPath string `json:"app_path,omitempty"`
	AppName string `json:"app_name,omitempty"`
	In      string `json:"in,omitempty"`
	Out     string `json:"out,omitempty"`
	Total   string `json:"total,omitempty"`
	UnitMB  bool   `json:"unit_mb"`
	Unit    int    `json:"unit"`
	InUnit  int    `json:"in_unit"`
	OutUnit int    `json:"out_unit"`
	TotUnit int    `json:"total_unit"`
}

func (s *Section) Init() {
	s.mgr = netlim.New()
	s.mgr.SetOnChange(func() { s.sampleArrived() })
	s.mgr.SetMarkerPath(persist.NetlimitMarkerPath())
	s.caps = s.mgr.Caps()
	s.inEd.SingleLine = true
	s.outEd.SingleLine = true
	s.totalEd.SingleLine = true
	s.searchEd.SingleLine = true
	s.searchEd.Submit = true
	s.inUnit.idx = 1
	s.outUnit.idx = 1
	s.totalUnit.idx = 1
	s.inUnit.ensure()
	s.outUnit.ensure()
	s.totalUnit.ensure()
	s.procList.Axis = layout.Vertical
	s.secList.Axis = layout.Vertical
	s.graphWindow = time.Minute
	s.loadConfig()
	s.savedCfg = s.currentConfig()
	s.orphan = s.mgr.HasOrphan()
	s.mgr.Start()
}

func (s *Section) loadConfig() {
	data, err := os.ReadFile(persist.NetlimitConfigPath())
	if err != nil {
		return
	}
	var c config
	if json.Unmarshal(data, &c) != nil {
		return
	}
	s.scope = netlim.Scope(c.Scope)
	clampUnit := func(v int) int {
		if v < 0 || v >= len(units) {
			return 0
		}
		return v
	}
	if c.InUnit == 0 && c.OutUnit == 0 && c.TotUnit == 0 {
		shared := 0
		if c.Unit > 0 && c.Unit < len(units) {
			shared = c.Unit
		} else if c.UnitMB {
			shared = 1
		}
		s.inUnit.idx = shared
		s.outUnit.idx = shared
		s.totalUnit.idx = shared
	} else {
		s.inUnit.idx = clampUnit(c.InUnit)
		s.outUnit.idx = clampUnit(c.OutUnit)
		s.totalUnit.idx = clampUnit(c.TotUnit)
	}
	s.inEd.SetText(c.In)
	s.outEd.SetText(c.Out)
	s.totalEd.SetText(c.Total)
	if c.AppName != "" {
		s.selApp = netlim.ProcInfo{Name: c.AppName, Exe: c.AppPath}
		s.hasApp = true
	}
}

func (s *Section) currentConfig() config {
	c := config{
		Scope:   int(s.scope),
		In:      s.inEd.Text(),
		Out:     s.outEd.Text(),
		Total:   s.totalEd.Text(),
		InUnit:  s.inUnit.idx,
		OutUnit: s.outUnit.idx,
		TotUnit: s.totalUnit.idx,
		Unit:    s.inUnit.idx,
		UnitMB:  s.inUnit.idx >= 1,
	}
	if s.hasApp {
		c.AppPath = s.selApp.Exe
		c.AppName = s.selApp.Name
	}
	return c
}

func (s *Section) saveConfig() {
	c := s.currentConfig()
	s.savedCfg = c
	s.cfgDirty = false
	if data, err := json.Marshal(c); err == nil {
		_ = persist.AtomicWriteFile(persist.NetlimitConfigPath(), data)
	}
}

func (s *Section) autosaveConfig(gtx layout.Context) {
	const settle = 500 * time.Millisecond
	if c := s.currentConfig(); c != s.savedCfg {
		if !s.cfgDirty || c != s.pendingCfg {
			s.cfgDirty = true
			s.pendingCfg = c
			s.cfgDirtyAt = gtx.Now
		}
	} else {
		s.cfgDirty = false
	}
	if !s.cfgDirty {
		return
	}
	if gtx.Now.Sub(s.cfgDirtyAt) >= settle {
		s.saveConfig()
		return
	}
	gtx.Execute(op.InvalidateCmd{At: s.cfgDirtyAt.Add(settle)})
}

func (s *Section) Close() {
	if s.mgr != nil && s.cfgDirty {
		s.saveConfig()
	}
	if s.mgr != nil {
		_ = s.mgr.Close()
	}
}

func (s *Section) Started() bool {
	return s.mgr != nil
}

func (s *Section) Status() (active, paused bool) {
	state := s.mgr.State()
	return state == netlim.StateActive, state == netlim.StatePaused
}

func (s *Section) runOp(invalidate func(), op func() error) bool {
	if !s.busy.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		err := op()
		s.setErr(err)
		s.busy.Store(false)
		if invalidate != nil {
			invalidate()
		}
	}()
	return true
}

func (s *Section) ToggleLimit(invalidate func()) {
	s.runOp(invalidate, func() error {
		if s.mgr.State() == netlim.StatePaused {
			return s.mgr.Resume()
		}
		return s.mgr.Pause()
	})
}

func (s *Section) CancelLimit(invalidate func()) {
	s.runOp(invalidate, s.mgr.Cancel)
}

func (s *Section) surfaceFault() {
	if s.mgr == nil {
		return
	}
	if err := s.mgr.TakeFault(); err != nil {
		s.setErr(err)
	}
}

func (s *Section) setErr(err error) {
	s.mu.Lock()
	if err != nil {
		s.lastErr = err.Error()
	} else {
		s.lastErr = ""
	}
	s.mu.Unlock()
}

func (s *Section) getErr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

func (s *Section) setProcs(p []netlim.ProcInfo) {
	s.mu.Lock()
	s.procs = p
	s.procsLoading = false
	s.mu.Unlock()
}

func (s *Section) getProcs() []netlim.ProcInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procs
}

func (s *Section) isProcsLoading() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.procsLoading
}

func (s *Section) buildSpec() netlim.LimitSpec {
	parse := func(ed *widget.Editor, u *unitSel) int64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(ed.Text()), 64)
		if err != nil || v <= 0 {
			return 0
		}
		return int64(v * float64(u.mul()))
	}
	spec := netlim.LimitSpec{
		Scope:    s.scope,
		InBps:    parse(&s.inEd, &s.inUnit),
		OutBps:   parse(&s.outEd, &s.outUnit),
		TotalBps: parse(&s.totalEd, &s.totalUnit),
	}
	if s.scope == netlim.ScopeApp && s.hasApp {
		s.selApp.PID = s.resolveAppPID()
		spec.AppPID = s.selApp.PID
		spec.AppName = s.selApp.Name
		spec.AppPath = s.selApp.Exe
	}
	return spec
}

func (s *Section) resolveAppPID() int32 {
	list := s.listProcs
	if list == nil {
		if s.mgr == nil {
			return 0
		}
		list = s.mgr.ListProcs
	}
	procs, err := list()
	if err != nil {
		return 0
	}
	return netlim.MatchProc(procs, s.selApp)
}

func (s *Section) loadProcs() {
	s.mu.Lock()
	if s.procsLoading {
		s.mu.Unlock()
		return
	}
	s.procsLoading = true
	s.mu.Unlock()
	win := s.host.Window
	go func() {
		procs, _ := s.mgr.ListProcs()
		s.setProcs(procs)
		if win != nil {
			win.Invalidate()
		}
	}()
}

func (s *Section) buildDiagnostics() []diagLine {
	caps := s.caps
	var out []diagLine

	if caps.Available {
		out = append(out, diagLine{"Limiter backend", "available", 1})
	} else {
		out = append(out, diagLine{"Limiter backend", "unavailable", -1})
	}

	if caps.NeedsElevation {
		if elevate.IsElevated() {
			out = append(out, diagLine{"Privileges", "elevated", 1})
		} else {
			out = append(out, diagLine{"Privileges", "not elevated", -1})
		}
	}

	if caps.PerAppSpeed {
		out = append(out, diagLine{"Per-app monitoring", "supported", 1})
	} else {
		out = append(out, diagLine{"Per-app monitoring", "unsupported", 0})
	}

	for _, t := range []string{"1.1.1.1:443", "8.8.8.8:53"} {
		r := netlim.TCPPing(t, 3*time.Second)
		if r.OK {
			out = append(out, diagLine{"Ping " + t, strconv.FormatInt(r.Latency.Milliseconds(), 10) + " ms", 1})
		} else {
			out = append(out, diagLine{"Ping " + t, "no response", -1})
		}
	}

	if ifaces, err := net.Interfaces(); err == nil {
		active := 0
		for _, in := range ifaces {
			if in.Flags&net.FlagUp != 0 && in.Flags&net.FlagLoopback == 0 {
				if addrs, _ := in.Addrs(); len(addrs) > 0 {
					active++
				}
			}
		}
		out = append(out, diagLine{"Active interfaces", strconv.Itoa(active), 0})
	}

	hist := s.mgr.History()
	var pIn, pOut int64
	for _, p := range hist {
		if p.InBps > pIn {
			pIn = p.InBps
		}
		if p.OutBps > pOut {
			pOut = p.OutBps
		}
	}
	out = append(out, diagLine{"Session peak ↓", formatRate(pIn), 0})
	out = append(out, diagLine{"Session peak ↑", formatRate(pOut), 0})

	return out
}
