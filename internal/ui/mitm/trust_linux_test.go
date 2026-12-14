//go:build linux

package mitm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func withFakeAnchorStore(t *testing.T) (dir, marker string) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "anchors")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(root, "updated")
	tool := filepath.Join(root, "fake-update-ca")
	script := "#!/bin/sh\necho run >> " + marker + "\n"
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prevStores := anchorStores
	prevRun := runPrivilegedFn
	prevHome := userHomeDirFn
	anchorStores = []anchorStore{{dir: dir, update: tool}}
	runPrivilegedFn = func(script string, args ...string) error {
		argv := append([]string{"-c", script, "sh"}, args...)
		out, err := exec.Command("/bin/sh", argv...).CombinedOutput()
		if err != nil {
			t.Logf("script output: %s", out)
		}
		return err
	}
	home := filepath.Join(root, "home")
	userHomeDirFn = func() (string, error) { return home, nil }
	t.Cleanup(func() {
		anchorStores = prevStores
		runPrivilegedFn = prevRun
		userHomeDirFn = prevHome
		InvalidateTrustCache()
	})
	return dir, marker
}

func TestLinuxTrustInstallAndRemove(t *testing.T) {
	dir, marker := withFakeAnchorStore(t)

	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	caDir := t.TempDir()
	if err := ca.Save(caDir); err != nil {
		t.Fatal(err)
	}
	other, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}

	if TrustInstalled() || TrustInstalledFor(ca) {
		t.Fatal("trust reported installed before install")
	}
	if err := InstallTrust(CACertPath(caDir)); err != nil {
		t.Fatalf("InstallTrust: %v", err)
	}
	anchor := filepath.Join(dir, linuxAnchorFile)
	fi, err := os.Stat(anchor)
	if err != nil {
		t.Fatalf("anchor not written: %v", err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("anchor mode = %v, want 0644", fi.Mode().Perm())
	}
	if !TrustInstalled() {
		t.Error("TrustInstalled = false after install")
	}
	if !TrustInstalledFor(ca) {
		t.Error("TrustInstalledFor(own CA) = false after install")
	}
	if TrustInstalledFor(other) {
		t.Error("TrustInstalledFor(foreign CA) = true")
	}
	runs, _ := os.ReadFile(marker)
	if strings.Count(string(runs), "run") != 1 {
		t.Errorf("update tool runs after install = %q, want 1", runs)
	}

	if err := UninstallTrust(ca); err != nil {
		t.Fatalf("UninstallTrust: %v", err)
	}
	if _, err := os.Stat(anchor); !os.IsNotExist(err) {
		t.Errorf("anchor still present after removal: %v", err)
	}
	if TrustInstalled() || TrustInstalledFor(ca) {
		t.Error("trust still reported installed after removal")
	}
	runs, _ = os.ReadFile(marker)
	if strings.Count(string(runs), "run") != 2 {
		t.Errorf("update tool runs after removal = %q, want 2", runs)
	}
}

func TestLinuxTrustInstallPropagatesDenial(t *testing.T) {
	withFakeAnchorStore(t)
	runPrivilegedFn = func(string, ...string) error { return os.ErrPermission }
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	caDir := t.TempDir()
	if err := ca.Save(caDir); err != nil {
		t.Fatal(err)
	}
	if err := InstallTrust(CACertPath(caDir)); err == nil {
		t.Fatal("InstallTrust succeeded although the privileged step failed")
	}
	if TrustInstalled() {
		t.Error("TrustInstalled = true after a failed install")
	}
}

func TestLinuxTrustNSSDatabases(t *testing.T) {
	certutil := lookTool("certutil")
	if certutil == "" {
		t.Skip("certutil not installed")
	}
	withFakeAnchorStore(t)
	home, _ := userHomeDirFn()
	profile := filepath.Join(home, ".mozilla", "firefox", "abc.default")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(certutil, "-d", "sql:"+profile, "-N", "--empty-password").CombinedOutput(); err != nil {
		t.Skipf("certutil cannot create a database: %v: %s", err, out)
	}

	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	caDir := t.TempDir()
	if err := ca.Save(caDir); err != nil {
		t.Fatal(err)
	}
	if err := InstallTrust(CACertPath(caDir)); err != nil {
		t.Fatalf("InstallTrust: %v", err)
	}
	chrome, firefox := nssStatusLive()
	if !chrome {
		t.Error("root missing from the shared NSS database after install")
	}
	if !firefox {
		t.Error("root missing from the Firefox profile database after install")
	}
	if err := UninstallTrust(ca); err != nil {
		t.Fatalf("UninstallTrust: %v", err)
	}
	chrome, firefox = nssStatusLive()
	if chrome || firefox {
		t.Errorf("root still in NSS databases after removal: chrome=%v firefox=%v", chrome, firefox)
	}
}
