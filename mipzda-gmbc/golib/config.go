package mipzda

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Config holds all persistent application settings.
// It is serialised to a YAML file in the app's private data directory.
const DefaultFontSize = 16.0

type Config struct {
	SAMAddr       string            `yaml:"sam_addr"`
	FontSize      float64           `yaml:"font_size,omitempty"`
	ClientTLSCert string            `yaml:"client_tls_cert"`
	ClientTLSKey  string            `yaml:"client_tls_key"`
	ClientI2PKeys string            `yaml:"client_i2p_keys"`
	TOFUPins      map[string]string `yaml:"tofu_pins,omitempty"`
}

func configPath(dataDir string) string {
	return filepath.Join(dataDir, "config.yaml")
}

func loadConfig(dataDir string) *Config {
	cfg := &Config{SAMAddr: "127.0.0.1:7656"}
	data, err := os.ReadFile(configPath(dataDir))
	if err != nil {
		return cfg
	}
	_ = yaml.Unmarshal(data, cfg)
	if cfg.SAMAddr == "" {
		cfg.SAMAddr = "127.0.0.1:7656"
	}
	return cfg
}

func saveConfig(cfg *Config, dataDir string) error {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(configPath(dataDir), data, 0600)
}
