# ADR 0003 – Models of AI and inference engines

- Status: Accepted (specific versions pending)
- **Date:** 2026-11-24
- **Decision context:** inference plan design

## Context

MAR requires exactly six models without substitution without authorization:

| Model | Responsibility |
|---|---|
| Cosmos-Embed1 | Visual video embeddings and scene search |
| Faster-Whisper | Audio transcription with timestamps |
| BGE-M3 | Text embeddings |
| Qwen3-VL | Visual comprehension |
| Qwen3 | Reasoning, Agentic RAG and answers |
| BGE Reranker v2 M3 | Result reordering |

Restricciones:

- The models must remain **decoupled from business logic**.
- Servers custom Python are not developed when there is a compatible inference server available.
- It must be possible to replace a model without touching the business logic.

## Decision

Serve each model with a standard inference engine and access it from Go through adapters for interfaces:

| Model | Engine | Justification |
|---|---|---|
| Cosmos-Embed1 | NVIDIA NIM | Official service of the model; REST API compatible with OpenAI Embeddings. |
| Faster-Whisper | Python + CTranslate2 | Native model engine. **The library does not expose REST API**, so it is integrated as a transcription worker/server (exception explicitly and limited to the rule of not creating own servers). |
| BGE-M3 | Text Embeddings Inference on NVIDIA and CPU. Infinity with PyTorch ROCm on AMD. vLLM or FlagEmbedding according to deployment | The local inference engines serve dense embeddings through `/v1/embeddings`. vLLM and FlagEmbedding can expose additional outputs according to the configuration. |
| Qwen3-VL | vLLM | Officially supported |
| Qwen3 | vLLM | Officially supported. MoE and FP8 variants have been validated. |
| BGE Reranker v2 M3 | FlagEmbedding or vLLM | FlagEmbedding (`FlagReranker`) or vLLM with task `score` |

Interfaces Go that isolate the concrete engine: `Embedder`, `Transcriber`, `VisionModel`, `ChatModel`, `Reranker`.

The endpoints are configured by logical name (`MAR_MODEL_QWEN3_URL`), not by engine.

## Local AMD deployment

For visual embeddings, the local stack uses `google/siglip-base-patch16-224`.
with Transformers in CPU within the media worker. The model projects images
and text queries to a common space of 768 dimensions. The review of weights
is fixed in the adapter. This decision covers the visual requirement in the
AMD deployment and leave the NVIDIA NIM integration as another deployment option.
The visual branch is combined with BGE-M3 via RRF, which also retrieves descriptions.
and OCR in multilingual queries.

## Consequences

**Benefits**

- A single operational pattern for most models (vLLM), with less maintenance surface.
- Changing engine or version does not affect the domain nor the use cases.
- The development mocks implement the same interfaces: it can be developed without GPU.

**Trade-offs and costs**

- The capabilities are not equivalent between engines: vLLM exposes dense retrieval of BGE-M3, while FlagEmbedding adds sparse and multi-vector. The configuration of the collection depends on the engine chosen.
- Each inference engine has its own input/output format despite compatibility with the OpenAI API.
- Requires verification of licenses and hardware requirements by model review.

**Mitigation**

- The adapters normalize the format towards the internal contract.
- The actual availability of BGE-M3 exits is determined by deploying (see ADR 0004).

## Pending

Phase 4 fixes BGE-M3 in review `5617a9f61b028005a4858fdac845db406aefb181` for dense local search. The startup tests TEI 1.9 on NVIDIA, Infinity on AMD, and TEI on CPU according to available devices. It remains to be fixed the production deployment and the model reviews of subsequent phases in `docs/ROADMAP.md`.
