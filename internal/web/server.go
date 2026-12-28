// Package web serves the localhost-only HTML tracker UI, manual draft editor,
// side-by-side diff reviewer, and submitted PDF locking workflows.
package web

import (
	"context"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"job-tracker/internal/config"
	"job-tracker/internal/store"
	"job-tracker/internal/tailor"
)

//go:embed templates/*.html static/*
var assetsFS embed.FS

// StopReport describes the backup status returned to the browser when Stop is pressed.
type StopReport struct {
	LocalBackup    string
	OffDiskBackup  string
	OffDiskWarning string
	Error          string
}

// ShutdownFunc runs backup tasks and triggers graceful server termination.
type ShutdownFunc func(ctx context.Context) StopReport

// Server serves the local job-tracker web interface strictly on loopback.
type Server struct {
	cfg            config.Config
	store          *store.Store
	apiToken       string
	templates      map[string]*template.Template
	mux            *http.ServeMux
	onStop         ShutdownFunc
	refinerFactory func() (tailor.Refiner, error)
	stopMu         sync.Mutex
	stopping       bool
}

// SetRefinerFactory overrides the provider factory used by POST /drafts/{id}/refine.
func (s *Server) SetRefinerFactory(fn func() (tailor.Refiner, error)) {
	s.stopMu.Lock()
	defer s.stopMu.Unlock()
	s.refinerFactory = fn
}

// SetShutdownFunc registers the callback invoked by POST /stop to back up and terminate the server.
func (s *Server) SetShutdownFunc(fn ShutdownFunc) {
	s.stopMu.Lock()
	defer s.stopMu.Unlock()
	s.onStop = fn
}

// NewServer constructs a Server using embedded templates and static assets.
func NewServer(cfg config.Config, st *store.Store, apiToken string) (*Server, error) {
	if st == nil {
		return nil, fmt.Errorf("web: nil store")
	}
	s := &Server{
		cfg:       cfg,
		store:     st,
		apiToken:  strings.TrimSpace(apiToken),
		templates: make(map[string]*template.Template),
		mux:       http.NewServeMux(),
	}

	if err := s.loadTemplates(); err != nil {
		return nil, err
	}
	if err := s.registerRoutes(); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler returns the root HTTP handler with security headers applied.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		s.mux.ServeHTTP(w, r)
	})
}

// HTTPServer returns a configured *http.Server bound strictly to s.cfg.Addr().
func (s *Server) HTTPServer() *http.Server {
	return &http.Server{
		Addr:              s.cfg.Addr(),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func (s *Server) loadTemplates() error {
	funcMap := template.FuncMap{
		"contains": func(items []string, target string) bool {
			for _, item := range items {
				if item == target {
					return true
				}
			}
			return false
		},
		"shortHash": func(h string) string {
			if len(h) > 10 {
				return h[:10]
			}
			return h
		},
		"upper":        strings.ToUpper,
		"fmtTimestamp": formatTimestamp,
		"fmtDate":      formatDate,
		"trackLabel":   trackLabel,
	}

	pages := []string{
		"applications.html",
		"application_new.html",
		"application_detail.html",
		"draft_review.html",
		"stopped.html",
	}

	for _, page := range pages {
		tmpl, err := template.New("layout.html").Funcs(funcMap).ParseFS(
			assetsFS,
			"templates/layout.html",
			"templates/"+page,
		)
		if err != nil {
			return fmt.Errorf("web: parse template %s: %w", page, err)
		}
		s.templates[page] = tmpl
	}
	return nil
}

func (s *Server) registerRoutes() error {
	staticSub, err := fs.Sub(assetsFS, "static")
	if err != nil {
		return fmt.Errorf("web: mount static fs: %w", err)
	}
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))))

	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /{$}", s.handleListApplications)
	s.mux.HandleFunc("GET /applications/new", s.handleNewApplicationForm)
	s.mux.HandleFunc("POST /applications", s.requireCSRF(s.handleCreateApplication))
	s.mux.HandleFunc("GET /applications/{id}", s.handleApplicationDetail)
	s.mux.HandleFunc("POST /applications/{id}", s.requireCSRF(s.handleUpdateApplication))
	s.mux.HandleFunc("POST /applications/{id}/status", s.requireCSRF(s.handleChangeStatus))
	s.mux.HandleFunc("POST /applications/{id}/drafts/manual", s.requireCSRF(s.handleCreateManualDraft))
	s.mux.HandleFunc("POST /applications/{id}/drafts/tailor", s.requireCSRF(s.handleCreateTailoredDraft))
	s.mux.HandleFunc("POST /applications/{id}/delete", s.requireCSRF(s.handleDeleteApplication))

	s.mux.HandleFunc("GET /drafts/{id}", s.handleDraftReview)
	s.mux.HandleFunc("POST /drafts/{id}", s.requireCSRF(s.handleSaveDraft))
	s.mux.HandleFunc("POST /drafts/{id}/raw", s.requireCSRF(s.handleSaveRawDraft))
	s.mux.HandleFunc("POST /drafts/{id}/refine", s.requireCSRF(s.handleRefineDraft))
	s.mux.HandleFunc("POST /drafts/{id}/submit", s.requireCSRF(s.handleSubmitDraft))
	s.mux.HandleFunc("POST /drafts/{id}/delete", s.requireCSRF(s.handleDeleteDraft))
	s.mux.HandleFunc("GET /drafts/{id}/pdf", s.handleDraftPDF)
	s.mux.HandleFunc("GET /drafts/{id}/page/{page}", s.handleDraftPagePNG)
	s.mux.HandleFunc("GET /drafts/{id}/tex", s.handleDraftTeX)

	s.mux.HandleFunc("GET /export.csv", s.handleExportCSV)
	s.mux.HandleFunc("POST /stop", s.requireCSRF(s.handleStop))
	return nil
}

func (s *Server) render(w http.ResponseWriter, page string, data any) {
	tmpl, ok := s.templates[page]
	if !ok {
		http.Error(w, "template not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, "layout.html", data); err != nil {
		http.Error(w, "render error: "+err.Error(), http.StatusInternalServerError)
	}
}

// formatTimestamp converts an ISO-8601 UTC timestamp stored in SQLite into local
// human-readable form (DD-MM-YYYY HH:MM:SS Day). Unrecognized strings are returned unchanged.
func formatTimestamp(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.In(time.Local).Format("02-01-2006 15:04:05 Mon")
		}
	}
	return s
}

// formatDate converts a stored YYYY-MM-DD date string to DD-MM-YYYY for display.
func formatDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.Format("02-01-2006")
	}
	return s
}

func trackLabel(track string) string {
	switch track {
	case "on_campus":
		return "On-Campus"
	case "off_campus":
		return "Off-Campus"
	default:
		return track
	}
}
