package mitm

import (
	"bytes"
	"crypto/x509"
	"errors"
	"image"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAudit14_GenerateCADoesNotBlockTheFrame(t *testing.T) {
	rig := newUIRig(t, image.Pt(1200, 800))
	rig.sidebarFrames(2)
	if rig.s.Proxy.CA() != nil {
		t.Skip("a CA is already present")
	}
	rig.s.GenCABtn.Click()
	start := time.Now()
	rig.sidebarFrames(1)
	inFrame := time.Since(start)
	if rig.s.Proxy.CA() != nil {
		t.Errorf("the CA was generated inside the click frame (%v on the UI goroutine); it must be generated in the background", inFrame)
	}
	deadline := time.Now().Add(60 * time.Second)
	for rig.s.Proxy.CA() == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		rig.sidebarFrames(1)
	}
	if rig.s.Proxy.CA() == nil {
		t.Fatal("the CA never appeared after Generate")
	}
	if !strings.HasPrefix(rig.s.CABanner, "CA generated") {
		t.Errorf("banner = %q", rig.s.CABanner)
	}
}

func TestLegacyCAFilesAreAdopted(t *testing.T) {
	dir := t.TempDir()
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	if err := ca.Save(dir); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".crt", ".key"} {
		if err := os.Rename(dir+"/"+caFileName+ext, dir+"/"+legacyCAName+ext); err != nil {
			t.Fatal(err)
		}
	}
	MigrateLegacyCA(dir)
	loaded, err := LoadCA(dir)
	if err != nil {
		t.Fatalf("a CA saved under the legacy file name must still load: %v", err)
	}
	if loaded.Fingerprint() != ca.Fingerprint() {
		t.Error("the adopted CA is not the legacy one")
	}
}

func TestLoadCAMissingFile(t *testing.T) {
	dir := t.TempDir()
	_, err := LoadCA(dir)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected ErrNotExist, got %v", err)
	}

	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CACertPath(dir), ca.CertPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadCA(dir)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected ErrNotExist for missing key, got %v", err)
	}
}

func TestLoadCAGarbageFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(CACertPath(dir), []byte("not pem at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CAKeyPath(dir), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadCA(dir)
	if err == nil {
		t.Fatal("expected error decoding garbage")
	}
}

func TestCAPathHelpers(t *testing.T) {
	dir := filepath.Join("a", "b")
	if got := CACertPath(dir); !strings.HasSuffix(got, caCertFile) {
		t.Errorf("CACertPath = %q", got)
	}
	if got := CAKeyPath(dir); !strings.HasSuffix(got, caKeyFile) {
		t.Errorf("CAKeyPath = %q", got)
	}
}

func TestCAGenerateProperties(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	if !ca.Cert.IsCA {
		t.Error("Cert.IsCA must be true")
	}
	if !ca.Cert.BasicConstraintsValid {
		t.Error("BasicConstraintsValid must be true")
	}
	if !ca.Cert.MaxPathLenZero {
		t.Error("MaxPathLenZero must be true (no intermediate CAs allowed)")
	}
	if ca.Cert.MaxPathLen != 0 {
		t.Errorf("MaxPathLen = %d, want 0", ca.Cert.MaxPathLen)
	}
	if ca.Cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Error("CA must have KeyUsageCertSign")
	}
	if len(ca.Cert.SubjectKeyId) == 0 {
		t.Error("CA must populate SubjectKeyId for AKI chaining")
	}

	dur := ca.Cert.NotAfter.Sub(ca.Cert.NotBefore)
	want := caValidity + 1*time.Minute
	if dur < want-time.Minute || dur > want+time.Minute {
		t.Errorf("validity = %v, want ~%v", dur, want)
	}

	if ca.Cert.Subject.CommonName != caCommonName {
		t.Errorf("CN = %q", ca.Cert.Subject.CommonName)
	}
}

func TestCAFingerprintNonEmpty(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	fp := ca.Fingerprint()
	if fp == "" {
		t.Fatal("fingerprint empty")
	}

	if len(fp) != 59 {
		t.Errorf("len(fp) = %d, want 59 (%q)", len(fp), fp)
	}

	if (&CA{}).Fingerprint() != "" {
		t.Error("empty CA must return empty fingerprint")
	}
}

func TestCALeafForVariants(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}

	if _, err := ca.LeafFor(""); err == nil {
		t.Error("empty host should error")
	}

	if _, err := ca.LeafFor("   "); err == nil {
		t.Error("whitespace-only host should error")
	}

	leaf, err := ca.LeafFor("example.com")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(leaf.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.DNSNames) != 1 || parsed.DNSNames[0] != "example.com" {
		t.Errorf("DNS SANs = %v", parsed.DNSNames)
	}
	if len(parsed.IPAddresses) != 0 {
		t.Errorf("unexpected IP SANs = %v", parsed.IPAddresses)
	}

	hasServer := false
	hasClient := false
	for _, u := range parsed.ExtKeyUsage {
		switch u {
		case x509.ExtKeyUsageServerAuth:
			hasServer = true
		case x509.ExtKeyUsageClientAuth:
			hasClient = true
		}
	}
	if !hasServer || !hasClient {
		t.Errorf("EKUs = %v, want both ServerAuth+ClientAuth", parsed.ExtKeyUsage)
	}

	if !bytes.Equal(parsed.AuthorityKeyId, ca.Cert.SubjectKeyId) {
		t.Errorf("AKI %x != CA SKI %x", parsed.AuthorityKeyId, ca.Cert.SubjectKeyId)
	}

	dur := parsed.NotAfter.Sub(parsed.NotBefore)
	want := leafValidity + 1*time.Minute
	if dur < want-time.Minute || dur > want+time.Minute {
		t.Errorf("leaf validity = %v, want ~%v", dur, want)
	}
	if parsed.IsCA {
		t.Error("leaf must not be CA")
	}

	leaf2, err := ca.LeafFor("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := x509.ParseCertificate(leaf2.Certificate[0])
	if len(p2.IPAddresses) != 1 || !p2.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("IP SANs = %v", p2.IPAddresses)
	}
	if len(p2.DNSNames) != 0 {
		t.Errorf("unexpected DNS SANs for IP leaf: %v", p2.DNSNames)
	}

	leaf3, err := ca.LeafFor("Example.com:8443")
	if err != nil {
		t.Fatal(err)
	}
	p3, _ := x509.ParseCertificate(leaf3.Certificate[0])
	if len(p3.DNSNames) != 1 || p3.DNSNames[0] != "example.com" {
		t.Errorf("DNS SAN with port stripped = %v", p3.DNSNames)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca.Cert)
	if _, err := parsed.Verify(x509.VerifyOptions{
		Roots:     roots,
		DNSName:   "example.com",
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Errorf("leaf chain failed to verify: %v", err)
	}
}

func TestCALeafForCaching(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	a, err := ca.LeafFor("Example.COM")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ca.LeafFor("example.com")
	if err != nil {
		t.Fatal(err)
	}

	if a != b {
		t.Error("LeafFor must cache and return same *tls.Certificate for case-insensitive host")
	}
}

func TestCALeafCacheEviction(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < leafCacheLimit; i++ {
		if _, err := ca.LeafFor("h" + strconv.Itoa(i) + ".example"); err != nil {
			t.Fatal(err)
		}
	}
	ca.mu.Lock()
	got := len(ca.leaves)
	ca.mu.Unlock()
	if got != leafCacheLimit {
		t.Fatalf("cache size pre-eviction = %d, want %d", got, leafCacheLimit)
	}

	if _, err := ca.LeafFor("trigger.example"); err != nil {
		t.Fatal(err)
	}
	ca.mu.Lock()
	got = len(ca.leaves)
	ca.mu.Unlock()
	if got != 1 {
		t.Fatalf("cache size post-eviction = %d, want 1", got)
	}
}

func TestCASaveAndReload(t *testing.T) {
	dir := t.TempDir()
	gen, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Save(dir); err != nil {
		t.Fatal(err)
	}

	if st, err := os.Stat(CACertPath(dir)); err == nil {
		_ = st
	} else {
		t.Fatalf("cert file missing: %v", err)
	}
	if _, err := os.Stat(CAKeyPath(dir)); err != nil {
		t.Fatalf("key file missing: %v", err)
	}

	loaded, err := LoadCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Fingerprint() != gen.Fingerprint() {
		t.Errorf("fingerprint mismatch after reload")
	}
	if loaded.Key.N.Cmp(gen.Key.N) != 0 {
		t.Errorf("private key not preserved across save/load")
	}

	leaf, err := loaded.LeafFor("re.example")
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(leaf.Certificate[0])
	roots := x509.NewCertPool()
	roots.AddCert(gen.Cert)
	if _, err := parsed.Verify(x509.VerifyOptions{
		Roots:     roots,
		DNSName:   "re.example",
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Errorf("leaf from reloaded CA does not chain to original: %v", err)
	}
}

func TestCASaveBadDir(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}

	parent := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	bad := filepath.Join(parent, "sub")
	if err := ca.Save(bad); err == nil {
		t.Fatal("expected error saving under non-directory parent")
	}
}

func TestReteTrustPool(t *testing.T) {
	setupTestConfigDir(t)
	if pool := ReteTrustPool(); pool != nil {
		t.Fatal("no CA on disk must yield a nil pool")
	}

	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	if err := ca.Save(MITMDir()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if pool := ReteTrustPool(); pool == nil {
		t.Fatal("a saved CA must produce a pool")
	}

	if err := os.WriteFile(CACertPath(MITMDir()), []byte("not a pem"), 0o644); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if pool := ReteTrustPool(); pool != nil {
		t.Fatal("garbage cert file must yield a nil pool")
	}
}

func TestLoadCA_KeyBlockVariants(t *testing.T) {
	dir := t.TempDir()
	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	if err := ca.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if err := os.WriteFile(CAKeyPath(dir), []byte("-----BEGIN NOPE-----\nAAAA\n-----END NOPE-----\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadCA(dir); err == nil || !strings.Contains(err.Error(), "unsupported key block") {
		t.Fatalf("want unsupported key block error, got %v", err)
	}

	if err := os.WriteFile(CAKeyPath(dir), []byte("-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadCA(dir); err == nil || !strings.Contains(err.Error(), "parse key") {
		t.Fatalf("want parse key error, got %v", err)
	}

	if err := os.Remove(CAKeyPath(dir)); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := LoadCA(dir); err == nil {
		t.Fatal("missing key file must error")
	}
}

func TestCASave_MkdirFailure(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	if err := ca.Save(filepath.Join(blocker, "sub")); err == nil {
		t.Fatal("saving under a regular file must fail")
	}
}

func TestCAGenerateAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	gen, err := GenerateCA()
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Save(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Fingerprint() != gen.Fingerprint() {
		t.Fatalf("fingerprint mismatch: got %s want %s", loaded.Fingerprint(), gen.Fingerprint())
	}

	leaf, err := loaded.LeafFor("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.Certificate) != 2 {
		t.Fatalf("expected leaf+CA chain (len=2), got %d", len(leaf.Certificate))
	}
}

func TestB18_PendingSaveSchedulesOneWakeup(t *testing.T) {
	rig := newUIRig(t, image.Pt(1300, 800))
	rig.frames(2)
	rig.s.MarkDirty()
	rig.frame()
	at, ok := rig.r.WakeupTime()
	if !ok {
		t.Fatal("a pending config save does not schedule a frame through the frame clock (it arms a new timer every frame)")
	}
	if d := at.Sub(rig.now); d <= 0 || d > 700*time.Millisecond {
		t.Errorf("wakeup scheduled %v ahead, want about half a second", d)
	}
}
