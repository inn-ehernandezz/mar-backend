# ADR 0006 - Reliable publication of messages (outbox)

- **Status:** Accepted
- **Date:** 2026-11-24
- **Decision context:** asynchronous processing design

## Context

When creating a processing job, two things occur that must be consistent with each other:

1. Persist the job in Azure Table Storage.
2. Publish the message in Azure Service Bus so that a worker processes it.

A publication failure after persistence leaves an **orphaned job**. Publishing before persistence can leave a message for a **nonexistent job**.

There is no distributed transaction between Table Storage and Service Bus.

## Decision

Apply the **outbox pattern** leveraging the partition keys defined in ADR 0002:

1. In a single transactional batch operation within the partition (`PartitionKey = tenant_id`), the following is written:
   - the entity `job` with state `QUEUED`;
   - the entity `outbox` with the message to publish (state "pending").
2. A publication relay reads the pending entries from `outbox`, publishes them in Service Bus, and marks them as sent through conditional update by ETag.
3. If the publication fails, the entry remains pending and is retried.

The system guarantees **at least once delivery**: consumers must be **idempotent** (see `docs/ARCHITECTURE.md` § 7.3 and § 11.4).

## Consequences

**Benefits**

- Messages are not lost when the work writing has succeeded.
- No messages are published without associated work.
- Does not require a transaction coordinator nor additional infrastructure.

**Trade-offs and costs**

- There is a latency between the creation of work and its publication, determined by the frequency of the relay.
- The relay is a component that needs to be operated and monitored (number of pending `outbox` entries).
- Consumers handle possible duplicate messages through idempotency rather than queue deduplication.

**Mitigation**

- The relay is also executed under demand after creating a job, to reduce latency in the normal case.
- Warning about pending entries of `outbox` older than a threshold.

## Considered alternatives

| Alternative | Reason for rejection |
|---|---|
| Publish directly after persisting the job | Inconsistency window: orphaned work if the publication fails |
| Publish before persisting | Messages for nonexistent jobs can be published. |
| Distributed transaction (2PC) | Not supported by the involved services; disproportionate complexity |
| Service Bus queue as source of truth | Prohibited by design (see ADR 0002) |
| Periodic polling for orphaned jobs | Repairs inconsistency after it occurs and leaves the window open. |
