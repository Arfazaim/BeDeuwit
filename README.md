# BeDuwit API

Backend HTTP API for BeDuwit — a personal money-tracking system with a receipt scanner and direct-share flow.

Clients (Flutter mobile app, Next.js web app) authenticate with JWT, record income/expenses across accounts, and upload transfer proofs or physical receipts to get a pre-filled draft transaction that the user confirms.

## Tech stack

- Go (version pinned in `go.mod`), Gin, `pgx/v5`
- PostgreSQL 15+ with `sqlc` type-safe queries and `golang-migrate`
- JWT access tokens + rotating refresh tokens, argon2id password hashing
- `shopspring/decimal` for money (no floats)
- Local filesystem or S3/MinIO object storage
- Receipt extraction pipeline: OCR (client text or Tesseract) → provider parsers → optional LLM fallback

See [AGENTS.md](AGENTS.md) for the full architecture, conventions, and money rules.

## Quick start

```bash
cp .env.example .env
make docker-up      # starts PostgreSQL and MinIO
make migrate-up
make run
```

The API listens on `:8080` by default. Health endpoints: `GET /healthz`, `GET /readyz`.

### Receipt OCR in local development

`OCR_PROVIDER` supports `tesseract` (default) and `client`:

- `tesseract` — runs the `tesseract` binary on the server; install it with the `ind` traineddata pack.
- `client` — relies on OCR text sent by the mobile client alongside the image.

`OCR_PROVIDER=cloud` is not implemented yet and is rejected at startup.

## Commands

| Command | What it does |
|---|---|
| `make run` | Run the API locally |
| `make build` | Build binary to `bin/api` |
| `make test` | Unit tests |
| `make test-race` | All tests with `-race` |
| `make test-integration` | Integration tests (Docker required) |
| `make lint` | `golangci-lint run ./...` |
| `make fmt` | Format with `gofmt` + `goimports` |
| `make sqlc` | Regenerate sqlc code |
| `make migrate-new name=xxx` | Create a migration pair |
| `make migrate-up` / `make migrate-down` | Apply / roll back migrations |
| `make openapi-lint` | Validate `openapi/openapi.yaml` |
| `make docker-up` / `make docker-down` | Start/stop Postgres + MinIO |
| `make vulncheck` | Scan dependencies with `govulncheck` |

## Project layout

```
cmd/api/            composition root and graceful shutdown
internal/
  config/           env parsing and validation
  entity/           pure domain types
  dto/              request/response structs
  handler/          HTTP handlers (thin)
  service/          business logic and consumer-side interfaces
  repository/       postgres implementations + sqlcgen
  extractor/        OCR, provider parsers, LLM fallback, normalizers
  storage/          image sanitizer and object storage drivers
  middleware/       auth, rate limit, CORS, logging, body limit
  router/           route wiring
db/
  migrations/       golang-migrate SQL migrations
  queries/          sqlc query files
openapi/            API contract
test/               integration tests and receipt fixtures
```

## API contract

The OpenAPI 3 specification lives in `openapi/openapi.yaml`. Update it in the same change as any handler or DTO change.
