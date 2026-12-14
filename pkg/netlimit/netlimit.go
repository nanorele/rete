package netlimit

import (
	"encoding/json"
	"net"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

type Scope uint8

const (
	ScopeSystem Scope = iota
	ScopeApp
)

type LimitSpec struct {
	Scope    Scope
	AppPath  string
	AppName  string
	AppPID   int32
	InBps    int64
	OutBps   int64
	TotalBps int64
}

func (s LimitSpec) Unlimited() bool {
	return s.InBps <= 0 && s.OutBps <= 0 && s.TotalBps <= 0
}

func (s LimitSpec) DirectionRates() (in, out int64) {
	in, out = s.InBps, s.OutBps
	if in < 0 {
		in = 0
	}
	if out < 0 {
		out = 0
	}
	total := s.TotalBps
	if total <= 0 {
		return in, out
	}
	if in == 0 || in > total {
		in = total
	}
	if out == 0 || out > total {
		out = total
	}
	if in > total-out {
		out = int64(float64(total) * (float64(out) / (float64(in) + float64(out))))
		if out < 1 {
			out = 1
		}
		if out >= total && total > 1 {
			out = total - 1
		}
		in = total - out
		if in < 1 {
			in = 1
		}
	}
	return in, out
}

type Sample struct {
	InBps  int64
	OutBps int64
}

type TrafficPoint struct {
	InBps  int64
	OutBps int64
}

type PingResult struct {
	Target  string
	Latency time.Duration
	OK      bool
}

func TCPPing(target string, timeout time.Duration) PingResult {
	start := time.Now()
	conn, err := net.DialTimeout("tcp", target, timeout)
	if err != nil {
		return PingResult{Target: target}
	}
	lat := time.Since(start)
	_ = conn.Close()
	return PingResult{Target: target, Latency: lat, OK: true}
}

type ProcInfo struct {
	PID  int32
	Name string
	Exe  string
}

type Caps struct {
	Available      bool
	SystemLimit    bool
	AppLimit       bool
	InboundLimit   bool
	PerAppSpeed    bool
	NeedsElevation bool
	Note           string
}

type Monitor interface {
	SystemCounters() (rx, tx uint64, err error)
	AppCounters(pid int32) (rx, tx uint64, err error)
	Close() error
}

type Shaper interface {
	Caps() Caps
	Apply(LimitSpec) error
	Remove() error
}

type faultReporter interface {
	setFaultHandler(func(error))
}

type State uint8

const (
	StateIdle State = iota
	StateActive
	StatePaused
)

type Manager struct {
	opMu sync.Mutex

	mu       sync.Mutex
	state    State
	spec     LimitSpec
	shaper   Shaper
	monitor  Monitor
	procs    func() ([]ProcInfo, error)
	fault    error
	faultSeq uint64

	sysIn, sysOut atomic.Int64
	appIn, appOut atomic.Int64
	watchPID      atomic.Int32

	interval   time.Duration
	stopCh     chan struct{}
	doneCh     chan struct{}
	onChange   func()
	markerPath string

	histMu   sync.Mutex
	hist     []TrafficPoint
	histPos  int
	histFull bool
}

func (m *Manager) SetMarkerPath(p string) {
	m.mu.Lock()
	m.markerPath = p
	m.mu.Unlock()
}

func (m *Manager) writeMarker(spec LimitSpec) {
	m.mu.Lock()
	p := m.markerPath
	m.mu.Unlock()
	if p == "" || runtime.GOOS == "windows" {
		return
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return
	}
	_ = os.WriteFile(p, data, 0644)
}

func (m *Manager) removeMarker() {
	m.mu.Lock()
	p := m.markerPath
	m.mu.Unlock()
	if p == "" {
		return
	}
	_ = os.Remove(p)
}

func (m *Manager) HasOrphan() bool {
	m.mu.Lock()
	p := m.markerPath
	st := m.state
	m.mu.Unlock()
	if p == "" || runtime.GOOS == "windows" || st != StateIdle {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func (m *Manager) ClearOrphan() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	sh := m.shaper
	m.mu.Unlock()
	var err error
	if sh != nil {
		err = sh.Remove()
	}
	m.removeMarker()
	return err
}

func New() *Manager {
	m := &Manager{
		monitor:  newMonitor(),
		shaper:   newShaper(),
		procs:    listProcs,
		interval: 700 * time.Millisecond,
		hist:     make([]TrafficPoint, 600),
	}
	if fr, ok := m.shaper.(faultReporter); ok {
		fr.setFaultHandler(m.shaperFault)
	}
	return m
}

func (m *Manager) shaperFault(err error) {
	m.mu.Lock()
	m.fault = err
	m.faultSeq++
	wasActive := m.state == StateActive
	if wasActive {
		m.state = StateIdle
		m.spec = LimitSpec{}
	}
	m.mu.Unlock()
	if wasActive {
		m.removeMarker()
		m.SetWatchPID(0)
	}
	m.notify()
}

func (m *Manager) TakeFault() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.fault
	m.fault = nil
	return err
}

func (m *Manager) faultSince(seq uint64) error {
	if m.faultSeq == seq {
		return nil
	}
	if m.fault != nil {
		return m.fault
	}
	return errShaperStopped
}

func MatchProc(procs []ProcInfo, want ProcInfo) int32 {
	var byExe, byName int32
	for _, p := range procs {
		sameExe := want.Exe != "" && p.Exe == want.Exe
		sameName := want.Name != "" && p.Name == want.Name
		if want.PID > 0 && p.PID == want.PID && (sameExe || (want.Exe == "" || p.Exe == "") && sameName) {
			return p.PID
		}
		if byExe == 0 && sameExe {
			byExe = p.PID
		}
		if byName == 0 && sameName {
			byName = p.PID
		}
	}
	if byExe != 0 {
		return byExe
	}
	return byName
}

func (m *Manager) resolveApp(want ProcInfo) int32 {
	m.mu.Lock()
	list := m.procs
	m.mu.Unlock()
	if list == nil {
		list = listProcs
	}
	procs, err := list()
	if err != nil {
		return 0
	}
	return MatchProc(procs, want)
}

func (m *Manager) SetOnChange(fn func()) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

func (m *Manager) Caps() Caps {
	if m.shaper == nil {
		return Caps{}
	}
	return m.shaper.Caps()
}

func (m *Manager) ListProcs() ([]ProcInfo, error) {
	m.mu.Lock()
	list := m.procs
	m.mu.Unlock()
	if list == nil {
		list = listProcs
	}
	return list()
}

func (m *Manager) Start() {
	m.mu.Lock()
	if m.stopCh != nil {
		m.mu.Unlock()
		return
	}
	m.stopCh = make(chan struct{})
	m.doneCh = make(chan struct{})
	stop := m.stopCh
	done := m.doneCh
	m.mu.Unlock()
	go m.sampleLoop(stop, done)
}

func (m *Manager) sampleLoop(stop, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(m.interval)
	defer t.Stop()

	var (
		haveSys              bool
		prevSysRx, prevSysTx uint64
		prevSysAt            time.Time
		watched              int32
		haveApp              bool
		prevAppRx, prevAppTx uint64
		prevAppAt            time.Time
	)

	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			if m.monitor == nil {
				continue
			}
			if rx, tx, err := m.monitor.SystemCounters(); err == nil {
				if haveSys {
					dt := now.Sub(prevSysAt).Seconds()
					if dt > 0 {
						m.sysIn.Store(rateOf(rx, prevSysRx, dt))
						m.sysOut.Store(rateOf(tx, prevSysTx, dt))
					}
				}
				prevSysRx, prevSysTx, prevSysAt, haveSys = rx, tx, now, true
			}

			pid := m.watchPID.Load()
			if pid != watched {
				watched = pid
				haveApp = false
				m.appIn.Store(0)
				m.appOut.Store(0)
			}
			if pid > 0 {
				if rx, tx, err := m.monitor.AppCounters(pid); err == nil {
					if haveApp {
						dt := now.Sub(prevAppAt).Seconds()
						if dt > 0 {
							m.appIn.Store(rateOf(rx, prevAppRx, dt))
							m.appOut.Store(rateOf(tx, prevAppTx, dt))
						}
					}
					prevAppRx, prevAppTx, prevAppAt, haveApp = rx, tx, now, true
				}
			}

			m.recordHistory(m.sysIn.Load(), m.sysOut.Load())
			m.notify()
		}
	}
}

func (m *Manager) recordHistory(in, out int64) {
	m.histMu.Lock()
	m.hist[m.histPos] = TrafficPoint{InBps: in, OutBps: out}
	m.histPos++
	if m.histPos >= len(m.hist) {
		m.histPos = 0
		m.histFull = true
	}
	m.histMu.Unlock()
}

func (m *Manager) History() []TrafficPoint {
	m.histMu.Lock()
	defer m.histMu.Unlock()
	if m.histFull {
		out := make([]TrafficPoint, 0, len(m.hist))
		out = append(out, m.hist[m.histPos:]...)
		out = append(out, m.hist[:m.histPos]...)
		return out
	}
	out := make([]TrafficPoint, m.histPos)
	copy(out, m.hist[:m.histPos])
	return out
}

func (m *Manager) Interval() time.Duration {
	return m.interval
}

func rateOf(cur, prev uint64, dt float64) int64 {
	if cur < prev {
		return 0
	}
	return int64(float64(cur-prev) / dt)
}

func (m *Manager) notify() {
	m.mu.Lock()
	fn := m.onChange
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (m *Manager) SetWatchPID(pid int32) {
	m.watchPID.Store(pid)
}

func (m *Manager) SystemSpeed() Sample {
	return Sample{InBps: m.sysIn.Load(), OutBps: m.sysOut.Load()}
}

func (m *Manager) AppSpeed() Sample {
	return Sample{InBps: m.appIn.Load(), OutBps: m.appOut.Load()}
}

func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) Spec() LimitSpec {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.spec
}

func (m *Manager) Active() bool {
	return m.State() == StateActive
}

func (m *Manager) Apply(spec LimitSpec) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	sh := m.shaper
	seq := m.faultSeq
	m.mu.Unlock()
	if sh == nil {
		return errUnsupported
	}
	if err := sh.Apply(spec); err != nil {
		return err
	}
	m.mu.Lock()
	if err := m.faultSince(seq); err != nil {
		m.fault = nil
		m.mu.Unlock()
		return err
	}
	m.spec = spec
	m.state = StateActive
	m.fault = nil
	m.mu.Unlock()
	m.writeMarker(spec)
	if spec.Scope == ScopeApp {
		m.SetWatchPID(spec.AppPID)
	} else {
		m.SetWatchPID(0)
	}
	m.notify()
	return nil
}

func (m *Manager) Pause() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	sh := m.shaper
	active := m.state == StateActive
	m.mu.Unlock()
	if !active {
		return nil
	}
	if sh != nil {
		if err := sh.Remove(); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.state = StatePaused
	m.mu.Unlock()
	m.removeMarker()
	m.notify()
	return nil
}

func (m *Manager) Resume() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	sh := m.shaper
	spec := m.spec
	seq := m.faultSeq
	paused := m.state == StatePaused
	m.mu.Unlock()
	if !paused {
		return nil
	}
	if spec.Scope == ScopeApp {
		pid := m.resolveApp(ProcInfo{PID: spec.AppPID, Name: spec.AppName, Exe: spec.AppPath})
		if pid == 0 {
			return errAppNotRunning
		}
		spec.AppPID = pid
	}
	if sh != nil {
		if err := sh.Apply(spec); err != nil {
			return err
		}
	}
	m.mu.Lock()
	if err := m.faultSince(seq); err != nil {
		m.fault = nil
		m.mu.Unlock()
		return err
	}
	m.spec = spec
	m.state = StateActive
	m.fault = nil
	m.mu.Unlock()
	m.writeMarker(spec)
	if spec.Scope == ScopeApp {
		m.SetWatchPID(spec.AppPID)
	}
	m.notify()
	return nil
}

func (m *Manager) Cancel() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	sh := m.shaper
	idle := m.state == StateIdle
	m.mu.Unlock()
	if idle {
		return nil
	}
	if sh != nil {
		if err := sh.Remove(); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.state = StateIdle
	m.spec = LimitSpec{}
	m.fault = nil
	m.mu.Unlock()
	m.removeMarker()
	m.SetWatchPID(0)
	m.notify()
	return nil
}

func (m *Manager) Close() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	stop := m.stopCh
	done := m.doneCh
	m.stopCh = nil
	m.doneCh = nil
	sh := m.shaper
	active := m.state == StateActive
	mon := m.monitor
	m.mu.Unlock()

	if stop != nil {
		close(stop)
		<-done
	}
	if active && sh != nil {
		if err := sh.Remove(); err == nil {
			m.removeMarker()
		}
	}
	m.mu.Lock()
	m.state = StateIdle
	m.spec = LimitSpec{}
	m.mu.Unlock()
	if mon != nil {
		return mon.Close()
	}
	return nil
}
