//go:build darwin

package netlimit

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	darwinAnchor       = "com.apple/rete_netlimit"
	darwinLegacyAnchor = "rete_netlimit"
	darwinAnchorRef    = "com.apple/*"
)

var (
	darwinTokenFile = "/var/run/rete_netlimit.pftoken"
	privRunFn       = privRun
)

type darwinShaper struct {
	active bool
}

func newShaper() Shaper {
	return &darwinShaper{}
}

func (s *darwinShaper) Caps() Caps {
	avail := have("dnctl") && have("pfctl")
	note := ""
	if !avail {
		note = "dnctl/pfctl not available"
	} else {
		note = "per-app limiting and per-app speed are not available on macOS; a Total limit combined with Download or Upload is split between the directions"
	}
	return Caps{
		Available:      avail,
		SystemLimit:    avail,
		AppLimit:       false,
		InboundLimit:   avail,
		PerAppSpeed:    false,
		NeedsElevation: os.Geteuid() != 0,
		Note:           note,
	}
}

func (s *darwinShaper) Apply(spec LimitSpec) error {
	if spec.Scope == ScopeApp {
		return errors.New("per-app limiting is not supported on macOS")
	}
	script, err := buildDarwinApplyScript(spec)
	if err != nil {
		return err
	}
	if err := privRunFn(script); err != nil {
		return err
	}
	s.active = true
	return nil
}

func darwinPipe(n int, bps int64) string {
	return "dnctl pipe " + strconv.Itoa(n) + " config bw " + strconv.FormatInt(bps*8, 10) + "bit/s"
}

func buildDarwinApplyScript(spec LimitSpec) (string, error) {
	var steps, rules []string
	if spec.TotalBps > 0 && spec.InBps <= 0 && spec.OutBps <= 0 {
		steps = append(steps, darwinPipe(1, spec.TotalBps))
		rules = append(rules, "dummynet out all pipe 1", "dummynet in all pipe 1")
	} else {
		inRate, outRate := spec.DirectionRates()
		if outRate > 0 {
			steps = append(steps, darwinPipe(1, outRate))
			rules = append(rules, "dummynet out all pipe 1")
		}
		if inRate > 0 {
			steps = append(steps, darwinPipe(2, inRate))
			rules = append(rules, "dummynet in all pipe 2")
		}
	}
	if len(rules) == 0 {
		return "", errors.New("set at least one rate limit")
	}

	echoes := make([]string, len(rules))
	for i, r := range rules {
		echoes[i] = "echo '" + r + "'"
	}
	steps = append(steps,
		"{ "+strings.Join(echoes, "; ")+"; } | pfctl -a "+darwinAnchor+" -f -",
		"pfctl -a "+darwinAnchor+" -s dummynet 2>/dev/null | grep -q pipe || { echo 'the limiting rules were not loaded' >&2; false; }",
		"pfctl -s dummynet 2>/dev/null | grep -qF '"+darwinAnchorRef+"' || { echo 'pf.conf does not reference the com.apple anchors, the limit would not apply' >&2; false; }",
		"out=$(pfctl -E 2>&1) || { echo \"$out\" >&2; false; }",
		"echo \"$out\" | sed -n 's/^Token : //p' > "+darwinTokenFile,
	)

	var b strings.Builder
	b.WriteString("cleanup() {\n")
	writeDarwinTeardown(&b)
	b.WriteString("}\ncleanup\n")
	for i, st := range steps {
		if i > 0 {
			b.WriteString(" &&\n")
		}
		b.WriteString("{ " + st + "; }")
	}
	b.WriteString(" || { rc=$?; cleanup; exit $rc; }\n")
	return b.String(), nil
}

func (s *darwinShaper) Remove() error {
	var b strings.Builder
	writeDarwinTeardown(&b)
	if err := privRunFn(b.String()); err != nil {
		return err
	}
	s.active = false
	return nil
}

func writeDarwinTeardown(b *strings.Builder) {
	b.WriteString("pfctl -a " + darwinAnchor + " -F all 2>/dev/null || true\n")
	b.WriteString("pfctl -a " + darwinLegacyAnchor + " -F all 2>/dev/null || true\n")
	b.WriteString("dnctl pipe delete 1 2>/dev/null || true\n")
	b.WriteString("dnctl pipe delete 2 2>/dev/null || true\n")
	b.WriteString("if [ -f " + darwinTokenFile + " ]; then pfctl -X \"$(cat " + darwinTokenFile + ")\" 2>/dev/null || true; rm -f " + darwinTokenFile + "; fi\n")
}

func have(cmd string) bool {
	_, err := exec.LookPath(cmd)
	return err == nil
}

func privRun(script string) error {
	if os.Geteuid() == 0 {
		return runShell("sh", "-c", script)
	}
	return runShell("osascript", "-e", appleScriptShell(script))
}

func appleScriptShell(script string) string {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(script)
	return `do shell script "` + quoted + `" with administrator privileges`
}

func runShell(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errors.New(name + ": " + err.Error() + ": " + strings.TrimSpace(string(out)))
	}
	return nil
}
