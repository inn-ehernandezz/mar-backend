---
alwaysApply: false
description: Testing and quality rules for MAR Backend Go and Python test files.
globs:
  - "**/*_test.go"
  - "workers/media/test_*.py"
---

# Testing and quality

## What to cover

- Unit tests for logic and adapters (table-driven where it improves clarity).
- Integration tests where a real dependency is required (Qdrant, Azurite).
- Tenant isolation tests when touching storage or multi-tenant paths.
- Concurrency tests (run with the race detector) for concurrent code.
- Regression tests for every bug fix.

## Commands (run from the repository root)

```bash
gofmt -l cmd internal
go build ./...
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
python3 -m unittest discover -s workers/media
```

- Storage tests need Qdrant and Azurite; run `make up` and wait for health first.
- Tenant isolation: `go test -count=1 -run TenantStore ./internal/storage/...`.

## Honesty

- Never report a test as passed unless it was actually executed.
- Explicitly report tests that failed, were skipped, or could not run (missing
  dependency or environment).
- Do not add arbitrary coverage targets without justification.
- Keep this rule and `AGENTS.md` consistent with the real test layout.
