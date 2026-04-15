package auth_test

import (
	"encoding/base64"
	"testing"

	"github.com/butterball04/mitosis/internal/auth"
)

func TestGenerateTokenReturnsBase64URL(t *testing.T) {
	token, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error: %v", err)
	}
	if token == "" {
		t.Fatal("GenerateToken() returned empty string")
	}

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("token is not valid base64url: %v", err)
	}
	if len(raw) < 32 {
		t.Errorf("decoded token length = %d, want >= 32", len(raw))
	}
}

func TestGenerateTokenUniqueness(t *testing.T) {
	t1, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() [1] error: %v", err)
	}
	t2, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() [2] error: %v", err)
	}
	if t1 == t2 {
		t.Error("two generated tokens are identical")
	}
}
