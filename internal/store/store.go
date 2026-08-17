package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/sage-ai/sage/internal/models"

	_ "github.com/mattn/go-sqlite3"
)

type Store struct {
	db *sql.DB
}

func New(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS conversations (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL
	);
	CREATE TABLE IF NOT EXISTS messages (
		id TEXT PRIMARY KEY,
		conversation_id TEXT NOT NULL,
		question TEXT NOT NULL,
		answer TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		FOREIGN KEY (conversation_id) REFERENCES conversations(id)
	);
	CREATE TABLE IF NOT EXISTS expert_runs (
		id TEXT PRIMARY KEY,
		message_id TEXT NOT NULL,
		role TEXT NOT NULL,
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		analysis TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'pending',
		created_at DATETIME NOT NULL,
		FOREIGN KEY (message_id) REFERENCES messages(id)
	);
	CREATE TABLE IF NOT EXISTS discussion_rounds (
		id TEXT PRIMARY KEY,
		message_id TEXT NOT NULL,
		round INTEGER NOT NULL,
		content TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		FOREIGN KEY (message_id) REFERENCES messages(id)
	);
	CREATE TABLE IF NOT EXISTS judge_results (
		id TEXT PRIMARY KEY,
		message_id TEXT NOT NULL,
		assessment TEXT NOT NULL DEFAULT '',
		conflicts TEXT NOT NULL DEFAULT '',
		confidence TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		FOREIGN KEY (message_id) REFERENCES messages(id)
	);
	CREATE INDEX IF NOT EXISTS idx_messages_conv ON messages(conversation_id);
	CREATE INDEX IF NOT EXISTS idx_expert_runs_msg ON expert_runs(message_id);
	CREATE INDEX IF NOT EXISTS idx_discussion_msg ON discussion_rounds(message_id);
	CREATE INDEX IF NOT EXISTS idx_judge_msg ON judge_results(message_id);
	`
	_, err := s.db.Exec(schema)
	return err
}

// --- Conversations ---

func (s *Store) CreateConversation(c *models.Conversation) error {
	_, err := s.db.Exec(`INSERT INTO conversations (id, title, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		c.ID, c.Title, c.CreatedAt, c.UpdatedAt)
	return err
}

func (s *Store) UpdateConversationTitle(id, title string) error {
	_, err := s.db.Exec(`UPDATE conversations SET title=?, updated_at=? WHERE id=?`,
		title, time.Now(), id)
	return err
}

func (s *Store) TouchConversation(id string) error {
	_, err := s.db.Exec(`UPDATE conversations SET updated_at=? WHERE id=?`, time.Now(), id)
	return err
}

func (s *Store) GetConversation(id string) (*models.Conversation, error) {
	var c models.Conversation
	err := s.db.QueryRow(`SELECT id, title, created_at, updated_at FROM conversations WHERE id=?`, id).
		Scan(&c.ID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) ListConversations() ([]models.Conversation, error) {
	rows, err := s.db.Query(`SELECT id, title, created_at, updated_at FROM conversations ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []models.Conversation
	for rows.Next() {
		var c models.Conversation
		if err := rows.Scan(&c.ID, &c.Title, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, nil
}

func (s *Store) DeleteConversation(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	// Delete children first
	_, _ = tx.Exec(`DELETE FROM judge_results WHERE message_id IN (SELECT id FROM messages WHERE conversation_id=?)`, id)
	_, _ = tx.Exec(`DELETE FROM discussion_rounds WHERE message_id IN (SELECT id FROM messages WHERE conversation_id=?)`, id)
	_, _ = tx.Exec(`DELETE FROM expert_runs WHERE message_id IN (SELECT id FROM messages WHERE conversation_id=?)`, id)
	_, _ = tx.Exec(`DELETE FROM messages WHERE conversation_id=?`, id)
	_, err = tx.Exec(`DELETE FROM conversations WHERE id=?`, id)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// --- Messages ---

func (s *Store) CreateMessage(m *models.Message) error {
	_, err := s.db.Exec(`INSERT INTO messages (id, conversation_id, question, answer, created_at) VALUES (?, ?, ?, ?, ?)`,
		m.ID, m.ConversationID, m.Question, m.Answer, m.CreatedAt)
	return err
}

func (s *Store) UpdateMessageAnswer(id, answer string) error {
	_, err := s.db.Exec(`UPDATE messages SET answer=? WHERE id=?`, answer, id)
	return err
}

func (s *Store) ListMessages(conversationID string) ([]models.Message, error) {
	rows, err := s.db.Query(`SELECT id, conversation_id, question, answer, created_at FROM messages WHERE conversation_id=? ORDER BY created_at ASC`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []models.Message
	for rows.Next() {
		var m models.Message
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.Question, &m.Answer, &m.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, nil
}

// --- Expert Runs ---

func (s *Store) SaveExpertRun(e *models.ExpertRun) error {
	_, err := s.db.Exec(`INSERT INTO expert_runs (id, message_id, role, provider, model, analysis, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.MessageID, e.Role, e.Provider, e.Model, e.Analysis, e.Status, e.CreatedAt)
	return err
}

func (s *Store) ListExpertRuns(messageID string) ([]models.ExpertRun, error) {
	rows, err := s.db.Query(`SELECT id, message_id, role, provider, model, analysis, status, created_at FROM expert_runs WHERE message_id=? ORDER BY created_at ASC`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []models.ExpertRun
	for rows.Next() {
		var e models.ExpertRun
		if err := rows.Scan(&e.ID, &e.MessageID, &e.Role, &e.Provider, &e.Model, &e.Analysis, &e.Status, &e.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	return result, nil
}

// --- Discussion Rounds ---

func (s *Store) SaveDiscussionRound(d *models.DiscussionRound) error {
	_, err := s.db.Exec(`INSERT INTO discussion_rounds (id, message_id, round, content, created_at) VALUES (?, ?, ?, ?, ?)`,
		d.ID, d.MessageID, d.Round, d.Content, d.CreatedAt)
	return err
}

func (s *Store) ListDiscussionRounds(messageID string) ([]models.DiscussionRound, error) {
	rows, err := s.db.Query(`SELECT id, message_id, round, content, created_at FROM discussion_rounds WHERE message_id=? ORDER BY round ASC`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []models.DiscussionRound
	for rows.Next() {
		var d models.DiscussionRound
		if err := rows.Scan(&d.ID, &d.MessageID, &d.Round, &d.Content, &d.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, nil
}

// --- Judge Results ---

func (s *Store) SaveJudgeResult(j *models.JudgeResult) error {
	_, err := s.db.Exec(`INSERT INTO judge_results (id, message_id, assessment, conflicts, confidence, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		j.ID, j.MessageID, j.Assessment, j.Conflicts, j.Confidence, j.CreatedAt)
	return err
}

func (s *Store) GetJudgeResult(messageID string) (*models.JudgeResult, error) {
	var j models.JudgeResult
	err := s.db.QueryRow(`SELECT id, message_id, assessment, conflicts, confidence, created_at FROM judge_results WHERE message_id=?`, messageID).
		Scan(&j.ID, &j.MessageID, &j.Assessment, &j.Conflicts, &j.Confidence, &j.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &j, nil
}