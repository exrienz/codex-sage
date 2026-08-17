package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ProviderConfig holds connection details for a single LLM provider.
type ProviderConfig struct {
	Index    int
	Name     string // e.g. "openai"
	Model    string
	APIKey   string
	BaseURL  string
}

// Config is the global application configuration loaded from .env / environment.
type Config struct {
	Port           string
	AppEnv         string
	DBPath         string
	Providers      []ProviderConfig
	JudgeProvider  int
	SynthProvider  int

	MaxExperts            int
	MaxDiscussionRounds  int
	MaxTokensPerRequest  int
	RequestTimeoutSec    int
	LLMRetryLimit        int
	MaxTotalLLMCalls     int
	MinExperts           int
}

// Load reads configuration from the environment.
func Load() (*Config, error) {
	cfg := &Config{
		Port:                getenv("PORT", "8080"),
		AppEnv:             getenv("APP_ENV", "development"),
		DBPath:             getenv("DB_PATH", "./data/sage.db"),
		JudgeProvider:      getenvInt("JUDGE_PROVIDER", 1),
		SynthProvider:      getenvInt("SYNTHESIS_PROVIDER", 1),
		MaxExperts:          getenvInt("MAX_EXPERTS", 7),
		MaxDiscussionRounds: getenvInt("MAX_DISCUSSION_ROUNDS", 2),
		MaxTokensPerRequest: getenvInt("MAX_TOKENS_PER_REQUEST", 4096),
		RequestTimeoutSec:  getenvInt("REQUEST_TIMEOUT_SECONDS", 120),
		LLMRetryLimit:       getenvInt("LLM_RETRY_LIMIT", 3),
		MaxTotalLLMCalls:    getenvInt("MAX_TOTAL_LLM_CALLS", 50),
		MinExperts:          getenvInt("MIN_EXPERTS", 3),
	}

	// Load providers 1..N
	for i := 1; ; i++ {
		name := getenv(fmt.Sprintf("LLM_PROVIDER_%d", i), "")
		if name == "" {
			break
		}
		model := getenv(fmt.Sprintf("LLM_MODEL_%d", i), "")
		apiKey := getenv(fmt.Sprintf("LLM_API_KEY_%d", i), "")
		baseURL := getenv(fmt.Sprintf("LLM_BASE_URL_%d", i), "https://api.openai.com/v1")
		if model == "" {
			return nil, fmt.Errorf("LLM_MODEL_%d is required when LLM_PROVIDER_%d is set", i, i)
		}
		cfg.Providers = append(cfg.Providers, ProviderConfig{
			Index:   i,
			Name:    name,
			Model:   model,
			APIKey:  apiKey,
			BaseURL: baseURL,
		})
	}

	if len(cfg.Providers) == 0 {
		return nil, fmt.Errorf("no LLM providers configured: set at least LLM_PROVIDER_1 and LLM_MODEL_1")
	}

	// Validate provider indices
	if cfg.JudgeProvider < 1 || cfg.JudgeProvider > len(cfg.Providers) {
		cfg.JudgeProvider = 1
	}
	if cfg.SynthProvider < 1 || cfg.SynthProvider > len(cfg.Providers) {
		cfg.SynthProvider = 1
	}

	if cfg.MaxExperts > 7 {
		cfg.MaxExperts = 7
	}

	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}