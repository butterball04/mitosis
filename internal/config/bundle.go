package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/butterball04/mitosis/internal/secret"
	"gopkg.in/yaml.v3"
)

// ClientBundle is a portable, secret-reference-only client onboarding file.
// CA material is embedded so import does not depend on operator filesystem paths.
type ClientBundle struct {
	Version       int              `yaml:"version"`
	APIURL        string           `yaml:"api_url"`
	Token         secret.SecretRef `yaml:"token"`
	CACertificate string           `yaml:"ca_certificate,omitempty"`
	Connect       ConnectConfig    `yaml:"connect"`
}

func WriteClientBundle(path string, bundle *ClientBundle) error {
	if bundle.Version != 1 {
		return fmt.Errorf("unsupported client bundle version %d", bundle.Version)
	}
	if bundle.APIURL == "" || bundle.Token.IsEmpty() {
		return fmt.Errorf("client bundle requires api_url and a token reference")
	}
	return writeYAMLAtomic(path, bundle)
}

func LoadClientBundle(path string) (*ClientBundle, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var bundle ClientBundle
	if err := yaml.Unmarshal(data, &bundle); err != nil {
		return nil, err
	}
	if bundle.Version != 1 {
		return nil, fmt.Errorf("unsupported client bundle version %d", bundle.Version)
	}
	if bundle.APIURL == "" || bundle.Token.IsEmpty() {
		return nil, fmt.Errorf("client bundle requires api_url and a token reference")
	}
	return &bundle, nil
}

func InstallClientBundle(bundlePath, configPath string) (*ClientConfig, error) {
	bundle, err := LoadClientBundle(bundlePath)
	if err != nil {
		return nil, fmt.Errorf("load client bundle: %w", err)
	}
	clientCfg := &ClientConfig{
		API: ClientAPIConfig{
			URL:   bundle.APIURL,
			Token: bundle.Token,
		},
		Connect: bundle.Connect,
	}
	if bundle.CACertificate != "" {
		caPath := filepath.Join(filepath.Dir(configPath), "ca.pem")
		if err := os.MkdirAll(filepath.Dir(caPath), 0o700); err != nil {
			return nil, fmt.Errorf("create client config directory: %w", err)
		}
		if err := os.WriteFile(caPath, []byte(bundle.CACertificate), 0o600); err != nil {
			return nil, fmt.Errorf("write client CA: %w", err)
		}
		clientCfg.API.CACertFile = caPath
	}
	if err := writeYAMLAtomic(configPath, clientCfg); err != nil {
		return nil, err
	}
	return clientCfg, nil
}

func writeYAMLAtomic(path string, value any) error {
	data, err := yaml.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal YAML: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mitosis-config-*")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}
