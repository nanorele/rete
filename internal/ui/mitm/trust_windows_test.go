//go:build windows

package mitm

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
)

func init() {
	runCertutilFn = func(...string) ([]byte, error) {
		return nil, errors.New("certutil is replaced in tests")
	}
}

type certutilFake struct {
	mu     sync.Mutex
	store  map[string]bool
	calls  [][]string
	failOn string
}

func (f *certutilFake) run(args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string(nil), args...))
	if len(args) == 0 {
		return nil, errors.New("no arguments")
	}
	if f.failOn == args[0] {
		return []byte("CertUtil: access denied"), errors.New("exit status 1")
	}
	id := args[len(args)-1]
	switch args[0] {
	case "-store":
		if !f.store[id] {
			return []byte("CertUtil: -store command FAILED: object was not found"), errors.New("exit status 1")
		}
		if id == caCommonName {
			return []byte("Subject: CN=" + caCommonName + "\nCertUtil: -store command completed successfully."), nil
		}
		var spaced strings.Builder
		for i := 0; i < len(id); i += 2 {
			if i > 0 {
				spaced.WriteByte(' ')
			}
			spaced.WriteString(id[i : i+2])
		}
		return []byte("Cert Hash(sha1): " + spaced.String() + "\nCertUtil: -store command completed successfully."), nil
	case "-delstore":
		delete(f.store, id)
		return []byte("CertUtil: -delstore command completed successfully."), nil
	}
	return nil, errors.New("unexpected certutil verb " + args[0])
}

func (f *certutilFake) deleted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for _, c := range f.calls {
		if c[0] == "-delstore" {
			ids = append(ids, c[len(c)-1])
		}
	}
	return ids
}

func useCertutilFake(t *testing.T, installed ...string) *certutilFake {
	t.Helper()
	f := &certutilFake{store: map[string]bool{}}
	for _, id := range installed {
		f.store[id] = true
	}
	prev := runCertutilFn
	runCertutilFn = f.run
	resetTrustFakes()
	testAdmin.Store(true)
	t.Cleanup(func() {
		runCertutilFn = prev
		resetTrustFakes()
		InvalidateTrustCache()
	})
	return f
}

func thumbprintOf(t *testing.T, ca *CA) string {
	t.Helper()
	sum := sha1.Sum(ca.Cert.Raw)
	return hex.EncodeToString(sum[:])
}

func TestUninstallTrustTargetsCAThumbprint(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	hash := thumbprintOf(t, ca)
	fake := useCertutilFake(t, hash, caCommonName)

	if err := UninstallTrust(ca); err != nil {
		t.Fatalf("UninstallTrust: %v", err)
	}
	got := fake.deleted()
	if len(got) != 1 || got[0] != hash {
		t.Fatalf("delstore ids = %v, want only the SHA-1 thumbprint %s of the current CA", got, hash)
	}
	if !fake.store[caCommonName] {
		t.Error("certificates that merely share the common name must stay when the current CA is found by thumbprint")
	}
}

func TestUninstallTrustRemovesStaleCAByNameOnlyWhenCurrentIsAbsent(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	fake := useCertutilFake(t, caCommonName)
	if err := UninstallTrust(ca); err != nil {
		t.Fatalf("UninstallTrust: %v", err)
	}
	if got := fake.deleted(); len(got) != 1 || got[0] != caCommonName {
		t.Fatalf("delstore ids = %v, want the common name of the stale certificate", got)
	}

	fake = useCertutilFake(t, caCommonName)
	if err := UninstallTrust(nil); err != nil {
		t.Fatalf("UninstallTrust(nil): %v", err)
	}
	if got := fake.deleted(); len(got) != 1 || got[0] != caCommonName {
		t.Fatalf("delstore ids without a loaded CA = %v, want the common name", got)
	}
}

func TestUninstallTrustRequiresAdminAndReportsCertutilFailure(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	hash := thumbprintOf(t, ca)
	fake := useCertutilFake(t, hash)
	testAdmin.Store(false)
	if err := UninstallTrust(ca); err == nil {
		t.Fatal("removal without Administrator rights must fail")
	}
	if len(fake.calls) != 0 {
		t.Fatalf("certutil must not run without Administrator rights: %v", fake.calls)
	}

	testAdmin.Store(true)
	fake.failOn = "-delstore"
	if err := UninstallTrust(ca); err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("a certutil failure must be reported with its output, got %v", err)
	}
}

func TestTrustProbesGoThroughTheCertutilSeam(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	hash := thumbprintOf(t, ca)
	fake := useCertutilFake(t, hash)
	if !trustHashInstalledLive(hash) {
		t.Error("an installed thumbprint must be reported as installed")
	}
	if trustInstalledLive() {
		t.Error("the common-name probe must report absent when only the thumbprint is stored")
	}
	if len(fake.calls) != 2 {
		t.Errorf("expected two probes through the seam, got %v", fake.calls)
	}
}
