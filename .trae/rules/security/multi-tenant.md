---
alwaysApply: false
description: Mandatory multi-tenant isolation invariants for MAR Backend storage, processing, ingestion and API code.
globs:
  - "internal/storage/**/*.go"
  - "internal/processing/**/*.go"
  - "internal/ingestion/**/*.go"
  - "internal/api/**/*.go"
  - "internal/platform/storefactory/**/*.go"
  - "cmd/**/*.go"
---

# Multi-tenant security

These invariants are mandatory. The subset that must hold even when this rule is
not loaded is repeated in `.trae/rules/core-invariants.md`.

## Access path

- Business modules access vectors **only** through the `TenantVectorStore` port
  defined in `internal/storage/tenantstore.go`.
- Direct use of the raw adapter `internal/storage/qdrant` from business modules
  is forbidden. That adapter intentionally does not implement
  `TenantVectorStore`, so the compiler rejects it where the safe port is
  expected. Do not "fix" this by making the raw adapter satisfy the port.
- Wire the wrapper at the composition root: `storage.NewTenantStore(raw)` in
  `cmd/api/main.go` and `cmd/worker/main.go`.

## Tenant as a mandatory operand

- The tenant is the first parameter of `Upsert`, `Search`, `Get`, `DeleteByIDs`,
  `DeleteByFilter`, `Scroll` and `Count`. Never make it optional or defaulted in
  business logic.
- Reject empty or malformed tenants (`ErrInvalidTenant`). Reuse the existing
  `validTenantID` / `requireTenant` logic; do not re-implement it.

## Filter and payload

- The wrapper always injects `tenant_id` into `Must` and strips any caller
  `tenant_id` condition. Never let a caller-provided filter override, weaken or
  bypass the mandatory tenant filter.
- Validate the payload tenant and reject mismatches (`ErrTenantMismatch`).
- Validate point ownership and reject foreign IDs (`rejectForeignIDs`) so a
  caller cannot target another tenant's point.

## Scope of the guarantee (do not overclaim)

- The wrapper rejects cross-tenant payloads and foreign point IDs **per
  operation**; this is covered by unit tests and integration tests against a
  real Qdrant (`internal/storage/tenantstore_test.go`,
  `internal/storage/qdrant/tenantstore_integration_test.go`).
- This is a per-operation guarantee, **not** a global transactional or atomicity
  guarantee across concurrent writers. Do not describe cross-tenant
  writes/overwrites as "impossible"; describe them as "rejected by the wrapper,
  verified per operation".
- Watch for time-of-check/time-of-use (TOCTOU) windows between an ownership
  check and a write. Do not rely on "check then act" across tenant boundaries.

## Identity

- The tenant from the `X-Tenant-ID` header is untrusted input. Real
  authentication and authorization of the tenant identity are **not yet
  implemented**; do not treat the header as an authenticated identity.

## Data

- Never log or return secrets or raw customer content.
- Never commit real credentials or customer data.
- Development fallbacks (`MAR_TENANT_DEV_TENANT`, `MAR_INFERENCE_MOCK_ENABLED`)
  must be rejected when `MAR_ENV=production`.
