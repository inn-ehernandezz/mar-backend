# ADR 0002 – Azure Table Storage for job states

- **Status:** Accepted (initial proposal, revisable)
- **Date:** 2026-11-24
- Decision context: Phase 1/2 - Work management

## Context

MAR needs to maintain the **operational state** of the ingestion and processing work: state, progress, stage, attempts, last error, and temporal marks. The requirements are:

- Frequent writing of small updates with concurrency control.
- Identifier lookup and tenant listing.
- Low cost and minimum operation.
- Base for ensuring reliable publication of messages (outbox pattern).

Explicit project restrictions:

- Service Bus is not a source of truth.
- Qdrant is not a transactional database and is not used for managing jobs.

## Decision

Use Azure Table Storage as operational state storage, with:

- `PartitionKey = tenant_id`, `RowKey = job_id`.
- Conditional ETag updates (optimistic concurrency).
- Entities `job` and `outbox` in the same partition to take advantage of the transactional lot within a partition (requirement of the outbox pattern, see ADR 0006).
- States: `PENDING`, `QUEUED`, `PROCESSING`, `COMPLETED`, `FAILED`, `CANCELLED`, with validated transitions in the domain.

## Consequences

**Benefits**

- Very low cost and horizontally scaled by partition.
- Native ETag concurrency control without external coordination.
- The intra-partition atomic lot enables the outbox without the need for distributed transactions.
- Azurite allows emulating it in local development without depending on Azure.

**Trade-offs and costs**

- **No transactions between partitions:** the operations that affect multiple tenants are not atomic.
- Limited queries: no aggregations nor ad-hoc queries as in a relational engine.
- Denormalized data model; fields need to be repeated for queries with different criteria.
- Without secondary indices: any search criterion different from the key requires partition exploration.

**Mitigation**

- Maintain the minimum operational data and normalize what is necessary.
- If in the future relational queries, aggregations or multi-entity transactions are required, re-evaluate (see alternatives table).

## Considered alternatives

| Alternative | Reason for rejection (as of now) |
|---|---|
| Azure SQL / PostgreSQL | Major cost and operation for simple operational data; it will be reassessed if relational needs appear. |
| Cosmos DB | Higher power, but overdimensioned and with a different cost model than the initial target. |
| Only in Service Bus | **Prohibited**: Service Bus is not a source of truth nor allows querying history |
| State in Qdrant | **Prohibited**: Qdrant is a vector index, not a transactional storage |
| Redis | Designed for ephemeral data; not as a source of permanent truth |

## Note

It is an initial proposal. The point 9 of "Open Issues" in `docs/ARCHITECTURE.md` keeps its review open.
