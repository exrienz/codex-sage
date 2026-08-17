# --- Build stage ---
FROM golang:1.23-alpine AS builder

RUN apk add --no-cache gcc musl-dev

WORKDIR /app

# Cache deps
COPY go.mod go.sum ./
RUN go mod download

# Copy source
COPY . .

# Build static-ish binary (CGO needed for go-sqlite3)
RUN CGO_ENABLED=1 go build -o /sage ./cmd/sage

# --- Runtime stage ---
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata sqlite-libs

WORKDIR /app

COPY --from=builder /sage /app/sage
COPY --from=builder /app/.env.example /app/.env.example

# Data directory for SQLite
RUN mkdir -p /app/data

EXPOSE 8080

CMD ["/app/sage"]