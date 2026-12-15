# ADR 0005 - Structure of the monorepo

- **Status:** Accepted
- **Date:** 2026-11-24
- Context of the decision: beginning of implementation

## Context

A proposal was made for a monorepo structure with Go code under `backend/`.

```text
mar/
├── backend/    # go.mod here
├── workers/media/
├── inference/
└── ...
```

However, the existing repository already contains the **Go module at the root**:

- `go.mod` with `module mar-backend` at the root.
- `main.go` at the root.
- Dependencies already resolved in `go.sum` (Gin, `qdrant/go-client`, `azblob`).

Move the module to `backend/` would require renaming the module and rewriting all import paths, without any functional benefit, in addition to discarding previously existing work.

## Decision

Maintain the repository root as the root of the monorepo and the Go module, and add the non-Go components as siblings:

```text
mar-backend/
├── cmd/{api,worker}/
├── internal/{api,ingestion,platform,processing,rag,storage}/
├── contracts/{openapi,events}/
├── workers/media/          # Python worker
├── deploy/{compose,docker,scripts,servicebus}/
├── docs/{adr,api}/
└── go.mod
```

The module name is preserved as `mar-backend`. Here the deviation from the original proposal is documented to provide explicit evidence.

## Consequences

**Benefits**

- No break routes of import nor previous work.
- The monorepo contains everything (Go, Python, contracts, deployment) in a single place.
- A single `deploy/compose/compose.yaml` raises the entire environment.

**Trade-offs and costs**

- If in the future the repository is separated by services, you will have to extract directories and adjust the module. It is a mechanical change.
- The root accumulates configuration files of several languages (`go.mod`, `deploy/compose/compose.yaml`, `workers/media/requirements.txt`).

**Mitigation**

- The Python dependencies are declared within `workers/media/requirements.txt`, not in the root.
- The Dockerfiles live in `deploy/docker/` and each Python worker includes its own.

## Considered alternatives

| Alternative | Reason for rejection |
|---|---|
| Move Go to `backend/` | Module renaming and rewriting of imports without functional benefit |
| Separate repositories by component | Contradicts the decision of monorepo and complicates the initial phase |
