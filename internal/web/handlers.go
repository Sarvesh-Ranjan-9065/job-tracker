package web

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"job-tracker/internal/personal"
	"job-tracker/internal/profile"
	"job-tracker/internal/store"
	"job-tracker/internal/tailor"
)

type pageMeta struct {
	Title     string
	CSRFToken string
	Notice    string
	Error     string
}

type applicationsView struct {
	pageMeta
	Applications []store.Application
	Filter       store.ApplicationFilter
	Statuses     []string
	Types        []string
	WorkModes    []string
}

type applicationNewView struct {
	pageMeta
	App       store.Application
	Statuses  []string
	Types     []string
	WorkModes []string
}

type applicationDetailView struct {
	pageMeta
	App            store.Application
	Documents      []store.Document
	History        []store.StatusChange
	Statuses       []string
	Types          []string
	WorkModes      []string
	SubmittedDocID int64
}

type draftReviewView struct {
	pageMeta
	App                   store.Application
	Doc                   store.Document
	Draft                 DraftPayload
	Master                *profile.Profile
	OtherSubmittedDocID   int64
	HasPDF                bool
	HasTeX                bool
	StatusCanEdit         bool
	SubmittedConfirmError string
}

type stoppedView struct {
	pageMeta
	Report StopReport
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	s.stopMu.Lock()
	if s.stopping {
		s.stopMu.Unlock()
		s.render(w, "stopped.html", stoppedView{
			pageMeta: pageMeta{Title: "Stopping", Notice: "Shutdown is already in progress."},
		})
		return
	}
	s.stopping = true
	fn := s.onStop
	s.stopMu.Unlock()

	var report StopReport
	if fn != nil {
		report = fn(r.Context())
	} else {
		report.OffDiskWarning = "No shutdown backup handler configured."
	}

	s.render(w, "stopped.html", stoppedView{
		pageMeta: pageMeta{Title: "Stopped"},
		Report:   report,
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleListApplications(w http.ResponseWriter, r *http.Request) {
	csrf := s.ensureCSRFCookie(w, r)
	filter := store.ApplicationFilter{
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		Type:     strings.TrimSpace(r.URL.Query().Get("type")),
		WorkMode: strings.TrimSpace(r.URL.Query().Get("work_mode")),
	}

	apps, err := s.store.ListApplications(r.Context(), filter)
	if err != nil {
		http.Error(w, "failed to load applications: "+err.Error(), http.StatusInternalServerError)
		return
	}

	s.render(w, "applications.html", applicationsView{
		pageMeta: pageMeta{
			Title:     "Applications",
			CSRFToken: csrf,
			Notice:    r.URL.Query().Get("notice"),
			Error:     r.URL.Query().Get("error"),
		},
		Applications: apps,
		Filter:       filter,
		Statuses:     store.ValidStatuses,
		Types:        store.ValidTypes,
		WorkModes:    store.ValidWorkModes,
	})
}

func (s *Server) handleNewApplicationForm(w http.ResponseWriter, r *http.Request) {
	csrf := s.ensureCSRFCookie(w, r)
	s.render(w, "application_new.html", applicationNewView{
		pageMeta: pageMeta{
			Title:     "New Application",
			CSRFToken: csrf,
		},
		App:       store.Application{Status: "saved"},
		Statuses:  store.ValidStatuses,
		Types:     store.ValidTypes,
		WorkModes: store.ValidWorkModes,
	})
}

func (s *Server) handleCreateApplication(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	app := &store.Application{
		Company:     r.PostFormValue("company"),
		Role:        r.PostFormValue("role"),
		JobLink:     r.PostFormValue("job_link"),
		CompanySite: r.PostFormValue("company_site"),
		Source:      r.PostFormValue("source"),
		Type:        r.PostFormValue("type"),
		WorkMode:    r.PostFormValue("work_mode"),
		Package:     r.PostFormValue("package"),
		Status:      r.PostFormValue("status"),
		SavedDate:   r.PostFormValue("saved_date"),
		AppliedDate: r.PostFormValue("applied_date"),
		ExpiryDate:  r.PostFormValue("expiry_date"),
		EmailUsed:   r.PostFormValue("email_used"),
		JDText:      r.PostFormValue("jd_text"),
		Notes:       r.PostFormValue("notes"),
	}

	id, err := s.store.CreateApplication(r.Context(), app)
	if err != nil {
		csrf := s.ensureCSRFCookie(w, r)
		w.WriteHeader(http.StatusBadRequest)
		s.render(w, "application_new.html", applicationNewView{
			pageMeta: pageMeta{
				Title:     "New Application",
				CSRFToken: csrf,
				Error:     err.Error(),
			},
			App:       *app,
			Statuses:  store.ValidStatuses,
			Types:     store.ValidTypes,
			WorkModes: store.ValidWorkModes,
		})
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/applications/%d?notice=Application+saved", id), http.StatusSeeOther)
}

func (s *Server) handleApplicationDetail(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid application id", http.StatusBadRequest)
		return
	}
	app, err := s.store.GetApplication(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load application: "+err.Error(), http.StatusInternalServerError)
		return
	}

	docs, err := s.store.ListDocuments(r.Context(), id)
	if err != nil {
		http.Error(w, "failed to load documents: "+err.Error(), http.StatusInternalServerError)
		return
	}
	history, err := s.store.ListStatusHistory(r.Context(), id)
	if err != nil {
		http.Error(w, "failed to load status history: "+err.Error(), http.StatusInternalServerError)
		return
	}

	var submittedID int64
	for _, d := range docs {
		if d.Kind == "resume" && d.Submitted {
			submittedID = d.ID
			break
		}
	}

	csrf := s.ensureCSRFCookie(w, r)
	s.render(w, "application_detail.html", applicationDetailView{
		pageMeta: pageMeta{
			Title:     app.Company + " - " + app.Role,
			CSRFToken: csrf,
			Notice:    r.URL.Query().Get("notice"),
			Error:     r.URL.Query().Get("error"),
		},
		App:            *app,
		Documents:      docs,
		History:        history,
		Statuses:       store.ValidStatuses,
		Types:          store.ValidTypes,
		WorkModes:      store.ValidWorkModes,
		SubmittedDocID: submittedID,
	})
}

func (s *Server) handleUpdateApplication(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid application id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	app := &store.Application{
		ID:          id,
		Company:     r.PostFormValue("company"),
		Role:        r.PostFormValue("role"),
		JobLink:     r.PostFormValue("job_link"),
		CompanySite: r.PostFormValue("company_site"),
		Source:      r.PostFormValue("source"),
		Type:        r.PostFormValue("type"),
		WorkMode:    r.PostFormValue("work_mode"),
		Package:     r.PostFormValue("package"),
		Status:      r.PostFormValue("status"),
		SavedDate:   r.PostFormValue("saved_date"),
		AppliedDate: r.PostFormValue("applied_date"),
		ExpiryDate:  r.PostFormValue("expiry_date"),
		EmailUsed:   r.PostFormValue("email_used"),
		JDText:      r.PostFormValue("jd_text"),
		Notes:       r.PostFormValue("notes"),
	}

	if err := s.store.UpdateApplication(r.Context(), app); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", id, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/applications/%d?notice=Application+updated", id), http.StatusSeeOther)
}

func (s *Server) handleChangeStatus(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid application id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	newStatus := strings.TrimSpace(r.PostFormValue("status"))
	if err := s.store.ChangeStatus(r.Context(), id, newStatus, "manual"); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", id, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/applications/%d?notice=Status+updated+to+%s", id, urlQueryEscape(newStatus)), http.StatusSeeOther)
}

func (s *Server) handleCreateManualDraft(w http.ResponseWriter, r *http.Request) {
	appID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid application id", http.StatusBadRequest)
		return
	}
	if _, err := s.store.GetApplication(r.Context(), appID); errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		http.Error(w, "failed to load application: "+err.Error(), http.StatusInternalServerError)
		return
	}

	master, err := profile.Load(s.cfg.ProfilePath)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("failed to load profile: "+err.Error())), http.StatusSeeOther)
		return
	}
	pStore, err := personal.Load(s.cfg.PersonalPath)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("failed to load personal.env: "+err.Error())), http.StatusSeeOther)
		return
	}

	draft := buildManualDraft(master)
	validateDraftPayload(master, &draft)

	doc := &store.Document{
		ApplicationID: appID,
		Kind:          "resume",
		Model:         "manual",
		DraftJSON:     "{}",
	}
	docID, err := s.store.CreateDocument(r.Context(), doc)
	if err != nil {
		http.Error(w, "failed to create draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	relTex, relPDF, hash, err := s.compileDraftArtifact(r.Context(), appID, docID, master, pStore, &draft)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	draftJSON, err := marshalDraft(draft)
	if err != nil {
		http.Error(w, "failed to serialize draft: "+err.Error(), http.StatusInternalServerError)
		return
	}
	doc.TexPath = relTex
	doc.PDFPath = relPDF
	doc.ContentHash = hash
	doc.DraftJSON = draftJSON
	if err := s.store.UpdateDocumentDraft(r.Context(), doc); err != nil {
		http.Error(w, "failed to save draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/drafts/%d?notice=Manual+draft+created", docID), http.StatusSeeOther)
}

func (s *Server) handleCreateTailoredDraft(w http.ResponseWriter, r *http.Request) {
	appID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid application id", http.StatusBadRequest)
		return
	}
	app, err := s.store.GetApplication(r.Context(), appID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load application: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if strings.TrimSpace(app.JDText) == "" {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("paste a job description before running AI tailoring")), http.StatusSeeOther)
		return
	}

	master, err := profile.Load(s.cfg.ProfilePath)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("failed to load profile: "+err.Error())), http.StatusSeeOther)
		return
	}
	pStore, err := personal.Load(s.cfg.PersonalPath)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("failed to load personal.env: "+err.Error())), http.StatusSeeOther)
		return
	}

	provider, err := tailor.NewProviderFromEnv()
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("model provider not configured: "+err.Error())), http.StatusSeeOther)
		return
	}

	engine := tailor.NewEngine(provider, tailor.ValidateOptions{}, pStore.RedactionTerms()...)
	res, err := engine.Run(r.Context(), master, app.JDText)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("tailoring failed: "+err.Error())), http.StatusSeeOther)
		return
	}

	draft := buildDraftFromTailor(master, res)
	doc := &store.Document{
		ApplicationID: appID,
		Kind:          "resume",
		Model:         res.Model,
		DraftJSON:     "{}",
	}
	docID, err := s.store.CreateDocument(r.Context(), doc)
	if err != nil {
		http.Error(w, "failed to create draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	relTex, relPDF, hash, err := s.compileDraftArtifact(r.Context(), appID, docID, master, pStore, &draft)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	draftJSON, err := marshalDraft(draft)
	if err != nil {
		http.Error(w, "failed to serialize draft: "+err.Error(), http.StatusInternalServerError)
		return
	}
	doc.TexPath = relTex
	doc.PDFPath = relPDF
	doc.ContentHash = hash
	doc.DraftJSON = draftJSON
	if err := s.store.UpdateDocumentDraft(r.Context(), doc); err != nil {
		http.Error(w, "failed to save draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/drafts/%d?notice=AI+draft+generated+for+review", docID), http.StatusSeeOther)
}

func (s *Server) handleDraftReview(w http.ResponseWriter, r *http.Request) {
	docID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid draft id", http.StatusBadRequest)
		return
	}
	doc, err := s.store.GetDocument(r.Context(), docID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load draft: "+err.Error(), http.StatusInternalServerError)
		return
	}
	app, err := s.store.GetApplication(r.Context(), doc.ApplicationID)
	if err != nil {
		http.Error(w, "failed to load application: "+err.Error(), http.StatusInternalServerError)
		return
	}
	master, err := profile.Load(s.cfg.ProfilePath)
	if err != nil {
		http.Error(w, "failed to load master profile: "+err.Error(), http.StatusInternalServerError)
		return
	}
	draft, err := unmarshalDraft(doc.DraftJSON)
	if err != nil {
		http.Error(w, "failed to decode draft snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}

	docs, err := s.store.ListDocuments(r.Context(), doc.ApplicationID)
	if err != nil {
		http.Error(w, "failed to list documents: "+err.Error(), http.StatusInternalServerError)
		return
	}
	var otherSubmittedID int64
	for _, d := range docs {
		if d.Kind == "resume" && d.Submitted && d.ID != doc.ID {
			otherSubmittedID = d.ID
			break
		}
	}

	hasPDF := s.draftFileExists(doc.PDFPath)
	hasTeX := s.draftFileExists(doc.TexPath)

	csrf := s.ensureCSRFCookie(w, r)
	s.render(w, "draft_review.html", draftReviewView{
		pageMeta: pageMeta{
			Title:     fmt.Sprintf("Draft #%d - %s", doc.ID, app.Company),
			CSRFToken: csrf,
			Notice:    r.URL.Query().Get("notice"),
			Error:     r.URL.Query().Get("error"),
		},
		App:                 *app,
		Doc:                 *doc,
		Draft:               draft,
		Master:              master,
		OtherSubmittedDocID: otherSubmittedID,
		HasPDF:              hasPDF,
		HasTeX:              hasTeX,
		StatusCanEdit:       !doc.Submitted,
	})
}

func (s *Server) handleSaveDraft(w http.ResponseWriter, r *http.Request) {
	docID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid draft id", http.StatusBadRequest)
		return
	}
	doc, err := s.store.GetDocument(r.Context(), docID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load draft: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if doc.Submitted {
		http.Error(w, "draft is submitted and locked; select another draft as submitted before editing", http.StatusConflict)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}

	master, err := profile.Load(s.cfg.ProfilePath)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	pStore, err := personal.Load(s.cfg.PersonalPath)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	existing, err := unmarshalDraft(doc.DraftJSON)
	if err != nil {
		http.Error(w, "failed to decode existing draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Build updated draft strictly from master profile IDs while preserving model metadata.
	updated := buildManualDraft(master)
	updated.Model = existing.Model
	if updated.Model == "" {
		updated.Model = "manual"
	}
	updated.Notes = existing.Notes
	updated.PromptRedactions = existing.PromptRedactions
	if master.Summary.Enabled {
		updated.Summary = strings.TrimSpace(r.PostFormValue("summary"))
	}

	updated.SelectedEducationIDs = r.PostForm["edu_ids"]
	updated.SelectedSkillIDs = r.PostForm["skill_ids"]
	updated.SelectedAchievementIDs = r.PostForm["ach_ids"]

	// Preserve existing bold spans only when bullet text was not modified manually.
	oldSpans := make(map[string][]profile.TextSpan)
	for _, entry := range existing.Experience {
		for _, b := range entry.Bullets {
			oldSpans[b.ID] = b.Spans
		}
	}
	for _, entry := range existing.Projects {
		for _, b := range entry.Bullets {
			oldSpans[b.ID] = b.Spans
		}
	}

	selectedBullets := toSet(r.PostForm["bullet_ids"])
	selectedItems := toSet(r.PostForm["item_ids"])

	updateEntries := func(entries []DraftEntry) {
		for i := range entries {
			entries[i].Selected = selectedItems[entries[i].ID]
			for j := range entries[i].Bullets {
				bid := entries[i].Bullets[j].ID
				entries[i].Bullets[j].Selected = selectedBullets[bid]
				text := strings.TrimSpace(r.PostFormValue("bullet_text_" + bid))
				if text != "" {
					entries[i].Bullets[j].Text = text
				}
				if sp, ok := oldSpans[bid]; ok && spansPlainText(sp) == entries[i].Bullets[j].Text {
					entries[i].Bullets[j].Spans = sp
				}
			}
		}
	}
	updateEntries(updated.Experience)
	updateEntries(updated.Projects)

	validateDraftPayload(master, &updated)

	relTex, relPDF, hash, err := s.compileDraftArtifact(r.Context(), doc.ApplicationID, doc.ID, master, pStore, &updated)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	draftJSON, err := marshalDraft(updated)
	if err != nil {
		http.Error(w, "failed to serialize draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	doc.TexPath = relTex
	doc.PDFPath = relPDF
	doc.ContentHash = hash
	doc.DraftJSON = draftJSON
	if err := s.store.UpdateDocumentDraft(r.Context(), doc); err != nil {
		if errors.Is(err, store.ErrDocumentLocked) {
			http.Error(w, "draft is submitted and locked", http.StatusConflict)
			return
		}
		http.Error(w, "failed to update draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	msg := "Draft saved and recompiled"
	if updated.CompileError != "" {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape("saved .tex but PDF compile failed: "+updated.CompileError)), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/drafts/%d?notice=%s", docID, urlQueryEscape(msg)), http.StatusSeeOther)
}

func (s *Server) handleSubmitDraft(w http.ResponseWriter, r *http.Request) {
	docID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid draft id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}

	doc, err := s.store.GetDocument(r.Context(), docID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load draft: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if !s.draftFileExists(doc.PDFPath) {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape("cannot mark submitted without a compiled PDF")), http.StatusSeeOther)
		return
	}

	docs, err := s.store.ListDocuments(r.Context(), doc.ApplicationID)
	if err != nil {
		http.Error(w, "failed to list documents: "+err.Error(), http.StatusInternalServerError)
		return
	}
	var existingSubmitted int64
	for _, d := range docs {
		if d.Kind == "resume" && d.Submitted && d.ID != doc.ID {
			existingSubmitted = d.ID
			break
		}
	}
	if existingSubmitted != 0 && r.PostFormValue("confirmed") != "yes" {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape(fmt.Sprintf("explicit confirmation required to replace submitted draft #%d", existingSubmitted))), http.StatusSeeOther)
		return
	}

	swap, err := s.store.SetSubmittedResume(r.Context(), docID)
	if err != nil {
		http.Error(w, "failed to lock submitted resume: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if swap.PreviousDoc != nil {
		s.setDraftFileMode([]string{swap.PreviousDoc.PDFPath, swap.PreviousDoc.TexPath}, 0o644)
	}
	s.setDraftFileMode([]string{swap.NewDoc.PDFPath, swap.NewDoc.TexPath}, 0o444)

	http.Redirect(w, r, fmt.Sprintf("/drafts/%d?notice=%s", docID, urlQueryEscape("Draft marked as submitted and locked on disk")), http.StatusSeeOther)
}

func (s *Server) handleDraftPDF(w http.ResponseWriter, r *http.Request) {
	s.serveDraftFile(w, r, true)
}

func (s *Server) handleDraftTeX(w http.ResponseWriter, r *http.Request) {
	s.serveDraftFile(w, r, false)
}

func (s *Server) serveDraftFile(w http.ResponseWriter, r *http.Request, pdf bool) {
	docID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid draft id", http.StatusBadRequest)
		return
	}
	doc, err := s.store.GetDocument(r.Context(), docID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	rel := doc.TexPath
	contentType := "text/plain; charset=utf-8"
	if pdf {
		rel = doc.PDFPath
		contentType = "application/pdf"
	}

	absPath, err := s.safeDraftAbsPath(rel)
	if err != nil {
		http.Error(w, "invalid draft file path", http.StatusForbidden)
		return
	}
	if _, err := os.Stat(absPath); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	http.ServeFile(w, r, absPath)
}

func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	filter := store.ApplicationFilter{
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		Type:     strings.TrimSpace(r.URL.Query().Get("type")),
		WorkMode: strings.TrimSpace(r.URL.Query().Get("work_mode")),
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="applications.csv"`)
	if err := s.store.ExportCSV(r.Context(), filter, w); err != nil {
		http.Error(w, "failed to export CSV: "+err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) draftFileExists(rel string) bool {
	abs, err := s.safeDraftAbsPath(rel)
	if err != nil {
		return false
	}
	info, err := os.Stat(abs)
	return err == nil && !info.IsDir()
}

func parseID(raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid id")
	}
	return id, nil
}

func toSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

func urlQueryEscape(s string) string {
	r := strings.NewReplacer(
		"%", "%25",
		"&", "%26",
		"+", "%2B",
		"#", "%23",
		"?", "%3F",
		"=", "%3D",
		"\n", " ",
		" ", "+",
	)
	return r.Replace(strings.TrimSpace(s))
}
