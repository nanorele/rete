//go:build windows

package netlimit

import (
	"testing"
	"unsafe"
)

func TestMibIfRow2Layout(t *testing.T) {
	var r mibIfRow2
	if got := unsafe.Offsetof(r.InOctets); got != 1208 {
		t.Fatalf("InOctets offset = %d, want 1208", got)
	}
	if got := unsafe.Offsetof(r.OutOctets); got != 1280 {
		t.Fatalf("OutOctets offset = %d, want 1280", got)
	}
	if got := unsafe.Sizeof(r); got != 1352 {
		t.Fatalf("sizeof(mibIfRow2) = %d, want 1352", got)
	}
}

func TestSystemCountersWindows(t *testing.T) {
	m := newMonitor()
	defer m.Close()
	rx, tx, err := m.SystemCounters()
	if err != nil {
		t.Fatalf("SystemCounters: %v", err)
	}
	if rx == 0 && tx == 0 {
		t.Logf("counters both zero (rx=%d tx=%d) — unusual but not fatal", rx, tx)
	}
}

func TestWinMonitorAppCounters(t *testing.T) {
	m := &winMonitor{sniff: newTestSniffer()}
	m.sniff.counterFor(31).rx.Add(64)
	m.sniff.counterFor(31).tx.Add(128)

	rx, tx, err := m.AppCounters(31)
	if err != nil {
		t.Fatalf("AppCounters: %v", err)
	}
	if rx != 64 || tx != 128 {
		t.Fatalf("AppCounters(31) = (%d, %d), want (64, 128)", rx, tx)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestWinMonitorCloseWithoutSniffer(t *testing.T) {
	m := newMonitor()
	if err := m.Close(); err != nil {
		t.Fatalf("Close on unused monitor = %v", err)
	}
}

func TestSystemCountersSkipsFilterInterfaces(t *testing.T) {
	const up, down = ifOperStatusUp, 2
	stats := []ifStat{
		{ifType: 6, oper: up, flags: ifFlagFilter, rx: 1000, tx: 100},
		{ifType: 6, oper: up, flags: ifFlagFilter, rx: 1000, tx: 100},
		{ifType: 6, oper: up, flags: ifFlagHardware | 0x04, rx: 1000, tx: 100},
		{ifType: 6, oper: up, flags: 0, rx: 700, tx: 70},
		{ifType: ifTypeTunnel, tunnel: 14, oper: up, rx: 300, tx: 30},
		{ifType: ifTypeSoftwareLoopback, oper: up, flags: ifFlagHardware, rx: 9999, tx: 9999},
		{ifType: 71, oper: down, flags: ifFlagHardware, rx: 5555, tx: 5555},
		{ifType: 71, oper: up, flags: ifFlagHardware, rx: 20, tx: 2},
	}
	rx, tx := sumIfStats(stats)
	if rx != 1020 || tx != 102 {
		t.Fatalf("sumIfStats = (%d, %d), want (1020, 102): only connected physical adapters count", rx, tx)
	}
}

func TestSystemCountersFallsBackToVirtualAdaptersWithoutHardware(t *testing.T) {
	const up = ifOperStatusUp
	stats := []ifStat{
		{ifType: 6, oper: up, flags: ifFlagFilter, rx: 1000, tx: 100},
		{ifType: 6, oper: up, flags: 0, rx: 700, tx: 70},
		{ifType: ifTypeTunnel, oper: up, rx: 300, tx: 30},
		{ifType: 6, tunnel: 14, oper: up, rx: 300, tx: 30},
		{ifType: ifTypeSoftwareLoopback, oper: up, rx: 9999, tx: 9999},
	}
	rx, tx := sumIfStats(stats)
	if rx != 700 || tx != 70 {
		t.Fatalf("sumIfStats = (%d, %d), want (700, 70) from the only non-filter, non-tunnel adapter", rx, tx)
	}
	if rx, tx := sumIfStats(nil); rx != 0 || tx != 0 {
		t.Fatalf("an empty table summed to (%d, %d)", rx, tx)
	}
}

func TestSystemCountersMatchPhysicalAdaptersOfThisHost(t *testing.T) {
	var tbl *mibIfTable2
	if r, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&tbl))); r != 0 {
		t.Skip("GetIfTable2 is not available")
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(tbl))) //nolint:errcheck
	base := unsafe.Pointer(&tbl.Table[0])
	sz := unsafe.Sizeof(tbl.Table[0])
	var physRx, allRx uint64
	for i := uint32(0); i < tbl.NumEntries; i++ {
		row := (*mibIfRow2)(unsafe.Add(base, uintptr(i)*sz))
		if row.OperStatus != ifOperStatusUp || row.Type == ifTypeSoftwareLoopback {
			continue
		}
		allRx += row.InOctets
		if row.InterfaceAndOperStatusFlags&ifFlagHardware != 0 && row.InterfaceAndOperStatusFlags&ifFlagFilter == 0 {
			physRx += row.InOctets
		}
	}
	if physRx == 0 {
		t.Skip("no connected physical adapter with traffic on this host")
	}
	rx, _, err := newMonitor().SystemCounters()
	if err != nil {
		t.Fatal(err)
	}
	if rx < physRx || rx > physRx+physRx/4 {
		t.Fatalf("SystemCounters rx = %d, want about the %d bytes of the physical adapters (all rows sum to %d)", rx, physRx, allRx)
	}
}
