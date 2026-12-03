---
alwaysApply: false
description: Docker and infrastructure rules for MAR Backend Compose, Dockerfiles, Makefile and environment configuration.
globs:
  - "deploy/**"
  - "Makefile"
  - ".env.example"
---

# Docker and infrastructure

## Compose organization

- Base: `deploy/compose/compose.yaml`. Overlays: `compose.documents*.yaml`,
  `compose.queries*.yaml`, `compose.media*.yaml`, `compose.vision*.yaml`.
- Validate by chaining files, not just the base:
  `docker compose --project-directory . -f deploy/compose/compose.yaml config -q`.

## CPU / GPU

- GPU startup is required by default. Select CPU or fallback with
  `MAR_PROCESSING_ACCELERATOR` / `MAR_RAG_ACCELERATOR` (`gpu`/`auto`/`cpu`).
- AMD and NVIDIA have separate overlays and images; do not mix them.

## Storage and lifecycle

- Model caches and Qdrant data live in named volumes; Azurite keeps data in its
  container. Do not delete volumes, containers or data.
- Rebuild only the images affected by the change; recreate only the affected
  services (`--no-deps --force-recreate`). Verify containers run the current
  code.

## Configuration

- Configure through environment variables (`MAR_*`) documented in `.env.example`.
  Never hardcode configuration. Never commit real secrets.

## Do not

- No destructive operations without approval: no `docker compose down -v`, no
  volume or data deletion.
- No unnecessary model downloads or rebuilds.
- No production deployments without explicit authorization.
