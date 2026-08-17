package models

import "time"

// Conversation represents a chat session containing multiple Q&A rounds.
type Conversation struct {
	ID        string
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Message is a single question/answer pair within a conversation.
type Message struct {
	ID             string
	ConversationID string
	Question       string
	Answer         string
	CreatedAt      time.Time
}

// ExpertRun records a single expert's analysis for a message.
type ExpertRun struct {
	ID         string
	MessageID  string
	Role       string
	Provider   string
	Model      string
	Analysis   string
	Status     string // pending, completed, failed
	CreatedAt  time.Time
}

// DiscussionRound holds the debate transcript for one round.
type DiscussionRound struct {
	ID         string
	MessageID  string
	Round      int
	Content    string
	CreatedAt  time.Time
}

// JudgeResult is the structured assessment from the judge.
type JudgeResult struct {
	ID         string
	MessageID  string
	Assessment string
	Conflicts  string
	Confidence string
	CreatedAt  time.Time
}