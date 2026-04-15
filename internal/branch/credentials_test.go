package branch_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
)

func TestGenerateCredentialsUsernameIsRoot(t *testing.T) {
	creds, err := branch.GenerateCredentials()
	if err != nil {
		t.Fatalf("GenerateCredentials() error: %v", err)
	}
	if creds.Username != "root" {
		t.Errorf("Username = %q, want %q", creds.Username, "root")
	}
}

func TestGenerateCredentialsPasswordAtLeast32Bytes(t *testing.T) {
	creds, err := branch.GenerateCredentials()
	if err != nil {
		t.Fatalf("GenerateCredentials() error: %v", err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(creds.Password)
	if err != nil {
		t.Fatalf("decode password: %v", err)
	}
	if len(raw) < 32 {
		t.Errorf("decoded password length = %d, want >= 32", len(raw))
	}
}

func TestGenerateCredentialsUniqueness(t *testing.T) {
	creds1, err := branch.GenerateCredentials()
	if err != nil {
		t.Fatalf("GenerateCredentials() [1] error: %v", err)
	}
	creds2, err := branch.GenerateCredentials()
	if err != nil {
		t.Fatalf("GenerateCredentials() [2] error: %v", err)
	}
	if creds1.Password == creds2.Password {
		t.Error("two generated credentials have the same password")
	}
}

func TestGenerateCredentialsCreatedAtIsNow(t *testing.T) {
	before := time.Now().Add(-time.Second)
	creds, err := branch.GenerateCredentials()
	if err != nil {
		t.Fatalf("GenerateCredentials() error: %v", err)
	}
	after := time.Now().Add(time.Second)

	if creds.CreatedAt.Before(before) || creds.CreatedAt.After(after) {
		t.Errorf("CreatedAt = %v, want between %v and %v", creds.CreatedAt, before, after)
	}
}
