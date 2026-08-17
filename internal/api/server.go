package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sage-ai/sage/internal/models"
	"github.com/sage-ai/sage/internal/orchestrator"
	"github.com/sage-ai/sage/internal/store"
	"github.com/sage-ai/sage/internal/config"
)

type Server struct {
	store   *store.Store
	orch   *orchestrator.Orchestrator
	cfg    *config.Config
}

func NewServer(s *store.Store, orch *orchestrator.Orchestrator, cfg *config.Config) *Server {
	return &Server{store: s, orch: orch, cfg: cfg}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/conversations", s.handleConversations)
	mux.HandleFunc("/api/conversations/", s.handleConversation)
	mux.HandleFunc("/api/ask", s.handleAsk)
	mux.HandleFunc("/api/health", s.handleHealth)

	// Serve embedded frontend
	mux.HandleFunc("/", s.handleFrontend)

	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"status":  "ok",
		"version": "1.0.0",
	})
}

// POST /api/conversations → create new conversation
// GET /api/conversations → list conversations
func (s *Server) handleConversations(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		conv := &models.Conversation{
			ID:        uuid.NewString(),
			Title:     "New Conversation",
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := s.store.CreateConversation(conv); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusCreated, conv)

	case http.MethodGet:
		convs, err := s.store.ListConversations()
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"conversations": convs})

	default:
		s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// GET /api/conversations/{id} → get conversation with messages
// DELETE /api/conversations/{id} → delete conversation
func (s *Server) handleConversation(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/conversations/")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "conversation ID required")
		return
	}

	switch r.Method {
	case http.MethodGet:
		conv, err := s.store.GetConversation(id)
		if err != nil {
			s.writeError(w, http.StatusNotFound, "conversation not found")
			return
		}
		messages, err := s.store.ListMessages(id)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{
			"conversation": conv,
			"messages":      messages,
		})

	case http.MethodDelete:
		if err := s.store.DeleteConversation(id); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})

	default:
		s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// POST /api/ask → ask a question with SSE streaming
func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		ConversationID string `json:"conversation_id"`
		Question       string `json:"question"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.Question) == "" {
		s.writeError(w, http.StatusBadRequest, "question is required")
		return
	}

	// Create or get conversation
	convID := req.ConversationID
	if convID == "" {
		convID = uuid.NewString()
		conv := &models.Conversation{
			ID:        convID,
			Title:     truncateTitle(req.Question, 50),
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := s.store.CreateConversation(conv); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		if _, err := s.store.GetConversation(convID); err != nil {
			s.writeError(w, http.StatusNotFound, "conversation not found")
			return
		}
	}

	// Get conversation history for context
	history, _ := s.store.ListMessages(convID)

	// Create message record
	msgID := uuid.NewString()
	msg := &models.Message{
		ID:             msgID,
		ConversationID: convID,
		Question:       req.Question,
		Answer:         "",
		CreatedAt:      time.Now(),
	}
	if err := s.store.CreateMessage(msg); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Set up SSE
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	// Send initial event with conversation/message IDs
	s.writeSSE(w, "start", map[string]any{
		"conversation_id": convID,
		"message_id":      msgID,
	})
	flusher.Flush()

	// Run orchestration with progress streaming
	progressCh := make(chan orchestrator.ProgressEvent, 100)
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(s.cfg.RequestTimeoutSec*5)*time.Second)
	defer cancel()

	go func() {
		defer close(progressCh)
		answer, err := s.orch.Run(ctx, req.Question, msgID, history, progressCh)
		if err != nil {
			progressCh <- orchestrator.ProgressEvent{Stage: "error", Message: err.Error()}
			return
		}
		// Save the answer
		_ = s.store.UpdateMessageAnswer(msgID, answer)
		_ = s.store.TouchConversation(convID)
		// Send the final answer
		progressCh <- orchestrator.ProgressEvent{Stage: "answer", Message: answer}
	}()

	// Stream progress events
	for evt := range progressCh {
		s.writeSSE(w, evt.Stage, map[string]any{
			"message": evt.Message,
			"expert":  evt.Expert,
		})
		flusher.Flush()
	}

	// Send final event
	s.writeSSE(w, "complete", map[string]any{
		"conversation_id": convID,
		"message_id":      msgID,
	})
	flusher.Flush()
}

func (s *Server) handleFrontend(w http.ResponseWriter, r *http.Request) {
	// Don't serve index.html for API routes
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}

	content, err := frontendFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "frontend not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(content)
}

// --- Helpers ---

func (s *Server) writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func (s *Server) writeError(w http.ResponseWriter, status int, msg string) {
	s.writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) writeSSE(w http.ResponseWriter, event string, data any) {
	payload, _ := json.Marshal(data)
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload)
}

func truncateTitle(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}