# MAR - Implementation Roadmap

> Last updated: 2026-12-03
> Status legend: `[ ]` pending · `[~]` in progress · `[x]` completed · `[!]` blocked

## Global Status

| Phase | Description | Status |
|---|---|---|
| 1 | Base infrastructure (modular Go, HTTP, configuration, logging, errors) | `[x]` Completed |
| 2 | Persistence (Qdrant, Azure Blob Storage, Azure Table Storage) | `[x]` Completed |
| 3 | Asynchronous ingestion and processing (Service Bus, jobs, idempotency) | `[x]` Completed |
| 4 | Document processing and AI (Python worker, Docling, BGE-M3, indexing) | `[x]` Completed |
| 5 | Agentic RAG (Qwen3, tools, reranker, references) | `[x]` Completed |
| 6 | Multimodal processing (FFmpeg, faster-whisper, Qwen3-VL, SigLIP) | `[x]` Completed |
| 7 | Evolution towards microservices | `[ ]` Pending until a concrete need emerges |

---

## Phase 1 — Base Infrastructure

Status: **completed**. Local verification: `gofmt`, `go vet`, `go build` and `go test` passed. The server started and its health checks and routes were verified.

- [x] Review the existing repository (Go 1.27.4, Gin v1.12.0; `qdrant/go-client` v1.20.2)
- [x] Update `docs/ARCHITECTURE.md` with the decisions from the review
- [x] Document architectural decisions via ADR (`docs/adr/0001`–`0006`)
- [x] Order the modular structure of Go (`cmd/api`, `internal/platform/`)
- [x] Implement typed and validated configuration (`internal/platform/config`)
- [x] Implement structured logging with `log/slog` (`internal/platform/logging`)
- [x] Implement correlation middleware (`request_id`, `tenant_id`, `job_id`)
- [x] Implement error taxonomy and its HTTP mapping (`internal/platform/apierr`)
- [x] Implement UUID v4 identifier generator (`internal/platform/ids`)
- [x] Implement HTTP server with timeouts and ordered shutdown (`internal/api`)
- [x] Implement `/health/live` and `/health/ready` monitors with check logging
- [x] Declare the routes of `/v1`; the unimplemented ones respond with `501 Not Implemented`
- [x] Enforce `X-Tenant-ID` in all `/v1` (without it, `401`): transversal requirement
- [x] Create `deploy/compose/compose.yaml`, `Makefile`, `.env.example`, `.gitignore` and `README.md`
- [x] Initial OpenAPI contract (`contracts/openapi/openapi.yaml`)
- [x] Unit tests for configuration, errors, identifiers, health and HTTP transport

### Verified Versions (2026-11-24)

Versions are pinned as each dependency is integrated. Azure modules enter `go.mod` when the code imports them, so `go mod tidy` does not remove unused dependencies.

| Component | Version | Notes |
|---|---|---|
| Go | 1.27.4 | `go.mod` |
| Gin | v1.12.0 | HTTP router |
| `qdrant/go-client` | v1.20.2 | gRPC client. Same minor version as the Qdrant server. |
| `grpc` | v1.85.0 | Direct Qdrant client dependency |
| Qdrant image | `qdrant/qdrant:v1.20.2` | `deploy/compose/compose.yaml` |
| Azurite image | `mcr.microsoft.com/azure-storage/azurite:3.37.0` | Blob, Queue and Table emulator |
| `aztables` | v1.4.1 | Imported in Phase 2 |
| `azservicebus` | v1.11.0 | Phase 3 |
| `azidentity` | v1.15.0 | Azure managed identity |
| `azblob` | v1.8.3 | Imported in Phase 2. v1.9.0-beta.1 is a prerelease. |

### Implementation Notes

- `/v1` requires `X-Tenant-ID` before dispatch. A missing header returns
  `401`. With the header present, unimplemented routes return `501`.
- Tenant middleware errors (`401`) and unimplemented route errors (`501`)
  use the same schema (`code`, `message`, `details`, `request_id`).
- The error taxonomy includes `method_not_allowed` (`405`).

## Phase 2 — Persistence

Status: **completed**. Local verification with real services in operation
(Qdrant `v1.20.2` and Azurite `3.37.0`): `gofmt`, `go vet`, `go build`,
`go test ./...` and `go test -race ./...` in green, including the integration test battery, and real server startup with `GET /health/ready` returning `200` with the three dependencies and `503` when stopping Azurite.

- [x] Independent storage ports for SDK (`internal/storage`)
- [x] Official Qdrant client on gRPC (`internal/storage/qdrant`)
- [x] Idempotent configuration and management of collections (`text_embeddings`)
- [x] Collection `visual_embeddings` conditioned on valid dimension (pending confirmation)
- [x] Payload indexes (`tenant_id`, `resource_id`, `content_type`)
- [x] Qdrant: upsert, retrieval, search, filtering, deletion and pagination (`Scroll`), isolated by tenant
- [x] Multi-tenant isolation in Qdrant is mandatory by construction (port `TenantVectorStore` + wrapper `TenantStore`) and security unit and integration tests
- [x] Azure Blob Storage, containers `raw`, `derived`, `frames`, `transcripts` (`internal/storage/blob`)
- [x] Blob: streaming upload, SHA-256 integrity, prevention of overwrites and idempotency
- [x] Azure Table Storage (`internal/storage/table`): tables `resources` and `jobs`, `PartitionKey = tenant_id`
- [x] Resource repository: idempotent creation, retrieval, update and paginated listing
- [x] Work repository: state machine (`PENDING`→`QUEUED`→`PROCESSING`→`COMPLETED`/`FAILED`/`CANCELLED`)
- [x] Optimistic concurrency via ETag; conflict with obsolete ETag
- [x] Readiness probes wired to the actual services in `/health/ready` (Qdrant, Blob and Table)
- [x] Integration tests against Azurite and Qdrant local (omitted if not available)
- [x] `deploy/compose/compose.yaml` with Qdrant, Azurite and the Go backend (profile `app`), with health checks and internal network
- [x] `deploy/docker/api.Dockerfile` (static compilation) verified with `docker compose build`

Phase 3 adds Service Bus, its emulator, the Go consumers, the outbox, and the ingestion endpoints. The Python worker corresponds to Phase 4.

## Phase 3 — Asynchronous Ingestion and Processing

State: **completed**. The local flow uses Azurite and the Azure Service Bus emulator. The worker completes this phase after verifying the original and assigning its pipeline type. The document processing starts in phase 4.

- [x] `POST /v1/resources`: multipart upload with validation and idempotency
- [x] Persistence of originals in Blob and query with `GET /v1/resources/{id}`
- [x] Creation of jobs with Azure Table transaction and reliable enqueuing via outbox
- [x] Integration with Azure Service Bus and local emulator configuration
- [x] Go consumers idempotent (`cmd/worker`)
- [x] Retries with backoff, DLQ and reconciliation after interruptions
- [x] `GET /v1/jobs/{id}` and `POST /v1/jobs/{id}/cancel`
- [x] Versioned JSON schemas for ingestion and future Python worker (`contracts/events`)

## Phase 4 — Document Processing and AI

Status: **completed**. Verified in a Docker isolated stack with Docling, Tesseract, BGE-M3 in CPU, Azurite, Service Bus and Qdrant. Tested native PDFs and scanned PDFs, Excel, Word, PowerPoint, search with references and recovery from extraction, index and model unavailability.

The Docker startup of phase 4 detects the available GPUs. It tries NVIDIA with TEI and AMD with Infinity and ROCm, then falls back to CPU if the model cannot start on GPU. The commands are at the end of [README](../README.md#phase-4-startup-commands).

- [x] Document Worker Python (`workers/media`) and integration with Docling and Tesseract
- [x] Fragmentation with format-based references and persistent checkpoints
- [x] BGE-M3 in dense output and idempotent indexing (`text_embeddings`)
- [x] `POST /v1/search` with tenant isolation
- [x] Reindexing of existing originals and recovery between stages

## Phase 5 - Agentic RAG

Status: **completed**. Verified in the local stack with Qwen3-1.7B and BGE
Reranker v2 M3 served with vLLM on NVIDIA or AMD GPU, with a CPU fallback. `POST /v1/queries` recovers the indexed passages in phase 4, reorders them with the reranker, and generates a response with citations to the original sources. The model may request an additional search or the full text of a source within the same tenant and resource (up to two calls per request). MAR checks each citation against the indexed text and responds with `insufficient_evidence` when the passages do not support a response.

- [x] Qwen3 adapter
- [x] Agent orchestrator with boundaries (iterations, calls, tokens, time)
- [x] Authorized tool registration (8 initial tools)
- [x] BGE Reranker v2 M3 adapter
- [x] Responses with source references
- [x] `POST /v1/queries`

## Phase 6 — Multimodal Processing

State: **completed and closed**. Verified in the local AMD stack. The worker decodes the first audio track with FFmpeg and transcribes with Whisper Small (faster-whisper with CUDA in NVIDIA, Transformers with PyTorch ROCm in AMD, with alternative CPU). Qwen3-VL describes photos and frames, and SigLIP generates visual embeddings of 768 dimensions in the collection `visual_embeddings_siglip`. The search fuses textual and visual rankings via RRF. The local migration reindexed 34 photos and videos with their original `resource_id` values; a check in Qdrant confirmed 83 visual vectors active in the 36 local photos and videos.

- [x] FFmpeg for audio and frame sampling with time stamps
- [x] Whisper Small with faster-whisper in CPU/CUDA and Transformers in ROCm
- [x] Qwen3-VL adapter for photos and frames
- [x] Periodic sampling and scene changes with FFmpeg
- [x] Original frame queries by time stamp or insufficient evidence
- [x] Photo and frame embeddings with SigLIP in local AMD deployment (ADR 0003)
- [x] RRF fusion for textual search and reranking for video evidence
- [x] RRF fusion with a visual embeddings index

## Phase 7 - Evolution towards Microservices

- [ ] Evaluate actual scalability needs
- [ ] Identify candidate modules for extraction
- [ ] Replace internal interfaces with remote adapters
- [ ] Separate data ownership
- [ ] Incorporate API Gateway when justified

---

## Decisions made

| # | Decision | ADR |
|---|---|---|
| 1 | Modular monolith with hexagonal architecture and pragmatic DDD | `0001` |
| 2 | Azure Table Storage as source of truth for job state | `0002` |
| 3 | Standard inference engines by model, through Go interfaces | `0003` |
| 4 | A Qdrant collection by model and ranking fusion by RRF | `0004` |
| 5 | Monorepo with Go module at root | `0005` |
| 6 | Reliable publication via outbox pattern | `0006` |

## Blockers

None that prevent advancing. No account or subscription to Microsoft Azure is yet available, which **does not block** the development: Blob and Table Storage are tested against the Azurite emulator and Qdrant in local container. The migration to Azure will be a change of configuration and credentials, not of code.

## Pending Confirmation (Non-Blocking)

- Specific model weight and inference engine versions, and their licenses.
- Vector dimensions (BGE-M3 confirmed in 1024; Cosmos-Embed1 pending).
- Real outputs of BGE-M3 according to the motor (dense, sparse and multivector).
- GPU sizing and selection between Container Apps GPU, VM GPU, and AKS.
- Corporate authentication and authorization mechanisms (ENS Alta).
- Actual scope of the local Azure Service Bus emulator.
