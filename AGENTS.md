# AGENTS.md — MAR Backend

Canonical project-wide instructions for AI assistants (Codex, Claude, Cursor,
Gemini, VS Code). Codex reads it at session start; it overrides personal defaults.
Specialized detail lives in `.trae/rules/` and `.agents/skills/` — load only what
§2 routes you to, never the whole set. Language: English (§5).

## 1. Non-negotiable invariants

Security (every task):
- Explicit, valid tenant on every tenant-owned operation (reject empty/malformed,
  `ErrInvalidTenant`); never implicit, optional or defaulted in business logic.
- Vectors ONLY via `TenantVectorStore` (`internal/storage/tenantstore.go`), tenant
  as mandatory first parameter — never the raw Qdrant adapter
  (`internal/storage/qdrant`) from a business module.
- The tenant filter is mandatory and wrapper-injected; caller filters can never
  override or bypass it (caller `tenant_id` is stripped). Validate payload
  ownership (`ErrTenantMismatch`) and point IDs (`rejectForeignIDs`); no
  cross-tenant reads/writes/deletes (incl. `Scroll`/counts); watch TOCTOU.
  `X-Tenant-ID` is NOT authenticated identity and never the sole authorization basis.
- Never expose secrets or log customer content (documents, images, audio,
  transcripts, embeddings); `.env` is git-ignored, commit only `.env.example`;
  reject dev fallbacks when `MAR_ENV=production`.
- Real authn/authz, network isolation, Key Vault and the ENS Alta measures are
  required before production and are NOT implemented today — never claim they are.

Honesty, safety and change discipline:
- Report a test, build or command as passed only if actually run; distinguish
  executed, failed, skipped and unavailable (SKIP ≠ passed).
- Preserve uncommitted local changes; keep changes small and in scope; never
  revert unrelated work. Never commit, amend, rebase or push without authorization;
  never run destructive git or data operations without approval.

Architecture and contracts:
- Modular monolith (pragmatic hexagonal): Go `cmd/api` + `cmd/worker`, Python
  worker `workers/media`; deps flow `cmd/*` → modules → `platform`, no cycles;
  versions in `go.mod` and `workers/media/requirements.txt`.
- `contracts/openapi/openapi.yaml` is the canonical HTTP contract — update it with
  any endpoint change; paths versioned `/v1/...`; events carry `schema_version`;
  mutations idempotent (`Idempotency-Key`, deterministic `point_id`; conflicting
  reuse → `409`); breaking changes need approval.
- Never silently change an accepted ADR (`docs/adr/0001`–`0006`); never describe
  planned work (phase 7 microservices) as done.

## 2. Load the right rules on demand

Consult every rule that applies to the task (match by task and affected files),
but never load the whole set indiscriminately.

| Task / area | Read |
|---|---|
| Go change (`*.go`) | `.trae/rules/backend/go-development.md` |
| Errors, logging, tracing | `.trae/rules/backend/error-handling-observability.md` |
| API, contracts, idempotency | `.trae/rules/backend/api-contracts.md` |
| Boundaries, ports/adapters | `.trae/rules/backend/architecture.md` |
| Tenant isolation, security | `.trae/rules/security/multi-tenant.md` |
| Python worker (`workers/media`) | `.trae/rules/python/development.md` |
| Embeddings, RAG, models | `.trae/rules/ai/rag-models.md` |
| Docker, Compose, GPU/CPU | `.trae/rules/infra/docker.md` |
| Tests and acceptance | `.trae/rules/testing/quality.md` |
| Commits, language, naming | `.trae/rules/git-commit-message.md`, `.trae/rules/language-policy.md` |

Agent Skills in `.agents/skills/` (Codex auto-discovers; invoke with `$name`):
`todo-tracker`, `mar-go-verify`, `mar-multi-tenant-audit`, `mar-api-change`,
`mar-diagnose` — each `SKILL.md` has the full steps.

## 3. Validation — run the real commands

```bash
gofmt -l cmd internal && go build ./... && go vet ./...
go test -count=1 ./... ; go test -race -count=1 ./...   # race needs a C compiler
go test -count=1 -run TenantStore ./internal/storage/... # tenant isolation
python3 -m unittest discover -s workers/media
python3 -c "import yaml; yaml.safe_load(open('contracts/openapi/openapi.yaml'))"
docker compose --project-directory . -f deploy/compose/compose.yaml config -q
```

Choose checks in proportion to the change's scope and risk; critical security
changes require their corresponding tests. Storage/tenant tests need real Qdrant
+ Azurite (`make up`); without them they report `SKIP` — report them as skipped,
not passed.

## 4. Workflow and Definition of Done

Understand the requirement; inspect only relevant code/contracts/docs; reuse
patterns; make the smallest change; add/update tests; run §3; review the diff;
update affected contracts/docs. Done = behavior implemented, §1 invariants and
architecture preserved, tests actually run with real results reported,
contracts/docs updated, no unrelated changes, risks stated. For simple tasks, go
straight to the minimal change.

## 5. Language and task management

Write code, comments, logs/errors and new docs in English; keep existing Spanish
docs and functional Spanish (RAG prompts, user answers); never translate protocol
values (`tenant_id`, `X-Tenant-ID`, `schema_version`). Project tasks/TODOs: always
use the TODO MCP tools (`todo-mcp` / `todo-extension`); if the TODO MCP is
unavailable, report the limitation and NEVER edit `.todo` directly.
