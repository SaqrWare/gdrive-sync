package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

type Config struct {
	LocalPath        string            `toml:"local_path"`
	RemoteFolderID   string            `toml:"remote_folder_id"`
	RemoteFolderName string            `toml:"remote_folder_name"`
	ExcludePatterns  []string          `toml:"exclude"`
	GoogleDocsMode   string            `toml:"google_docs_mode"`
	ExportFormats    map[string]string `toml:"export"`
	DeleteMode       string            `toml:"delete_mode"`
}

func DefaultConfig() *Config {
	return &Config{
		GoogleDocsMode: "export_readonly",
		DeleteMode:     "trash",
		ExportFormats: map[string]string{
			"application/vnd.google-apps.document":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			"application/vnd.google-apps.spreadsheet":  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"application/vnd.google-apps.presentation": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		},
	}
}

func Load(path string) (*Config, error) {
	cfg := DefaultConfig()
	if _, err := toml.DecodeFile(path, cfg); err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	return cfg, nil
}

func (c *Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("creating config file: %w", err)
	}
	defer f.Close()

	enc := toml.NewEncoder(f)
	if err := enc.Encode(c); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	return nil
}
