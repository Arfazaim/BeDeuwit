SHELL := /bin/bash
GOROOT_BIN := $(shell go env GOROOT)/bin
GOPATH_BIN := $(shell go env GOPATH)/bin
export PATH := $(GOROOT_BIN):$(GOPATH_BIN):$(PATH)

MODULE := github.com/ilota/beduwit-api
BINARY := bin/api
MIGRATIONS_DIR := db/migrations

ifneq (,$(wildcard .env))
include .env
export
endif

DATABASE_URL ?= postgres://beduwit:beduwit@localhost:5432/beduwit?sslmode=disable

.PHONY: run build test test-race test-integration lint fmt sqlc \
        migrate-new migrate-up migrate-down openapi-lint docker-up docker-down \
        vulncheck tools

## Run the API locally
run:
	go run ./cmd/api

## Build binary to bin/api
build:
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/api

## Run unit tests
test:
	go test ./...

## Run tests with race detector
test-race:
	go test -race ./...

## Run integration tests (requires Docker daemon for testcontainers-go)
test-integration:
	go test -v -race -tags=integration ./test/integration/...

## Run golangci-lint (includes integration build tag)
lint:
	golangci-lint run ./...

## Format Go source files with gofmt and goimports
fmt:
	gofmt -s -w .
	goimports -local $(MODULE) -w .

## Regenerate sqlc type-safe query code
sqlc:
	@if compgen -G "db/queries/*.sql" > /dev/null; then \
		sqlc generate; \
	else \
		echo "No SQL files in db/queries/ yet; skipping sqlc generate."; \
	fi

## Create a new migration pair: make migrate-new name=add_users
migrate-new:
	@if [ -z "$(name)" ]; then \
		echo "Usage: make migrate-new name=<migration_name>" >&2; \
		exit 1; \
	fi
	migrate create -ext sql -dir $(MIGRATIONS_DIR) -seq $(name)

## Apply all pending database migrations
migrate-up:
	migrate -path $(MIGRATIONS_DIR) -database "$(DATABASE_URL)" up

## Roll back the most recent database migration
migrate-down:
	migrate -path $(MIGRATIONS_DIR) -database "$(DATABASE_URL)" down 1

## Validate openapi/openapi.yaml
openapi-lint:
	npx --yes @redocly/cli@1.25.11 lint openapi/openapi.yaml

## Start PostgreSQL and MinIO containers for local development
docker-up:
	docker compose up -d

## Stop PostgreSQL and MinIO containers
docker-down:
	docker compose down

## Scan dependencies for known Go vulnerabilities
vulncheck:
	govulncheck ./...

## Install required Go developer CLI tools into GOPATH/bin
tools:
	GOTOOLCHAIN="$$(go env GOVERSION)" go install golang.org/x/tools/cmd/goimports@latest
	GOTOOLCHAIN="$$(go env GOVERSION)" go install golang.org/x/vuln/cmd/govulncheck@latest
