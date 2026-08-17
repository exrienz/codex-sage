package expert

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sage-ai/sage/internal/config"
	"github.com/sage-ai/sage/internal/llm"
)

// Expert represents a single expert assigned to analyze a question.
type Expert struct {
	Role        string `json:"role"`
	Description string `json:"description"`
	ProviderIdx int    `json:"provider_index"`
}

// selectorPrompt generates the system prompt for expert selection.
func selectorPrompt(maxExperts, minExperts int) string {
	return fmt.Sprintf(`You are an expert panel coordinator. Your task is to analyze a user question and determine which AI expert roles should be assigned to provide the most comprehensive analysis.

Rules:
1. Select between %d and %d experts (never more than %d).
2. For simple questions, fewer experts are appropriate.
3. For complex or multi-faceted questions, use more experts.
4. Always include at least one "Critical Reviewer" or "Skeptic" role to challenge assumptions.
5. Each expert must have a distinct perspective/specialty.

Respond with ONLY a JSON array, no markdown, no explanation. Each element must have "role" and "description" fields.

Examples:
- Security question: ["Security Architect", "Application Security Expert", "Threat Researcher", "Compliance Expert", "Critical Reviewer"]
- Programming question: ["Software Architect", "Senior Developer", "Performance Engineer", "Security Engineer", "Code Reviewer"]
- Simple question: ["General Knowledge Expert", "Critical Reviewer"]`, minExperts, maxExperts, maxExperts)
}

// Select determines which experts to spawn for a given question.
func Select(ctx context.Context, pool *llm.ProviderPool, cfg *config.Config, question string) ([]Expert, error) {
	system := selectorPrompt(cfg.MaxExperts, cfg.MinExperts)

	resp, err := pool.Complete(ctx, 1, system, question, 1024)
	if err != nil {
		return defaultExperts(cfg.MinExperts), nil // graceful fallback
	}

	// Parse the JSON array of role strings
	resp = strings.TrimSpace(resp)
	resp = strings.TrimPrefix(resp, "```json")
	resp = strings.TrimPrefix(resp, "```")
	resp = strings.TrimSuffix(resp, "```")
	resp = strings.TrimSpace(resp)

	var roles []string
	if err := json.Unmarshal([]byte(resp), &roles); err != nil {
		// Try parsing as array of objects
		var expertObjs []struct {
			Role        string `json:"role"`
			Description string `json:"description"`
		}
		if err2 := json.Unmarshal([]byte(resp), &expertObjs); err2 != nil {
			return defaultExperts(cfg.MinExperts), nil
		}
		roles = make([]string, len(expertObjs))
		for i, e := range expertObjs {
			roles[i] = e.Role
		}
	}

	if len(roles) == 0 {
		return defaultExperts(cfg.MinExperts), nil
	}

	if len(roles) > cfg.MaxExperts {
		roles = roles[:cfg.MaxExperts]
	}

	experts := make([]Expert, len(roles))
	for i, role := range roles {
		experts[i] = Expert{
			Role:        role,
			Description: role + " perspective",
			ProviderIdx: assignProvider(i+1, pool.Count()),
		}
	}
	return experts, nil
}

// assignProvider assigns providers in round-robin order across experts.
func assignProvider(expertNum, providerCount int) int {
	return ((expertNum - 1) % providerCount) + 1
}

func defaultExperts(n int) []Expert {
	defaults := []Expert{
		{Role: "Subject Matter Expert", ProviderIdx: 1},
		{Role: "Research Analyst", ProviderIdx: 2},
		{Role: "Critical Reviewer", ProviderIdx: 1},
		{Role: "Fact Checker", ProviderIdx: 2},
		{Role: "Domain Specialist", ProviderIdx: 1},
		{Role: "Skeptic", ProviderIdx: 2},
		{Role: "Final Reviewer", ProviderIdx: 1},
	}
	if n > len(defaults) {
		n = len(defaults)
	}
	return defaults[:n]
}