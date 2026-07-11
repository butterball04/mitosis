package secret

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"gopkg.in/yaml.v3"
)

// SecretRef holds a reference to a secret value, either inline or via
// an environment variable.
type SecretRef struct {
	Value  string `yaml:"value,omitempty"`
	Env    string `yaml:"env,omitempty"`
	File   string `yaml:"file,omitempty"`
	AWSSSM string `yaml:"aws_ssm,omitempty"`
}

// UnmarshalYAML handles both plain string values (v0 compat) and struct values.
func (s *SecretRef) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		s.Value = value.Value
		return nil
	}
	type raw SecretRef
	return value.Decode((*raw)(s))
}

// Resolve returns the secret value, any warnings, and an error.
func (s SecretRef) Resolve() (string, []string, error) {
	sources := 0
	for _, source := range []string{s.Value, s.Env, s.File, s.AWSSSM} {
		if source != "" {
			sources++
		}
	}
	if sources != 1 {
		return "", nil, fmt.Errorf("secret: exactly one of value, env, file, or aws_ssm must be set")
	}

	if s.Value != "" {
		return s.Value, []string{"inline value used for secret; consider using env, file, or aws_ssm reference"}, nil
	}

	if s.Env != "" {
		val, ok := os.LookupEnv(s.Env)
		if !ok {
			return "", nil, fmt.Errorf("environment variable %q is not set", s.Env)
		}
		return val, nil, nil
	}

	if s.File != "" {
		data, err := os.ReadFile(s.File)
		if err != nil {
			return "", nil, fmt.Errorf("read secret file: %w", err)
		}
		return strings.TrimRight(string(data), "\r\n"), nil, nil
	}

	args := []string{"ssm", "get-parameter",
		"--name", s.AWSSSM,
		"--with-decryption",
		"--query", "Parameter.Value",
		"--output", "text",
	}
	arnParts := strings.Split(s.AWSSSM, ":")
	if len(arnParts) >= 6 && arnParts[0] == "arn" && arnParts[2] == "ssm" && arnParts[3] != "" {
		args = append(args, "--region", arnParts[3])
	}
	cmd := exec.Command("aws", args...)
	output, err := cmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("resolve aws_ssm secret %q: %w", s.AWSSSM, err)
	}
	return strings.TrimRight(string(output), "\r\n"), nil, nil
}

// IsEmpty returns true when both Value and Env are empty.
func (s SecretRef) IsEmpty() bool {
	return s.Value == "" && s.Env == "" && s.File == "" && s.AWSSSM == ""
}
