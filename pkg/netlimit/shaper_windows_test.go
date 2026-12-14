//go:build windows

package netlimit

import (
	"errors"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const errnoHostUnreachable = syscall.Errno(1232)

type fakePacket struct {
	data []byte
	addr wdAddress
	err  error
}

type fakeSent struct {
	data []byte
	addr wdAddress
}

type fakeDivert struct {
	in        chan fakePacket
	closed    chan struct{}
	closeOnce sync.Once
	closes    atomic.Int32

	mu      sync.Mutex
	sends   int
	sent    []fakeSent
	sendErr func(i int) error
}

func newFakeDivert() *fakeDivert {
	return &fakeDivert{in: make(chan fakePacket), closed: make(chan struct{})}
}

func (f *fakeDivert) recv(buf []byte, addr *wdAddress) (int, error) {
	select {
	case <-f.closed:
		return 0, errnoInvalidHandle
	case p := <-f.in:
		if p.err != nil {
			return 0, p.err
		}
		*addr = p.addr
		return copy(buf, p.data), nil
	}
}

func (f *fakeDivert) send(buf []byte, addr *wdAddress) (int, error) {
	f.mu.Lock()
	i := f.sends
	f.sends++
	hook := f.sendErr
	f.mu.Unlock()
	if hook != nil {
		if err := hook(i); err != nil {
			return 0, err
		}
	}
	f.mu.Lock()
	f.sent = append(f.sent, fakeSent{data: append([]byte(nil), buf...), addr: *addr})
	f.mu.Unlock()
	return len(buf), nil
}

func (f *fakeDivert) close() error {
	f.closes.Add(1)
	f.closeOnce.Do(func() { close(f.closed) })
	return nil
}

func (f *fakeDivert) push(p fakePacket, within time.Duration) bool {
	select {
	case f.in <- p:
		return true
	case <-f.closed:
		return false
	case <-time.After(within):
		return false
	}
}

func (f *fakeDivert) sentCount(match func(fakeSent) bool) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.sent {
		if match == nil || match(p) {
			n++
		}
	}
	return n
}

func (f *fakeDivert) waitSent(want int, within time.Duration, match func(fakeSent) bool) bool {
	deadline := time.Now().Add(within)
	for {
		if f.sentCount(match) >= want {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func installFakeDivert(t *testing.T) (netH, flowH *fakeDivert) {
	t.Helper()
	prevLoad, prevOpen := divertLoad, divertOpen
	t.Cleanup(func() { divertLoad, divertOpen = prevLoad, prevOpen })
	netH, flowH = newFakeDivert(), newFakeDivert()
	divertLoad = func() error { return nil }
	divertOpen = func(_ string, layer int, _ int16, _ uint64) (divertHandle, error) {
		if layer == wdLayerNetwork {
			return netH, nil
		}
		return flowH, nil
	}
	return netH, flowH
}

func netAddr(outbound bool) wdAddress {
	var a wdAddress
	if outbound {
		a.Flags |= 1 << 17
	}
	return a
}

func flowAddr(event uint8, pid uint32, proto uint8, localA, remoteA uint32, localPort, remotePort uint16) wdAddress {
	a := wdAddress{Flags: wdLayerFlow | uint32(event)<<8}
	sd := a.flow()
	sd.ProcessID = pid
	sd.Protocol = proto
	sd.LocalAddr[0] = localA
	sd.RemoteAddr[0] = remoteA
	sd.LocalPort = localPort
	sd.RemotePort = remotePort
	return a
}

func shaperActive(s *winShaper) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func applyFake(t *testing.T, spec LimitSpec) *winShaper {
	t.Helper()
	s := &winShaper{}
	if err := s.Apply(spec); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	t.Cleanup(func() { _ = s.Remove() })
	return s
}

func TestShapeLoopSurvivesSendError(t *testing.T) {
	netH, _ := installFakeDivert(t)
	netH.sendErr = func(i int) error {
		if i == 0 {
			return errnoHostUnreachable
		}
		return nil
	}
	applyFake(t, LimitSpec{Scope: ScopeSystem, InBps: 1 << 30})

	for i := range 3 {
		if !netH.push(fakePacket{data: ipv4TCP(t, 1, 2, 10, 20, 60+i), addr: netAddr(true)}, 2*time.Second) {
			t.Fatalf("packet %d was never read: the loop stopped after a failed send", i)
		}
	}
	if !netH.waitSent(2, 2*time.Second, nil) {
		t.Fatalf("forwarded %d packets after one failed send, want 2", netH.sentCount(nil))
	}
}

func TestShapeLoopFatalErrorClosesHandle(t *testing.T) {
	netH, _ := installFakeDivert(t)
	s := &winShaper{}
	faults := make(chan error, 4)
	s.setFaultHandler(func(err error) { faults <- err })
	if err := s.Apply(LimitSpec{Scope: ScopeSystem, InBps: 1 << 30}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	t.Cleanup(func() { _ = s.Remove() })

	if !netH.push(fakePacket{err: errnoInvalidHandle}, 2*time.Second) {
		t.Fatal("the loop never read from the handle")
	}
	deadline := time.Now().Add(2 * time.Second)
	for netH.closes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if netH.closes.Load() == 0 {
		t.Fatal("a fatal recv error left the diverting handle open with no reader")
	}
	deadline = time.Now().Add(2 * time.Second)
	for shaperActive(s) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if shaperActive(s) {
		t.Fatal("the shaper still reports active after its loop died")
	}
	select {
	case err := <-faults:
		if !errors.Is(err, errnoInvalidHandle) {
			t.Fatalf("fault = %v, want it to wrap the recv error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the fault handler was never told that the limiter died")
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove after a fault: %v", err)
	}
	select {
	case err := <-faults:
		t.Fatalf("a regular Remove reported a fault: %v", err)
	default:
	}
}

func TestShapeLoopRegularRemoveReportsNoFault(t *testing.T) {
	installFakeDivert(t)
	s := &winShaper{}
	faults := make(chan error, 4)
	s.setFaultHandler(func(err error) { faults <- err })
	if err := s.Apply(LimitSpec{Scope: ScopeApp, AppPID: 5, InBps: 1000}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	select {
	case err := <-faults:
		t.Fatalf("stopping the limiter was reported as a fault: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestShapeLoopSkipsOversizedAndTransientRecvErrors(t *testing.T) {
	netH, _ := installFakeDivert(t)
	s := applyFake(t, LimitSpec{Scope: ScopeSystem, InBps: 1 << 30})

	for _, e := range []error{errnoInsufficientBuffer, errnoHostUnreachable, errnoInsufficientBuffer} {
		if !netH.push(fakePacket{err: e}, 2*time.Second) {
			t.Fatal("the loop never read from the handle")
		}
	}
	if !netH.push(fakePacket{data: ipv4TCP(t, 1, 2, 10, 20, 60), addr: netAddr(true)}, 2*time.Second) {
		t.Fatal("the loop stopped reading after a recoverable recv error")
	}
	if !netH.waitSent(1, 2*time.Second, nil) {
		t.Fatal("the packet after the recoverable errors was not forwarded")
	}
	if !shaperActive(s) || netH.closes.Load() != 0 {
		t.Fatal("a recoverable recv error tore the limiter down")
	}
}

func TestShapeLoopGivesUpAfterPersistentRecvErrors(t *testing.T) {
	netH, _ := installFakeDivert(t)
	s := applyFake(t, LimitSpec{Scope: ScopeSystem, InBps: 1 << 30})

	for range shapeMaxRecvFails {
		if !netH.push(fakePacket{err: errnoHostUnreachable}, 2*time.Second) {
			break
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for (netH.closes.Load() == 0 || shaperActive(s)) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if netH.closes.Load() == 0 || shaperActive(s) {
		t.Fatal("a handle that only returns errors must be closed instead of being left without a reader")
	}
}

func TestNonTargetPacketsNotDelayedInAppScope(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	netH, flowH := installFakeDivert(t)
	applyFake(t, LimitSpec{Scope: ScopeApp, AppPID: 900, OutBps: 1000})

	if !flowH.push(fakePacket{addr: flowAddr(1, 900, 6, localA, remoteA, 4000, 443)}, 2*time.Second) ||
		!flowH.push(fakePacket{addr: wdAddress{}}, 2*time.Second) {
		t.Fatal("flow events were never read")
	}

	target := ipv4TCP(t, localA, remoteA, 4000, 443, 1400)
	other := ipv4TCP(t, localA, remoteA, 5000, 443, 77)
	go func() {
		for range 60 {
			netH.push(fakePacket{data: target, addr: netAddr(true)}, 30*time.Second)
		}
		netH.push(fakePacket{data: other, addr: netAddr(true)}, 30*time.Second)
	}()
	if !netH.waitSent(1, 1500*time.Millisecond, func(p fakeSent) bool { return len(p.data) == 77 }) {
		t.Fatal("a packet of another process waited behind the throttled application")
	}
	if n := netH.sentCount(func(p fakeSent) bool { return len(p.data) == 1400 }); n >= 60 {
		t.Fatalf("all %d packets of the limited application passed at once: the limit is not applied", n)
	}
}

func TestInboundLimitDoesNotDelayOutbound(t *testing.T) {
	netH, _ := installFakeDivert(t)
	applyFake(t, LimitSpec{Scope: ScopeSystem, InBps: 1000})

	inbound := ipv4TCP(t, 2, 1, 443, 4000, 1400)
	outbound := ipv4TCP(t, 1, 2, 4000, 443, 77)
	go func() {
		for range 60 {
			netH.push(fakePacket{data: inbound, addr: netAddr(false)}, 30*time.Second)
		}
		netH.push(fakePacket{data: outbound, addr: netAddr(true)}, 30*time.Second)
	}()
	if !netH.waitSent(1, 1500*time.Millisecond, func(p fakeSent) bool { return len(p.data) == 77 }) {
		t.Fatal("an outbound packet waited behind the download limit")
	}
	if n := netH.sentCount(func(p fakeSent) bool { return len(p.data) == 1400 }); n >= 60 {
		t.Fatalf("all %d inbound packets passed at once: the download limit is not applied", n)
	}
}

func TestWinShaperConcurrentApplyRemove(t *testing.T) {
	prevLoad, prevOpen := divertLoad, divertOpen
	t.Cleanup(func() { divertLoad, divertOpen = prevLoad, prevOpen })
	var (
		mu     sync.Mutex
		opened []*fakeDivert
	)
	divertLoad = func() error { return nil }
	divertOpen = func(string, int, int16, uint64) (divertHandle, error) {
		f := newFakeDivert()
		mu.Lock()
		opened = append(opened, f)
		mu.Unlock()
		return f, nil
	}

	s := &winShaper{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range 100 {
					if (i+g)%2 == 0 {
						_ = s.Apply(LimitSpec{Scope: ScopeApp, AppPID: 7, InBps: 1000})
					} else {
						_ = s.Remove()
					}
				}
			}()
		}
		wg.Wait()
		_ = s.Remove()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("concurrent Apply and Remove deadlocked")
	}
	if shaperActive(s) {
		t.Fatal("the shaper is still active after the final Remove")
	}
	mu.Lock()
	defer mu.Unlock()
	for i, f := range opened {
		if f.closes.Load() == 0 {
			t.Fatalf("handle %d of %d was never closed", i, len(opened))
		}
	}
}

func TestPreexistingConnectionsSeededOnApply(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	netH, _ := installFakeDivert(t)
	prev := connSnapshot
	t.Cleanup(func() { connSnapshot = prev })
	connSnapshot = func() connSeed {
		seed := newConnSeed()
		seed.flows[flowKey{proto: protoTCP, localPort: 4000, remotePort: 443, localA: localA, remoteA: remoteA}] = 900
		seed.udp[5353] = 900
		return seed
	}
	applyFake(t, LimitSpec{Scope: ScopeApp, AppPID: 900, OutBps: 1000})

	target := ipv4TCP(t, localA, remoteA, 4000, 443, 1400)
	go func() {
		for range 60 {
			netH.push(fakePacket{data: target, addr: netAddr(true)}, 30*time.Second)
		}
		netH.push(fakePacket{data: ipv4TCP(t, localA, remoteA, 5000, 443, 77), addr: netAddr(true)}, 30*time.Second)
	}()
	if !netH.waitSent(1, 5*time.Second, func(p fakeSent) bool { return len(p.data) == 77 }) {
		t.Fatal("the marker packet never passed")
	}
	if n := netH.sentCount(func(p fakeSent) bool { return len(p.data) == 1400 }); n >= 60 {
		t.Fatalf("a connection opened before Apply is not limited: all %d packets passed at once", n)
	}
}

func TestShaperFlowDeletedRemovesEntry(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	_, flowH := installFakeDivert(t)
	s := applyFake(t, LimitSpec{Scope: ScopeApp, AppPID: 321, OutBps: 1000})
	run := s.run
	pkt := ipv4TCP(t, localA, remoteA, 4000, 443, 100)

	if !flowH.push(fakePacket{addr: flowAddr(wdEventFlowEstablished, 321, 6, localA, remoteA, 4000, 443)}, 2*time.Second) ||
		!flowH.push(fakePacket{addr: wdAddress{}}, 2*time.Second) {
		t.Fatal("flow events were never read")
	}
	if run.laneFor(pkt, true, false) == nil {
		t.Fatal("an established flow of the target must be throttled")
	}
	if !flowH.push(fakePacket{addr: flowAddr(wdEventFlowDeleted, 321, 6, localA, remoteA, 4000, 443)}, 2*time.Second) ||
		!flowH.push(fakePacket{addr: wdAddress{}}, 2*time.Second) {
		t.Fatal("flow events were never read")
	}
	if run.laneFor(pkt, true, false) != nil {
		t.Fatal("a deleted flow is still throttled as the target application")
	}
}

func TestRemoveFlushesQueuedPackets(t *testing.T) {
	netH, _ := installFakeDivert(t)
	s := applyFake(t, LimitSpec{Scope: ScopeSystem, OutBps: 1000})

	pkt := ipv4TCP(t, 1, 2, 4000, 443, 1400)
	for i := range 60 {
		if !netH.push(fakePacket{data: pkt, addr: netAddr(true)}, 2*time.Second) {
			t.Fatalf("packet %d was never read", i)
		}
	}
	if !netH.push(fakePacket{data: ipv4TCP(t, 2, 1, 443, 4000, 77), addr: netAddr(false)}, 2*time.Second) ||
		!netH.waitSent(1, 2*time.Second, func(p fakeSent) bool { return len(p.data) == 77 }) {
		t.Fatal("the unlimited inbound packet never passed")
	}
	if n := netH.sentCount(func(p fakeSent) bool { return len(p.data) == 1400 }); n >= 60 {
		t.Fatalf("all %d limited packets passed before Remove: nothing was queued", n)
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if n := netH.sentCount(func(p fakeSent) bool { return len(p.data) == 1400 }); n != 60 {
		t.Fatalf("Remove dropped diverted packets: %d of 60 were reinjected", n)
	}
	if netH.closes.Load() == 0 {
		t.Fatal("Remove left the diverting handle open")
	}
}

func TestShapeLaneDropsTailWhenFull(t *testing.T) {
	l := newShapeLane(1000, nil)
	if l.limit != 400+shapeQueueFloor {
		t.Fatalf("limit = %d, want %d", l.limit, 400+shapeQueueFloor)
	}
	big := shapedPacket{data: make([]byte, l.limit+1)}
	if !l.push(big) {
		t.Fatal("an empty lane must accept one packet even if it exceeds the limit")
	}
	if l.push(shapedPacket{data: make([]byte, 1)}) {
		t.Fatal("a full lane accepted another packet")
	}
	if p, ok := l.pop(); !ok || len(p.data) != l.limit+1 {
		t.Fatal("pop did not return the queued packet")
	}
	if _, ok := l.pop(); ok {
		t.Fatal("pop on an empty lane reported a packet")
	}
	if l.bytes != 0 {
		t.Fatalf("bytes = %d after draining, want 0", l.bytes)
	}
	if !l.push(shapedPacket{data: make([]byte, 10)}) {
		t.Fatal("a drained lane refused a packet")
	}
}

func TestLaneRate(t *testing.T) {
	tests := []struct {
		dir, total, want int64
	}{
		{0, 0, 0},
		{100, 0, 100},
		{0, 200, 200},
		{100, 200, 100},
		{300, 200, 200},
	}
	for _, tt := range tests {
		if got := laneRate(tt.dir, tt.total); got != tt.want {
			t.Errorf("laneRate(%d, %d) = %d, want %d", tt.dir, tt.total, got, tt.want)
		}
	}
}

func TestNewShapeRunLanes(t *testing.T) {
	tests := []struct {
		name            string
		spec            LimitSpec
		wantIn, wantOut bool
		wantTotal       bool
	}{
		{"download only", LimitSpec{InBps: 1000}, true, false, false},
		{"upload only", LimitSpec{OutBps: 1000}, false, true, false},
		{"total only", LimitSpec{TotalBps: 1000}, true, true, true},
		{"nothing", LimitSpec{}, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newShapeRun(tt.spec)
			if (r.in != nil) != tt.wantIn || (r.out != nil) != tt.wantOut || (r.total != nil) != tt.wantTotal {
				t.Fatalf("lanes in=%v out=%v total=%v", r.in != nil, r.out != nil, r.total != nil)
			}
		})
	}
}

func TestTotalLimitIsSharedAcrossDirectionsOnWindows(t *testing.T) {
	r := newShapeRun(LimitSpec{Scope: ScopeSystem, TotalBps: 1000})
	now := r.total.last
	burst := int(r.total.burst)
	if d := r.delay(r.out, burst, now); d != 0 {
		t.Fatalf("the first burst must pass without delay, got %v", d)
	}
	if d := r.delay(r.in, 500, now); d != 500*time.Millisecond {
		t.Fatalf("inbound delay after the outbound burst = %v, want 500ms from the shared bucket", d)
	}
	if d := r.delay(r.out, 500, now); d != time.Second {
		t.Fatalf("outbound delay = %v, want 1s: both directions draw from one bucket", d)
	}
}

func TestLaneForAppScopeIgnoresUnknownFlowWithZeroTarget(t *testing.T) {
	r := newShapeRun(LimitSpec{Scope: ScopeApp, AppPID: 0, TotalBps: 1})
	pkt := ipv4TCP(t, 0x0A000001, 0x5DB8D822, 4000, 443, 60)
	if r.laneFor(pkt, true, false) != nil {
		t.Error("an unknown flow must not be throttled even when targetPID is 0")
	}
}

func TestTokenBucketReserveLargerThanBurstIsFinite(t *testing.T) {
	b := newTokenBucket(1000)
	d := b.reserve(int(b.burst)+1, b.last)
	if d != time.Millisecond {
		t.Fatalf("delay = %v, want 1ms for a one-byte debt at 1000 B/s", d)
	}
}

func TestTokenBucketReserveDebitsBucket(t *testing.T) {
	b := newTokenBucket(1e9)
	before := b.tokens
	if d := b.reserve(1500, b.last); d != 0 {
		t.Fatalf("delay = %v, want 0", d)
	}
	if b.tokens != before-1500 {
		t.Errorf("tokens = %v, want %v", b.tokens, before-1500)
	}
}

func TestNewTokenBucketBurst(t *testing.T) {
	const floor = 64 * 1024
	tests := []struct {
		name      string
		rate      float64
		wantBurst float64
	}{
		{"zero rate clamps to floor", 0, floor},
		{"negative rate clamps to floor", -1000, floor},
		{"small rate clamps to floor", 1000, floor},
		{"quarter below floor", 262143, floor},
		{"quarter exactly at floor", 262144, floor},
		{"quarter above floor", 1_000_000, 250_000},
		{"large rate", 1 << 30, float64(1<<30) * 0.25},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTokenBucket(tt.rate)
			if b.rate != tt.rate {
				t.Fatalf("rate = %v, want %v", b.rate, tt.rate)
			}
			if b.burst != tt.wantBurst {
				t.Fatalf("burst = %v, want %v", b.burst, tt.wantBurst)
			}
			if b.tokens != tt.wantBurst {
				t.Fatalf("initial tokens = %v, want burst %v", b.tokens, tt.wantBurst)
			}
			if b.last.IsZero() {
				t.Fatal("last not initialised")
			}
		})
	}
}

func TestTokenBucketReserveNoRateIsNoop(t *testing.T) {
	tests := []struct {
		name string
		rate float64
	}{
		{"zero rate", 0},
		{"negative rate", -5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &tokenBucket{rate: tt.rate, burst: 100, tokens: 7, last: time.Time{}}
			if d := b.reserve(1<<20, time.Now()); d != 0 {
				t.Fatalf("delay = %v, want 0", d)
			}
			if b.tokens != 7 {
				t.Fatalf("tokens = %v, want untouched 7", b.tokens)
			}
			if !b.last.IsZero() {
				t.Fatal("last must not be touched when rate <= 0")
			}
		})
	}
	var missing *tokenBucket
	if d := missing.reserve(1500, time.Now()); d != 0 {
		t.Fatalf("a nil bucket must not delay, got %v", d)
	}
}

func TestTokenBucketReserveDeductsFromSaturatedBucket(t *testing.T) {
	tests := []struct {
		name  string
		burst float64
		n     int
		want  float64
	}{
		{"single byte", 65536, 1, 65535},
		{"typical mtu", 65536, 1500, 64036},
		{"exactly burst", 65536, 65536, 0},
		{"max sniffed packet", 65536, 65535, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Now()
			b := &tokenBucket{
				rate:   1000,
				burst:  tt.burst,
				tokens: 0,
				last:   now.Add(-time.Hour),
			}
			if d := b.reserve(tt.n, now); d != 0 {
				t.Fatalf("delay = %v, want 0", d)
			}
			if b.tokens != tt.want {
				t.Fatalf("tokens = %v, want %v", b.tokens, tt.want)
			}
			if !b.last.Equal(now) {
				t.Fatalf("last not advanced: %v", b.last)
			}
		})
	}
}

func TestTokenBucketReserveClampsAccrualToBurst(t *testing.T) {
	now := time.Now()
	b := &tokenBucket{rate: 1, burst: 100, tokens: 1e9, last: now}
	b.reserve(10, now)
	if b.tokens != 90 {
		t.Fatalf("tokens = %v, want 90 (clamped to burst then debited)", b.tokens)
	}
}

func TestTokenBucketReserveSpendsWithoutRefill(t *testing.T) {
	now := time.Now()
	b := &tokenBucket{rate: 1, burst: 65536, tokens: 1000, last: now}
	b.reserve(400, now)
	if b.tokens != 600 {
		t.Fatalf("tokens = %v, want 600", b.tokens)
	}
	b.reserve(600, now)
	if b.tokens != 0 {
		t.Fatalf("tokens = %v, want 0", b.tokens)
	}
}

func TestTokenBucketReserveReportsDebtAsDelay(t *testing.T) {
	now := time.Now()
	b := &tokenBucket{rate: 1000, burst: 65536, tokens: 0, last: now}
	if d := b.reserve(500, now); d != 500*time.Millisecond {
		t.Fatalf("delay = %v, want 500ms", d)
	}
	if d := b.reserve(500, now); d != time.Second {
		t.Fatalf("delay = %v, want 1s: reservations queue up behind each other", d)
	}
	if d := b.reserve(0, now.Add(time.Second)); d != 0 {
		t.Fatalf("delay = %v after the debt was repaid, want 0", d)
	}
	if b.tokens != 0 {
		t.Fatalf("tokens = %v after one second of refill, want 0", b.tokens)
	}
}

func TestTokenBucketReserveIgnoresClockGoingBackwards(t *testing.T) {
	now := time.Now()
	b := &tokenBucket{rate: 1000, burst: 65536, tokens: 100, last: now}
	b.reserve(10, now.Add(-time.Minute))
	if b.tokens != 90 || !b.last.Equal(now) {
		t.Fatalf("tokens = %v last moved = %v, want 90 and an untouched timestamp", b.tokens, !b.last.Equal(now))
	}
}

func TestTokenBucketReserveIsSafeForConcurrentUse(t *testing.T) {
	b := &tokenBucket{rate: 1, burst: 1e9, tokens: 1e9, last: time.Now()}
	now := b.last
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 1000 {
				b.reserve(1, now)
			}
		}()
	}
	wg.Wait()
	if b.tokens != 1e9-8000 {
		t.Fatalf("tokens = %v, want %v", b.tokens, 1e9-8000)
	}
}

func TestWinShaperCapsInvariants(t *testing.T) {
	s := newShaper()
	caps := s.Caps()
	if !caps.NeedsElevation {
		t.Fatal("windows shaper must report NeedsElevation")
	}
	if caps.Available != caps.SystemLimit ||
		caps.Available != caps.AppLimit ||
		caps.Available != caps.InboundLimit ||
		caps.Available != caps.PerAppSpeed {
		t.Fatalf("capability flags must track Available: %+v", caps)
	}
	if caps.Available && caps.Note != "" {
		t.Fatalf("Note must be empty when available, got %q", caps.Note)
	}
	if !caps.Available && caps.Note == "" {
		t.Fatal("Note must explain why the shaper is unavailable")
	}
}

func TestWinShaperRemoveInactive(t *testing.T) {
	s := &winShaper{}
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove on inactive shaper = %v", err)
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("second Remove = %v", err)
	}
	if s.active {
		t.Fatal("inactive shaper became active")
	}
}

func TestWinShaperApplyWithoutDriver(t *testing.T) {
	if winDivertAvailable() {
		t.Log("WinDivert present; not exercising Apply against the live driver")
		return
	}
	s := &winShaper{}
	err := s.Apply(LimitSpec{InBps: 1000})
	if err == nil {
		t.Fatal("Apply without WinDivert must fail")
	}
	if s.active {
		t.Fatal("failed Apply left the shaper active")
	}
}

func TestWinShaperRemoveActiveTearsDownState(t *testing.T) {
	netH, flowH := installFakeDivert(t)
	s := &winShaper{}
	if err := s.Apply(LimitSpec{Scope: ScopeApp, AppPID: 99, InBps: 1000, OutBps: 2000, TotalBps: 3000}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !shaperActive(s) || s.run == nil {
		t.Fatal("Apply did not activate the shaper")
	}
	run := s.run
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if shaperActive(s) || s.run != nil {
		t.Fatal("shaper still active after Remove")
	}
	if netH.closes.Load() != 1 || flowH.closes.Load() != 1 {
		t.Fatalf("handles closed %d/%d times, want exactly once each", netH.closes.Load(), flowH.closes.Load())
	}
	if !run.stopped() {
		t.Fatal("Remove must close the stop channel")
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
	if netH.closes.Load() != 1 || flowH.closes.Load() != 1 {
		t.Fatal("a second Remove closed the handles again")
	}
}

func TestWinShaperApplyClosesNetworkHandleWhenFlowHandleFails(t *testing.T) {
	prevLoad, prevOpen := divertLoad, divertOpen
	t.Cleanup(func() { divertLoad, divertOpen = prevLoad, prevOpen })
	netH := newFakeDivert()
	denied := errors.New("denied")
	divertLoad = func() error { return nil }
	divertOpen = func(_ string, layer int, _ int16, _ uint64) (divertHandle, error) {
		if layer == wdLayerNetwork {
			return netH, nil
		}
		return nil, denied
	}
	s := &winShaper{}
	if err := s.Apply(LimitSpec{Scope: ScopeApp, AppPID: 1, InBps: 1000}); !errors.Is(err, denied) {
		t.Fatalf("Apply = %v, want the flow-layer open error", err)
	}
	if netH.closes.Load() != 1 {
		t.Fatal("the diverting network handle leaked after the flow handle failed to open")
	}
	if shaperActive(s) || s.run != nil {
		t.Fatal("a failed Apply left the shaper active")
	}
}

func TestWinShaperReapplyReplacesPreviousRun(t *testing.T) {
	prevLoad, prevOpen := divertLoad, divertOpen
	t.Cleanup(func() { divertLoad, divertOpen = prevLoad, prevOpen })
	var opened []*fakeDivert
	divertLoad = func() error { return nil }
	divertOpen = func(string, int, int16, uint64) (divertHandle, error) {
		f := newFakeDivert()
		opened = append(opened, f)
		return f, nil
	}
	s := &winShaper{}
	if err := s.Apply(LimitSpec{Scope: ScopeSystem, InBps: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(LimitSpec{Scope: ScopeSystem, InBps: 2000}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Remove() })
	if len(opened) != 2 {
		t.Fatalf("opened %d handles, want 2", len(opened))
	}
	if opened[0].closes.Load() != 1 {
		t.Fatal("the handle of the replaced run was not closed")
	}
	if opened[1].closes.Load() != 0 || !shaperActive(s) {
		t.Fatal("the new run is not live")
	}
}

func TestDelaySystemScopeDebitsTotalAndDirection(t *testing.T) {
	tests := []struct {
		name      string
		outbound  bool
		wantTotal float64
		wantIn    float64
		wantOut   float64
	}{
		{"outbound debits total and out", true, 65536 - 60, 65536, 65536 - 60},
		{"inbound debits total and in", false, 65536 - 60, 65536 - 60, 65536},
	}
	pkt := ipv4TCP(t, 0x0A000001, 0x5DB8D822, 4000, 443, 60)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newShapeRun(LimitSpec{Scope: ScopeSystem, InBps: 1000, OutBps: 1000, TotalBps: 1000})
			lane := r.laneFor(pkt, tt.outbound, false)
			if lane == nil {
				t.Fatal("system scope must throttle every packet of a limited direction")
			}
			if d := r.delay(lane, len(pkt), r.total.last); d != 0 {
				t.Fatalf("delay = %v, want 0 inside the burst", d)
			}
			if r.total.tokens != tt.wantTotal {
				t.Fatalf("total tokens = %v, want %v", r.total.tokens, tt.wantTotal)
			}
			if r.in.bucket.tokens != tt.wantIn {
				t.Fatalf("in tokens = %v, want %v", r.in.bucket.tokens, tt.wantIn)
			}
			if r.out.bucket.tokens != tt.wantOut {
				t.Fatalf("out tokens = %v, want %v", r.out.bucket.tokens, tt.wantOut)
			}
		})
	}
}

func TestLaneForWithoutLimitsPassesEverything(t *testing.T) {
	pkt := ipv4TCP(t, 1, 2, 10, 20, 40)
	r := newShapeRun(LimitSpec{Scope: ScopeSystem})
	if r.laneFor(pkt, true, false) != nil || r.laneFor(pkt, false, false) != nil {
		t.Fatal("a run without limits must not queue packets")
	}
}

func TestLaneForAppScope(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	const localPort, remotePort uint16 = 4000, 443
	pkt := ipv4TCP(t, localA, remoteA, localPort, remotePort, 100)
	knownKey := flowKey{proto: 6, localPort: localPort, remotePort: remotePort, localA: localA, remoteA: remoteA}

	tests := []struct {
		name      string
		flows     map[flowKey]uint32
		targetPID int32
		pkt       []byte
		throttled bool
	}{
		{"matching pid is throttled", map[flowKey]uint32{knownKey: 900}, 900, pkt, true},
		{"known flow of pid zero target is throttled", map[flowKey]uint32{knownKey: 0}, 0, pkt, true},
		{"other pid is untouched", map[flowKey]uint32{knownKey: 901}, 900, pkt, false},
		{"unknown flow is untouched", map[flowKey]uint32{}, 900, pkt, false},
		{"unparseable packet is untouched", map[flowKey]uint32{knownKey: 900}, 900, make([]byte, 8), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newShapeRun(LimitSpec{Scope: ScopeApp, AppPID: tt.targetPID, TotalBps: 1000})
			r.flows = tt.flows
			if got := r.laneFor(tt.pkt, true, false) != nil; got != tt.throttled {
				t.Fatalf("throttled = %v, want %v", got, tt.throttled)
			}
		})
	}
}

func TestLaneForAppScopeInbound(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	const localPort, remotePort uint16 = 4000, 443
	pkt := ipv4TCP(t, remoteA, localA, remotePort, localPort, 120)
	key := flowKey{proto: 6, localPort: localPort, remotePort: remotePort, localA: localA, remoteA: remoteA}

	r := newShapeRun(LimitSpec{Scope: ScopeApp, AppPID: 55, InBps: 1000, OutBps: 1000})
	r.flows[key] = 55
	if r.laneFor(pkt, false, false) != r.in {
		t.Fatal("an inbound packet of the target must use the download lane")
	}
}

func TestLaneForAppScopeUsesSeededUDPPort(t *testing.T) {
	r := newShapeRun(LimitSpec{Scope: ScopeApp, AppPID: 55, OutBps: 1000})
	r.udp[5353] = 55
	udp := ipv4Packet(t, 5, 17, 0x0A000001, 0x08080808, 5353, 53, 64)
	if r.laneFor(udp, true, false) != r.out {
		t.Fatal("a datagram from a UDP port the target owned before Apply must be throttled")
	}
	tcp := ipv4TCP(t, 0x0A000001, 0x08080808, 5353, 53, 64)
	if r.laneFor(tcp, true, false) != nil {
		t.Fatal("the UDP port index must not match TCP packets")
	}
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(15 * time.Second):
		t.Fatalf("%s did not return after its stop channel was closed", what)
	}
}

func closedStop() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func TestShaperLoopsExitOnAlreadyClosedStop(t *testing.T) {
	tests := []struct {
		name string
		run  func(r *shapeRun)
	}{
		{"trackFlows", func(r *shapeRun) { r.readers.Add(1); r.trackFlows() }},
		{"readPackets", func(r *shapeRun) { r.readers.Add(1); r.readPackets(nil) }},
		{"drain", func(r *shapeRun) { r.senders.Add(1); r.drain(newShapeLane(1000, nil)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newShapeRun(LimitSpec{})
			r.netH = newFakeDivert()
			r.stopOnce.Do(func() { close(r.stop) })
			done := make(chan struct{})
			go func() {
				defer close(done)
				tt.run(r)
			}()
			waitClosed(t, done, tt.name)
			r.senders.Wait()
			r.readers.Wait()
		})
	}
}

func TestWinShaperApplyRejectsWithoutDriverAndStaysClean(t *testing.T) {
	if winDivertAvailable() {
		t.Log("WinDivert present; not exercising Apply against the live driver")
		return
	}
	specs := []LimitSpec{
		{Scope: ScopeSystem, TotalBps: 1 << 20},
		{Scope: ScopeApp, AppPID: 1234, InBps: 1000, OutBps: 2000},
		{},
	}
	for _, spec := range specs {
		s := &winShaper{}
		if err := s.Apply(spec); err != errNoDriver {
			t.Fatalf("Apply(%+v) = %v, want errNoDriver", spec, err)
		}
		if s.active || s.run != nil {
			t.Fatalf("failed Apply mutated the shaper: active=%v run=%v", s.active, s.run)
		}
		if err := s.Remove(); err != nil {
			t.Fatalf("Remove after failed Apply = %v", err)
		}
	}
}

func TestNewManagerSubscribesToShaperFaults(t *testing.T) {
	m := New()
	defer m.Close()
	sh, ok := m.shaper.(*winShaper)
	if !ok {
		t.Fatalf("shaper is %T, want *winShaper", m.shaper)
	}
	sh.mu.Lock()
	fn := sh.onFault
	sh.mu.Unlock()
	if fn == nil {
		t.Fatal("New must subscribe the manager to shaper faults")
	}
	fn(errors.New("boom"))
	if err := m.TakeFault(); err == nil {
		t.Fatal("a shaper fault did not reach the manager")
	}
}

func TestRecvErrorClassification(t *testing.T) {
	for _, e := range []error{errnoInvalidHandle, errnoNoData, errnoOperationAborted, errNoDriver} {
		if !recvFatal(e) {
			t.Errorf("%v must be fatal", e)
		}
	}
	for _, e := range []error{errnoHostUnreachable, errnoInsufficientBuffer} {
		if recvFatal(e) {
			t.Errorf("%v must not be fatal", e)
		}
	}
	if !recvOversize(errnoInsufficientBuffer) || recvOversize(errnoInvalidHandle) || recvOversize(errNoDriver) {
		t.Error("only ERROR_INSUFFICIENT_BUFFER marks an oversized packet")
	}
}

func ipv4TCP(t *testing.T, src, dst uint32, sport, dport uint16, total int) []byte {
	t.Helper()
	return ipv4Packet(t, 5, 6, src, dst, sport, dport, total)
}
