package tailor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"job-tracker/internal/personal"
	"job-tracker/internal/profile"
	"job-tracker/internal/resume"
)

type stubProvider struct {
	resp  TailorResponse
	model string
	last  PromptRequest
}

func (s *stubProvider) Tailor(_ context.Context, req PromptRequest) (TailorResponse, string, error) {
	s.last = req
	return s.resp, s.model, nil
}

func TestRedactPII(t *testing.T) {
	raw := "Contact Alice Example at alice@example.com or +91-98765-43210. " +
		"Profile: https://linkedin.com/in/alice-example. Graduated 2023 - 2027."
	res := RedactPII(raw, "Alice Example")

	if strings.Contains(res.Text, "alice@example.com") {
		t.Fatalf("email was not redacted: %s", res.Text)
	}
	if strings.Contains(res.Text, "98765-43210") {
		t.Fatalf("phone was not redacted: %s", res.Text)
	}
	if strings.Contains(res.Text, "linkedin.com/in/alice-example") {
		t.Fatalf("profile URL was not redacted: %s", res.Text)
	}
	if strings.Contains(res.Text, "Alice Example") {
		t.Fatalf("extra sensitive term was not redacted: %s", res.Text)
	}
	if !strings.Contains(res.Text, "2023 - 2027") {
		t.Fatalf("date range should not be redacted: %s", res.Text)
	}
	if res.Count != 4 {
		t.Fatalf("expected 4 redactions, got %d (%s)", res.Count, res.Text)
	}
}

func TestValidateFlagsWarningsAndAllowsSynonyms(t *testing.T) {
	master := &profile.Profile{
		Rules: profile.Rules{MaxPages: 1},
		Education: []profile.Education{
			{ID: "edu_01", Institution: "Test Uni", Degree: "B.Tech"},
		},
		Skills: []profile.SkillGroup{
			{ID: "skill_01", Category: "Infra", Items: []string{"Kubernetes", "PostgreSQL", "Docker"}},
		},
		Experience: []profile.Experience{
			{
				ID:      "exp_01",
				Role:    "Intern",
				Company: "Acme",
				Bullets: []profile.Bullet{
					{ID: "exp_01_b1", Priority: 90, Text: "Deployed k8s services backed by postgres to cut latency by 25%."},
				},
			},
		},
	}

	resp := TailorResponse{
		SelectedEducationIDs: []string{"edu_01", "edu_missing"},
		SelectedSkillIDs:     []string{"skill_01"},
		SelectedExperience: []SelectedItem{
			{
				ID: "exp_01",
				Bullets: []TailoredBullet{
					{
						// Synonym case: k8s -> Kubernetes and postgres -> PostgreSQL should NOT warn.
						ID: "exp_01_b1",
						Spans: []profile.TextSpan{
							{Text: "Spearheaded "},
							{Text: "Kubernetes", Bold: true},
							{Text: " and PostgreSQL services using Docker to cut latency by 40%."},
						},
					},
					{
						ID:    "exp_01_fake",
						Spans: []profile.TextSpan{{Text: "Invented bullet."}},
					},
				},
			},
		},
	}

	diffs, warnings := Validate(master, resp, ValidateOptions{})
	if len(diffs) != 1 {
		t.Fatalf("expected 1 valid diff entry, got %d", len(diffs))
	}

	hasCode := func(code WarningCode, token string) bool {
		for _, w := range warnings {
			if w.Code == code && (token == "" || strings.EqualFold(w.Token, token)) {
				return true
			}
		}
		return false
	}

	if !hasCode(WarningUnknownID, "edu_missing") {
		t.Fatalf("expected unknown_id warning for edu_missing, got %+v", warnings)
	}
	if !hasCode(WarningUnknownID, "exp_01_fake") {
		t.Fatalf("expected unknown_id warning for exp_01_fake, got %+v", warnings)
	}
	if !hasCode(WarningBannedWord, "spearheaded") {
		t.Fatalf("expected banned_word warning for spearheaded, got %+v", warnings)
	}
	if !hasCode(WarningUnverifiedNumber, "40%") {
		t.Fatalf("expected unverified_number warning for 40%%, got %+v", warnings)
	}
	if !hasCode(WarningUnverifiedTool, "Docker") {
		t.Fatalf("expected unverified_tool warning for Docker, got %+v", warnings)
	}
	if hasCode(WarningUnverifiedTool, "Kubernetes") {
		t.Fatalf("did not expect warning for synonym Kubernetes, got %+v", warnings)
	}
	if hasCode(WarningUnverifiedTool, "PostgreSQL") {
		t.Fatalf("did not expect warning for synonym PostgreSQL, got %+v", warnings)
	}
}

func TestEngineRunApplyRenderAndSnapshot(t *testing.T) {
	root := filepath.Join("..", "..")
	master, err := profile.Load(filepath.Join(root, "data", "profile", "profile.example.yaml"))
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}

	stub := &stubProvider{
		model: "mock-model",
		resp: TailorResponse{
			SelectedEducationIDs: []string{"edu_01"},
			SelectedSkillIDs:     []string{"skill_lang", "skill_backend"},
			SelectedExperience: []SelectedItem{
				{
					ID: "exp_01",
					Bullets: []TailoredBullet{
						{
							ID: "exp_01_b1",
							Spans: []profile.TextSpan{
								{Text: "Built a REST service in "},
								{Text: "Go & SQLite", Bold: true},
								{Text: " tracking 12 repositories."},
							},
						},
					},
				},
			},
			SelectedProjects: []SelectedItem{
				{
					ID: "proj_01",
					Bullets: []TailoredBullet{
						{
							ID:    "proj_01_b1",
							Spans: []profile.TextSpan{{Text: "Built a Go and HTMX tracker with SQLite WAL mode."}},
						},
					},
				},
			},
		},
	}

	engine := NewEngine(stub, ValidateOptions{})
	jd := "Hiring Backend Intern. Reach recruiter@example.com or +91 9876543210."
	res, err := engine.Run(context.Background(), master, jd)
	if err != nil {
		t.Fatalf("engine.Run failed: %v", err)
	}

	if res.PromptRedactions != 2 {
		t.Fatalf("expected 2 JD redactions, got %d", res.PromptRedactions)
	}
	if strings.Contains(stub.last.JDText, "recruiter@example.com") {
		t.Fatalf("JD email leaked to provider: %s", stub.last.JDText)
	}

	store, err := personal.Load(filepath.Join(root, "data", "personal.env.example"))
	if err != nil {
		t.Fatalf("load personal store: %v", err)
	}
	tex, err := resume.Render(
		res.Profile,
		filepath.Join(root, "data", "templates", "base.tex"),
		store,
	)
	if err != nil {
		t.Fatalf("resume.Render failed: %v", err)
	}
	if !strings.Contains(tex, `\textbf{Go \& SQLite}`) {
		t.Fatalf("expected escaped bold span in rendered LaTeX:\n%s", tex)
	}

	snapPath := filepath.Join(t.TempDir(), "snapshot.json")
	if err := SaveSnapshot(snapPath, res); err != nil {
		t.Fatalf("SaveSnapshot failed: %v", err)
	}
	if _, err := os.Stat(snapPath); err != nil {
		t.Fatalf("expected snapshot file at %s: %v", snapPath, err)
	}
}

func TestOpenAICompatProviderParsesResponse(t *testing.T) {
	mockResp := TailorResponse{
		SelectedEducationIDs: []string{"edu_01"},
		SelectedSkillIDs:     []string{"skill_lang"},
		SelectedExperience:   []SelectedItem{},
		SelectedProjects:     []SelectedItem{},
		SelectedAchievementIDs: []string{},
	}
	rawTailor, err := json.Marshal(mockResp)
	if err != nil {
		t.Fatalf("marshal mock response: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("expected Bearer auth header, got %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "```json\n" + string(rawTailor) + "\n```",
					},
				},
			},
		})
	}))
	defer srv.Close()

	provider, err := NewOpenAICompatProvider(srv.URL, "test-key", "test-model")
	if err != nil {
		t.Fatalf("NewOpenAICompatProvider failed: %v", err)
	}

	got, model, err := provider.Tailor(context.Background(), PromptRequest{JDText: "Go intern", MaxPages: 1})
	if err != nil {
		t.Fatalf("Tailor failed: %v", err)
	}
	if model != "test-model" {
		t.Fatalf("expected model test-model, got %q", model)
	}
	if len(got.SelectedEducationIDs) != 1 || got.SelectedEducationIDs[0] != "edu_01" {
		t.Fatalf("unexpected decoded response: %+v", got)
	}
}

func TestPrepareAndValidateRefine(t *testing.T) {
	targets := []RefineTarget{
		{
			ID:       "exp_01_b1",
			Original: "Built a Go and SQLite service for 12 repositories.",
			Current:  "Built a Go and SQLite service for 12 repositories.",
		},
	}
	req := PrepareRefineRequest(
		"Hiring backend intern. Email hr@example.com.",
		"Shorten for Alice Example",
		targets,
		"Alice Example",
	)
	if strings.Contains(req.JDText, "hr@example.com") {
		t.Fatalf("JD email leaked in refine request: %s", req.JDText)
	}
	if strings.Contains(req.Instruction, "Alice Example") {
		t.Fatalf("extra term leaked in refine instruction: %s", req.Instruction)
	}

	master := &profile.Profile{
		Skills: []profile.SkillGroup{{ID: "s1", Category: "Lang", Items: []string{"Go", "SQLite", "Docker"}}},
	}
	validated := ValidateRefineResponse(master, targets, RefineResponse{
		Rewrites: []TailoredBullet{
			{
				ID:    "exp_01_b1",
				Spans: []profile.TextSpan{{Text: "Built Go/SQLite service with Docker across 20 repositories."}},
			},
		},
	})
	if len(validated) != 1 || len(validated[0].Warnings) < 2 {
		t.Fatalf("expected unverified tool and number warnings, got %+v", validated)
	}
}
