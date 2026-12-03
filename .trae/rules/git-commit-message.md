---
description: Commit message rules used when TRAE generates Git commit messages for MAR Backend.
scene: git_message
---

# Git commit messages

Write commit messages in English using a bracketed type tag followed by a short
imperative summary:

```
[<type>] <short summary>

<optional body explaining why, not what>
```

- Types used in this repository: `feat`, `fix`, `update`, `add`, `refactor`,
  `docs`, `test`, `chore`, `perf`, `build`.
- The type tag is mandatory and always wrapped in square brackets, lowercase,
  with no colon after it.
- Summary in the imperative mood, no trailing period, at most ~72 characters.
- One logical change per commit; do not mix unrelated areas.
- When a contract, payload schema or endpoint breaks compatibility, explain the
  impact in the body.
- Examples:
  - `[feat] enforce mandatory tenant isolation in the vector store`
  - `[fix] honour context cancellation in the embedding pipeline`
  - `[update] readme`
  - `[docs] add .env.example and correct requirements.txt references`
- Do not mention internal tooling, prompts or AI assistance in the message.
