# MAR Backend

MAR ingests documents, images, audio and video, indexes their evidence and
answers questions with citations to the original resources. The local
deployment runs as nine services in a single Docker Compose project named
`mar-backend`. The API is the public entry point and the application services
communicate over the Compose network.

## Service layout

| Service | Compose containers | Responsibility |
|---|---|---|
| API gateway | `api` | Serves the public `/v1` routes and forwards the validated tenant and request ID. |
| Resources and ingestion | `resources` | Validates uploads, handles idempotency, stores originals in Blob and owns the resource catalog and job submission journal. |
| Jobs | `jobs` | Owns job status, progress, cancellation, leases, retries and the transactional outbox in Azure Table Storage. Publishes work to Service Bus. |
| Documents | `worker-documents`, `media-documents` | Consumes the `documents` queue and extracts text, tables and page or cell references. |
| Images | `worker-images`, `media` | Consumes the `images` queue and extracts OCR text, descriptions and visual evidence. |
| Audio | `worker-audio`, `media-audio` | Consumes the `audio` queue and produces timestamped transcripts. |
| Video | `worker-video`, `media-video` | Consumes the `video` queue and produces timestamped transcripts and frame evidence. |
| Index and search | `index` | Generates embeddings, owns Qdrant access and publishes the active searchable version. |
| RAG | `rag` | Retrieves and reranks evidence, generates answers and validates citations. |

Each format service consists of a Go queue consumer and a private Python
extractor. The stack also runs `worker` for the `ingestion` queue. Jobs for
supported formats use the four dedicated queues above.

```mermaid
flowchart LR
    Client["Client"] --> API["API gateway"]
    API -->|"Upload and reindex"| Resources["Resources and ingestion"]
    API --> Jobs["Jobs"]
    API -->|"Search"| Index["Index and search"]
    API -->|"Question"| RAG["RAG"]
    Resources --> Jobs
    Jobs --> Bus["Service Bus"]
    Bus --> Processors["Documents, Images, Audio and Video"]
    Processors -->|"Read originals"| Resources
    Processors -->|"Update job state"| Jobs
    Processors -->|"Stage and publish index"| Index
    RAG -->|"Retrieve published evidence"| Index
    RAG -->|"Read catalog and originals"| Resources
    Index --> Qdrant["Qdrant"]
```

Resources stores the original and a recoverable submission record. Jobs
commits the job and its outbox entry together, then routes a message to the
appropriate consumer. The consumer reads the original through Resources and
stores extracted fragments in Blob. Index reads those fragments and writes
the new vectors through the tenant-scoped vector store. It publishes the new
index version after the writes succeed and Jobs grants publication for the
current attempt. The previous index stays searchable until then.

RAG retrieves published evidence from Index, reranks it and generates an
answer with citations. It can read original CSV data through Resources and
request on-demand inspection from the image or video extractor. A query
without enough evidence returns `insufficient_evidence`.

### Shared infrastructure

- **Azurite** provides Blob and Table Storage. Blob holds originals and
  derived artifacts. Table Storage holds the resource catalog, submission
  journal, job state and outbox.
- **Service Bus emulator** delivers jobs. Its SQL Server dependency stores the
  emulator data.
- **Qdrant** stores the searchable vectors. BGE-M3 generates text embeddings.
  With vision enabled, SigLIP generates embeddings for images and video frames.
- **Model servers** provide BGE-M3 embeddings, Qwen3-VL inspection, Qwen3
  generation and BGE reranking. The audio and video extractors run Whisper.
  The services share inference hardware.

`X-Tenant-ID` selects tenant context in the local environment. Production
requires authenticated tenant authorization, service identities, private
networking, Key Vault and validation of applicable ENS Alta measures.

[Service boundaries and verification results](docs/adr/0007-phase-7-service-boundaries.md) ·
[Public OpenAPI](contracts/openapi/openapi.yaml) ·
[Event schemas](contracts/events)

## Run the full stack

Use Bash, GNU Make, Docker Engine and Docker Compose with `up --wait` support.
Install `curl` and `jq` for the examples. The default configuration uses a
compatible AMD or NVIDIA GPU. The first run downloads container images and
model weights.

From the repository root, create a local `.env` from
[.env.example](.env.example) if needed.

```bash
[ -f .env ] || cp .env.example .env
```

Review the
[Service Bus emulator license terms](https://learn.microsoft.com/en-us/azure/service-bus-messaging/test-locally-with-service-bus-emulator),
then set `MAR_EMULATOR_ACCEPT_EULA=Y` and a local
`MAR_EMULATOR_SQL_PASSWORD`. Set `MAR_DOCKER_HTTP_PORT` to choose the API port.
The default is `8080`. The verified local deployment used `18082`.

```bash
make up-queries
make queries-ps

BASE=http://127.0.0.1:8080
curl -fsS "$BASE/health/ready" | jq .
curl -fsS --retry 30 --retry-connrefused --retry-delay 2 http://127.0.0.1:5300/health
```

Use the configured API port in `BASE`. The readiness response reports checks
for `resources`, `jobs`, `index` and `rag`. Check the emulator and model
containers separately when investigating startup.

| Command | Purpose |
|---|---|
| `make up-queries` | Start all nine services and their infrastructure and model dependencies. |
| `make queries-ps` | Show the containers for the full query stack. |
| `make documents-logs` | Follow the gateway, Resources, Jobs, Index, consumers and extractors. |
| `docker logs --tail 100 mar-backend-rag-1` | Inspect RAG errors and query timings. |
| `make stop-queries` | Stop the stack and retain its containers and data. |

For a CPU development run, use
`MAR_PROCESSING_ACCELERATOR=cpu MAR_RAG_ACCELERATOR=cpu make up-queries`.
This mode runs text and transcription models on CPU and skips the GPU vision
service. For a slow first startup, raise `MAR_PROCESSING_START_TIMEOUT` in
seconds.

| Service | Default host ports |
|---|---|
| API gateway | `8080` for HTTP, configurable with `MAR_DOCKER_HTTP_PORT` |
| Qdrant | `6333` for HTTP, `6334` for gRPC |
| Azurite | `10000` for Blob, `10001` for Queue, `10002` for Table |
| Service Bus emulator | `5672` for AMQP, `5300` for health, both bound to loopback |

The other application listeners, extractors and model servers are private to
the Compose network.

## Upload, search and query

Set `BASE` to the running API. The example uses a text document and generates
an idempotency key for the upload.

```bash
TENANT=mar-demo
DEMO_DIR=$(mktemp -d)
printf 'The daily travel meal allowance is 55 euros.\n' > "$DEMO_DIR/allowance.txt"

submission=$(curl -fsS \
  -H "X-Tenant-ID: $TENANT" \
  -H "Idempotency-Key: demo-${DEMO_DIR##*/}" \
  -F "file=@$DEMO_DIR/allowance.txt" "$BASE/v1/resources")
JOB_ID=$(jq -er .job_id <<<"$submission")
RESOURCE_ID=$(jq -er .resource_id <<<"$submission")

curl -fsS -H "X-Tenant-ID: $TENANT" "$BASE/v1/jobs/$JOB_ID" | jq .
```

Repeat the status request until the job is `COMPLETED`. If it reaches
`FAILED`, inspect `stage`, `error_code` and `error_message`.

```bash
question=$(jq -nc --arg id "$RESOURCE_ID" \
  '{query:"What is the daily travel meal allowance?",resource_id:$id}')

for endpoint in search queries; do
  curl -fsS -H "X-Tenant-ID: $TENANT" -H 'Content-Type: application/json' \
    -d "$question" "$BASE/v1/$endpoint" | jq .
done
```

Search returns indexed fragments. Queries return an answer with citations,
which may include pages, sheet or cell references, or audio and video time
ranges. Omit `resource_id` to search or query across the tenant's indexed
resources.

Reusing an idempotency key with the same upload returns the same resource and
job IDs. Reusing the key with a different upload returns `409`. Use a new
key with `POST /v1/resources/{id}/index` to start another indexing job for an
existing original. Use `POST /v1/jobs/{id}/cancel` to cancel before the job
commits its index.

The default upload limit is 100 MiB, including multipart overhead. Audio and
video citations use playback offsets in milliseconds. Image and video
inspection can use the original file when the question needs visual evidence.

## Repository layout

| Path | Contents |
|---|---|
| [cmd/api](cmd/api) | Go entry points for the gateway and the Resources, Jobs, Index and RAG roles. |
| [cmd/worker](cmd/worker) | Go entry point for the Service Bus consumers. |
| [internal](internal) | HTTP transport, ingestion, processing, RAG, storage adapters and platform code. |
| [workers/media](workers/media) | Python extractors for the four format services. |
| [deploy/compose](deploy/compose) | Base Compose configuration and processing, query and accelerator overlays. |
| [contracts](contracts) | Public and internal OpenAPI contracts and Service Bus event schemas. |
| [docs/adr](docs/adr) | Architecture decisions and local verification evidence. |

## Verify the stack

With Go and Python installed, run the Go and media suites. Start Qdrant and
Azurite with `make up` when testing against disposable local storage. The Go
suite reports integration skips when it cannot reach those services.

```bash
make build
make vet
make test
make race
python3 -m unittest discover -s workers/media
```

Run `make test-api` against test emulators with dedicated queues. It starts
its own application processes, uses synthetic inference and exercises
uploads, retries, recovery, indexing, citations and tenant isolation.

To evaluate the full stack with real models, run the versioned multimodal
corpus from a fresh tenant and use a new report filename.

```bash
stamp=$(date -u +%Y%m%dT%H%M%SZ)
python3 deploy/scripts/evaluate-queries.py --base-url "$BASE" \
  --tenant "mar-eval-$stamp" deploy/evaluation/corpus.json \
  "/tmp/mar-eval-$stamp.json"
```

The report records answer checks, citations, abstentions, request IDs and
latency. The successful cases are timed separately from errors. See the
[recorded Compose evaluation](docs/adr/0007-phase-7-service-boundaries.md#observed-local-compose-cutover-2026-12-22)
for the current results and the known `503` on the open-ended image
description case.

To review a set of questions against one already indexed resource, pass the
resource ID and an evaluation CSV. Keep the resulting CSV local because it
may include cited document text.

```bash
python3 deploy/scripts/evaluate-queries.py --base-url "$BASE" --tenant "$TENANT" \
  --resource-id "$RESOURCE_ID" path/to/results.csv path/to/review.csv
```
