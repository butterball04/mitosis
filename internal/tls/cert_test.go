package tls

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGenerateSelfSignedCerts_ProducesFourFiles(t *testing.T) {
	dir := t.TempDir()
	tlsDir := filepath.Join(dir, "tls")

	if err := GenerateSelfSignedCerts(tlsDir); err != nil {
		t.Fatalf("GenerateSelfSignedCerts failed: %v", err)
	}

	expectedFiles := []string{"ca.key", "ca.pem", "server.key", "server.crt"}
	for _, f := range expectedFiles {
		path := filepath.Join(tlsDir, f)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("expected file %s to exist", f)
		}
	}
}

func TestGenerateSelfSignedCerts_CACertIsSelfSigned(t *testing.T) {
	dir := t.TempDir()
	tlsDir := filepath.Join(dir, "tls")

	if err := GenerateSelfSignedCerts(tlsDir); err != nil {
		t.Fatalf("GenerateSelfSignedCerts failed: %v", err)
	}

	caCert := loadCert(t, filepath.Join(tlsDir, "ca.pem"))

	// Self-signed: Issuer == Subject
	if caCert.Issuer.CommonName != caCert.Subject.CommonName {
		t.Errorf("CA cert issuer CN %q != subject CN %q", caCert.Issuer.CommonName, caCert.Subject.CommonName)
	}

	// Verify self-signed
	if err := caCert.CheckSignatureFrom(caCert); err != nil {
		t.Errorf("CA cert is not self-signed: %v", err)
	}

	if !caCert.IsCA {
		t.Error("CA cert does not have IsCA set")
	}
}

func TestGenerateSelfSignedCerts_ServerCertSignedByCA(t *testing.T) {
	dir := t.TempDir()
	tlsDir := filepath.Join(dir, "tls")

	if err := GenerateSelfSignedCerts(tlsDir); err != nil {
		t.Fatalf("GenerateSelfSignedCerts failed: %v", err)
	}

	caCert := loadCert(t, filepath.Join(tlsDir, "ca.pem"))
	serverCert := loadCert(t, filepath.Join(tlsDir, "server.crt"))

	// Verify server cert with CA pool
	pool := x509.NewCertPool()
	pool.AddCert(caCert)

	opts := x509.VerifyOptions{
		Roots: pool,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
	}

	if _, err := serverCert.Verify(opts); err != nil {
		t.Errorf("server cert verification failed: %v", err)
	}
}

func TestGenerateSelfSignedCerts_ValidityIsOneYear(t *testing.T) {
	dir := t.TempDir()
	tlsDir := filepath.Join(dir, "tls")

	if err := GenerateSelfSignedCerts(tlsDir); err != nil {
		t.Fatalf("GenerateSelfSignedCerts failed: %v", err)
	}

	caCert := loadCert(t, filepath.Join(tlsDir, "ca.pem"))
	serverCert := loadCert(t, filepath.Join(tlsDir, "server.crt"))

	for name, cert := range map[string]*x509.Certificate{
		"CA":     caCert,
		"server": serverCert,
	} {
		validity := cert.NotAfter.Sub(cert.NotBefore)
		expectedDays := 365
		actualDays := int(validity.Hours() / 24)
		if actualDays < expectedDays-1 || actualDays > expectedDays+1 {
			t.Errorf("%s cert validity is %d days, expected ~%d", name, actualDays, expectedDays)
		}
	}
}

func TestGenerateSelfSignedCerts_ServerCertHasSANs(t *testing.T) {
	dir := t.TempDir()
	tlsDir := filepath.Join(dir, "tls")

	if err := GenerateSelfSignedCerts(tlsDir); err != nil {
		t.Fatalf("GenerateSelfSignedCerts failed: %v", err)
	}

	serverCert := loadCert(t, filepath.Join(tlsDir, "server.crt"))

	foundDNS := false
	for _, name := range serverCert.DNSNames {
		if name == "localhost" {
			foundDNS = true
		}
	}
	if !foundDNS {
		t.Error("server cert missing DNS SAN for localhost")
	}

	foundIP := false
	for _, ip := range serverCert.IPAddresses {
		if ip.String() == "127.0.0.1" {
			foundIP = true
		}
	}
	if !foundIP {
		t.Error("server cert missing IP SAN for 127.0.0.1")
	}
}

func TestGenerateSelfSignedCerts_KeyFilePermissions(t *testing.T) {
	dir := t.TempDir()
	tlsDir := filepath.Join(dir, "tls")

	if err := GenerateSelfSignedCerts(tlsDir); err != nil {
		t.Fatalf("GenerateSelfSignedCerts failed: %v", err)
	}

	keyFiles := []string{"ca.key", "server.key"}
	for _, f := range keyFiles {
		info, err := os.Stat(filepath.Join(tlsDir, f))
		if err != nil {
			t.Fatalf("stat %s: %v", f, err)
		}
		perm := info.Mode().Perm()
		if perm != 0600 {
			t.Errorf("%s has permissions %o, expected 0600", f, perm)
		}
	}

	certFiles := []string{"ca.pem", "server.crt"}
	for _, f := range certFiles {
		info, err := os.Stat(filepath.Join(tlsDir, f))
		if err != nil {
			t.Fatalf("stat %s: %v", f, err)
		}
		perm := info.Mode().Perm()
		if perm != 0644 {
			t.Errorf("%s has permissions %o, expected 0644", f, perm)
		}
	}
}

func TestGenerateSelfSignedCerts_ServerCertNotExpired(t *testing.T) {
	dir := t.TempDir()
	tlsDir := filepath.Join(dir, "tls")

	if err := GenerateSelfSignedCerts(tlsDir); err != nil {
		t.Fatalf("GenerateSelfSignedCerts failed: %v", err)
	}

	serverCert := loadCert(t, filepath.Join(tlsDir, "server.crt"))

	now := time.Now()
	if now.Before(serverCert.NotBefore) || now.After(serverCert.NotAfter) {
		t.Error("server cert is not currently valid")
	}
}

func loadCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cert %s: %v", path, err)
	}

	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatalf("no PEM block found in %s", path)
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse cert %s: %v", path, err)
	}

	return cert
}
