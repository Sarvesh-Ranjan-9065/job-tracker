package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"job-tracker/internal/db"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return New(conn)
}

func TestApplicationLifecycleHistoryAndFilters(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	id, err := st.CreateApplication(ctx, &Application{
		Track:    "on_campus",
		Company:  "Acme Corp",
		Role:     "Backend Intern",
		Type:     "intern",
		WorkMode: "remote",
		Source:   "portal",
		Notes:    "Great Go team",
	})
	if err != nil {
		t.Fatalf("CreateApplication: %v", err)
	}

	// Skip stages: saved -> interview -> rejected.
	if err := st.ChangeStatus(ctx, id, "interview", "manual"); err != nil {
		t.Fatalf("ChangeStatus interview: %v", err)
	}
	if err := st.ChangeStatus(ctx, id, "rejected", "manual"); err != nil {
		t.Fatalf("ChangeStatus rejected: %v", err)
	}

	hist, err := st.ListStatusHistory(ctx, id)
	if err != nil {
		t.Fatalf("ListStatusHistory: %v", err)
	}
	if len(hist) != 3 {
		t.Fatalf("expected 3 history rows, got %d", len(hist))
	}
	if hist[0].OldStatus != "interview" || hist[0].NewStatus != "rejected" {
		t.Fatalf("unexpected latest history entry: %+v", hist[0])
	}

	apps, err := st.ListApplications(ctx, ApplicationFilter{Track: "on_campus", Query: "Acme", Status: "rejected", Type: "intern"})
	if err != nil {
		t.Fatalf("ListApplications: %v", err)
	}
	if len(apps) != 1 || apps[0].ID != id || apps[0].Track != "on_campus" {
		t.Fatalf("unexpected filtered apps: %+v", apps)
	}

	offApps, err := st.ListApplications(ctx, ApplicationFilter{Track: "off_campus"})
	if err != nil {
		t.Fatalf("ListApplications off_campus: %v", err)
	}
	if len(offApps) != 0 {
		t.Fatalf("expected 0 off_campus apps, got %d", len(offApps))
	}

	// Verify date range filter excludes dates outside the window.
	outRange, err := st.ListApplications(ctx, ApplicationFilter{FromDate: "2099-01-01"})
	if err != nil || len(outRange) != 0 {
		t.Fatalf("expected 0 apps after 2099-01-01, got %d (err=%v)", len(outRange), err)
	}
	inRange, err := st.ListApplications(ctx, ApplicationFilter{FromDate: "2020-01-01", ToDate: "2099-12-31"})
	if err != nil || len(inRange) != 1 {
		t.Fatalf("expected 1 app inside wide date range, got %d (err=%v)", len(inRange), err)
	}

	var csvBuf bytes.Buffer
	if err := st.ExportCSV(ctx, ApplicationFilter{}, &csvBuf); err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if !strings.Contains(csvBuf.String(), "on_campus,Acme Corp,Backend Intern,rejected") {
		t.Fatalf("unexpected CSV output:\n%s", csvBuf.String())
	}
}

func TestSubmittedResumeLockAndSwap(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	appID, err := st.CreateApplication(ctx, &Application{
		Company: "Beta Labs",
		Role:    "Software Engineer",
	})
	if err != nil {
		t.Fatalf("CreateApplication: %v", err)
	}

	d1ID, err := st.CreateDocument(ctx, &Document{
		ApplicationID: appID,
		Kind:          "resume",
		TexPath:       "app_1/draft_1.tex",
		PDFPath:       "app_1/draft_1.pdf",
		Model:         "manual",
	})
	if err != nil {
		t.Fatalf("CreateDocument 1: %v", err)
	}
	d2ID, err := st.CreateDocument(ctx, &Document{
		ApplicationID: appID,
		Kind:          "resume",
		TexPath:       "app_1/draft_2.tex",
		PDFPath:       "app_1/draft_2.pdf",
		Model:         "gemini-2.5-flash",
	})
	if err != nil {
		t.Fatalf("CreateDocument 2: %v", err)
	}

	swap1, err := st.SetSubmittedResume(ctx, d1ID)
	if err != nil {
		t.Fatalf("SetSubmittedResume d1: %v", err)
	}
	if swap1.PreviousDoc != nil || swap1.NewDoc.ID != d1ID {
		t.Fatalf("unexpected first swap: %+v", swap1)
	}

	err = st.UpdateDocumentDraft(ctx, &Document{ID: d1ID, DraftJSON: `{"x":1}`})
	if !errors.Is(err, ErrDocumentLocked) {
		t.Fatalf("expected ErrDocumentLocked updating submitted doc, got %v", err)
	}

	swap2, err := st.SetSubmittedResume(ctx, d2ID)
	if err != nil {
		t.Fatalf("SetSubmittedResume d2: %v", err)
	}
	if swap2.PreviousDoc == nil || swap2.PreviousDoc.ID != d1ID || swap2.NewDoc.ID != d2ID {
		t.Fatalf("unexpected second swap: %+v", swap2)
	}

	// Previously locked doc is now editable again.
	if err := st.UpdateDocumentDraft(ctx, &Document{ID: d1ID, DraftJSON: `{"ok":true}`}); err != nil {
		t.Fatalf("expected unlocked d1 to be editable, got %v", err)
	}

	// Delete a single document.
	deletedDoc, err := st.DeleteDocument(ctx, d1ID)
	if err != nil || deletedDoc.ID != d1ID {
		t.Fatalf("DeleteDocument d1 failed: %+v (err=%v)", deletedDoc, err)
	}
	if _, err := st.GetDocument(ctx, d1ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after deleting d1, got %v", err)
	}

	// Delete application and confirm cascading document removal.
	remDocs, err := st.DeleteApplication(ctx, appID)
	if err != nil || len(remDocs) != 1 || remDocs[0].ID != d2ID {
		t.Fatalf("DeleteApplication failed: %+v (err=%v)", remDocs, err)
	}
	if _, err := st.GetApplication(ctx, appID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after deleting app, got %v", err)
	}
}
