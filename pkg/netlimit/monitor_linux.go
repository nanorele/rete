//go:build linux

package netlimit

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"strings"
)

type linuxMonitor struct {
	sniff *linuxSniffer
}

func newMonitor() Monitor {
	return &linuxMonitor{}
}

var (
	procNetDevPath = "/proc/net/dev"
	sysClassNetDir = "/sys/class/net"

	virtualIfacePrefixes = []string{"ifb", "docker", "veth", "br-", "virbr", "tun", "tap", "wg", "vnet", "dummy", "tailscale", "zt"}
)

type netDevStat struct {
	name string
	rx   uint64
	tx   uint64
}

func parseNetDev(r io.Reader) ([]netDevStat, error) {
	var stats []netDevStat
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		idx := strings.IndexByte(line, ':')
		if idx < 0 {
			continue
		}
		fields := strings.Fields(line[idx+1:])
		if len(fields) < 9 {
			continue
		}
		st := netDevStat{name: strings.TrimSpace(line[:idx])}
		if v, e := strconv.ParseUint(fields[0], 10, 64); e == nil {
			st.rx = v
		}
		if v, e := strconv.ParseUint(fields[8], 10, 64); e == nil {
			st.tx = v
		}
		stats = append(stats, st)
	}
	return stats, sc.Err()
}

func virtualIfaceName(name string) bool {
	if name == "lo" {
		return true
	}
	for _, p := range virtualIfacePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func physicalIface(name string) bool {
	_, err := os.Stat(sysClassNetDir + "/" + name + "/device")
	return err == nil
}

func sumNetDev(stats []netDevStat, physical func(string) bool) (rx, tx uint64) {
	found := false
	for _, st := range stats {
		if st.name != "lo" && physical(st.name) {
			found = true
			rx += st.rx
			tx += st.tx
		}
	}
	if found {
		return rx, tx
	}
	for _, st := range stats {
		if !virtualIfaceName(st.name) {
			rx += st.rx
			tx += st.tx
		}
	}
	return rx, tx
}

func (m *linuxMonitor) SystemCounters() (rx, tx uint64, err error) {
	f, err := os.Open(procNetDevPath)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close() //nolint:errcheck

	stats, err := parseNetDev(f)
	if err != nil {
		return 0, 0, err
	}
	rx, tx = sumNetDev(stats, physicalIface)
	return rx, tx, nil
}

func (m *linuxMonitor) AppCounters(pid int32) (rx, tx uint64, err error) {
	if m.sniff == nil {
		s, err := newLinuxSniffer()
		if err != nil {
			return 0, 0, err
		}
		m.sniff = s
	}
	return m.sniff.counters(pid)
}

func (m *linuxMonitor) Close() error {
	if m.sniff != nil {
		return m.sniff.close()
	}
	return nil
}
