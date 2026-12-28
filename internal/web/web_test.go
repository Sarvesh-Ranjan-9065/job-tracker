package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"job-tracker/internal/config"
	"job-tracker/internal/db"
	"job-tracker/internal/profile"
	"job-tracker/internal/store"
	"job-tracker/internal/tailor"
)

func newTestServer(t *testing.T) (*Server, *store.Store, config.Config) {
	t.Helper()
	root := filepath.Join("..", "..")
	tmp := t.TempDir()

	cfg := config.Config{
		Host:         "127.0.0.1",
		Port:         0,
		DBPath:       filepath.Join(tmp, "tracker.db"),
		ProfilePath:  filepath.Join(root, "data", "profile", "profile.example.yaml"),
		PersonalPath: filepath.Join(root, "data", "personal.env.example"),
		TemplatePath: filepath.Join(root, "data", "templates", "base.tex"),
		DraftsDir:    filepath.Join(tmp, "drafts"),
		TokenPath:    filepath.Join(tmp, ".api_token"),
	}

	conn, err := db.Open(context.Background(), cfg.DBPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	st := store.New(conn)
	srv, err := NewServer(cfg, st, "secret-test-token")
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st, cfg
}

func fetchCSRF(t *testing.T, srv *Server, path string) (string, *http.Cookie) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s returned %d", path, rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == csrfCookieName {
			return c.Value, c
		}
	}
	t.Fatalf("no CSRF cookie returned from %s", path)
	return "", nil
}

func TestCSRFAndOriginEnforcement(t *testing.T) {
	srv, _, _ := newTestServer(t)

	// Missing CSRF token must be rejected.
	req := httptest.NewRequest(http.MethodPost, "/applications", strings.NewReader("company=A&role=B"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing CSRF token, got %d", rec.Code)
	}

	// Cross-origin POST must be rejected even with matching token.
	tok, cookie := fetchCSRF(t, srv, "/")
	form := url.Values{"csrf_token": {tok}, "company": {"Acme"}, "role": {"Dev"}}
	req2 := httptest.NewRequest(http.MethodPost, "/applications", strings.NewReader(form.Encode()))
	req2.Host = "127.0.0.1:8080"
	req2.Header.Set("Origin", "https://evil.example")
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.AddCookie(cookie)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", rec2.Code)
	}
}

func TestApplicationDraftEditLockAndSwapFlow(t *testing.T) {
	srv, st, cfg := newTestServer(t)
	tok, cookie := fetchCSRF(t, srv, "/applications/new")

	postForm := func(path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		values.Set("csrf_token", tok)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 1. Create application via UI endpoint.
	rec := postForm("/applications", url.Values{
		"company": {"Acme Labs"},
		"role":    {"Backend Intern"},
		"status":  {"saved"},
		"jd_text": {"Looking for Go and SQLite intern."},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create app expected 303, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Skip status directly saved -> interview.
	rec = postForm("/applications/1/status", url.Values{"status": {"interview"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status update expected 303, got %d", rec.Code)
	}
	app, err := st.GetApplication(context.Background(), 1)
	if err != nil || app.Status != "interview" {
		t.Fatalf("expected status interview, got %+v (err=%v)", app, err)
	}

	// 3. Create two manual drafts (zero AI) and verify they appear on the review page.
	rec = postForm("/applications/1/drafts/manual", url.Values{})
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/drafts/1") {
		t.Fatalf("expected redirect to /drafts/1, got %d (%s)", rec.Code, rec.Header().Get("Location"))
	}
	rec = postForm("/applications/1/drafts/manual", url.Values{})
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/drafts/2") {
		t.Fatalf("expected redirect to /drafts/2, got %d (%s)", rec.Code, rec.Header().Get("Location"))
	}

	// 4. Edit draft #1 manually with a banned word and verify non-blocking validation flags it.
	rec = postForm("/drafts/1", url.Values{
		"edu_ids":             {"edu_01"},
		"skill_ids":           {"skill_lang"},
		"item_ids":            {"exp_01"},
		"bullet_ids":          {"exp_01_b1"},
		"bullet_text_exp_01_b1": {"Spearheaded a Go and SQLite REST service across 12 repositories."},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save draft 1 expected 303, got %d: %s", rec.Code, rec.Body.String())
	}

	reviewReq := httptest.NewRequest(http.MethodGet, "/drafts/1", nil)
	reviewRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(reviewRec, reviewReq)
	if reviewRec.Code != http.StatusOK || !strings.Contains(reviewRec.Body.String(), "banned_word: spearheaded") {
		t.Fatalf("expected banned_word warning on review page, got %d", reviewRec.Code)
	}

	// 5. Ensure PDF exists on disk (if latexmk was missing during test, create a stub file).
	d1, _ := st.GetDocument(context.Background(), 1)
	if d1.PDFPath == "" {
		stubRel := "app_1/draft_1.pdf"
		stubAbs := filepath.Join(cfg.DraftsDir, stubRel)
		_ = os.MkdirAll(filepath.Dir(stubAbs), 0o755)
		_ = os.WriteFile(stubAbs, []byte("%PDF-1.4\n"), 0o644)
		d1.PDFPath = stubRel
		_ = st.UpdateDocumentDraft(context.Background(), d1)
	}
	d2, _ := st.GetDocument(context.Background(), 2)
	if d2.PDFPath == "" {
		stubRel := "app_1/draft_2.pdf"
		stubAbs := filepath.Join(cfg.DraftsDir, stubRel)
		_ = os.MkdirAll(filepath.Dir(stubAbs), 0o755)
		_ = os.WriteFile(stubAbs, []byte("%PDF-1.4\n"), 0o644)
		d2.PDFPath = stubRel
		_ = st.UpdateDocumentDraft(context.Background(), d2)
	}

	// 6. Lock draft #1 as submitted; confirm disk permissions become read-only (0444) and edits return 409.
	rec = postForm("/drafts/1/submit", url.Values{"confirmed": {"yes"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("submit draft 1 expected 303, got %d", rec.Code)
	}
	d1PDF := filepath.Join(cfg.DraftsDir, filepath.FromSlash(d1.PDFPath))
	if info, err := os.Stat(d1PDF); err == nil && info.Mode().Perm() != 0o444 {
		t.Fatalf("expected locked PDF mode 0444, got %o", info.Mode().Perm())
	}

	editLocked := postForm("/drafts/1", url.Values{"item_ids": {"exp_01"}})
	if editLocked.Code != http.StatusConflict {
		t.Fatalf("expected 409 editing locked draft, got %d", editLocked.Code)
	}

	// 7. Replacing submitted draft without explicit confirmation must not switch lock.
	rec = postForm("/drafts/2/submit", url.Values{})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "explicit+confirmation+required") {
		t.Fatalf("expected confirmation rejection, got %d (%s)", rec.Code, rec.Header().Get("Location"))
	}

	// 8. Replacing submitted draft WITH explicit confirmation succeeds and unlocks draft #1.
	rec = postForm("/drafts/2/submit", url.Values{"confirmed": {"yes"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("submit draft 2 with confirm expected 303, got %d", rec.Code)
	}
	if info, err := os.Stat(d1PDF); err == nil && info.Mode().Perm() != 0o644 {
		t.Fatalf("expected previously locked PDF unlocked to 0644, got %o", info.Mode().Perm())
	}

	// 9. Verify CSV export works.
	csvReq := httptest.NewRequest(http.MethodGet, "/export.csv", nil)
	csvRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(csvRec, csvReq)
	if csvRec.Code != http.StatusOK || !strings.Contains(csvRec.Body.String(), "Acme Labs,Backend Intern,interview") {
		t.Fatalf("unexpected CSV response %d: %s", csvRec.Code, csvRec.Body.String())
	}

	// 9b. Verify custom PNG page viewer streams valid PNG bytes when pdftoppm is installed.
	pngReq := httptest.NewRequest(http.MethodGet, "/drafts/2/page/1.png", nil)
	pngRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pngRec, pngReq)
	if pngRec.Code == http.StatusOK {
		if ct := pngRec.Header().Get("Content-Type"); ct != "image/png" {
			t.Fatalf("expected image/png, got %q", ct)
		}
		b := pngRec.Body.Bytes()
		if len(b) < 8 || string(b[:4]) != "\x89PNG" {
			t.Fatalf("expected valid PNG signature, got %d bytes", len(b))
		}
	} else if pngRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unexpected PNG page response %d: %s", pngRec.Code, pngRec.Body.String())
	}

	// 10. Restore permissions so t.TempDir() cleanup succeeds cleanly.
	d2PDF := filepath.Join(cfg.DraftsDir, filepath.FromSlash(d2.PDFPath))
	_ = os.Chmod(d2PDF, 0o644)
	_ = os.Chmod(filepath.Join(cfg.DraftsDir, filepath.FromSlash(d2.TexPath)), 0o644)
}

func TestSafeDraftAbsPathBlocksTraversal(t *testing.T) {
	srv, _, _ := newTestServer(t)
	if _, err := srv.safeDraftAbsPath("../../etc/passwd"); err == nil {
		t.Fatalf("expected path traversal rejection")
	}
}

func TestStopButtonInvokesShutdownBackup(t *testing.T) {
	srv, _, _ := newTestServer(t)
	called := false
	srv.SetShutdownFunc(func(_ context.Context) StopReport {
		called = true
		return StopReport{
			LocalBackup:    "data/backups/tracker_test.db",
			OffDiskWarning: "off-disk backup target is not mounted or missing",
		}
	})

	tok, cookie := fetchCSRF(t, srv, "/")
	form := url.Values{"csrf_token": {tok}}
	req := httptest.NewRequest(http.MethodPost, "/stop", strings.NewReader(form.Encode()))
	req.Host = "127.0.0.1:47311"
	req.Header.Set("Origin", "http://127.0.0.1:47311")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on POST /stop, got %d", rec.Code)
	}
	if !called {
		t.Fatalf("expected shutdown backup callback to be invoked")
	}
	body := rec.Body.String()
	if !strings.Contains(body, "tracker_test.db") || !strings.Contains(body, "not mounted") {
		t.Fatalf("expected backup report in stopped page, got:\n%s", body)
	}
}

func TestBatchAInlineMarkupJSONCompileRawAndDeletes(t *testing.T) {
	srv, st, cfg := newTestServer(t)
	tok, cookie := fetchCSRF(t, srv, "/applications/new")

	postForm := func(path string, values url.Values, acceptJSON bool) *httptest.ResponseRecorder {
		t.Helper()
		values.Set("csrf_token", tok)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		req.Host = "127.0.0.1:47311"
		req.Header.Set("Origin", "http://127.0.0.1:47311")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if acceptJSON {
			req.Header.Set("Accept", "application/json")
		}
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// Verify timestamp and date formatters.
	if got := formatDate("2026-12-28"); got != "28-12-2026" {
		t.Fatalf("unexpected formatDate: %q", got)
	}
	if got := formatTimestamp("2026-12-28T00:00:00Z"); !strings.Contains(got, "-") || !strings.Contains(got, ":") {
		t.Fatalf("unexpected formatTimestamp: %q", got)
	}

	// Create application and manual draft.
	postForm("/applications", url.Values{"company": {"Delta Co"}, "role": {"Engineer"}}, false)
	postForm("/applications/1/drafts/manual", url.Values{}, false)

	// Compile via JSON endpoint with inline **bold** and *italic* markup.
	rec := postForm("/drafts/1", url.Values{
		"edu_ids":               {"edu_01"},
		"skill_ids":             {"skill_lang"},
		"item_ids":              {"exp_01"},
		"bullet_ids":            {"exp_01_b1"},
		"bullet_text_exp_01_b1": {"Built a **Go & SQLite** service with *fast* tracking across 12 repositories."},
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 JSON compile, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode JSON compile response: %v", err)
	}
	rawTex, _ := payload["raw_tex"].(string)
	if !strings.Contains(rawTex, `\textbf{Go \& SQLite}`) || !strings.Contains(rawTex, `\textit{fast}`) {
		t.Fatalf("expected escaped bold and italic in compiled tex:\n%s", rawTex)
	}

	// Save custom raw .tex via JSON endpoint.
	rawRec := postForm("/drafts/1/raw", url.Values{"raw_tex": {rawTex + "\n% raw edit\n"}}, true)
	if rawRec.Code != http.StatusOK {
		t.Fatalf("expected 200 raw compile, got %d: %s", rawRec.Code, rawRec.Body.String())
	}
	var rawResp map[string]any
	if err := json.Unmarshal(rawRec.Body.Bytes(), &rawResp); err != nil {
		t.Fatalf("decode raw JSON response: %v", err)
	}
	if rm, _ := rawResp["raw_mode"].(bool); !rm {
		t.Fatalf("expected raw_mode=true after raw save, got %+v", rawResp)
	}

	// Lock draft #1 (ensure PDF stub exists if latexmk was unavailable).
	d1, _ := st.GetDocument(context.Background(), 1)
	if d1.PDFPath == "" {
		stubRel := "app_1/draft_1.pdf"
		stubAbs := filepath.Join(cfg.DraftsDir, stubRel)
		_ = os.MkdirAll(filepath.Dir(stubAbs), 0o755)
		_ = os.WriteFile(stubAbs, []byte("%PDF-1.4\n"), 0o644)
		d1.PDFPath = stubRel
		_ = st.UpdateDocumentDraft(context.Background(), d1)
	}
	postForm("/drafts/1/submit", url.Values{"confirmed": {"yes"}}, false)

	// Deleting a locked draft without explicit confirmation must fail.
	delNoConfirm := postForm("/drafts/1/delete", url.Values{}, false)
	if !strings.Contains(delNoConfirm.Header().Get("Location"), "explicit+confirmation+required") {
		t.Fatalf("expected lock delete confirmation error, got %s", delNoConfirm.Header().Get("Location"))
	}

	// Deleting locked draft WITH confirmation succeeds and removes files on disk.
	delOK := postForm("/drafts/1/delete", url.Values{"confirmed": {"yes"}}, false)
	if delOK.Code != http.StatusSeeOther || !strings.HasPrefix(delOK.Header().Get("Location"), "/applications/1") {
		t.Fatalf("expected redirect to /applications/1, got %d (%s)", delOK.Code, delOK.Header().Get("Location"))
	}
	if _, err := os.Stat(filepath.Join(cfg.DraftsDir, filepath.FromSlash(d1.TexPath))); !os.IsNotExist(err) {
		t.Fatalf("expected deleted draft tex removed from disk")
	}

	// Deleting application without confirmation must be refused.
	appDelNoConfirm := postForm("/applications/1/delete", url.Values{}, false)
	if !strings.Contains(appDelNoConfirm.Header().Get("Location"), "confirm+deletion") {
		t.Fatalf("expected app delete confirmation error, got %s", appDelNoConfirm.Header().Get("Location"))
	}

	// Deleting application WITH confirmation removes DB row and app draft directory.
	appDelOK := postForm("/applications/1/delete", url.Values{"confirmed": {"yes"}}, false)
	if appDelOK.Code != http.StatusSeeOther || !strings.HasPrefix(appDelOK.Header().Get("Location"), "/?notice=") {
		t.Fatalf("expected redirect home after app delete, got %d (%s)", appDelOK.Code, appDelOK.Header().Get("Location"))
	}
	if _, err := os.Stat(filepath.Join(cfg.DraftsDir, "app_1")); !os.IsNotExist(err) {
		t.Fatalf("expected app_1 draft directory removed")
	}
}

type stubRefiner struct {
	lastReq tailor.RefineRequest
}

func (s *stubRefiner) Refine(_ context.Context, req tailor.RefineRequest) (tailor.RefineResponse, string, error) {
	s.lastReq = req
	return tailor.RefineResponse{
		Rewrites: []tailor.TailoredBullet{
			{
				ID: "exp_01_b1",
				Spans: []profile.TextSpan{
					{Text: "Built a "},
					{Text: "Go & SQLite", Bold: true},
					{Text: " metrics API across 12 repos."},
				},
			},
		},
		Notes: []string{"Shortened phrasing"},
	}, "mock-refiner", nil
}

func TestBatchBTrackTabsAndStatelessRefine(t *testing.T) {
	srv, st, _ := newTestServer(t)
	stub := &stubRefiner{}
	srv.SetRefinerFactory(func() (tailor.Refiner, error) {
		return stub, nil
	})

	tok, cookie := fetchCSRF(t, srv, "/applications/new")
	postForm := func(path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		values.Set("csrf_token", tok)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		req.Host = "127.0.0.1:47311"
		req.Header.Set("Origin", "http://127.0.0.1:47311")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	postForm("/applications", url.Values{
		"track":   {"on_campus"},
		"company": {"Campus Tech"},
		"role":    {"SDE Intern"},
		"jd_text": {"Looking for Go intern. Reach tpc@example.com."},
	})
	postForm("/applications", url.Values{
		"track":   {"off_campus"},
		"company": {"External Corp"},
		"role":    {"Backend Dev"},
	})

	// On-Campus tab shows only Campus Tech.
	onReq := httptest.NewRequest(http.MethodGet, "/?track=on_campus", nil)
	onRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(onRec, onReq)
	if onRec.Code != http.StatusOK || !strings.Contains(onRec.Body.String(), "Campus Tech") || strings.Contains(onRec.Body.String(), "External Corp") {
		t.Fatalf("unexpected on_campus tab response: %d", onRec.Code)
	}

	// Create one manual draft and call stateless refine on exp_01_b1.
	postForm("/applications/1/drafts/manual", url.Values{})
	refRec := postForm("/drafts/1/refine", url.Values{
		"scope":                 {"exp_01_b1"},
		"instruction":           {"Shorten for resume"},
		"bullet_text_exp_01_b1": {"Built a local REST service in Go and SQLite to track internal build metrics across 12 repositories."},
	})
	if refRec.Code != http.StatusOK {
		t.Fatalf("expected 200 refine response, got %d: %s", refRec.Code, refRec.Body.String())
	}
	if strings.Contains(stub.lastReq.JDText, "tpc@example.com") {
		t.Fatalf("JD email leaked to refiner: %s", stub.lastReq.JDText)
	}

	var refResp map[string]any
	if err := json.Unmarshal(refRec.Body.Bytes(), &refResp); err != nil {
		t.Fatalf("decode refine response: %v", err)
	}
	rewrites, _ := refResp["rewrites"].([]any)
	if len(rewrites) != 1 {
		t.Fatalf("expected 1 rewrite, got %+v", refResp)
	}

	// Ensure stateless refine did not create extra document rows.
	docs, err := st.ListDocuments(context.Background(), 1)
	if err != nil || len(docs) != 1 {
		t.Fatalf("expected exactly 1 document row after refine, got %d (err=%v)", len(docs), err)
	}
}
