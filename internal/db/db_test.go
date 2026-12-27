package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenMigrateAndSubmittedConstraint(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "tracker.db")

	conn, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer conn.Close()

	// Verify WAL mode is active on file-backed DB.
	var mode string
	if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&mode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("expected journal_mode=wal, got %q", mode)
	}

	// Verify foreign keys are enabled.
	var fk int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys;`).Scan(&fk); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d", fk)
	}

	// Re-opening must be idempotent.
	conn2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("re-Open failed: %v", err)
	}
	conn2.Close()

	// Insert application.
	res, err := conn.ExecContext(ctx, `
		INSERT INTO applications (company, role, type, work_mode, status)
		VALUES ('Acme Corp', 'Backend Intern', 'intern', 'remote', 'applied')
	`)
	if err != nil {
		t.Fatalf("insert application: %v", err)
	}
	appID, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}

	// First submitted resume succeeds.
	_, err = conn.ExecContext(ctx, `
		INSERT INTO documents (application_id, kind, pdf_path, tex_path, submitted)
		VALUES (?, 'resume', 'drafts/v1.pdf', 'drafts/v1.tex', 1)
	`, appID)
	if err != nil {
		t.Fatalf("insert first submitted resume: %v", err)
	}

	// Unsubmitted resume draft succeeds.
	_, err = conn.ExecContext(ctx, `
		INSERT INTO documents (application_id, kind, pdf_path, tex_path, submitted)
		VALUES (?, 'resume', 'drafts/v2.pdf', 'drafts/v2.tex', 0)
	`, appID)
	if err != nil {
		t.Fatalf("insert second unsubmitted resume: %v", err)
	}

	// Second submitted resume for the same application must fail.
	_, err = conn.ExecContext(ctx, `
		INSERT INTO documents (application_id, kind, pdf_path, tex_path, submitted)
		VALUES (?, 'resume', 'drafts/v3.pdf', 'drafts/v3.tex', 1)
	`, appID)
	if err == nil {
		t.Fatalf("expected unique index violation for second submitted resume, got nil")
	}

	// Submitted cover letter for the same application is allowed.
	_, err = conn.ExecContext(ctx, `
		INSERT INTO documents (application_id, kind, pdf_path, tex_path, submitted)
		VALUES (?, 'cover_letter', 'drafts/cl.pdf', 'drafts/cl.tex', 1)
	`, appID)
	if err != nil {
		t.Fatalf("insert submitted cover_letter: %v", err)
	}

	// Invalid status must fail CHECK constraint.
	_, err = conn.ExecContext(ctx, `
		INSERT INTO applications (company, role, status)
		VALUES ('Bad Co', 'Dev', 'ghosted')
	`)
	if err == nil {
		t.Fatalf("expected check constraint violation for invalid status, got nil")
	}

	// VACUUM INTO backup succeeds and preserves rows.
	backupPath := filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(ctx, conn, backupPath); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}

	bconn, err := Open(ctx, backupPath)
	if err != nil {
		t.Fatalf("Open backup failed: %v", err)
	}
	defer bconn.Close()

	var count int
	if err := bconn.QueryRowContext(ctx, `SELECT COUNT(*) FROM documents WHERE application_id = ?`, appID).Scan(&count); err != nil {
		t.Fatalf("count backup documents: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 documents in backup, got %d", count)
	}
}
