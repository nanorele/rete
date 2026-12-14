//go:build linux

package netlimit

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	linuxIfb       = "ifb-rete"
	linuxCgroup    = "rete_netlimit"
	linuxNftTable  = "rete_nl"
	linuxFwMark    = "0x00540000"
	cgroupProcfile = "cgroup.procs"
)

var (
	cgroupV2Root    = "/sys/fs/cgroup"
	linuxProcRoot   = "/proc"
	linuxOriginFile = "/run/rete_netlimit.origin"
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
	return "On Linux a Total limit is split between download and upload, and application limits only affect upload on connections opened after Start."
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
		return "", errors.New("set at least one rate limit")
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
		b.WriteString("tc qdisc del dev " + iface + " root 2>/dev/null || true\n")
		b.WriteString("tc qdisc del dev " + iface + " ingress 2>/dev/null || true\n")
	}
	b.WriteString("tc qdisc del dev " + linuxIfb + " root 2>/dev/null || true\n")
	b.WriteString("ip link del " + linuxIfb + " 2>/dev/null || true\n")
	b.WriteString("nft delete table inet " + linuxNftTable + " 2>/dev/null || true\n")
	group := cgroupV2Root + "/" + linuxCgroup
	b.WriteString("for p in $(cat " + group + "/" + cgroupProcfile + " 2>/dev/null); do" +
		" echo \"$p\" > \"" + cgroupV2Root + "$(cat " + linuxOriginFile + " 2>/dev/null)/" + cgroupProcfile + "\" 2>/dev/null ||" +
		" echo \"$p\" > " + cgroupV2Root + "/" + cgroupProcfile + " 2>/dev/null || true; done\n")
	b.WriteString("rm -f " + linuxOriginFile + "\n")
	b.WriteString("rmdir " + group + " 2>/dev/null || true\n")
}

func buildSystemScript(b *strings.Builder, iface string, spec LimitSpec) {
	inRate, outRate := spec.DirectionRates()
	if outRate > 0 {
		b.WriteString("tc qdisc add dev " + iface + " root tbf rate " + i64(outRate*8) + "bit burst " + i64(burstBytes(outRate)) + " latency 400ms\n")
	}

	if inRate > 0 {
		b.WriteString("modprobe ifb numifbs=0 2>/dev/null || true\n")
		b.WriteString("ip link add " + linuxIfb + " type ifb 2>/dev/null || true\n")
		b.WriteString("ip link set " + linuxIfb + " up\n")
		b.WriteString("tc qdisc add dev " + iface + " handle ffff: ingress\n")
		b.WriteString("tc filter add dev " + iface + " parent ffff: protocol all u32 match u32 0 0 action mirred egress redirect dev " + linuxIfb + "\n")
		b.WriteString("tc qdisc add dev " + linuxIfb + " root tbf rate " + i64(inRate*8) + "bit burst " + i64(burstBytes(inRate)) + " latency 400ms\n")
	}
}

func buildAppScript(b *strings.Builder, iface string, spec LimitSpec) error {
	if spec.AppPID <= 0 {
		return errors.New("app scope requires a target pid")
	}
	outRate := spec.OutBps
	if spec.TotalBps > 0 && (outRate == 0 || spec.TotalBps < outRate) {
		outRate = spec.TotalBps
	}
	if outRate <= 0 {
		return errors.New("application scope can only limit upload on Linux: set an Upload or Total rate")
	}
	pid := strconv.FormatInt(int64(spec.AppPID), 10)
	b.WriteString("mkdir -p " + cgroupV2Root + "/" + linuxCgroup + "\n")
	b.WriteString("sed -n 's/^0:://p' " + linuxProcRoot + "/" + pid + "/cgroup > " + linuxOriginFile + "\n")
	b.WriteString("echo " + pid + " > " + cgroupV2Root + "/" + linuxCgroup + "/" + cgroupProcfile + "\n")

	b.WriteString("nft add table inet " + linuxNftTable + "\n")
	b.WriteString("nft add chain inet " + linuxNftTable + " out '{ type route hook output priority 0; }'\n")
	b.WriteString("nft add rule inet " + linuxNftTable + " out socket cgroupv2 level 1 \"" + linuxCgroup + "\" meta mark set " + linuxFwMark + "\n")

	if outRate > 0 {
		b.WriteString("tc qdisc add dev " + iface + " root handle 1: htb default 10\n")
		b.WriteString("tc class add dev " + iface + " parent 1: classid 1:10 htb rate 10gbit\n")
		b.WriteString("tc class add dev " + iface + " parent 1: classid 1:20 htb rate " + i64(outRate*8) + "bit burst " + i64(burstBytes(outRate)) + "\n")
		b.WriteString("tc filter add dev " + iface + " parent 1: protocol all handle " + linuxFwMark + " fw flowid 1:20\n")
	}
	return nil
}

func i64(v int64) string { return strconv.FormatInt(v, 10) }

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
	defer f.Close() //nolint:errcheck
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
	return "", errors.New("no default route found")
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
	return errors.New("elevation required: install polkit (pkexec) or run as root")
}

func runShell(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errors.New(name + ": " + err.Error() + ": " + strings.TrimSpace(string(out)))
	}
	return nil
}
