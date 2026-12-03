---
alwaysApply: true
description: Language policy for MAR Backend source, comments, logs, errors, documentation and protocol values.
---

# Language policy

- Source code identifiers, comments, internal logs and internal errors:
  **English**.
- New technical documentation: **English**.
- Existing Spanish documents (`docs/ARCHITECTURE.md`, `docs/ROADMAP.md`, ADRs):
  keep Spanish consistency unless a deliberate full translation is approved.
- Preserve **functional Spanish** where it is part of product behaviour: RAG
  prompts in `internal/rag/*.go` and user-facing answers.
- Do not translate functional protocol values: JSON keys, enum values, header
  names and schema field names (for example `tenant_id`, `X-Tenant-ID`,
  `schema_version`). Translating them breaks compatibility.

Correct:

```go
// ErrInvalidTenant is returned when a tenant identifier is empty or malformed.
var ErrInvalidTenant = errors.New("invalid tenant")
```

Incorrect (comment language, not behaviour):

```go
// Devuelve error si el tenant no es valido.
var ErrInvalidTenant = errors.New("tenant no valido")
```
