---
name: mar-diagnose
description: Diagnose a MAR runtime failure when asked to troubleshoot, tracing correlation IDs to a supported root cause and proposing the smallest fix.
metadata:
  author: MAR Backend maintainers
  tags: debugging, observability, go, runtime
---

# Diagnose a runtime failure

## Purpose

Investigate a reproducible MAR runtime failure (HTTP `500`, a stuck job, a wrong
result) by collecting evidence and isolating a root cause **without changing
code** unless a fix is requested. Use it when asked to diagnose, troubleshoot or
root-cause an incident.

**Do NOT use** for implementing the fix (propose the smallest correct change)
or for static verification of a change (use `mar-go-verify`).

## Prerequisites

- Run from the repository root.
- A reproducible case, or logs plus correlation IDs from the failure.
- For integration failures, services healthy (`make up`); check with
  `docker compose ps`.

## Instructions

1. Capture the exact symptom, when it started and reproduction steps; note
   `MAR_ENV` and which services are up.
2. Collect correlation identifiers (`X-Request-ID`, `request_id`, `job_id`,
   `tenant_id`) and follow **one** failing request through api → job → worker.
3. Read `log/slog` key/value logs for the failing path; identify the **first**
   error, not later symptoms. Never print secrets or raw customer content.
4. State one hypothesis; design the smallest observation that confirms or
   refutes it (a targeted log, a unit test, `go test -run`).
5. Separate environment/dependency causes (Qdrant, Azurite or a model server
   down, timeout) from logic defects; check `/health/ready` and service status.
6. Report symptom, evidence, root cause (or ranked hypotheses), the minimal fix
   that would address it, and what remains unverified. Do not apply the fix
   unless asked.

## Acceptance criteria

- Root cause (or clearly ranked hypotheses) supported by evidence, never
  guessed.
- Environment/dependency causes separated from logic defects.
- One failing request traced end-to-end with its correlation IDs.
- Proposed fix is the smallest; no code changed unless explicitly requested.

## Limitations

- Needs a reproducible case or logs; intermittent failures may not be
  root-caused from a single run.
- Read-only by default; does not fix, deploy or restart production.
- Cross-tenant leak suspicion: report evidence; the isolation audit belongs to
  `mar-multi-tenant-audit`.

## Troubleshooting

- No logs found: check whether correlation IDs propagate; a missing `request_id`
  is itself a finding.
- Job stuck: inspect state, attempts and the outbox; distinguish not-enqueued
  from not-claimed from failing.
- Works locally, fails in the stack: compare `MAR_*` env, service topology and
  versions.

## Examples

**Triggers (should activate)**
- "The upload endpoint returns 500; find the root cause."
- "Jobs stay QUEUED; diagnose why the worker never claims them."
- "Search returns 503 after the embeddings service restarted."

**Should NOT activate**
- "Fix the nil pointer in the handler." — implement the change.
- "Audit tenant isolation for leaks." — security audit (`mar-multi-tenant-audit`).

**Edge cases**
- Intermittent failure: report as not root-caused; list ranked hypotheses and the
  next observation.
- Dependency down: environment cause; name the dependency instead of "fixing"
  code.
- Secrets or customer content in logs: stop and do not copy the raw content.
- Several candidate causes: rank by evidence; never pick one arbitrarily.

Expected: symptom plus reproduction, an evidence trail with correlation IDs,
environment-vs-logic separation, the root cause or ranked hypotheses, the
minimal proposed fix, and the remaining uncertainty.
