//go:build windows

package netlimit

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wdLayerNetwork = 0
	wdLayerFlow    = 2

	wdFlagSniff    = 0x0001
	wdFlagRecvOnly = 0x0004

	wdEventFlowEstablished = 1
	wdEventFlowDeleted     = 2

	protoTCP = 6
	protoUDP = 17
)

type wdAddress struct {
	Timestamp int64
	Flags     uint32
	Reserved2 uint32
	Union     [64]byte
}

func (a *wdAddress) layer() uint8   { return uint8(a.Flags & 0xFF) }
func (a *wdAddress) event() uint8   { return uint8((a.Flags >> 8) & 0xFF) }
func (a *wdAddress) outbound() bool { return (a.Flags>>17)&1 == 1 }
func (a *wdAddress) ipv6() bool     { return (a.Flags>>20)&1 == 1 }

type wdFlowData struct {
	EndpointID       uint64
	ParentEndpointID uint64
	ProcessID        uint32
	LocalAddr        [4]uint32
	RemoteAddr       [4]uint32
	LocalPort        uint16
	RemotePort       uint16
	Protocol         uint8
}

func (a *wdAddress) flow() *wdFlowData {
	return (*wdFlowData)(unsafe.Pointer(&a.Union[0]))
}

var (
	wdOnce  sync.Once
	wdDLL   *windows.LazyDLL
	wdErr   error
	wdOpen  *windows.LazyProc
	wdRecv  *windows.LazyProc
	wdSend  *windows.LazyProc
	wdClose *windows.LazyProc
)

func winDivertLoad() error {
	wdOnce.Do(func() {
		path := findWinDivert()
		if path == "" {
			wdErr = errNoDriver
			return
		}
		wdDLL = windows.NewLazyDLL(path)
		if err := wdDLL.Load(); err != nil {
			wdErr = errNoDriver
			return
		}
		wdOpen = wdDLL.NewProc("WinDivertOpen")
		wdRecv = wdDLL.NewProc("WinDivertRecv")
		wdSend = wdDLL.NewProc("WinDivertSend")
		wdClose = wdDLL.NewProc("WinDivertClose")
	})
	return wdErr
}

func findWinDivert() string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "WinDivert.dll"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "WinDivert.dll"))
	}
	candidates = append(candidates, "WinDivert.dll")
	for _, c := range candidates {
		if c == "WinDivert.dll" {
			if _, err := windows.LoadLibrary(c); err == nil {
				return c
			}
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

func winDivertAvailable() bool {
	return winDivertLoad() == nil
}

type divertHandle interface {
	recv(buf []byte, addr *wdAddress) (int, error)
	send(buf []byte, addr *wdAddress) (int, error)
	close() error
}

var (
	divertLoad = winDivertLoad
	divertOpen = func(filter string, layer int, priority int16, flags uint64) (divertHandle, error) {
		h, err := winDivertOpen(filter, layer, priority, flags)
		if err != nil {
			return nil, err
		}
		return h, nil
	}
)

type wdHandle struct {
	h atomic.Uintptr
}

func newWDHandle(h windows.Handle) *wdHandle {
	w := &wdHandle{}
	w.h.Store(uintptr(h))
	return w
}

func winDivertOpen(filter string, layer int, priority int16, flags uint64) (*wdHandle, error) {
	if err := winDivertLoad(); err != nil {
		return nil, err
	}
	fptr, err := windows.BytePtrFromString(filter)
	if err != nil {
		return nil, err
	}
	r, _, e := wdOpen.Call(
		uintptr(unsafe.Pointer(fptr)),
		uintptr(layer),
		uintptr(priority),
		uintptr(flags),
	)
	h := windows.Handle(r)
	if h == windows.InvalidHandle {
		if e != nil && e != syscall.Errno(0) {
			return nil, e
		}
		return nil, errNoDriver
	}
	return newWDHandle(h), nil
}

func (w *wdHandle) recv(buf []byte, addr *wdAddress) (int, error) {
	h := w.h.Load()
	if h == 0 {
		return 0, errnoInvalidHandle
	}
	var recvLen uint32
	var pbuf unsafe.Pointer
	var blen uintptr
	if len(buf) > 0 {
		pbuf = unsafe.Pointer(&buf[0])
		blen = uintptr(len(buf))
	}
	r, _, e := wdRecv.Call(
		h,
		uintptr(pbuf),
		blen,
		uintptr(unsafe.Pointer(&recvLen)),
		uintptr(unsafe.Pointer(addr)),
	)
	if r == 0 {
		if e != nil && e != syscall.Errno(0) {
			return 0, e
		}
		return 0, errNoDriver
	}
	return int(recvLen), nil
}

func (w *wdHandle) send(buf []byte, addr *wdAddress) (int, error) {
	h := w.h.Load()
	if h == 0 {
		return 0, errnoInvalidHandle
	}
	var sendLen uint32
	var pbuf unsafe.Pointer
	if len(buf) > 0 {
		pbuf = unsafe.Pointer(&buf[0])
	}
	r, _, e := wdSend.Call(
		h,
		uintptr(pbuf),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&sendLen)),
		uintptr(unsafe.Pointer(addr)),
	)
	if r == 0 {
		if e != nil && e != syscall.Errno(0) {
			return 0, e
		}
		return 0, errNoDriver
	}
	return int(sendLen), nil
}

func (w *wdHandle) close() error {
	if w == nil {
		return nil
	}
	if h := w.h.Swap(0); h != 0 {
		wdClose.Call(h) //nolint:errcheck
	}
	return nil
}

type winDivertSniffer struct {
	sockH divertHandle
	netH  divertHandle

	mu    sync.RWMutex
	flows map[flowKey]uint32
	udp   map[uint16]uint32
	pids  map[uint32]*pidCounter

	stop chan struct{}
	wg   sync.WaitGroup
}

type flowKey struct {
	proto           uint8
	localPort       uint16
	remotePort      uint16
	localA, remoteA uint32
}

func newWinDivertSniffer() (*winDivertSniffer, error) {
	if err := divertLoad(); err != nil {
		return nil, err
	}
	sockH, err := divertOpen("true", wdLayerFlow, 0, wdFlagSniff|wdFlagRecvOnly)
	if err != nil {
		return nil, err
	}
	netH, err := divertOpen("ip or ipv6", wdLayerNetwork, -1000, wdFlagSniff)
	if err != nil {
		sockH.close() //nolint:errcheck
		return nil, err
	}
	s := &winDivertSniffer{
		sockH: sockH,
		netH:  netH,
		flows: make(map[flowKey]uint32),
		udp:   make(map[uint16]uint32),
		pids:  make(map[uint32]*pidCounter),
		stop:  make(chan struct{}),
	}
	connSnapshot().mergeInto(s.flows, s.udp)
	s.wg.Add(2)
	go s.runSockets()
	go s.runPackets()
	return s, nil
}

func applyFlowEvent(flows map[flowKey]uint32, addr *wdAddress) {
	fd := addr.flow()
	key := flowKey{
		proto:      fd.Protocol,
		localPort:  fd.LocalPort,
		remotePort: fd.RemotePort,
		localA:     fd.LocalAddr[0],
		remoteA:    fd.RemoteAddr[0],
	}
	switch addr.event() {
	case wdEventFlowEstablished:
		flows[key] = fd.ProcessID
	case wdEventFlowDeleted:
		if pid, ok := flows[key]; ok && pid == fd.ProcessID {
			delete(flows, key)
		}
	}
}

func lookupFlow(flows map[flowKey]uint32, udp map[uint16]uint32, key flowKey) (uint32, bool) {
	if pid, ok := flows[key]; ok {
		return pid, true
	}
	if key.proto == protoUDP {
		pid, ok := udp[key.localPort]
		return pid, ok
	}
	return 0, false
}

func (s *winDivertSniffer) stopped() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}

func (s *winDivertSniffer) runSockets() {
	defer s.wg.Done()
	var addr wdAddress
	fails := 0
	for {
		if s.stopped() {
			return
		}
		if _, err := s.sockH.recv(nil, &addr); err != nil {
			fails++
			if s.stopped() || recvFatal(err) || fails >= shapeMaxRecvFails {
				return
			}
			continue
		}
		fails = 0
		if addr.layer() != wdLayerFlow {
			continue
		}
		s.mu.Lock()
		applyFlowEvent(s.flows, &addr)
		s.mu.Unlock()
	}
}

func (s *winDivertSniffer) runPackets() {
	defer s.wg.Done()
	buf := make([]byte, wdMTUMax)
	var addr wdAddress
	fails := 0
	for {
		if s.stopped() {
			return
		}
		n, err := s.netH.recv(buf, &addr)
		if err != nil {
			if recvOversize(err) && !s.stopped() {
				continue
			}
			fails++
			if s.stopped() || recvFatal(err) || fails >= shapeMaxRecvFails {
				return
			}
			continue
		}
		fails = 0
		pid, length, ok := s.classify(buf[:n], addr.outbound(), addr.ipv6())
		if !ok {
			continue
		}
		c := s.counterFor(pid)
		if addr.outbound() {
			c.tx.Add(uint64(length))
		} else {
			c.rx.Add(uint64(length))
		}
	}
}

func (s *winDivertSniffer) classify(pkt []byte, outbound, isv6 bool) (pid uint32, length int, ok bool) {
	la, ra, lp, rp, proto, l, parsed := parseFlow(pkt, outbound, isv6)
	if !parsed {
		return 0, 0, false
	}
	key := flowKey{proto: proto, localPort: lp, remotePort: rp, localA: la, remoteA: ra}
	s.mu.RLock()
	p, found := lookupFlow(s.flows, s.udp, key)
	s.mu.RUnlock()
	if !found {
		return 0, l, false
	}
	return p, l, true
}

func (s *winDivertSniffer) counterFor(pid uint32) *pidCounter {
	s.mu.RLock()
	c := s.pids[pid]
	s.mu.RUnlock()
	if c != nil {
		return c
	}
	s.mu.Lock()
	c = s.pids[pid]
	if c == nil {
		c = &pidCounter{}
		s.pids[pid] = c
	}
	s.mu.Unlock()
	return c
}

func (s *winDivertSniffer) counters(pid int32) (rx, tx uint64, err error) {
	c := s.counterFor(uint32(pid))
	return c.rx.Load(), c.tx.Load(), nil
}

func (s *winDivertSniffer) close() error {
	close(s.stop)
	if s.netH != nil {
		s.netH.close() //nolint:errcheck
	}
	if s.sockH != nil {
		s.sockH.close() //nolint:errcheck
	}
	s.wg.Wait()
	return nil
}

func parseFlow(pkt []byte, outbound, isv6 bool) (localA, remoteA uint32, localPort, remotePort uint16, proto uint8, length int, ok bool) {
	if len(pkt) < 20 {
		return
	}
	length = len(pkt)
	var srcA, dstA uint32
	var hdrLen int
	if isv6 {
		if len(pkt) < 40 {
			return
		}
		proto = pkt[6]
		srcA = binary.BigEndian.Uint32(pkt[20:24])
		dstA = binary.BigEndian.Uint32(pkt[36:40])
		hdrLen = 40
	} else {
		proto = pkt[9]
		srcA = binary.BigEndian.Uint32(pkt[12:16])
		dstA = binary.BigEndian.Uint32(pkt[16:20])
		hdrLen = int(pkt[0]&0x0F) * 4
		if hdrLen < 20 {
			hdrLen = 20
		}
	}
	var srcPort, dstPort uint16
	if proto == protoTCP || proto == protoUDP {
		if len(pkt) >= hdrLen+4 {
			srcPort = binary.BigEndian.Uint16(pkt[hdrLen : hdrLen+2])
			dstPort = binary.BigEndian.Uint16(pkt[hdrLen+2 : hdrLen+4])
		}
	}
	if outbound {
		localA, remoteA = srcA, dstA
		localPort, remotePort = srcPort, dstPort
	} else {
		localA, remoteA = dstA, srcA
		localPort, remotePort = dstPort, srcPort
	}
	ok = true
	return
}

const (
	tcpTableOwnerPidAll = 5
	udpTableOwnerPid    = 1
	mibTCPStateListen   = 2
)

var (
	procGetExtendedTCPTable = modiphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUDPTable = modiphlpapi.NewProc("GetExtendedUdpTable")

	connSnapshot = snapshotConnections
)

type connSeed struct {
	flows map[flowKey]uint32
	udp   map[uint16]uint32
}

func newConnSeed() connSeed {
	return connSeed{flows: make(map[flowKey]uint32), udp: make(map[uint16]uint32)}
}

func (c connSeed) mergeInto(flows map[flowKey]uint32, udp map[uint16]uint32) {
	for k, pid := range c.flows {
		flows[k] = pid
	}
	for port, pid := range c.udp {
		udp[port] = pid
	}
}

func snapshotConnections() connSeed {
	seed := newConnSeed()
	parseTCPOwnerTable(ownerTable(procGetExtendedTCPTable, windows.AF_INET, tcpTableOwnerPidAll), false, seed.flows)
	parseTCPOwnerTable(ownerTable(procGetExtendedTCPTable, windows.AF_INET6, tcpTableOwnerPidAll), true, seed.flows)
	parseUDPOwnerTable(ownerTable(procGetExtendedUDPTable, windows.AF_INET, udpTableOwnerPid), false, seed.udp)
	parseUDPOwnerTable(ownerTable(procGetExtendedUDPTable, windows.AF_INET6, udpTableOwnerPid), true, seed.udp)
	return seed
}

func ownerTable(proc *windows.LazyProc, family, class uint32) []byte {
	var buf []byte
	var size uint32
	for range 4 {
		var p unsafe.Pointer
		if len(buf) > 0 {
			p = unsafe.Pointer(&buf[0])
		}
		r, _, _ := proc.Call(uintptr(p), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), uintptr(class), 0)
		if r == 0 {
			return buf
		}
		if syscall.Errno(r) != errnoInsufficientBuffer || size == 0 {
			return nil
		}
		buf = make([]byte, size+1024)
		size = uint32(len(buf))
	}
	return nil
}

func tableRows(buf []byte, rowSize int) [][]byte {
	if len(buf) < 4 {
		return nil
	}
	n := int(binary.LittleEndian.Uint32(buf[:4]))
	rows := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		off := 4 + i*rowSize
		if off+rowSize > len(buf) {
			break
		}
		rows = append(rows, buf[off:off+rowSize])
	}
	return rows
}

func parseTCPOwnerTable(buf []byte, v6 bool, out map[flowKey]uint32) {
	if v6 {
		for _, row := range tableRows(buf, 56) {
			if binary.LittleEndian.Uint32(row[48:52]) == mibTCPStateListen {
				continue
			}
			out[flowKey{
				proto:      protoTCP,
				localA:     binary.BigEndian.Uint32(row[12:16]),
				localPort:  binary.BigEndian.Uint16(row[20:22]),
				remoteA:    binary.BigEndian.Uint32(row[36:40]),
				remotePort: binary.BigEndian.Uint16(row[44:46]),
			}] = binary.LittleEndian.Uint32(row[52:56])
		}
		return
	}
	for _, row := range tableRows(buf, 24) {
		if binary.LittleEndian.Uint32(row[0:4]) == mibTCPStateListen {
			continue
		}
		out[flowKey{
			proto:      protoTCP,
			localA:     binary.BigEndian.Uint32(row[4:8]),
			localPort:  binary.BigEndian.Uint16(row[8:10]),
			remoteA:    binary.BigEndian.Uint32(row[12:16]),
			remotePort: binary.BigEndian.Uint16(row[16:18]),
		}] = binary.LittleEndian.Uint32(row[20:24])
	}
}

func parseUDPOwnerTable(buf []byte, v6 bool, out map[uint16]uint32) {
	if v6 {
		for _, row := range tableRows(buf, 28) {
			out[binary.BigEndian.Uint16(row[20:22])] = binary.LittleEndian.Uint32(row[24:28])
		}
		return
	}
	for _, row := range tableRows(buf, 12) {
		out[binary.BigEndian.Uint16(row[4:6])] = binary.LittleEndian.Uint32(row[8:12])
	}
}
