package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/sage-ai/sage/internal/config"
	"github.com/sage-ai/sage/internal/expert"
	"github.com/sage-ai/sage/internal/llm"
	"github.com/sage-ai/sage/internal/models"
	"github.com/sage-ai/sage/internal/store"
)

// ProgressEvent is sent via the progress channel during orchestration.
type ProgressEvent struct {
	Stage   string `json:"stage"`   // analyzing, selecting, expert_analysis, discussion, judge, synthesis, done, error
	Message string `json:"message"`
	Expert  string `json:"expert,omitempty"`
}

// Orchestrator coordinates the full multi-expert pipeline.
type Orchestrator struct {
	pool *llm.ProviderPool
	cfg  *config.Config
	store *store.Store
}

// New creates a new Orchestrator.
func New(pool *llm.ProviderPool, cfg *config.Config, s *store.Store) *Orchestrator {
	return &Orchestrator{pool: pool, cfg: cfg, store: s}
}

// Run executes the full pipeline for a question and streams progress events.
// messageID is the ID of the message being answered (for persistence).
// conversationHistory is prior Q&A pairs for context (may be empty).
func (o *Orchestrator) Run(ctx context.Context, question string, messageID string, conversationHistory []models.Message, progressCh chan<- ProgressEvent) (string, error) {
	// Guard: total LLM call budget
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// --- Stage 1: Analyze & Select Experts ---
	progressCh <- ProgressEvent{Stage: "selecting", Message: "Analyzing question and selecting experts..."}

	experts, err := expert.Select(callCtx, o.pool, o.cfg, question)
	if err != nil {
		return "", fmt.Errorf("expert selection: %w", err)
	}

	progressCh <- ProgressEvent{Stage: "experts_selected", Message: fmt.Sprintf("Selected %d experts", len(experts))}

	// --- Stage 2: Parallel Expert Analysis ---
	analyses := make([]string, len(experts))
	analysisErrors := make([]error, len(experts))
	var wg sync.WaitGroup

	for i, exp := range experts {
		wg.Add(1)
		go func(idx int, e expert.Expert) {
			defer wg.Done()
			progressCh <- ProgressEvent{Stage: "expert_analysis", Message: fmt.Sprintf("%s is analyzing...", e.Role), Expert: e.Role}

			systemPrompt := o.buildExpertSystemPrompt(e.Role, e.Description, question, conversationHistory)
			result, err := o.pool.Complete(callCtx, e.ProviderIdx, systemPrompt, question, o.cfg.MaxTokensPerRequest)

			if err != nil {
				analysisErrors[idx] = err
				analyses[idx] = fmt.Sprintf("[Error: %v]", err)
				progressCh <- ProgressEvent{Stage: "expert_done", Message: fmt.Sprintf("⚠ %s encountered an error", e.Role), Expert: e.Role}
			} else {
				analyses[idx] = result
				progressCh <- ProgressEvent{Stage: "expert_done", Message: fmt.Sprintf("✓ %s completed analysis", e.Role), Expert: e.Role}
			}
		}(i, exp)
	}
	wg.Wait()

	// Build analysis summary for discussion
	analysisSummary := o.buildAnalysisSummary(experts, analyses)

	// --- Stage 3: Discussion Rounds ---
	var discussionContent string
	var discussionRounds []string
	for round := 1; round <= o.cfg.MaxDiscussionRounds; round++ {
		progressCh <- ProgressEvent{Stage: "discussion", Message: fmt.Sprintf("Discussion round %d/%d...", round, o.cfg.MaxDiscussionRounds)}

		discussionSystem := o.buildDiscussionSystemPrompt(round, o.cfg.MaxDiscussionRounds)
		discussionUser := o.buildDiscussionUserPrompt(question, analysisSummary, discussionContent, round)

		result, err := o.pool.Complete(callCtx, experts[0].ProviderIdx, discussionSystem, discussionUser, o.cfg.MaxTokensPerRequest)
		if err != nil {
			// Non-fatal: continue with what we have
			roundContent := fmt.Sprintf("[Discussion round %d failed: %v]", round, err)
			discussionContent += "\n\n" + roundContent
			discussionRounds = append(discussionRounds, roundContent)
		} else {
			discussionContent += fmt.Sprintf("\n\n## Discussion Round %d\n%s", round, result)
			discussionRounds = append(discussionRounds, result)
		}
	}

	// --- Stage 4: Judge / Critic ---
	progressCh <- ProgressEvent{Stage: "judge", Message: "Judge is reviewing expert responses..."}

	judgeSystem := o.buildJudgeSystemPrompt()
	judgeUser := o.buildJudgeUserPrompt(question, analysisSummary, discussionContent)

	judgeAssessment, err := o.pool.Complete(callCtx, o.cfg.JudgeProvider, judgeSystem, judgeUser, o.cfg.MaxTokensPerRequest)
	if err != nil {
		judgeAssessment = fmt.Sprintf("[Judge evaluation failed: %v]", err)
	}
	judgeAssessment = strings.TrimSpace(judgeAssessment)

	progressCh <- ProgressEvent{Stage: "judge_done", Message: "Judge assessment complete"}

	// --- Stage 5: Final Synthesis ---
	progressCh <- ProgressEvent{Stage: "synthesis", Message: "Synthesizing final answer..."}

	synthSystem := o.buildSynthesisSystemPrompt()
	synthUser := o.buildSynthesisUserPrompt(question, analysisSummary, discussionContent, judgeAssessment, conversationHistory)

	finalAnswer, err := o.pool.Complete(callCtx, o.cfg.SynthProvider, synthSystem, synthUser, o.cfg.MaxTokensPerRequest)
	if err != nil {
		// If synthesis fails, return the judge assessment as a fallback
		finalAnswer = fmt.Sprintf("Synthesis failed. Here is the judge's assessment:\n\n%s", judgeAssessment)
	}

	progressCh <- ProgressEvent{Stage: "done", Message: "Complete"}

	// Persist orchestration artifacts (non-fatal if it fails)
	_ = o.SaveResults(messageID, experts, analyses, discussionRounds, judgeAssessment)

	return finalAnswer, nil
}

func (o *Orchestrator) buildExpertSystemPrompt(role, description, question string, history []models.Message) string {
	historyStr := ""
	if len(history) > 0 {
		historyStr = "\n\n## Previous Conversation Context\n"
		for i, m := range history {
			historyStr += fmt.Sprintf("Q%d: %s\nA%d: %s\n\n", i+1, m.Question, i+1, m.Answer)
		}
		historyStr += "Consider the above context when answering the new question.\n"
	}

	return fmt.Sprintf(`You are a %s. %s

Your task is to analyze the user's question from your specific area of expertise. Provide a thorough, well-reasoned analysis.

Guidelines:
- Focus on your specialty perspective
- Be precise and cite specific reasoning
- If you are uncertain about something, say so explicitly
- Do not make assumptions without stating them
- Challenge the question's framing if appropriate
- Keep your analysis focused and substantive
%s`, role, description, historyStr)
}

func (o *Orchestrator) buildAnalysisSummary(experts []expert.Expert, analyses []string) string {
	var sb strings.Builder
	for i, exp := range experts {
		sb.WriteString(fmt.Sprintf("### %s\n%s\n\n", exp.Role, analyses[i]))
	}
	return sb.String()
}

func (o *Orchestrator) buildDiscussionSystemPrompt(round, maxRounds int) string {
	return fmt.Sprintf(`You are a discussion moderator for an AI expert panel. The experts have independently analyzed a question and provided their perspectives.

Your task is to facilitate a structured discussion where experts review, challenge, and refine each other's conclusions.

Round %d of %d.

Instructions:
- Identify areas of agreement and disagreement between experts
- Challenge unsupported assumptions
- Point out contradictions
- Ask experts to clarify or defend their positions
- Highlight any potential hallucinations or factual errors
- Summarize the key points of contention
- Do NOT simply agree with the majority — a minority expert may be correct

Format the discussion as a structured dialogue between experts.`, round, maxRounds)
}

func (o *Orchestrator) buildDiscussionUserPrompt(question, analysisSummary, priorDiscussion string, round int) string {
	prior := ""
	if round > 1 && priorDiscussion != "" {
		prior = fmt.Sprintf("\n\n## Previous Discussion\n%s\n\nContinue the discussion, focusing on unresolved points and disagreements.", priorDiscussion)
	}

	return fmt.Sprintf(`## Question
%s

## Expert Analyses
%s%s

Facilitate the discussion. Identify key agreements, disagreements, and areas needing further investigation.`,
		question, analysisSummary, prior)
}

func (o *Orchestrator) buildJudgeSystemPrompt() string {
	return `You are a Judge/Critic evaluating an AI expert panel's discussion. Your job is to critically assess the expert analyses and their discussion.

You must determine:
1. Which claims are well-supported by reasoning
2. Which claims conflict with each other
3. Which answer or perspective is more reliable
4. Whether experts made unsupported assumptions
5. Whether important perspectives are missing
6. Whether additional discussion is needed
7. Potential hallucinations or factual errors

DO NOT blindly select the majority opinion. A single expert may be correct when others are wrong.

Provide your assessment in a structured format:
- **Well-supported claims:** List claims with strong reasoning
- **Conflicting claims:** List disagreements and which seems more reliable
- **Unsupported assumptions:** List any claims lacking evidence
- **Missing perspectives:** What was not covered
- **Potential hallucinations:** Any suspected fabrications
- **Confidence level:** High/Medium/Low with explanation
- **Recommendation:** What the final synthesis should prioritize`
}

func (o *Orchestrator) buildJudgeUserPrompt(question, analysisSummary, discussion string) string {
	return fmt.Sprintf(`## Question
%s

## Expert Analyses
%s

## Discussion
%s

Provide your structured assessment.`, question, analysisSummary, discussion)
}

func (o *Orchestrator) buildSynthesisSystemPrompt() string {
	return `You are the Final Synthesizer. You receive the original question, expert analyses, their discussion, and a judge's assessment. Your job is to produce the best possible answer for the user.

Guidelines:
- Directly answer the user's question
- Resolve conflicting opinions where possible, explaining which is more reliable and why
- Clearly state uncertainty when experts cannot establish a definitive answer
- Do NOT expose internal discussion details unless relevant to the answer
- Be concise when the question is simple
- Provide more detail when the question requires it
- Incorporate the judge's assessment — prioritize well-supported claims
- Do not introduce new information not supported by the expert analyses
- Write in a clear, professional tone directed at the user`
}

func (o *Orchestrator) buildSynthesisUserPrompt(question, analysisSummary, discussion, judgeAssessment string, history []models.Message) string {
	historyStr := ""
	if len(history) > 0 {
		historyStr = "\n\n## Previous Conversation Context\n"
		for i, m := range history {
			historyStr += fmt.Sprintf("Q%d: %s\nA%d: %s\n\n", i+1, m.Question, i+1, m.Answer)
		}
		historyStr += "The new question is a follow-up. Consider the context but provide a fresh analysis.\n"
	}

	return fmt.Sprintf(`## Question
%s

## Expert Analyses
%s

## Discussion
%s

## Judge's Assessment
%s%s

Synthesize the final answer for the user.`,
		question, analysisSummary, discussion, judgeAssessment, historyStr)
}

// SaveResults persists the full orchestration output to the store.
func (o *Orchestrator) SaveResults(messageID string, experts []expert.Expert, analyses []string, discussionRounds []string, judgeAssessment string) error {
	now := time.Now()

	// Save expert runs
	for i, exp := range experts {
		status := "completed"
		if strings.HasPrefix(analyses[i], "[Error") {
			status = "failed"
		}
		er := models.ExpertRun{
			ID:        uuid.NewString(),
			MessageID: messageID,
			Role:      exp.Role,
			Provider:  o.pool.Get(exp.ProviderIdx).Name,
			Model:     o.pool.Get(exp.ProviderIdx).Model,
			Analysis:  analyses[i],
			Status:    status,
			CreatedAt: now,
		}
		_ = o.store.SaveExpertRun(&er)
	}

	// Save discussion rounds
	for i, content := range discussionRounds {
		if content == "" {
			continue
		}
		dr := models.DiscussionRound{
			ID:        uuid.NewString(),
			MessageID: messageID,
			Round:     i + 1,
			Content:   content,
			CreatedAt: now,
		}
		_ = o.store.SaveDiscussionRound(&dr)
	}

	// Save judge result
	jr := models.JudgeResult{
		ID:         uuid.NewString(),
		MessageID:  messageID,
		Assessment: judgeAssessment,
		Confidence: "",
		CreatedAt:   now,
	}
	_ = o.store.SaveJudgeResult(&jr)

	return nil
}