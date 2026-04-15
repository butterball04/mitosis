package tls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckCertExpiry_NoWarningWhenFarFromExpiry(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	writeTempCert(t, certPath, 365*24*time.Hour)

	days, warning, err := CheckCertExpiry(certPath, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if warning != "" {
		t.Errorf("expected no warning, got: %s", warning)
	}
	if days < 360 {
		t.Errorf("expected ~365 days remaining, got %d", days)
	}
}

func TestCheckCertExpiry_WarningWhenCloseToExpiry(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	writeTempCert(t, certPath, 15*24*time.Hour)

	days, warning, err := CheckCertExpiry(certPath, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if warning == "" {
		t.Error("expected a warning for cert expiring in 15 days")
	}
	if days > 16 || days < 14 {
		t.Errorf("expected ~15 days remaining, got %d", days)
	}
}

func TestCheckCertExpiry_ExpiredCert(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")

	// Write an already-expired certificate
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     time.Now().Add(-24 * time.Hour),
	}
	certDER, _ := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	block := &pem.Block{Type: "CERTIFICATE", Bytes: certDER}
	os.WriteFile(certPath, pem.EncodeToMemory(block), 0644)

	days, warning, err := CheckCertExpiry(certPath, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if warning == "" {
		t.Error("expected warning for expired cert")
	}
	if days > 0 {
		t.Errorf("expected negative or zero days, got %d", days)
	}
}

func TestCheckCertExpiry_MissingFile(t *testing.T) {
	_, _, err := CheckCertExpiry("/nonexistent/cert.pem", 30)
	if err == nil {
		t.Error("expected error for missing file")
	}
}

func TestCheckCertExpiry_InvalidPEM(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "bad.pem")
	os.WriteFile(certPath, []byte("not a PEM file"), 0644)

	_, _, err := CheckCertExpiry(certPath, 30)
	if err == nil {
		t.Error("expected error for invalid PEM")
	}
}

// writeTempCert creates a self-signed certificate with the given validity duration.
func writeTempCert(t *testing.T, path string, validity time.Duration) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(validity),
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	block := &pem.Block{Type: "CERTIFICATE", Bytes: certDER}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0644); err != nil {
		t.Fatal(err)
	}
}
