---
alwaysApply: false
description: Error handling and observability rules for MAR Backend Go code.
globs:
  - "internal/**/*.go"
  - "cmd/**/*.go"
---

# Error handling and observability

## Errors

- Use the shared taxonomy in `internal/platform/apierr` for anything surfaced as
  an API error; do not invent ad-hoc error codes.
- Wrap with `%w` and keep messages in English, concise and stable.
- Never ignore an error; if a legitimate reason exists, document it and make the
  intent explicit.
- Never leak implementation details (stack traces, SQL, connection strings,
  internal paths) through API responses.

## Logging

- Structured logging with `log/slog` and typed key/value pairs.
- Include the correlation fields when available: `request_id`, `job_id`,
  `tenant_id`.
- Log levels: `Info` for lifecycle events, `Warn` for recoverable anomalies,
  `Error` for failures requiring attention.

## Sensitive data

- Never log secrets, tokens, connection strings, or raw customer content
  (documents, images, audio, transcripts, embeddings, prompts with user data).
- Log identifiers and counts, not payloads.

## Timeouts

- Handle timeouts explicitly and propagate `context.DeadlineExceeded` /
  `context.Canceled` without masking them as generic failures.
