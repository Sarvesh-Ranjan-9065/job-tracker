package tailor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultOpenAIBaseURL is the default base URL for OpenAI-compatible chat completions endpoints.
	DefaultOpenAIBaseURL = "https://api.openai.com/v1"
	// DefaultOpenAIModel is the default model identifier used when LLM_MODEL is unset for OpenAI-compatible providers.
	DefaultOpenAIModel = "gpt-4o-mini"
)

// OpenAICompatProvider implements Provider for any OpenAI-compatible /chat/completions API,
// including OpenAI, OpenRouter, Groq, DeepSeek, Ollama, and LM Studio.
type OpenAICompatProvider struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewOpenAICompatProvider constructs an OpenAICompatProvider.
// For local servers such as Ollama, apiKey may be empty. If baseURL or model are empty,
// DefaultOpenAIBaseURL and DefaultOpenAIModel are used.
func NewOpenAICompatProvider(baseURL, apiKey, model string) (*OpenAICompatProvider, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultOpenAIBaseURL
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = DefaultOpenAIModel
	}
	return &OpenAICompatProvider{
		baseURL: baseURL,
		apiKey:  strings.TrimSpace(apiKey),
		model:   model,
		httpClient: &http.Client{
			Timeout: 90 * time.Second,
		},
	}, nil
}

// Tailor sends a redacted PromptRequest to the configured chat completions endpoint
// and decodes the JSON TailorResponse payload.
func (o *OpenAICompatProvider) Tailor(ctx context.Context, req PromptRequest) (TailorResponse, string, error) {
	promptBytes, err := json.MarshalIndent(req, "", "  ")
	if err != nil {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: marshal prompt: %w", err)
	}

	userPrompt := "Tailor the resume profile to the job description below. Return strictly valid JSON with keys " +
		"summary, selected_education_ids, selected_skill_ids, selected_experience, selected_projects, " +
		"selected_achievement_ids, and notes.\n\n" + string(promptBytes)

	payload := openAIChatRequest{
		Model:       o.model,
		Temperature: 0.2,
		ResponseFormat: &openAIResponseFormat{
			Type: "json_object",
		},
		Messages: []openAIChatMessage{
			{Role: "system", Content: geminiSystemInstruction},
			{Role: "user", Content: userPrompt},
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: marshal openai request: %w", err)
	}

	endpoint := o.baseURL + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: build openai request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if o.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+o.apiKey)
	}

	resp, err := o.httpClient.Do(httpReq)
	if err != nil {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: openai-compat request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: read openai-compat response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: openai-compat returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed openAIChatResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: decode openai-compat envelope: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: openai-compat returned no choices")
	}

	rawJSON := extractJSONObject(parsed.Choices[0].Message.Content)
	var out TailorResponse
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return TailorResponse{}, o.model, fmt.Errorf("tailor: decode tailored JSON: %w", err)
	}
	return out, o.model, nil
}

// extractJSONObject strips optional Markdown code fences around a JSON object.
func extractJSONObject(s string) string {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "```") {
		if idx := strings.IndexByte(trimmed, '\n'); idx != -1 {
			trimmed = trimmed[idx+1:]
		}
		trimmed = strings.TrimSuffix(strings.TrimSpace(trimmed), "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	return trimmed
}

type openAIChatRequest struct {
	Model          string                `json:"model"`
	Temperature    float64               `json:"temperature"`
	ResponseFormat *openAIResponseFormat `json:"response_format,omitempty"`
	Messages       []openAIChatMessage   `json:"messages"`
}

type openAIResponseFormat struct {
	Type string `json:"type"`
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message openAIChatMessage `json:"message"`
	} `json:"choices"`
}
