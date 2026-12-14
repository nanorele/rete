//go:build windows

package netlimit

import (
	"errors"
	"sync"
	"syscall"
	"time"

	"rete/pkg/errs"
)

const (
	wdMTUMax          = 40 + 0xFFFF
	shapeQueueFloor   = 64 * 1024
	shapeQueueLatency = 0.4
	shapeMaxRecvFails = 32
	shapeMinSleep     = time.Millisecond

	errnoInvalidHandle      = syscall.Errno(6)
	errnoInsufficientBuffer = syscall.Errno(122)
	errnoNoData             = syscall.Errno(232)
	errnoOperationAborted   = syscall.Errno(995)
)

type tokenBucket struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

func newTokenBucket(rate float64) *tokenBucket {
	burst := rate * 0.25
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	return &tokenBucket{rate: rate, burst: burst, tokens: burst, last: time.Now()}
}

func (b *tokenBucket) reserve(n int, now time.Time) time.Duration {
	if b == nil || b.rate <= 0 {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * b.rate
		b.last = now
	}
	if b.tokens > b.burst {
		b.tokens = b.burst
	}
	b.tokens -= float64(n)
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / b.rate * float64(time.Second))
}

type shapedPacket struct {
	data []byte
	addr wdAddress
}

type shapeLane struct {
	bucket *tokenBucket
	limit  int

	mu    sync.Mutex
	queue []shapedPacket
	bytes int
	wake  chan struct{}
}

func newShapeLane(rate int64, bucket *tokenBucket) *shapeLane {
	return &shapeLane{
		bucket: bucket,
		limit:  int(float64(rate)*shapeQueueLatency) + shapeQueueFloor,
		wake:   make(chan struct{}, 1),
	}
}

func (l *shapeLane) push(p shapedPacket) bool {
	l.mu.Lock()
	if l.bytes > 0 && l.bytes+len(p.data) > l.limit {
		l.mu.Unlock()
		return false
	}
	l.queue = append(l.queue, p)
	l.bytes += len(p.data)
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
	return true
}

func (l *shapeLane) pop() (shapedPacket, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.queue) == 0 {
		return shapedPacket{}, false
	}
	p := l.queue[0]
	l.queue[0] = shapedPacket{}
	l.queue = l.queue[1:]
	l.bytes -= len(p.data)
	return p, true
}

type shapeRun struct {
	netH  divertHandle
	flowH divertHandle

	scope     Scope
	targetPID uint32

	flowMu sync.RWMutex
	flows  map[flowKey]uint32
	udp    map[uint16]uint32

	total *tokenBucket
	in    *shapeLane
	out   *shapeLane

	stop     chan struct{}
	stopOnce sync.Once
	senders  sync.WaitGroup
	readers  sync.WaitGroup
}

func laneRate(dir, total int64) int64 {
	if dir <= 0 || (total > 0 && total < dir) {
		return total
	}
	return dir
}

func newShapeRun(spec LimitSpec) *shapeRun {
	r := &shapeRun{
		scope:     spec.Scope,
		targetPID: uint32(spec.AppPID),
		flows:     make(map[flowKey]uint32),
		udp:       make(map[uint16]uint32),
		stop:      make(chan struct{}),
	}
	if spec.TotalBps > 0 {
		r.total = newTokenBucket(float64(spec.TotalBps))
	}
	if rate := laneRate(spec.InBps, spec.TotalBps); rate > 0 {
		var b *tokenBucket
		if spec.InBps > 0 {
			b = newTokenBucket(float64(spec.InBps))
		}
		r.in = newShapeLane(rate, b)
	}
	if rate := laneRate(spec.OutBps, spec.TotalBps); rate > 0 {
		var b *tokenBucket
		if spec.OutBps > 0 {
			b = newTokenBucket(float64(spec.OutBps))
		}
		r.out = newShapeLane(rate, b)
	}
	return r
}

func (r *shapeRun) stopped() bool {
	select {
	case <-r.stop:
		return true
	default:
		return false
	}
}

func (r *shapeRun) closeHandles() {
	if r.netH != nil {
		r.netH.close() //nolint:errcheck
	}
	if r.flowH != nil {
		r.flowH.close() //nolint:errcheck
	}
}

func (r *shapeRun) abort() {
	r.stopOnce.Do(func() { close(r.stop) })
	r.closeHandles()
}

func (r *shapeRun) shutdown() {
	r.stopOnce.Do(func() { close(r.stop) })
	r.senders.Wait()
	r.closeHandles()
	r.readers.Wait()
}

func (r *shapeRun) start(fault func(*shapeRun, error)) {
	for _, l := range []*shapeLane{r.in, r.out} {
		if l != nil {
			r.senders.Add(1)
			go r.drain(l)
		}
	}
	if r.flowH != nil {
		r.readers.Add(1)
		go r.trackFlows()
	}
	r.readers.Add(1)
	go r.readPackets(fault)
}

func recvFatal(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return true
	}
	switch errno {
	case errnoInvalidHandle, errnoNoData, errnoOperationAborted:
		return true
	}
	return false
}

func recvOversize(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == errnoInsufficientBuffer
}

func (r *shapeRun) readPackets(fault func(*shapeRun, error)) {
	defer r.readers.Done()
	buf := make([]byte, wdMTUMax)
	var addr wdAddress
	fails := 0
	for {
		if r.stopped() {
			return
		}
		n, err := r.netH.recv(buf, &addr)
		if err != nil {
			if r.stopped() {
				return
			}
			if recvOversize(err) {
				continue
			}
			fails++
			if recvFatal(err) || fails >= shapeMaxRecvFails {
				if fault != nil {
					fault(r, err)
				}
				return
			}
			continue
		}
		fails = 0
		lane := r.laneFor(buf[:n], addr.outbound(), addr.ipv6())
		if lane == nil {
			r.netH.send(buf[:n], &addr) //nolint:errcheck
			continue
		}
		lane.push(shapedPacket{data: append([]byte(nil), buf[:n]...), addr: addr})
	}
}

func (r *shapeRun) trackFlows() {
	defer r.readers.Done()
	var addr wdAddress
	fails := 0
	for {
		if r.stopped() {
			return
		}
		if _, err := r.flowH.recv(nil, &addr); err != nil {
			fails++
			if r.stopped() || recvFatal(err) || fails >= shapeMaxRecvFails {
				return
			}
			continue
		}
		fails = 0
		if addr.layer() != wdLayerFlow {
			continue
		}
		r.flowMu.Lock()
		applyFlowEvent(r.flows, &addr)
		r.flowMu.Unlock()
	}
}

func (r *shapeRun) laneFor(pkt []byte, outbound, isv6 bool) *shapeLane {
	if r.scope == ScopeApp {
		la, ra, lp, rp, proto, _, ok := parseFlow(pkt, outbound, isv6)
		if !ok {
			return nil
		}
		key := flowKey{proto: proto, localPort: lp, remotePort: rp, localA: la, remoteA: ra}
		r.flowMu.RLock()
		pid, known := lookupFlow(r.flows, r.udp, key)
		r.flowMu.RUnlock()
		if !known || pid != r.targetPID {
			return nil
		}
	}
	if outbound {
		return r.out
	}
	return r.in
}

func (r *shapeRun) delay(l *shapeLane, n int, now time.Time) time.Duration {
	d := l.bucket.reserve(n, now)
	if t := r.total.reserve(n, now); t > d {
		d = t
	}
	return d
}

func (r *shapeRun) drain(l *shapeLane) {
	defer r.senders.Done()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		if r.stopped() {
			r.flush(l)
			return
		}
		p, ok := l.pop()
		if !ok {
			select {
			case <-l.wake:
			case <-r.stop:
			}
			continue
		}
		if wait := r.delay(l, len(p.data), time.Now()); wait >= shapeMinSleep {
			timer.Reset(wait)
			select {
			case <-timer.C:
			case <-r.stop:
			}
		}
		r.netH.send(p.data, &p.addr) //nolint:errcheck
	}
}

func (r *shapeRun) flush(l *shapeLane) {
	for {
		p, ok := l.pop()
		if !ok {
			return
		}
		r.netH.send(p.data, &p.addr) //nolint:errcheck
	}
}

type winShaper struct {
	opMu sync.Mutex

	mu      sync.Mutex
	active  bool
	run     *shapeRun
	onFault func(error)
}

func newShaper() Shaper {
	return &winShaper{}
}

func (s *winShaper) Caps() Caps {
	avail := winDivertAvailable()
	note := ""
	if !avail {
		note = "WinDivert.dll not found — place WinDivert.dll and WinDivert64.sys next to the executable to enable limiting and per-app speed"
	}
	return Caps{
		Available:      avail,
		SystemLimit:    avail,
		AppLimit:       avail,
		InboundLimit:   avail,
		PerAppSpeed:    avail,
		NeedsElevation: true,
		Note:           note,
	}
}

func (s *winShaper) setFaultHandler(fn func(error)) {
	s.mu.Lock()
	s.onFault = fn
	s.mu.Unlock()
}

func (s *winShaper) detach() *shapeRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.run
	s.run = nil
	s.active = false
	return run
}

func (s *winShaper) Apply(spec LimitSpec) error {
	if err := divertLoad(); err != nil {
		return err
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if old := s.detach(); old != nil {
		old.shutdown()
	}

	run := newShapeRun(spec)
	netH, err := divertOpen("ip or ipv6", wdLayerNetwork, 0, 0)
	if err != nil {
		return err
	}
	run.netH = netH
	if spec.Scope == ScopeApp {
		flowH, err := divertOpen("true", wdLayerFlow, 0, wdFlagSniff|wdFlagRecvOnly)
		if err != nil {
			run.closeHandles()
			return err
		}
		run.flowH = flowH
		connSnapshot().mergeInto(run.flows, run.udp)
	}

	s.mu.Lock()
	s.run = run
	s.active = true
	s.mu.Unlock()
	run.start(s.runFault)
	return nil
}

func (s *winShaper) runFault(run *shapeRun, err error) {
	s.mu.Lock()
	current := s.run == run
	if current {
		s.run = nil
		s.active = false
	}
	fn := s.onFault
	s.mu.Unlock()
	run.abort()
	if current && fn != nil {
		fn(errs.Wrap("limiter stopped", err))
	}
}

func (s *winShaper) Remove() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if run := s.detach(); run != nil {
		run.shutdown()
	}
	return nil
}
