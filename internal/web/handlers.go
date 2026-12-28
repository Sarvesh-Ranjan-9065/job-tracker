package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"job-tracker/internal/personal"
	"job-tracker/internal/profile"
	"job-tracker/internal/resume"
	"job-tracker/internal/store"
	"job-tracker/internal/tailor"
)

type pageMeta struct {
	Title     string
	CSRFToken string
	Notice    string
	Error     string
	Wide      bool
	ActiveNav string
	ExportURL string
}

type applicationsView struct {
	pageMeta
	Applications []store.Application
	Filter       store.ApplicationFilter
	Tracks       []string
	Statuses     []string
	Types        []string
	WorkModes    []string
}

type applicationNewView struct {
	pageMeta
	App       store.Application
	Tracks    []string
	Statuses  []string
	Types     []string
	WorkModes []string
}

type applicationDetailView struct {
	pageMeta
	App            store.Application
	Documents      []store.Document
	History        []store.StatusChange
	Tracks         []string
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
	HasPdftoppm           bool
	StatusCanEdit         bool
	InitialTab            string
	PageNumbers           []int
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
		Track:    strings.TrimSpace(r.URL.Query().Get("track")),
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		Type:     strings.TrimSpace(r.URL.Query().Get("type")),
		WorkMode: strings.TrimSpace(r.URL.Query().Get("work_mode")),
		FromDate: strings.TrimSpace(r.URL.Query().Get("from_date")),
		ToDate:   strings.TrimSpace(r.URL.Query().Get("to_date")),
	}

	apps, err := s.store.ListApplications(r.Context(), filter)
	if err != nil {
		http.Error(w, "failed to load applications: "+err.Error(), http.StatusInternalServerError)
		return
	}

	exportURL := "/export.csv"
	if q := r.URL.Query(); len(q) > 0 {
		exportURL = "/export.csv?track=" + urlQueryEscape(filter.Track) +
			"&q=" + urlQueryEscape(filter.Query) +
			"&status=" + urlQueryEscape(filter.Status) +
			"&type=" + urlQueryEscape(filter.Type) +
			"&work_mode=" + urlQueryEscape(filter.WorkMode) +
			"&from_date=" + urlQueryEscape(filter.FromDate) +
			"&to_date=" + urlQueryEscape(filter.ToDate)
	}

	s.render(w, "applications.html", applicationsView{
		pageMeta: pageMeta{
			Title:     "Applications",
			CSRFToken: csrf,
			Notice:    r.URL.Query().Get("notice"),
			Error:     r.URL.Query().Get("error"),
			ActiveNav: "applications",
			ExportURL: exportURL,
		},
		Applications: apps,
		Filter:       filter,
		Tracks:       store.ValidTracks,
		Statuses:     store.ValidStatuses,
		Types:        store.ValidTypes,
		WorkModes:    store.ValidWorkModes,
	})
}

func (s *Server) handleNewApplicationForm(w http.ResponseWriter, r *http.Request) {
	csrf := s.ensureCSRFCookie(w, r)
	defaultTrack := strings.TrimSpace(r.URL.Query().Get("track"))
	if defaultTrack != "on_campus" && defaultTrack != "off_campus" {
		defaultTrack = "off_campus"
	}
	s.render(w, "application_new.html", applicationNewView{
		pageMeta: pageMeta{
			Title:     "New Application",
			CSRFToken: csrf,
			ActiveNav: "new",
		},
		App:       store.Application{Status: "saved", Track: defaultTrack},
		Tracks:    store.ValidTracks,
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
		Track:       r.PostFormValue("track"),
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
			Tracks:    store.ValidTracks,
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
		Tracks:         store.ValidTracks,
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
		Track:       r.PostFormValue("track"),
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
	_, ppmErr := exec.LookPath("pdftoppm")
	hasPdftoppm := ppmErr == nil
	pageCount := draft.Pages
	if pageCount < 1 && hasPDF {
		pageCount = 1
	}
	var pageNumbers []int
	for i := 1; i <= pageCount; i++ {
		pageNumbers = append(pageNumbers, i)
	}
	if draft.RawTeX == "" && hasTeX {
		if absTex, aErr := s.safeDraftAbsPath(doc.TexPath); aErr == nil {
			if rawBytes, rErr := os.ReadFile(absTex); rErr == nil {
				draft.RawTeX = string(rawBytes)
			}
		}
	}

	initialTab := "structured"
	if r.URL.Query().Get("tab") == "raw" || draft.RawMode {
		initialTab = "raw"
	}

	csrf := s.ensureCSRFCookie(w, r)
	s.render(w, "draft_review.html", draftReviewView{
		pageMeta: pageMeta{
			Title:     fmt.Sprintf("Draft #%d - %s", doc.ID, app.Company),
			CSRFToken: csrf,
			Notice:    r.URL.Query().Get("notice"),
			Error:     r.URL.Query().Get("error"),
			Wide:      true,
		},
		App:                 *app,
		Doc:                 *doc,
		Draft:               draft,
		Master:              master,
		OtherSubmittedDocID: otherSubmittedID,
		HasPDF:              hasPDF,
		HasTeX:              hasTeX,
		HasPdftoppm:         hasPdftoppm,
		StatusCanEdit:       !doc.Submitted,
		InitialTab:          initialTab,
		PageNumbers:         pageNumbers,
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
			}
		}
	}
	updateEntries(updated.Experience)
	updateEntries(updated.Projects)

	validateDraftPayload(master, &updated)

	relTex, relPDF, hash, err := s.compileDraftArtifact(r.Context(), doc.ApplicationID, doc.ID, master, pStore, &updated)
	if err != nil {
		if wantsJSON(r) {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	draftJSON, err := marshalDraft(updated)
	if err != nil {
		if wantsJSON(r) {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		http.Error(w, "failed to serialize draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	doc.TexPath = relTex
	doc.PDFPath = relPDF
	doc.ContentHash = hash
	doc.DraftJSON = draftJSON
	if err := s.store.UpdateDocumentDraft(r.Context(), doc); err != nil {
		if errors.Is(err, store.ErrDocumentLocked) {
			if wantsJSON(r) {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "draft is submitted and locked"})
				return
			}
			http.Error(w, "draft is submitted and locked", http.StatusConflict)
			return
		}
		if wantsJSON(r) {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		http.Error(w, "failed to update draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if wantsJSON(r) {
		writeCompileJSON(w, doc, updated)
		return
	}

	msg := "Draft saved and recompiled"
	if updated.CompileError != "" {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape("saved .tex but PDF compile failed: "+updated.CompileError)), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/drafts/%d?notice=%s", docID, urlQueryEscape(msg)), http.StatusSeeOther)
}

func (s *Server) handleSaveRawDraft(w http.ResponseWriter, r *http.Request) {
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
		if wantsJSON(r) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "draft is submitted and locked"})
			return
		}
		http.Error(w, "draft is submitted and locked", http.StatusConflict)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	rawTeX := r.PostFormValue("raw_tex")
	if strings.TrimSpace(rawTeX) == "" {
		if wantsJSON(r) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "raw LaTeX source cannot be empty"})
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape("raw LaTeX source cannot be empty")), http.StatusSeeOther)
		return
	}

	existing, err := unmarshalDraft(doc.DraftJSON)
	if err != nil {
		http.Error(w, "failed to decode existing draft: "+err.Error(), http.StatusInternalServerError)
		return
	}

	relTex, relPDF, hash, err := s.compileRawDraftArtifact(r.Context(), doc.ApplicationID, doc.ID, rawTeX, &existing)
	if err != nil {
		if wantsJSON(r) {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	draftJSON, err := marshalDraft(existing)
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

	if wantsJSON(r) {
		writeCompileJSON(w, doc, existing)
		return
	}
	if existing.CompileError != "" {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?tab=raw&error=%s", docID, urlQueryEscape("saved raw .tex but PDF compile failed: "+existing.CompileError)), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/drafts/%d?tab=raw&notice=%s", docID, urlQueryEscape("Raw LaTeX compiled")), http.StatusSeeOther)
}

func (s *Server) handleRefineDraft(w http.ResponseWriter, r *http.Request) {
	docID, err := parseID(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid draft id"})
		return
	}
	doc, err := s.store.GetDocument(r.Context(), docID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "draft not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if doc.Submitted {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "draft is submitted and locked"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid form data"})
		return
	}

	instruction := strings.TrimSpace(r.PostFormValue("instruction"))
	if instruction == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "enter a short refinement instruction"})
		return
	}
	scope := strings.TrimSpace(r.PostFormValue("scope"))
	if scope == "" {
		scope = "all"
	}

	app, err := s.store.GetApplication(r.Context(), doc.ApplicationID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	master, err := profile.Load(s.cfg.ProfilePath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	pStore, err := personal.Load(s.cfg.PersonalPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	existing, err := unmarshalDraft(doc.DraftJSON)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	targets := collectRefineTargets(existing, scope, r)
	if len(targets) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "no matching bullets found for selected scope"})
		return
	}

	s.stopMu.Lock()
	factory := s.refinerFactory
	s.stopMu.Unlock()

	var refiner tailor.Refiner
	if factory != nil {
		refiner, err = factory()
	} else {
		var provider tailor.Provider
		provider, err = tailor.NewProviderFromEnv()
		if err == nil {
			var ok bool
			refiner, ok = provider.(tailor.Refiner)
			if !ok {
				err = fmt.Errorf("configured provider does not support one-shot refinement")
			}
		}
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "model provider not configured: " + err.Error()})
		return
	}

	req := tailor.PrepareRefineRequest(app.JDText, instruction, targets, pStore.RedactionTerms()...)
	resp, model, err := refiner.Refine(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "refine failed: " + err.Error()})
		return
	}

	validated := tailor.ValidateRefineResponse(master, targets, resp)
	type refineItem struct {
		ID       string           `json:"id"`
		Original string           `json:"original"`
		Current  string           `json:"current"`
		Text     string           `json:"text"`
		Warnings []tailor.Warning `json:"warnings,omitempty"`
	}
	items := make([]refineItem, 0, len(validated))
	for _, v := range validated {
		markup := profileSpansToMarkup(v.Spans)
		if markup == "" {
			markup = v.Text
		}
		items = append(items, refineItem{
			ID:       v.ID,
			Original: v.Original,
			Current:  v.Current,
			Text:     markup,
			Warnings: v.Warnings,
		})
	}

	// Intentionally stateless: nothing is persisted to SQLite.
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"model":    model,
		"rewrites": items,
		"notes":    resp.Notes,
	})
}

func collectRefineTargets(draft DraftPayload, scope string, r *http.Request) []tailor.RefineTarget {
	var targets []tailor.RefineTarget
	addEntry := func(entry DraftEntry) {
		for _, b := range entry.Bullets {
			include := false
			switch {
			case scope == "all":
				include = entry.Selected && b.Selected
			case scope == entry.ID:
				include = true
			case scope == b.ID:
				include = true
			}
			if !include {
				continue
			}
			current := strings.TrimSpace(r.PostFormValue("bullet_text_" + b.ID))
			if current == "" {
				current = b.Text
			}
			targets = append(targets, tailor.RefineTarget{
				ID:       b.ID,
				Original: b.Original,
				Current:  resume.StripInlineMarkup(current),
			})
		}
	}
	for _, e := range draft.Experience {
		addEntry(e)
	}
	for _, p := range draft.Projects {
		addEntry(p)
	}
	return targets
}

func (s *Server) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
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
	if doc.Submitted && r.PostFormValue("confirmed") != "yes" {
		http.Redirect(w, r, fmt.Sprintf("/drafts/%d?error=%s", docID, urlQueryEscape("explicit confirmation required to delete a submitted draft")), http.StatusSeeOther)
		return
	}

	deleted, err := s.store.DeleteDocument(r.Context(), docID)
	if err != nil {
		http.Error(w, "failed to delete draft: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s.removeDraftFiles(deleted)
	http.Redirect(w, r, fmt.Sprintf("/applications/%d?notice=Draft+%d+deleted", deleted.ApplicationID, deleted.ID), http.StatusSeeOther)
}

func (s *Server) handleDeleteApplication(w http.ResponseWriter, r *http.Request) {
	appID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid application id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}
	if r.PostFormValue("confirmed") != "yes" {
		http.Redirect(w, r, fmt.Sprintf("/applications/%d?error=%s", appID, urlQueryEscape("confirm deletion checkbox before deleting this application")), http.StatusSeeOther)
		return
	}

	if _, err := s.store.DeleteApplication(r.Context(), appID); errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		http.Error(w, "failed to delete application: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s.removeAppDraftDir(appID)
	http.Redirect(w, r, "/?notice=Application+deleted", http.StatusSeeOther)
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeCompileJSON(w http.ResponseWriter, doc *store.Document, draft DraftPayload) {
	bulletWarnings := make(map[string][]tailor.Warning)
	for _, entry := range draft.Experience {
		for _, b := range entry.Bullets {
			bulletWarnings[b.ID] = b.Warnings
		}
	}
	for _, entry := range draft.Projects {
		for _, b := range entry.Bullets {
			bulletWarnings[b.ID] = b.Warnings
		}
	}
	shortHash := doc.ContentHash
	if len(shortHash) > 10 {
		shortHash = shortHash[:10]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              draft.CompileError == "",
		"compile_error":   draft.CompileError,
		"page_warning":    draft.PageWarning,
		"dropped_ids":     draft.DroppedIDs,
		"pages":           draft.Pages,
		"max_pages":       draft.MaxPages,
		"short_hash":      shortHash,
		"has_pdf":         doc.PDFPath != "",
		"raw_mode":        draft.RawMode,
		"raw_tex":         draft.RawTeX,
		"bullet_warnings": bulletWarnings,
	})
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

// handleDraftPagePNG renders a single page of a draft PDF to PNG via pdftoppm
// so the web UI can display a clean custom viewer without browser PDF.js toolbars.
func (s *Server) handleDraftPagePNG(w http.ResponseWriter, r *http.Request) {
	docID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid draft id", http.StatusBadRequest)
		return
	}
	pageRaw := strings.TrimSuffix(r.PathValue("page"), ".png")
	pageNum, err := strconv.Atoi(pageRaw)
	if err != nil || pageNum < 1 || pageNum > 20 {
		http.Error(w, "invalid page number", http.StatusBadRequest)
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
	absPath, err := s.safeDraftAbsPath(doc.PDFPath)
	if err != nil {
		http.Error(w, "invalid draft file path", http.StatusForbidden)
		return
	}
	if _, err := os.Stat(absPath); err != nil {
		http.NotFound(w, r)
		return
	}

	ppmBin, err := exec.LookPath("pdftoppm")
	if err != nil {
		http.Error(w, "pdftoppm not available", http.StatusServiceUnavailable)
		return
	}

	pageStr := strconv.Itoa(pageNum)
	// Omitting the output root causes pdftoppm to stream PNG bytes directly to stdout.
	cmd := exec.CommandContext(r.Context(), ppmBin, "-png", "-r", "180", "-f", pageStr, "-l", pageStr, "-singlefile", absPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		http.Error(w, "failed to render PDF page: "+strings.TrimSpace(stderr.String()), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(stdout.Bytes())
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
	ext := "tex"
	if pdf {
		rel = doc.PDFPath
		contentType = "application/pdf"
		ext = "pdf"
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
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="resume_draft_%d.%s"`, doc.ID, ext))
	}
	http.ServeFile(w, r, absPath)
}

func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	filter := store.ApplicationFilter{
		Track:    strings.TrimSpace(r.URL.Query().Get("track")),
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		Type:     strings.TrimSpace(r.URL.Query().Get("type")),
		WorkMode: strings.TrimSpace(r.URL.Query().Get("work_mode")),
		FromDate: strings.TrimSpace(r.URL.Query().Get("from_date")),
		ToDate:   strings.TrimSpace(r.URL.Query().Get("to_date")),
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
