//go:build linux

package netlimit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fakeToolDir(t *testing.T, failOn string) (dir, log string) {
	t.Helper()
	dir = t.TempDir()
	log = filepath.Join(dir, "calls.log")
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
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Env = append(os.Environ(), "PATH="+toolDir+":/usr/bin:/bin")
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
