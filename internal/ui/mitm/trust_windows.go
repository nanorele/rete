//go:build windows

package mitm

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"rete/pkg/errs"
)

const trustInstalledTTL = 30 * time.Second

var (
	trustMu       sync.Mutex
	trustChecked  time.Time
	trustCached   bool
	trustKnown    bool
	trustInFlight bool
	trustNotify   func()

	trustForHash     string
	trustForChecked  time.Time
	trustForCached   bool
	trustForKnown    bool
	trustForInFlight bool
)

func SetTrustRefreshNotify(fn func()) {
	trustMu.Lock()
	trustNotify = fn
	trustMu.Unlock()
}

func InvalidateTrustCache() {
	trustMu.Lock()
	trustChecked = time.Time{}
	trustKnown = false
	trustForChecked = time.Time{}
	trustForKnown = false
	trustMu.Unlock()
}

var runCertutilFn = runCertutil

func runCertutil(args ...string) ([]byte, error) {
	cmd := exec.Command("certutil", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd.CombinedOutput()
}

func InstallTrust(certPath string) error {
	if !IsAdmin() {
		return errors.New("trust store install requires Administrator")
	}
	out, err := runCertutilFn("-addstore", "-f", "Root", certPath)
	if err != nil {
		return errs.New("certutil failed: "+err.Error()+": "+strings.TrimSpace(string(out)), err)
	}
	InvalidateTrustCache()
	return nil
}

func UninstallTrust(ca *CA) error {
	if !isAdminFn() {
		return errors.New("trust store removal requires Administrator")
	}
	id := caCommonName
	if hash := caThumbprint(ca); hash != "" && trustHashInstalledLive(hash) {
		id = hash
	}
	out, err := runCertutilFn("-delstore", "Root", id)
	if err != nil {
		return errs.New("certutil failed: "+err.Error()+": "+strings.TrimSpace(string(out)), err)
	}
	InvalidateTrustCache()
	return nil
}

func caThumbprint(ca *CA) string {
	if ca == nil || ca.Cert == nil {
		return ""
	}
	sum := sha1.Sum(ca.Cert.Raw)
	return hex.EncodeToString(sum[:])
}

func TrustInstalled() bool {
	trustMu.Lock()
	fresh := trustKnown && time.Since(trustChecked) < trustInstalledTTL
	if fresh || trustInFlight {
		v := trustCached
		trustMu.Unlock()
		return v
	}
	trustInFlight = true
	cached := trustCached
	trustMu.Unlock()

	go func() {
		v := trustInstalledLive()
		trustMu.Lock()
		trustCached = v
		trustChecked = time.Now()
		trustKnown = true
		trustInFlight = false
		notify := trustNotify
		trustMu.Unlock()
		if notify != nil {
			notify()
		}
	}()
	return cached
}

func TrustInstalledFor(ca *CA) bool {
	if ca == nil || ca.Cert == nil {
		return false
	}
	hash := caThumbprint(ca)

	trustMu.Lock()
	if trustForHash != hash {
		trustForHash = hash
		trustForKnown = false
		trustForCached = false
	}
	fresh := trustForKnown && time.Since(trustForChecked) < trustInstalledTTL
	if fresh || trustForInFlight {
		v := trustForCached
		trustMu.Unlock()
		return v
	}
	trustForInFlight = true
	cached := trustForCached
	trustMu.Unlock()

	go func() {
		v := trustHashInstalledLive(hash)
		trustMu.Lock()
		if trustForHash == hash {
			trustForCached = v
			trustForChecked = time.Now()
			trustForKnown = true
		}
		trustForInFlight = false
		notify := trustNotify
		trustMu.Unlock()
		if notify != nil {
			notify()
		}
	}()
	return cached
}

func trustHashInstalledLive(hash string) bool {
	out, err := runCertutilFn("-store", "Root", hash)
	if err != nil {
		return false
	}
	compact := strings.ToLower(strings.ReplaceAll(string(out), " ", ""))
	return strings.Contains(compact, hash)
}

func trustInstalledLive() bool {
	out, err := runCertutilFn("-store", "Root", caCommonName)
	if err != nil {
		return false
	}
	return strings.Contains(string(out), caCommonName)
}
