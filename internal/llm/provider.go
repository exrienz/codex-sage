package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/sage-ai/sage/internal/config"
)

// Message represents a single chat message for the LLM API.
type Message struct {
	Role    string `json:"role"`    // system, user, assistant
	Content string `json:"content"`
}

// CompletionRequest is the OpenAI-compatible chat completion payload.
type CompletionRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature float64   `json:"temperature,omitempty"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
}

// CompletionResponse is a simplified OpenAI chat completion response.
type CompletionResponse struct {
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// Provider is a single LLM backend instance.
type Provider struct {
	Name    string
	Model   string
	APIKey  string
	BaseURL string
	client  *http.Client
}

// ProviderPool manages all configured providers.
type ProviderPool struct {
	providers []*Provider
	timeout   time.Duration
	retries   int
}

// NewProviderPool builds the pool from config.
func NewProviderPool(cfg *config.Config) *ProviderPool {
	pool := &ProviderPool{
		timeout: time.Duration(cfg.RequestTimeoutSec) * time.Second,
		retries: cfg.LLMRetryLimit,
	}
	for _, pc := range cfg.Providers {
		pool.providers = append(pool.providers, &Provider{
			Name:    pc.Name,
			Model:   pc.Model,
			APIKey:  pc.APIKey,
			BaseURL: pc.BaseURL,
			client: &http.Client{
				Timeout: time.Duration(cfg.RequestTimeoutSec) * time.Second,
			},
		})
	}
	return pool
}

// Count returns the number of configured providers.
func (p *ProviderPool) Count() int { return len(p.providers) }

// Get returns a provider by 1-based index.
func (p *ProviderPool) Get(index int) *Provider {
	if index < 1 || index > len(p.providers) {
		return p.providers[0] // fallback to first
	}
	return p.providers[index-1]
}

// Complete sends a chat completion request with retries and fallback.
func (p *ProviderPool) Complete(ctx context.Context, providerIdx int, systemPrompt, userPrompt string, maxTokens int) (string, error) {
	var lastErr error
	// Try the requested provider first, then fall back to others
	indices := p.buildFallbackChain(providerIdx)
	for _, idx := range indices {
		prov := p.providers[idx]
		result, err := prov.completeWithRetries(ctx, systemPrompt, userPrompt, maxTokens, p.retries)
		if err == nil {
			return result, nil
		}
		lastErr = err
	}
	return "", fmt.Errorf("all providers failed: %w", lastErr)
}

// buildFallbackChain returns 0-based indices: requested first, then the rest.
func (p *ProviderPool) buildFallbackChain(providerIdx int) []int {
	zeroIdx := providerIdx - 1
	if zeroIdx < 0 || zeroIdx >= len(p.providers) {
		zeroIdx = 0
	}
	chain := []int{zeroIdx}
	for i := 0; i < len(p.providers); i++ {
		if i != zeroIdx {
			chain = append(chain, i)
		}
	}
	return chain
}

func (prov *Provider) completeWithRetries(ctx context.Context, systemPrompt, userPrompt string, maxTokens, retries int) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		result, err := prov.complete(ctx, systemPrompt, userPrompt, maxTokens)
		if err == nil {
			return result, nil
		}
		lastErr = err
		// Wait with exponential backoff
		if attempt < retries {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
	}
	return "", lastErr
}

func (prov *Provider) complete(ctx context.Context, systemPrompt, userPrompt string, maxTokens int) (string, error) {
	messages := []Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}

	payload := CompletionRequest{
		Model:       prov.Model,
		Messages:    messages,
		Temperature: 0.7,
		MaxTokens:   maxTokens,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	url := prov.BaseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if prov.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+prov.APIKey)
	}

	resp, err := prov.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("request to %s: %w", prov.Name, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s returned status %d: %s", prov.Name, resp.StatusCode, string(respBody))
	}

	var completion CompletionResponse
	if err := json.Unmarshal(respBody, &completion); err != nil {
		return "", fmt.Errorf("unmarshal response: %w", err)
	}

	if len(completion.Choices) == 0 {
		return "", fmt.Errorf("%s returned no choices", prov.Name)
	}

	return completion.Choices[0].Message.Content, nil
}