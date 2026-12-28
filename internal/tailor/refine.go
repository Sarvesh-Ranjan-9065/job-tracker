package tailor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"job-tracker/internal/profile"
)

const refineSystemInstruction = `You are a conservative resume bullet refinement assistant handling a single one-shot edit request.
Follow every rule strictly:
1. Return rewrites only for the provided target bullet IDs. Never invent new IDs.
2. Stay factually faithful to each bullet's original text: never exaggerate responsibility verbs (for example, do not turn "helped build" into "led"), and never add numbers, metrics, tools, or technologies absent from the original bullet.
3. Follow the user's instruction concisely (for example, shortening or tailoring emphasis to the job description).
4. Keep bold/italic spans sparse for human skimming. Return plain text in each span without LaTeX commands.
5. Avoid the provided banned words and generic filler phrases.
6. Return strictly valid JSON matching the response schema.`

// Refiner performs a stateless, single-shot rewrite on selected bullets without storing chat history.
type Refiner interface {
	// Refine returns proposed bullet rewrites for req, the model name used, and any transport or decode error.
	Refine(ctx context.Context, req RefineRequest) (RefineResponse, string, error)
}

// RefineTarget pairs a bullet ID with its unmodified master text and current draft text.
type RefineTarget struct {
	ID       string `json:"id"`
	Original string `json:"original"`
	Current  string `json:"current"`
}

// RefineRequest holds the PII-redacted inputs for a single stateless AI refinement request.
type RefineRequest struct {
	JDText      string         `json:"jd_text"`
	Instruction string         `json:"instruction"`
	Targets     []RefineTarget `json:"targets"`
	BannedWords []string       `json:"banned_words"`
}

// RefineResponse holds proposed bullet rewrites returned by a single refinement call.
type RefineResponse struct {
	Rewrites []TailoredBullet `json:"rewrites"`
	Notes    []string         `json:"notes,omitempty"`
}

// RefineValidation pairs a single refined bullet rewrite with non-blocking validation warnings.
type RefineValidation struct {
	ID       string             `json:"id"`
	Original string             `json:"original"`
	Current  string             `json:"current"`
	Text     string             `json:"text"`
	Spans    []profile.TextSpan `json:"spans,omitempty"`
	Warnings []Warning          `json:"warnings,omitempty"`
}

// PrepareRefineRequest redacts PII from jdText, instruction, and targets before sending them to a model.
func PrepareRefineRequest(jdText, instruction string, targets []RefineTarget, extraTerms ...string) RefineRequest {
	redactedTargets := make([]RefineTarget, len(targets))
	for i, t := range targets {
		redactedTargets[i] = RefineTarget{
			ID:       t.ID,
			Original: RedactPII(t.Original, extraTerms...).Text,
			Current:  RedactPII(t.Current, extraTerms...).Text,
		}
	}
	return RefineRequest{
		JDText:      RedactPII(jdText, extraTerms...).Text,
		Instruction: RedactPII(instruction, extraTerms...).Text,
		Targets:     redactedTargets,
		BannedWords: append([]string(nil), DefaultBannedWords...),
	}
}

// ValidateRefineResponse validates each returned rewrite against its original master bullet
// without blocking or modifying the suggestion.
func ValidateRefineResponse(master *profile.Profile, targets []RefineTarget, resp RefineResponse) []RefineValidation {
	targetByID := make(map[string]RefineTarget, len(targets))
	for _, t := range targets {
		targetByID[t.ID] = t
	}
	synonyms := make(map[string]string, len(DefaultSynonyms))
	for k, v := range DefaultSynonyms {
		synonyms[strings.ToLower(k)] = strings.ToLower(v)
	}
	var knownTools map[string]struct{}
	if master != nil {
		knownTools = buildKnownTools(master, synonyms)
	} else {
		knownTools = make(map[string]struct{})
	}

	out := make([]RefineValidation, 0, len(resp.Rewrites))
	for _, rw := range resp.Rewrites {
		target, ok := targetByID[rw.ID]
		if !ok {
			out = append(out, RefineValidation{
				ID:   rw.ID,
				Text: rw.PlainText(),
				Warnings: []Warning{{
					Code:    WarningUnknownID,
					ItemID:  rw.ID,
					Token:   rw.ID,
					Message: fmt.Sprintf("unknown target bullet id %q", rw.ID),
				}},
			})
			continue
		}
		plain := rw.PlainText()
		warnings := validateBulletText(rw.ID, target.Original, plain, DefaultBannedWords, synonyms, knownTools)
		out = append(out, RefineValidation{
			ID:       rw.ID,
			Original: target.Original,
			Current:  target.Current,
			Text:     plain,
			Spans:    append([]profile.TextSpan(nil), rw.Spans...),
			Warnings: warnings,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
}

// Refine executes a stateless one-shot bullet rewrite via the Gemini REST API.
func (g *GeminiProvider) Refine(ctx context.Context, req RefineRequest) (RefineResponse, string, error) {
	promptBytes, err := json.MarshalIndent(req, "", "  ")
	if err != nil {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: marshal refine prompt: %w", err)
	}

	payload := geminiRequest{
		SystemInstruction: &geminiContent{
			Parts: []geminiPart{{Text: refineSystemInstruction}},
		},
		Contents: []geminiContent{
			{
				Role: "user",
				Parts: []geminiPart{
					{Text: "Apply the one-shot instruction to the target bullets below. Output JSON only.\n\n" + string(promptBytes)},
				},
			},
		},
		GenerationConfig: geminiGenerationConfig{
			Temperature:      0.2,
			ResponseMIMEType: "application/json",
			ResponseSchema:   geminiRefineSchema(),
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: marshal gemini refine request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/models/%s:generateContent", strings.TrimRight(g.baseURL, "/"), g.model)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: build gemini refine request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", g.apiKey)

	resp, err := g.httpClient.Do(httpReq)
	if err != nil {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: gemini refine request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: read gemini refine response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: gemini returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed geminiResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: decode gemini envelope: %w", err)
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: gemini returned no candidates")
	}

	var out RefineResponse
	if err := json.Unmarshal([]byte(parsed.Candidates[0].Content.Parts[0].Text), &out); err != nil {
		return RefineResponse{}, g.model, fmt.Errorf("tailor: decode refine JSON: %w", err)
	}
	return out, g.model, nil
}

// Refine executes a stateless one-shot bullet rewrite via an OpenAI-compatible endpoint.
func (o *OpenAICompatProvider) Refine(ctx context.Context, req RefineRequest) (RefineResponse, string, error) {
	promptBytes, err := json.MarshalIndent(req, "", "  ")
	if err != nil {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: marshal refine prompt: %w", err)
	}

	userPrompt := "Apply the one-shot instruction to the target bullets below. Return strictly valid JSON with keys rewrites (array of {id, spans: [{text, bold}]}) and notes (optional array of strings).\n\n" + string(promptBytes)
	payload := openAIChatRequest{
		Model:       o.model,
		Temperature: 0.2,
		ResponseFormat: &openAIResponseFormat{
			Type: "json_object",
		},
		Messages: []openAIChatMessage{
			{Role: "system", Content: refineSystemInstruction},
			{Role: "user", Content: userPrompt},
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: marshal openai refine request: %w", err)
	}

	endpoint := o.baseURL + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: build openai refine request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if o.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+o.apiKey)
	}

	resp, err := o.httpClient.Do(httpReq)
	if err != nil {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: openai-compat refine request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: read openai-compat refine response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: openai-compat returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed openAIChatResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: decode openai-compat envelope: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: openai-compat returned no choices")
	}

	rawJSON := extractJSONObject(parsed.Choices[0].Message.Content)
	var out RefineResponse
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return RefineResponse{}, o.model, fmt.Errorf("tailor: decode refine JSON: %w", err)
	}
	return out, o.model, nil
}

func geminiRefineSchema() map[string]any {
	spanSchema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"text": map[string]any{"type": "STRING"},
			"bold": map[string]any{"type": "BOOLEAN"},
		},
		"required": []string{"text"},
	}
	bulletSchema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"id":    map[string]any{"type": "STRING"},
			"spans": map[string]any{"type": "ARRAY", "items": spanSchema},
		},
		"required": []string{"id", "spans"},
	}
	return map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"rewrites": map[string]any{"type": "ARRAY", "items": bulletSchema},
			"notes":    map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
		},
		"required": []string{"rewrites"},
	}
}
