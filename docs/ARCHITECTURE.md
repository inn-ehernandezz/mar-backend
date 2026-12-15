# MAR - Technical Architecture

> Status: Revision 2 - basis for implementation
> Scope: technical definition, responsibilities, modular boundaries, communication, repository structure, and environments.
> **Security:** Designed with reference to the organization’s ENS Alta documentation (RD 311/2022). Authentication integration points are available. ENS Alta compliance requires implementation and validation of the applicable measures.
> **Recorded decisions:** `docs/adr/` · **Progress:** `docs/ROADMAP.md`

---

## Contents

1. [Application overview](#1-application-overview)
2. [Technology and responsibilities](#2-technology-and-responsibilities)
3. [System architecture (Mermaid)](#3-system-architecture-mermaid)
4. [Ingestion and media processing flow](#4-ingestion-and-media-processing-flow)
5. [Agentic RAG query flow](#5-agentic-rag-query-flow)
6. [Repository structure (monorepo)](#6-repository-structure-monorepo)
7. [Component communication](#7-component-communication)
8. [CPU / GPU separation](#8-cpu--gpu-separation)
9. [Local development and Azure deployment](#9-local-development-and-azure-deployment)
10. [Architectural principles and evolution to microservices](#10-architectural-principles-and-evolution-to-microservices)
11. [Vector storage strategy (Qdrant)](#11-vector-storage-strategy-qdrant)
12. [Job management and asynchronous processing](#12-job-management-and-asynchronous-processing)
13. [Initial API contracts](#13-initial-api-contracts)
14. [Model and engine compatibility](#14-model-and-engine-compatibility)
15. [Security and ENS Alta](#15-security-and-ens-alta)
16. [Open questions](#16-open-questions)
17. [References](#17-references)

---

## 1. Application overview

**MAR** is a multi-modal knowledge backend engine. It processes documents, images, audio and video; extracts and classifies information; generates embeddings; and answers queries through **Agentic RAG**. It does not have its own frontend: all its functionality is exposed as **REST JSON API** for external applications.

Initial deployment approach: **modular monolith in Go** + Python worker for multimedia processing + independent inference servers on GPUs. Designed from the first day to evolve into microservices without rewriting business logic.

| Layer | Responsibilities | Execution model |
|---|---|---|
| Exposition | API REST (Go + Gin), contrato OpenAPI | Synchronous, CPU |
| Domain and use cases | Modules `ingestion`, `jobs`, `classification`, `indexing`, `search`, `rag` | Synchronous + asynchronous, CPU |
| Messaging | Azure Service Bus (queues and topics): message transport, **not** true source | Asynchronous |
| Operational state | Azure Table Storage: job states and operational metadata | Storage |
| **Media processing** | Docling, Tesseract, FFmpeg, OpenCV and faster-whisper in a modular Python worker | Asynchronous, CPU |
| **Inference** | Six models served by standard engines (NVIDIA NIM, vLLM, CTranslate2) | Synchronous over HTTP or via a queue, GPU |
| Content persistence | Azure Blob Storage (original and derived) and Qdrant (vectors and metadata) | Storage |
| **Observabilidad** | Azure Monitor / Log Analytics + trazas correlacionadas | Transversal |

Macro flow:

```
Upload ─▶ Blob ─▶ Job (Table Storage) ─▶ Service Bus ─▶ Media worker (Python) + Models (GPU)
                                                              └─▶ Embeddings ─▶ Qdrant

Query ─▶ Go API ─▶ RAG agent (Go) ─▶ Qdrant ─▶ RRF ─▶ Reranker ─▶ Qwen3 (tools) ─▶ Answer + sources
```

---

## 2. Technology and responsibilities

Reference versions were checked against each component’s public repository when this document was drafted. Installed versions are confirmed during setup and recorded in `go.mod` for Go and `workers/media/requirements.txt` for the Python worker.

| Technology | Component / layer | Responsibility | Reference version |
|---|---|---|---|
| **Go** | Backend language | Business logic, orchestration, job concurrency, and RAG agent | 1.27.4 (instalada) |
| **Gin** | Framework HTTP | REST routing, middleware, payload validation, JSON responses | v1.12.0 |
| **`log/slog`** | Logging | Native structured JSON logging without external dependencies | stdlib |
| **OpenAPI / Swagger** | Contract and documentation | Public procurement contract of the API, customer generation and test UI | OpenAPI 3 |
| **Qdrant** | Vectorial database | Embeddings, metadata, filtering by `tenant_id`, semantic search (dense, sparse, multi-vector) | server 1.20.x |
| **Qdrant Go Client** | Persistence adapter | Communication Go ↔ Qdrant (gRPC) | v1.20.2 |
| **Qdrant Dashboard** | Administration | Collection inspection, points and filters | included in the image |
| **Azure Blob Storage** | Object storage | Original and derivatives (text, JSON, frames, transcripts, thumbnails) | `azblob` v1.8.3 |
| **Azure Table Storage** | Operational state (initial proposal) | States and metadata of jobs, idempotency, publication outbound | `aztables` v1.4.1 |
| **Azure Service Bus** | Messaging | Queues and topics for transport, retries and the dead-letter queue. It is not the source of truth. | `azservicebus` v1.11.0 |
| **Azure Identity** | Service authentication | Managed identity and credentials by environment | `azidentity` v1.15.0 |
| **Azure Container Registry** | Image registration | Distribution of Docker images for the backend, workers and inference | managed |
| **Azure Container Apps** | Execution | Backend, workers and media worker; scaling by events and zero | managed |
| **Azure GPU VM / AKS** | GPU execution | Inference servers (vLLM, NIM, faster-whisper) | pending sizing |
| **Azure Monitor / Log Analytics** | Observabilidad | Metrics, logs, traces, alerts | managed |
| **Docker** | Containment | Packaging of all components | 29.10.0 (instalada) |
| **Docker Compose** | Local development | Orchestration of the development environment | v5.7.0 (installed) |
| **Azurite** | Local emulation | Emulate Azure Blob Storage and Azure Table Storage | official image |
| **Python** | Componentes especializados | Decoupled media processing (a modular worker, not a tool-specific microservice) | 3.12 (instalada) |
| **Docling** | Document extraction | Conversion and structuring of PDF/Office/HTML to Markdown/JSON | to confirm upon installation |
| **Tesseract OCR** | Optical recognition | Text of scans and images without text layer | to confirm upon installation |
| **FFmpeg** | Video / Audio | Audio extraction, keyframes, and temporal segmentation | to confirm upon installation |
| **OpenCV** | Computer vision | Image preprocessing and frame analysis | to confirm upon installation |
| **Cosmos-Embed1** | Model (NVIDIA NIM) | Visual and video-text embeddings for scene search | See §14 |
| **Faster-Whisper** | Model (Python + CTranslate2) | Timestamped transcription | See §14 |
| **BGE-M3** | Model (FlagEmbedding / vLLM) | Text embeddings (dense, sparse, multivector) | See §14 |
| **Qwen3-VL** | Model (vLLM) | Visual understanding of objects, actions and evidence | See §14 |
| **Qwen3** | Model (vLLM) | Reasoning, Agentic RAG, tool planning and answers | See §14 |
| **BGE Reranker v2 M3** | Model (FlagEmbedding / vLLM) | Reranking of text results | See §14 |

Dependency criteria: prefer standard library and official SDKs of Azure. Additional frameworks are not incorporated unless there is technical justification registered in an ADR.

---

## 3. System architecture (Mermaid)

```mermaid
flowchart TB
    subgraph EXT["External applications (no built-in frontend)"]
        EXT1["Web / mobile client"]
        EXT2["Enterprise systems / integrations"]
    end

    subgraph CP["Control and business plane — CPU (Azure Container Apps)"]
        API["API REST<br/>Go + Gin + OpenAPI"]
        JM["Jobs module<br/>use cases + states"]
        RAG["RAG module<br/>agent + tools (Go)"]
        WK["Ingestion / classification / indexing modules<br/>Go workers"]
    end

    subgraph MQ["Asynchronous messaging"]
        SB["Azure Service Bus<br/>queues + topics + DLQ"]
    end

    subgraph MEDIA["Media processing — CPU (Python)"]
        DOCL["Docling"]
        OCR["Tesseract OCR"]
        FFM["FFmpeg"]
        CV2["OpenCV"]
        WHSP["faster-whisper"]
    end

    subgraph INF["Model inference — GPU"]
        NIM["NVIDIA NIM<br/>Cosmos-Embed1"]
        VQ["vLLM<br/>Qwen3"]
        VVL["vLLM<br/>Qwen3-VL"]
        VEMB["vLLM / FlagEmbedding<br/>BGE-M3"]
        VRK["vLLM / FlagEmbedding<br/>BGE Reranker v2 M3"]
    end

    subgraph STO["Persistence"]
        BLOB["Azure Blob Storage<br/>originals + derivatives"]
        QDR["Qdrant<br/>text_embeddings / visual_embeddings"]
        TBL["Azure Table Storage<br/>jobs + outbox"]
        QDD["Qdrant Dashboard"]
    end

    subgraph OBS["Observability"]
        MON["Azure Monitor / Log Analytics"]
    end

    EXT1 -->|HTTPS / JSON| API
    EXT2 -->|HTTPS / JSON| API
    API --> JM
    API --> RAG
    API --> WK
    JM --> TBL
    JM --> SB
    SB --> WK
    WK --> TBL
    WK --> DOCL
    WK --> FFM
    FFM --> CV2
    DOCL --> OCR
    WK --> NIM
    WK --> VEMB
    WK --> WHSP
    WK --> VVL
    RAG --> VQ
    RAG --> VVL
    RAG --> VEMB
    RAG --> VRK
    RAG --> QDR
    WK --> BLOB
    WK --> QDR
    QDD -.->|query| QDR
    API -.-> MON
    WK -.-> MON
    RAG -.-> MON
    INF -.-> MON
    STO -.-> MON
```

> In the initial implementation, all Go modules are executed in the same binary (`cmd/api`), and the consumers in `cmd/worker`. The diagram reflects logical boundaries, not separate deployments.

---

## 4. Ingestion and media processing flow

```mermaid
flowchart LR
    UP["File upload<br/>(multipart or URL)"] --> API["API REST (Go)<br/>validates and authenticates"]
    API --> BLOB[("Azure Blob Storage<br/>container: raw")]
    API --> JOB["Jobs module<br/>status = PENDING"]
    JOB --> TBL[("Azure Table Storage<br/>jobs + outbox")]
    JOB --> RELAY["Outbox publisher"]
    RELAY --> SB["Service Bus<br/>queue: ingestion<br/>status = QUEUED"]
    SB --> ROUTE["Ingestion worker (Go)<br/>idempotent + MIME classification"]
    ROUTE --> TBL2[("status = PROCESSING")]

    ROUTE -->|document| D1["Docling<br/>structured extraction"]
    D1 --> D2["Tesseract OCR<br/>when there is no text layer"]
    ROUTE -->|image| I1["OpenCV<br/>preprocessing"]
    ROUTE -->|audio| A1["FFmpeg<br/>normalization"] --> A2["faster-whisper<br/>transcription + timestamps"]
    ROUTE -->|video| V1["FFmpeg<br/>audio + keyframes + segments"]
    V1 --> A2
    V1 --> V2["OpenCV<br/>frame analysis"]

    D2 --> CHUNK["Chunking + metadata<br/>(page, section, offsets)"]
    I1 --> VIS["Visual description<br/>Qwen3-VL"]
    V2 --> VIS
    A2 --> CHUNK

    CHUNK --> EMBT["Text embeddings<br/>BGE-M3 → text_embeddings"]
    VIS --> EMBT
    V1 --> EMBV["Visual embeddings<br/>Cosmos-Embed1 → visual_embeddings"]

    EMBT --> UPS["Idempotent Qdrant upsert<br/>deterministic point ID"]
    EMBV --> UPS
    CHUNK --> DERIV[("Blob: derivatives")]
    UPS --> DONE["status = COMPLETED<br/>progress and traces"]
    DERIV --> DONE
```

| # | Stage | Component | Output |
|---|---|---|---|
| 1 | Receipt and validation | Go API (`ingestion` module) | Original in Blob Storage and a `PENDING` job |
| 2 | Reliable enqueueing | `jobs` module (outbox → Service Bus) | `IngestJobMessage` v1 and a `QUEUED` job |
| 3 | Idempotent consumption and classification | Worker Go (`classification`) | Type of pipeline and job `PROCESSING` |
| 4 | Extraction | Worker Python | Text, structure, frames, normalized audio |
| 5 | Enhancement with models | GPU | Transcripciones, descripciones visuales, embeddings |
| 6 | Text segmentation and text embeddings | Go + BGE-M3 | Segments with metadata and vectors |
| 7 | Indexado | Go (`indexing`) + Qdrant | Points with traceability payload |
| 8 | Store derivatives and close the job | Go → Blob and Table Storage | `COMPLETED` job and updated progress |

The irreversible failures mark the job as `FAILED` with the persisted error; the recoverable ones are retried with backoff, and after exhausting the attempts, they go to the **DLQ**, leaving the job in `FAILED`.

---

## 5. Agentic RAG query flow

### 5.1 Flowchart

```mermaid
flowchart TD
    Q["User query<br/>(text or multimodal reference)"] --> API["API REST (Go)<br/>validates + starts agent session"]
    API --> AG["RAG agent (Go)<br/>reasoning loop + limits"]

    AG --> QE["Query embedding<br/>BGE-M3"]
    QE --> SRCH["Qdrant vector search<br/>top-k + tenant_id filters"]
    SRCH --> RRK["RRF<br/>rank fusion across embedding spaces"]
    RRK --> RER["Text reranking<br/>BGE Reranker v2 M3"]
    RER --> CTX["Context assembly<br/>fragments + source metadata"]

    CTX --> LLM["Qwen3 (vLLM)<br/>reasoning and planning"]
    LLM --> DEC{"Tool required?"}

    DEC -->|"yes: tool_call"| TOOL["Tool runner (Go)<br/>allowlist + argument validation"]
    TOOL --> T1["search_documents<br/>search_images<br/>search_audio"]
    TOOL --> T2["search_video_scenes<br/>Cosmos-Embed1"]
    TOOL --> T3["describe_image<br/>Qwen3-VL"]
    TOOL --> T4["transcribe_audio<br/>faster-whisper"]
    TOOL --> T5["retrieve_original_file<br/>get_document_fragment"]
    T1 --> SRCH
    T2 --> RRK
    T3 --> CTX
    T4 --> CTX
    T5 --> CTX

    DEC -->|no| ANS["Grounded answer<br/>+ references to original sources"]
    ANS --> AUD["Traces: request_id / job_id / tenant_id"]
```

Initial tools (closed and expandable by configuration):

| Tool | Purpose |
|---|---|
| `search_documents` | Textual recovery in `text_embeddings` (BGE-M3) |
| `search_images` | Image description and metadata recovery |
| `search_audio` | Transcription recovery and audio fragments restoration |
| `search_video_scenes` | Scene recovery in `visual_embeddings` (Cosmos-Embed1) |
| `describe_image` | Custom description with Qwen3-VL |
| `transcribe_audio` | Demanding transcription with faster-whisper |
| `retrieve_original_file` | Signed reference to the original in Blob Storage |
| `get_document_fragment` | Concrete fragment with context and offsets |

### 5.2 Sequence

```mermaid
sequenceDiagram
    participant C as External client
    participant A as API Go (Gin)
    participant G as RAG agent (Go)
    participant E as BGE-M3
    participant Q as Qdrant
    participant R as BGE Reranker v2 M3
    participant L as Qwen3 (vLLM)

    C->>A: POST /v1/queries
    A->>G: start session (tenant_id, request_id, limits)
    G->>E: query embeddings
    E-->>G: vector
    G->>Q: search(top_k, tenant_id filters)
    Q-->>G: candidates per collection
    G->>G: RRF rank fusion
    G->>R: rerank text candidates
    R-->>G: reranked candidates
    loop Agent loop (iteration, call, token and time limits)
        G->>L: chat.completions(messages, tools)
        L-->>G: tool_call | answer
        alt allowed tool_call
            G->>Q: validate and execute tool
            Q-->>G: results
            G->>R: rerank text results
            R-->>G: updated context
        else final answer
            G-->>G: end loop
        end
    end
    G-->>A: answer + references + traces
    A-->>C: 200 JSON (streaming-ready)
```

Agent's responsibilities department

- **Qwen3** reasons, plans, and selects tools. Does not execute anything.
- **Go** validates parameters, authorizes, executes and limits (iterations, calls, tokens, time).
- **BGE Reranker v2 M3** reorders only textual content; it does not apply to visual vectors.
- The agent does not execute code, commands, SQL nor arbitrary queries.
- The architecture is prepared for **streaming responses** (step 1: complete response; step 2: streaming channel), without compromising the current contract.

---

## 6. Repository structure (monorepo)

Adaptation of the proposed structure to existing content. **The Go module remains at the root**: the repository `mar-backend` is the Go module (`module mar-backend`, `go.mod` in the root) and moving it to `backend/` would require renaming a module with no functional benefit. Decision recorded in `docs/adr/0005-monorepo-structure.md`.

```text
mar-backend/                      # monorepo root
├── cmd/
│   ├── api/                      # HTTP server binary
│   └── worker/                   # Azure Service Bus consumer binary
├── internal/
│   ├── api/                      # HTTP server, middleware, router and responses
│   ├── platform/                 # shared infrastructure without business logic
│   │   ├── config/               # configuration loading and validation
│   │   ├── logging/              # slog + correlation fields
│   │   ├── ids/                  # unique identifier generation
│   │   ├── apierr/               # error taxonomy and HTTP mapping
│   │   ├── accelerator/          # accelerator detection (GPU/CPU) for inference engines
│   │   ├── storefactory/         # storage adapter composition
│   │   ├── servicebus/           # Azure Service Bus client
│   │   └── health/               # liveness and readiness checks
│   ├── ingestion/                # resource upload, enqueueing and document worker
│   ├── processing/               # extraction, indexing and retrieval
│   ├── rag/                      # agent, limits and allowed tools
│   └── storage/                  # storage adapters implementing ports
│       ├── tenantstore.go        # required tenant isolation wrapper for vector storage
│       ├── blob/                 # Azure Blob Storage
│       ├── table/                # Azure Table Storage
│       └── qdrant/               # Qdrant (collections, upsert and search)
├── contracts/
│   ├── openapi/                  # canonical public contract
│   └── events/                   # versioned internal message schemas
├── workers/
│   └── media/                    # modular Python worker (documents / images / audio / video)
│       ├── server.py
│       ├── documents.py
│       ├── images.py
│       ├── video.py
│       ├── transcription.py
│       ├── visual_embeddings.py
│       └── requirements.txt
├── deploy/
│   ├── compose/                  # Docker Compose definitions
│   ├── docker/                   # Dockerfiles and startup scripts
│   ├── scripts/                  # model startup scripts
│   └── servicebus/               # Service Bus emulator configuration
├── docs/
│   ├── api/                      # Postman collection
│   ├── ARCHITECTURE.md
│   ├── ROADMAP.md
│   └── adr/
├── .gitignore
├── README.md
├── go.mod
└── go.sum
```

Internal structure of a Go module

Each module owns its data and exposes a single public surface. Empty subfolders are avoided: subpackages appear only when they contain actual code.

```text
internal/jobs/
├── job.go          # entity + states + transition rules (pure domain)
├── repository.go   # persistence port (interface)
├── service.go      # use cases
├── memory.go       # in-memory adapter (development and testing)
└── table.go        # Azure Table Storage adapter
```

Dependency rules:

- `cmd/*` → modules → `platform`.
- A module does not access internal repositories of another module: communication is done via public interfaces of the module or via events.
- `platform` No matter any business module.
- The adapters (`storage/`, `inference/`) implement ports defined by the modules (dependency inversion).
- Prohibited circular departments; it is verified in CI.

---

## 7. Component communication

### 7.1 Interface matrix

| Source | Destination | Mode | Protocol | Contract |
|---|---|---|---|---|
| External application | API Go | Synchronous | HTTPS / REST JSON | OpenAPI 3 (`/v1/...`) |
| Module `ingestion` | Azure Blob Storage | Synchronous | HTTPS (`azblob`) | Contenedores `raw`, `derived`, `frames`, `transcripts` |
| Module `jobs` | Azure Table Storage | Synchronous | HTTPS (`aztables`) | Entities `job` and `outbox` with ETag |
| Module `jobs` | Service Bus | Asynchronous (outbox + relay) | AMQP (`azservicebus`) | `IngestJobMessage` v1 |
| Go worker | Python media worker | Asynchronous or synchronous | Service Bus / internal HTTP | `ProcessRequest` / `ProcessResult` v1 |
| Go worker / Go agent | Inference engines (GPU) | Synchronous | HTTP REST | OpenAI-compatible API (chat, embeddings, score, transcription) |
| Module `indexing`/`search` | Qdrant | Synchronous | gRPC (`qdrant/go-client`) | Collections + versioned payload; access only through port `TenantVectorStore` (§ 11.5) |
| Todos | Azure Monitor | Asynchronous | logs estructurados + OTLP | JSON with `request_id`, `job_id`, `tenant_id` |

### 7.2 Synchronous criterion against asynchronous

- Synchronous (HTTP): low latency and immediate response - agent queries, query embeddings, brief description of an image.
- Async (Service Bus): heavy and variable duration operations - ingestion, transcription, frame extraction, mass indexing. The client receives a `job_id` and queries status or receives a notification.

### 7.3 Contracts and guarantees

| Aspect | Decision |
|---|---|
| Public contract | OpenAPI 3 as source of truth; version in the path (`/v1`) |
| Internal contract | Explicit JSON schemas in `contracts/events/` with the `schema_version` field |
| Identificadores | `resource_id`, `job_id`, `fragment_id`, `request_id` generated by the backend |
| Idempotencia | Idempotent consumers; `point_id` deterministic in Qdrant; message-based idempotency key |
| Delivery | At least once. Redelivery is expected and duplicates are tolerated. |
| Retries | Bounded exponential backoff, `maxDeliveryCount` and a dead-letter queue |
| Reliable publication | Outbox pattern in Table Storage + publication relay (see § 12) |
| Concurrency | Conditional updates using ETags |
| Correlation | Obligatory propagation of `request_id`, `job_id` and `tenant_id` |
| Multi-tenant | `tenant_id` required in Blob, Table Storage, Qdrant and messages; isolation of Qdrant imposed by construction (§ 11.5) |
| Model replacement | Go interfaces (`Embedder`, `Transcriber`, `VisionModel`, `ChatModel`, `Reranker`); the engine is a detail of the adapter |
| Inference failure | Timeouts, bounded retries, model-based circuit breakers, and explicit degradation (e.g., response without rerank) |

### 7.4 Expected inference endpoints

| Model | Endpoint | Format |
|---|---|---|
| Qwen3 | `POST /v1/chat/completions` with `tools` | OpenAI-compatible (`tool_calls`) |
| Qwen3-VL | `POST /v1/chat/completions` with multi-modal content | OpenAI-compatible |
| BGE-M3 | `POST /v1/embeddings` | OpenAI-compatible |
| BGE Reranker v2 M3 | `POST /v1/score` or `/rerank` | Cross-encoder query and document |
| Cosmos-Embed1 (NIM) | `POST /v1/embeddings` with `request_type` | `query` / `bulk_text` / `bulk_video` |
| Faster-Whisper | `POST /v1/audio/transcriptions` | Timestamped transcription |

The adapters are configured by logical name (`MAR_MODEL_QWEN3_URL`), so changing the engine does not affect business logic.

---

## 8. CPU / GPU separation

| Component | CPU | GPU | Rationale |
|---|---|---|---|
| API REST (Go + Gin) | ✅ | — | I/O and validation |
| Modules `jobs`, `ingestion`, `classification`, `indexing`, `search`, `rag` | ✅ | — | Arrangement, rules and recovery |
| Azure Blob / Table / Service Bus / ACR / Monitor | ✅ (managed) | — | Managed services |
| Qdrant | ✅ | Optional | CPU indexing and search. Consider a GPU if volume justifies it. |
| Docling, Tesseract, FFmpeg, OpenCV | ✅ | — | Deterministic processing |
| **BGE-M3** | — | ✅ | Intensive and high volume tensor computation |
| **BGE Reranker v2 M3** | Supported | ✅ (recommended) | 0.6B parameters. CPU is viable under light load. |
| **Qwen3** | — | ✅ | LLM inference |
| **Qwen3-VL** | — | ✅ | Multimodal inference |
| **Cosmos-Embed1** (NIM) | — | ✅ | Requires an NVIDIA GPU (approximately 40 GB or more recommended) |
| **Faster-Whisper** | Supported | ✅ (recommended) | Use a GPU for batches and CPU as a fallback. |

Design consequences:

- **Two independent scaling plans:** the CPU plan scales by depth of queue and HTTP latency; the GPU plan scales by utilization and inference queue.
- The models scale by the actual inference load (batching of batches), not by the number of HTTP requests from the client.
- Controlled degradation: With the GPU plane saturated, the ingestion continues to be accepted (the jobs wait in line) and queries can be served without re-ranking or with `top-k` reduced.

---

## 9. Local development and Azure deployment

### 9.1 Local development

Objective: reproduce the system without GPU and without contracting Azure resources, with explicit local substitutes and explicit mocks.

| Requirement | Local substitute |
|---|---|
| Qdrant | Official Qdrant 1.20.x container and Dashboard |
| Azure Blob Storage | Azurite (Blob emulator) |
| Azure Table Storage | Azurite (emulator of Table) |
| Azure Service Bus | Service Bus emulator; if it does not cover the scenario, remote development instance |
| Azure Container Registry | Not applicable locally |
| Monitores | Logs estructurados a stdout |
| GPU inference | Configurable external endpoint or development mock adapters |

Projected composition in `deploy/compose/compose.yaml`. Implemented in the
Phase 2 (profile `app` for the backend Go):

```text
services: qdrant, azurite, api (Go backend, profile `app`)
pending:   servicebus, worker, media (Phases 3–4)
inference: external URL or mocks; mocks are disabled in production
```

Local implementation notes:

- Internal network `mar`: within Compose the services are directed by
  Service name (`http://qdrant:6334`, `http://azurite:10000/...`), never
  by `localhost`.
- **Health checks** of container for Qdrant, Azurite and the backend (through
 `bash`/`node`/`wget`, as available in each image). The `api` service waits for Qdrant and
  Azurite remain healthy.
- **Azurite** is executed with `--skipApiVersionCheck`: the Azure SDK for Go
  sends a newer API version (`x-ms-version`) than the one recognized by
  the image of the emulator. Only affects the local environment.

Local environment rules:

- **Inference mocks** identified explicitly and activated only with explicit development configuration; the binary **rejects** the mocks if the environment is `production`.
- The DTO is validated against `contracts/openapi` and `contracts/events`.
- The difference between the client Qdrant and the server version should not exceed 1.
- This phase does not download model weights or provision Azure infrastructure.

### 9.2 Deployment in Azure

| Recurso | Use in MAR | Design notes |
|---|---|---|
| Resource Group by Environment | Logical container | `dev` / `staging` / `prod` separados |
| Azure Container Registry | Images for `mar-api`, `mar-worker`, `mar-media` and the inference engines | Immutable commit tags and vulnerability scanning |
| Container Apps Environment (CPU) | API, workers Go, media worker | Event-driven scaling (KEDA) and zero; `minReplicas` for the API |
| Container Apps (GPU serverless) | Point charges or burst charges on GPU | Without node management |
| AKS (pools GPU) | Persistent GPU inference (vLLM, NIM) | GPU node scaling |
| Azure GPU VM | Alternative isolated for specific models | Pending sizing |
| Azure Blob Storage | `raw`, `derived`, `frames`, `transcripts` | Life cycle and storage encryption |
| Azure Table Storage | `resources`, `jobs` (`outbox` in Phase 3 ) | `PartitionKey = tenant_id`, `RowKey = resource_id`/`job_id`; scaling by partition |
| Azure Service Bus | `ingestion`, `embedding` and `indexing` queues and a notification topic | Dead-letter queue, retries and queue-depth alerts |
| Qdrant | Vectorial service on AKS with persistent disk or managed service | Dashboard only in internal network |
| Azure Monitor + Log Analytics | Metrics, traces and alerts | Warnings: queue depth, p95, GPU usage, error rate |
| Key Vault | Secretos y claves | Managed identity access |
| Virtual Network + Private Endpoints | Isolation of Blob, Table, Service Bus, Qdrant and ACR | Unexposed inference never publicly disclosed |

Deployment flow:

```
Commit ─▶ CI (gofmt + go vet + tests + contract validation) ─▶ build images ─▶ push to ACR
        ─▶ CD (IaC) ─▶ Container Apps (CPU) + AKS/GPU (inference)
        ─▶ post-deployment verification (health, ingestion and query smoke tests)
```

---

## 10. Architectural principles and evolution to microservices

### 10.1 Architectural style

| Principle | Application |
|---|---|
| Hexagonal architecture (Ports & Adapters) | The domain defines ports; `storage/`, `inference/` and the HTTP layer contribute adapters. |
| Pragmatic DDD | A context-bound module with its language and rules; without unnecessary ceremony. |
| Dependency injection | The modules depend on interfaces, never on Azure SDK, Qdrant or specific engines. |
| Layers | Domain → use cases → infrastructure → exposure, with dependencies inside |
| Event-driven architecture | Intake and processing communicate through Service Bus events. |
| Contratos versionados | Internals (`contracts/events`) and externals (`contracts/openapi`) with `schema_version` |
| Under coupling / high cohesion | A module = a responsibility; communication through interfaces or events |
| Independent CPU/GPU scaling | See §8 |
| Without cycles or cross-connections | Prohibited from importing internal repositories of another module |
| Without overengineering | No create interfaces, layers or folders without real and current responsibility. |

### 10.2 Communication between modules today and tomorrow

Today: internal Go interfaces in the same process. Tomorrow: the same ports are implemented with **REST adaptors, gRPC or Service Bus event adapters**, without touching use cases. That is, changing the transport does not change the business logic.

### 10.3 Future microservices and extraction criterion

| Service | Language | Responsibility | Origin module |
|---|---|---|---|
| API Gateway | Go o service managed Azure | Entry point of MAR | — |
| Ingestion Service | Go | Receipt and management of files | `internal/ingestion` |
| Job Service | Go | Jobs, states and retries | `internal/jobs` |
| Classification Service | Go | Classification and routing | `internal/classification` |
| Indexing Service | Go | Indexing and embeddings | `internal/indexing` |
| Search Service | Go | Semantic searches and recovery | `internal/search` |
| Agentic RAG Service | Go | Agents, tools and responses | `internal/rag` |
| Document Service | Python | Document processing | `workers/media` (pipeline `documents`) |
| Image Service | Python | Image processing | `workers/media` (pipeline `images`) |
| Audio Service | Python | Audio processing | `workers/media` (pipeline `audio`) |
| Video Service | Python | Video processing | `workers/media` (pipeline `video`) |

**Are not created now.** They are implemented as modules and are extracted only when there is a real need for scaling, isolation, or independent deployment. Extraction is justified when: the module has a clearly distinct resource profile, changes at its own pace, requires security isolation, or needs to be scaled separately.

In distributed architecture, **each service has its own data and exposes contracts**; direct access to other services' private stores is prohibited.

---

## 11. Vector storage strategy (Qdrant)

### 11.1 Collections

| Collection | Model | Contents |
|---|---|---|
| `text_embeddings` | BGE-M3 | Documents, audio transcripts, and visual descriptions generated by Qwen3-VL |
| `visual_embeddings` | Cosmos-Embed1 | Scene and visual fragments of video |

Separating by model is **required**: never compare vectors generated by different models, because their spaces are not comparable.

### 11.2 Named vectors

`text_embeddings` can contain **named vectors** to represent the different outputs of BGE-M3:

| Name | Type | Use |
|---|---|---|
| `dense` | Dense | Primary semantic retrieval |
| `sparse` | Sparse | Lexical retrieval (term matching) |
| `colbert` | multivector | Late interaction reordering |

Engine support varies. FlagEmbedding can produce dense, sparse and multivector outputs. vLLM exposes dense retrieval through the OpenAI embeddings API. Verify which named vectors are available when deploying the chosen engine and reflect that in the collection configuration.

The dense dimension of BGE-M3 (1024) and that of Cosmos-Embed1 are confirmed by deploying each container; they are recorded in the configuration and validated against the existing collection upon startup.

### 11.3 Mandatory metadata by point

| Field | Description |
|---|---|
| `resource_id` | Original resource identifier |
| `fragment_id` | Fragment identifier (deterministic) |
| `tenant_id` | Tenant identifier (filter required) |
| `content_type` | Content type: document, image, audio, video, transcription, visual description |
| `source_uri` | Reference to the original file in Blob |
| `page` / `section` | Page or section, when appropriate |
| `start_ms` / `end_ms` | Start and end timestamps, where applicable |
| `model_id` / `model_revision` | Model and revision used to generate the vector |
| `processed_at` | Processing date |
| `derived_uri` | Reference to stored derivatives in Blob |

Indices of payload are created at least on `tenant_id`, `resource_id`, and `content_type`, since they are constant filters.

### 11.4 Integration rules

- `point_id` deterministic (derived from `resource_id` + `fragment_id` + `model_id`), which makes the upsert idempotent against re-deliveries.
- The visual descriptions of Qwen3-VL are indexed as text with BGE-M3 in `text_embeddings`, maintaining the link to the original frame.
- The original visual fragments are processed with Cosmos-Embed1 according to the formats supported by the model.
- The combination of results from different spaces is done by **fusion of rankings (RRF)**, never comparing direct scores.
- The **textual reranker** works only on textual content.

### 11.5 Mandatory isolation by tenant

The multi-tenant isolation in Qdrant **cannot depend on the caller**: it is a property of the code, not a convention. To make it mandatory *by construction*, a wrapper is used over the vector port.

- Business port `TenantVectorStore` (`internal/storage`): all data operations (`Upsert`, `Search`, `Get`, `DeleteByIDs`, `DeleteByFilter`, `Scroll`, `Count`) require the `tenantID` as mandatory first parameter in their signature. It is not possible to invoke them without declaring the tenant.
- Raw adapter `VectorStore`: the low-level interface that implements `internal/storage/qdrant`. It does not implement `TenantVectorStore`; it applies exactly the filter received and does not impose isolation. Therefore, it cannot be injected where the business code expects the secure port: the compiler prevents it.
- Package `TenantStore` (`internal/storage/tenantstore.go`): implements `TenantVectorStore` and delegates to the raw adapter. It is the only point by which the business accesses Qdrant (`cmd/api` and `cmd/worker` build it with `storage.NewTenantStore(...)`).
- Filter injection: `Search`, `Scroll`, `Count` and `DeleteByFilter` always add a condition `tenant_id == <authorized>` in `Must` and remove any condition on `tenant_id` that the caller provides (`Must`, `Should` or `MustNot`). A caller filter cannot override or bypass the mandatory filter.
- Validation of payload: in `Upsert`, if a point declares a `tenant_id` different from the authorized one it is rejected (`ErrTenantMismatch`); if it does not declare it, it is filled with the authorized one.
- Identifier protection: before writing, it is checked that the `point_id` do not already belong to another tenant; reusing an external identifier is rejected and does not overwrite data.
- Invalid tenant rejection: any operation with an empty or malformed tenant is rejected (`ErrInvalidTenant`) before touching Qdrant. Validation replicates the HTTP middleware HTTP validation as a depth defense.
- Compatibility: does not change the payload schema nor the field names; the field `tenant_id` already existed, so the indexed data remains valid.

The tenant is an operation parameter, not a field of the wrapper: the `Pipeline` is a single component that handles multiple tenants, therefore the scope cannot be fixed in the construction.

---

## 12. Job management and asynchronous processing

### 12.1 Responsibility distribution

- **Azure Table Storage**: source of truth for the state and operational metadata of the job.
- **Azure Service Bus**: message transport. Azure Table Storage owns job state.
- Qdrant: vector index. **No** is used as a transactional database for jobs.

Design keys of the entity: `PartitionKey = tenant_id`, `RowKey = job_id`. This groups the works of a tenant in the same partition, which allows **transactional batch operations within the partition** (necessary for the outbox pattern).

### 12.2 States and transitions

```mermaid
stateDiagram-v2
    [*] --> PENDING
    PENDING --> QUEUED : message published
    QUEUED --> PROCESSING : consumed
    PROCESSING --> COMPLETED : result persisted
    PROCESSING --> QUEUED : retry (backoff)
    PROCESSING --> FAILED : unrecoverable error or retries exhausted
    PENDING --> CANCELLED : cancellation
    QUEUED --> CANCELLED : cancellation
    PROCESSING --> CANCELLED : cancellation
    FAILED --> QUEUED : explicit reprocessing
    COMPLETED --> [*]
    CANCELLED --> [*]
    FAILED --> [*]
```

States: `PENDING`, `QUEUED`, `PROCESSING`, `COMPLETED`, `FAILED`, `CANCELLED`. Unlisted transitions are rejected in the domain.

### 12.3 Implementing mechanisms progressively

| Mechanism | Approach |
|---|---|
| Persistence of states | Entity `job` in Table Storage with `progress`, `stage`, `attempts`, `last_error` |
| Unique identifiers | `job_id` generated by the backend; `point_id` deterministic |
| Idempotencia | Message-based idempotency key + deterministic upsert in Qdrant |
| Retries | Bounded exponential backoff and a persisted `attempts` counter |
| DLQ | Dead message queue with reason and `job_id` for reprocessing |
| Failure recovery | Reconciliation scan that detects jobs in `PROCESSING` without progress |
| Concurrency control | Conditional updates by **ETag**; conflict → retry |
| Cancellation | `POST /v1/jobs/{id}/cancel`; the worker checks the status before each stage |
| Progress | Update `stage` and `progress` at each phase, with a timestamp |
| Reconciliation | Periodic comparison between persisted state and published messages |
| Reliable publication | **Outbox** (see §12.5) |

In phase 3, `COMPLETED` indicates that the worker verified the size and the SHA-256.
from the original and classified its type of pipeline. The resource remains in `STORED`.
The retry maintains the state `PROCESSING` and records the stage.
`retry_scheduled`. The relay recovers interrupted attempts when expires
reservation of the worker and returns to publish old deliveries without consuming. Extraction and indexing are incorporated in phases.
posteriores.

### 12.4 Document processing and recovery

The original is preserved in `raw`. The worker Go reserves the work with a
Etag and renew its reservation in Table Storage. The consumer also renew
the message is blocked in Service Bus when a stage takes longer than
habitual. Each stage records a name and progress. The API exposes
`error_stage` and `error_code` in work queries.

Go transmit the original to the Python extractor via internal HTTP. The extractor
Check your SHA-256 before processing it. Docling 2.81.0 extracts PDF, DOCX and
PPTX. Tesseract performs OCR on PDF in Spanish and English. openpyxl preserves
the cell references in XLSX and the CSV reader preserves the row.
The extractor sets limits on size, pages, cells and fragments. The
associated metadata depends on the format.

The extraction is saved as `fragments.json` in `derived`, under a path
bound to the resource, the SHA-256 of the original and the extraction version. The
embeddings are written in batches of up to eight, also in `derived`, under
the review of the model. The checkpoints are written without overwriting and are
validate when reading them. If there are two concurrent writers, it is reused.
checkpoint that was saved first.

Phase 4 uses 1024-dimensional dense BGE-M3 embeddings. The local environment
uses Text Embeddings Inference 1.9 on NVIDIA and CPU, and Infinity with PyTorch
ROCm on AMD. The engines request revision
`5617a9f61b028005a4858fdac845db406aefb181` and apply CLS pooling. Go uses
`/v1/embeddings` for fragments and queries. The same integration supports vLLM
when it exposes that contract with the same weights and pooling.

Qdrant uses deterministic point IDs derived from tenant, resource, index version
and fragment position. The worker can retry an interrupted write using the
persisted vectors. Once all batches are uploaded, it enters the publishing stage
using an ETag and marks the resource `PROCESSED` with its index version. Search
filters by tenant and version and checks that the resource was published.
The publishing stage closes the cancellation window to prevent publication from
a cancelled job. Jobs completed in Phase 3 can be indexed through
`POST /v1/resources/{id}/index`.

The outbox retries transient failures after 5 and 10 seconds. An invalid document
goes directly to `FAILED`. A persistent failure ends on the third attempt. The
failure reason is stored in Azure Table Storage and sent to the dead-letter queue.
The relay recovers abandoned attempts when their reservation expires.
Checkpoints survive worker restarts while Blob Storage remains available.

#### Files of phase 4

| File | Function |
|---|---|
| `workers/media/server.py` | Private HTTP service. Receives the original, limits its size, checks the SHA-256, and classifies errors from the extractor. |
| `workers/media/documents.py` | Selection of extractor, OCR, fragmentation, and references to pages, sections, sheets, and cells. |
| `workers/media/requirements.txt` | Versions of the extraction dependencies used by the container. |
| `workers/media/test_documents.py` | Tests of origin between pages, cell blocks and empty documents in CSV files. |
| `deploy/docker/media.Dockerfile` | Python CPU image with PyTorch, Docling dependencies, and Tesseract languages. |
| `deploy/compose/compose.documents.yaml` | Activate the document flow and display the extractor, TEI, and its model volumes. |
| `deploy/compose/compose.documents.gpu.yaml` | Gives TEI access to the selected NVIDIA GPU. |
| `deploy/compose/compose.documents.amd.yaml` | Configure Infinity with PyTorch ROCm and give access to the computing device and the graph device of the AMD GPU. |
| `deploy/docker/embeddings-amd.Dockerfile` | Install Infinity and the PyTorch ROCm packages from the detected AMD architecture. |
| `deploy/docker/start-rocm-embeddings.sh` | Execute a real operation with ROCm before starting Infinity. |
| `deploy/scripts/start-documents.sh` | Detects GPUs from Docker, waits until the model is healthy, and applies the CPU alternative in automatic mode. |
| `Makefile` | Commands for building, starting, consulting and stopping the document stack. |
| `internal/processing/clients.go` | Clients of the extractor and of `/v1/embeddings`, with validation of vector shape and dimensions. |
| `internal/processing/configuration.go` | Connect the storage and inference adapters from the Go configuration. |
| `internal/processing/pipeline.go` | Checkpoints, batch calls to the model, deterministic upserts, and resource publication. |
| `internal/processing/search.go` | Semantic recovery with version filter and source references; the tenant isolation is applied by the wrapper `TenantStore`. |
| `internal/processing/pipeline_test.go` | Tests for model failure and Qdrant recovery, visibility, cancellation, and isolation. |
| `internal/ingestion/ingestion.go` | Select documentary works when uploading and include the reindexing of existing originals. |
| `internal/ingestion/worker.go` | Route the work to the corresponding flow and recover interrupted deliveries and attempts. |
| `internal/ingestion/index_worker.go` | Controls stages, progress, reservation, publication, cancellation, and document retries. |
| `internal/platform/servicebus/servicebus.go` | Reapply the message block during work and apply its settlement according to the result. |
| `internal/platform/config/config.go` | Validate activation, URLs, model review, and expected dimensions. |
| `internal/api/resources.go` | Implement search and reindexing with request validation. |
| `internal/api/router.go`, `router_test.go` | Registers the endpoints and keeps the pending route test proof on `/v1/queries`. |
| `internal/api/ingestion.go` | Explain type of work, error stage, and index version. Share the validation of idempotency. |
| `cmd/api/main.go`, `cmd/api/deps.go` | Connect the search with the API and prepare the version index in Qdrant. |
| `cmd/worker/main.go` | Connect the documentary flow with the Go worker and its Qdrant client. |
| `internal/storage/job.go`, `resource.go`, `table/table.go` | Persisting the error stage, the start of publication, and the index version. They admit previous phase rows. |
| `internal/storage/payload.go`, `vectorstore.go`, `tenantstore.go`, `qdrant/qdrant.go` | Add version to the payload and pagination to the search, and define the vector port and its mandatory encapsulation wrapper per tenant. |
| `contracts/openapi/openapi.yaml` | Public search contract, reindexed and additional fields. |
| `README.md`, `docs/ROADMAP.md`, `docs/adr/0003-inference-engines.md` | Test instructions, phase status, and local embedding engine decision. |

### 12.5 Reliable publication (outbox)

Azure Table Storage does not offer transactions between partitions, but **does** allow atomic operations within the same partition. As `PartitionKey = tenant_id`:

1. The job (`QUEUED`) is written and, in the same transactional batch of the partition, an entry is made in `outbox`.
2. A relay of publication reads `outbox`, publishes in Service Bus and marks the entry as sent (with ETag).
3. If the publication fails, the entry remains and is retried: at least once, with idle consumers.

This guarantees that no message is lost when the job writing has succeeded, and that no message is published for an nonexistent job.

---

## 13. Initial API contracts

Expected endpoints, with their actual state in implementation. **The non-implemented endpoints respond `501 Not Implemented` with an explicit error body: never return fake data.**

| Method | Path | Purpose | Status |
|---|---|---|---|
| `GET` | `/health/live` | Life process probe | Implementado |
| `GET` | `/health/ready` | Availability check with registered checks | Implementado |
| `POST` | `/v1/resources` | Increase of a resource and creation of work | Implementado |
| `GET` | `/v1/resources/{id}` | Metadata query of a resource | Implementado |
| `GET` | `/v1/jobs/{id}` | State, progress and errors of a work | Implementado |
| `POST` | `/v1/jobs/{id}/cancel` | Cancellation of a job | Implementado |
| `POST` | `/v1/resources/{id}/index` | Index an original file already in storage | Implemented |
| `POST` | `/v1/search` | Direct semantic search | Implementado |
| `POST` | `/v1/queries` | Query with Agentic RAG | Implementado |

Cross-references: JSON, `X-Request-ID` input and output, `tenant_id` required, errors with the same schema (`code`, `message`, `details`, `request_id`), request and body size limits, explicit timeouts.

---

## 14. Model and engine compatibility

Validation performed against the official documentation of each engine. The specific versions of weights and engines are fixed and verified when deployed, and are recorded in `docs/ROADMAP.md`.

| Model | Proposed engine | Compatibility | Verified observations |
|---|---|---|---|
| **Cosmos-Embed1** | NVIDIA NIM | ✅ Confirmada | Specific NIM (`nvidia/cosmos-embed1`); HTTP/REST compatible with OpenAI Embeddings; `request_type` = `query`/`bulk_text`/`bulk_video` (up to 64 items per video request); requires NVIDIA GPU (A100/H100/L40S/L4/H20/L20); ~40 GB of VRAM recommended |
| **Faster-Whisper** | Python + CTranslate2 | ✅ Confirmada | Reimplementation of Whisper on CTranslate2; size-based loading (`large-v3`, `distil-large-v3`); converts custom Whisper models. **Does not expose REST API by itself** → integrates via Python worker or compatible transcription server (see `inference/whisper/`). |
| **BGE-M3** | TEI and Infinity with ROCm in local, vLLM / FlagEmbedding as deployment alternatives | ✅ Dense output validated in CPU and AMD Radeon RX  9060  XT | Phase 4 uses `/v1/embeddings` and 1024 dimensions. Dispersed and multi-vector outputs require configuring and validating the corresponding engine. |
| **Qwen3-VL** | vLLM | ✅ Confirmada | Supported (`vllm serve Qwen/Qwen3-VL-8B-Instruct`, also 32B); requires `--max_model_len` adjusted to VRAM budget |
| **Qwen3** | vLLM | ✅ Confirmada | Supported (`vllm serve Qwen/Qwen3-32B`, `--tensor-parallel-size`); variants MoE and quantized FP8 validated. Qwen3-32B in BF16 ≈ 73 GB → GPU of 80 GB or tensor-parallel |
| **BGE Reranker v2 M3** | FlagEmbedding / vLLM | ✅ Confirmed | XLM-RoBERTa cross-encoder, 0.6B parameters, Apache-2.0. FlagEmbedding uses `FlagReranker`; vLLM uses the `score` task. CPU is viable under light load. |

**Conclusiones**

- The selected engines cover all six models. The project does not build custom Python inference servers.
- **Restricted Exception:** faster-whisper is integrated as an inference container/worker because the library does not expose REST API.
- vLLM serves Qwen3, Qwen3-VL and BGE-M3 and is a candidate for the reranker. This reduces operational overhead.
- The models are kept **decoupled from business logic** through adapters and interfaces.
- Qdrant Compatibility: keep the client to a minor version or lower than the server (`go-client v1.20.2` ↔ Qdrant 1.20.x ).
- Pending: validate **licenses**, endpoints, input/output formats, and hardware requirements with the specific reviews chosen.

---

## 15. Security and ENS Alta

The design follows the catalog in **Annex II of ENS (RD 311/2022)** for the high category and its additional requirements. The organization will select the authentication mechanisms to integrate through the available extension points.

### 15.1 Cross-cutting measures included from the start

| Measure | Implementation in MAR |
|---|---|
| Input validation | Validation of DTO, routes and parameters; constrained types and sizes |
| Secure configuration management | Typed and validated configuration at boot; no secrets in the repository; Key Vault in Azure |
| Tenant isolation | `tenant_id` required in Blob, Table Storage, Qdrant and messages; in Qdrant it is imposed **by construction** through port `TenantVectorStore` and wrapper `TenantStore` (§ 11.5) |
| Traceability | Traceability file → fragment → result |
| Structured logging | JSON via `log/slog` |
| Correlation identifiers | `request_id`, `job_id`, `tenant_id` propagated by context |
| Error management | Unique error taxonomy; no internal client detail leaks |
| Limits | Maximum file size, body size, and request size; iteration limits, token limits, and agent time limit |
| Timeouts | Explicit timeouts in input, inference, and storage clients |
| Prevention of exposure of secrets | Log entry editing; no credentials in messages nor traces |
| Contract validation | Versioned contracts validated in CI and in tests |
| Access control to tools | White list; only Go executes; the model only proposes |

### 15.2 Untrusted content

Treat documents, images, audio and transcripts as **untrusted content**. Mark retrieved content as data and keep it separate from instructions. Only allowlisted tools can run, and Go validates parameters regardless of what the model requests.

### 15.3 Encryption, network and continuity

Production requirements include TLS in transit, encryption at rest for Blob Storage, Table Storage, Qdrant and queues, keys in Key Vault, and private networking and endpoints for inference. They also include Qdrant and Blob backups with defined RPO/RTO and Azure Monitor alerts.

### 15.4 Compliance status

**ENS Alta compliance is neither certified nor complete.** The measures will be implemented and validated in phases. Status is tracked in `docs/ROADMAP.md` and the relevant ADRs.

---

## 16. Open questions

| # | Question | Impact |
|---|---|---|
| 1 | GPU sizing (type and number of GPUs per model; vLLM versus NIM) | Cost, latency, and choice between Container Apps GPU, VM GPU, or AKS |
| 2 | Qdrant hosting (self-managed on AKS or managed service) | Operation, backups and ENS |
| 3 | Exact versions of models, engines and licenses | Must be fixed and validated before deploying inference |
| 4 | Available BGE-M3 outputs according to engine (dense/sparse/multivector) | Collection configuration `text_embeddings` |
| 5 | Vector dimension of Cosmos-Embed1 variant | Configuration of `visual_embeddings` |
| 6 | Authentication and Authorization Policy | Pending corporate ENS Alta requirements |
| 7 | Fragmentation Strategy (chunk size, overlap) | Quality of RAG |
| 8 | Agent budget (iterations, calls, tokens, time) | Cost and latency |
| 9 | Azure Table Storage versus alternatives for job state | It is an initial proposal; it will be reassessed if complex transactional needs arise. |
| 10 | Local Service Bus emulator behavior | Scope of development environment |

---

## 17. References

- NVIDIA NIM - Cosmos Embed1: introduction, reference of API and performance.
- NVIDIA Tao Toolkit - Cosmos-Embed1 (hardware requirements).
- SYSTRAN / OpenNMT — faster-whisper y CTranslate2.
- vLLM - supported models, pooling models (`embed`) and scoring models (`rerank`).
- BAAI — FlagEmbedding, BGE-M3 and the BGE Reranker v2 family.
- Qdrant - documentation of updates and compatibility of SDK.
- Docling - supported formats and document conversion.
- Microsoft Learn — Azure Container Apps (GPU serverless), Blob Storage, Table Storage, Service Bus, Monitor y Azurite.
- CCN-CERT – National Security Scheme (RD 311/2022), Appendix II and application guides.
