# MAR Backend instructions

Use English for code, comments, logs, errors, prompts, tool messages and project documentation. Answer in the language of the user’s question and preserve extracted text and quotations. Do not translate protocol values such as `tenant_id`, `X-Tenant-ID` or `schema_version`.

## Invariants

- Every tenant-owned operation requires a validated, explicit tenant. Reject empty or malformed values with `ErrInvalidTenant`. Never default or infer a tenant.
- Business code accesses vectors only through `internal/storage/tenantstore.go` (`TenantVectorStore`). The wrapper must inject an unavoidable tenant filter, strip caller `tenant_id` filters, validate ownership and point IDs, and protect reads, writes, deletes, scrolls and counts from cross-tenant access.
- `X-Tenant-ID` is not authenticated identity and cannot be the sole authorization basis. Do not expose secrets or customer content in logs. Commit `.env.example`, never secrets, and reject development fallbacks in production.
- Production still requires real authentication and authorization, network isolation, Key Vault and ENS Alta measures. Do not claim these are implemented.
- Preserve uncommitted work. Keep changes scoped. Do not commit, rebase, push or perform destructive operations without authorization.
- Report only commands actually run. Distinguish passed, failed, skipped and unavailable checks.

## Architecture and contracts

The repository is a modular monolith. Dependencies flow `cmd/*` → modules → `platform`, without cycles. Go uses `cmd/api` and `cmd/worker`; the Python worker is `workers/media`. Keep versions in `go.mod` and `workers/media/requirements.txt`.

`contracts/openapi/openapi.yaml` is the canonical HTTP contract. Update it for endpoint changes. Use versioned `/v1/...` paths, `schema_version` on events and idempotent mutations with `Idempotency-Key` and deterministic `point_id`. Conflicting key reuse returns `409`. Do not silently change ADRs `0001`–`0006` or describe phase 7 microservices as complete.

## Rules to load by task

Read only the applicable files in `.trae/rules/`:

| Area | Rule |
|---|---|
| Go | `backend/go-development.md` |
| Errors, logging, tracing | `backend/error-handling-observability.md` |
| API and idempotency | `backend/api-contracts.md` |
| Architecture | `backend/architecture.md` |
| Tenant security | `security/multi-tenant.md` |
| Python worker | `python/development.md` |
| RAG and models | `ai/rag-models.md` |
| Docker | `infra/docker.md` |
| Tests | `testing/quality.md` |
| Commits and language | `git-commit-message.md`, `language-policy.md` |

Available skills are in `.agents/skills/`. Use the relevant `SKILL.md`, including `todo-tracker`, `mar-go-verify`, `mar-multi-tenant-audit`, `mar-api-change` and `mar-diagnose`. Manage project TODOs only through TODO MCP. If unavailable, report it and do not edit `.todo`.

## Validation

Choose checks proportional to the change. Typical checks are:

```bash
gofmt -l cmd internal && go build ./... && go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -count=1 -run TenantStore ./internal/storage/...
python3 -m unittest discover -s workers/media
python3 -c "import yaml; yaml.safe_load(open('contracts/openapi/openapi.yaml'))"
docker compose --project-directory . -f deploy/compose/compose.yaml config -q
```

Tenant/storage checks need Qdrant and Azurite via `make up`. Without them report `SKIP`, never pass.

## Done

Inspect relevant code and contracts, reuse existing patterns, implement the smallest complete change, update tests and contracts/docs, review the diff, and report actual validation results and remaining risks.


# Task Management & TODO Guidelines
- When viewing, querying, adding, updating, or deleting project tasks or TODOs, ALWAYS use the TODO MCP tools (`todo_get_tasks`, `todo_add_tasks`, `todo_update_tasks`, `todo_delete_tasks`, `todo_clear_category`, `todo_move_category`) on server `todo-mcp` or `todo-extension`.
- NEVER edit the `.todo` file directly with file modification tools.
