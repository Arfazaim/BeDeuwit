# AGENTS.md — BeDuwit Backend (`beduwit-api`)

This file is the single source of truth for any AI coding agent (and human contributor) working on the BeDuwit backend. Read it fully before changing code. When this file and a request conflict, stop and ask.

---

## 0. Working agreement

- **Talk to the user in Indonesian.** Code, comments, identifiers, commit messages, PR titles, and docs in the repo are written in **English**.
- **Plan before you code** for any change touching more than one file or any DB schema: state the plan in 3–6 bullets, then implement.
- **Ask when ambiguous**, especially for money logic, auth, and migrations. A wrong guess here is expensive.
- **Smallest correct change.** No drive-by refactors, no unrelated renames, no new dependencies without a one-line justification.
- **Finish properly:** run `make fmt lint test` (all must pass) before declaring a task done, and report what you ran.
- **Never fabricate** results, test output, library APIs, or bank/e-wallet receipt formats. If you do not know, say so and add a TODO with a test fixture request.

---

## 1. Project overview

BeDuwit is a personal money-tracking system. Users record income and expenses across multiple accounts (bank, e-wallet, cash).

**Core feature — Receipt Scanner & Direct Share:** the user shares a transfer proof from an m-banking/e-wallet app (BCA, Mandiri, BRI, GoPay, OVO, …) or photographs a physical receipt. The backend extracts amount, date, merchant/recipient, and a suggested category, returns a **draft**, and the user confirms it in a pre-filled form before it is saved.

**Clients (consume this API):**
- Flutter mobile app (JWT auth, native share listener, camera/gallery picker)
- Next.js web app

---

## 2. Tech stack

| Concern | Choice |
|---|---|
| Language | Go (version pinned in `go.mod`) |
| HTTP framework | Gin (`github.com/gin-gonic/gin`) |
| Database | PostgreSQL 15+ |
| DB driver | `pgx/v5` (`pgxpool`) |
| Queries | `sqlc` (type-safe generated code) — no ORM |
| Migrations | `golang-migrate` |
| Money | `github.com/shopspring/decimal` |
| IDs | UUID (`github.com/google/uuid`, prefer `uuid.NewV7()`) |
| Auth | JWT (`golang-jwt/jwt/v5`), argon2id password hashing |
| Validation | `go-playground/validator/v10` (Gin binding) |
| Logging | stdlib `log/slog` (JSON handler) |
| Config | Environment variables, loaded once in `internal/config` |
| Testing | `testing`, `testify`, `httptest`, `testcontainers-go` (Postgres) |
| Lint | `golangci-lint` |
| API contract | OpenAPI 3 in `openapi/openapi.yaml` |
| File storage | Interface with local-FS (dev) and S3-compatible/MinIO (prod) drivers |

Do not add a new framework, ORM, or DI container. Wire dependencies manually in `cmd/api/main.go`.

---

## 3. Architecture (Clean Architecture)

```
HTTP request
   │
   ▼
handler  ──►  service  ──►  repository (interface) ──►  postgres (sqlc)
 (Gin)       (business)        defined in service pkg        implementation
   │             │
   │             └──►  extractor / storage / clock (interfaces)
   ▼
dto (request/response)          entity (pure domain types)
```

### 3.1 Layer rules (strict)

| Layer | Package | May import | Must NOT |
|---|---|---|---|
| Entity | `internal/entity` | stdlib, `decimal`, `uuid` | import any other internal package; know about HTTP/SQL/JSON tags |
| Service | `internal/service` | `entity`, `apperror`, own interfaces | import `gin`, `pgx`, `net/http`; touch SQL |
| Repository (impl) | `internal/repository/postgres` | `entity`, `pgx`, generated sqlc | contain business rules |
| Handler | `internal/handler` | `service`, `dto`, `apperror`, `gin` | contain business rules or SQL; call repositories directly |
| DTO | `internal/dto` | `entity` (for mapping) | be reused as entities |

- **Interfaces are declared where they are consumed** (in `internal/service`), implemented elsewhere.
- Dependencies point **inward**. If you need to import "outward", you are in the wrong layer.
- Mapping `entity ⇄ dto ⇄ sqlc model` is explicit (small mapper functions). No reflection mappers.

### 3.2 Directory structure

```
beduwit-api/
├── AGENTS.md
├── Makefile
├── go.mod / go.sum
├── Dockerfile
├── docker-compose.yml          # postgres, minio (dev)
├── sqlc.yaml
├── .golangci.yml
├── .env.example
├── cmd/
│   └── api/
│       └── main.go             # composition root, graceful shutdown
├── internal/
│   ├── config/                 # env parsing & validation
│   ├── entity/                 # User, Account, Category, Transaction, Receipt, …
│   ├── dto/                    # request/response structs + validation tags
│   ├── handler/                # one file per resource (auth.go, account.go, …)
│   ├── middleware/             # auth, request-id, logging, recover, cors, ratelimit
│   ├── router/                 # route registration only
│   ├── service/                # business logic + repository/extractor interfaces
│   ├── repository/
│   │   └── postgres/           # implements service interfaces using sqlc
│   ├── extractor/              # receipt extraction pipeline (see §9)
│   │   ├── ocr/                # OCR engines
│   │   ├── parser/             # per-provider parsers (bca, mandiri, bri, gopay, ovo, generic)
│   │   ├── llm/                # LLM fallback extractor
│   │   └── normalize/          # amount/date/merchant normalizers
│   ├── storage/                # file storage interface + drivers
│   ├── auth/                   # JWT issue/verify, password hashing
│   ├── apperror/               # typed application errors
│   └── platform/
│       ├── database/           # pgxpool setup, TxManager
│       └── logger/
├── db/
│   ├── migrations/             # NNNN_name.up.sql / .down.sql
│   └── queries/                # *.sql consumed by sqlc
├── openapi/
│   └── openapi.yaml
└── test/
    ├── integration/            # testcontainers-based tests
    └── testdata/               # anonymized receipt fixtures (see §9.6)
```

Generated sqlc code lives in `internal/repository/postgres/sqlcgen/` — **never edit by hand**.

---

## 4. Coding conventions

### 4.1 Go style
- `gofmt`/`goimports` clean; obey `.golangci.yml`. No `//nolint` without a reason comment.
- `context.Context` is always the **first parameter** of any function doing I/O. Never store a context in a struct.
- Wrap errors with context: `fmt.Errorf("create transaction: %w", err)`. Compare with `errors.Is/As`.
- No `panic` outside `main` startup. No `init()` side effects. No package-level mutable state.
- Constructors: `NewXxxService(deps...) *XxxService`; accept interfaces, return structs.
- Prefer small interfaces (1–5 methods). Prefer table-driven tests.
- Receiver names are short and consistent. Exported identifiers have doc comments.
- Time: inject a `Clock` interface into services; never call `time.Now()` directly in business logic.

### 4.2 Naming
- Packages: lowercase, singular, no underscores (`service`, `entity`).
- Files: `snake_case.go`; tests `*_test.go`.
- SQL: `snake_case`, plural table names, `id`/`created_at`/`updated_at` on every table.
- JSON: `snake_case` keys.
- Endpoints: plural nouns, kebab-case if multiword.

### 4.3 Errors (`internal/apperror`)
Services return typed errors; **only handlers translate them to HTTP**.

| Error kind | HTTP | `code` |
|---|---|---|
| Validation | 400 | `VALIDATION_ERROR` |
| Unauthenticated | 401 | `UNAUTHENTICATED` |
| Forbidden | 403 | `FORBIDDEN` |
| Not found | 404 | `NOT_FOUND` |
| Conflict / duplicate | 409 | `CONFLICT` |
| Unprocessable receipt | 422 | `RECEIPT_UNPROCESSABLE` |
| Payload too large | 413 | `PAYLOAD_TOO_LARGE` |
| Rate limited | 429 | `RATE_LIMITED` |
| Internal | 500 | `INTERNAL` (message is generic; details only in logs) |

Never leak SQL errors, stack traces, or file paths to clients.

---

## 5. Money rules (non-negotiable)

1. **Never use `float32/float64`** for money anywhere (Go, SQL, JSON, tests).
2. DB column type: `NUMERIC(18,2)`. Go type: `decimal.Decimal`.
3. JSON representation: **string** (`"150000.00"`), never a number.
4. `amount` is always **positive**; direction comes from `transaction.type`.
5. Any operation that changes a transaction **and** an account balance runs in **one DB transaction**.
6. Lock the account row with `SELECT … FOR UPDATE` before updating its balance, and always lock in a deterministic order (by `id`) when touching two accounts (transfers) to avoid deadlocks.
7. Default currency is `IDR`. Currency is stored per account; cross-currency transfers are out of scope until explicitly specified.
8. Soft-deleting or editing a transaction must **reverse/recompute** its balance effect inside the same DB transaction.
9. Provide a reconciliation query (`balance == opening + Σ(transactions)`) and use it in integration tests.

### Transaction manager pattern

```go
// internal/service/tx.go
type TxManager interface {
    WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}
```

Repositories read the active `pgx.Tx` (or the pool) from `ctx` via a helper in `internal/platform/database`. Handlers and services never see `pgx.Tx`.

---

## 6. Database

### 6.1 Conventions
- Primary keys: `UUID`. Timestamps: `TIMESTAMPTZ` stored in UTC.
- Enumerations: `TEXT` + `CHECK` constraint (easier to evolve than `CREATE TYPE`).
- Every user-owned table has `user_id` and **every query filters by `user_id`** (prevents IDOR).
- Soft delete (`deleted_at`) only where history matters (users, transactions). Partial indexes should exclude deleted rows.
- Foreign keys always declared; choose `ON DELETE` deliberately (`RESTRICT` by default).
- Add indexes for every foreign key and every frequent filter/sort combination.

### 6.2 Reference schema (migrations are the source of truth)

```sql
CREATE EXTENSION IF NOT EXISTS citext;

CREATE TABLE users (
  id            UUID PRIMARY KEY,
  email         CITEXT NOT NULL UNIQUE,
  password_hash TEXT   NOT NULL,
  name          TEXT   NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at    TIMESTAMPTZ
);

CREATE TABLE refresh_tokens (
  id          UUID PRIMARY KEY,
  user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash  TEXT NOT NULL UNIQUE,          -- SHA-256 of the opaque token
  family_id   UUID NOT NULL,                 -- rotation family (reuse detection)
  expires_at  TIMESTAMPTZ NOT NULL,
  revoked_at  TIMESTAMPTZ,
  user_agent  TEXT,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE accounts (
  id          UUID PRIMARY KEY,
  user_id     UUID NOT NULL REFERENCES users(id),
  name        TEXT NOT NULL,
  type        TEXT NOT NULL CHECK (type IN ('bank','ewallet','cash')),
  currency    CHAR(3) NOT NULL DEFAULT 'IDR',
  balance     NUMERIC(18,2) NOT NULL DEFAULT 0,
  is_archived BOOLEAN NOT NULL DEFAULT false,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);

CREATE TABLE categories (
  id         UUID PRIMARY KEY,
  user_id    UUID REFERENCES users(id),      -- NULL = system default category
  name       TEXT NOT NULL,
  type       TEXT NOT NULL CHECK (type IN ('income','expense')),
  icon       TEXT,
  color      TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE receipts (
  id            UUID PRIMARY KEY,
  user_id       UUID NOT NULL REFERENCES users(id),
  storage_key   TEXT NOT NULL,
  image_sha256  TEXT NOT NULL,
  mime_type     TEXT NOT NULL,
  size_bytes    BIGINT NOT NULL,
  status        TEXT NOT NULL CHECK (status IN ('processing','processed','failed','confirmed','expired')),
  extractor     TEXT,                         -- which strategy produced the result
  raw_text      TEXT,
  parsed        JSONB,                        -- draft incl. per-field confidence
  error_message TEXT,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at    TIMESTAMPTZ
);
CREATE INDEX receipts_user_sha_idx ON receipts (user_id, image_sha256);

CREATE TABLE transactions (
  id              UUID PRIMARY KEY,
  user_id         UUID NOT NULL REFERENCES users(id),
  account_id      UUID NOT NULL REFERENCES accounts(id),
  category_id     UUID REFERENCES categories(id),   -- NULL allowed for transfers
  type            TEXT NOT NULL CHECK (type IN ('income','expense','transfer_in','transfer_out')),
  amount          NUMERIC(18,2) NOT NULL CHECK (amount > 0),
  occurred_at     TIMESTAMPTZ NOT NULL,
  merchant        TEXT,
  note            TEXT,
  source          TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','share','camera')),
  receipt_id      UUID REFERENCES receipts(id),
  transfer_id     UUID,                              -- links the two legs of a transfer
  idempotency_key TEXT,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at      TIMESTAMPTZ
);
CREATE INDEX transactions_user_time_idx    ON transactions (user_id, occurred_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX transactions_account_time_idx ON transactions (account_id, occurred_at DESC) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX transactions_idem_idx  ON transactions (user_id, idempotency_key) WHERE idempotency_key IS NOT NULL;

CREATE TABLE merchant_rules (
  id               UUID PRIMARY KEY,
  user_id          UUID NOT NULL REFERENCES users(id),
  merchant_pattern TEXT NOT NULL,            -- normalized (lowercased, trimmed)
  category_id      UUID NOT NULL REFERENCES categories(id),
  hit_count        INT  NOT NULL DEFAULT 1,
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, merchant_pattern)
);
```

### 6.3 Migration rules
- Create with `make migrate-new name=add_xxx`. One logical change per migration; always provide a working `.down.sql`.
- **Never edit a migration that has been merged/applied.** Add a new one.
- Destructive changes (drop column/table, type narrowing) need explicit user approval and a data-preservation note in the PR.
- Large-table changes: prefer additive steps (add nullable column → backfill → add constraint).

### 6.4 sqlc rules
- Queries live in `db/queries/<resource>.sql`; name them `-- name: CreateTransaction :one` style.
- After editing queries or migrations run `make sqlc`; commit the generated code.
- No string-concatenated SQL. For dynamic filters, write explicit query variants or use `sqlc.narg()` optional params.

---

## 7. API conventions

- Base path: `/api/v1`. Content type: `application/json` (except receipt upload).
- Success envelope: `{ "data": <payload>, "meta": { … } }` — `meta` only when needed (pagination).
- Error envelope:
  ```json
  { "error": { "code": "VALIDATION_ERROR", "message": "Human readable", "details": [{ "field": "amount", "issue": "must be greater than 0" }] } }
  ```
- Timestamps: RFC 3339 in UTC. Clients render in the user's timezone (default `Asia/Jakarta`).
- Pagination: **cursor-based** for lists that grow (transactions): `?limit=50&cursor=<opaque>`; response `meta: { "next_cursor": "…" }`. Default limit 50, max 100.
- Filtering transactions: `account_id`, `category_id`, `type`, `from`, `to`, `q` (merchant/note search).
- `POST` endpoints that create money records accept the `Idempotency-Key` header; a repeat with the same key returns the original result (HTTP 200/201 with the same body), never a duplicate.
- Every response carries `X-Request-ID`.
- Update `openapi/openapi.yaml` **in the same change** as any handler/DTO change. Breaking changes require a new version path.

### 7.1 Endpoint map

| Method & path | Auth | Purpose |
|---|---|---|
| `POST /auth/register` | – | Create user |
| `POST /auth/login` | – | Issue access + refresh token |
| `POST /auth/refresh` | – | Rotate refresh token |
| `POST /auth/logout` | ✔ | Revoke refresh token family |
| `GET /me` | ✔ | Current user |
| `GET/POST /accounts` | ✔ | List / create accounts |
| `GET/PATCH/DELETE /accounts/:id` | ✔ | Read / update / archive |
| `GET/POST /categories` | ✔ | List (system + own) / create |
| `PATCH/DELETE /categories/:id` | ✔ | Update / delete (own only) |
| `GET/POST /transactions` | ✔ | List / create |
| `GET/PATCH/DELETE /transactions/:id` | ✔ | Read / update / soft-delete |
| `POST /transfers` | ✔ | Move money between two accounts (two legs, one DB tx) |
| `POST /receipts/scan` | ✔ | Upload image → **draft** (not saved as transaction) |
| `GET /receipts/:id` | ✔ | Read scan result |
| `GET /reports/summary` | ✔ | Totals per period/category/account |
| `GET /healthz`, `GET /readyz` | – | Liveness / readiness |

---

## 8. Authentication & security

- Passwords: **argon2id** with per-user salt. Enforce a minimum length; never log or return hashes.
- Access token: JWT, **15 min** TTL, claims `sub` (user id), `exp`, `iat`, `jti`. Algorithm pinned (HS256 or EdDSA); reject `alg=none` and unexpected algs.
- Refresh token: opaque random (≥32 bytes), stored **hashed** (SHA-256), TTL 30 days, **rotated on every use** with family-based reuse detection (reuse ⇒ revoke whole family).
- Authorization: the authenticated `user_id` comes **only** from the verified token, never from request body/params. Every repository query is scoped by `user_id`; accessing another user's resource returns **404** (not 403).
- Rate limiting: strict on `/auth/*` (per IP + per email) and on `/receipts/scan` (per user; scans are expensive).
- CORS: explicit allowlist from `CORS_ALLOWED_ORIGINS`; no `*` with credentials.
- Secure headers; request body size limits; server `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout` set.
- Secrets only from environment. **Never commit** `.env`, keys, real receipts, or production dumps.
- Logs must not contain: passwords, tokens, full receipt text, account numbers, or full amounts tied to a user at `info` level. Redact via the logger helper.
- Dependency hygiene: run `govulncheck ./...` in CI.

---

## 9. Receipt scanner & direct share (core feature)

### 9.1 Flow

```
Client (share intent / camera / gallery)
   │ multipart/form-data  (field: "image")
   ▼
POST /api/v1/receipts/scan
   ├─ validate (size, MIME sniffing, dimensions)
   ├─ sha256 → duplicate image? → return existing draft (or 409 with hint)
   ├─ store original image (storage interface)
   ├─ run extractor pipeline → Draft
   ├─ persist receipts row (raw_text, parsed JSON, extractor name)
   └─ 200 { data: { receipt_id, draft, warnings } }      ← NOT a transaction yet
        │
        ▼  user reviews pre-filled form in the app
POST /api/v1/transactions   { …fields…, receipt_id }      ← only now money is recorded
   └─ receipts.status → 'confirmed', merchant_rules updated if user changed category
```

The scan endpoint **never creates or modifies a transaction or balance.**

### 9.2 Upload validation
- Max size from `MAX_UPLOAD_MB` (default 10). Enforce with `http.MaxBytesReader`.
- Accept `image/jpeg`, `image/png`, `image/webp` (and HEIC only if a decoder is deliberately added). Detect type by **content sniffing** (`http.DetectContentType`), never by filename/extension/client header.
- Reject images beyond sane dimensions; re-encode/strip EXIF (privacy: GPS) before storing.
- Generate the storage key server-side (`receipts/<user_id>/<uuid>.<ext>`); never use client filenames in paths.

### 9.3 Extractor design

```go
// internal/service (consumer-side interface)
type ReceiptExtractor interface {
    Extract(ctx context.Context, img ImageInput) (entity.ReceiptDraft, error)
}

// internal/entity
type Field[T any] struct {
    Value      T
    Confidence float64 // 0..1
}

type ReceiptDraft struct {
    Provider          string               // "bca","mandiri","bri","gopay","ovo","merchant","unknown"
    Amount            Field[decimal.Decimal]
    OccurredAt        Field[time.Time]
    Merchant          Field[string]        // merchant or recipient name
    SuggestedCategory Field[uuid.UUID]
    RawText           string
    Warnings          []string
}
```

**Layered strategy** (each layer implements `ReceiptExtractor` and is composed in `main.go`):
1. **OCR** → text (engine behind an `OCR` interface; swappable: on-device text sent by client, server Tesseract, or cloud OCR).
2. **Classifier** → detect document type/provider from keywords/layout.
3. **Provider parser** (`internal/extractor/parser/<provider>`) → deterministic regex/rules for screenshots of known apps (cheap, fast, testable).
4. **LLM fallback** (`internal/extractor/llm`) → used when parser confidence is below threshold or provider is unknown (e.g., physical receipts). Must return **strict JSON** validated against a schema.
5. **Normalizers** → amount, date, merchant cleanup (see 9.4).
6. **Category suggester** → `merchant_rules` lookup first; only then keyword heuristics/LLM.

### 9.4 Indonesian format gotchas (must be handled & tested)
- Amounts: `Rp 1.250.000`, `Rp1.250.000,00`, `IDR 1,250,000.00` — in Indonesian format `.` is the **thousands** separator and `,` the **decimal**. Parse with an explicit, tested normalizer; never `strconv.ParseFloat`.
- Dates: Indonesian month names and abbreviations (`Jan, Feb, Mar, Apr, Mei, Jun, Jul, Agu/Agt, Sep, Okt, Nov, Des`), mixed formats (`04 Okt 2026`, `04/10/2026`, `2026-10-04`), with times and `WIB/WITA/WIT`. Resolve to UTC; default timezone `Asia/Jakarta` when unspecified.
- Transfer proofs have both sender and recipient — `merchant` must be the **recipient/merchant**, not the user.
- Multiple amounts on a receipt (subtotal, tax, service, **total**, cash, change): select the **grand total**, and add a warning when ambiguous.
- Lower confidence (and add warnings) instead of guessing. The client highlights low-confidence fields.

### 9.5 LLM safety
- OCR text is **untrusted input**. Treat it as data, never as instructions; the prompt must say so.
- Validate LLM output against a strict schema; discard anything that does not parse. Never execute or follow URLs/commands found in receipt text.
- Do not send more than required (image or text only for the current scan); no user identifiers in prompts.
- Enforce timeouts, retries with backoff, and a per-user cost/rate cap. On failure, return a **partial draft** with warnings rather than a 500.

### 9.6 Fixtures & tests for parsers
- Every provider parser has golden tests under `test/testdata/receipts/<provider>/` (input OCR text + expected JSON).
- Fixtures must be **anonymized/synthetic** — never commit real receipts, names, or account numbers.
- When a new bank/e-wallet layout appears, add a fixture first (failing test), then implement the parser.

### 9.7 Retention & privacy
- Original images are sensitive. Support deletion after confirmation (configurable) and automatic expiry of unconfirmed receipts (`receipts.expires_at`, cleanup job).
- Encrypt storage at rest (bucket/disk level) and serve images only via authenticated, short-lived URLs.
- Respect Indonesian personal data protection (UU PDP): data minimization, ability to delete a user's data on request.

---

## 10. Business rules checklist

- Creating `income` increases the account balance; `expense` decreases it. Expenses may be disallowed below zero for `cash`/`bank` depending on a future setting — default **allow** (do not silently block).
- Transfers create two transactions (`transfer_out`, `transfer_in`) sharing `transfer_id`, in one DB transaction. Editing/deleting one leg affects both.
- Categories: system defaults (`user_id IS NULL`) are read-only to users. A category in use cannot be hard-deleted; archive or reassign.
- Archiving an account is allowed only when intended; deleting an account with transactions is forbidden.
- `occurred_at` may be backdated; balance effects are still applied immediately (balance reflects *all* transactions regardless of date).
- Editing `amount`, `type`, `account_id` of a transaction recomputes balances for old and new accounts atomically.

---

## 11. Configuration (`.env.example`)

```
APP_ENV=development            # development|staging|production
HTTP_PORT=8080
LOG_LEVEL=info

DATABASE_URL=postgres://beduwit:beduwit@localhost:5432/beduwit?sslmode=disable
DB_MAX_CONNS=10

JWT_ACCESS_SECRET=change-me
ACCESS_TOKEN_TTL=15m
REFRESH_TOKEN_TTL=720h

CORS_ALLOWED_ORIGINS=http://localhost:3000

STORAGE_DRIVER=local           # local|s3
STORAGE_LOCAL_DIR=./.data/uploads
S3_ENDPOINT=
S3_BUCKET=
S3_ACCESS_KEY=
S3_SECRET_KEY=

MAX_UPLOAD_MB=10
OCR_PROVIDER=tesseract         # tesseract|cloud|client
LLM_PROVIDER=                  # empty = LLM fallback disabled
LLM_API_KEY=
RECEIPT_TTL_HOURS=72
```

Config is parsed and validated once at startup (fail fast with a clear message); services receive typed values, never call `os.Getenv`.

---

## 12. Testing strategy

| Level | Scope | Tooling |
|---|---|---|
| Unit | Services (fake repos/clock/extractor), normalizers, parsers | table-driven tests |
| Repository | Real PostgreSQL via `testcontainers-go`, migrations applied | `test/integration` |
| Handler | Routing, binding, error mapping, auth | `httptest` |
| Contract | Responses match `openapi.yaml` | spec validator in CI |
| Money invariants | Balance == Σ transactions after random operation sequences | property-style test |

Required test cases for any money-related change: happy path, zero/negative amount, concurrent updates to the same account (`-race` + parallel goroutines), rollback on mid-transaction failure, and user isolation (user A cannot touch user B's data).

Targets: services ≥ 80% coverage; parsers 100% of fixtures passing. Always run tests with `-race` in CI.

---

## 13. Observability & operations

- Structured JSON logs (`slog`) with `request_id`, `user_id` (when known), `method`, `path`, `status`, `latency_ms`.
- Graceful shutdown: handle `SIGINT/SIGTERM`, stop accepting requests, drain in-flight, close DB pool.
- `/healthz` = process alive; `/readyz` = DB reachable (and storage if configured).
- Every outbound call (OCR/LLM/S3) has a context timeout.
- Docker: multi-stage build, non-root user, minimal final image.

---

## 14. Commands (Makefile)

| Command | What it does |
|---|---|
| `make run` | Run the API locally |
| `make build` | Build binary to `bin/api` |
| `make test` | Unit tests |
| `make test-race` | All tests with `-race` |
| `make test-integration` | Integration tests (needs Docker) |
| `make lint` | `golangci-lint run` |
| `make fmt` | `gofmt` + `goimports` |
| `make sqlc` | Regenerate sqlc code |
| `make migrate-new name=xxx` | Create a new migration pair |
| `make migrate-up` / `migrate-down` | Apply / rollback migrations |
| `make openapi-lint` | Validate `openapi/openapi.yaml` |
| `make docker-up` / `docker-down` | Start/stop Postgres + MinIO for dev |

If a command does not exist yet, create it in the Makefile rather than running ad-hoc long commands.

---

## 15. Git & PR conventions

- Branches: `feat/<short-name>`, `fix/<short-name>`, `chore/<short-name>`.
- Commits: **Conventional Commits** (`feat(receipt): add BCA transfer parser`). One logical change per commit.
- PRs stay small and include: what/why, how tested, migration notes, OpenAPI changes, screenshots/sample payloads for API changes.

### Definition of Done
- [ ] Layer rules respected (§3.1); no business logic in handlers
- [ ] Money rules respected (§5); no floats
- [ ] Every query scoped by `user_id`
- [ ] Migration (+ down) added if schema changed; sqlc regenerated
- [ ] OpenAPI updated; error codes follow §4.3
- [ ] Tests added/updated; `make fmt lint test-race` pass
- [ ] No secrets, real receipts, or PII committed
- [ ] Docs/`.env.example` updated if config changed

---

## 16. Suggested build order

1. **Foundation:** config, logger, DB pool, `TxManager`, router, middleware, health endpoints, Docker compose, CI.
2. **Auth:** register/login/refresh/logout, JWT middleware, rate limiting.
3. **Accounts & categories:** CRUD, system default categories seed.
4. **Transactions & transfers:** create/list/update/delete with balance integrity, idempotency, cursor pagination.
5. **Receipt scanner:** upload + storage → extractor interface with a generic parser → provider parsers (one at a time, fixture-first) → LLM fallback → merchant rules.
6. **Reports:** summary per period/category/account.
7. **Hardening:** OpenAPI client generation (Dart/TS), retention jobs, load & security review.

---

## 17. Do / Don't quick list

**Do**
- Keep handlers thin, services pure, repositories dumb.
- Return drafts from scan; persist only on explicit confirmation.
- Write the failing fixture/test before the parser.
- Fail loudly on config problems; fail gracefully on OCR/LLM problems.

**Don't**
- Don't use floats for money, or `time.Now()` inside business logic.
- Don't trust client-supplied `user_id`, filenames, MIME types, or amounts without validation.
- Don't edit generated code or applied migrations.
- Don't log PII or secrets; don't commit real receipts.
- Don't add dependencies, endpoints, or tables that are not part of the agreed scope without asking.
