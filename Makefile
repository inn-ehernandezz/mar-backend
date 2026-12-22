SHELL := /bin/bash
GO ?= go
COMPOSE_DIR := deploy/compose
COMPOSE := docker compose --project-directory . -f $(COMPOSE_DIR)/compose.yaml
DOCUMENTS_COMPOSE := $(COMPOSE) -f $(COMPOSE_DIR)/compose.documents.yaml --profile app --profile messaging --profile documents
QUERIES_COMPOSE := $(DOCUMENTS_COMPOSE) -f $(COMPOSE_DIR)/compose.queries.yaml -f $(COMPOSE_DIR)/compose.queries.gpu.yaml --profile rag
ALL_DOCUMENT_MODELS := $(DOCUMENTS_COMPOSE) -f $(COMPOSE_DIR)/compose.vision.yaml
ALL_QUERY_MODELS := $(QUERIES_COMPOSE) -f $(COMPOSE_DIR)/compose.vision.yaml --profile query-gpu --profile query-backup

.DEFAULT_GOAL := help

.PHONY: help build run run-worker test test-api race fmt vet tidy verify up up-full up-ingestion up-documents up-document-models stop-documents documents-ps documents-logs up-queries stop-queries queries-ps down ps logs image

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'

build: ## Build all binaries
	$(GO) build ./...

run: ## Run the HTTP server on the host (loads .env when present)
	@set -a; [ -f .env ] && . ./.env; set +a; \
		$(GO) run ./cmd/api

run-worker: ## Run the ingestion worker on the host (loads .env when present)
	@set -a; [ -f .env ] && . ./.env; set +a; \
		$(GO) run ./cmd/worker

test: ## Run all tests
	$(GO) test ./...

test-api: ## Exercise the API and worker with local test infrastructure
	@set -e; test_bin=$$(mktemp -d); trap 'rm -f "$$test_bin/mar-api" "$$test_bin/mar-worker"; rmdir "$$test_bin"' EXIT; \
		$(GO) build -o "$$test_bin/mar-api" ./cmd/api; \
		$(GO) build -o "$$test_bin/mar-worker" ./cmd/worker; \
		python3 deploy/scripts/test-api.py "$$test_bin/mar-api" "$$test_bin/mar-worker"

race: ## Run tests with the race detector
	$(GO) test -race ./...

fmt: ## Format the code with gofmt
	gofmt -w .

vet: ## Analyze the code with go vet
	$(GO) vet ./...

tidy: ## Synchronize go.mod and go.sum
	$(GO) mod tidy

verify: fmt vet test ## Format, analyze and test (CI use)

up: ## Start the local infrastructure (Qdrant + Azurite)
	$(COMPOSE) up -d

up-full: image ## Build and start the full stack, including the Go backend
	$(COMPOSE) --profile app up -d

up-ingestion: image ## Start the full stack with Service Bus and the worker
	MAR_SERVICEBUS_ENABLED=true $(COMPOSE) --profile app --profile messaging up -d

up-documents: ## Start the document phase with GPU for BGE-M3 and Whisper
	bash deploy/scripts/start-documents.sh all $(DOCUMENTS_COMPOSE)

up-document-models: ## Start the extractor and BGE-M3 with GPU
	bash deploy/scripts/start-documents.sh models $(DOCUMENTS_COMPOSE)

stop-documents: ## Stop the document phase keeping containers and data
	$(ALL_DOCUMENT_MODELS) stop

documents-ps: ## Show the status of the document stack
	$(ALL_DOCUMENT_MODELS) ps

documents-logs: ## Follow the logs of the worker, extractor and model
	$(ALL_DOCUMENT_MODELS) logs -f api resources jobs index worker worker-documents worker-images worker-audio worker-video media media-documents media-audio media-video embeddings vision

up-queries: ## Start the query stack with GPU required by default
	bash deploy/scripts/start-documents.sh queries $(QUERIES_COMPOSE)

stop-queries: ## Stop the whole phase 5 stack keeping the data
	$(ALL_QUERY_MODELS) stop

queries-ps: ## Show the status of the phase 5 stack
	$(ALL_QUERY_MODELS) ps

image: ## Build the backend Docker image
	$(COMPOSE) --profile app build api

down: ## Stop the local services
	$(COMPOSE) --profile app --profile messaging down

ps: ## Show the status of the local services
	$(COMPOSE) --profile app --profile messaging ps

logs: ## Follow the logs of the local services
	$(COMPOSE) --profile app --profile messaging logs -f
