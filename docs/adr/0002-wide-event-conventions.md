# 2. Wide event conventions

Date: 2026-12-04. Status: accepted.

## Context

Every SLI is a ClickHouse query over wide events, and every telemetry test asserts an event's fields. Both need one contract: what an event is, how its fields are named, which fields are always there, and where the list of events lives.

Services also publish domain events to each other on NATS. Those are a different thing from wide events, and they need a common envelope so a consumer can identify a message without parsing its body.

## Decision

### Wide events

A wide event is telemetry. It is the root span of one unit of work in one service, with every fact about that work set as a span attribute.

- A unit of work is one inbound HTTP request, one consumed NATS message, or one run of a scheduled job. Each emits exactly one wide event per service.
- Child spans may exist for timing. They carry no fields that an SLI or a test reads.
- Events are named `<subsystem>.<thing_happened>`: lowercase, past tense, for example `loot.box_opened`.
- Field keys are `snake_case` with no dots. Attributes that the OpenTelemetry SDK and its semantic conventions set, such as `service.name`, keep their own names.
- Field types are `string`, `int`, `float`, and `bool`. Identifiers are strings ending in `_id`. Durations are integers ending in `_ms`.
- No secrets, tokens, or personal data in any field.

Every wide event carries these fields:

| Field | Type | Meaning |
|---|---|---|
| `event_name` | string | The event's name, as listed in the schema |
| `subsystem` | string | The subsystem that owns the event |
| `outcome` | string | `ok` or `error` |
| `error_kind` | string | A short, stable reason. Set only when `outcome` is `error` |

The span itself supplies the trace ID, start time, and duration. The SDK resource supplies `service.name` and `service.version`. Events do not repeat them.

### Schema format

The schema is one JSON file, `docs/events/schema.json`. It lists the common fields once, then each event with its name, owning subsystem, and fields. A field has a name, a type, and an `sli` flag that marks it as read by an SLI query.

```json
{
  "common": [
    { "name": "outcome", "type": "string" }
  ],
  "events": [
    {
      "name": "loot.box_opened",
      "owner": "loot",
      "fields": [
        { "name": "crawler_id", "type": "string" },
        { "name": "open_delay_ms", "type": "int", "sli": true }
      ]
    }
  ]
}
```

A Go test reads the file with `encoding/json`. The alternatives each cost a dependency: JSON Schema needs a validator, YAML needs a parser, and OpenTelemetry Weaver needs both a parser and a new tool.

### Domain events on NATS

A domain event is a message one subsystem publishes for others, defined in its `events/` package. It carries CloudEvents attributes as NATS headers, and the message body is the event data alone.

- Each attribute is a header named `ce-<attribute>`.
- Every message carries `ce-specversion` (`1.0`), `ce-id`, `ce-source`, `ce-type`, and `ce-time`.
- A helper in `internal/platform/natsx` writes and reads these headers. Managers do not set them by hand.
- There is no CloudEvents SDK. The envelope is five headers, and the standard library covers it.

## Consequences

- Telemetry tests and SLI queries check field names against one file.
- A field used by an SLI cannot be renamed without changing the schema, which shows up in review.
- Facts that would have gone on child spans go on the root span, so managers pass the root span's event down or return values up.
- If the project later needs CloudEvents structured mode or another transport binding, the helper grows or an SDK gets its own ADR.
