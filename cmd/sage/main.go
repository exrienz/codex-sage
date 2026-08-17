package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/sage-ai/sage/internal/api"
	"github.com/sage-ai/sage/internal/config"
	"github.com/sage-ai/sage/internal/llm"
	"github.com/sage-ai/sage/internal/orchestrator"
	"github.com/sage-ai/sage/internal/store"
)

func main() {
	// Load .env file if present
	loadDotEnv()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Configuration error: %v", err)
	}

	// Ensure DB directory exists
	if dir := filepath.Dir(cfg.DBPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			log.Fatalf("Cannot create DB directory: %v", err)
		}
	}

	// Initialize store
	s, err := store.New(cfg.DBPath)
	if err != nil {
		log.Fatalf("Database error: %v", err)
	}
	defer s.Close()

	// Initialize LLM provider pool
	pool := llm.NewProviderPool(cfg)

	// Initialize orchestrator
	orch := orchestrator.New(pool, cfg, s)

	// Initialize API server
	server := api.NewServer(s, orch, cfg)

	addr := ":" + cfg.Port
	log.Printf("Sage starting on http://localhost:%s", cfg.Port)
	log.Printf("Configured %d LLM provider(s):", len(cfg.Providers))
	for _, p := range cfg.Providers {
		log.Printf("  [%d] %s/%s → %s", p.Index, p.Name, p.Model, p.BaseURL)
	}

	if err := http.ListenAndServe(addr, server.Routes()); err != nil {
		log.Fatalf("Server error: %v", err)
	}
}

// loadDotEnv loads .env file if it exists (simple parser, no dependency).
func loadDotEnv() {
	data, err := os.ReadFile(".env")
	if err != nil {
		return
	}
	lines := splitLines(string(data))
	for _, line := range lines {
		line = trimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		idx := indexOf(line, '=')
		if idx < 0 {
			continue
		}
		key := trimSpace(line[:idx])
		val := trimSpace(line[idx+1:])
		// Strip surrounding quotes
		if len(val) >= 2 && (val[0] == '"' && val[len(val)-1] == '"') {
			val = val[1 : len(val)-1]
		}
		if os.Getenv(key) == "" {
			os.Setenv(key, val)
		}
	}
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i, c := range s {
		if c == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func indexOf(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func init() {
	// Suppress fmt unused warning if we refactor later
	_ = fmt.Sprintf
}