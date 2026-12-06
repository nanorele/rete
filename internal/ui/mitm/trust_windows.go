//go:build windows

package mitm

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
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

func InstallTrust(certPath string) error {
	if !IsAdmin() {
		return errors.New("trust store install requires Administrator")
	}
	cmd := exec.Command("certutil", "-addstore", "-f", "Root", certPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("certutil failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	InvalidateTrustCache()
	return nil
}

func UninstallTrust() error {
	if !IsAdmin() {
		return errors.New("trust store removal requires Administrator")
	}
	cmd := exec.Command("certutil", "-delstore", "Root", caCommonName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("certutil failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	InvalidateTrustCache()
	return nil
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
	sum := sha1.Sum(ca.Cert.Raw)
	hash := hex.EncodeToString(sum[:])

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
	cmd := exec.Command("certutil", "-store", "Root", hash)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	compact := strings.ToLower(strings.ReplaceAll(string(out), " ", ""))
	return strings.Contains(compact, hash)
}

func trustInstalledLive() bool {
	cmd := exec.Command("certutil", "-store", "Root", caCommonName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), caCommonName)
}
