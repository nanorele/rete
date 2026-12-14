//go:build linux

package netlimit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const netDevSample = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:    9999      10    0    0    0     0          0         0     9999      10    0    0    0     0       0          0
  eth0:    1000      10    0    0    0     0          0         0      100      10    0    0    0     0       0          0
docker0:     700      10    0    0    0     0          0         0       70      10    0    0    0     0       0          0
veth12ab:     700      10    0    0    0     0          0         0       70      10    0    0    0     0       0          0
br-0f0f:     700      10    0    0    0     0          0         0       70      10    0    0    0     0       0          0
virbr0:     300      10    0    0    0     0          0         0       30      10    0    0    0     0       0          0
  tun0:     300      10    0    0    0     0          0         0       30      10    0    0    0     0       0          0
ifb-rete:    1000      10    0    0    0     0          0         0     1000      10    0    0    0     0       0          0
 wlan0:      20       1    0    0    0     0          0         0        2       1    0    0    0     0       0          0
`

func TestLinuxSystemCountersSkipsVirtualInterfaces(t *testing.T) {
	stats, err := parseNetDev(strings.NewReader(netDevSample))
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 9 {
		t.Fatalf("parsed %d interfaces, want 9", len(stats))
	}
	physical := func(name string) bool { return name == "eth0" || name == "wlan0" }
	rx, tx := sumNetDev(stats, physical)
	if rx != 1020 || tx != 102 {
		t.Fatalf("sumNetDev = (%d, %d), want (1020, 102): bridges, veth pairs and tunnels repeat the bytes of the physical interface", rx, tx)
	}
}

func TestLinuxSystemCountersFallsBackToNamesWithoutPhysicalInterfaces(t *testing.T) {
	stats, err := parseNetDev(strings.NewReader(netDevSample))
	if err != nil {
		t.Fatal(err)
	}
	rx, tx := sumNetDev(stats, func(string) bool { return false })
	if rx != 1020 || tx != 102 {
		t.Fatalf("sumNetDev = (%d, %d), want (1020, 102) from the interfaces without a virtual name", rx, tx)
	}
}

func TestLinuxSystemCountersReadsSysfsDeviceLinks(t *testing.T) {
	dir := t.TempDir()
	devFile := filepath.Join(dir, "dev")
	if err := os.WriteFile(devFile, []byte(netDevSample), 0o644); err != nil {
		t.Fatal(err)
	}
	sys := filepath.Join(dir, "net")
	if err := os.MkdirAll(filepath.Join(sys, "eth0", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sys, "docker0"), 0o755); err != nil {
		t.Fatal(err)
	}
	prevDev, prevSys := procNetDevPath, sysClassNetDir
	t.Cleanup(func() { procNetDevPath, sysClassNetDir = prevDev, prevSys })
	procNetDevPath, sysClassNetDir = devFile, filepath.ToSlash(sys)

	rx, tx, err := (&linuxMonitor{}).SystemCounters()
	if err != nil {
		t.Fatal(err)
	}
	if rx != 1000 || tx != 100 {
		t.Fatalf("SystemCounters = (%d, %d), want (1000, 100) from the only interface with a device link", rx, tx)
	}
}

func TestParseNetDevSkipsMalformedLines(t *testing.T) {
	stats, err := parseNetDev(strings.NewReader("header without colon\n eth0: 1 2 3\n eth1: x 0 0 0 0 0 0 0 y 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 || stats[0].name != "eth1" || stats[0].rx != 0 || stats[0].tx != 0 {
		t.Fatalf("stats = %+v, want only eth1 with zero counters", stats)
	}
}
