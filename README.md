# Sage — Multi-Expert AI Discussion & Synthesis Web App

Sage is a full-stack web application where a user submits a question and the system automatically creates a panel of AI experts to independently analyze, discuss, challenge, and synthesize the best possible answer — with no human intervention during the process.

```
                 ┌─ Expert 1
                 ├─ Expert 2
                 ├─ Expert 3
User Question ───┼─ Expert 4 ──→ Discussion ──→ Judge ──→ Synthesis
                 ├─ Expert 5
                 ├─ Expert 6
                 └─ Expert 7
                                      ↓
                                 Final Answer
```

## How It Works

1. **User asks a question** via the web UI
2. **Expert Selection** — the system analyzes the question and dynamically selects 3–7 expert roles
3. **Parallel Expert Analysis** — each expert independently analyzes the question (concurrent goroutines)
4. **Discussion Rounds** — experts review, challenge, and refine each other's conclusions
5. **Judge / Critic** — evaluates all expert responses, identifies conflicts, unsupported claims, and potential hallucinations
6. **Final Synthesis** — produces a single, well-reasoned answer from all the above
7. **Answer delivered** to the user via Server-Sent Events (live progress streaming)

## Key Features

- **Multi-LLM Support** — different experts can use different providers/models in the same discussion
- **Autonomous Expert Panel** — no manual expert management
- **Structured Discussion** — experts challenge each other, not just generate independent answers
- **Judge/Critic Layer** — doesn't blindly follow majority opinion
- **Follow-Up Questions** — conversation context is carried into subsequent questions
- **Conversation History** — persisted in SQLite, browse/continue/delete past conversations
- **Live Progress** — SSE streaming shows expert activity in real time
- **Provider Fallback** — if one LLM provider fails, the system falls back to another
- **Safety Controls** — max experts, discussion rounds, tokens, timeouts, retry limits

## Tech Stack

- **Go** — entire backend (monolith)
- **SQLite** — persistence (conversations, messages, expert runs, discussions, judge results)
- **SSE** — live progress streaming
- **Embedded HTML/CSS/JS** — ChatGPT-style frontend (no separate build step)
- **Docker / Docker Compose** — containerized deployment

## Quick Start

### Using Docker (Recommended)

```bash
# 1. Copy env file and add your API keys
cp .env.example .env
# Edit .env and fill in LLM_API_KEY_1, etc.

# 2. Build and run
docker compose up -d

# 3. Open http://localhost:8080
```

### Running Locally

```bash
# Prerequisites: Go 1.23+, gcc (for CGO/sqlite3)

# 1. Copy env file and add your API keys
cp .env.example .env
# Edit .env

# 2. Build
go build -o bin/sage ./cmd/sage

# 3. Run
./bin/sage

# 4. Open http://localhost:8080
```

## Configuration

All configuration is via environment variables (`.env` file). See `.env.example` for full reference.

### LLM Providers

Each provider is configured with numbered variables:

```env
LLM_PROVIDER_1=openai
LLM_MODEL_1=gpt-4o
LLM_API_KEY_1=sk-your-key
LLM_BASE_URL_1=https://api.openai.com/v1

LLM_PROVIDER_2=openai
LLM_MODEL_2=gpt-4o-mini
LLM_API_KEY_2=sk-your-key-2
LLM_BASE_URL_2=https://api.openai.com/v1
```

Any OpenAI-compatible API works (OpenAI, Groq, Together, OpenRouter, Ollama, vLLM, etc.).

### Role Assignments

```env
JUDGE_PROVIDER=1        # Which provider index for the judge
SYNTHESIS_PROVIDER=1    # Which provider index for the synthesizer
```

Experts are assigned providers in round-robin order by default.

### Safety Controls

```env
MAX_EXPERTS=7                    # Maximum experts per question (hard cap)
MIN_EXPERTS=3                    # Minimum experts to spawn
MAX_DISCUSSION_ROUNDS=2          # Discussion round limit
MAX_TOKENS_PER_REQUEST=4096      # Token cap per LLM call
REQUEST_TIMEOUT_SECONDS=120       # Per-request timeout
LLM_RETRY_LIMIT=3                 # Retries on failure
MAX_TOTAL_LLM_CALLS=50            # Total LLM call budget per question
```

## API Reference

| Endpoint | Method | Description |
|---|---|---|
| `/api/conversations` | GET | List all conversations |
| `/api/conversations` | POST | Create new conversation |
| `/api/conversations/{id}` | GET | Get conversation with messages |
| `/api/conversations/{id}` | DELETE | Delete conversation |
| `/api/ask` | POST | Ask a question (SSE stream response) |
| `/api/health` | GET | Health check |

### Ask Endpoint

```bash
curl -N -X POST http://localhost:8080/api/ask \
  -H "Content-Type: application/json" \
  -d '{"question": "What is the best database for a real-time analytics dashboard?", "conversation_id": ""}'
```

Returns SSE events: `start → selecting → experts_selected → expert_analysis → expert_done → discussion → judge → synthesis → answer → complete`

## Project Structure

```
Sage/
├── cmd/sage/main.go              # Entry point
├── internal/
│   ├── api/
│   │   ├── server.go             # HTTP routes, SSE handler
│   │   ├── embed.go               # Embedded frontend
│   │   └── web/index.html         # ChatGPT-style UI
│   ├── config/config.go           # Environment configuration
│   ├── expert/selector.go         # Dynamic expert selection
│   ├── llm/provider.go            # Multi-provider LLM layer
│   ├── models/models.go           # Data models
│   ├── orchestrator/
│   │   └── orchestrator.go        # Full pipeline coordination
│   └── store/store.go             # SQLite persistence
├── Dockerfile
├── docker-compose.yml
├── .env.example
├── go.mod
└── go.sum
```

## Extending

### Adding a New LLM Provider

The LLM layer uses the OpenAI-compatible chat completions API. Any provider that supports that interface works out of the box — just add another `LLM_PROVIDER_N` block in `.env`.

For non-OpenAI-compatible providers, add a new adapter in `internal/llm/` implementing the same `Complete()` interface.

### Adding New Expert Strategies

The expert selection prompt in `internal/expert/selector.go` can be customized to change how experts are chosen. The system dynamically generates expert roles based on the question.

## License

MIT