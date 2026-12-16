# MAR Project

## Overview

MAR is an AI-powered platform designed to ingest, process, and analyze
multimodal data, including documents, images, and videos.

It combines asynchronous processing, vector databases, and Agentic RAG
to enable intelligent information retrieval, automated analysis, and
context-aware responses through a scalable and modular architecture.

## Development Status

**Last updated:** November 30, 2026

| Phase | Description | Status |
|:---:|---|---|
| 1 | Core Infrastructure | ✅ Completed |
| 2 | Persistence and Storage | ✅ Completed |
| 3 | Data Ingestion and Asynchronous Processing | ✅ Completed |
| 4 | Document Processing and AI | ✅ Completed |
| 5 | Agentic RAG for documents | ✅ Completed |
| 6 | Multimodal Processing | ✅ Closed and verified on the local AMD stack |
| 7 | Evolution Towards Microservices | ⏳ Pending |

The document workflow runs from asynchronous upload and indexing to semantic
search and answers with source citations. Queries return `insufficient_evidence`
when indexed passages do not support an answer. See [Phase 5 document
queries](#phase-5-document-queries) to try it locally.

## Local development

Run these commands in Bash from the root of the `dev` checkout. Docker builds
and runs the Go API and worker, Docling and Tesseract, Qdrant, the Azure
emulators and SQL Server, and the model servers. The Docker setup uses local
emulators, so it needs no Azure account or subscription.

### Prerequisites

- A running Docker engine and the Docker Compose plugin with `up --wait`
  support. Run `docker info` and `docker compose version` to verify access.
  If you use more than one Docker engine, check `docker context ls` and use
  the same context for startup, logs and shutdown. On a Linux machine using
  Docker Engine for GPU access, select that engine with
  `export DOCKER_CONTEXT=default` if needed.
- Bash and GNU Make for the `make` commands. Install `curl` and `jq` to run
  the API examples. Go and Python are only needed on the host for the
  host-development and test commands below.
- Use a Linux x86-64 Docker engine for the full stack and make a compatible
  NVIDIA or AMD GPU available to Docker. The GPU needs sufficient VRAM for
  BGE-M3, Whisper, Qwen3-VL, Qwen3 and the reranker. The Service Bus emulator uses SQL
  Server. [SQL Server Docker requirements](https://learn.microsoft.com/en-us/sql/linux/quickstart-install-connect-docker?view=sql-server-ver17)
- Allow network access for the first run to download container images, build
  dependencies and Hugging Face model weights. Leave room in Docker storage
  for the images and model caches. The first build and startup can take
  several minutes. GPU images increase disk usage, especially on AMD.

### Quick start for document queries

Create or edit `.env` in the repository root, starting from the committed
[`.env.example`](.env.example) (copy it with `cp .env.example .env`). After reviewing the
[Service Bus emulator and SQL Server license terms](https://learn.microsoft.com/en-us/azure/service-bus-messaging/test-locally-with-service-bus-emulator),
set `MAR_EMULATOR_ACCEPT_EULA=Y` and replace the password placeholder with a
local password. SQL Server requires at least eight characters and characters
from at least three categories among uppercase letters, lowercase letters,
digits and symbols. [SQL Server password policy](https://learn.microsoft.com/en-us/sql/linux/quickstart-install-connect-docker?view=sql-server-ver17)

```dotenv
MAR_EMULATOR_ACCEPT_EULA=Y
MAR_EMULATOR_SQL_PASSWORD='replace-with-your-local-password'
MAR_DOCKER_HTTP_PORT=8080
```

The following commands start the full stack and verify the API and message broker.

```bash
make up-queries
make queries-ps
BASE=http://localhost:8080
curl -fsS "$BASE/health/ready" | jq .
curl -fsS --retry 30 --retry-connrefused --retry-delay 2 http://localhost:5300/health
```

Use the port from `MAR_DOCKER_HTTP_PORT` in `BASE` if you changed it. The
API readiness endpoint checks Blob, Table and Qdrant. Use `make queries-ps`
to check the model containers and the separate `/health` call on port `5300`
to check the Service Bus emulator. The emulator can return `503` while its
SQL Server initializes. The command retries during that window. See the
[host ports](#host-ports) below if Docker reports an address already in use.

`make up-queries` requires GPU startup for BGE-M3, Whisper, Qwen3-VL, Qwen3 and the
reranker. To use CPU for every model in development, run
`MAR_PROCESSING_ACCELERATOR=cpu MAR_RAG_ACCELERATOR=cpu make up-queries`.
For a slow first model download, increase the per-service wait, for example
with `MAR_PROCESSING_START_TIMEOUT=1200 make up-queries`.

#### Try an upload and a question

Keep the same Bash terminal so `BASE`, `TENANT` and the returned IDs are
available. The following commands create and upload a small text document.

```bash
TENANT=mar-demo
DEMO_DIR=$(mktemp -d)
printf 'The daily travel meal allowance is 55 euros.\n' > "$DEMO_DIR/allowance.txt"

submission=$(curl -fsS -H "X-Tenant-ID: $TENANT" \
  -F "file=@$DEMO_DIR/allowance.txt" "$BASE/v1/resources")
printf '%s\n' "$submission" | jq .
JOB_ID=$(jq -er .job_id <<<"$submission")
RESOURCE_ID=$(jq -er .resource_id <<<"$submission")
```

Use the following request to check the job. Repeat it until `status` is
`COMPLETED` and `stage` is `document_indexed`. If it reaches `FAILED`, inspect
`error_code` and `error_message` before continuing.

```bash
curl -fsS -H "X-Tenant-ID: $TENANT" "$BASE/v1/jobs/$JOB_ID" | jq .
```

This request asks a question scoped to that document.

```bash
question=$(jq -nc --arg id "$RESOURCE_ID" \
  '{query:"What is the daily travel meal allowance?",resource_id:$id}')
curl -fsS -H "X-Tenant-ID: $TENANT" -H 'Content-Type: application/json' \
  -d "$question" "$BASE/v1/queries" | jq .
```

Look for `status: answered`, the amount and a citation in `sources`. In
Postman, use the same URL and `X-Tenant-ID` header and paste the JSON printed
by `printf '%s\n' "$question"` into **Body → raw → JSON**. Use
`make stop-queries` to stop the stack while keeping its data.

### Run only the API and storage in Docker

```bash
docker compose --project-directory . -f deploy/compose/compose.yaml --profile app up -d --build
docker compose --project-directory . -f deploy/compose/compose.yaml --profile app ps
```

This builds the Go API and starts it alongside Qdrant and Azurite. The same
setup is available through `make up-full` and needs no `.env` file. The API
is available at `http://localhost:8080`. Set `MAR_DOCKER_HTTP_PORT=18080` if
the default port is occupied.

```bash
docker compose --project-directory . -f deploy/compose/compose.yaml --profile app logs -f api  # Follow API logs
docker compose --project-directory . -f deploy/compose/compose.yaml --profile app stop       # Stop the stack and keep its containers
```

### Run the Go API on your machine

This option requires Make and the Go version specified in [go.mod](go.mod).

```bash
make up   # Start Qdrant and Azurite in Docker
make ps   # Wait until both services report healthy before running the API
make run  # Start the Go API in the foreground
```

`make run` loads an `.env` file if present. Press `Ctrl+C` to stop the API.
If port `8080` is already in use, run
`MAR_HTTP_ADDR=127.0.0.1:18080 make run` and use port `18080` in the checks
below. If Qdrant or Azurite is already running on the default ports, reuse
the existing service. For example, with Qdrant already running, start only
Azurite with `docker compose --project-directory . -f deploy/compose/compose.yaml up -d azurite` before running the API.

### Host ports

| Service | Host ports |
|---|---|
| MAR API | `8080` (HTTP, configurable with `MAR_DOCKER_HTTP_PORT` for Docker or `MAR_HTTP_ADDR` for `make run`) |
| Qdrant | `6333` (REST and dashboard), `6334` (gRPC) |
| Azurite | `10000` (Blob), `10001` (Queue), `10002` (Table) |
| Service Bus emulator | `5672` (AMQP), `5300` (health), both bound to loopback |

The full stack starts its own Qdrant and Azurite containers. Their host ports
must be available. Docling, BGE-M3, vLLM and the emulator's SQL Server listen
on the Compose network.

Use `docker compose --project-directory . -f deploy/compose/compose.yaml stop` to stop just the infrastructure. `docker compose
down` removes the containers. Qdrant data is kept in a named volume, while
Azurite has no persistent volume in this setup.

### Verify the API and storage

With the API running, open a separate terminal and use its configured port.

```bash
BASE=http://localhost:8080
curl -i "$BASE/health/live"
curl -i "$BASE/health/ready"
curl -i "$BASE/v1/jobs/demo"
curl -i -H 'X-Tenant-ID: demo' "$BASE/v1/jobs/demo"
curl -fsS http://localhost:6333/collections/text_embeddings
```

| Check | Expected result |
|---|---|
| `/health/live` | `200` with `{"status":"ok"}` when the API is running. |
| `/health/ready` | `200` with `blob`, `table`, and `qdrant` in `ok`. If a dependency check fails, the API returns `503`. |
| `/v1/jobs/demo` without `X-Tenant-ID` | `401` with the default configuration. |
| `/v1/jobs/demo` with `X-Tenant-ID` | `400` because `demo` is not a UUID. Use a real job ID to get `200`. |
| Qdrant collection `text_embeddings` | A `dense` vector with 1024 dimensions and cosine distance. |

The API also creates the `raw`, `derived`, `frames`, and `transcripts` Blob
containers and the `resources` and `jobs` tables on startup. The warning about
skipping `visual_embeddings` is expected when `MAR_QDRANT_VISUAL_VECTOR_SIZE`
is unset.

### Run asynchronous ingestion

Use the [quick start `.env` settings](#quick-start-for-document-queries).
The following commands start the API, the Go worker and the storage and
messaging dependencies for ingestion.

```bash
make up-ingestion
make ps
curl -fsS --retry 30 --retry-connrefused --retry-delay 2 http://localhost:5300/health
```

The queue `ingestion` is preconfigured locally.
Run `docker compose --project-directory . -f deploy/compose/compose.yaml --profile app --profile messaging stop` to stop the
stack and keep its containers.

To run the API and worker on the host instead, start only the dependencies
with `docker compose --project-directory . -f deploy/compose/compose.yaml up -d qdrant azurite servicebus`. Add these settings to
your local `.env`, then run `make run` and `make run-worker` in separate
terminals:

```dotenv
MAR_SERVICEBUS_ENABLED=true
MAR_SERVICEBUS_CONNECTION_STRING='Endpoint=sb://127.0.0.1;SharedAccessKeyName=RootManageSharedAccessKey;SharedAccessKey=SAS_KEY_VALUE;UseDevelopmentEmulator=true'
```

For a provisioned Azure Service Bus namespace, set
`MAR_SERVICEBUS_CONNECTION_STRING` to its connection string and
`MAR_SERVICEBUS_QUEUE_INGESTION` to the queue name if it differs from
`ingestion`. Configure the queue with a peek-lock duration of at least one
minute. The API can accept uploads and persist the outbox with Service Bus
disabled. Pending jobs are published once a relay is started with Service Bus
enabled.

#### Upload and inspect a job

Create a file with `printf 'MAR ingestion test\n' > example.txt` and run:

```bash
BASE=http://localhost:8080
curl -i -H 'X-Tenant-ID: demo' -H 'Idempotency-Key: first-upload' \
  -F 'file=@example.txt' "$BASE/v1/resources"
```

The response is `202 Accepted` with `resource_id`, `job_id`, and `status`.
Copy the IDs to inspect the metadata and job status:

```bash
resource_id='replace-with-resource-id'
job_id='replace-with-job-id'
curl -i -H 'X-Tenant-ID: demo' "$BASE/v1/resources/$resource_id"
curl -i -H 'X-Tenant-ID: demo' "$BASE/v1/jobs/$job_id"
curl -i -X POST -H 'X-Tenant-ID: demo' "$BASE/v1/jobs/$job_id/cancel"
```

Cancellation returns `409` if the job has already completed or failed. To try cancellation
before processing, stop the worker, upload a new file, cancel its job, then
start the worker again. Use a new idempotency key for each new upload. Reusing
a key in the same tenant with the same file returns the same IDs. Reusing it
with a different file returns `409`.

The default request limit is 100 MiB including multipart overhead
(`MAR_HTTP_MAX_BODY_BYTES`). In Phase 3 the worker verifies the original's
size and SHA-256, classifies it, and sets the job to `COMPLETED`. The
resource stays `STORED` until a later phase processes and indexes its
contents. See the [HTTP contract](contracts/openapi/openapi.yaml) and the
[event contracts](contracts/events).

### Run document processing and search

Use the same local `.env` as for asynchronous ingestion. The first start
downloads the BGE-M3 weights and the first PDF warms up the Docling models.
Model caches use Docker volumes. Docling and Tesseract run on CPU by default. Set `MAR_DOCLING_DEVICE=cuda` to test Docling layout and tables on a CUDA or ROCm container. Tesseract continues to use CPU. At
startup MAR checks which GPUs Docker can access. It tries NVIDIA with
Text Embeddings Inference (TEI), then AMD with Infinity and PyTorch ROCm.
GPU startup is required by default. Set `MAR_PROCESSING_ACCELERATOR=auto` to
allow a CPU fallback. All engines use the same BGE-M3 revision, CLS pooling
and 1024-dimensional dense vectors.

NVIDIA requires the NVIDIA driver and NVIDIA Container Toolkit. AMD uses
Linux x86-64 with `amdgpu`, compatible ROCm hardware and access to
`/dev/kfd` and the GPU's render device from Docker. The first AMD start
builds an image for the detected GPU architecture and downloads its own
copy of the model weights. Later starts reuse the image layers and weights.
[NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/sample-workload.html)
· [AMD ROCm PyTorch installation](https://rocm.docs.amd.com/projects/ai-ecosystem/en/latest/frameworks/pytorch/install.html)

`make up-documents` waits for the extractor and BGE-M3 to be healthy before
bringing up the full stack. The extraction and embedding services listen on
the Compose network. See the [startup commands](#phase-4-startup-commands)
for status and logs.

#### Upload, check the job and search

Use a PDF with text, a scanned PDF, or an Excel workbook. The same upload
also supports DOCX, PPTX, plain UTF-8 text, Markdown and comma-separated CSV.
Use a different idempotency key for a separate upload. The extractor accepts
up to 200 PDF pages, 100,000 XLSX cells and 3,000 fragments per document.

```bash
BASE=http://localhost:8080
FILE=/path/to/document.pdf
TENANT=demo-fase4

submission=$(curl -fsS -H "X-Tenant-ID: $TENANT" \
  -H "Idempotency-Key: phase4-$(date +%s)" \
  -F "file=@$FILE" "$BASE/v1/resources")
printf '%s\n' "$submission" | jq .
JOB_ID=$(jq -r .job_id <<<"$submission")
RESOURCE_ID=$(jq -r .resource_id <<<"$submission")

curl -fsS -H "X-Tenant-ID: $TENANT" "$BASE/v1/jobs/$JOB_ID" | jq .
curl -fsS -H "X-Tenant-ID: $TENANT" "$BASE/v1/resources/$RESOURCE_ID" | jq .
```

Repeat the job request until it reaches `COMPLETED` with
`stage: document_indexed` and `progress: 100`. The resource should then be
`PROCESSED`. Set `query` to a question relevant to your document.

```bash
query=$(jq -nc --arg id "$RESOURCE_ID" \
  '{query:"What is the daily travel meal allowance?",limit:5,resource_id:$id}')
curl -fsS -H "X-Tenant-ID: $TENANT" -H 'Content-Type: application/json' \
  -d "$query" "$BASE/v1/search" | jq .
```

Search returns passages and their source references. A PDF hit can include
`page`, `pages` for a multi-page block, and `section`,
while an Excel hit includes `sheet` and `cells`. The optional `resource_id`
narrows the search to one document. Using a different `X-Tenant-ID` returns
no results for that document.

To process an existing Phase 3 upload or resume a job after exhausting its
automatic retries, enqueue the stored resource with a **new** idempotency key:

```bash
curl -fsS -X POST -H "X-Tenant-ID: $TENANT" \
  -H "Idempotency-Key: reindex-$(date +%s)" \
  "$BASE/v1/resources/$RESOURCE_ID/index" | jq .
```

Use the new `job_id` when polling. A repeat with the same key returns the
same job. A new job for the same original can reuse the stored extraction
and embedding batches.

See the [failure drills](#phase-4-failure-drills) to test retries and recovery.

### Run the tests

With Go and Make installed, run `make up` and wait for Qdrant and Azurite to
be healthy. The storage tests connect directly to those services. `make race`
also needs a C compiler on the host.

```bash
make build
make vet
make test
go test -count=1 -v ./internal/api ./internal/storage/...
make race
```

Use Python 3.12, as in the worker image, to run
`python3 -m unittest discover -s workers/media` for the fragment and provenance tests.

Check the verbose output for `SKIP`. It marks the ingestion and storage
integration tests that could not reach their dependencies.

#### API end-to-end tests

Use disposable Qdrant, Azurite, and Service Bus emulators on the default local
ports. With the emulator settings from `.env.example` configured, start only
the dependencies and then run the test:

```bash
docker compose --project-directory . -f deploy/compose/compose.yaml \
  --profile messaging up -d --wait qdrant azurite servicebus
make test-api
```

The test builds and launches the API on loopback port 18080 and starts its own
worker. Keep other workers stopped. It uses unique test tenants and synthetic
CSV content, and leaves the emulator data in place. A local HTTP fixture
supplies extraction and embeddings and fails the first extraction to exercise
retry. The query checks MAR's deterministic CSV answer and citation.

The GitHub Actions workflow runs the Go and Python suites and the API
end-to-end test. A skipped Go integration test fails the CI run.

## Phase 4 startup commands

Run these from the repository root with the local `.env` configured for
Azurite and the Service Bus emulator.

| Command | What starts or changes |
|---|---|
| `make up-documents` | Starts the API, Go worker, Qdrant, Azurite, Service Bus and Docling. Requires GPU startup for BGE-M3 and Whisper. |
| `make up-document-models` | Starts the media service and BGE-M3 with the same GPU requirement. |
| `MAR_PROCESSING_ACCELERATOR=cpu make up-documents` | Starts the full stack with BGE-M3 and Whisper on CPU. |
| `MAR_PROCESSING_ACCELERATOR=auto make up-documents` | Tries NVIDIA and AMD, and allows a CPU fallback. |
| `make documents-ps` | Shows the running containers, the inference image and each reported health status. |
| `make documents-logs` | Follows the API, Go worker, extractor and model logs. |
| `make stop-documents` | Stops the stack and keeps the containers and their data. |

The same `MAR_PROCESSING_ACCELERATOR` override works with
`make up-document-models`. Set `MAR_PROCESSING_START_TIMEOUT` in seconds if
the first model download needs more than the default 600 seconds.
On AMD, `make documents-ps` shows an image such as
`mar-backend/embeddings-amd:gfx1200`. The `embeddings` log shows the GPU name
and ROCm version after a successful computation on the device.

To start the API and Go worker separately after starting the model services,
use the following command. Compose also starts their storage and messaging
dependencies when needed.

```bash
docker compose --project-directory . -f deploy/compose/compose.yaml -f deploy/compose/compose.documents.yaml \
  --profile app --profile messaging --profile documents up -d --build api worker
```

Check the API and its storage dependencies.

```bash
BASE=http://localhost:8080
curl -fsS "$BASE/health/ready"
```

### Stop the document-processing stack

From the repository root, stop the API, Go worker, document extractor,
BGE-M3, Qdrant, Azurite, Service Bus and its SQL Server with the commands below.
If you started Phase 5, use `make stop-queries` to include its model servers.

```bash
make stop-documents
make documents-ps
```

`make documents-ps` should show no running services after the stop. If you
started Go on the host with `make run` or `make run-worker`, press `Ctrl+C`
in each of those terminals as well. Run `make up-documents` when you want to
start MAR again.

The stop command keeps the containers and their data. Azurite stores its
data inside its container, so deleting that container also deletes the
local originals, derived files and tables.

### Phase 4 failure drills

Run these against your local development stack with `make up-documents`
already running. Prepare the commands below once from the repository root
in Bash. Each `submit` creates a new test resource so it starts with fresh
checkpoints.

```bash
BASE=http://localhost:8080
TENANT=demo-fallos
phase4=(docker compose --project-directory . -f deploy/compose/compose.yaml -f deploy/compose/compose.documents.yaml \
  --profile app --profile messaging --profile documents)

printf 'El importe de la dieta de viaje es de 55 euros.\n' >/tmp/mar-retry.txt
printf '%%PDF-1.7\ninvalid PDF content\n' >/tmp/mar-invalid.pdf

submit() {
  local response
  response=$(curl -fsS -H "X-Tenant-ID: $TENANT" \
    -F "file=@$1" "$BASE/v1/resources") || return
  JOB_ID=$(jq -er .job_id <<<"$response") || return
  RESOURCE_ID=$(jq -er .resource_id <<<"$response") || return
  jq . <<<"$response"
}

job() {
  curl -fsS -H "X-Tenant-ID: $TENANT" "$BASE/v1/jobs/$JOB_ID" | \
    jq '{status, stage, attempts, progress, error_stage, error_code}'
}
```

Run one scenario at a time. Call `job` repeatedly to see the intermediate
states. To catch a retry, call it once a second. Press `Ctrl+C` to stop
watching.

```bash
while true; do job; sleep 1; done
```

| Scenario | What to do | Expected result |
|---|---|---|
| **Extractor offline** | Run `"${phase4[@]}" stop media`, then `submit /tmp/mar-retry.txt`. When `job` shows the error, run `"${phase4[@]}" start media`. | `extracting` reports `extraction_unavailable`. A later attempt can complete as soon as the extractor is back. |
| **Qdrant offline** | Run `"${phase4[@]}" stop qdrant`, then `submit /tmp/mar-retry.txt`. When `job` shows the error, run `"${phase4[@]}" start qdrant`. | `indexing` reports `index_unavailable`. Qdrant calls may take a few seconds to time out. The retry uses the saved vectors and repeats the upserts with the same point IDs. |
| **BGE-M3 offline** | Run `"${phase4[@]}" stop embeddings`, then `submit /tmp/mar-retry.txt`. Watch the job reach `FAILED`, then run `"${phase4[@]}" start embeddings` and wait for it to become healthy. | `embedding` reports `embedding_unavailable`. The job reaches `FAILED` at attempt 3. Search returns HTTP `503` while the model is offline. |
| **Invalid PDF** | Run `submit /tmp/mar-invalid.pdf`. | `FAILED` at attempt 1 with `error_stage: extracting` and `error_code: document_conversion_failed`. |
| **Service Bus offline** | Run `"${phase4[@]}" stop servicebus`, then `submit /tmp/mar-retry.txt`. Check the job before running `"${phase4[@]}" start servicebus`. | The job stays `QUEUED` with zero attempts while the message is pending in the outbox. It can start processing when the emulator is ready again. |
| **Cancellation before processing** | Run `"${phase4[@]}" stop worker`, then `submit /tmp/mar-retry.txt`. Cancel with the command below and run `"${phase4[@]}" start worker`. | The job stays `CANCELLED`, with zero attempts when no worker had claimed it. |

```bash
curl -fsS -X POST -H "X-Tenant-ID: $TENANT" \
  "$BASE/v1/jobs/$JOB_ID/cancel" | jq '{status, attempts}'
```

For **worker interruption during processing**, pause the extractor, submit a
fresh document and run `job` until it shows `PROCESSING` and `attempts: 1`.
Then stop the worker, unpause the extractor and start the worker again.

```bash
"${phase4[@]}" pause media
submit /tmp/mar-retry.txt
job
# Once the job shows PROCESSING:
"${phase4[@]}" stop -t 5 worker
"${phase4[@]}" unpause media
"${phase4[@]}" start worker
```

The relay waits for the worker's lease to expire, then records
`worker_lease_expired` and schedules another attempt. Poll `job` to see the
same job reach `COMPLETED` on attempt 2.

A transient failure can schedule up to two retries, **5 seconds** after the
first failure and **10 seconds** after the second. During the wait the job is
`PROCESSING` with `stage: retry_scheduled`. If the third attempt fails, fix the
dependency and enqueue a new job for the same resource. The original and its
saved checkpoints remain available.

```bash
response=$(curl -fsS -X POST -H "X-Tenant-ID: $TENANT" \
  "$BASE/v1/resources/$RESOURCE_ID/index")
JOB_ID=$(jq -er .job_id <<<"$response")
job
```

Use a fixed `Idempotency-Key` if you want to repeat this enqueue request and
recover the same new job ID. For another processing attempt, send a new key
or omit the header.

## Phase 5 document queries

`POST /v1/queries` reuses the documents already indexed by phase 4.
BGE Reranker v2 M3 reorders the retrieved passages. Qwen3 writes an answer
from those passages, and MAR resolves the cited sources to their document,
fragment, and page or sheet. The model can request another search or the full
text of a source within the original tenant and resource scope. Each
request allows up to two tool calls during evidence retrieval. MAR checks
each selected quotation against the indexed text and verifies whether the
quotations answer the exact question before asking Qwen3 to write a response.

To replay a document's `results.csv` against an indexed resource and capture
the evidence returned by the API, use:

```bash
python3 deploy/scripts/evaluate-queries.py --base-url "$BASE" --tenant "$TENANT" \
  --resource-id "$RESOURCE_ID" path/to/results.csv path/to/review.csv
```

The review CSV uses English headers and accepts both English and legacy Spanish input headers.
It records the API status, request ID, latency and cited passages
with their available page or time range. It classifies abstentions using
`Not stated` or `No consta` in the expected answer. Review accuracy against the expected
answer and mark it as correct, partial or incorrect. Review citation support
against the quoted evidence and mark it as supported, insufficient or
contradicted. Correct abstentions have no citation to review. A missed answer
with known reference data warrants checking the original source and the
retrieved evidence before assigning a cause. Keep review exports local
because they may contain document text.

#### Multimodal quality benchmark

Run the versioned synthetic corpus against a local or test stack with document,
transcription, vision, and query models enabled. Use a fresh evaluation tenant
when comparing indexing or model changes so each fixture is processed again.

```bash
python3 deploy/scripts/evaluate-queries.py --base-url "$BASE" \
  --tenant "rag-eval-$(date +%s)" \
  deploy/evaluation/corpus.json /tmp/mar-rag-baseline.json
```

The runner uploads a PDF, CSV, audio clip, video, and image, waits for indexing,
and executes the same scoped questions in order. The JSON report records each
response, citation, request ID, and elapsed time. The summary counts matching
answer patterns, matching citations, and correct abstentions, and reports p95
over successful HTTP calls. Literal answer patterns check objective values.
Review open answers and the meaning of the cited evidence in the report.

Use a new report filename on each run and record the commit, model versions,
and accelerator settings when comparing reports. Exit code 1 indicates a failed
quality check and 2 indicates an ingestion or query error. CI runs the scoring
tests. The benchmark against running models is a separate command.

Follow the [quick start](#quick-start-for-document-queries) to configure the
emulator and run an upload through the full query stack.

`make up-queries` starts Qwen3-1.7B and BGE Reranker v2 M3 using vLLM on a
compatible NVIDIA or AMD GPU. The API connects directly to the GPU model
servers by default. Set `MAR_RAG_ACCELERATOR=cpu` for CPU or
`MAR_RAG_ACCELERATOR=auto` to enable CPU fallback for queries. If unset, it
inherits `MAR_PROCESSING_ACCELERATOR`, which defaults to `gpu`.
The first startup downloads model weights. The model servers are reachable
only on the Compose network.

The response includes `status`, `answer` and `sources`. Answers use the language
of the user’s question, regardless of the source language. Citations retain
the original evidence. API status messages and logs use English. Ask for an absent detail
to check the `insufficient_evidence` response with an empty source list. Omit
`resource_id` to query across the tenant's indexed documents and transcripts.

With an explicit `resource_id`, MAR can compute supported sales CSV metrics
from the original table. It scans every record within the CSV query limits
(2 MiB, 10,000 rows and 64 columns) and cites the range used. Supported
operations include counts, sums, means, percentages and rankings by group.
Revenue applies the recorded discounts. Estimated margin subtracts the
recorded unit costs. Ties are preserved and decimal calculations use exact
arithmetic before rounding the displayed result.

For recognized annual revenue, direct cost and top-quarter questions, MAR
can also use a complete quarterly breakdown in an indexed report. It requires
one value per quarter and cites the supporting fragments. It does not use a
budget or a future target as an actual result.

Run `make queries-ps` to see model health and `make documents-logs` to see
API, worker, extractor and BGE-M3 logs. For the broker and the query models,
run the following command in the same Docker context as startup.

```bash
docker compose --project-directory . -f deploy/compose/compose.yaml -f deploy/compose/compose.documents.yaml -f deploy/compose/compose.queries.yaml \
  -f deploy/compose/compose.queries.gpu.yaml --profile app --profile messaging --profile documents \
  --profile query-backup --profile query-gpu logs --tail=100 \
  servicebus servicebus-db qwen3 reranker qwen3-gpu reranker-gpu
```

For an API running directly on the host or in a custom deployment, set
`MAR_MODEL_QWEN3_URL` and `MAR_MODEL_RERANKER_URL` to the base URLs of the
model servers. MAR appends `/v1/chat/completions` and `/rerank` respectively.
The chat server must support automatic function calling and JSON Schema output
for Qwen3. Set the matching `MAR_MODEL_QWEN3_NAME` and
`MAR_MODEL_RERANKER_NAME` when they differ from the defaults, and pass
`MAR_MODEL_QWEN3_API_KEY` and `MAR_MODEL_RERANKER_API_KEY` if the model
servers require bearer authentication. Allow enough time for the query
using `MAR_HTTP_REQUEST_TIMEOUT` and a longer `MAR_HTTP_WRITE_TIMEOUT`.
The local Compose overlay uses 90 and 100 seconds respectively.

Use `make stop-queries` to stop the full phase 5 stack and retain its data.

## Phase 6 audio and video queries

Start the stack with `make up-queries`. Upload an audio file on its own
(for example WAV, MP3, M4A, FLAC or Ogg) or a video with speech (for example
MP4, WebM or MOV) using the same resource endpoint as for documents. The
worker decodes the first audio track with FFmpeg and runs multilingual
Whisper Large V3 Turbo on GPU by default. The NVIDIA image uses faster-whisper with
CUDA. The AMD image uses Transformers with PyTorch ROCm. The media service
logs the selected Whisper device. On AMD, an unsupported MIOpen convolution
retries transcription with Faster-Whisper on CPU. Pinned Whisper weights are downloaded into
the persistent model cache at GPU startup or on the first CPU transcription
when a CPU mode was selected explicitly. The larger model uses more memory
and may take longer to transcribe. Reindex existing audio or video to run the
new model over the original file. Existing transcripts remain available for
search before reindexing.

```bash
BASE=http://localhost:8080
TENANT=mar-demo
FILE=./recording.wav  # An audio file or a video with a speech track
submission=$(curl -fsS -H "X-Tenant-ID: $TENANT" -F "file=@$FILE" "$BASE/v1/resources")
JOB_ID=$(jq -er .job_id <<<"$submission")
RESOURCE_ID=$(jq -er .resource_id <<<"$submission")
curl -fsS -H "X-Tenant-ID: $TENANT" "$BASE/v1/jobs/$JOB_ID" | jq .
```

Repeat the job request until the job is `COMPLETED` with stage
`transcript_indexed`, then ask a question about the recording's speech.

```bash
question=$(jq -nc --arg id "$RESOURCE_ID" \
  '{query:"What is the delivery deadline?",resource_id:$id}')
curl -fsS -H "X-Tenant-ID: $TENANT" -H 'Content-Type: application/json' \
  -d "$question" "$BASE/v1/queries" | jq .
```

Transcript hits from `/v1/search` and citations from `/v1/queries` identify
the original `resource_id` and include `start_ms` and `end_ms`, measured
from playback start. For example, `134000` to `151000` identifies
`02:14–02:31` in the original recording.

Queries can include neighboring transcript fragments when speech spans
multiple segments. The citation interval covers the passages used, and MAR
checks that the answer addresses the question and is supported by its sources.
Previously indexed transcripts can use this context from their saved fragments.

The default upload limit is 100 MiB for the multipart request. The media timeline is limited to 30 minutes. With the vision service enabled, FFmpeg samples up to eight regularly spaced frames and up to four additional frames at scene changes. Qwen3-VL describes those frames. For questions about a change, MAR can compare sampled states and cite each playback time. When a question about a specific video gives a time such as `00:01.800`, MAR opens the original and checks a frame at that time. If indexed evidence is insufficient, it can also inspect up to four additional frames. Citations distinguish `Video transcript` from `Video frame` and use the original playback time. Silent videos can be indexed through their frames. Audio without speech fails with `no_speech_detected`. Previously uploaded media can be reindexed with
`POST /v1/resources/{id}/index` using its existing resource ID.

## Multimodal retrieval

The vision Compose profile enables SigLIP Base on CPU. It indexes image
pixels from photos and video frames in the 768-dimensional
`visual_embeddings_siglip` collection. BGE-M3 indexes text, transcripts,
OCR and Qwen3-VL descriptions in the text collection. MAR combines both
rankings using reciprocal rank fusion. When both rankings return the same
fragment, MAR merges their contributions under one citation. In a fused
result, `score` is the RRF score.

Phase 6 is closed and verified on the local AMD stack. The local migration
reindexed 34 existing photos and videos with their original resource IDs.
A check against Qdrant confirmed 83 active visual vectors across all 36 local
photos and videos, including the two resources already indexed with SigLIP.

In other deployments, previously indexed media remains searchable by its text
and descriptions.
Use `POST /v1/resources/{id}/index` to add image embeddings to an existing
resource. The reindex keeps the original resource ID.

## Phase 6 photo queries

Upload a JPEG or static PNG with the same `POST /v1/resources` multipart request
and wait for `stage: image_indexed`. The worker uses Spanish and English
Tesseract OCR for visible text and Qwen3-VL to describe objects, colors and their positions. When Tesseract finds fewer than 12 alphanumeric characters, the same vision call also asks for a literal reading. Each OCR fragment identifies its engine. The visual model runs as a separate Vulkan service on the GPU
selected by the existing startup script. Images can have up to 32 megapixels.

Send a question to `POST /v1/queries` with the photo's `resource_id`.
For example, ask “What does the sign say?” or “What color is the circle
next to the sign?” Search hits and citations identify the original resource
and label the text as visible text or an image description. Use
`POST /v1/resources/{id}/index` to process an existing JPEG or PNG.
For a simple count, the query localizes separate visible instances of the
requested object. For a color question, it measures the dominant color inside
the localized object. If a sign has legible text, OCR on the same crop can
identify the sign in the citation. Reindex a photo to refresh its indexed OCR
fragments.

Queries log a `query completed` event with the request ID, result status,
total `duration_ms` and the stages measured in `stages_ms`. Repeated calls
to the same stage are summed. The event records timing and status without
the question, answer or sources. A two-frame video comparison can send both
images in one vision request and still cites their individual timestamps.
For supported shape comparisons, the answer uses the localized shape,
color and position of each frame directly.
