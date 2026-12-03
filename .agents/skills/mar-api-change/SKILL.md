---
name: mar-api-change
description: Add or change a versioned MAR REST endpoint when asked for an API or contract change, keeping OpenAPI, handler, event schema and tests in sync.
metadata:
  author: MAR Backend maintainers
  tags: api, contracts, openapi, go
---

# Change the public API or a contract

## Purpose

Add or modify a MAR public HTTP endpoint (or an internal event schema) as one
coherent change: transport handler, canonical OpenAPI, event schema and tests.
Use it when asked to add, version, change or fix an endpoint or a contract.

**Do NOT use** for verifying an existing change (use `mar-go-verify`) or for
business logic that does not touch the contract.

## Prerequisites

- Run from the repository root.
- Read `contracts/openapi/openapi.yaml` and `contracts/events` before editing.
- Go toolchain and `python3` with `yaml` for contract validation.

## Instructions

1. Identify the owning module and the transport boundary. Keep business logic in
   the module; the handler in `internal/api` only maps request/response. Wire
   dependencies in `cmd/*`.
2. Update `contracts/openapi/openapi.yaml` first: path under `/v1/...`, method,
   parameters, schemas, status codes (`200/202`, `400`, `401`, `404`, `409`,
   `501`) and the single structured error shape.
3. Implement/adjust the handler. Map errors through `internal/platform/apierr`,
   honour `X-Request-ID` and propagate `request_id`, `job_id`, `tenant_id`.
4. If a message changes, update the versioned schema in `contracts/events`
   additively and bump `schema_version`; never break a version silently.
5. Make mutating endpoints idempotent (`Idempotency-Key` or deterministic IDs);
   reusing a key returns the same result, conflicting reuse returns `409`.
6. Any tenant-owned operation requires an explicit tenant; never default or make
   it implicit (see `security/multi-tenant`).
7. Add or update the test for the new behavior (handler test plus contract
   parse).
8. Validate:
   `python3 -c "import yaml; yaml.safe_load(open('contracts/openapi/openapi.yaml'))"`,
   then `go build ./...`, `go vet ./...`, `go test -count=1 ./...`.

## Acceptance criteria

- OpenAPI, handler, event schema and tests updated in the **same** change.
- New routes versioned (`/v1/...`); changes additive unless a breaking change is
  explicitly approved.
- Status codes and error shape consistent with the taxonomy.
- Contract parses; tests passed or honestly reported as skipped/unavailable.

## Limitations

- Breaking changes and migrations need explicit approval.
- Does not move business logic into transport; that stays in the owning module.
- Does not verify unrelated code (see `mar-go-verify`).

## Troubleshooting

- Contract "valid" but the endpoint is wrong: a YAML parse proves syntax, not
  semantics → compare fields and status codes explicitly.
- Unimplemented stub: return `501`, never fabricated data.
- Event schema change: keep it additive; consumers must tolerate new optional
  fields.

## Examples

**Triggers (should activate)**
- "Add `GET /v1/documents/{id}` and update the OpenAPI contract."
- "Change the upload response to include `job_id` but stay backward compatible."
- "Add an event field for indexing and bump the schema version."

**Should NOT activate**
- "Verify the endpoint change." — verification workflow (`mar-go-verify`).
- "Refactor the storage module." — internal change, not a contract change.

**Edge cases**
- Breaking change requested: stop and request approval before implementing.
- Tenant-owned op: explicit tenant required; never defaulted.
- Same `Idempotency-Key`, same payload: same result; different payload: `409`.
- Versioned path only (`/v1/...`); internal messages versioned by
  `schema_version`.

Expected: a diff touching OpenAPI + handler + (event schema) + tests, a passing
YAML parse, build/vet/test results, and an explicit note of any approved
breaking change.
