---
alwaysApply: false
description: Python coding standards for the MAR Backend media worker.
globs:
  - "workers/media/**/*.py"
---

# Python development standards

## Style and naming

- PEP 8; 4-space indentation; keep functions and modules small.
- `snake_case` for functions and variables, `CapWords` for classes, module names
  short and lowercase.

## Types and structure

- Add type hints where they improve clarity, especially on public functions.
- One responsibility per module: `documents.py`, `images.py`, `video.py`,
  `transcription.py`, `visual_embeddings.py`; HTTP surface in `server.py`.

## Errors and logging

- Handle exceptions explicitly; return clear errors to callers instead of
  swallowing them silently.
- Structured, non-sensitive logging. Never log raw customer content or secrets.

## Models and resources

- Load models safely and reuse them across requests; do not reload per request.
- Release GPU/CPU memory deterministically; keep device selection driven by
  `MAR_DOCLING_DEVICE` / `MAR_TRANSCRIPTION_DEVICE`.

## Dependencies and tests

- Manage dependencies **only** through `workers/media/requirements.txt` (pinned).
  Do not introduce `pyproject.toml`, other package managers or unpinned
  installs. Avoid unnecessary frameworks.
- Follow the existing `unittest` convention:
  `python3 -m unittest discover -s workers/media` (Python 3.12).
