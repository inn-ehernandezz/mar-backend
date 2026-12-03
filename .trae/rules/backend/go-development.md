---
alwaysApply: false
description: Go coding standards for MAR Backend source files.
globs:
  - "**/*.go"
---

# Go development standards

## Naming

- Standard Go: `MixedCaps`, short receiver names, no stutter
  (`storage.Store`, not `storage.StorageStore`).
- Exported identifiers have a doc comment starting with the identifier name.
- Keep unexported unless there is a reason to export.

## Functions and files

- Small, focused functions with a single purpose.
- Prefer the standard library over new dependencies. Add a dependency only with
  justification and keep `go.mod`/`go.sum` tidy.

## Errors

- Handle every error explicitly; never ignore one.
- Wrap with context: `fmt.Errorf("upsert point %s: %w", id, err)`.
- Map errors to the shared taxonomy in `internal/platform/apierr` at the HTTP
  boundary. Do not leak internal details to clients.

## Context and concurrency

- `context.Context` is the first parameter of handlers, clients and storage
  calls; never stored in a struct. Honour cancellation and timeouts.
- Guard shared state; use `sync` primitives or channels deliberately.
- Ensure goroutines have a clear owner and termination; avoid leaks.

## Resources

- Close clients, gRPC connections and HTTP bodies; prefer `defer` next to
  acquisition.

## Logging

- Use `log/slog` with key/value fields. Never `fmt.Println` or `log.Print`.
- Include correlation fields (`request_id`, `job_id`, `tenant_id`) when present.

## Quality gates

- `gofmt` clean (`make fmt`).
- `go vet ./...` passes.
- Prefer table-driven tests where it improves clarity.

## Avoid

- Unnecessary interfaces, generics or design patterns without a present need.
