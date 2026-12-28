// Package store provides SQLite persistence for applications, documents, and status history.
package store

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("store: record not found")

// ErrDocumentLocked is returned when attempting to modify a document marked submitted.
var ErrDocumentLocked = errors.New("store: document is submitted and locked")

// ValidStatuses defines all supported application lifecycle statuses in canonical display order.
var ValidStatuses = []string{
	"saved",
	"applied",
	"shortlisted",
	"assessment",
	"interview",
	"offer",
	"rejected",
	"withdrawn",
}

// ValidTypes defines supported employment types (empty string means unknown).
var ValidTypes = []string{
	"intern",
	"full-time",
	"contract",
	"freelance",
}

// ValidWorkModes defines supported work location arrangements (empty string means unknown).
var ValidWorkModes = []string{
	"onsite",
	"remote",
	"hybrid",
}

// ValidTracks defines supported application channels separating campus drives from external applications.
var ValidTracks = []string{
	"on_campus",
	"off_campus",
}

// Application represents a single tracked job application row.
type Application struct {
	ID          int64
	Track       string
	Company     string
	Role        string
	JobLink     string
	CompanySite string
	Source      string
	Type        string
	WorkMode    string
	Package     string
	Status      string
	SavedDate   string
	AppliedDate string
	ExpiryDate  string
	EmailUsed   string
	JDText      string
	Notes       string
	CreatedAt   string
	UpdatedAt   string

	// SubmittedDocID is populated by ListApplications when a resume draft is locked as submitted.
	SubmittedDocID int64
	// DraftCount is populated by ListApplications with total stored documents for the application.
	DraftCount int
}

// ApplicationFilter specifies optional criteria for listing and exporting applications.
// FromDate and ToDate use YYYY-MM-DD format and compare against applied_date when present,
// falling back to saved_date for not-yet-applied roles.
type ApplicationFilter struct {
	Track    string
	Query    string
	Status   string
	Type     string
	WorkMode string
	FromDate string
	ToDate   string
}

// Document represents a generated resume or cover letter draft stored on disk and tracked in SQLite.
type Document struct {
	ID            int64
	ApplicationID int64
	Kind          string
	PDFPath       string
	TexPath       string
	ContentHash   string
	Model         string
	DraftJSON     string
	Submitted     bool
	CreatedAt     string
}

// StatusChange represents one audit entry in status_history.
type StatusChange struct {
	ID            int64
	ApplicationID int64
	OldStatus     string
	NewStatus     string
	ChangedAt     string
	Origin        string
}

// SubmitSwapResult reports the document paths affected by SetSubmittedResume so callers can update file permissions.
type SubmitSwapResult struct {
	PreviousDoc *Document
	NewDoc      *Document
}

// Store wraps a SQLite *sql.DB connection with typed persistence methods.
type Store struct {
	db *sql.DB
}

// New returns a Store backed by conn.
func New(conn *sql.DB) *Store {
	return &Store{db: conn}
}

// CreateApplication inserts a new application and records its initial status_history entry.
// Empty fields are stored blank rather than inferred.
func (s *Store) CreateApplication(ctx context.Context, app *Application) (int64, error) {
	if app == nil {
		return 0, fmt.Errorf("store: nil application")
	}
	app.Company = strings.TrimSpace(app.Company)
	app.Role = strings.TrimSpace(app.Role)
	if app.Company == "" || app.Role == "" {
		return 0, fmt.Errorf("store: company and role are required")
	}
	if app.Status == "" {
		app.Status = "saved"
	}
	if app.Track == "" {
		app.Track = "off_campus"
	}
	if !isValidChoice(app.Track, ValidTracks) {
		return 0, fmt.Errorf("store: invalid track %q", app.Track)
	}
	if !isValidChoice(app.Status, ValidStatuses) {
		return 0, fmt.Errorf("store: invalid status %q", app.Status)
	}
	if app.Type != "" && !isValidChoice(app.Type, ValidTypes) {
		return 0, fmt.Errorf("store: invalid type %q", app.Type)
	}
	if app.WorkMode != "" && !isValidChoice(app.WorkMode, ValidWorkModes) {
		return 0, fmt.Errorf("store: invalid work mode %q", app.WorkMode)
	}
	today := time.Now().Format("2006-01-02")
	if app.SavedDate == "" {
		app.SavedDate = today
	}
	if app.Status == "applied" && app.AppliedDate == "" {
		app.AppliedDate = today
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("store: begin tx: %w", err)
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO applications (
			track, company, role, job_link, company_site, source, type, work_mode, package,
			status, saved_date, applied_date, expiry_date, email_used, jd_text, notes
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		app.Track, app.Company, app.Role, strings.TrimSpace(app.JobLink), strings.TrimSpace(app.CompanySite),
		strings.TrimSpace(app.Source), app.Type, app.WorkMode, strings.TrimSpace(app.Package),
		app.Status, app.SavedDate, app.AppliedDate, strings.TrimSpace(app.ExpiryDate),
		strings.TrimSpace(app.EmailUsed), app.JDText, app.Notes,
	)
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("store: insert application: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("store: read application id: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO status_history (application_id, old_status, new_status, origin)
		VALUES (?, '', ?, 'manual')`, id, app.Status); err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("store: insert initial status history: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: commit application: %w", err)
	}
	app.ID = id
	return id, nil
}

// GetApplication retrieves a single application by ID.
func (s *Store) GetApplication(ctx context.Context, id int64) (*Application, error) {
	var a Application
	err := s.db.QueryRowContext(ctx, `
		SELECT id, track, company, role, job_link, company_site, source, type, work_mode, package,
		       status, saved_date, applied_date, expiry_date, email_used, jd_text, notes,
		       created_at, updated_at
		FROM applications
		WHERE id = ?`, id,
	).Scan(
		&a.ID, &a.Track, &a.Company, &a.Role, &a.JobLink, &a.CompanySite, &a.Source, &a.Type, &a.WorkMode, &a.Package,
		&a.Status, &a.SavedDate, &a.AppliedDate, &a.ExpiryDate, &a.EmailUsed, &a.JDText, &a.Notes,
		&a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get application %d: %w", id, err)
	}
	return &a, nil
}

// UpdateApplication updates editable fields on an existing application.
// If Status differs from the stored value, a status_history record is appended atomically.
func (s *Store) UpdateApplication(ctx context.Context, app *Application) error {
	if app == nil {
		return fmt.Errorf("store: nil application")
	}
	app.Company = strings.TrimSpace(app.Company)
	app.Role = strings.TrimSpace(app.Role)
	if app.Company == "" || app.Role == "" {
		return fmt.Errorf("store: company and role are required")
	}
	if app.Track == "" {
		app.Track = "off_campus"
	}
	if !isValidChoice(app.Track, ValidTracks) {
		return fmt.Errorf("store: invalid track %q", app.Track)
	}
	if !isValidChoice(app.Status, ValidStatuses) {
		return fmt.Errorf("store: invalid status %q", app.Status)
	}
	if app.Type != "" && !isValidChoice(app.Type, ValidTypes) {
		return fmt.Errorf("store: invalid type %q", app.Type)
	}
	if app.WorkMode != "" && !isValidChoice(app.WorkMode, ValidWorkModes) {
		return fmt.Errorf("store: invalid work mode %q", app.WorkMode)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin update tx: %w", err)
	}

	var oldStatus, oldApplied string
	err = tx.QueryRowContext(ctx, `SELECT status, applied_date FROM applications WHERE id = ?`, app.ID).Scan(&oldStatus, &oldApplied)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return ErrNotFound
	}
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store: load existing status: %w", err)
	}

	appliedDate := strings.TrimSpace(app.AppliedDate)
	if appliedDate == "" && oldStatus != "applied" && app.Status == "applied" {
		if oldApplied != "" {
			appliedDate = oldApplied
		} else {
			appliedDate = time.Now().Format("2006-01-02")
		}
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE applications SET
			track = ?, company = ?, role = ?, job_link = ?, company_site = ?, source = ?,
			type = ?, work_mode = ?, package = ?, status = ?, saved_date = ?,
			applied_date = ?, expiry_date = ?, email_used = ?, jd_text = ?, notes = ?,
			updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		app.Track, app.Company, app.Role, strings.TrimSpace(app.JobLink), strings.TrimSpace(app.CompanySite),
		strings.TrimSpace(app.Source), app.Type, app.WorkMode, strings.TrimSpace(app.Package),
		app.Status, strings.TrimSpace(app.SavedDate), appliedDate, strings.TrimSpace(app.ExpiryDate),
		strings.TrimSpace(app.EmailUsed), app.JDText, app.Notes, app.ID,
	)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store: update application %d: %w", app.ID, err)
	}

	if oldStatus != app.Status {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO status_history (application_id, old_status, new_status, origin)
			VALUES (?, ?, ?, 'manual')`, app.ID, oldStatus, app.Status); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: insert status history: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit update: %w", err)
	}
	return nil
}

// ChangeStatus updates an application's status directly and logs the transition in status_history.
// Flexible transitions (skipping stages or rejecting from any stage) are allowed.
func (s *Store) ChangeStatus(ctx context.Context, appID int64, newStatus, origin string) error {
	if !isValidChoice(newStatus, ValidStatuses) {
		return fmt.Errorf("store: invalid status %q", newStatus)
	}
	if origin == "" {
		origin = "manual"
	}
	if origin != "manual" && origin != "email" {
		return fmt.Errorf("store: invalid status origin %q", origin)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin status tx: %w", err)
	}

	var oldStatus, appliedDate string
	err = tx.QueryRowContext(ctx, `SELECT status, applied_date FROM applications WHERE id = ?`, appID).Scan(&oldStatus, &appliedDate)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return ErrNotFound
	}
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store: read application status: %w", err)
	}
	if oldStatus == newStatus {
		return tx.Commit()
	}

	if newStatus == "applied" && appliedDate == "" {
		appliedDate = time.Now().Format("2006-01-02")
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE applications
		SET status = ?, applied_date = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`, newStatus, appliedDate, appID); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store: update status: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO status_history (application_id, old_status, new_status, origin)
		VALUES (?, ?, ?, ?)`, appID, oldStatus, newStatus, origin); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store: insert status history: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit status change: %w", err)
	}
	return nil
}

// ListApplications returns applications matching filter, along with draft counts and any submitted resume ID.
func (s *Store) ListApplications(ctx context.Context, filter ApplicationFilter) ([]Application, error) {
	var clauses []string
	var args []any

	if tr := strings.TrimSpace(filter.Track); tr != "" {
		clauses = append(clauses, `a.track = ?`)
		args = append(args, tr)
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + q + "%"
		clauses = append(clauses, `(a.company LIKE ? OR a.role LIKE ? OR a.notes LIKE ? OR a.source LIKE ?)`)
		args = append(args, like, like, like, like)
	}
	if st := strings.TrimSpace(filter.Status); st != "" {
		clauses = append(clauses, `a.status = ?`)
		args = append(args, st)
	}
	if typ := strings.TrimSpace(filter.Type); typ != "" {
		clauses = append(clauses, `a.type = ?`)
		args = append(args, typ)
	}
	if wm := strings.TrimSpace(filter.WorkMode); wm != "" {
		clauses = append(clauses, `a.work_mode = ?`)
		args = append(args, wm)
	}
	if from := strings.TrimSpace(filter.FromDate); len(from) == 10 {
		clauses = append(clauses, `COALESCE(NULLIF(a.applied_date, ''), a.saved_date) >= ?`)
		args = append(args, from)
	}
	if to := strings.TrimSpace(filter.ToDate); len(to) == 10 {
		clauses = append(clauses, `COALESCE(NULLIF(a.applied_date, ''), a.saved_date) <= ?`)
		args = append(args, to)
	}

	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT a.id, a.track, a.company, a.role, a.job_link, a.company_site, a.source, a.type, a.work_mode,
		       a.package, a.status, a.saved_date, a.applied_date, a.expiry_date, a.email_used,
		       a.jd_text, a.notes, a.created_at, a.updated_at,
		       COALESCE((SELECT d.id FROM documents d WHERE d.application_id = a.id AND d.kind = 'resume' AND d.submitted = 1 LIMIT 1), 0),
		       (SELECT COUNT(*) FROM documents d WHERE d.application_id = a.id)
		FROM applications a
		%s
		ORDER BY a.updated_at DESC, a.id DESC`, where)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list applications: %w", err)
	}
	defer rows.Close()

	var out []Application
	for rows.Next() {
		var a Application
		if err := rows.Scan(
			&a.ID, &a.Track, &a.Company, &a.Role, &a.JobLink, &a.CompanySite, &a.Source, &a.Type, &a.WorkMode,
			&a.Package, &a.Status, &a.SavedDate, &a.AppliedDate, &a.ExpiryDate, &a.EmailUsed,
			&a.JDText, &a.Notes, &a.CreatedAt, &a.UpdatedAt, &a.SubmittedDocID, &a.DraftCount,
		); err != nil {
			return nil, fmt.Errorf("store: scan application: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate applications: %w", err)
	}
	return out, nil
}

// ListStatusHistory returns status transitions for appID ordered newest first.
func (s *Store) ListStatusHistory(ctx context.Context, appID int64) ([]StatusChange, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, application_id, old_status, new_status, changed_at, origin
		FROM status_history
		WHERE application_id = ?
		ORDER BY id DESC`, appID)
	if err != nil {
		return nil, fmt.Errorf("store: list status history: %w", err)
	}
	defer rows.Close()

	var out []StatusChange
	for rows.Next() {
		var sc StatusChange
		if err := rows.Scan(&sc.ID, &sc.ApplicationID, &sc.OldStatus, &sc.NewStatus, &sc.ChangedAt, &sc.Origin); err != nil {
			return nil, fmt.Errorf("store: scan status history: %w", err)
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// CreateDocument inserts a new draft row and returns its assigned ID.
func (s *Store) CreateDocument(ctx context.Context, doc *Document) (int64, error) {
	if doc == nil {
		return 0, fmt.Errorf("store: nil document")
	}
	if doc.Kind == "" {
		doc.Kind = "resume"
	}
	if doc.Kind != "resume" && doc.Kind != "cover_letter" {
		return 0, fmt.Errorf("store: invalid document kind %q", doc.Kind)
	}
	if doc.DraftJSON == "" {
		doc.DraftJSON = "{}"
	}
	submitted := 0
	if doc.Submitted {
		submitted = 1
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO documents (application_id, kind, pdf_path, tex_path, content_hash, model, draft_json, submitted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		doc.ApplicationID, doc.Kind, doc.PDFPath, doc.TexPath, doc.ContentHash, doc.Model, doc.DraftJSON, submitted,
	)
	if err != nil {
		return 0, fmt.Errorf("store: insert document: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: read document id: %w", err)
	}
	doc.ID = id
	return id, nil
}

// GetDocument fetches a single document by ID.
func (s *Store) GetDocument(ctx context.Context, id int64) (*Document, error) {
	var d Document
	var submitted int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, application_id, kind, pdf_path, tex_path, content_hash, model, draft_json, submitted, created_at
		FROM documents
		WHERE id = ?`, id,
	).Scan(&d.ID, &d.ApplicationID, &d.Kind, &d.PDFPath, &d.TexPath, &d.ContentHash, &d.Model, &d.DraftJSON, &submitted, &d.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get document %d: %w", id, err)
	}
	d.Submitted = submitted == 1
	return &d, nil
}

// ListDocuments returns all documents belonging to appID ordered newest first.
func (s *Store) ListDocuments(ctx context.Context, appID int64) ([]Document, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, application_id, kind, pdf_path, tex_path, content_hash, model, draft_json, submitted, created_at
		FROM documents
		WHERE application_id = ?
		ORDER BY id DESC`, appID)
	if err != nil {
		return nil, fmt.Errorf("store: list documents: %w", err)
	}
	defer rows.Close()

	var out []Document
	for rows.Next() {
		var d Document
		var submitted int
		if err := rows.Scan(&d.ID, &d.ApplicationID, &d.Kind, &d.PDFPath, &d.TexPath, &d.ContentHash, &d.Model, &d.DraftJSON, &submitted, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: scan document: %w", err)
		}
		d.Submitted = submitted == 1
		out = append(out, d)
	}
	return out, rows.Err()
}

// UpdateDocumentDraft persists updated draft metadata and compiled output paths for an unlocked document.
// Returns ErrDocumentLocked if the document is already marked submitted.
func (s *Store) UpdateDocumentDraft(ctx context.Context, doc *Document) error {
	if doc == nil {
		return fmt.Errorf("store: nil document")
	}
	var submitted int
	err := s.db.QueryRowContext(ctx, `SELECT submitted FROM documents WHERE id = ?`, doc.ID).Scan(&submitted)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: check document lock: %w", err)
	}
	if submitted == 1 {
		return ErrDocumentLocked
	}
	if doc.DraftJSON == "" {
		doc.DraftJSON = "{}"
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE documents
		SET pdf_path = ?, tex_path = ?, content_hash = ?, model = ?, draft_json = ?
		WHERE id = ? AND submitted = 0`,
		doc.PDFPath, doc.TexPath, doc.ContentHash, doc.Model, doc.DraftJSON, doc.ID,
	)
	if err != nil {
		return fmt.Errorf("store: update document %d: %w", doc.ID, err)
	}
	return nil
}

// SetSubmittedResume atomically marks docID as the single submitted resume for its application.
// If another resume was previously marked submitted, it is unmarked and returned as PreviousDoc.
func (s *Store) SetSubmittedResume(ctx context.Context, docID int64) (SubmitSwapResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SubmitSwapResult{}, fmt.Errorf("store: begin submit tx: %w", err)
	}

	target, err := getDocTx(ctx, tx, docID)
	if err != nil {
		_ = tx.Rollback()
		return SubmitSwapResult{}, err
	}
	if target.Kind != "resume" {
		_ = tx.Rollback()
		return SubmitSwapResult{}, fmt.Errorf("store: document %d is %s, expected resume", docID, target.Kind)
	}

	var prev *Document
	var prevID int64
	err = tx.QueryRowContext(ctx, `
		SELECT id FROM documents
		WHERE application_id = ? AND kind = 'resume' AND submitted = 1 LIMIT 1`,
		target.ApplicationID,
	).Scan(&prevID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return SubmitSwapResult{}, fmt.Errorf("store: lookup previous submitted resume: %w", err)
	}
	if prevID != 0 && prevID != target.ID {
		prev, err = getDocTx(ctx, tx, prevID)
		if err != nil {
			_ = tx.Rollback()
			return SubmitSwapResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE documents SET submitted = 0 WHERE id = ?`, prevID); err != nil {
			_ = tx.Rollback()
			return SubmitSwapResult{}, fmt.Errorf("store: unlock previous resume: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE documents SET submitted = 1 WHERE id = ?`, target.ID); err != nil {
		_ = tx.Rollback()
		return SubmitSwapResult{}, fmt.Errorf("store: lock submitted resume: %w", err)
	}
	target.Submitted = true

	if _, err := tx.ExecContext(ctx, `
		UPDATE applications SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`,
		target.ApplicationID,
	); err != nil {
		_ = tx.Rollback()
		return SubmitSwapResult{}, fmt.Errorf("store: touch application: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return SubmitSwapResult{}, fmt.Errorf("store: commit submitted resume: %w", err)
	}
	return SubmitSwapResult{
		PreviousDoc: prev,
		NewDoc:      target,
	}, nil
}

// DeleteDocument removes a single document record and returns the deleted row
// so callers can clean up its associated files on disk.
func (s *Store) DeleteDocument(ctx context.Context, docID int64) (*Document, error) {
	doc, err := s.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM documents WHERE id = ?`, docID)
	if err != nil {
		return nil, fmt.Errorf("store: delete document %d: %w", docID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("store: check deleted document %d: %w", docID, err)
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return doc, nil
}

// DeleteApplication removes an application (cascading documents, contacts, events,
// and status history) and returns its previously stored documents for disk cleanup.
func (s *Store) DeleteApplication(ctx context.Context, appID int64) ([]Document, error) {
	if _, err := s.GetApplication(ctx, appID); err != nil {
		return nil, err
	}
	docs, err := s.ListDocuments(ctx, appID)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM applications WHERE id = ?`, appID)
	if err != nil {
		return nil, fmt.Errorf("store: delete application %d: %w", appID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("store: check deleted application %d: %w", appID, err)
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return docs, nil
}

// ExportCSV writes applications matching filter as RFC 4180 CSV to w.
func (s *Store) ExportCSV(ctx context.Context, filter ApplicationFilter, w io.Writer) error {
	apps, err := s.ListApplications(ctx, filter)
	if err != nil {
		return err
	}

	cw := csv.NewWriter(w)
	header := []string{
		"id", "track", "company", "role", "status", "type", "work_mode", "package",
		"source", "saved_date", "applied_date", "expiry_date", "email_used",
		"job_link", "company_site", "submitted_doc_id", "draft_count", "notes",
	}
	if err := cw.Write(header); err != nil {
		return fmt.Errorf("store: write csv header: %w", err)
	}

	for _, a := range apps {
		submitted := ""
		if a.SubmittedDocID > 0 {
			submitted = fmt.Sprintf("%d", a.SubmittedDocID)
		}
		row := []string{
			fmt.Sprintf("%d", a.ID),
			a.Track,
			safeCSVCell(a.Company),
			safeCSVCell(a.Role),
			a.Status,
			a.Type,
			a.WorkMode,
			safeCSVCell(a.Package),
			safeCSVCell(a.Source),
			a.SavedDate,
			a.AppliedDate,
			a.ExpiryDate,
			safeCSVCell(a.EmailUsed),
			safeCSVCell(a.JobLink),
			safeCSVCell(a.CompanySite),
			submitted,
			fmt.Sprintf("%d", a.DraftCount),
			safeCSVCell(a.Notes),
		}
		if err := cw.Write(row); err != nil {
			return fmt.Errorf("store: write csv row: %w", err)
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("store: flush csv: %w", err)
	}
	return nil
}

func getDocTx(ctx context.Context, tx *sql.Tx, id int64) (*Document, error) {
	var d Document
	var submitted int
	err := tx.QueryRowContext(ctx, `
		SELECT id, application_id, kind, pdf_path, tex_path, content_hash, model, draft_json, submitted, created_at
		FROM documents WHERE id = ?`, id,
	).Scan(&d.ID, &d.ApplicationID, &d.Kind, &d.PDFPath, &d.TexPath, &d.ContentHash, &d.Model, &d.DraftJSON, &submitted, &d.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get document %d: %w", id, err)
	}
	d.Submitted = submitted == 1
	return &d, nil
}

func isValidChoice(val string, choices []string) bool {
	for _, c := range choices {
		if val == c {
			return true
		}
	}
	return false
}

// safeCSVCell prefixes spreadsheet formula triggers so exported CSV files open safely.
func safeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@':
		return "'" + s
	}
	return s
}
