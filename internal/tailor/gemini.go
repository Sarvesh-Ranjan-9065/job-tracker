package tailor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// DefaultGeminiModel is the default model identifier used when GEMINI_MODEL is unset.
	DefaultGeminiModel = "gemini-3.5-flash-lite"

	defaultGeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"
)

const geminiSystemInstruction = `You are a conservative resume tailoring assistant.
Follow every rule strictly:
1. Select only IDs that appear in the provided master profile JSON. Never invent roles, companies, degrees, projects, or IDs.
2. Anchor every rewritten bullet to its original bullet ID.
3. Stay factually faithful: never exaggerate responsibility verbs (for example, do not turn "helped build" into "led"), and never add numbers, metrics, tools, or technologies that are absent from the original bullet.
4. Keep bold spans sparse (at most 1 to 3 short technical phrases per bullet) for human skimming. Return plain text in each span without LaTeX commands.
5. Avoid the provided banned words and generic filler phrases.
6. Respect the requested max_pages budget by prioritizing the most relevant entries and bullets for the job description.
7. Return strictly valid JSON matching the response schema.`

// GeminiProvider implements Provider against the Google Gemini REST API.
type GeminiProvider struct {
	apiKey     string
	model      string
	baseURL    string
	httpClient *http.Client
}

// NewGeminiProvider constructs a GeminiProvider with the given API key and model.
// If model is empty, DefaultGeminiModel is used.
func NewGeminiProvider(apiKey, model string) (*GeminiProvider, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, fmt.Errorf("tailor: gemini api key is empty")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = DefaultGeminiModel
	}
	return &GeminiProvider{
		apiKey:  apiKey,
		model:   model,
		baseURL: defaultGeminiBaseURL,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}, nil
}

// NewGeminiProviderFromEnv constructs a GeminiProvider using GEMINI_API_KEY and optional GEMINI_MODEL.
func NewGeminiProviderFromEnv() (*GeminiProvider, error) {
	return NewGeminiProvider(os.Getenv("GEMINI_API_KEY"), os.Getenv("GEMINI_MODEL"))
}

// Tailor sends a redacted PromptRequest to Gemini and decodes the structured JSON response.
func (g *GeminiProvider) Tailor(ctx context.Context, req PromptRequest) (TailorResponse, string, error) {
	promptBytes, err := json.MarshalIndent(req, "", "  ")
	if err != nil {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: marshal prompt: %w", err)
	}

	payload := geminiRequest{
		SystemInstruction: &geminiContent{
			Parts: []geminiPart{{Text: geminiSystemInstruction}},
		},
		Contents: []geminiContent{
			{
				Role: "user",
				Parts: []geminiPart{
					{Text: "Tailor the resume profile to the job description below. Output JSON only.\n\n" + string(promptBytes)},
				},
			},
		},
		GenerationConfig: geminiGenerationConfig{
			Temperature:      0.2,
			ResponseMIMEType: "application/json",
			ResponseSchema:   geminiResponseSchema(),
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: marshal gemini request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/models/%s:generateContent", strings.TrimRight(g.baseURL, "/"), g.model)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: build gemini request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	// Send the API key in a header so it cannot appear in URLs inside transport error messages.
	httpReq.Header.Set("x-goog-api-key", g.apiKey)

	resp, err := g.httpClient.Do(httpReq)
	if err != nil {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: gemini request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: read gemini response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: gemini returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed geminiResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: decode gemini envelope: %w", err)
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: gemini returned no candidates")
	}

	rawJSON := parsed.Candidates[0].Content.Parts[0].Text
	var out TailorResponse
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return TailorResponse{}, g.model, fmt.Errorf("tailor: decode tailored JSON: %w", err)
	}

	return out, g.model, nil
}

type geminiRequest struct {
	SystemInstruction *geminiContent         `json:"system_instruction,omitempty"`
	Contents          []geminiContent        `json:"contents"`
	GenerationConfig  geminiGenerationConfig `json:"generationConfig"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiGenerationConfig struct {
	Temperature      float64        `json:"temperature"`
	ResponseMIMEType string         `json:"responseMimeType"`
	ResponseSchema   map[string]any `json:"responseSchema"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func geminiResponseSchema() map[string]any {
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

	itemSchema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"id":      map[string]any{"type": "STRING"},
			"bullets": map[string]any{"type": "ARRAY", "items": bulletSchema},
		},
		"required": []string{"id", "bullets"},
	}

	return map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"summary":                  map[string]any{"type": "STRING"},
			"selected_education_ids":   map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
			"selected_skill_ids":       map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
			"selected_experience":      map[string]any{"type": "ARRAY", "items": itemSchema},
			"selected_projects":        map[string]any{"type": "ARRAY", "items": itemSchema},
			"selected_achievement_ids": map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
			"notes":                    map[string]any{"type": "ARRAY", "items": map[string]any{"type": "STRING"}},
		},
		"required": []string{
			"selected_education_ids",
			"selected_skill_ids",
			"selected_experience",
			"selected_projects",
			"selected_achievement_ids",
		},
	}
}
