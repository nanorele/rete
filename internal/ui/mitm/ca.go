package mitm

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"rete/pkg/errs"
)

const (
	caCertFile     = "rete-ca.crt"
	caKeyFile      = "rete-ca.key"
	caCommonName   = "Rete MITM Root CA"
	caOrganization = "Rete"
	caValidity     = 10 * 365 * 24 * time.Hour
	leafValidity   = 365 * 24 * time.Hour
	leafCacheLimit = 256
)

type CA struct {
	Cert    *x509.Certificate
	Key     *rsa.PrivateKey
	CertPEM []byte
	KeyPEM  []byte

	mu     sync.Mutex
	leaves map[string]*tls.Certificate
}

func CACertPath(dir string) string { return filepath.Join(dir, caCertFile) }
func CAKeyPath(dir string) string  { return filepath.Join(dir, caKeyFile) }

func ReteTrustPool() *x509.CertPool {
	caPath := CACertPath(MITMDir())
	if _, err := os.Stat(caPath); err != nil {
		return nil
	}
	pemBytes, err := os.ReadFile(caPath)
	if err != nil {
		return nil
	}
	systemPool, _ := x509.SystemCertPool()
	if systemPool == nil {
		systemPool = x509.NewCertPool()
	}
	if !systemPool.AppendCertsFromPEM(pemBytes) {
		return nil
	}
	return systemPool
}

const (
	legacyCAName = "tracto-ca"
	caFileName   = "rete-ca"
)

func MigrateLegacyCA(dir string) {
	legacy, current := legacyCAName, caFileName
	if _, err := os.Stat(filepath.Join(dir, current+".crt")); err == nil {
		return
	}
	for _, ext := range []string{".crt", ".key"} {
		if _, err := os.Stat(filepath.Join(dir, legacy+ext)); err != nil {
			return
		}
	}
	for _, ext := range []string{".crt", ".key", ".pem", ".der"} {
		from := filepath.Join(dir, legacy+ext)
		if _, err := os.Stat(from); err != nil {
			continue
		}
		_ = os.Rename(from, filepath.Join(dir, current+ext))
	}
}

func LoadCA(dir string) (*CA, error) {
	certPEM, err := os.ReadFile(CACertPath(dir))
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(CAKeyPath(dir))
	if err != nil {
		return nil, err
	}

	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return nil, errors.New("ca: invalid certificate PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, errs.Wrap("ca: parse cert", err)
	}

	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, errors.New("ca: invalid key PEM")
	}
	var key *rsa.PrivateKey
	switch keyBlock.Type {
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	case "PRIVATE KEY":
		k, e := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
		if e != nil {
			return nil, errs.Wrap("ca: parse pkcs8", e)
		}
		var ok bool
		if key, ok = k.(*rsa.PrivateKey); !ok {
			return nil, errors.New("ca: not an RSA key")
		}
	default:
		return nil, errors.New("ca: unsupported key block " + strconv.Quote(keyBlock.Type))
	}
	if err != nil {
		return nil, errs.Wrap("ca: parse key", err)
	}

	return &CA{
		Cert:    cert,
		Key:     key,
		CertPEM: certPEM,
		KeyPEM:  keyPEM,
		leaves:  make(map[string]*tls.Certificate),
	}, nil
}

func GenerateCA() (*CA, error) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return nil, errs.Wrap("ca: rsa keygen", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, errs.Wrap("ca: serial", err)
	}
	pubBytes, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, errs.Wrap("ca: marshal public", err)
	}
	skid := sha1.Sum(pubBytes)

	now := time.Now().Add(-1 * time.Minute)
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   caCommonName,
			Organization: []string{caOrganization},
		},
		NotBefore:             now,
		NotAfter:              now.Add(caValidity),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		SubjectKeyId:          skid[:],
	}

	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, errs.Wrap("ca: self-sign", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, errs.Wrap("ca: re-parse", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	return &CA{
		Cert:    cert,
		Key:     key,
		CertPEM: certPEM,
		KeyPEM:  keyPEM,
		leaves:  make(map[string]*tls.Certificate),
	}, nil
}

func (ca *CA) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(CACertPath(dir), ca.CertPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(CAKeyPath(dir), ca.KeyPEM, 0o600); err != nil {
		return err
	}
	return nil
}

func (ca *CA) Fingerprint() string {
	if ca.Cert == nil {
		return ""
	}
	h := sha1.Sum(ca.Cert.Raw)
	parts := make([]string, len(h))
	for i, b := range h {
		parts[i] = strings.ToUpper(hex.EncodeToString([]byte{b}))
	}
	return strings.Join(parts, ":")
}

func (ca *CA) LeafFor(host string) (*tls.Certificate, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return nil, errors.New("ca: empty host")
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}

	ca.mu.Lock()
	if cached, ok := ca.leaves[host]; ok {
		ca.mu.Unlock()
		return cached, nil
	}
	ca.mu.Unlock()

	leaf, err := ca.mintLeaf(host)
	if err != nil {
		return nil, err
	}

	ca.mu.Lock()
	if len(ca.leaves) >= leafCacheLimit {

		ca.leaves = make(map[string]*tls.Certificate, leafCacheLimit)
	}
	ca.leaves[host] = leaf
	ca.mu.Unlock()
	return leaf, nil
}

func (ca *CA) mintLeaf(host string) (*tls.Certificate, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, errs.Wrap("ca: leaf keygen", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, errs.Wrap("ca: leaf serial", err)
	}
	pubBytes, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, errs.Wrap("ca: marshal leaf pub", err)
	}
	skid := sha1.Sum(pubBytes)

	now := time.Now().Add(-1 * time.Minute)
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: host,
		},
		NotBefore:             now,
		NotAfter:              now.Add(leafValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,

		SubjectKeyId:   skid[:],
		AuthorityKeyId: ca.Cert.SubjectKeyId,
	}
	if ip := net.ParseIP(host); ip != nil {
		tpl.IPAddresses = []net.IP{ip}
	} else {
		tpl.DNSNames = []string{host}
	}

	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.Cert, &key.PublicKey, ca.Key)
	if err != nil {
		return nil, errs.Wrap("ca: sign leaf", err)
	}
	return &tls.Certificate{
		Certificate: [][]byte{der, ca.Cert.Raw},
		PrivateKey:  key,
		Leaf:        nil,
	}, nil
}
