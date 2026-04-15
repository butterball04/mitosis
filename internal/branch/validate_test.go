package branch

import (
	"strings"
	"testing"
)

func TestValidateName_AcceptsValid(t *testing.T) {
	valid := []string{"feat-1", "my_branch", "a", "abc-def-ghi"}
	for _, name := range valid {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
}

func TestValidateName_RejectsUppercase(t *testing.T) {
	err := ValidateName("Feat-1")
	if err == nil {
		t.Fatal("ValidateName(\"Feat-1\") = nil, want error")
	}
	if !strings.Contains(err.Error(), "lowercase") {
		t.Errorf("error should mention 'lowercase', got: %v", err)
	}
}

func TestValidateName_RejectsSpecialChars(t *testing.T) {
	cases := []struct {
		name string
		char string
	}{
		{"feat/slash", "/"},
		{"feat.dot", "."},
	}
	for _, tc := range cases {
		err := ValidateName(tc.name)
		if err == nil {
			t.Errorf("ValidateName(%q) = nil, want error for special char %q", tc.name, tc.char)
		}
	}
}

func TestValidateName_RejectsLeadingDigit(t *testing.T) {
	err := ValidateName("123num")
	if err == nil {
		t.Fatal("ValidateName(\"123num\") = nil, want error")
	}
	if !strings.Contains(err.Error(), "start with a lowercase letter") {
		t.Errorf("error should mention starting letter requirement, got: %v", err)
	}
}

func TestValidateName_RejectsLeadingHyphen(t *testing.T) {
	err := ValidateName("-foo")
	if err == nil {
		t.Fatal("ValidateName(\"-foo\") = nil, want error")
	}
	if !strings.Contains(err.Error(), "start with a lowercase letter") {
		t.Errorf("error should mention starting letter requirement, got: %v", err)
	}
}

func TestValidateName_RejectsConsecutiveHyphens(t *testing.T) {
	err := ValidateName("a--b")
	if err == nil {
		t.Fatal("ValidateName(\"a--b\") = nil, want error")
	}
	if !strings.Contains(err.Error(), "consecutive hyphens") {
		t.Errorf("error should mention consecutive hyphens, got: %v", err)
	}
}

func TestValidateName_RejectsOver63Chars(t *testing.T) {
	long := "a" + strings.Repeat("b", 63) // 64 chars total
	err := ValidateName(long)
	if err == nil {
		t.Fatalf("ValidateName(%d chars) = nil, want error", len(long))
	}
	if !strings.Contains(err.Error(), "at most 63") {
		t.Errorf("error should mention 63 char limit, got: %v", err)
	}

	// Exactly 63 chars should be fine
	exact := "a" + strings.Repeat("b", 62) // 63 chars total
	if err := ValidateName(exact); err != nil {
		t.Errorf("ValidateName(%d chars) = %v, want nil", len(exact), err)
	}
}

func TestValidateName_RejectsReservedNames(t *testing.T) {
	reserved := []string{"base", "main", "default"}
	for _, name := range reserved {
		err := ValidateName(name)
		if err == nil {
			t.Errorf("ValidateName(%q) = nil, want error for reserved name", name)
		}
		if !strings.Contains(err.Error(), "reserved") {
			t.Errorf("error for %q should mention 'reserved', got: %v", name, err)
		}
	}
}

func TestValidateName_RejectsEmpty(t *testing.T) {
	err := ValidateName("")
	if err == nil {
		t.Fatal("ValidateName(\"\") = nil, want error")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("error should mention 'empty', got: %v", err)
	}
}
