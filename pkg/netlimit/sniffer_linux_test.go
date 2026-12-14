//go:build linux

package netlimit

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type fakePacketSource struct {
	receiving atomic.Int32
	closedMid atomic.Bool
	closed    atomic.Bool
	calls     atomic.Int32
	err       error
}

func (f *fakePacketSource) recv([]byte) (int, int, bool, error) {
	f.receiving.Add(1)
	defer f.receiving.Add(-1)
	f.calls.Add(1)
	time.Sleep(2 * time.Millisecond)
	if f.err != nil {
		return 0, 0, false, f.err
	}
	return 0, 0, false, errSniffTimeout
}

func (f *fakePacketSource) close() error {
	if f.receiving.Load() != 0 {
		f.closedMid.Store(true)
	}
	f.closed.Store(true)
	return nil
}

func newTestLinuxSniffer(src packetSource) *linuxSniffer {
	return &linuxSniffer{
		src:       src,
		watch:     make(map[int32]bool),
		ports:     make(map[portKey]int32),
		pidByPort: make(map[int32]*pidCounter),
		stop:      make(chan struct{}),
	}
}

func rawIPv4(proto uint8, sport, dport uint16, total int) []byte {
	pkt := make([]byte, total)
	pkt[0] = 0x45
	pkt[9] = proto
	binary.BigEndian.PutUint16(pkt[20:22], sport)
	binary.BigEndian.PutUint16(pkt[22:24], dport)
	return pkt
}

func rawIPv6(proto uint8, sport, dport uint16, total int) []byte {
	pkt := make([]byte, total)
	pkt[0] = 0x60
	pkt[6] = proto
	binary.BigEndian.PutUint16(pkt[40:42], sport)
	binary.BigEndian.PutUint16(pkt[42:44], dport)
	return pkt
}

func closeWithin(t *testing.T, s *linuxSniffer, d time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("close: %v", err)
		}
	case <-time.After(d):
		t.Fatal("close did not return: the packet loop is still blocked in its read")
	}
}

func TestLinuxSnifferPacketLoopStopsAfterReceiveTimeout(t *testing.T) {
	src := &fakePacketSource{}
	s := newTestLinuxSniffer(src)
	s.wg.Add(1)
	go s.packetLoop()
	deadline := time.Now().Add(2 * time.Second)
	for src.calls.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if src.calls.Load() < 3 {
		t.Fatal("the packet loop gave up after a read timeout instead of polling again")
	}
	closeWithin(t, s, 2*time.Second)
	if !src.closed.Load() {
		t.Fatal("close left the packet socket open")
	}
	if src.closedMid.Load() {
		t.Fatal("the packet socket was closed while the loop was still reading from it")
	}
}

func TestLinuxSnifferPacketLoopExitsOnSocketError(t *testing.T) {
	src := &fakePacketSource{err: errors.New("bad descriptor")}
	s := newTestLinuxSniffer(src)
	s.wg.Add(1)
	go s.packetLoop()
	deadline := time.Now().Add(2 * time.Second)
	for src.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	closeWithin(t, s, 2*time.Second)
	if got := src.calls.Load(); got != 1 {
		t.Fatalf("the loop read %d times from a broken socket, want 1", got)
	}
}

func TestLinuxSnifferCloseReturnsWithoutTraffic(t *testing.T) {
	prev := ifaceIndex
	t.Cleanup(func() { ifaceIndex = prev })
	ifaceIndex = func(string) int { return 0 }
	s, err := newLinuxSniffer()
	if err != nil {
		t.Skip("packet sockets are not permitted here")
	}
	closeWithin(t, s, 3*time.Second)
}

func TestAttributeDistinguishesTCPAndUDP(t *testing.T) {
	s := newTestLinuxSniffer(&fakePacketSource{})
	s.ports[portKey{proto: protoUDP, port: 5353}] = 41

	s.attribute(rawIPv4(protoTCP, 5353, 443, 100), true, 2)
	s.attribute(rawIPv6(protoTCP, 443, 5353, 100), false, 2)
	if rx, tx, _ := s.counters(41); rx != 0 || tx != 0 {
		t.Fatalf("TCP traffic on a port the process only holds for UDP was counted: rx=%d tx=%d", rx, tx)
	}

	s.attribute(rawIPv4(protoUDP, 5353, 53, 80), true, 2)
	s.attribute(rawIPv4(protoUDP, 53, 5353, 60), false, 2)
	if rx, tx, _ := s.counters(41); rx != 60 || tx != 80 {
		t.Fatalf("UDP counters = (%d, %d), want (60, 80)", rx, tx)
	}
}

func TestAttributeIgnoresIfbInterface(t *testing.T) {
	s := newTestLinuxSniffer(&fakePacketSource{})
	s.ports[portKey{proto: protoTCP, port: 4000}] = 42
	s.ifbIndex.Store(9)

	s.attribute(rawIPv4(protoTCP, 443, 4000, 1000), false, 2)
	s.attribute(rawIPv4(protoTCP, 443, 4000, 1000), true, 9)
	s.attribute(rawIPv4(protoTCP, 443, 4000, 1000), false, 9)
	if rx, tx, _ := s.counters(42); rx != 1000 || tx != 0 {
		t.Fatalf("counters = (%d, %d), want (1000, 0): the copy redirected through the ifb device must not be counted again", rx, tx)
	}
}

func TestAttributeDualStackSocketIPv4Traffic(t *testing.T) {
	dir := t.TempDir()
	tcp6 := "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 777 1 0000000000000000 100 0 0 10 0\n" +
		"   1: 0000000000000000FFFF00000100007F:2328 0000000000000000FFFF00000100007F:C350 01 00000000:00000000 00:00000000 00000000  1000        0 778 1 0000000000000000 20 4 30 10 -1\n"
	path := filepath.Join(dir, "tcp6")
	if err := os.WriteFile(path, []byte(tcp6), 0o644); err != nil {
		t.Fatal(err)
	}
	ports := make(map[portKey]int32)
	parsePortsFile(path, protoTCP, map[string]int32{"777": 43, "778": 43}, ports)

	s := newTestLinuxSniffer(&fakePacketSource{})
	s.ports = ports
	s.attribute(rawIPv4(protoTCP, 50000, 8080, 500), false, 2)
	s.attribute(rawIPv4(protoTCP, 9000, 50000, 300), true, 2)
	s.attribute(rawIPv6(protoTCP, 8080, 50000, 200), true, 2)
	if rx, tx, _ := s.counters(43); rx != 500 || tx != 500 {
		t.Fatalf("counters = (%d, %d), want (500, 500): IPv4 packets of a dual-stack socket belong to its owner", rx, tx)
	}
}

func TestParsePortsFileKeepsProtocolsApart(t *testing.T) {
	dir := t.TempDir()
	line := "   0: 0100007F:14E9 00000000:0000 07 00000000:00000000 00:00000000 00000000  1000        0 900 2 0000000000000000 0\n"
	header := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n"
	path := filepath.Join(dir, "udp")
	if err := os.WriteFile(path, []byte(header+line+"garbage\n   1: nocolon x x x x x x x 900\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ports := make(map[portKey]int32)
	parsePortsFile(path, protoUDP, map[string]int32{"900": 44}, ports)
	parsePortsFile(filepath.Join(dir, "missing"), protoTCP, map[string]int32{"900": 44}, ports)
	if len(ports) != 1 || ports[portKey{proto: protoUDP, port: 0x14E9}] != 44 {
		t.Fatalf("ports = %+v, want only udp/5353 for pid 44", ports)
	}
}
