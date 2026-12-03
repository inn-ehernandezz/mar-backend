---
name: mar-go-verify
description: Verify a MAR Go backend change when asked for validation and report runnable checks, skipped integration tests and contract evidence.
metadata:
  author: MAR Backend maintainers
  tags: go, verification, testing, contracts
---

# Verify a backend change

## Purpose

Produce honest, reproducible verification evidence for a MAR Backend change
**without modifying code**: formatting, build, vet, tests, race, contracts and
Compose. Use it when asked to validate a change, run the checks, or report what
was —and was not— verified.

**Do NOT use** for implementing the change itself or for auto-fixing. This
workflow is read-only unless fixes are explicitly requested.

## Prerequisites

- Run from the repository root.
- Go toolchain available (`go build ./...`); a C compiler for `-race`.
- For storage/integration tests, Qdrant and Azurite healthy (`make up`).

## Instructions

1. From the repository root inspect the diff, `Makefile`, `go.mod` and the
   affected contracts.
2. READ-ONLY formatting inspection: `gofmt -l cmd internal`. Nonempty output is
   formatting drift even if the exit status is zero.
3. Run `go build ./...`, `go vet ./...` and `go test -json -count=1 ./...`.
   Count individual skip events. Record the first concrete failure and whether
   it occurred during toolchain setup or in a test.
4. Run race checks (`go test -race -count=1 ./...`) for concurrent behavior.
   Inspect storage fixtures before using local Qdrant/Azurite; respect existing
   data and avoid global teardown.
5. For transport changes compare route, verb, status and response shape to the
   OpenAPI operation (a YAML parse only proves syntax). For infrastructure
   changes validate the applicable Compose overlays.
6. Report command, exit status, scope, service availability and any remaining
   unverified behavior.

## Acceptance criteria

- Every check reported as executed, failed, skipped or unavailable — never
  "passed" unless it was actually run.
- First concrete failure identified with its failing scope.
- Contract/Compose evidence attached when those areas changed.

## Limitations

- Integration tests need external services; without them they report SKIP.
- `-race` requires a C compiler; state clearly if it is unavailable.
- Does not fix issues unless explicitly requested.

## Troubleshooting

- `go test` errors during setup: services (Qdrant/Azurite) not healthy → run
  `make up` and retry, or report the dependency as unavailable.
- Nonempty `gofmt -l`: formatting drift; run `make fmt` only if a fix is in scope.
- OpenAPI "passes" but the endpoint is wrong: a YAML parse is not a semantic
  match; compare fields explicitly.

## Examples

**Triggers (should activate)**
- "Verify the change in `internal/processing` and report checks plus skipped tests."
- "Run the validation for this branch but do not fix anything."
- "Give me honest evidence for the scroll change, including whatever you could not run."

**Should NOT activate**
- "Fix the failing test in `search.go`." — implement the change (out of scope).
- "Review this file for style." — code review, not verification evidence.

**Edge cases**
- No C compiler: report `-race` as unavailable, not passed.
- Qdrant/Azurite down: integration tests report SKIP; say so explicitly.
- Nonempty `gofmt -l`: formatting drift; do not fix unless asked.
- Transport changed: compare route/verb/status/shape to the OpenAPI operation,
  not just a YAML parse.

Expected: `gofmt -l` output (or empty), build/vet results, a `go test -json`
summary with the skip count, contract/Compose evidence, and an explicit list of
what could not be verified.
