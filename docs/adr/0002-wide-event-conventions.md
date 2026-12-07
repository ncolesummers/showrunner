# 2. Wide event conventions

Date: 2026-12-04. Status: accepted.

## Context

Every SLI is a ClickHouse query over wide events, and every telemetry test asserts an event's fields. Both need one contract: what an event is, how its fields are named, which fields every event carries, who sets each one, and where the list of events lives.

## Decision

### Wide events

A wide event is telemetry. It is the entry span of one unit of work in one service, with every fact about that work set as a span attribute.

- A unit of work is one inbound HTTP request, one consumed NATS message, or one run of a scheduled job. Each emits exactly one wide event per service.
- The entry span is the first span the service starts for that work. It may have a remote parent, from a `traceparent` header on a request or a message. Tests and SLI queries find wide events by `event_name`, never by an empty parent span ID.
- Child spans may exist for timing. They carry no fields that an SLI or a test reads.
- Events are named for the unit of work, `<subsystem>.<verb>_<object>`, in lowercase, for example `loot.open_box`. The name says what was attempted, and `outcome` says how it ended, so `loot.open_box` with `outcome` of `error` reads correctly. This rule covers wide events only. Domain events on NATS report facts, and get their own convention.
- A field that OpenTelemetry semantic conventions define keeps its name, dots included, such as `http.route`. The project pins semantic conventions v1.45.0, and moving to a later version is its own PR.
- Every other field is `snake_case` with no dots.
- Field types are `string`, `int`, `float`, and `bool`. Identifiers are strings ending in `_id`. Durations are integers ending in `_ms`. Timestamps are RFC 3339 strings in UTC with millisecond precision, ending in `_at`.
- No secrets, tokens, or personal data in any field.

### Contract fields

Every wide event carries these. Shared code in `internal/platform` sets them for every kind of unit of work, never a handler, so none is ever unset. That includes a request that panics, and a request that matches no route, which is the event `<subsystem>.match_route` with `outcome` of `ok`.

| Field | Type | Meaning |
|---|---|---|
| `event_name` | string | The event's name, as listed in the schema |
| `subsystem` | string | The subsystem that owns the event |
| `outcome` | string | `error` when the service failed: a 5xx, a panic, or a message it could not handle. Otherwise `ok`, including a 4xx, because the client caused it |
| `error.type` | string | Set only when `outcome` is `error`. A short, stable, `snake_case` class from a list the project owns, such as `timeout` or `panic`, never a Go type name |

On error, that code also records the error as an `exception` span event, whose `exception.message` is stable, and sets the span status to Error. The message goes on the event, not the status description, because HTTP instrumentation resets the status on a 5xx and the description is lost.

### Standard fields

These come from instrumentation, not from handlers. The names follow semantic conventions v1.45.0.

| Group | Fields | Units of work | Set on |
|---|---|---|---|
| HTTP | `http.request.method`, `http.response.status_code`, `url.scheme`, `url.path`, `server.address`, `network.protocol.version`, `user_agent.original`, `http.request.body.size`, `http.response.body.size` | HTTP | span |
| Route | `http.route`, the ServeMux pattern such as `/crawlers/{id}` | HTTP | span |
| Timing | Start time and duration, from the span itself | all | span |
| Service and build | `service.name`, `service.version`, `deployment.environment.name` | all | resource |
| Commit and PR | `vcs.ref.head.revision`, `vcs.change.id`, `vcs.repository.url.full`, `cicd.pipeline.run.id` | all | resource |
| Kubernetes | `k8s.namespace.name`, `k8s.deployment.name`, `k8s.pod.name`, `k8s.node.name` | all | collector |
| Container | `k8s.container.name` | all | resource |

- Duration stays on the span and is not copied into a field. A step inside the unit of work that needs its own timing gets a `<step>_ms` field, such as `roll_ms`, not a child span that an SLI would have to join.
- HTTP instrumentation also records `client.address`, `network.peer.address`, `network.peer.port`, and `url.query`. An address is personal data and a query string can hold a token, so these are removed before storage. They are not in the schema.
- Fields for a consumed NATS message are deferred to the first consumer. The messaging conventions are still in development, and that PR picks the names.
- Commit and PR fields describe the build. CI supplies them, because the Go toolchain stamps a commit only in some builds and never a PR number.
- Kubernetes fields are added by the OpenTelemetry Collector after the span leaves the process. This repo has no deploy manifests yet, so they are a deployment requirement that nothing here tests.

### Schema format

The schema is one JSON file, `docs/events/schema.json`. It lists the common fields once, then each event with its name, its `subsystem`, and its fields. A field has a name and a type, plus:

- `set_on`: `span`, `resource`, or `collector`. A unit test can check `span` and `resource` fields in process. Only an end-to-end test sees `collector` fields. An SLI query reads `span` fields from `SpanAttributes` and the others from `ResourceAttributes`. The default is `span`.
- `units`: the kinds of unit of work that carry the field, from `http`, `nats`, and `job`. The default is all of them.
- `sli`: the field is read by an SLI query.
- `on_error`: the field is set when `outcome` is `error` and absent when it is `ok`. A field without it is always set.

A telemetry test can therefore decide from the schema alone which fields an event must carry, which it must not, and where to look for each.

```json
{
  "common": [
    { "name": "event_name", "type": "string" },
    { "name": "subsystem", "type": "string" },
    { "name": "outcome", "type": "string", "sli": true },
    { "name": "error.type", "type": "string", "on_error": true },
    { "name": "http.route", "type": "string", "units": ["http"] },
    { "name": "service.version", "type": "string", "set_on": "resource" },
    { "name": "k8s.pod.name", "type": "string", "set_on": "collector" }
  ],
  "events": [
    {
      "name": "loot.open_box",
      "subsystem": "loot",
      "fields": [
        { "name": "crawler_id", "type": "string" },
        { "name": "box_id", "type": "string" },
        { "name": "item_count", "type": "int" },
        { "name": "roll_ms", "type": "int" }
      ]
    }
  ]
}
```

A Go test reads the file with `encoding/json`. The alternatives each cost a dependency: JSON Schema needs a validator, YAML needs a parser, and OpenTelemetry Weaver needs both a parser and a new tool.

## Consequences

- Telemetry tests and SLI queries check field names against one file.
- A field used by an SLI cannot be renamed without changing the schema, which shows up in review.
- Facts that would have gone on child spans go on the entry span, so managers pass the span's event down or return values up.
- Handlers set only domain fields. The contract fields come from shared code in `internal/platform`, and the standard fields from instrumentation, so they cannot drift between services.
- `vcs.*` and `cicd.*` are release candidates in semantic conventions, not stable. A rename arrives as part of a version upgrade PR.
- ClickHouse stores attribute values as strings, so an SLI query casts a number before comparing it, as in `toInt64(SpanAttributes['http.response.status_code']) >= 500`.
- How the instrumentation is wired, and which libraries it uses, is a separate decision, in its own ADR.
