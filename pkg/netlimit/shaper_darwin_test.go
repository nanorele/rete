//go:build darwin

package netlimit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fakePfTools(t *testing.T, anchorReferenced bool) (dir, log string) {
	t.Helper()
	dir = filepath.ToSlash(t.TempDir())
	log = dir + "/calls.log"
	mainRules := ""
	if anchorReferenced {
		mainRules = "echo 'dummynet-anchor \"com.apple/*\" all'"
	}
	pfctl := "#!/bin/sh\n" +
		"echo \"pfctl $*\" >> " + log + "\n" +
		"case \"$*\" in\n" +
		"  \"-a " + darwinAnchor + " -f -\") cat > " + dir + "/rules;;\n" +
		"  \"-a " + darwinAnchor + " -s dummynet\") cat " + dir + "/rules;;\n" +
		"  \"-s dummynet\") " + mainRules + ";;\n" +
		"  \"-E\") echo 'pf enabled' >&2; echo 'Token : 4242' >&2;;\n" +
		"esac\n" +
		"exit 0\n"
	dnctl := "#!/bin/sh\necho \"dnctl $*\" >> " + log + "\nexit 0\n"
	for name, body := range map[string]string{"pfctl": pfctl, "dnctl": dnctl} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevToken, prevRun := darwinTokenFile, privRunFn
	t.Cleanup(func() { darwinTokenFile, privRunFn = prevToken, prevRun })
	darwinTokenFile = dir + "/pftoken"
	privRunFn = func(script string) error {
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			return errors.New(err.Error() + ": " + strings.TrimSpace(string(out)))
		}
		return nil
	}
	return dir, log
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, _ := os.ReadFile(path)
	return string(data)
}

func TestDarwinApplyUsesReachableAnchor(t *testing.T) {
	dir, log := fakePfTools(t, true)
	s := &darwinShaper{}
	if err := s.Apply(LimitSpec{Scope: ScopeSystem, InBps: 1 << 20, OutBps: 2 << 20}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !s.active {
		t.Fatal("a successful Apply left the shaper inactive")
	}
	calls := readLog(t, log)
	if !strings.Contains(calls, "pfctl -a com.apple/rete_netlimit -f -") {
		t.Fatalf("rules were not loaded into an anchor that the default pf.conf evaluates:\n%s", calls)
	}
	if strings.Contains(calls, "pfctl -a rete_netlimit -f -") {
		t.Fatalf("rules were loaded into the unreferenced anchor:\n%s", calls)
	}
	for _, want := range []string{"dnctl pipe 1 config bw 16777216bit/s", "dnctl pipe 2 config bw 8388608bit/s", "pfctl -E"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing call %q in:\n%s", want, calls)
		}
	}
	rules := readLog(t, dir+"/rules")
	if !strings.Contains(rules, "dummynet out all pipe 1") || !strings.Contains(rules, "dummynet in all pipe 2") {
		t.Fatalf("anchor rules = %q", rules)
	}
}

func TestDarwinApplyFailsWhenAnchorIsNotReferenced(t *testing.T) {
	_, log := fakePfTools(t, false)
	s := &darwinShaper{}
	err := s.Apply(LimitSpec{Scope: ScopeSystem, InBps: 1 << 20})
	if err == nil || !strings.Contains(err.Error(), "does not reference") {
		t.Fatalf("Apply = %v, want an error explaining that the rules cannot take effect", err)
	}
	if s.active {
		t.Fatal("the shaper reports active although the rules are unreachable")
	}
	calls := readLog(t, log)
	if strings.Contains(calls, "pfctl -E") {
		t.Fatalf("pf was enabled although the apply failed:\n%s", calls)
	}
	if n := strings.Count(calls, "dnctl pipe delete 2"); n != 2 {
		t.Fatalf("teardown ran %d times, want 2 (before the apply and after the failure):\n%s", n, calls)
	}
}

func TestDarwinRemoveReleasesPfToken(t *testing.T) {
	dir, log := fakePfTools(t, true)
	s := &darwinShaper{}
	if err := s.Apply(LimitSpec{Scope: ScopeSystem, OutBps: 1 << 20}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := strings.TrimSpace(readLog(t, dir+"/pftoken")); got != "4242" {
		t.Fatalf("saved pf token = %q, want 4242", got)
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if s.active {
		t.Fatal("shaper still active after Remove")
	}
	calls := readLog(t, log)
	if !strings.Contains(calls, "pfctl -X 4242") {
		t.Fatalf("the pf enable reference was never released:\n%s", calls)
	}
	if _, err := os.Stat(dir + "/pftoken"); !os.IsNotExist(err) {
		t.Fatal("the token file survived the teardown")
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
	if n := strings.Count(readLog(t, log), "pfctl -X"); n != 1 {
		t.Fatalf("the token was released %d times, want 1", n)
	}
}

func TestDarwinReapplyReleasesPreviousToken(t *testing.T) {
	_, log := fakePfTools(t, true)
	s := &darwinShaper{}
	for range 3 {
		if err := s.Apply(LimitSpec{Scope: ScopeSystem, OutBps: 1 << 20}); err != nil {
			t.Fatalf("Apply: %v", err)
		}
	}
	calls := readLog(t, log)
	if e, x := strings.Count(calls, "pfctl -E"), strings.Count(calls, "pfctl -X 4242"); e != 3 || x != 2 {
		t.Fatalf("pf enabled %d times and released %d times, want 3 and 2: every re-apply must drop the previous reference", e, x)
	}
}

func TestDarwinRemovePropagatesError(t *testing.T) {
	prev := privRunFn
	t.Cleanup(func() { privRunFn = prev })
	denied := errors.New("osascript: user cancelled")
	privRunFn = func(string) error { return denied }

	s := &darwinShaper{active: true}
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

func TestDarwinApplyRejectsUnlimitedAndAppSpecs(t *testing.T) {
	prev := privRunFn
	t.Cleanup(func() { privRunFn = prev })
	ran := false
	privRunFn = func(string) error { ran = true; return nil }

	s := &darwinShaper{}
	if err := s.Apply(LimitSpec{Scope: ScopeSystem}); err == nil {
		t.Fatal("a spec without any rate was accepted and would be reported as active")
	}
	if err := s.Apply(LimitSpec{Scope: ScopeApp, AppPID: 1, OutBps: 1000}); err == nil {
		t.Fatal("an application limit was accepted on macOS")
	}
	if s.active || ran {
		t.Fatalf("rejected specs must not run anything: active=%v ran=%v", s.active, ran)
	}
}

func TestDarwinApplyKeepsInactiveOnElevationError(t *testing.T) {
	prev := privRunFn
	t.Cleanup(func() { privRunFn = prev })
	denied := errors.New("denied")
	privRunFn = func(string) error { return denied }
	s := &darwinShaper{}
	if err := s.Apply(LimitSpec{Scope: ScopeSystem, InBps: 1000}); !errors.Is(err, denied) {
		t.Fatalf("Apply = %v, want the elevation error", err)
	}
	if s.active {
		t.Fatal("a failed Apply left the shaper active")
	}
}

func TestTotalLimitIsSharedAcrossDirections(t *testing.T) {
	script, err := buildDarwinApplyScript(LimitSpec{Scope: ScopeSystem, TotalBps: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(script, "dnctl pipe 1 config bw 8388608bit/s"); n != 1 {
		t.Fatalf("want exactly one pipe carrying the Total:\n%s", script)
	}
	if strings.Contains(script, "dnctl pipe 2 config") {
		t.Fatalf("a second pipe lets each direction use the whole Total:\n%s", script)
	}
	if !strings.Contains(script, "echo 'dummynet out all pipe 1'; echo 'dummynet in all pipe 1'") {
		t.Fatalf("both directions must go through the same pipe:\n%s", script)
	}
}

func TestDarwinTotalWithDirectionalLimitStaysWithinTotal(t *testing.T) {
	script, err := buildDarwinApplyScript(LimitSpec{Scope: ScopeSystem, OutBps: 1000, TotalBps: 1500})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "dnctl pipe 1 config bw 4800bit/s") || !strings.Contains(script, "dnctl pipe 2 config bw 7200bit/s") {
		t.Fatalf("want upload 600 B/s and download 900 B/s so that the sum equals the Total:\n%s", script)
	}
}

func TestAppleScriptShellEscapesBackslashesAndQuotes(t *testing.T) {
	got := appleScriptShell(`echo "a\b" | sed 's/x/\n/'`)
	want := `do shell script "echo \"a\\b\" | sed 's/x/\\n/'" with administrator privileges`
	if got != want {
		t.Fatalf("appleScriptShell = %s, want %s", got, want)
	}
}
