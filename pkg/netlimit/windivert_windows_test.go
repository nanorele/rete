//go:build windows

package netlimit

import (
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ipv6TCP(t *testing.T, src, dst [16]byte, sport, dport uint16) []byte {
	t.Helper()
	pkt := make([]byte, 60)
	pkt[0] = 0x60
	binary.BigEndian.PutUint16(pkt[4:6], 20)
	pkt[6] = 6
	pkt[7] = 64
	copy(pkt[8:24], src[:])
	copy(pkt[24:40], dst[:])
	binary.BigEndian.PutUint16(pkt[40:42], sport)
	binary.BigEndian.PutUint16(pkt[42:44], dport)
	return pkt
}

func addr6(t *testing.T, words ...uint32) [16]byte {
	t.Helper()
	var a [16]byte
	for i, w := range words {
		binary.BigEndian.PutUint32(a[i*4:i*4+4], w)
	}
	return a
}

func TestParseFlowIPv6UsesLowWordOfBothAddresses(t *testing.T) {
	src := addr6(t, 0x20010db8, 0x0, 0x0, 0x1)
	dst := addr6(t, 0x26064700, 0x0, 0x0, 0x6810_85e5)

	localA, remoteA, localPort, remotePort, proto, length, ok := parseFlow(ipv6TCP(t, src, dst, 4000, 443), true, true)
	if !ok {
		t.Fatal("parseFlow failed on a valid IPv6 packet")
	}
	if localA != 0x1 {
		t.Errorf("localA = %#x, want the LOW word of the source address (%#x): "+
			"WinDivert's flow-layer Addr[0] is the least significant 32 bits", localA, 0x1)
	}
	if remoteA != 0x6810_85e5 {
		t.Errorf("remoteA = %#x, want the LOW word of the destination address (%#x), not the first",
			remoteA, 0x6810_85e5)
	}
	if localPort != 4000 || remotePort != 443 {
		t.Errorf("ports = %d/%d, want 4000/443", localPort, remotePort)
	}
	if proto != 6 {
		t.Errorf("proto = %d, want 6", proto)
	}
	if length != 60 {
		t.Errorf("length = %d, want 60", length)
	}
}

func TestParseFlowIPv6DirectionIsSymmetric(t *testing.T) {
	src := addr6(t, 0x20010db8, 0, 0, 1)
	dst := addr6(t, 0x26064700, 0, 0, 2)
	pkt := ipv6TCP(t, src, dst, 4000, 443)

	outL, outR, outLP, outRP, _, _, ok1 := parseFlow(pkt, true, true)
	inL, inR, inLP, inRP, _, _, ok2 := parseFlow(pkt, false, true)
	if !ok1 || !ok2 {
		t.Fatal("parseFlow failed")
	}
	if outL != inR || outR != inL {
		t.Errorf("addresses not symmetric: out(%#x,%#x) in(%#x,%#x)", outL, outR, inL, inR)
	}
	if outLP != inRP || outRP != inLP {
		t.Errorf("ports not symmetric: out(%d,%d) in(%d,%d)", outLP, outRP, inLP, inRP)
	}
}

func windivertAddr6(a [16]byte) [4]uint32 {
	var out [4]uint32
	for i := range out {
		out[i] = binary.BigEndian.Uint32(a[12-i*4 : 16-i*4])
	}
	return out
}

func TestParseFlowIPv6MatchesFlowLayerKeyWordIndex(t *testing.T) {
	src := addr6(t, 0xAABBCCDD, 0x11111111, 0x22222222, 0x33333333)
	dst := addr6(t, 0x99887766, 0x44444444, 0x55555555, 0x66666666)

	localA, remoteA, _, _, _, _, ok := parseFlow(ipv6TCP(t, src, dst, 1, 2), true, true)
	if !ok {
		t.Fatal("parseFlow failed")
	}
	var sd wdFlowData
	sd.LocalAddr = windivertAddr6(src)
	sd.RemoteAddr = windivertAddr6(dst)

	if localA != sd.LocalAddr[0] || remoteA != sd.RemoteAddr[0] {
		t.Errorf("network key (%#x,%#x) must match flow key (%#x,%#x) or per-app IPv6 shaping never fires",
			localA, remoteA, sd.LocalAddr[0], sd.RemoteAddr[0])
	}
}

func TestSnifferLoopsExitOnAlreadyClosedStop(t *testing.T) {
	tests := []struct {
		name string
		run  func(s *winDivertSniffer)
	}{
		{"runSockets", (*winDivertSniffer).runSockets},
		{"runPackets", (*winDivertSniffer).runPackets},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &winDivertSniffer{
				flows: make(map[flowKey]uint32),
				pids:  make(map[uint32]*pidCounter),
				stop:  closedStop(),
			}
			done := make(chan struct{})
			s.wg.Add(1)
			go func() {
				defer close(done)
				tt.run(s)
			}()
			waitClosed(t, done, tt.name)
			s.wg.Wait()
		})
	}
}

func TestWDHandleCloseForwardsHandleOnce(t *testing.T) {
	saved := wdClose
	wdClose = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetEvent")
	t.Cleanup(func() { wdClose = saved })

	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	defer windows.CloseHandle(ev) //nolint:errcheck

	signaled := func() bool {
		st, err := windows.WaitForSingleObject(ev, 0)
		if err != nil {
			t.Fatalf("WaitForSingleObject: %v", err)
		}
		return st == windows.WAIT_OBJECT_0
	}

	h := newWDHandle(ev)
	if err := h.close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !signaled() {
		t.Fatal("close did not pass the handle to WinDivertClose")
	}
	if h.h.Load() != 0 {
		t.Fatalf("close left h = %v, want 0", h.h.Load())
	}
	if _, err := h.recv(nil, &wdAddress{}); err != errnoInvalidHandle {
		t.Fatalf("recv on a closed handle = %v, want ERROR_INVALID_HANDLE without touching the driver", err)
	}
	if _, err := h.send(nil, &wdAddress{}); err != errnoInvalidHandle {
		t.Fatalf("send on a closed handle = %v, want ERROR_INVALID_HANDLE without touching the driver", err)
	}

	if err := windows.ResetEvent(ev); err != nil {
		t.Fatalf("ResetEvent: %v", err)
	}
	if err := h.close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if signaled() {
		t.Fatal("close is not idempotent: the handle was released twice")
	}
}

func TestFindWinDivertUsesWorkingDirectory(t *testing.T) {
	_ = winDivertLoad()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WinDivert.dll"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(wd, "WinDivert.dll")
	if got := findWinDivert(); got != want {
		t.Fatalf("findWinDivert() = %q, want %q", got, want)
	}
}

func TestFindWinDivertEmptyWhenAbsent(t *testing.T) {
	_ = winDivertLoad()
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	if got := findWinDivert(); got != "" {
		t.Fatalf("findWinDivert() = %q, want %q", got, "")
	}
}

func TestFindWinDivertFallsBackToLoaderSearchPath(t *testing.T) {
	_ = winDivertLoad()

	src := filepath.Join(os.Getenv("SystemRoot"), "System32", "version.dll")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	dllDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dllDir, "WinDivert.dll"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Chdir(t.TempDir())
	t.Setenv("PATH", dllDir)

	t.Cleanup(func() {
		const unchangedRefcount = 0x2
		name, err := windows.UTF16PtrFromString("WinDivert.dll")
		if err != nil {
			return
		}
		var mod windows.Handle
		if err := windows.GetModuleHandleEx(unchangedRefcount, name, &mod); err == nil && mod != 0 {
			_ = windows.FreeLibrary(mod)
		}
	})

	if got := findWinDivert(); got != "WinDivert.dll" {
		t.Fatalf("findWinDivert() = %q, want the bare loader-resolved name", got)
	}
}

func ipv4Packet(t *testing.T, ihlWords int, proto uint8, src, dst uint32, sport, dport uint16, total int) []byte {
	t.Helper()
	hdr := ihlWords * 4
	if total < hdr {
		total = hdr
	}
	pkt := make([]byte, total)
	pkt[0] = 0x40 | byte(ihlWords&0x0F)
	pkt[9] = proto
	if len(pkt) >= 20 {
		binary.BigEndian.PutUint32(pkt[12:16], src)
		binary.BigEndian.PutUint32(pkt[16:20], dst)
	}
	if hdr >= 20 && len(pkt) >= hdr+4 {
		binary.BigEndian.PutUint16(pkt[hdr:hdr+2], sport)
		binary.BigEndian.PutUint16(pkt[hdr+2:hdr+4], dport)
	}
	return pkt
}

func ipv6Packet(t *testing.T, proto uint8, srcHi, dstHi uint32, sport, dport uint16, total int) []byte {
	t.Helper()
	if total < 40 {
		total = 40
	}
	pkt := make([]byte, total)
	pkt[0] = 0x60
	pkt[6] = proto
	binary.BigEndian.PutUint32(pkt[8:12], srcHi)
	binary.BigEndian.PutUint32(pkt[24:28], dstHi)
	if len(pkt) >= 44 {
		binary.BigEndian.PutUint16(pkt[40:42], sport)
		binary.BigEndian.PutUint16(pkt[42:44], dport)
	}
	return pkt
}

func TestParseFlowIPv4(t *testing.T) {
	const src, dst uint32 = 0xC0A8010A, 0x5DB8D822
	const sport, dport uint16 = 5000, 443

	tests := []struct {
		name       string
		pkt        []byte
		outbound   bool
		wantOK     bool
		wantLocalA uint32
		wantRemA   uint32
		wantLPort  uint16
		wantRPort  uint16
		wantProto  uint8
		wantLen    int
	}{
		{
			name:       "outbound tcp",
			pkt:        ipv4Packet(t, 5, 6, src, dst, sport, dport, 64),
			outbound:   true,
			wantOK:     true,
			wantLocalA: src, wantRemA: dst,
			wantLPort: sport, wantRPort: dport,
			wantProto: 6, wantLen: 64,
		},
		{
			name:       "inbound tcp swaps local and remote",
			pkt:        ipv4Packet(t, 5, 6, src, dst, sport, dport, 64),
			outbound:   false,
			wantOK:     true,
			wantLocalA: dst, wantRemA: src,
			wantLPort: dport, wantRPort: sport,
			wantProto: 6, wantLen: 64,
		},
		{
			name:       "outbound udp",
			pkt:        ipv4Packet(t, 5, 17, src, dst, 53, 5353, 48),
			outbound:   true,
			wantOK:     true,
			wantLocalA: src, wantRemA: dst,
			wantLPort: 53, wantRPort: 5353,
			wantProto: 17, wantLen: 48,
		},
		{
			name:       "options in header shift the ports",
			pkt:        ipv4Packet(t, 8, 6, src, dst, sport, dport, 80),
			outbound:   true,
			wantOK:     true,
			wantLocalA: src, wantRemA: dst,
			wantLPort: sport, wantRPort: dport,
			wantProto: 6, wantLen: 80,
		},
		{
			name:       "ihl below minimum is clamped to 20",
			pkt:        ipv4Packet(t, 0, 6, src, dst, sport, dport, 64),
			outbound:   true,
			wantOK:     true,
			wantLocalA: src, wantRemA: dst,
			wantLPort: 0, wantRPort: 0,
			wantProto: 6, wantLen: 64,
		},
		{
			name:       "icmp has no ports",
			pkt:        ipv4Packet(t, 5, 1, src, dst, 0, 0, 40),
			outbound:   true,
			wantOK:     true,
			wantLocalA: src, wantRemA: dst,
			wantProto: 1, wantLen: 40,
		},
		{
			name:       "tcp truncated before ports",
			pkt:        ipv4Packet(t, 5, 6, src, dst, sport, dport, 22),
			outbound:   true,
			wantOK:     true,
			wantLocalA: src, wantRemA: dst,
			wantLPort: 0, wantRPort: 0,
			wantProto: 6, wantLen: 22,
		},
		{
			name:     "too short to be an ip header",
			pkt:      make([]byte, 19),
			outbound: true,
			wantOK:   false,
		},
		{
			name:     "empty packet",
			pkt:      nil,
			outbound: true,
			wantOK:   false,
		},
		{
			name:       "exactly the minimum header",
			pkt:        ipv4Packet(t, 5, 6, src, dst, sport, dport, 20),
			outbound:   true,
			wantOK:     true,
			wantLocalA: src, wantRemA: dst,
			wantProto: 6, wantLen: 20,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			la, ra, lp, rp, proto, l, ok := parseFlow(tt.pkt, tt.outbound, false)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !tt.wantOK {
				return
			}
			if la != tt.wantLocalA || ra != tt.wantRemA {
				t.Fatalf("addrs = (%#x, %#x), want (%#x, %#x)", la, ra, tt.wantLocalA, tt.wantRemA)
			}
			if lp != tt.wantLPort || rp != tt.wantRPort {
				t.Fatalf("ports = (%d, %d), want (%d, %d)", lp, rp, tt.wantLPort, tt.wantRPort)
			}
			if proto != tt.wantProto {
				t.Fatalf("proto = %d, want %d", proto, tt.wantProto)
			}
			if l != tt.wantLen {
				t.Fatalf("length = %d, want %d", l, tt.wantLen)
			}
		})
	}
}

func TestParseFlowIPv4DirectionIsSymmetric(t *testing.T) {
	const a, b uint32 = 0x0A000001, 0x08080808
	out := ipv4Packet(t, 5, 6, a, b, 1111, 2222, 64)
	in := ipv4Packet(t, 5, 6, b, a, 2222, 1111, 64)

	la1, ra1, lp1, rp1, pr1, _, ok1 := parseFlow(out, true, false)
	la2, ra2, lp2, rp2, pr2, _, ok2 := parseFlow(in, false, false)
	if !ok1 || !ok2 {
		t.Fatalf("parse failed: ok1=%v ok2=%v", ok1, ok2)
	}
	k1 := flowKey{proto: pr1, localPort: lp1, remotePort: rp1, localA: la1, remoteA: ra1}
	k2 := flowKey{proto: pr2, localPort: lp2, remotePort: rp2, localA: la2, remoteA: ra2}
	if k1 != k2 {
		t.Fatalf("both directions of one flow must map to the same key: %+v vs %+v", k1, k2)
	}
}

func TestParseFlowIPv6(t *testing.T) {
	const srcHi, dstHi uint32 = 0x20010DB8, 0xFE800000
	const sport, dport uint16 = 6000, 8443

	tests := []struct {
		name      string
		pkt       []byte
		outbound  bool
		wantOK    bool
		wantProto uint8
		wantLPort uint16
		wantRPort uint16
		wantLen   int
	}{
		{
			name:      "outbound tcp",
			pkt:       ipv6Packet(t, 6, srcHi, dstHi, sport, dport, 60),
			outbound:  true,
			wantOK:    true,
			wantProto: 6,
			wantLPort: sport, wantRPort: dport,
			wantLen: 60,
		},
		{
			name:      "inbound udp swaps ports",
			pkt:       ipv6Packet(t, 17, srcHi, dstHi, sport, dport, 60),
			outbound:  false,
			wantOK:    true,
			wantProto: 17,
			wantLPort: dport, wantRPort: sport,
			wantLen: 60,
		},
		{
			name:      "header only, no ports",
			pkt:       ipv6Packet(t, 6, srcHi, dstHi, sport, dport, 40),
			outbound:  true,
			wantOK:    true,
			wantProto: 6,
			wantLen:   40,
		},
		{
			name:     "truncated ipv6 header",
			pkt:      make([]byte, 39),
			outbound: true,
			wantOK:   false,
		},
		{
			name:     "shorter than any ip header",
			pkt:      make([]byte, 12),
			outbound: true,
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, lp, rp, proto, l, ok := parseFlow(tt.pkt, tt.outbound, true)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !tt.wantOK {
				return
			}
			if proto != tt.wantProto {
				t.Fatalf("proto = %d, want %d", proto, tt.wantProto)
			}
			if lp != tt.wantLPort || rp != tt.wantRPort {
				t.Fatalf("ports = (%d, %d), want (%d, %d)", lp, rp, tt.wantLPort, tt.wantRPort)
			}
			if l != tt.wantLen {
				t.Fatalf("length = %d, want %d", l, tt.wantLen)
			}
		})
	}
}

func TestParseFlowIPv6UsesSourceLowWord(t *testing.T) {
	const srcLo uint32 = 0xDEADBEEF
	src := addr6(t, 0x20010DB8, 0, 0, srcLo)
	dst := addr6(t, 0xFE800000, 0, 0, 0x2)
	la, _, _, _, _, _, ok := parseFlow(ipv6TCP(t, src, dst, 1, 2), true, true)
	if !ok {
		t.Fatal("parse failed")
	}
	if la != srcLo {
		t.Fatalf("outbound local addr = %#x, want source low word %#x", la, srcLo)
	}
}

func TestWDAddressFlagAccessors(t *testing.T) {
	tests := []struct {
		name         string
		flags        uint32
		wantLayer    uint8
		wantEvent    uint8
		wantOutbound bool
		wantIPv6     bool
	}{
		{"zero", 0, 0, 0, false, false},
		{"network layer inbound v4", 0x0000, wdLayerNetwork, 0, false, false},
		{"flow layer established", uint32(wdLayerFlow) | uint32(wdEventFlowEstablished)<<8, wdLayerFlow, wdEventFlowEstablished, false, false},
		{"flow layer deleted", uint32(wdLayerFlow) | uint32(wdEventFlowDeleted)<<8, wdLayerFlow, wdEventFlowDeleted, false, false},
		{"outbound bit", 1 << 17, 0, 0, true, false},
		{"ipv6 bit", 1 << 20, 0, 0, false, true},
		{"outbound ipv6", 1<<17 | 1<<20, 0, 0, true, true},
		{"neighbouring bits ignored", 1<<16 | 1<<18 | 1<<19 | 1<<21, 0, 0, false, false},
		{"all fields", 0xFF | 0xEE<<8 | 1<<17 | 1<<20, 0xFF, 0xEE, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := wdAddress{Flags: tt.flags}
			if got := a.layer(); got != tt.wantLayer {
				t.Fatalf("layer = %d, want %d", got, tt.wantLayer)
			}
			if got := a.event(); got != tt.wantEvent {
				t.Fatalf("event = %d, want %d", got, tt.wantEvent)
			}
			if got := a.outbound(); got != tt.wantOutbound {
				t.Fatalf("outbound = %v, want %v", got, tt.wantOutbound)
			}
			if got := a.ipv6(); got != tt.wantIPv6 {
				t.Fatalf("ipv6 = %v, want %v", got, tt.wantIPv6)
			}
		})
	}
}

func TestWDFlowDataFitsUnion(t *testing.T) {
	var a wdAddress
	if got := unsafe.Sizeof(wdFlowData{}); got > uintptr(len(a.Union)) {
		t.Fatalf("sizeof(wdFlowData) = %d, exceeds the %d-byte union", got, len(a.Union))
	}
	if got := unsafe.Offsetof(a.Union); got != 16 {
		t.Fatalf("Union offset = %d, want 16", got)
	}
}

func TestWDAddressFlowOverlay(t *testing.T) {
	var a wdAddress
	sd := a.flow()
	sd.ProcessID = 4321
	sd.Protocol = 6
	sd.LocalPort = 1234
	sd.RemotePort = 443
	sd.LocalAddr[0] = 0x0A000001
	sd.RemoteAddr[0] = 0x5DB8D822

	again := a.flow()
	if again.ProcessID != 4321 || again.Protocol != 6 {
		t.Fatalf("flow overlay lost data: %+v", *again)
	}
	if again.LocalPort != 1234 || again.RemotePort != 443 {
		t.Fatalf("ports lost: %+v", *again)
	}
	if again.LocalAddr[0] != 0x0A000001 || again.RemoteAddr[0] != 0x5DB8D822 {
		t.Fatalf("addrs lost: %+v", *again)
	}
	if a.Union == [64]byte{} {
		t.Fatal("flow() did not write into the union storage")
	}
}

func newTestSniffer() *winDivertSniffer {
	return &winDivertSniffer{
		flows: make(map[flowKey]uint32),
		udp:   make(map[uint16]uint32),
		pids:  make(map[uint32]*pidCounter),
		stop:  make(chan struct{}),
	}
}

func TestSnifferCounterFor(t *testing.T) {
	s := newTestSniffer()
	c1 := s.counterFor(10)
	if c1 == nil {
		t.Fatal("counterFor returned nil")
	}
	if c2 := s.counterFor(10); c1 != c2 {
		t.Fatal("counterFor must return the same counter for the same pid")
	}
	if c3 := s.counterFor(11); c1 == c3 {
		t.Fatal("counterFor must not share counters across pids")
	}

	c1.rx.Add(100)
	c1.tx.Add(200)
	rx, tx, err := s.counters(10)
	if err != nil {
		t.Fatalf("counters: %v", err)
	}
	if rx != 100 || tx != 200 {
		t.Fatalf("counters(10) = (%d, %d), want (100, 200)", rx, tx)
	}
	rx, tx, err = s.counters(999)
	if err != nil || rx != 0 || tx != 0 {
		t.Fatalf("counters for unknown pid = (%d, %d, %v), want zeros", rx, tx, err)
	}
}

func TestSnifferCounterForConcurrent(t *testing.T) {
	s := newTestSniffer()
	const workers = 16
	done := make(chan *pidCounter, workers)
	for i := 0; i < workers; i++ {
		go func() { done <- s.counterFor(7) }()
	}
	first := <-done
	for i := 1; i < workers; i++ {
		if got := <-done; got != first {
			t.Fatal("concurrent counterFor created duplicate counters")
		}
	}
}

func TestSnifferClassify(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	const localPort, remotePort uint16 = 4000, 443
	key := flowKey{proto: 6, localPort: localPort, remotePort: remotePort, localA: localA, remoteA: remoteA}

	tests := []struct {
		name       string
		flows      map[flowKey]uint32
		pkt        []byte
		outbound   bool
		wantPID    uint32
		wantLength int
		wantOK     bool
	}{
		{
			name:       "known outbound flow",
			flows:      map[flowKey]uint32{key: 321},
			pkt:        ipv4TCP(t, localA, remoteA, localPort, remotePort, 100),
			outbound:   true,
			wantPID:    321,
			wantLength: 100,
			wantOK:     true,
		},
		{
			name:       "known inbound flow",
			flows:      map[flowKey]uint32{key: 321},
			pkt:        ipv4TCP(t, remoteA, localA, remotePort, localPort, 80),
			outbound:   false,
			wantPID:    321,
			wantLength: 80,
			wantOK:     true,
		},
		{
			name:       "unknown flow reports length but not ok",
			flows:      map[flowKey]uint32{},
			pkt:        ipv4TCP(t, localA, remoteA, localPort, remotePort, 100),
			outbound:   true,
			wantPID:    0,
			wantLength: 100,
			wantOK:     false,
		},
		{
			name:       "unparseable packet",
			flows:      map[flowKey]uint32{key: 321},
			pkt:        make([]byte, 4),
			outbound:   true,
			wantPID:    0,
			wantLength: 0,
			wantOK:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestSniffer()
			s.flows = tt.flows
			pid, length, ok := s.classify(tt.pkt, tt.outbound, false)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if pid != tt.wantPID {
				t.Fatalf("pid = %d, want %d", pid, tt.wantPID)
			}
			if length != tt.wantLength {
				t.Fatalf("length = %d, want %d", length, tt.wantLength)
			}
		})
	}
}

func TestWDHandleCloseNil(t *testing.T) {
	var h *wdHandle
	if err := h.close(); err != nil {
		t.Fatalf("close on nil handle = %v", err)
	}
	zero := &wdHandle{}
	if err := zero.close(); err != nil {
		t.Fatalf("close on zero handle = %v", err)
	}
}

func TestSnifferCloseWithoutHandles(t *testing.T) {
	s := newTestSniffer()
	if err := s.close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	select {
	case <-s.stop:
	default:
		t.Fatal("close must close the stop channel")
	}
}

func TestDriverAbsentErrorPaths(t *testing.T) {
	if winDivertAvailable() {
		t.Log("WinDivert present; driver-absent error paths are not reachable here")
		return
	}
	if _, err := winDivertOpen("true", wdLayerNetwork, 0, 0); err == nil {
		t.Fatal("winDivertOpen without the driver must fail")
	}
	if _, err := newWinDivertSniffer(); err == nil {
		t.Fatal("newWinDivertSniffer without the driver must fail")
	}
	m := &winMonitor{}
	if _, _, err := m.AppCounters(1); err == nil {
		t.Fatal("AppCounters without the driver must fail")
	}
	if m.sniff != nil {
		t.Fatal("failed sniffer construction must not be cached")
	}
}

func TestWinDivertLoadIsStable(t *testing.T) {
	first := winDivertLoad()
	second := winDivertLoad()
	if (first == nil) != (second == nil) {
		t.Fatalf("winDivertLoad is not idempotent: %v then %v", first, second)
	}
	if first != nil && first != errNoDriver {
		t.Logf("winDivertLoad failed with %v", first)
	}
	if got := winDivertAvailable(); got != (first == nil) {
		t.Fatalf("winDivertAvailable = %v, want %v", got, first == nil)
	}
}

func TestWinDivertAddr6IsReversedWordOrder(t *testing.T) {
	v4mapped := addr6(t, 0, 0, 0x0000FFFF, 0x0A000001)
	got := windivertAddr6(v4mapped)
	if got[0] != 0x0A000001 {
		t.Fatalf("Addr[0] = %#x, want the IPv4 address %#x for a v4-mapped address", got[0], 0x0A000001)
	}
	if got[1] != 0x0000FFFF {
		t.Fatalf("Addr[1] = %#x, want %#x", got[1], 0x0000FFFF)
	}
}

func TestFlowDeletedRemovesEntry(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	flowH := newFakeDivert()
	s := newTestSniffer()
	s.sockH = flowH
	s.wg.Add(1)
	go s.runSockets()
	t.Cleanup(func() { _ = s.close() })

	pkt := ipv4TCP(t, localA, remoteA, 4000, 443, 100)
	established := flowAddr(wdEventFlowEstablished, 321, 6, localA, remoteA, 4000, 443)
	deleted := flowAddr(wdEventFlowDeleted, 321, 6, localA, remoteA, 4000, 443)

	if !flowH.push(fakePacket{addr: established}, 2*time.Second) || !flowH.push(fakePacket{addr: wdAddress{}}, 2*time.Second) {
		t.Fatal("flow events were never read")
	}
	if pid, _, ok := s.classify(pkt, true, false); !ok || pid != 321 {
		t.Fatalf("an established flow must be attributed: pid=%d ok=%v", pid, ok)
	}
	if !flowH.push(fakePacket{addr: deleted}, 2*time.Second) || !flowH.push(fakePacket{addr: wdAddress{}}, 2*time.Second) {
		t.Fatal("flow events were never read")
	}
	if pid, _, ok := s.classify(pkt, true, false); ok {
		t.Fatalf("a deleted flow is still attributed to pid %d", pid)
	}
}

func TestWinDivertFlowLayerConstantsMatchDriverNumbering(t *testing.T) {
	if wdLayerNetwork != 0 || wdLayerFlow != 2 {
		t.Fatalf("layers network=%d flow=%d, want 0 and 2 (WINDIVERT_LAYER_NETWORK, WINDIVERT_LAYER_FLOW)", wdLayerNetwork, wdLayerFlow)
	}
	if wdEventFlowEstablished != 1 || wdEventFlowDeleted != 2 {
		t.Fatalf("flow events established=%d deleted=%d, want 1 and 2", wdEventFlowEstablished, wdEventFlowDeleted)
	}
}

func TestFlowDeletedKeepsEntryOfNewerOwner(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	flows := map[flowKey]uint32{}
	first := flowAddr(wdEventFlowEstablished, 100, 6, localA, remoteA, 4000, 443)
	second := flowAddr(wdEventFlowEstablished, 200, 6, localA, remoteA, 4000, 443)
	lateDelete := flowAddr(wdEventFlowDeleted, 100, 6, localA, remoteA, 4000, 443)
	applyFlowEvent(flows, &first)
	applyFlowEvent(flows, &second)
	applyFlowEvent(flows, &lateDelete)
	key := flowKey{proto: 6, localPort: 4000, remotePort: 443, localA: localA, remoteA: remoteA}
	if pid, ok := flows[key]; !ok || pid != 200 {
		t.Fatalf("a late delete of the previous owner removed the new flow: pid=%d ok=%v", pid, ok)
	}
	ownDelete := flowAddr(wdEventFlowDeleted, 200, 6, localA, remoteA, 4000, 443)
	applyFlowEvent(flows, &ownDelete)
	if len(flows) != 0 {
		t.Fatalf("flow table still holds %d entries after its owner deleted the flow", len(flows))
	}
	unknown := flowAddr(7, 200, 6, localA, remoteA, 4000, 443)
	applyFlowEvent(flows, &unknown)
	if len(flows) != 0 {
		t.Fatal("an unrelated event number changed the flow table")
	}
}

func TestPreexistingConnectionsSeededOnSnifferStart(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	installFakeDivert(t)
	prev := connSnapshot
	t.Cleanup(func() { connSnapshot = prev })
	connSnapshot = func() connSeed {
		seed := newConnSeed()
		seed.flows[flowKey{proto: protoTCP, localPort: 4000, remotePort: 443, localA: localA, remoteA: remoteA}] = 77
		seed.udp[5353] = 78
		return seed
	}
	s, err := newWinDivertSniffer()
	if err != nil {
		t.Fatalf("newWinDivertSniffer: %v", err)
	}
	t.Cleanup(func() { _ = s.close() })

	if pid, _, ok := s.classify(ipv4TCP(t, localA, remoteA, 4000, 443, 100), true, false); !ok || pid != 77 {
		t.Fatalf("a connection that existed before the sniffer started is not attributed: pid=%d ok=%v", pid, ok)
	}
	udp := ipv4Packet(t, 5, 17, 0x08080808, localA, 53, 5353, 64)
	if pid, _, ok := s.classify(udp, false, false); !ok || pid != 78 {
		t.Fatalf("a datagram to a UDP port bound before the sniffer started is not attributed: pid=%d ok=%v", pid, ok)
	}
}

func TestFlowLayerHandleIsOpenedSniffingAndReceiveOnly(t *testing.T) {
	prevLoad, prevOpen := divertLoad, divertOpen
	t.Cleanup(func() { divertLoad, divertOpen = prevLoad, prevOpen })
	divertLoad = func() error { return nil }
	var flowFlags []uint64
	divertOpen = func(_ string, layer int, _ int16, flags uint64) (divertHandle, error) {
		if layer == wdLayerFlow {
			flowFlags = append(flowFlags, flags)
		}
		return newFakeDivert(), nil
	}
	s, err := newWinDivertSniffer()
	if err != nil {
		t.Fatalf("newWinDivertSniffer: %v", err)
	}
	t.Cleanup(func() { _ = s.close() })

	const sniff, recvOnly, sendOnly uint64 = 0x0001, 0x0004, 0x0008
	if len(flowFlags) != 1 {
		t.Fatalf("flow layer opened %d times, want 1", len(flowFlags))
	}
	if got := flowFlags[0]; got != sniff|recvOnly || got&sendOnly != 0 {
		t.Fatalf("flow layer flags = %#x, the driver only accepts sniff|recv-only (%#x) on that layer", got, sniff|recvOnly)
	}
}

func TestSnifferPacketLoopSurvivesRecoverableErrors(t *testing.T) {
	const localA, remoteA uint32 = 0x0A000001, 0x5DB8D822
	netH := newFakeDivert()
	s := newTestSniffer()
	s.netH = netH
	s.flows[flowKey{proto: 6, localPort: 4000, remotePort: 443, localA: localA, remoteA: remoteA}] = 9
	s.wg.Add(1)
	go s.runPackets()
	t.Cleanup(func() { _ = s.close() })

	for _, e := range []error{errnoInsufficientBuffer, errnoHostUnreachable} {
		if !netH.push(fakePacket{err: e}, 2*time.Second) {
			t.Fatal("the packet loop never read from the handle")
		}
	}
	if !netH.push(fakePacket{data: ipv4TCP(t, localA, remoteA, 4000, 443, 100), addr: netAddr(true)}, 2*time.Second) ||
		!netH.push(fakePacket{data: ipv4TCP(t, remoteA, localA, 443, 4000, 40), addr: netAddr(false)}, 2*time.Second) {
		t.Fatal("the packet loop stopped after a recoverable error")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rx, tx, _ := s.counters(9); rx == 40 && tx == 100 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	rx, tx, _ := s.counters(9)
	t.Fatalf("counters = (%d, %d), want (40, 100)", rx, tx)
}

func tcp4Row(state uint32, local [4]byte, lport uint16, remote [4]byte, rport uint16, pid uint32) []byte {
	row := make([]byte, 24)
	binary.LittleEndian.PutUint32(row[0:4], state)
	copy(row[4:8], local[:])
	binary.BigEndian.PutUint16(row[8:10], lport)
	copy(row[12:16], remote[:])
	binary.BigEndian.PutUint16(row[16:18], rport)
	binary.LittleEndian.PutUint32(row[20:24], pid)
	return row
}

func ownerTableBytes(rows ...[]byte) []byte {
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, uint32(len(rows)))
	for _, r := range rows {
		buf = append(buf, r...)
	}
	return buf
}

func TestParseTCPOwnerTableIPv4(t *testing.T) {
	buf := ownerTableBytes(
		tcp4Row(5, [4]byte{10, 0, 0, 1}, 4000, [4]byte{93, 184, 216, 34}, 443, 900),
		tcp4Row(mibTCPStateListen, [4]byte{0, 0, 0, 0}, 8080, [4]byte{0, 0, 0, 0}, 0, 901),
	)
	out := map[flowKey]uint32{}
	parseTCPOwnerTable(buf, false, out)
	if len(out) != 1 {
		t.Fatalf("parsed %d flows, want 1 (listeners are skipped): %+v", len(out), out)
	}
	la, ra, lp, rp, proto, _, ok := parseFlow(ipv4TCP(t, 0x0A000001, 0x5DB8D822, 4000, 443, 60), true, false)
	if !ok {
		t.Fatal("parseFlow failed")
	}
	if pid := out[flowKey{proto: proto, localPort: lp, remotePort: rp, localA: la, remoteA: ra}]; pid != 900 {
		t.Fatalf("the table row and a packet of the same connection must share a key: %+v", out)
	}
}

func TestParseTCPOwnerTableIPv6(t *testing.T) {
	local := addr6(t, 0x20010db8, 0, 0, 0x1)
	remote := addr6(t, 0x26064700, 0, 0, 0x681085e5)
	row := make([]byte, 56)
	copy(row[0:16], local[:])
	binary.BigEndian.PutUint16(row[20:22], 4000)
	copy(row[24:40], remote[:])
	binary.BigEndian.PutUint16(row[44:46], 443)
	binary.LittleEndian.PutUint32(row[48:52], 5)
	binary.LittleEndian.PutUint32(row[52:56], 902)

	out := map[flowKey]uint32{}
	parseTCPOwnerTable(ownerTableBytes(row), true, out)
	la, ra, lp, rp, proto, _, ok := parseFlow(ipv6TCP(t, local, remote, 4000, 443), true, true)
	if !ok {
		t.Fatal("parseFlow failed")
	}
	if pid := out[flowKey{proto: proto, localPort: lp, remotePort: rp, localA: la, remoteA: ra}]; pid != 902 {
		t.Fatalf("the IPv6 table row and a packet of the same connection must share a key: %+v", out)
	}
}

func TestParseUDPOwnerTable(t *testing.T) {
	v4 := make([]byte, 12)
	binary.BigEndian.PutUint16(v4[4:6], 5353)
	binary.LittleEndian.PutUint32(v4[8:12], 31)
	v6 := make([]byte, 28)
	binary.BigEndian.PutUint16(v6[20:22], 546)
	binary.LittleEndian.PutUint32(v6[24:28], 32)

	out := map[uint16]uint32{}
	parseUDPOwnerTable(ownerTableBytes(v4), false, out)
	parseUDPOwnerTable(ownerTableBytes(v6), true, out)
	if out[5353] != 31 || out[546] != 32 || len(out) != 2 {
		t.Fatalf("udp ports = %+v, want 5353->31 and 546->32", out)
	}
}

func TestOwnerTableParsersTolerateTruncatedBuffers(t *testing.T) {
	flows := map[flowKey]uint32{}
	udp := map[uint16]uint32{}
	parseTCPOwnerTable(nil, false, flows)
	parseTCPOwnerTable([]byte{9, 0, 0, 0, 1, 2, 3}, false, flows)
	parseTCPOwnerTable([]byte{9, 0, 0, 0}, true, flows)
	parseUDPOwnerTable([]byte{1, 0}, false, udp)
	parseUDPOwnerTable([]byte{2, 0, 0, 0, 1}, true, udp)
	if len(flows) != 0 || len(udp) != 0 {
		t.Fatalf("truncated tables produced entries: %+v %+v", flows, udp)
	}
}

func TestSnapshotConnectionsSeesLiveLoopbackSockets(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case c := <-accepted:
		defer c.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("the loopback connection was never accepted")
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	seed := snapshotConnections()
	local := conn.LocalAddr().(*net.TCPAddr)
	remote := conn.RemoteAddr().(*net.TCPAddr)
	pkt := ipv4TCP(t, binary.BigEndian.Uint32(local.IP.To4()), binary.BigEndian.Uint32(remote.IP.To4()), uint16(local.Port), uint16(remote.Port), 60)
	la, ra, lp, rp, proto, _, ok := parseFlow(pkt, true, false)
	if !ok {
		t.Fatal("parseFlow failed")
	}
	self := uint32(os.Getpid())
	if pid, found := seed.flows[flowKey{proto: proto, localPort: lp, remotePort: rp, localA: la, remoteA: ra}]; !found || pid != self {
		t.Fatalf("the open loopback connection is missing from the snapshot or has a foreign owner: pid=%d found=%v self=%d", pid, found, self)
	}
	if pid := seed.udp[uint16(pc.LocalAddr().(*net.UDPAddr).Port)]; pid != self {
		t.Fatalf("the bound UDP port is attributed to pid %d, want %d", pid, self)
	}
}
