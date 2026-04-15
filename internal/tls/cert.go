package tls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// GenerateSelfSignedCerts generates a CA key/cert and server key/cert signed by that CA.
// Files are written to the given directory. Returns nil on success.
//
// `hosts` is an optional list of additional hostnames or IP addresses that the server
// certificate should be valid for (in addition to the always-included "localhost" and
// "127.0.0.1"). Each entry may be either a DNS name or an IP literal.
//
// Generated files:
//   - ca.key    (CA private key, 0600)
//   - ca.pem    (CA certificate, 0644)
//   - server.key (server private key, 0600)
//   - server.crt (server certificate signed by CA, 0644)
func GenerateSelfSignedCerts(dir string, hosts ...string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create tls directory: %w", err)
	}

	// Generate CA private key
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate CA key: %w", err)
	}

	// Generate CA certificate (self-signed, 1-year validity)
	caSerial, err := randomSerial()
	if err != nil {
		return err
	}

	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber: caSerial,
		Subject: pkix.Name{
			CommonName:   "mitosis CA",
			Organization: []string{"mitosis"},
		},
		NotBefore:             now,
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
	}

	caCertDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return fmt.Errorf("create CA certificate: %w", err)
	}

	caCert, err := x509.ParseCertificate(caCertDER)
	if err != nil {
		return fmt.Errorf("parse CA certificate: %w", err)
	}

	// Generate server private key
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate server key: %w", err)
	}

	// Generate server certificate signed by CA (1-year validity)
	serverSerial, err := randomSerial()
	if err != nil {
		return err
	}

	serverTemplate := &x509.Certificate{
		SerialNumber: serverSerial,
		Subject: pkix.Name{
			CommonName:   "mitosis server",
			Organization: []string{"mitosis"},
		},
		NotBefore: now,
		NotAfter:  now.Add(365 * 24 * time.Hour),
		KeyUsage:  x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
		DNSNames:    []string{"localhost"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}

	for _, h := range hosts {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if ip := net.ParseIP(h); ip != nil {
			serverTemplate.IPAddresses = append(serverTemplate.IPAddresses, ip)
		} else {
			serverTemplate.DNSNames = append(serverTemplate.DNSNames, h)
		}
	}

	serverCertDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		return fmt.Errorf("create server certificate: %w", err)
	}

	// Write CA key (0600)
	if err := writeKeyFile(filepath.Join(dir, "ca.key"), caKey); err != nil {
		return fmt.Errorf("write CA key: %w", err)
	}

	// Write CA cert (0644)
	if err := writeCertFile(filepath.Join(dir, "ca.pem"), caCertDER); err != nil {
		return fmt.Errorf("write CA cert: %w", err)
	}

	// Write server key (0600)
	if err := writeKeyFile(filepath.Join(dir, "server.key"), serverKey); err != nil {
		return fmt.Errorf("write server key: %w", err)
	}

	// Write server cert (0644)
	if err := writeCertFile(filepath.Join(dir, "server.crt"), serverCertDER); err != nil {
		return fmt.Errorf("write server cert: %w", err)
	}

	return nil
}

func randomSerial() (*big.Int, error) {
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, fmt.Errorf("generate serial number: %w", err)
	}
	return serial, nil
}

func writeKeyFile(path string, key *ecdsa.PrivateKey) error {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}

	block := &pem.Block{
		Type:  "EC PRIVATE KEY",
		Bytes: der,
	}

	return os.WriteFile(path, pem.EncodeToMemory(block), 0600)
}

func writeCertFile(path string, certDER []byte) error {
	block := &pem.Block{
		Type:  "CERTIFICATE",
		Bytes: certDER,
	}

	return os.WriteFile(path, pem.EncodeToMemory(block), 0644)
}
