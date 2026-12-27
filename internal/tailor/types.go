package tailor

import (
	"context"
	"strings"

	"job-tracker/internal/profile"
)

// Provider abstracts the LLM backend used to select profile IDs and rewrite bullets.
type Provider interface {
	// Tailor selects relevant profile items and proposes rewritten bullets for req.
	// It returns the structured response, the model identifier used, and any transport or decode error.
	Tailor(ctx context.Context, req PromptRequest) (TailorResponse, string, error)
}

// PromptRequest contains the PII-redacted inputs sent to a tailoring provider.
type PromptRequest struct {
	// JDText is the sanitized job description text.
	JDText string `json:"jd_text"`
	// Profile is the sanitized master profile (no personal contact fields).
	Profile *profile.Profile `json:"profile"`
	// MaxPages is the target page budget for the compiled resume.
	MaxPages int `json:"max_pages"`
	// BannedWords lists stylistic words the model should avoid in rewritten bullets.
	BannedWords []string `json:"banned_words"`
}

// TailorResponse represents the structured JSON output returned by the model.
type TailorResponse struct {
	// Summary is an optional rewritten summary line used only when enabled in the master profile.
	Summary string `json:"summary,omitempty"`
	// SelectedEducationIDs lists IDs of education entries to include.
	SelectedEducationIDs []string `json:"selected_education_ids"`
	// SelectedSkillIDs lists IDs of skill groups to include.
	SelectedSkillIDs []string `json:"selected_skill_ids"`
	// SelectedExperience lists selected experience entries and their rewritten bullets.
	SelectedExperience []SelectedItem `json:"selected_experience"`
	// SelectedProjects lists selected project entries and their rewritten bullets.
	SelectedProjects []SelectedItem `json:"selected_projects"`
	// SelectedAchievementIDs lists IDs of achievement entries to include.
	SelectedAchievementIDs []string `json:"selected_achievement_ids"`
	// Notes holds optional concise rationale lines for review.
	Notes []string `json:"notes,omitempty"`
}

// SelectedItem binds a master profile entry ID to its selected and rewritten bullets.
type SelectedItem struct {
	// ID is the unique identifier of the experience or project entry in the master profile.
	ID string `json:"id"`
	// Bullets lists selected bullet rewrites belonging to this entry.
	Bullets []TailoredBullet `json:"bullets"`
}

// TailoredBullet holds a rewritten bullet anchored to an existing master profile bullet ID.
type TailoredBullet struct {
	// ID is the unique identifier of the original bullet in the master profile.
	ID string `json:"id"`
	// Spans contains ordered text segments with optional bold flags for safe LaTeX rendering.
	Spans []profile.TextSpan `json:"spans"`
}

// PlainText joins all span text segments into a single plain-text string.
func (b TailoredBullet) PlainText() string {
	var out strings.Builder
	for _, sp := range b.Spans {
		out.WriteString(sp.Text)
	}
	return strings.TrimSpace(out.String())
}

// WarningCode categorizes a non-blocking validation finding produced during tailoring.
type WarningCode string

const (
	// WarningUnknownID indicates the model referenced an ID not present in the master profile.
	WarningUnknownID WarningCode = "unknown_id"
	// WarningUnverifiedNumber indicates a numeric metric appeared in a rewrite without matching the original bullet.
	WarningUnverifiedNumber WarningCode = "unverified_number"
	// WarningUnverifiedTool indicates a technical term or tool appeared in a rewrite without matching the original bullet.
	WarningUnverifiedTool WarningCode = "unverified_tool"
	// WarningBannedWord indicates a rewrite contains a word from the banned stylistic list.
	WarningBannedWord WarningCode = "banned_word"
	// WarningEmptyBullet indicates a rewritten bullet produced empty text.
	WarningEmptyBullet WarningCode = "empty_bullet"
)

// Warning describes a single non-blocking review finding attached to a diff entry or draft.
type Warning struct {
	// Code identifies the category of warning.
	Code WarningCode `json:"code"`
	// ItemID is the related bullet or entry identifier, if applicable.
	ItemID string `json:"item_id,omitempty"`
	// Token is the specific word, number, or identifier that triggered the warning.
	Token string `json:"token,omitempty"`
	// Message provides a plain-English explanation suitable for display in the review UI.
	Message string `json:"message"`
}

// DiffEntry pairs an original master bullet with its tailored rewrite and associated warnings.
type DiffEntry struct {
	// ID is the master profile bullet ID.
	ID string `json:"id"`
	// Section identifies the parent section (experience or projects).
	Section string `json:"section"`
	// ParentID is the parent experience or project ID.
	ParentID string `json:"parent_id"`
	// Original is the unmodified text from the master YAML profile.
	Original string `json:"original"`
	// Rewritten is the plain-text rewrite proposed by the model.
	Rewritten string `json:"rewritten"`
	// Spans holds the structured bold spans used for rendering.
	Spans []profile.TextSpan `json:"spans"`
	// Warnings lists non-blocking validation issues detected for this bullet.
	Warnings []Warning `json:"warnings,omitempty"`
}

// TailorResult bundles the full output of a single tailoring run for review, persistence, and rendering.
type TailorResult struct {
	// Model identifies the provider model that generated Response.
	Model string `json:"model"`
	// PromptRedactions counts PII replacements applied before sending text to the model.
	PromptRedactions int `json:"prompt_redactions"`
	// Response is the raw structured output returned by the provider.
	Response TailorResponse `json:"response"`
	// Diffs holds side-by-side comparisons between original bullets and proposed rewrites.
	Diffs []DiffEntry `json:"diffs"`
	// Warnings holds all non-blocking validation warnings across the tailored draft.
	Warnings []Warning `json:"warnings,omitempty"`
	// Profile is the filtered, span-annotated copy of the master profile ready for rendering.
	Profile *profile.Profile `json:"-"`
}
