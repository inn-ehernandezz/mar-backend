---
alwaysApply: true
description: Language policy for MAR Backend source, comments, logs, errors, documentation and protocol values.
---

# Language policy

- Source code identifiers, comments, internal logs and internal errors:
  **English**.
- Project and technical documentation: **English**.
- Write internal prompts, tool messages and fixed operational messages in
  English. Answer in the language of the user’s question and preserve the original wording
  of extracted text and quotations.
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
