---
alwaysApply: false
description: Architecture rules for MAR Backend Go modules (modular monolith, Ports & Adapters, dependency direction).
globs:
  - "internal/**/*.go"
  - "cmd/**/*.go"
---

# Architecture

MAR Backend is a **modular monolith** with pragmatic **Ports & Adapters**. The
same code must stay extractable into microservices; it must not be built as
microservices now (see `docs/adr/0001`).

## Boundaries

- `internal/api`: HTTP transport only (router, middleware, handlers,
  request/response mapping). No business logic.
- `internal/ingestion`, `internal/processing`, `internal/rag`: business modules.
- `internal/storage`: ports and adapters (Blob, Table, Qdrant) and domain types.
- `internal/platform/*`: cross-cutting utilities with no business logic.
- `cmd/api`, `cmd/worker`: composition roots only.

## Dependency direction

- Allowed: `cmd/*` -> business modules -> `internal/platform`.
- `internal/platform` must never import business modules.
- A module must not import another module's internal repositories; use a public
  interface or an event.
- No import cycles. Verify with `go build ./...` and `go vet ./...`.

## Dependency injection

- Build concrete dependencies in the composition root (`cmd/api/main.go`,
  `cmd/worker/main.go`) and pass them in.
- No global state, no package-level singletons, no service locators.

## Interfaces and abstractions

- Introduce an interface only for a real second implementation, a test double,
  or a deliberate port/adapter boundary. Do not add interfaces, generics or
  layers "just in case".
- Accept interfaces, return concrete types.

## Naming and structure

- Package names: short, lowercase, no stutter. Files named by responsibility.
- One clear responsibility per package; no empty packages or speculative
  directories.

## Do not

- Do not create `internal/jobs`, `internal/classification`,
  `internal/indexing` or `internal/search`: they do not exist and are only
  future microservice candidates.
- Do not silently change an accepted ADR (`docs/adr/0001`–`0006`). Update or add
  an ADR and request approval first.
