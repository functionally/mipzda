package main

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Config struct {
	SAMAddr       string            `yaml:"sam_addr"`
	ClientTLSCert string            `yaml:"client_tls_cert"`
	ClientTLSKey  string            `yaml:"client_tls_key"`
	ClientI2PKeys string            `yaml:"client_i2p_keys"`
	TOFUPins      map[string]string `yaml:"tofu_pins,omitempty"`
}

func configFilePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mipzda-gio", "config.yaml"), nil
}

func loadConfig() Config {
	cfg := Config{SAMAddr: "127.0.0.1:7656"}
	path, err := configFilePath()
	if err != nil {
		return cfg
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	_ = yaml.Unmarshal(data, &cfg)
	if cfg.SAMAddr == "" {
		cfg.SAMAddr = "127.0.0.1:7656"
	}
	return cfg
}

func saveConfig(cfg Config) error {
	path, err := configFilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := yaml.Marshal(&cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
