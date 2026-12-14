//go:build linux

package netlimit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fakeToolDir(t *testing.T, failOn string) (dir, log string) {
	t.Helper()
	dir = filepath.ToSlash(t.TempDir())
	log = dir + "/calls.log"
	for _, tool := range []string{"tc", "ip", "nft", "modprobe", "rmdir", "mkdir"} {
		body := "#!/bin/sh\necho \"" + tool + " $*\" >> " + log + "\n"
		if failOn != "" {
			body += "case \"" + tool + " $*\" in *\"" + failOn + "\"*) exit 7;; esac\n"
		}
		body += "exit 0\n"
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir, log
}

func runScriptWith(t *testing.T, toolDir, script string) error {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "PATH="+toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Logf("script output: %s", out)
	}
	return err
}

func TestLinuxSystemScriptRunsAllSteps(t *testing.T) {
	script, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeSystem, InBps: 1 << 20, OutBps: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	dir, log := fakeToolDir(t, "")
	if err := runScriptWith(t, dir, script); err != nil {
		t.Fatalf("script failed: %v", err)
	}
	calls, _ := os.ReadFile(log)
	for _, want := range []string{
		"tc qdisc del dev eth9 root",
		"tc qdisc add dev eth9 root tbf rate 16777216bit",
		"ip link set ifb-rete up",
		"tc qdisc add dev eth9 handle ffff: ingress",
		"tc qdisc add dev ifb-rete root tbf rate 8388608bit",
	} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("missing call %q in:\n%s", want, calls)
		}
	}
}

func TestLinuxScriptFailureIsReportedAndCleanedUp(t *testing.T) {
	script, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeSystem, InBps: 1 << 20, OutBps: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	dir, log := fakeToolDir(t, "ip link set ifb-rete up")
	err = runScriptWith(t, dir, script)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("script error = %v, want exit status 7 from the failing step", err)
	}
	calls := string(func() []byte { b, _ := os.ReadFile(log); return b }())
	if strings.Contains(calls, "handle ffff: ingress") {
		t.Errorf("steps after the failing one still ran:\n%s", calls)
	}
	if n := strings.Count(calls, "tc qdisc del dev eth9 root"); n != 2 {
		t.Errorf("teardown ran %d times, want 2 (before apply and after the failure):\n%s", n, calls)
	}
}

func TestLinuxAppScopeNeedsUploadRate(t *testing.T) {
	if _, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeApp, AppPID: 123, InBps: 1 << 20}); err == nil {
		t.Fatal("download-only application limit was accepted although it would limit nothing")
	}
	if _, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeApp, AppPID: 123, OutBps: 1 << 20}); err != nil {
		t.Fatalf("upload application limit rejected: %v", err)
	}
	if _, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeApp, OutBps: 1 << 20}); err == nil {
		t.Fatal("application limit without a pid was accepted")
	}
}

func TestLinuxRemoveReportsDeniedElevation(t *testing.T) {
	prev := privRunFn
	t.Cleanup(func() { privRunFn = prev })
	denied := errors.New("pkexec: exit status 126")
	privRunFn = func(string) error { return denied }

	s := &linuxShaper{active: true, iface: "eth9"}
	if err := s.Remove(); !errors.Is(err, denied) {
		t.Fatalf("Remove error = %v, want the elevation error", err)
	}
	if !s.active {
		t.Error("shaper marked inactive although the rules were not removed")
	}

	privRunFn = func(string) error { return nil }
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if s.active {
		t.Error("shaper still active after a successful removal")
	}
}

type cgroupFS struct {
	root   string
	group  string
	origin string
	proc   string
}

func fakeCgroupFS(t *testing.T) cgroupFS {
	t.Helper()
	base := filepath.ToSlash(t.TempDir())
	fs := cgroupFS{
		root:   base + "/cgroup",
		group:  base + "/cgroup/" + linuxCgroup,
		origin: base + "/run/origin",
		proc:   base + "/proc",
	}
	for _, dir := range []string{fs.root, base + "/run", fs.proc} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevRoot, prevProc, prevOrigin := cgroupV2Root, linuxProcRoot, linuxOriginFile
	t.Cleanup(func() { cgroupV2Root, linuxProcRoot, linuxOriginFile = prevRoot, prevProc, prevOrigin })
	cgroupV2Root, linuxProcRoot, linuxOriginFile = fs.root, fs.proc, fs.origin
	return fs
}

func (fs cgroupFS) write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (fs cgroupFS) read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func netToolDir(t *testing.T, failOn string) (dir, log string) {
	t.Helper()
	dir = filepath.ToSlash(t.TempDir())
	log = dir + "/calls.log"
	for _, tool := range []string{"tc", "ip", "nft", "modprobe"} {
		body := "#!/bin/sh\necho \"" + tool + " $*\" >> " + log + "\n"
		if failOn != "" {
			body += "case \"" + tool + " $*\" in *\"" + failOn + "\"*) exit 7;; esac\n"
		}
		body += "exit 0\n"
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir, log
}

func TestLinuxTeardownMovesPidsBackBeforeRmdir(t *testing.T) {
	fs := fakeCgroupFS(t)
	var script strings.Builder
	writeTeardown(&script, "eth9")
	text := script.String()
	move := strings.Index(text, "for p in $(cat "+fs.group+"/"+cgroupProcfile)
	rmdir := strings.Index(text, "rmdir "+fs.group)
	if move < 0 || rmdir < 0 || move > rmdir {
		t.Fatalf("teardown must move every pid out of the cgroup before rmdir:\n%s", text)
	}

	fs.write(t, fs.group+"/"+cgroupProcfile, "111\n")
	fs.write(t, fs.origin, "/user.slice/app.scope\n")
	if err := os.MkdirAll(fs.root+"/user.slice/app.scope", 0o755); err != nil {
		t.Fatal(err)
	}
	dir, _ := netToolDir(t, "")
	prev := privRunFn
	t.Cleanup(func() { privRunFn = prev })
	privRunFn = func(script string) error { return runScriptWith(t, dir, script) }

	s := &linuxShaper{active: true, iface: "eth9"}
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got := fs.read(t, fs.root+"/user.slice/app.scope/"+cgroupProcfile); got != "111" {
		t.Fatalf("original cgroup received %q, want pid 111 moved back", got)
	}
	if _, err := os.Stat(fs.origin); !os.IsNotExist(err) {
		t.Fatal("the saved origin survived the teardown")
	}
}

func TestLinuxTeardownFallsBackToRootCgroup(t *testing.T) {
	tests := []struct {
		name   string
		origin string
	}{
		{"origin never recorded", ""},
		{"origin cgroup is gone", "/user.slice/gone.scope\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := fakeCgroupFS(t)
			fs.write(t, fs.group+"/"+cgroupProcfile, "111\n")
			if tt.origin != "" {
				fs.write(t, fs.origin, tt.origin)
			}
			dir, _ := netToolDir(t, "")
			var script strings.Builder
			writeTeardown(&script, "eth9")
			if err := runScriptWith(t, dir, script.String()); err != nil {
				t.Fatalf("teardown failed: %v", err)
			}
			if got := fs.read(t, fs.root+"/"+cgroupProcfile); got != "111" {
				t.Fatalf("root cgroup received %q, want pid 111", got)
			}
		})
	}
}

func TestLinuxTeardownWithoutCgroupIsQuiet(t *testing.T) {
	fs := fakeCgroupFS(t)
	dir, _ := netToolDir(t, "")
	var script strings.Builder
	writeTeardown(&script, "eth9")
	if err := runScriptWith(t, dir, script.String()); err != nil {
		t.Fatalf("teardown failed without a cgroup: %v", err)
	}
	if got := fs.read(t, fs.root+"/"+cgroupProcfile); got != "" {
		t.Fatalf("teardown wrote %q into the root cgroup although nothing was limited", got)
	}
}

func TestLinuxApplyClearsPreviousPids(t *testing.T) {
	fs := fakeCgroupFS(t)
	fs.write(t, fs.group+"/"+cgroupProcfile, "111\n")
	fs.write(t, fs.origin, "/old.scope\n")
	if err := os.MkdirAll(fs.root+"/old.scope", 0o755); err != nil {
		t.Fatal(err)
	}
	fs.write(t, fs.proc+"/222/cgroup", "0::/user.slice/new.scope\n")

	script, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeApp, AppPID: 222, OutBps: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	dir, log := netToolDir(t, "")
	if err := runScriptWith(t, dir, script); err != nil {
		t.Fatalf("script failed: %v", err)
	}
	if got := fs.read(t, fs.root+"/old.scope/"+cgroupProcfile); got != "111" {
		t.Fatalf("the previously limited pid was not moved out before the new one was added: old cgroup holds %q", got)
	}
	if got := fs.read(t, fs.group+"/"+cgroupProcfile); got != "222" {
		t.Fatalf("limited cgroup holds %q, want only pid 222", got)
	}
	if got := fs.read(t, fs.origin); got != "/user.slice/new.scope" {
		t.Fatalf("saved origin = %q, want the cgroup pid 222 came from", got)
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "nft add rule inet "+linuxNftTable) || !strings.Contains(string(calls), "htb rate 8388608bit") {
		t.Fatalf("the limiting rules were not installed:\n%s", calls)
	}
}

func TestLinuxFailedAppApplyMovesPidBack(t *testing.T) {
	fs := fakeCgroupFS(t)
	fs.write(t, fs.proc+"/222/cgroup", "0::/user.slice/new.scope\n")
	if err := os.MkdirAll(fs.root+"/user.slice/new.scope", 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeApp, AppPID: 222, OutBps: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := netToolDir(t, "nft add chain")
	err = runScriptWith(t, dir, script)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("script error = %v, want exit status 7 from the failing step", err)
	}
	if got := fs.read(t, fs.root+"/user.slice/new.scope/"+cgroupProcfile); got != "222" {
		t.Fatalf("a failed apply left the pid in the limiting cgroup: origin holds %q", got)
	}
}

func tbfRates(t *testing.T, script string) []int64 {
	t.Helper()
	var rates []int64
	for _, line := range strings.Split(script, "\n") {
		i := strings.Index(line, "tbf rate ")
		if i < 0 {
			continue
		}
		rest := line[i+len("tbf rate "):]
		j := strings.Index(rest, "bit")
		v, err := strconv.ParseInt(rest[:j], 10, 64)
		if err != nil {
			t.Fatalf("bad rate in %q", line)
		}
		rates = append(rates, v/8)
	}
	return rates
}

func TestTotalLimitIsSharedAcrossDirections(t *testing.T) {
	const total = 1 << 20
	script, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeSystem, TotalBps: total})
	if err != nil {
		t.Fatal(err)
	}
	rates := tbfRates(t, script)
	if len(rates) != 2 {
		t.Fatalf("found %d shapers, want one per direction:\n%s", len(rates), script)
	}
	if sum := rates[0] + rates[1]; sum != total {
		t.Fatalf("upload %d + download %d = %d B/s, want the Total of %d B/s shared by both directions", rates[0], rates[1], sum, total)
	}
}

func TestLinuxTotalCapsDirectionalLimits(t *testing.T) {
	script, err := buildApplyScript("eth9", LimitSpec{Scope: ScopeSystem, OutBps: 100, InBps: 200, TotalBps: 1000})
	if err != nil {
		t.Fatal(err)
	}
	rates := tbfRates(t, script)
	if len(rates) != 2 || rates[0] != 100 || rates[1] != 200 {
		t.Fatalf("rates = %v, want [100 200]: limits below the Total stay untouched", rates)
	}
}
