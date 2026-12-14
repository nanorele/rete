//go:build windows

package netlimit

import (
	"errors"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modiphlpapi      = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetIfTable2  = modiphlpapi.NewProc("GetIfTable2")
	procFreeMibTable = modiphlpapi.NewProc("FreeMibTable")
)

const (
	ifTypeSoftwareLoopback = 24
	ifTypeTunnel           = 131
	ifOperStatusUp         = 1

	ifFlagHardware = 0x01
	ifFlagFilter   = 0x02
)

type ifStat struct {
	ifType uint32
	tunnel uint32
	oper   uint32
	flags  uint8
	rx     uint64
	tx     uint64
}

func (s ifStat) carriesTraffic() bool {
	return s.oper == ifOperStatusUp && s.ifType != ifTypeSoftwareLoopback && s.flags&ifFlagFilter == 0
}

func sumIfStats(stats []ifStat) (rx, tx uint64) {
	physical := false
	for _, s := range stats {
		if s.carriesTraffic() && s.flags&ifFlagHardware != 0 {
			physical = true
			rx += s.rx
			tx += s.tx
		}
	}
	if physical {
		return rx, tx
	}
	for _, s := range stats {
		if s.carriesTraffic() && s.tunnel == 0 && s.ifType != ifTypeTunnel {
			rx += s.rx
			tx += s.tx
		}
	}
	return rx, tx
}

type mibIfRow2 struct {
	InterfaceLuid               uint64
	InterfaceIndex              uint32
	InterfaceGuid               windows.GUID
	Alias                       [257]uint16
	Description                 [257]uint16
	PhysicalAddressLength       uint32
	PhysicalAddress             [32]byte
	PermanentPhysicalAddress    [32]byte
	Mtu                         uint32
	Type                        uint32
	TunnelType                  uint32
	MediaType                   uint32
	PhysicalMediumType          uint32
	AccessType                  uint32
	DirectionType               uint32
	InterfaceAndOperStatusFlags uint8
	OperStatus                  uint32
	AdminStatus                 uint32
	MediaConnectState           uint32
	NetworkGuid                 windows.GUID
	ConnectionType              uint32
	TransmitLinkSpeed           uint64
	ReceiveLinkSpeed            uint64
	InOctets                    uint64
	InUcastPkts                 uint64
	InNUcastPkts                uint64
	InDiscards                  uint64
	InErrors                    uint64
	InUnknownProtos             uint64
	InUcastOctets               uint64
	InMulticastOctets           uint64
	InBroadcastOctets           uint64
	OutOctets                   uint64
	OutUcastPkts                uint64
	OutNUcastPkts               uint64
	OutDiscards                 uint64
	OutErrors                   uint64
	OutUcastOctets              uint64
	OutMulticastOctets          uint64
	OutBroadcastOctets          uint64
	OutQLen                     uint64
}

type mibIfTable2 struct {
	NumEntries uint32
	_          uint32
	Table      [1]mibIfRow2
}

type winMonitor struct {
	sniff *winDivertSniffer
}

func newMonitor() Monitor {
	return &winMonitor{}
}

func (m *winMonitor) SystemCounters() (rx, tx uint64, err error) {
	var tbl *mibIfTable2
	r, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&tbl)))
	if r != 0 {
		return 0, 0, errors.New("GetIfTable2 failed: " + strconv.FormatUint(uint64(r), 10))
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(tbl))) //nolint:errcheck

	n := tbl.NumEntries
	base := unsafe.Pointer(&tbl.Table[0])
	sz := unsafe.Sizeof(tbl.Table[0])
	stats := make([]ifStat, 0, n)
	for i := uint32(0); i < n; i++ {
		row := (*mibIfRow2)(unsafe.Add(base, uintptr(i)*sz))
		stats = append(stats, ifStat{
			ifType: row.Type,
			tunnel: row.TunnelType,
			oper:   row.OperStatus,
			flags:  row.InterfaceAndOperStatusFlags,
			rx:     row.InOctets,
			tx:     row.OutOctets,
		})
	}
	rx, tx = sumIfStats(stats)
	return rx, tx, nil
}

func (m *winMonitor) AppCounters(pid int32) (rx, tx uint64, err error) {
	if m.sniff == nil {
		s, err := newWinDivertSniffer()
		if err != nil {
			return 0, 0, err
		}
		m.sniff = s
	}
	return m.sniff.counters(pid)
}

func (m *winMonitor) Close() error {
	if m.sniff != nil {
		return m.sniff.close()
	}
	return nil
}
