//go:build linux

package mitm

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rete/pkg/errs"
)

const (
	linuxAnchorFile = "rete-mitm-root-ca.crt"
	nssStatusTTL    = 30 * time.Second
)

type anchorStore struct {
	dir    string
	update string
}

var anchorStores = []anchorStore{
	{"/usr/local/share/ca-certificates", "update-ca-certificates"},
	{"/etc/pki/ca-trust/source/anchors", "update-ca-trust"},
	{"/etc/ca-certificates/trust-source/anchors", "update-ca-trust"},
	{"/etc/pki/trust/anchors", "update-ca-certificates"},
}

var (
	trustMu     sync.Mutex
	trustNotify func()

	nssChecked  time.Time
	nssKnown    bool
	nssInFlight bool
	nssChrome   bool
	nssFirefox  bool

	runPrivilegedFn = runPrivileged
	userHomeDirFn   = os.UserHomeDir
)

func SetTrustRefreshNotify(fn func()) {
	trustMu.Lock()
	trustNotify = fn
	trustMu.Unlock()
}

func InvalidateTrustCache() {
	trustMu.Lock()
	nssChecked = time.Time{}
	nssKnown = false
	trustMu.Unlock()
}

func lookTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range []string{"/usr/sbin", "/sbin", "/usr/local/sbin", "/usr/bin", "/bin"} {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func systemAnchorStore() (anchorStore, string, bool) {
	for _, st := range anchorStores {
		fi, err := os.Stat(st.dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		if tool := lookTool(st.update); tool != "" {
			return st, tool, true
		}
	}
	return anchorStore{}, "", false
}

func runPrivileged(script string, args ...string) error {
	argv := append([]string{"-c", script, "sh"}, args...)
	var cmd *exec.Cmd
	if os.Geteuid() == 0 {
		cmd = exec.Command("/bin/sh", argv...)
	} else {
		pkexec := lookTool("pkexec")
		if pkexec == "" {
			return errors.New("pkexec not found — install polkit or run the command manually as root")
		}
		cmd = exec.Command(pkexec, append([]string{"/bin/sh"}, argv...)...)
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && os.Geteuid() != 0 {
		switch exit.ExitCode() {
		case 126:
			return errors.New("authorization dismissed")
		case 127:
			return errors.New("authorization failed")
		}
	}
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		return err
	}
	return errs.New(err.Error()+": "+msg, err)
}

func InstallTrust(certPath string) error {
	st, tool, ok := systemAnchorStore()
	if !ok {
		if n := nssInstall(certPath); n > 0 {
			InvalidateTrustCache()
			return nil
		}
		return errors.New("no supported system trust store found — import " + certPath + " manually")
	}
	dest := filepath.Join(st.dir, linuxAnchorFile)
	if err := runPrivilegedFn(`install -m 0644 -- "$1" "$2" && "$3"`, certPath, dest, tool); err != nil {
		return err
	}
	nssInstall(certPath)
	InvalidateTrustCache()
	return nil
}

func UninstallTrust(_ *CA) error {
	var targets []string
	var tools []string
	for _, st := range anchorStores {
		p := filepath.Join(st.dir, linuxAnchorFile)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		targets = append(targets, p)
		tools = append(tools, lookTool(st.update))
	}
	for i, p := range targets {
		script := `rm -f -- "$1"`
		args := []string{p}
		if tools[i] != "" {
			script += ` && "$2"`
			args = append(args, tools[i])
		}
		if err := runPrivilegedFn(script, args...); err != nil {
			return err
		}
	}
	nssRemove()
	InvalidateTrustCache()
	return nil
}

func installedAnchors() [][]byte {
	var out [][]byte
	for _, st := range anchorStores {
		data, err := os.ReadFile(filepath.Join(st.dir, linuxAnchorFile))
		if err != nil {
			continue
		}
		out = append(out, data)
	}
	return out
}

func TrustInstalled() bool {
	return len(installedAnchors()) > 0
}

func TrustInstalledFor(ca *CA) bool {
	if ca == nil || ca.Cert == nil {
		return false
	}
	for _, data := range installedAnchors() {
		for {
			var block *pem.Block
			block, data = pem.Decode(data)
			if block == nil {
				break
			}
			if block.Type != "CERTIFICATE" {
				continue
			}
			if c, err := x509.ParseCertificate(block.Bytes); err == nil && bytes.Equal(c.Raw, ca.Cert.Raw) {
				return true
			}
		}
	}
	return false
}

func nssDBDirs() (chrome []string, firefox []string) {
	home, err := userHomeDirFn()
	if err != nil || home == "" {
		return nil, nil
	}
	shared := filepath.Join(home, ".pki", "nssdb")
	if _, err := os.Stat(filepath.Join(shared, "cert9.db")); err == nil {
		chrome = append(chrome, shared)
	}
	for _, root := range []string{
		filepath.Join(home, ".mozilla", "firefox"),
		filepath.Join(home, "snap", "firefox", "common", ".mozilla", "firefox"),
		filepath.Join(home, ".var", "app", "org.mozilla.firefox", ".mozilla", "firefox"),
	} {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "cert9.db"))
		for _, m := range matches {
			firefox = append(firefox, filepath.Dir(m))
		}
	}
	return chrome, firefox
}

func nssInstall(certPath string) int {
	certutil := lookTool("certutil")
	if certutil == "" {
		return 0
	}
	chrome, firefox := nssDBDirs()
	if len(chrome) == 0 {
		if home, err := userHomeDirFn(); err == nil && home != "" {
			shared := filepath.Join(home, ".pki", "nssdb")
			if os.MkdirAll(shared, 0o700) == nil &&
				exec.Command(certutil, "-d", "sql:"+shared, "-N", "--empty-password").Run() == nil {
				chrome = append(chrome, shared)
			}
		}
	}
	n := 0
	for _, dir := range append(chrome, firefox...) {
		_ = exec.Command(certutil, "-d", "sql:"+dir, "-D", "-n", caCommonName).Run()
		if exec.Command(certutil, "-d", "sql:"+dir, "-A", "-t", "C,,", "-n", caCommonName, "-i", certPath).Run() == nil {
			n++
		}
	}
	return n
}

func nssRemove() {
	certutil := lookTool("certutil")
	if certutil == "" {
		return
	}
	chrome, firefox := nssDBDirs()
	for _, dir := range append(chrome, firefox...) {
		_ = exec.Command(certutil, "-d", "sql:"+dir, "-D", "-n", caCommonName).Run()
	}
}

func nssHas(certutil string, dirs []string) bool {
	for _, dir := range dirs {
		if exec.Command(certutil, "-d", "sql:"+dir, "-L", "-n", caCommonName).Run() == nil {
			return true
		}
	}
	return false
}

func nssStatusLive() (chrome, firefox bool) {
	certutil := lookTool("certutil")
	if certutil == "" {
		return false, false
	}
	c, f := nssDBDirs()
	return nssHas(certutil, c), nssHas(certutil, f)
}

func nssStatus() (chrome, firefox bool) {
	trustMu.Lock()
	fresh := nssKnown && time.Since(nssChecked) < nssStatusTTL
	if fresh || nssInFlight {
		c, f := nssChrome, nssFirefox
		trustMu.Unlock()
		return c, f
	}
	nssInFlight = true
	c, f := nssChrome, nssFirefox
	trustMu.Unlock()

	go func() {
		lc, lf := nssStatusLive()
		trustMu.Lock()
		changed := lc != nssChrome || lf != nssFirefox
		nssChrome, nssFirefox = lc, lf
		nssChecked = time.Now()
		nssKnown = true
		nssInFlight = false
		notify := trustNotify
		trustMu.Unlock()
		if changed && notify != nil {
			notify()
		}
	}()
	return c, f
}

func ChromeTrustInstalled(ca *CA) bool {
	chrome, _ := nssStatus()
	return chrome
}

func FirefoxEnterpriseRootsEnabled() bool {
	_, firefox := nssStatus()
	return firefox
}
