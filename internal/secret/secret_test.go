package secret_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/butterball04/mitosis/internal/secret"
)

func TestResolve_AWSSSMArnDerivesRegion(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "aws-args")
	aws := filepath.Join(binDir, "aws")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$MITOSIS_TEST_ARGS_FILE"
printf 'resolved-secret\n'
`
	if err := os.WriteFile(aws, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MITOSIS_TEST_ARGS_FILE", argsFile)
	arn := "arn:aws:ssm:us-east-1:123456789012:parameter/mitosis/prod/api-token"

	value, _, err := (secret.SecretRef{AWSSSM: arn}).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if value != "resolved-secret" {
		t.Fatalf("value = %q", value)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--name\n" + arn, "--region\nus-east-1"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("aws args missing %q:\n%s", want, args)
		}
	}
}

func TestResolve_EnvVar(t *testing.T) {
	const envKey = "TEST_SECRET_ENV_VAR"
	const envVal = "my-secret-value"
	os.Setenv(envKey, envVal)
	t.Cleanup(func() { os.Unsetenv(envKey) })

	ref := secret.SecretRef{Env: envKey}
	val, warnings, err := ref.Resolve()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != envVal {
		t.Fatalf("expected %q, got %q", envVal, val)
	}
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", warnings)
	}
}

func TestResolve_File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("file-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}

	value, warnings, err := (secret.SecretRef{File: path}).Resolve()
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if value != "file-secret" {
		t.Fatalf("value = %q, want file-secret", value)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
}

func TestResolve_InlineValue(t *testing.T) {
	ref := secret.SecretRef{Value: "plaintext-secret"}
	val, warnings, err := ref.Resolve()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "plaintext-secret" {
		t.Fatalf("expected %q, got %q", "plaintext-secret", val)
	}
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning, got %d", len(warnings))
	}
	expected := "inline value used for secret; consider using env, file, or aws_ssm reference"
	if warnings[0] != expected {
		t.Fatalf("expected warning %q, got %q", expected, warnings[0])
	}
}

func TestResolve_MissingEnvVar(t *testing.T) {
	const envKey = "TEST_SECRET_MISSING_VAR"
	os.Unsetenv(envKey) // ensure it's not set

	ref := secret.SecretRef{Env: envKey}
	_, _, err := ref.Resolve()
	if err == nil {
		t.Fatal("expected error for missing env var, got nil")
	}
	expectedMsg := `environment variable "TEST_SECRET_MISSING_VAR" is not set`
	if err.Error() != expectedMsg {
		t.Fatalf("expected error %q, got %q", expectedMsg, err.Error())
	}
}

func TestResolve_BothSourcesSet(t *testing.T) {
	ref := secret.SecretRef{Value: "inline", Env: "SOME_VAR"}
	_, _, err := ref.Resolve()
	if err == nil {
		t.Fatal("expected error when both Value and Env are set, got nil")
	}
	expectedMsg := "secret: exactly one of value, env, file, or aws_ssm must be set"
	if err.Error() != expectedMsg {
		t.Fatalf("expected error %q, got %q", expectedMsg, err.Error())
	}
}

func TestResolve_NeitherSourceSet(t *testing.T) {
	ref := secret.SecretRef{}
	_, _, err := ref.Resolve()
	if err == nil {
		t.Fatal("expected error when neither Value nor Env is set, got nil")
	}
	expectedMsg := "secret: exactly one of value, env, file, or aws_ssm must be set"
	if err.Error() != expectedMsg {
		t.Fatalf("expected error %q, got %q", expectedMsg, err.Error())
	}
}

func TestIsEmpty(t *testing.T) {
	tests := []struct {
		name     string
		ref      secret.SecretRef
		expected bool
	}{
		{"both empty", secret.SecretRef{}, true},
		{"value set", secret.SecretRef{Value: "x"}, false},
		{"env set", secret.SecretRef{Env: "X"}, false},
		{"both set", secret.SecretRef{Value: "x", Env: "X"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.ref.IsEmpty()
			if got != tt.expected {
				t.Fatalf("IsEmpty() = %v, want %v", got, tt.expected)
			}
		})
	}
}
