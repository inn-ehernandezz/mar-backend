---
alwaysApply: false
description: API and contract rules for MAR Backend HTTP handlers, OpenAPI and event schemas.
globs:
  - "internal/api/**/*.go"
  - "contracts/openapi/**"
  - "contracts/events/**"
---

# API and contracts

## REST and versioning

- Public API is versioned in the path: `/v1/...`. Do not change it without an
  approved breaking-change plan.
- `contracts/openapi/openapi.yaml` is the **canonical** HTTP contract. Update it
  in the same change as the handler.
- Internal messages are versioned JSON schemas in `contracts/events` with a
  `schema_version` field. Never break a version silently.

## Requests and responses

- Validate and decode requests in the handler; use the helpers in
  `internal/api` (for example `decodeDocumentRequest`).
- Return the shared structured error shape (see `internal/platform/apierr`):
  `code`, `message`, `details`, `request_id`.
- Use consistent status codes: `200`/`202` success, `400` validation, `401`
  missing tenant, `404` not found, `409` conflict, `501` for unimplemented
  stubs. Never return fabricated data for unimplemented endpoints.

## Correlation and idempotency

- Honour and emit `X-Request-ID`; propagate `request_id`, `job_id`,
  `tenant_id`.
- Mutating endpoints are idempotent: reuse of `Idempotency-Key` returns the same
  result; conflicting reuse returns `409`.

## Compatibility

- Preserve existing routes, JSON keys, enum values and behaviour. Prefer
  additive changes; breaking changes require approval and documentation.
- Do not add undocumented endpoints. Every public endpoint exists in the OpenAPI
  contract.
