---
name: mar-multi-tenant-audit
description: Audit MAR tenant isolation when reviewing ownership boundaries and report cross-tenant leak evidence across storage, indexing and jobs.
metadata:
  author: MAR Backend maintainers
  tags: security, multi-tenant, qdrant, audit
---

# Audit tenant isolation

## Purpose

Trace tenant ownership across MAR Backend boundaries and report **confirmed
findings with evidence**: where tenant identity originates, where it is enforced,
and where it could be bypassed. Use it when reviewing ownership boundaries,
auditing the safe vector port, or investigating a possible cross-tenant leak.

**Do NOT use** for implementing the fix (report the smallest correct change
instead) or for general code review.

## Prerequisites

- Run from the repository root.
- `rg` available for the source scan.
- For the test step, Qdrant and Azurite healthy (`make up`).

## Instructions

1. Trace ONE tenant-owned operation from the HTTP boundary through the job
   envelope, worker and storage calls. Record where tenant identity originates
   and where a missing tenant is rejected. Header (`X-Tenant-ID`) validation
   alone provides no authentication.
2. Scan references:
   `rg -n 'TenantVectorStore|storage/qdrant|PartitionKey|TenantID' cmd internal`.
   Classify each raw-adapter reference by caller: construction in `cmd/*` is
   expected; use from business modules is a violation.
3. Review ownership checks for writes/deletes, mandatory filters for search,
   scroll and count, and tenant scoping in Blob paths, cache and idempotency
   keys.
4. Inspect logs and error mapping for customer content; never log raw documents,
   images, audio, transcripts or embeddings.
5. Read existing tests before running
   `go test -count=1 -run TenantStore ./internal/storage/...`.

## Acceptance criteria

- Per finding: operation, source location, affected boundary, severity, smallest
  correction and regression test.
- Negative tests, static checks, skipped services and concurrency (TOCTOU)
  guarantees reported separately — never conflated.
- Correctly scoped paths included to distinguish confirmed defects from
  unverified coverage.

## Limitations

- Static scan plus tests show absence of detected violations, not a proof of
  complete isolation; concurrency limits are per-operation, not global.
- Only `cmd/*` and `internal/*` are in scope.
- The test step needs live Qdrant/Azurite; otherwise report it as skipped.

## Troubleshooting

- Cannot determine the caller of a raw adapter: check the package import graph;
  only composition roots in `cmd/*` may construct it.
- Filter feels incomplete: verify the caller cannot override `tenant_id`; the
  wrapper strips any caller-supplied tenant condition.
- Tests skip: services not healthy → `make up`, or report the dependency as
  unavailable.

## Examples

**Triggers (should activate)**
- "Audit the document upload path for tenant isolation and report evidence."
- "Does any business module use the raw Qdrant adapter? Show the references."
- "We suspect a cross-tenant leak through Scroll; trace where the tenant filter is applied."

**Should NOT activate**
- "Implement the missing tenant check." — write the fix (report the smallest change instead).
- "Why is the upload endpoint slow?" — performance, not isolation.

**Edge cases**
- Raw-adapter reference built in `cmd/*`: expected composition root, not a violation.
- Qdrant/Azurite down: report the `TenantStore` test as skipped, never passed.
- Caller-supplied `tenant_id` filter: verify the wrapper strips it; otherwise a finding.
- Correctly scoped paths: list them to separate confirmed defects from unverified coverage.

Expected: an HTTP→job→worker→storage trace, raw-adapter references classified,
an ownership/mandatory-filter review, the `TenantStore` test result (or an
explicit skip), and each finding with location, severity and suggested fix.
