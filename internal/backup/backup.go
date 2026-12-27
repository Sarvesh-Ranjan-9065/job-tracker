// Package backup performs consistent SQLite WAL backups via VACUUM INTO,
// optional off-disk replication with non-fatal unmounted-target warnings,
// integrity verification, and atomic database restores.
package backup

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"job-tracker/internal/db"
)

// Result summarizes the outcome of a backup run.
type Result struct {
	// LocalPath is the verified SQLite snapshot written to the local backup directory.
	LocalPath string
	// OffDiskPath is the replicated snapshot path when off-disk copy succeeded.
	OffDiskPath string
	// OffDiskWarning holds a non-fatal warning when off-disk replication was skipped or failed.
	OffDiskWarning string
	// CreatedAt is the UTC timestamp of the backup.
	CreatedAt time.Time
}

// Run writes a consistent snapshot of conn using VACUUM INTO inside localDir,
// verifies its SQLite integrity, and optionally copies it to offDiskDir.
// If offDiskDir is unmounted or unavailable, OffDiskWarning is populated and nil error is returned
// so callers (such as graceful server shutdown) exit cleanly instead of hanging.
func Run(ctx context.Context, conn *sql.DB, localDir, offDiskDir string) (Result, error) {
	if conn == nil {
		return Result{}, fmt.Errorf("backup: nil database connection")
	}
	if localDir == "" {
		return Result{}, fmt.Errorf("backup: empty local backup directory")
	}

	now := time.Now().UTC()
	filename := fmt.Sprintf("tracker_%s.db", now.Format("20060102_150405.000"))
	localPath := filepath.Join(localDir, filename)

	if err := db.Backup(ctx, conn, localPath); err != nil {
		return Result{}, err
	}
	if _, err := Verify(ctx, localPath); err != nil {
		return Result{LocalPath: localPath, CreatedAt: now}, fmt.Errorf("backup: verify local snapshot: %w", err)
	}

	res := Result{
		LocalPath: localPath,
		CreatedAt: now,
	}

	if offDiskDir == "" {
		return res, nil
	}

	destPath, warn := copyToOffDisk(localPath, offDiskDir, filename)
	if warn != "" {
		res.OffDiskWarning = warn
	} else {
		res.OffDiskPath = destPath
	}
	return res, nil
}

// Verify opens backupPath in read-only mode, runs PRAGMA integrity_check,
// and returns row counts for core tracker tables.
func Verify(ctx context.Context, backupPath string) (map[string]int, error) {
	info, err := os.Stat(backupPath)
	if err != nil {
		return nil, fmt.Errorf("backup: stat %s: %w", backupPath, err)
	}
	if info.IsDir() || info.Size() == 0 {
		return nil, fmt.Errorf("backup: %s is not a valid non-empty database file", backupPath)
	}

	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(5000)", backupPath)
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("backup: open %s: %w", backupPath, err)
	}
	defer conn.Close()

	var integrity string
	if err := conn.QueryRowContext(ctx, `PRAGMA integrity_check;`).Scan(&integrity); err != nil {
		return nil, fmt.Errorf("backup: integrity_check failed: %w", err)
	}
	if integrity != "ok" {
		return nil, fmt.Errorf("backup: integrity_check returned %q", integrity)
	}

	counts := make(map[string]int)
	for _, table := range []string{"applications", "documents", "status_history"} {
		var n int
		if err := conn.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", table)).Scan(&n); err != nil {
			// Skip tables that may not exist in older snapshots.
			continue
		}
		counts[table] = n
	}
	return counts, nil
}

// Restore verifies backupPath and atomically installs it at destDBPath.
// Stale WAL and SHM sidecar files next to destDBPath are removed after replacement.
// If force is false and destDBPath already exists, an error is returned.
func Restore(ctx context.Context, backupPath, destDBPath string, force bool) error {
	if _, err := Verify(ctx, backupPath); err != nil {
		return fmt.Errorf("backup: refusing to restore invalid snapshot: %w", err)
	}
	if destDBPath == "" {
		return fmt.Errorf("backup: empty destination path")
	}
	if !force {
		if _, err := os.Stat(destDBPath); err == nil {
			return fmt.Errorf("backup: destination %s already exists (pass -force to overwrite)", destDBPath)
		}
	}

	if err := os.MkdirAll(filepath.Dir(destDBPath), 0o755); err != nil {
		return fmt.Errorf("backup: create destination dir: %w", err)
	}

	tmpPath := destDBPath + ".restore.tmp"
	if err := copyFile(backupPath, tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("backup: stage restore file: %w", err)
	}

	if err := os.Rename(tmpPath, destDBPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("backup: replace destination db: %w", err)
	}

	// Remove stale WAL/SHM sidecars so SQLite opens the restored snapshot cleanly.
	_ = os.Remove(destDBPath + "-wal")
	_ = os.Remove(destDBPath + "-shm")
	return nil
}

func copyToOffDisk(srcPath, offDiskDir, filename string) (string, string) {
	info, err := os.Stat(offDiskDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", fmt.Sprintf("off-disk backup target unavailable (%s): %v", offDiskDir, err)
		}
		// Only create offDiskDir when its parent mount point already exists.
		parent := filepath.Dir(offDiskDir)
		pInfo, pErr := os.Stat(parent)
		if pErr != nil || !pInfo.IsDir() {
			return "", fmt.Sprintf("off-disk backup target is not mounted or missing: %s", offDiskDir)
		}
		if mkErr := os.Mkdir(offDiskDir, 0o755); mkErr != nil {
			return "", fmt.Sprintf("failed to create off-disk backup directory %s: %v", offDiskDir, mkErr)
		}
	} else if !info.IsDir() {
		return "", fmt.Sprintf("off-disk backup target is not a directory: %s", offDiskDir)
	}

	destPath := filepath.Join(offDiskDir, filename)
	tmpPath := destPath + ".tmp"
	if err := copyFile(srcPath, tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Sprintf("off-disk backup copy failed (%s): %v", offDiskDir, err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Sprintf("off-disk backup finalize failed (%s): %v", offDiskDir, err)
	}
	return destPath, ""
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
