# ADR 0007 - Phase 7 service boundaries

- **Status:** Accepted
- **Date:** 2026-12-22
- **Implementation:** In progress. Services are extracted and verified individually.

## Context

MAR runs a Go API and worker, a Python media worker, and separate inference
servers. The Go API and worker share access to the resource catalog and job state.
Indexing writes vectors, then publishes the active index version through the
resource catalog. Search uses that version to filter out unpublished fragments.

Phase 7 introduces independent deployments in the [existing monorepo](0005-monorepo-structure.md).
The first extraction tests whether separate document and video capacity prevents
video jobs from increasing document queue latency. Later cutovers use the
results of that test and the benchmark below.

## Relationship to existing decisions

This ADR supersedes the deployment decision in [ADR 0001](0001-hexagonal-modular-monolith.md)
for each service after its verified cutover. The remaining capabilities keep
their existing deployment. The ports and adapters design and dependency rules
from ADR 0001 apply within each service.

[Job state](0002-azure-table-storage-job-state.md), [inference engines](0003-inference-engines.md),
[Qdrant collections](0004-qdrant-collections.md), [monorepo structure](0005-monorepo-structure.md)
and the [job outbox](0006-reliable-outbox-publication.md) remain governed by their
accepted ADRs.

## Service ownership

| Deployable | Responsibility and owned data |
|---|---|
| API entry point | Public `/v1` routing, request correlation and public error mapping. No domain data. |
| Resources and ingestion | Upload validation, upload idempotency, original blobs and the resource catalog. |
| Jobs | Job state, progress, cancellation, attempts, leases, routing and the job outbox in Azure Table Storage. |
| Documents | Document extraction, including text, tables and page or cell references. Owns the corresponding derived artifacts. |
| Images | Image extraction, descriptions and visual evidence. Owns the corresponding derived artifacts. |
| Audio | Transcription and timestamped evidence. Owns the corresponding derived artifacts. |
| Video | Transcription, frames and timestamped visual evidence. Owns the corresponding derived artifacts. |
| Index and search | Fragment indexing, embedding generation through model adapters, Qdrant access and the active index version. Owns the searchable read model. |
| RAG queries | Retrieval orchestration, reranking, generation and citation validation. Initially stateless. |

Keep one Compose project locally and one storage account initially. Each owner
writes its own tables, collections or artifact namespace. Consumers get scoped
read access to the original or artifact they need, or read through the owner's
contract. Separate permissions are part of each cutover. The shared storage
account still couples availability and capacity. The processors may reuse code
and model servers. Shared inference capacity can still cause contention across
otherwise independent queues.

## Communication and consistency

- **Public HTTP.** Keep [OpenAPI](../../contracts/openapi/openapi.yaml) canonical.
  The API routes resources and reindex requests to Resources and ingestion, job
  status and cancellation to Jobs, search to Index and search, and questions to
  RAG queries. Preserve status codes, response shapes, `Idempotency-Key` behavior
  and `X-Request-ID` across the cutovers.
- **Internal HTTP.** Use bounded synchronous calls to get job IDs, retrieve
  fragments and fetch additional evidence. Index and search supplies fragments
  and citations. Resources exposes tenant-scoped catalog and original lookups.
  When a question needs direct visual inspection, RAG calls the relevant media
  service through an evidence interface with a request deadline.
- **Service Bus.** Route processing requests to a dedicated queue for each
  format. Processors return results with immutable artifact references. Jobs
  requests indexing from Index and search and consumes the indexing result.
  Evolve the schemas in [contracts/events](../../contracts/events/) with the
  producers and consumers. Include `schema_version`, `tenant_id`, `resource_id`,
  `job_id`, `request_id` and the attempt identity on workflow messages. Blob
  contains the content and Service Bus carries its references.
- **Upload and job creation.** Resources persists the upload intent and keeps a
  recoverable record of job submission before calling Jobs. Derive and reuse
  the same job ID on retry. Jobs stores the job and outbox atomically within the
  tenant partition according to [ADR 0006](0006-reliable-outbox-publication.md).
  Reconcile interrupted submissions and handle broker redelivery idempotently.
- **Index publication and cancellation.** Index and search stages vectors with
  tenant-scoped deterministic point IDs and publishes the version only after all
  required writes succeed. Preserve the previously published version until that
  point. Jobs authorizes the publication for the current attempt using a
  conditional state update that preserves the cancellation cutoff. The index
  owner checks the attempt and generation to prevent delayed results from
  restoring a stale version. Jobs marks an indexing job complete after
  publication is confirmed.
- **Tenant isolation.** Validate the explicit tenant on each service boundary.
  Index and search uses `TenantVectorStore` for all business vector operations.
  The local `X-Tenant-ID` selector carries tenant context. Production requires
  authentication and authorization of the requested tenant, service identities,
  private networking, Key Vault and validation of applicable ENS Alta measures.
  Those decisions and the Azure deployment are outside this local migration step.

## Extraction order

1. Extract Documents and Video on separate queues and keep the existing index
   path while establishing the processing contract.
2. Deploy Images and Audio through the same processing contract.
3. Move index publication and search to a single owner and verify versioned
   visibility during reindexing.
4. Separate the resource catalog and originals from job state and its outbox.
5. Extract RAG queries and keep the current API as the public entry point.
6. Verify all nine deployments together in Compose and document the verified
   topology, flows and commands in the README.

At each cutover, keep one writer for the affected data. Confirm retries,
cancellation and rollback at the boundary before moving the next component.

### Format-specific processing cutover

| Queue | Go consumer | Private extractor |
|---|---|---|
| `documents` | `worker-documents` | `media-documents` |
| `images` | `worker-images` | `media` (images role) |
| `audio` | `worker-audio` | `media-audio` |
| `video` | `worker-video` | `media-video` |

The document and query Compose stacks run all four pairs. Images exposes photo
inspection and the SigLIP text endpoint used by visual search. Video exposes
on-demand video inspection. The Go workers use the existing checkpoint and
indexing pipeline, including leases, retries, cancellation and tenant-scoped
vector writes. Deploy updated extractors before switching the API and workers
to the new routing, so each endpoint can accept its assigned requests.

The outbox stores the logical destination alongside the existing v1 message.
Older outbox entries without a destination use `ingestion`. The general worker
continues to consume that queue, including jobs already published before the
cutover. The general worker and API continue relaying the outbox.

For an existing local emulator, let active jobs finish before recreating the
`servicebus` container with the updated queue configuration. Keep its SQL
dependency and volumes. Then use the usual `make up-documents` or
`make up-queries` workflow. Run `make test-api` with the updated emulator to
verify that each format reaches the index through its own worker, that audio
stays queued while the image worker completes a job, and that a scheduled video
retry survives a worker restart. The test uses synthetic model responses and
measures functional separation.

### Index and search cutover

Compose runs an independent `index` service from the Go image with the
`mar-api index` entry point. Its HTTP listener is available on the Compose
network. The API and workers use `MAR_INDEX_URL` and leave their Qdrant clients
uninitialized. The public OpenAPI and the ingestion queue messages keep their
existing shapes. The [private contract](../../contracts/openapi/index.internal.yaml)
defines the versioned staging, publication and search endpoints.

Format workers write extraction checkpoints to Blob and submit the tenant,
resource, job and attempt to the index service. The index service reads the
stored resource and checkpoint, writes all vector batches through
`TenantVectorStore`, and records a durable receipt for the attempt. The worker
enters the existing cancellation cutoff before requesting publication. The
index service checks the current job grant and receipt, then changes the active
version with an ETag and a generation ordered by job creation. An older job
cannot replace a newer published generation. Search uses the existing active
version to select visible points throughout staging and retries. This cutover
keeps the active version in the resource row for compatibility with the public
metadata and existing indexes. The index service owns the publication fields.

Existing points and checkpoints are reused. Use the same model revision and
collection settings across the cutover. The index listener requires service
authentication before production use. Local end-to-end checks run the API and
workers with an unreachable Qdrant URL and the index listener with real Qdrant
access. Tests also cover visibility before a new index version is published.

### Resources and Jobs cutover

Compose runs `mar-api resources` and `mar-api jobs` as private listeners. The
public API forwards the existing resource, upload, reindex, job status and
cancellation operations to their owners. The gateway forwards the validated
tenant and request ID and returns the owner status, body, `Location` and
`Idempotency-Key`. The [private owner contract](../../contracts/openapi/owners.internal.yaml)
covers the operations workers and Index use to read originals and catalog
metadata, submit work and update job attempts.

Resources owns the raw container, resource catalog and submission journal.
It saves the intent before uploading the original and uses the same deterministic
IDs when submitting a job again. The reconciler checks the stored Blob size and
hash metadata when the catalog still shows a pending upload. A client can
resend an upload that did not finish writing its Blob. After the original is
durable, reconciliation can deliver the request even if either owner stopped
or the response from Jobs was lost. Reindex requests also use the journal.
Jobs atomically records the job and its existing v1 outbox entry and owns
publication, retries, lease recovery and cancellation. The existing message
shapes, IDs, table names and Blob paths support work created before the cutover.

Format workers read originals from Resources over HTTP and write derived
artifacts to Blob. They use conditional Jobs operations to claim attempts,
record progress, renew leases and authorize index publication. Index still
checks the current Jobs grant and staged receipt. Resources applies only the
index publication fields to its catalog using the expected ETag and generation.
The API, index listener and format workers use the owners' HTTP contracts for
the catalog and Jobs data and initialize no Table client in the split topology.
Azurite still uses a shared development account key. Production needs scoped
storage credentials and authenticated private service identities.

For a local cutover, let active jobs finish and stop the previous API and Go
workers before starting the updated Compose services. Keep the existing
Azurite, Qdrant and Service Bus data. Use the usual `make up-ingestion`,
`make up-documents` or `make up-queries` entry point for the required profiles.
For rollback, allow the Resources journal to reconcile and stop the new services
and workers before restoring the previous API and Go workers. The prior
binaries can use the existing catalog, original blobs and Jobs table. The
submission journal is retained for recovery if the new Resources service is
started again.

`make test-api` uses separate HTTP processes and transient inference fixtures.
It checks gateway compatibility, tenant-scoped catalog and original lookups,
conditional job operations, retry after a worker restarts, and recovery of an
upload and reindex after restarting the two owners. The test configures an
unreachable Table endpoint for the gateway, workers and index listener.

### RAG queries cutover

The query Compose profile runs `mar-api rag` as a private service. The API
forwards `POST /v1/queries` to the [private query route](../../contracts/openapi/rag.internal.yaml)
with the validated tenant, request ID and request deadline. Both routes use the
same query handler and response schemas. A query outage is reported through the
existing API error shape. Searches and the other public operations keep their
own routes.

RAG owns retrieval orchestration, reranking, generation and citation validation.
It has no persistent store. It requests contextual search and published report
fragments from Index, and uses the Resources contract to read catalog records
and originals needed for CSV calculations or on-demand inspection. Image and
video inspection use the existing private media extractor endpoints. Qwen3 and
reranker endpoints, credentials and CPU/GPU fallback configuration are wired to
RAG in the query overlay.

Use `make up-queries` for the split topology. The embedded query path remains
available to host deployments that run the API without `MAR_RAG_URL`. To roll
back the query cutover, restore the previous API query configuration and model
settings. There is no RAG data to migrate. `make test-api` verifies the gateway
and private RAG process with synthetic inference before the full Compose and
real-model comparison.

## Baseline and comparison

Use the versioned [multimodal corpus](../../deploy/evaluation/corpus.json) and
the [evaluation runner](../../deploy/scripts/evaluate-queries.py) against the
local stack with document, transcription, vision and query models running.

```bash
BASE=http://127.0.0.1:8080 # Set to the host port published by the local API.
stamp=$(date -u +%Y%m%dT%H%M%SZ)
python3 deploy/scripts/evaluate-queries.py --base-url "$BASE" \
  --tenant "phase7-$stamp" deploy/evaluation/corpus.json \
  "/tmp/mar-phase7-$stamp.json"
```

Use a fresh tenant and a fresh output filename each time. Record the deployed
revision or image IDs, model versions, accelerator configuration, corpus
version and report summary. Compare answer patterns, citations, abstentions,
errors and p95 on successful query calls. Queries run serially against fresh
fixtures that were indexed first. Review open answers manually.

Measure the first extraction separately with a fixed set of document uploads,
first on an idle stack and then during a repeatable burst of video uploads.
Compare time from job creation to start, time to completion, and job failures.
Exercise queries against already indexed content during both runs. Keep the
models, hardware and fixture set fixed. The corpus p95 alone measures query
latency and provides no estimate of queue delay or workload capacity.

### Observed local baseline (2026-12-22)

Both runs used corpus v1, five synthetic fixtures and a fresh tenant. All
fixtures reached `COMPLETED`. The API readiness probe and the Service Bus
emulator health check passed before the first run.

| Run | Successful queries | Answer patterns | Citations | Abstentions | Query p95 | Runner exit |
|---|---:|---:|---:|---:|---:|---:|
| First | 7/8 | 6/6 | 6/6 | 1/1 | 7.293 s | 2 |
| Repeat | 7/8 | 6/6 | 6/6 | 1/1 | 4.871 s | 2 |

`photo-describe-sign` returned HTTP `503` in both runs. The request IDs were
`d642ee0c-119a-488b-978e-9eba99e70046` and
`ccd524d6-0a82-4fa3-aa4a-5283dd51e0bb`. The runner excludes failed requests from
p95 and the quality check denominators. These figures are a partial baseline.
Reproduce the failed case on the target stack before drawing a conclusion about
image quality across the cutover. No mixed-load measurement was taken.

The checkout running the evaluator was `e6b4b77b2caf`. The deployed Go binaries
had no embedded VCS revision, so the results are tied to the running images.
The image ID prefixes were `b04a3c45a54a` for the API, `d4465349c524` for the
Go worker, `769c52c728a1` for the AMD ROCm media worker, `c056c2f923c5` for the
AMD ROCm embedding server, `253df7b9661c` for the Vulkan vision server and
`cdea9cf61b34` for both ROCm vLLM servers. The API configuration named
`Qwen/Qwen3-1.7B`, `BAAI/bge-reranker-v2-m3` and BGE-M3 revision
`5617a9f61b028005a4858fdac845db406aefb181`.

### Observed local Compose cutover (2026-12-22)

The application images were built from `11a21b3535834a39f0fc125dfaff9b575cbd6aaa`.
The Go image `db203ab497a3` ran the gateway, Resources, Jobs, Index, RAG and
the five Go consumers. The ROCm media image `b29d9f5be6d1` ran the four
format-specific extractors. The four worker/extractor pairs correspond to
four of the nine logical deployments. The fifth Go consumer was configured
for the legacy ingestion queue. The API was available on local port `18082`. The
gateway reported Resources, Jobs, Index and RAG ready. Private application
listeners had no published host ports, and the Service Bus health check passed.

The cutover drained active jobs and pending outbox entries before replacing the
legacy API and worker. It reused the existing storage, Service Bus emulator,
model volumes and inference servers. The embedding image was `c056c2f923c5`,
the vision image was `253df7b9661c` and both vLLM servers used `cdea9cf61b34`.
The AMD Radeon RX 9060 XT ran BGE-M3 with revision
`5617a9f61b028005a4858fdac845db406aefb181` and Whisper Large v3 Turbo with
revision `41f01f3fe87f28c78e2fbf8b568835947dd65ed9` through ROCm. Qwen3-VL-2B-Instruct
used Vulkan. Qwen3-1.7B and BGE Reranker v2 M3 used the existing ROCm vLLM
servers. Docling and SigLIP ran on CPU.

Both target runs used corpus v1, a fresh tenant and the five existing synthetic
fixtures. All five fixtures indexed successfully in both runs. The p95 compares
the same seven successful cases across the four runs.

| Run | Successful queries | Answer patterns | Citations | Abstentions | Query p95 | Runner exit |
|---|---:|---:|---:|---:|---:|---:|
| Baseline first | 7/8 | 6/6 | 6/6 | 1/1 | 7.293 s | 2 |
| Baseline repeat | 7/8 | 6/6 | 6/6 | 1/1 | 4.871 s | 2 |
| Phase 7 first | 7/8 | 6/6 | 6/6 | 1/1 | 6.427 s | 2 |
| Phase 7 repeat | 7/8 | 6/6 | 6/6 | 1/1 | 5.909 s | 2 |

`photo-describe-sign` returned HTTP `503` in both target runs. Its request IDs
were `82f5498e-6347-43fe-9d9f-817d2eaa08fd` and
`d2573279-f1fb-4a75-b315-0808fec249c4`. Resources returned the catalog entry
and original bytes successfully. RAG recorded the error during photo inspection.
The image extractor returned `503` after raising `JSONDecodeError` on an
unterminated string in the vision completion. The open answer therefore remains
unscored.

A direct probe used the same fixture, image inspection prompt and schema. The
vision server returned `finish_reason=length` at 120, 240 and 360 generated
tokens. The JSON was incomplete at each limit. This reproduced the failure
inside the vision completion path. Cross-tenant checks on the live stack
returned `404` for foreign resource and job IDs, no search hits and no query
citations.

### Observed local document and video load (2026-12-22)

Each stack used a fresh tenant and a warmed PDF and video. The idle sample
submitted three copies of the same PDF with distinct idempotency keys. The
mixed sample submitted two copies of the same video before the three PDFs.
At the first mixed document submission one video was processing and the
other was queued. One query against the already indexed PDF ran during each
sample. Queue delay is `started_at - created_at` and total time is
`completed_at - created_at`.

| Stack and load | Document queue median | Document total median | Documents complete | Video total median | Indexed query |
|---|---:|---:|---:|---:|---:|
| Legacy, idle | 3.770 s | 6.097 s | 3/3 | — | 5.734 s |
| Legacy, mixed | 13.341 s | 14.997 s | 3/3 | 9.457 s | 6.533 s |
| Phase 7, idle | 5.175 s | 7.309 s | 3/3 | — | 9.286 s |
| Phase 7, mixed | 9.661 s | 14.151 s | 3/3 | 23.839 s | 14.995 s |

Both videos completed in each mixed sample and all four indexed queries
answered correctly. The mixed sample's document queue median fell by 3.680 s
across the cutover. The target had a higher idle document queue median, and
its mixed video jobs and indexed query took longer. The legacy sample ran
while application images were building. The samples are small and the stacks
share inference hardware. These measurements describe the observed runs.
