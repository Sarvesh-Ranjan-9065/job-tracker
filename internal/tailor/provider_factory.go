package tailor

import (
	"fmt"
	"os"
	"strings"
)

// NewProviderFromEnv builds a Provider from environment variables.
//
// Supported configurations:
//   - LLM_PROVIDER=gemini (or unset when GEMINI_API_KEY is present): uses GeminiProvider
//     with LLM_API_KEY/GEMINI_API_KEY and LLM_MODEL/GEMINI_MODEL.
//   - LLM_PROVIDER=openai or openai_compat: uses OpenAICompatProvider with LLM_BASE_URL,
//     LLM_API_KEY/OPENAI_API_KEY, and LLM_MODEL. Suitable for OpenAI, OpenRouter, Groq,
//     DeepSeek, Ollama, and LM Studio.
func NewProviderFromEnv() (Provider, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("LLM_PROVIDER")))
	apiKey := strings.TrimSpace(os.Getenv("LLM_API_KEY"))
	model := strings.TrimSpace(os.Getenv("LLM_MODEL"))
	baseURL := strings.TrimSpace(os.Getenv("LLM_BASE_URL"))

	switch provider {
	case "", "gemini":
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
		}
		if model == "" {
			model = strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
		}
		if apiKey == "" && provider == "" && (baseURL != "" || os.Getenv("OPENAI_API_KEY") != "") {
			return newOpenAIFromEnv(baseURL, os.Getenv("OPENAI_API_KEY"), model)
		}
		return NewGeminiProvider(apiKey, model)

	case "openai", "openai_compat", "openai-compat", "openrouter", "groq", "ollama":
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
		}
		if baseURL == "" {
			switch provider {
			case "openrouter":
				baseURL = "https://openrouter.ai/api/v1"
			case "groq":
				baseURL = "https://api.groq.com/openai/v1"
			case "ollama":
				baseURL = "http://127.0.0.1:11434/v1"
			}
		}
		return newOpenAIFromEnv(baseURL, apiKey, model)

	default:
		return nil, fmt.Errorf("tailor: unsupported LLM_PROVIDER %q (use gemini, openai, openai_compat, openrouter, groq, or ollama)", provider)
	}
}

func newOpenAIFromEnv(baseURL, apiKey, model string) (*OpenAICompatProvider, error) {
	if strings.TrimSpace(apiKey) == "" && !isLocalURL(baseURL) {
		return nil, fmt.Errorf("tailor: api key required for remote openai-compatible endpoint %s (set LLM_API_KEY or OPENAI_API_KEY)", baseURL)
	}
	return NewOpenAICompatProvider(baseURL, apiKey, model)
}

func isLocalURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://127.0.0.1") || strings.HasPrefix(lower, "http://localhost")
}
