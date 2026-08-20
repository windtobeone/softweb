package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type ServerConfig struct {
	Port              int      `yaml:"port"`
	Host              string   `yaml:"host"`
	TrustProxyHeaders bool     `yaml:"trust_proxy_headers"`
	AllowedCIDRs      []string `yaml:"allowed_cidrs"`
}

type AuthConfig struct {
	AdminUser     string `yaml:"admin_user"`
	AdminPass     string `yaml:"admin_pass"`
	AdminToken    string `yaml:"admin_token"`
	SessionSecret string `yaml:"session_secret"`
}

type StorageConfig struct {
	RootDir         string `yaml:"root_dir"`
	IncomingDir     string `yaml:"incoming_dir"`
	DBPath          string `yaml:"db_path"`
	MaxUploadSizeMB int64  `yaml:"max_upload_size_mb"`
	IconsDir        string `yaml:"icons_dir"`
}

type Config struct {
	ConfigPath string        `yaml:"-"`
	Server     ServerConfig  `yaml:"server"`
	Auth       AuthConfig    `yaml:"auth"`
	Storage    StorageConfig `yaml:"storage"`
}

func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Port:              8080,
			Host:              "0.0.0.0",
			TrustProxyHeaders: false,
			AllowedCIDRs: []string{
				"127.0.0.0/8",
				"::1/128",
				"10.0.0.0/8",
				"172.16.0.0/12",
				"192.168.0.0/16",
			},
		},
		Auth: AuthConfig{
			AdminUser:     "admin",
			AdminPass:     "admin123",
			AdminToken:    "",
			SessionSecret: "softweb-internal-secret-change-in-prod-2026",
		},
		Storage: StorageConfig{
			RootDir:         "./storage/local-software-files",
			IncomingDir:     "./storage/incoming",
			DBPath:          "./storage/db/soft.db",
			MaxUploadSizeMB: 4096, // 4GB
			IconsDir:        "./storage/icons",
		},
	}
}

func (c *Config) Save() error {
	path := c.ConfigPath
	if path == "" {
		path = "config.yaml"
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	cfg.ConfigPath = path

	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("failed to parse config file: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to read config file: %w", err)
		}
	}

	// Environment variable overrides
	if portStr := os.Getenv("SOFTWEB_SERVER_PORT"); portStr != "" {
		if p, err := strconv.Atoi(portStr); err == nil {
			cfg.Server.Port = p
		}
	}
	if host := os.Getenv("SOFTWEB_SERVER_HOST"); host != "" {
		cfg.Server.Host = host
	}
	if trustProxy := os.Getenv("SOFTWEB_TRUST_PROXY"); trustProxy != "" {
		cfg.Server.TrustProxyHeaders = strings.ToLower(trustProxy) == "true" || trustProxy == "1"
	}
	if user := os.Getenv("SOFTWEB_ADMIN_USER"); user != "" {
		cfg.Auth.AdminUser = user
	}
	if pass := os.Getenv("SOFTWEB_ADMIN_PASS"); pass != "" {
		cfg.Auth.AdminPass = pass
	}
	if token := os.Getenv("SOFTWEB_ADMIN_TOKEN"); token != "" {
		cfg.Auth.AdminToken = token
	}
	if secret := os.Getenv("SOFTWEB_SESSION_SECRET"); secret != "" {
		cfg.Auth.SessionSecret = secret
	}
	if root := os.Getenv("SOFTWEB_STORAGE_ROOT"); root != "" {
		cfg.Storage.RootDir = root
	}
	if incoming := os.Getenv("SOFTWEB_INCOMING_DIR"); incoming != "" {
		cfg.Storage.IncomingDir = incoming
	}
	if db := os.Getenv("SOFTWEB_DB_PATH"); db != "" {
		cfg.Storage.DBPath = db
	}

	// Ensure directories exist
	if err := os.MkdirAll(cfg.Storage.RootDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create storage root directory %s: %w", cfg.Storage.RootDir, err)
	}
	if err := os.MkdirAll(cfg.Storage.IncomingDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create incoming directory %s: %w", cfg.Storage.IncomingDir, err)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Storage.DBPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory %s: %w", filepath.Dir(cfg.Storage.DBPath), err)
	}
	if err := os.MkdirAll(cfg.Storage.IconsDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create icons directory %s: %w", cfg.Storage.IconsDir, err)
	}

	return cfg, nil
}
