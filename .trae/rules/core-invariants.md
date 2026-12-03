---
alwaysApply: true
description: Non-negotiable MAR Backend invariants that must hold in every task, even when a file-scoped rule is not loaded.
---

# Core invariants (always apply)

`AGENTS.md` is the canonical source of project-wide instructions. This file
only restates the non-negotiables that must hold in **every** task, regardless
of which file-scoped rules are loaded. Read `AGENTS.md` for the full context.

## Security (non-negotiable)

- Every tenant-owned operation requires an explicit, valid tenant. Reject empty
  or malformed tenants.
- Business modules access vectors **only** through the `TenantVectorStore` port
  (`internal/storage/tenantstore.go`). Direct use of the raw Qdrant adapter
  (`internal/storage/qdrant`) from business modules is forbidden.
- The tenant filter is mandatory and must never be optional nor bypassable by a
  caller-provided filter.
- The `X-Tenant-ID` header is **not** an authenticated identity. Without a real
  authentication and authorization mechanism, do not build authorization
  decisions on it alone.
- Never log secrets or raw customer content (documents, images, audio,
  transcripts, embeddings). Never commit real credentials or customer data.
- Never enable development fallbacks in production (`MAR_ENV=production`).

Detailed invariants live in `.trae/rules/security/multi-tenant.md`.

## Validation honesty

- Never report a test, build or command as passed unless it was actually
  executed. Distinguish executed, failed, skipped and unavailable results.

## Git safety

- Never commit, amend, rebase or push without explicit authorization.
- Never run destructive git operations. Preserve unrelated local changes.

## Change discipline

- Keep changes small and focused; do not modify files outside the task scope.
- When project-wide instructions change, update `AGENTS.md`, not this file.

## Project boundaries and acceptance

- MAR exposes a JSON REST API. Keep the Go API and worker in the modular
  monolith and Python extraction in workers/media. Consult AGENTS.md §§1–3
  for implemented modules, path ownership, package naming and accepted ADRs.
  Wire dependencies in cmd; keep business logic out of transport and platform.
- Trace TenantID through jobs, tenant-scoped Blob paths and Table partition
  keys. Validate vector payload ownership and point IDs. Review the security
  rule for concurrency limits before making isolation claims.
- Update the canonical OpenAPI or event schema alongside contract changes.
  Read AGENTS.md §§4–8 for naming, context propagation, structured errors,
  correlation, model boundaries and environment configuration.
- Follow AGENTS.md §§9–14 from implementation through acceptance. Add tests
  for changed behavior, run applicable checks, inspect the diff and report
  skipped dependencies and remaining risks. Obtain approval for migrations
  and breaking changes. Use the TODO MCP tools for project task operations.
