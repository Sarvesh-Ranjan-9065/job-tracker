package tailor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"job-tracker/internal/profile"
)

// Engine coordinates PII redaction, model tailoring, non-blocking validation, and selection application.
type Engine struct {
	provider        Provider
	validateOptions ValidateOptions
	redactTerms     []string
}

// NewEngine constructs an Engine backed by provider.
func NewEngine(provider Provider, opts ValidateOptions, redactTerms ...string) *Engine {
	return &Engine{
		provider:        provider,
		validateOptions: opts,
		redactTerms:     redactTerms,
	}
}

// PrepareRequest builds the PII-redacted PromptRequest without calling any external provider.
// It returns the request and the total number of PII redactions performed.
func (e *Engine) PrepareRequest(master *profile.Profile, jdText string) (PromptRequest, int, error) {
	if master == nil {
		return PromptRequest{}, 0, fmt.Errorf("tailor: nil master profile")
	}

	jdRedacted := RedactPII(jdText, e.redactTerms...)
	profileRedacted, profCount := RedactProfile(master, e.redactTerms...)

	banned := e.validateOptions.BannedWords
	if len(banned) == 0 {
		banned = DefaultBannedWords
	}

	maxPages := master.Rules.MaxPages
	if maxPages < 1 {
		maxPages = 1
	}

	return PromptRequest{
		JDText:      jdRedacted.Text,
		Profile:     profileRedacted,
		MaxPages:    maxPages,
		BannedWords: append([]string(nil), banned...),
	}, jdRedacted.Count + profCount, nil
}

// Run executes the full tailoring pipeline: redact inputs, call the provider, validate non-blockingly,
// and build a tailored profile copy ready for side-by-side review and LaTeX compilation.
func (e *Engine) Run(ctx context.Context, master *profile.Profile, jdText string) (*TailorResult, error) {
	if e.provider == nil {
		return nil, fmt.Errorf("tailor: nil provider")
	}

	req, redactions, err := e.PrepareRequest(master, jdText)
	if err != nil {
		return nil, err
	}

	resp, model, err := e.provider.Tailor(ctx, req)
	if err != nil {
		return nil, err
	}

	diffs, warnings := Validate(master, resp, e.validateOptions)
	tailoredProfile := ApplySelection(master, resp)

	return &TailorResult{
		Model:            model,
		PromptRedactions: redactions,
		Response:         resp,
		Diffs:            diffs,
		Warnings:         warnings,
		Profile:          tailoredProfile,
	}, nil
}

// SaveSnapshot writes a JSON snapshot of result to path so drafts remain auditable and re-editable.
func SaveSnapshot(path string, result *TailorResult) error {
	if result == nil {
		return fmt.Errorf("tailor: nil result")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("tailor: create snapshot dir: %w", err)
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Errorf("tailor: marshal snapshot: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("tailor: write snapshot %s: %w", path, err)
	}
	return nil
}
