package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnvRespectsExistingVars(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := `
# Comment
JT_TEST_QUOTED="hello world"
export JT_TEST_EXPORTED='value'
JT_TEST_EXISTING=from_file
`
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write dotenv: %v", err)
	}

	t.Setenv("JT_TEST_EXISTING", "from_shell")
	_ = os.Unsetenv("JT_TEST_QUOTED")
	_ = os.Unsetenv("JT_TEST_EXPORTED")
	t.Cleanup(func() {
		_ = os.Unsetenv("JT_TEST_QUOTED")
		_ = os.Unsetenv("JT_TEST_EXPORTED")
	})

	if err := LoadDotEnv(envPath); err != nil {
		t.Fatalf("LoadDotEnv failed: %v", err)
	}

	if got := os.Getenv("JT_TEST_QUOTED"); got != "hello world" {
		t.Fatalf("expected JT_TEST_QUOTED='hello world', got %q", got)
	}
	if got := os.Getenv("JT_TEST_EXPORTED"); got != "value" {
		t.Fatalf("expected JT_TEST_EXPORTED='value', got %q", got)
	}
	if got := os.Getenv("JT_TEST_EXISTING"); got != "from_shell" {
		t.Fatalf("expected shell value preserved, got %q", got)
	}

	// Missing dotenv file must succeed without error.
	if err := LoadDotEnv(filepath.Join(dir, "missing.env")); err != nil {
		t.Fatalf("expected nil for missing dotenv, got %v", err)
	}
}

func TestLoadFromEnvReadsOffDiskBackupDir(t *testing.T) {
	t.Setenv("JT_PORT", "48001")
	t.Setenv("JT_OFFDISK_BACKUP_DIR", "/mnt/backup/job-tracker")

	cfg, err := LoadFromEnv()
	if err != nil {
		t.Fatalf("LoadFromEnv failed: %v", err)
	}
	if cfg.Port != 48001 {
		t.Fatalf("expected port 48001, got %d", cfg.Port)
	}
	if cfg.OffDiskBackupDir != "/mnt/backup/job-tracker" {
		t.Fatalf("unexpected OffDiskBackupDir: %q", cfg.OffDiskBackupDir)
	}
}
