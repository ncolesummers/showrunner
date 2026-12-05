# 4. Domain event envelope on NATS

Date: 2026-12-04. Status: accepted.

## Context

Subsystems talk to each other only through domain events on NATS JetStream. A domain event is a message one subsystem publishes for others, defined in its `events/` package. A consumer needs to identify a message, drop a duplicate, and join its own work to the producer's trace, all without parsing the body.

A domain event is not a wide event. A wide event records an attempt and how it ended. A domain event records a fact that other subsystems can rely on, and it is published only when the work succeeded.

## Decision

A domain event carries CloudEvents 1.0 attributes as NATS headers, in binary content mode. The message body is the event data alone.

- Each attribute is a header named `ce-<attribute>`.
- `ce-specversion` is `1.0`.
- `ce-type` is the event name, `<subsystem>.<thing_happened>`, lowercase and in the past tense, for example `loot.box_released`. It names a fact, so it differs from the wide event that published it, such as `loot.release_box`.
- `ce-source` is `/<subsystem>`, for example `/loot`.
- `ce-id` is unique for its `ce-source`. The publisher also sets `Nats-Msg-Id` to the same value, so JetStream drops a duplicate when a publish is retried.
- `ce-time` is when the fact became true, as an RFC 3339 string in UTC with millisecond precision, like every timestamp in ADR 2.
- `ce-datacontenttype` is `application/json`. The body is the event's Go struct, encoded with `encoding/json`.
- The W3C trace context headers, `traceparent` and `tracestate`, travel next to the `ce-` headers. The consumer's wide event continues the producer's trace, so one trace shows a journey across subsystems. It is still the root span within its own service, as ADR 2 requires, with the producer's span as its remote parent.

A helper in `internal/platform/natsx` writes and reads all of these headers. Managers do not set them by hand. There is no CloudEvents SDK, because the envelope is a few headers and the standard library covers it.

## Consequences

- A consumer can route, deduplicate, and trace a message from its headers alone.
- An SLI that spans two subsystems can join their wide events on the trace ID.
- `ce-time` comes from the producer's clock. An SLI that subtracts it from the consumer's clock includes clock skew, and its journey file must say how much skew it tolerates.
- If the project later needs CloudEvents structured mode or another transport binding, the helper grows or an SDK gets its own ADR.
