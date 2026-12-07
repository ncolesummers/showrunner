# 4. Domain event envelope on NATS

Date: 2026-12-04. Status: accepted.

## Context

Subsystems talk to each other only through domain events on NATS JetStream. A domain event is a message one subsystem publishes for others, defined in its `events/` package. A consumer needs to identify a message, drop a duplicate, and join its own work to the producer's trace, all without parsing the body.

A domain event is not a wide event. A wide event records an attempt and how it ended. A domain event records a fact that other subsystems can rely on, so it is published only after the work succeeded.

## Decision

A domain event carries CloudEvents 1.0 attributes as NATS headers, in binary content mode, as the CloudEvents NATS protocol binding defines it. The message body is the event data alone.

- Each attribute is a header named `ce-<attribute>`, percent-encoded as the binding requires.
- `ce-specversion` is `1.0`.
- `ce-type` is the event name, `<subsystem>.<thing_happened>`, lowercase and in the past tense, for example `loot.box_released`. It names a fact, so it differs from the wide event that published it, such as `loot.release_box`.
- The NATS subject is the `ce-type`, so `loot.box_released` publishes on subject `loot.box_released`, and a consumer can subscribe to `loot.>`. Each `events/` package declares the type once and uses it for both.
- `ce-source` is `/<subsystem>`, for example `/loot`.
- `ce-id` is 128 bits written as 32 hex characters, unique across every source and not only its own. It is fixed when the fact is recorded, not when it is published, so running the same work twice yields the same ID:
  - A fact a consumer publishes in response to a message takes the first 128 bits of the SHA-256 of the inbound `ce-source`, inbound `ce-id`, and outbound `ce-type`. Redelivery of the inbound message produces the same ID.
  - Any other fact gets 128 random bits from `crypto/rand` when it is recorded, and the ID is stored with it.
- The publisher sets `Nats-Msg-Id` to the `ce-id`, so JetStream drops a retried publish inside the stream's duplicate window.
- A consumer is idempotent on `ce-id`. The duplicate window is minutes long and does not cover redelivery to a consumer, so JetStream alone does not prevent duplicates.
- `ce-time` is when the fact became true, as an RFC 3339 string in UTC with millisecond precision, like every timestamp in ADR 2.
- `ce-datacontenttype` is `application/json`. The NATS binding carries it in that header, unlike the HTTP binding, which uses `Content-Type`. The body is the event's Go struct, encoded with `encoding/json`.
- The W3C trace context headers, `traceparent` and `tracestate`, travel next to the `ce-` headers. The consumer's wide event continues the producer's trace, so one trace shows a journey across subsystems. It is the entry span ADR 2 defines. Its remote parent is the producer's entry span: the helper injects the context of the wide event, not of whatever child span is active, so the parent is always a wide event.

A helper in `internal/platform/natsx` writes and reads all of these headers. Managers do not set them by hand. There is no CloudEvents SDK, because the envelope is a few headers and the standard library covers it.

## Consequences

- A consumer can route and trace a message, and find its deduplication key, from its headers alone.
- An SLI that spans two subsystems can join their wide events on the trace ID.
- `ce-time` comes from the producer's clock. An SLI that subtracts it from the consumer's clock includes clock skew, and its journey file must say how much skew it tolerates.
- This ADR does not tie a publish to the database commit. Until that decision, a crash between commit and publish loses the event. A transactional outbox is the likely answer, and it gets its own ADR. That ADR also covers a client that retries a request after the commit, which records a second fact with a new ID.
- If the project later needs CloudEvents structured mode or another transport binding, the helper grows or an SDK gets its own ADR.
