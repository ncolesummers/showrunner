# 2. Wide event conventions

Date: 2026-12-04. Status: accepted.

## Context

Every SLI is a ClickHouse query over wide events, and every telemetry test asserts an event's fields. Both need one contract: what an event is, how its fields are named, which fields are always there, and where the list of events lives.

## Decision

### Wide events

A wide event is telemetry. It is the root span of one unit of work in one service, with every fact about that work set as a span attribute.

- A unit of work is one inbound HTTP request, one consumed NATS message, or one run of a scheduled job. Each emits exactly one wide event per service.
- Child spans may exist for timing. They carry no fields that an SLI or a test reads.
- Events are named for the unit of work, `<subsystem>.<verb>_<object>`, in lowercase, for example `loot.open_box`. The name says what was attempted, and `outcome` says how it ended, so `loot.open_box` with `outcome` of `error` reads correctly. This rule covers wide events only. Domain events on NATS report facts, and get their own convention.
- Field keys are `snake_case` with no dots. Attributes that the OpenTelemetry SDK and its semantic conventions set, such as `service.name`, keep their own names.
- Field types are `string`, `int`, `float`, and `bool`. Identifiers are strings ending in `_id`. Durations are integers ending in `_ms`. Timestamps are RFC 3339 strings in UTC with millisecond precision, ending in `_at`.
- No secrets, tokens, or personal data in any field.

Every wide event carries the first three of these fields. It carries `error_kind` only when `outcome` is `error`, and never otherwise.

| Field | Type | Meaning |
|---|---|---|
| `event_name` | string | The event's name, as listed in the schema |
| `subsystem` | string | The subsystem that owns the event |
| `outcome` | string | Exactly `ok` or `error` |
| `error_kind` | string | A short, stable reason for the error |

The span itself supplies the trace ID, start time, and duration. The SDK resource supplies `service.name` and `service.version`. Events do not repeat them.

### Schema format

The schema is one JSON file, `docs/events/schema.json`. It lists the common fields once, then each event with its name, its `subsystem`, and its fields. A field has a name and a type, and two optional flags:

- `sli` marks a field that an SLI query reads.
- `on_error` marks a field that is set when `outcome` is `error` and absent when it is `ok`. A field without it is always set.

A telemetry test can therefore check both directions from the schema alone: every listed field is present when it should be, and an `on_error` field is absent on success.

```json
{
  "common": [
    { "name": "event_name", "type": "string" },
    { "name": "subsystem", "type": "string" },
    { "name": "outcome", "type": "string", "sli": true },
    { "name": "error_kind", "type": "string", "on_error": true }
  ],
  "events": [
    {
      "name": "loot.open_box",
      "subsystem": "loot",
      "fields": [
        { "name": "crawler_id", "type": "string" },
        { "name": "box_id", "type": "string" },
        { "name": "item_count", "type": "int" }
      ]
    }
  ]
}
```

A Go test reads the file with `encoding/json`. The alternatives each cost a dependency: JSON Schema needs a validator, YAML needs a parser, and OpenTelemetry Weaver needs both a parser and a new tool.

## Consequences

- Telemetry tests and SLI queries check field names against one file.
- A field used by an SLI cannot be renamed without changing the schema, which shows up in review.
- Facts that would have gone on child spans go on the root span, so managers pass the root span's event down or return values up.
- The domain event envelope on NATS is a separate decision, in its own ADR.
