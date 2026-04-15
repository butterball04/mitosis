package secret

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// SecretRef holds a reference to a secret value, either inline or via
// an environment variable.
type SecretRef struct {
	Value string `yaml:"value,omitempty"`
	Env   string `yaml:"env,omitempty"`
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
	if s.Value != "" && s.Env != "" {
		return "", nil, fmt.Errorf("secret: exactly one of value or env must be set, not both")
	}
	if s.Value == "" && s.Env == "" {
		return "", nil, fmt.Errorf("secret: exactly one of value or env must be set")
	}

	if s.Value != "" {
		return s.Value, []string{"inline value used for secret; consider using env var reference"}, nil
	}

	val, ok := os.LookupEnv(s.Env)
	if !ok {
		return "", nil, fmt.Errorf("environment variable %q is not set", s.Env)
	}
	return val, nil, nil
}

// IsEmpty returns true when both Value and Env are empty.
func (s SecretRef) IsEmpty() bool {
	return s.Value == "" && s.Env == ""
}
