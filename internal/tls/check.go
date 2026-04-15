package tls

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"time"
)

// CheckCertExpiry reads a PEM-encoded certificate file and checks how many days
// remain before it expires. If the remaining days are less than or equal to
// warnDays, a warning message is returned. Returns the number of days remaining,
// an optional warning string, and any error encountered.
func CheckCertExpiry(certPath string, warnDays int) (daysRemaining int, warning string, err error) {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return 0, "", fmt.Errorf("read certificate: %w", err)
	}

	block, _ := pem.Decode(data)
	if block == nil {
		return 0, "", fmt.Errorf("no PEM block found in %s", certPath)
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return 0, "", fmt.Errorf("parse certificate: %w", err)
	}

	remaining := time.Until(cert.NotAfter)
	days := int(remaining.Hours() / 24)

	if days <= 0 {
		return days, fmt.Sprintf("certificate %s has expired", certPath), nil
	}

	if days <= warnDays {
		return days, fmt.Sprintf("certificate %s expires in %d days", certPath, days), nil
	}

	return days, "", nil
}
