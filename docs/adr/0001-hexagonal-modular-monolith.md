# ADR 0001 - Modular Hexagonal Architecture

- **Status:** Accepted
- **Date:** 2026-11-24
- **Decision context:** start of implementation of MAR

## Phase 7 status

[ADR 0007](0007-phase-7-service-boundaries.md) supersedes the shared deployment
decision for each service after its verified cutover. The modular monolith
remains the deployment model for capabilities awaiting extraction. Ports and
adapters, explicit business boundaries, and inward dependencies continue to
apply within each service.

## Context

MAR should be a multi-modal knowledge engine consumed by REST APIs. It is expected that some services (multimedia processing, inference) will have very different resource profiles compared to the rest, and that in the future there may be requirements for scalability or isolation that justify microservices.

Dos extremos son indeseables:

1. **Microservices from the first day:** multiplies operational complexity, service latency, and points of failure before understanding real limits.
2. Coupled monolith: prevents subsequent extraction without rewriting business logic.

## Decision

Implement MAR as a **modular monolith in Go** organized by **bounded contexts** (`ingestion`, `jobs`, `classification`, `indexing`, `search`, `rag`) on **hexagonal architecture (Ports & Adapters)** and **pragmatic DDD**:

- Each module defines its **entities**, **use cases** and **ports** (interfaces).
- The adapters (Azure Blob, Azure Table, Service Bus, Qdrant, inference engines, HTTP) implement the ports and are located at `internal/storage/`, `internal/inference/`, and in the exposure layer.
- The dependency always points **inside**: infrastructure → use cases → domain.
- The modules communicate today via **processable Go interfaces**; those same ports can be implemented tomorrow with REST adapters, gRPC, or Service Bus event handlers.
- A module does not access internal repositories of another module.

## Consequences

**Benefits**

- The business logic does not know Azure SDK, Qdrant, or AI engines: models and stores are replaceable.
- The microservice extraction is reduced to implementing the port with remote transport.
- High reliability: ports allow double memory.

**Trade-offs and costs**

- More indirectness than a traditional layered monolith.
- Risk of overengineering if ports or interfaces are created without a second implementation or real need.

**Mitigation**

- Do not create empty interfaces or subpackages: they appear when they have actual responsibility.
- It is periodically reviewed that there are no abstracts without use.

## Considered alternatives

| Alternative | Reason for rejection |
|---|---|
| Microservices from the beginning | Early operational complexity; limits still undetermined with actual load |
| Layered monolith (handlers → services → DAO) | Coupling to infrastructure; complicates future extraction |
| Strictly Clean Architecture with rigid layers | Excessive ceremony for the current size of the project |
