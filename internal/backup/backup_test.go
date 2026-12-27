package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"job-tracker/internal/db"
	"job-tracker/internal/store"
)

func TestBackupVerifyRestoreAndUnmountedOffDisk(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "tracker.db")
	localDir := filepath.Join(root, "backups")
	offDiskDir := filepath.Join(root, "external_backups")

	conn, err := db.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	st := store.New(conn)
	appID, err := st.CreateApplication(ctx, &store.Application{
		Company: "Restore Test Co",
		Role:    "Systems Intern",
		Status:  "applied",
	})
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	if _, err := st.CreateDocument(ctx, &store.Document{
		ApplicationID: appID,
		Kind:          "resume",
		Model:         "manual",
		Submitted:     true,
		PDFPath:       "app_1/draft_1.pdf",
	}); err != nil {
		t.Fatalf("create doc: %v", err)
	}

	// 1. Mounted off-disk target copies cleanly.
	res, err := Run(ctx, conn, localDir, offDiskDir)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.OffDiskWarning != "" || res.OffDiskPath == "" {
		t.Fatalf("expected clean off-disk backup, got %+v", res)
	}
	counts, err := Verify(ctx, res.OffDiskPath)
	if err != nil {
		t.Fatalf("Verify off-disk backup failed: %v", err)
	}
	if counts["applications"] != 1 || counts["documents"] != 1 || counts["status_history"] != 1 {
		t.Fatalf("unexpected row counts: %+v", counts)
	}

	// 2. Unmounted/missing parent off-disk target warns cleanly instead of failing.
	unmounted := filepath.Join(root, "no_such_mount", "job-tracker")
	res2, err := Run(ctx, conn, localDir, unmounted)
	if err != nil {
		t.Fatalf("Run with unmounted target should not error: %v", err)
	}
	if !strings.Contains(res2.OffDiskWarning, "not mounted") {
		t.Fatalf("expected unmounted warning, got %q", res2.OffDiskWarning)
	}
	if _, err := os.Stat(unmounted); !os.IsNotExist(err) {
		t.Fatalf("unmounted path should not have been created")
	}

	// 3. Restore to a fresh DB and verify rows end-to-end.
	restoredPath := filepath.Join(root, "restored.db")
	if err := Restore(ctx, res.OffDiskPath, restoredPath, false); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := Restore(ctx, res.OffDiskPath, restoredPath, false); err == nil {
		t.Fatalf("expected Restore without -force to refuse overwriting existing DB")
	}

	rConn, err := db.Open(ctx, restoredPath)
	if err != nil {
		t.Fatalf("open restored db: %v", err)
	}
	defer rConn.Close()

	rStore := store.New(rConn)
	gotApp, err := rStore.GetApplication(ctx, appID)
	if err != nil {
		t.Fatalf("get restored application: %v", err)
	}
	if gotApp.Company != "Restore Test Co" || gotApp.Status != "applied" {
		t.Fatalf("unexpected restored app: %+v", gotApp)
	}
	docs, err := rStore.ListDocuments(ctx, appID)
	if err != nil || len(docs) != 1 || !docs[0].Submitted {
		t.Fatalf("unexpected restored docs: %+v (err=%v)", docs, err)
	}
}
