package branch

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"
)

// GenerateCredentials creates a new BranchCredentials with a cryptographically
// random password of at least 32 bytes, encoded as base64url.
func GenerateCredentials() (BranchCredentials, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return BranchCredentials{}, fmt.Errorf("generate password: %w", err)
	}

	return BranchCredentials{
		Username:  "root",
		Password:  base64.RawURLEncoding.EncodeToString(raw),
		CreatedAt: time.Now(),
	}, nil
}
