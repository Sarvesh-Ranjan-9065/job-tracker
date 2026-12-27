// Package config loads local runtime configuration for the job-tracker CLI and web server.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// DefaultHost is the loopback address the local server binds to.
	DefaultHost = "127.0.0.1"
	// DefaultPort is the dedicated high TCP port for the local web server, chosen to avoid
	// collisions with common development ports such as 3000, 5173, 8000, and 8080.
	DefaultPort = 47311
)

// Config holds filesystem paths and network settings for a local job-tracker instance.
type Config struct {
	// Host is the loopback bind address (always 127.0.0.1 unless overridden carefully).
	Host string
	// Port is the TCP port for the local HTTP server.
	Port int
	// DBPath is the SQLite database path.
	DBPath string
	// ProfilePath is the master YAML profile path.
	ProfilePath string
	// PersonalPath is the local personal.env path holding contact details and links.
	PersonalPath string
	// TemplatePath is the base LaTeX template path.
	TemplatePath string
	// DraftsDir is the root directory where generated .tex, .pdf, and snapshot files are stored.
	DraftsDir string
	// BackupDir is the local directory used for SQLite backups.
	BackupDir string
	// OffDiskBackupDir is an optional separate disk or synced folder for off-disk backups.
	OffDiskBackupDir string
	// TokenPath is the local file storing the API token for future extension routes.
	TokenPath string
}

// Default returns a Config populated with repository-relative defaults.
func Default() Config {
	return Config{
		Host:         DefaultHost,
		Port:         DefaultPort,
		DBPath:       "data/tracker.db",
		ProfilePath:  pickExisting("data/profile/profile.yaml", "data/profile/profile.example.yaml"),
		PersonalPath: pickExisting("data/personal.env", "data/personal.env.example"),
		TemplatePath: "data/templates/base.tex",
		DraftsDir:    "data/drafts",
		BackupDir:    "data/backups",
		TokenPath:    "data/.api_token",
	}
}

// LoadFromEnv returns a Config initialized from Default and overridden by JT_* environment variables.
func LoadFromEnv() (Config, error) {
	cfg := Default()
	if v := strings.TrimSpace(os.Getenv("JT_PORT")); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			return Config{}, fmt.Errorf("config: invalid JT_PORT %q", v)
		}
		cfg.Port = port
	}
	if v := strings.TrimSpace(os.Getenv("JT_DB_PATH")); v != "" {
		cfg.DBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("JT_PROFILE_PATH")); v != "" {
		cfg.ProfilePath = v
	}
	if v := strings.TrimSpace(os.Getenv("JT_PERSONAL_PATH")); v != "" {
		cfg.PersonalPath = v
	}
	if v := strings.TrimSpace(os.Getenv("JT_TEMPLATE_PATH")); v != "" {
		cfg.TemplatePath = v
	}
	if v := strings.TrimSpace(os.Getenv("JT_DRAFTS_DIR")); v != "" {
		cfg.DraftsDir = v
	}
	if v := strings.TrimSpace(os.Getenv("JT_BACKUP_DIR")); v != "" {
		cfg.BackupDir = v
	}
	if v := strings.TrimSpace(os.Getenv("JT_OFFDISK_BACKUP_DIR")); v != "" {
		cfg.OffDiskBackupDir = v
	}
	if v := strings.TrimSpace(os.Getenv("JT_TOKEN_PATH")); v != "" {
		cfg.TokenPath = v
	}
	return cfg, nil
}

// Addr returns the host:port listen address strictly bound to loopback.
func (c Config) Addr() string {
	host := strings.TrimSpace(c.Host)
	if host == "" {
		host = DefaultHost
	}
	return fmt.Sprintf("%s:%d", host, c.Port)
}

// LoadOrCreateAPIToken reads an existing local API token from c.TokenPath or generates
// a new random 32-byte hex token written with mode 0600.
func (c Config) LoadOrCreateAPIToken() (string, error) {
	if raw, err := os.ReadFile(c.TokenPath); err == nil {
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			return tok, nil
		}
	}
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("config: generate api token: %w", err)
	}
	tok := hex.EncodeToString(buf[:])
	if err := os.MkdirAll(filepath.Dir(c.TokenPath), 0o755); err != nil {
		return "", fmt.Errorf("config: create token dir: %w", err)
	}
	if err := os.WriteFile(c.TokenPath, []byte(tok+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("config: write token file %s: %w", c.TokenPath, err)
	}
	return tok, nil
}

func pickExisting(preferred, fallback string) string {
	if _, err := os.Stat(preferred); err == nil {
		return preferred
	}
	return fallback
}
