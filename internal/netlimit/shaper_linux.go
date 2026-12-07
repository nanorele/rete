//go:build linux

package netlimit

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	linuxIfb       = "ifb-rete"
	linuxCgroup    = "rete_netlimit"
	linuxNftTable  = "rete_nl"
	linuxFwMark    = "0x00540000"
	cgroupV2Root   = "/sys/fs/cgroup"
	cgroupProcfile = "cgroup.procs"
)

type linuxShaper struct {
	active bool
	iface  string
}

func newShaper() Shaper {
	return &linuxShaper{}
}

func (s *linuxShaper) Caps() Caps {
	root := os.Geteuid() == 0
	return Caps{
		Available:      have("tc"),
		SystemLimit:    have("tc"),
		AppLimit:       have("tc") && have("nft") && cgroupV2Available(),
		InboundLimit:   have("tc"),
		PerAppSpeed:    canSniff(),
		NeedsElevation: !root,
		Note:           linuxNote(),
	}
}

func linuxNote() string {
	missing := []string{}
	for _, c := range []string{"tc", "nft"} {
		if !have(c) {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return "missing tools: " + strings.Join(missing, ", ")
	}
	return ""
}

func (s *linuxShaper) Apply(spec LimitSpec) error {
	iface, err := defaultIface()
	if err != nil {
		return err
	}
	s.iface = iface

	script, err := buildApplyScript(iface, spec)
	if err != nil {
		return err
	}
	if err := privRunFn(script); err != nil {
		return err
	}
	s.active = true
	return nil
}

func buildApplyScript(iface string, spec LimitSpec) (string, error) {
	var body strings.Builder
	if spec.Scope == ScopeApp {
		if err := buildAppScript(&body, iface, spec); err != nil {
			return "", err
		}
	} else {
		buildSystemScript(&body, iface, spec)
	}
	var steps []string
	for _, line := range strings.Split(body.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			steps = append(steps, "{ "+line+"; }")
		}
	}
	if len(steps) == 0 {
		return "", fmt.Errorf("set at least one rate limit")
	}
	var script strings.Builder
	script.WriteString("cleanup() {\n")
	writeTeardown(&script, iface)
	script.WriteString("}\ncleanup\n")
	script.WriteString(strings.Join(steps, " &&\n"))
	script.WriteString(" || { rc=$?; cleanup; exit $rc; }\n")
	return script.String(), nil
}

func (s *linuxShaper) Remove() error {
	iface := s.iface
	if iface == "" {
		if di, err := defaultIface(); err == nil {
			iface = di
		}
	}
	var script strings.Builder
	writeTeardown(&script, iface)
	if err := privRunFn(script.String()); err != nil {
		return err
	}
	s.active = false
	return nil
}

func writeTeardown(b *strings.Builder, iface string) {
	if iface != "" {
		fmt.Fprintf(b, "tc qdisc del dev %s root 2>/dev/null || true\n", iface)
		fmt.Fprintf(b, "tc qdisc del dev %s ingress 2>/dev/null || true\n", iface)
	}
	fmt.Fprintf(b, "tc qdisc del dev %s root 2>/dev/null || true\n", linuxIfb)
	fmt.Fprintf(b, "ip link del %s 2>/dev/null || true\n", linuxIfb)
	fmt.Fprintf(b, "nft delete table inet %s 2>/dev/null || true\n", linuxNftTable)
	fmt.Fprintf(b, "rmdir %s/%s 2>/dev/null || true\n", cgroupV2Root, linuxCgroup)
}

func buildSystemScript(b *strings.Builder, iface string, spec LimitSpec) {
	outRate := spec.OutBps
	if spec.TotalBps > 0 && (outRate == 0 || spec.TotalBps < outRate) {
		outRate = spec.TotalBps
	}
	if outRate > 0 {
		fmt.Fprintf(b, "tc qdisc add dev %s root tbf rate %dbit burst %d latency 400ms\n",
			iface, outRate*8, burstBytes(outRate))
	}

	inRate := spec.InBps
	if spec.TotalBps > 0 && (inRate == 0 || spec.TotalBps < inRate) {
		inRate = spec.TotalBps
	}
	if inRate > 0 {
		fmt.Fprintf(b, "modprobe ifb numifbs=0 2>/dev/null || true\n")
		fmt.Fprintf(b, "ip link add %s type ifb 2>/dev/null || true\n", linuxIfb)
		fmt.Fprintf(b, "ip link set %s up\n", linuxIfb)
		fmt.Fprintf(b, "tc qdisc add dev %s handle ffff: ingress\n", iface)
		fmt.Fprintf(b, "tc filter add dev %s parent ffff: protocol all u32 match u32 0 0 action mirred egress redirect dev %s\n", iface, linuxIfb)
		fmt.Fprintf(b, "tc qdisc add dev %s root tbf rate %dbit burst %d latency 400ms\n",
			linuxIfb, inRate*8, burstBytes(inRate))
	}
}

func buildAppScript(b *strings.Builder, iface string, spec LimitSpec) error {
	if spec.AppPID <= 0 {
		return fmt.Errorf("app scope requires a target pid")
	}
	outRate := spec.OutBps
	if spec.TotalBps > 0 && (outRate == 0 || spec.TotalBps < outRate) {
		outRate = spec.TotalBps
	}
	if outRate <= 0 {
		return fmt.Errorf("application scope can only limit upload on Linux: set an Upload or Total rate")
	}
	fmt.Fprintf(b, "mkdir -p %s/%s\n", cgroupV2Root, linuxCgroup)
	fmt.Fprintf(b, "echo %d > %s/%s/%s\n", spec.AppPID, cgroupV2Root, linuxCgroup, cgroupProcfile)

	fmt.Fprintf(b, "nft add table inet %s\n", linuxNftTable)
	fmt.Fprintf(b, "nft add chain inet %s out '{ type route hook output priority 0; }'\n", linuxNftTable)
	fmt.Fprintf(b, "nft add rule inet %s out socket cgroupv2 level 1 \"%s\" meta mark set %s\n",
		linuxNftTable, linuxCgroup, linuxFwMark)

	if outRate > 0 {
		fmt.Fprintf(b, "tc qdisc add dev %s root handle 1: htb default 10\n", iface)
		fmt.Fprintf(b, "tc class add dev %s parent 1: classid 1:10 htb rate 10gbit\n", iface)
		fmt.Fprintf(b, "tc class add dev %s parent 1: classid 1:20 htb rate %dbit burst %d\n", iface, outRate*8, burstBytes(outRate))
		fmt.Fprintf(b, "tc filter add dev %s parent 1: protocol all handle %s fw flowid 1:20\n", iface, linuxFwMark)
	}
	return nil
}

func burstBytes(bps int64) int64 {
	b := bps / 10
	if b < 32*1024 {
		b = 32 * 1024
	}
	return b
}

func defaultIface() (string, error) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		if fields[1] == "00000000" {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("no default route found")
}

func cgroupV2Available() bool {
	_, err := os.Stat(cgroupV2Root + "/cgroup.controllers")
	return err == nil
}

var sbinDirs = []string{"/usr/sbin", "/sbin", "/usr/local/sbin"}

func have(cmd string) bool {
	if _, err := exec.LookPath(cmd); err == nil {
		return true
	}
	for _, dir := range sbinDirs {
		if fi, err := os.Stat(dir + "/" + cmd); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return true
		}
	}
	return false
}

const privPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n"

var (
	privRunFn = privRun

	sniffOnce sync.Once
	sniffOK   bool
)

func canSniff() bool {
	sniffOnce.Do(func() {
		fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM, int(htons(ethPAll)))
		if err != nil {
			return
		}
		_ = unix.Close(fd)
		sniffOK = true
	})
	return sniffOK
}

func privRun(script string) error {
	script = privPath + script
	if os.Geteuid() == 0 {
		return runShell("sh", "-c", script)
	}
	if have("pkexec") {
		return runShell("pkexec", "sh", "-c", script)
	}
	return fmt.Errorf("elevation required: install polkit (pkexec) or run as root")
}

func runShell(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}
