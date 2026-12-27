package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"job-tracker/internal/personal"
	"job-tracker/internal/profile"
	"job-tracker/internal/resume"
	"job-tracker/internal/tailor"
)

// DraftPayload stores the complete editable state of a resume draft inside documents.draft_json.
type DraftPayload struct {
	Model                  string             `json:"model"`
	Summary                string             `json:"summary,omitempty"`
	SelectedEducationIDs   []string           `json:"selected_education_ids"`
	SelectedSkillIDs       []string           `json:"selected_skill_ids"`
	SelectedAchievementIDs []string           `json:"selected_achievement_ids"`
	Experience             []DraftEntry       `json:"experience"`
	Projects               []DraftEntry       `json:"projects"`
	Warnings               []tailor.Warning   `json:"warnings,omitempty"`
	DroppedIDs             []string           `json:"dropped_ids,omitempty"`
	Pages                  int                `json:"pages,omitempty"`
	MaxPages               int                `json:"max_pages,omitempty"`
	PageWarning            string             `json:"page_warning,omitempty"`
	PromptRedactions       int                `json:"prompt_redactions,omitempty"`
	Notes                  []string           `json:"notes,omitempty"`
	CompileError           string             `json:"compile_error,omitempty"`
}

// DraftEntry represents one experience or project block in the side-by-side draft editor.
type DraftEntry struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	Subtitle  string        `json:"subtitle,omitempty"`
	DateRange string        `json:"date_range,omitempty"`
	Selected  bool          `json:"selected"`
	Bullets   []DraftBullet `json:"bullets"`
}

// DraftBullet pairs the master profile bullet text with its editable draft text and optional bold spans.
type DraftBullet struct {
	ID       string             `json:"id"`
	Selected bool               `json:"selected"`
	Original string             `json:"original"`
	Text     string             `json:"text"`
	Spans    []profile.TextSpan `json:"spans,omitempty"`
	Warnings []tailor.Warning   `json:"warnings,omitempty"`
}

// buildManualDraft builds a fully editable draft straight from the master YAML profile with zero AI calls.
func buildManualDraft(master *profile.Profile) DraftPayload {
	d := DraftPayload{
		Model:    "manual",
		Summary:  master.Summary.Text,
		MaxPages: master.Rules.MaxPages,
	}
	if d.MaxPages < 1 {
		d.MaxPages = 1
	}

	for _, e := range master.Education {
		d.SelectedEducationIDs = append(d.SelectedEducationIDs, e.ID)
	}
	for _, s := range master.Skills {
		d.SelectedSkillIDs = append(d.SelectedSkillIDs, s.ID)
	}
	for _, a := range master.Achievements {
		d.SelectedAchievementIDs = append(d.SelectedAchievementIDs, a.ID)
	}
	for _, exp := range master.Experience {
		entry := DraftEntry{
			ID:        exp.ID,
			Title:     exp.Role,
			Subtitle:  exp.Company,
			DateRange: exp.DateRange,
			Selected:  true,
		}
		for _, b := range exp.Bullets {
			entry.Bullets = append(entry.Bullets, DraftBullet{
				ID:       b.ID,
				Selected: true,
				Original: b.Text,
				Text:     b.Text,
			})
		}
		d.Experience = append(d.Experience, entry)
	}
	for _, proj := range master.Projects {
		entry := DraftEntry{
			ID:        proj.ID,
			Title:     proj.Name,
			Subtitle:  proj.Tech,
			DateRange: proj.DateRange,
			Selected:  true,
		}
		for _, b := range proj.Bullets {
			entry.Bullets = append(entry.Bullets, DraftBullet{
				ID:       b.ID,
				Selected: true,
				Original: b.Text,
				Text:     b.Text,
			})
		}
		d.Projects = append(d.Projects, entry)
	}
	return d
}

// buildDraftFromTailor converts an AI TailorResult into the editable DraftPayload format
// while keeping unselected master items available so the user can toggle them on manually.
func buildDraftFromTailor(master *profile.Profile, res *tailor.TailorResult) DraftPayload {
	d := DraftPayload{
		Model:                  res.Model,
		Summary:                master.Summary.Text,
		SelectedEducationIDs:   append([]string(nil), res.Response.SelectedEducationIDs...),
		SelectedSkillIDs:       append([]string(nil), res.Response.SelectedSkillIDs...),
		SelectedAchievementIDs: append([]string(nil), res.Response.SelectedAchievementIDs...),
		MaxPages:               master.Rules.MaxPages,
		PromptRedactions:       res.PromptRedactions,
		Notes:                  append([]string(nil), res.Response.Notes...),
	}
	if master.Summary.Enabled && res.Response.Summary != "" {
		d.Summary = res.Response.Summary
	}
	if d.MaxPages < 1 {
		d.MaxPages = 1
	}

	expSel := make(map[string]map[string]tailor.TailoredBullet, len(res.Response.SelectedExperience))
	for _, item := range res.Response.SelectedExperience {
		m := make(map[string]tailor.TailoredBullet, len(item.Bullets))
		for _, b := range item.Bullets {
			m[b.ID] = b
		}
		expSel[item.ID] = m
	}
	for _, exp := range master.Experience {
		selMap, itemSelected := expSel[exp.ID]
		entry := DraftEntry{
			ID:        exp.ID,
			Title:     exp.Role,
			Subtitle:  exp.Company,
			DateRange: exp.DateRange,
			Selected:  itemSelected,
		}
		for _, b := range exp.Bullets {
			db := DraftBullet{
				ID:       b.ID,
				Original: b.Text,
				Text:     b.Text,
			}
			if tb, ok := selMap[b.ID]; ok {
				db.Selected = true
				if plain := tb.PlainText(); plain != "" {
					db.Text = plain
					db.Spans = append([]profile.TextSpan(nil), tb.Spans...)
				}
			}
			entry.Bullets = append(entry.Bullets, db)
		}
		d.Experience = append(d.Experience, entry)
	}

	projSel := make(map[string]map[string]tailor.TailoredBullet, len(res.Response.SelectedProjects))
	for _, item := range res.Response.SelectedProjects {
		m := make(map[string]tailor.TailoredBullet, len(item.Bullets))
		for _, b := range item.Bullets {
			m[b.ID] = b
		}
		projSel[item.ID] = m
	}
	for _, proj := range master.Projects {
		selMap, itemSelected := projSel[proj.ID]
		entry := DraftEntry{
			ID:        proj.ID,
			Title:     proj.Name,
			Subtitle:  proj.Tech,
			DateRange: proj.DateRange,
			Selected:  itemSelected,
		}
		for _, b := range proj.Bullets {
			db := DraftBullet{
				ID:       b.ID,
				Original: b.Text,
				Text:     b.Text,
			}
			if tb, ok := selMap[b.ID]; ok {
				db.Selected = true
				if plain := tb.PlainText(); plain != "" {
					db.Text = plain
					db.Spans = append([]profile.TextSpan(nil), tb.Spans...)
				}
			}
			entry.Bullets = append(entry.Bullets, db)
		}
		d.Projects = append(d.Projects, entry)
	}

	validateDraftPayload(master, &d)
	return d
}

// toTailorResponse converts selected items/bullets in d into a TailorResponse for local validation or rendering.
func (d *DraftPayload) toTailorResponse() tailor.TailorResponse {
	resp := tailor.TailorResponse{
		Summary:                d.Summary,
		SelectedEducationIDs:   append([]string(nil), d.SelectedEducationIDs...),
		SelectedSkillIDs:       append([]string(nil), d.SelectedSkillIDs...),
		SelectedAchievementIDs: append([]string(nil), d.SelectedAchievementIDs...),
	}
	for _, entry := range d.Experience {
		if !entry.Selected {
			continue
		}
		item := tailor.SelectedItem{ID: entry.ID}
		for _, b := range entry.Bullets {
			if !b.Selected {
				continue
			}
			item.Bullets = append(item.Bullets, draftBulletToTailored(b))
		}
		resp.SelectedExperience = append(resp.SelectedExperience, item)
	}
	for _, entry := range d.Projects {
		if !entry.Selected {
			continue
		}
		item := tailor.SelectedItem{ID: entry.ID}
		for _, b := range entry.Bullets {
			if !b.Selected {
				continue
			}
			item.Bullets = append(item.Bullets, draftBulletToTailored(b))
		}
		resp.SelectedProjects = append(resp.SelectedProjects, item)
	}
	return resp
}

func draftBulletToTailored(b DraftBullet) tailor.TailoredBullet {
	if len(b.Spans) > 0 && spansPlainText(b.Spans) == strings.TrimSpace(b.Text) {
		return tailor.TailoredBullet{ID: b.ID, Spans: append([]profile.TextSpan(nil), b.Spans...)}
	}
	return tailor.TailoredBullet{
		ID:    b.ID,
		Spans: []profile.TextSpan{{Text: strings.TrimSpace(b.Text)}},
	}
}

func spansPlainText(spans []profile.TextSpan) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.Text)
	}
	return strings.TrimSpace(b.String())
}

// validateDraftPayload re-runs non-blocking validation locally with zero API calls and attaches warnings per bullet.
func validateDraftPayload(master *profile.Profile, d *DraftPayload) {
	diffs, warnings := tailor.Validate(master, d.toTailorResponse(), tailor.ValidateOptions{})
	d.Warnings = warnings

	byID := make(map[string][]tailor.Warning, len(diffs))
	for _, diff := range diffs {
		byID[diff.ID] = diff.Warnings
	}
	for i := range d.Experience {
		for j := range d.Experience[i].Bullets {
			d.Experience[i].Bullets[j].Warnings = byID[d.Experience[i].Bullets[j].ID]
		}
	}
	for i := range d.Projects {
		for j := range d.Projects[i].Bullets {
			d.Projects[i].Bullets[j].Warnings = byID[d.Projects[i].Bullets[j].ID]
		}
	}
}

func (s *Server) compileDraftArtifact(ctx context.Context, appID, docID int64, master *profile.Profile, store *personal.Store, d *DraftPayload) (relTex, relPDF, contentHash string, err error) {
	relDir := fmt.Sprintf("app_%d", appID)
	baseName := fmt.Sprintf("draft_%d", docID)
	relTex = filepath.ToSlash(filepath.Join(relDir, baseName+".tex"))
	relPDF = filepath.ToSlash(filepath.Join(relDir, baseName+".pdf"))

	absTex := filepath.Join(s.cfg.DraftsDir, filepath.FromSlash(relTex))
	if err := os.MkdirAll(filepath.Dir(absTex), 0o755); err != nil {
		return "", "", "", fmt.Errorf("create draft directory: %w", err)
	}

	selectedProfile := tailor.ApplySelection(master, d.toTailorResponse())

	// Always render and persist the .tex file so the draft stays inspectable even if latexmk fails.
	texText, err := resume.Render(selectedProfile, s.cfg.TemplatePath, store)
	if err != nil {
		return relTex, "", "", err
	}
	if err := os.WriteFile(absTex, []byte(texText), 0o644); err != nil {
		return relTex, "", "", fmt.Errorf("write tex file: %w", err)
	}

	sum := sha256.Sum256([]byte(texText))
	contentHash = hex.EncodeToString(sum[:])

	compileRes, compileErr := resume.CompileWithPageLimit(ctx, selectedProfile, s.cfg.TemplatePath, store, absTex, resume.DefaultMaxPagePasses)
	if compileErr != nil {
		d.CompileError = compileErr.Error()
		d.Pages = 0
		d.PageWarning = ""
		return relTex, "", contentHash, nil
	}

	d.CompileError = ""
	d.Pages = compileRes.Pages
	d.MaxPages = compileRes.MaxPages
	d.DroppedIDs = compileRes.DroppedIDs
	d.PageWarning = compileRes.Warning

	if finalPDF, readErr := os.ReadFile(compileRes.PDFPath); readErr == nil {
		pdfSum := sha256.Sum256(finalPDF)
		contentHash = hex.EncodeToString(pdfSum[:])
	}
	return relTex, relPDF, contentHash, nil
}

func marshalDraft(d DraftPayload) (string, error) {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalDraft(raw string) (DraftPayload, error) {
	var d DraftPayload
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "{}" {
		return d, nil
	}
	err := json.Unmarshal([]byte(raw), &d)
	return d, err
}

func (s *Server) safeDraftAbsPath(relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", fmt.Errorf("empty draft path")
	}
	baseAbs, err := filepath.Abs(s.cfg.DraftsDir)
	if err != nil {
		return "", err
	}
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return "", fmt.Errorf("invalid relative path")
	}
	targetAbs := filepath.Join(baseAbs, cleanRel)
	relCheck, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", fmt.Errorf("path escapes drafts directory")
	}
	return targetAbs, nil
}

func (s *Server) setDraftFileMode(relPaths []string, mode os.FileMode) {
	for _, rel := range relPaths {
		if strings.TrimSpace(rel) == "" {
			continue
		}
		abs, err := s.safeDraftAbsPath(rel)
		if err != nil {
			continue
		}
		if _, err := os.Stat(abs); err == nil {
			_ = os.Chmod(abs, mode)
		}
	}
}
