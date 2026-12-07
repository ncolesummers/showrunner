# 2. Wide event conventions

Date: 2026-12-04. Status: accepted.

## Context

Every SLI is a ClickHouse query over wide events, and every telemetry test asserts an event's fields. Both need one contract: what an event is, how its fields are named, which fields every event carries and when, and who sets each one.

## Decision

### Wide events

A wide event is telemetry. It is the entry span of one unit of work in one service, with every fact about that work set as a span attribute.

- A unit of work is one inbound HTTP request, one consumed NATS message, or one run of a scheduled job. Each emits exactly one wide event per service.
- The entry span is the first span the service starts for that work. It may have a remote parent, from a `traceparent` header on a request or a message. Tests and SLI queries find wide events by `showrunner.event.name`, never by an empty parent span ID.
- Child spans may exist for timing. They carry no fields that an SLI or a test reads.
- Events are named for the unit of work, `<subsystem>.<verb>_<object>`, in lowercase, for example `loot.open_box`. The name says what was attempted, and `showrunner.outcome` says how it ended, so `loot.open_box` with an outcome of `error` reads correctly. This rule covers wide events only. Domain events on NATS report facts, and get their own convention.
- No secrets, tokens, or personal data in any field.

### Field names

The names follow the OpenTelemetry naming guidance, so they read the same as the upstream semantic conventions.

- A field that the semantic conventions define keeps its name, such as `http.route`. The project pins semantic conventions v1.45.0, and moving to a later version is its own PR.
- Every other field is named domain first, `{domain}.{component}.{property}`, with dots between levels and `snake_case` within a level, for example `box.release.latency_ms`. Every name has at least one dot.
- A property of a thing is a level of its own: `box.id` and `box.tier`, not `box_id`, because a box has more than one property.
- The first level is one of the project's namespaces: `showrunner` for fields every wide event carries, and a game domain, such as `crawler`, `box`, `safe_room`, or `floor`, for everything else. A new namespace must not exist upstream, so `app`, `event`, and `user` are out. No field of ours goes inside an upstream namespace.
- Field types are `string`, `int`, `float`, and `bool`. The last level sets the type: `id` or a name ending in `_id` is a string, a name ending in `_ms` is an int duration, and a name ending in `_at` is an RFC 3339 string in UTC with millisecond precision.

### Presence

Each field has one of three presence levels, the same ones the semantic conventions use.

- Required: present on every event that lists it.
- Conditionally required: present exactly when its condition holds, and absent otherwise.
- Recommended: present when the value is known, such as `user_agent.original` when the request has a `User-Agent` header.

A telemetry test asserts required fields, asserts both sides of each condition, and does not fail on a missing recommended field.

### Contract fields

Every wide event carries these. Shared code in `internal/platform` sets them for every kind of unit of work, never a handler, so none is ever unset. That includes a request that panics, and a request that matches no route, which the gateway records as `gateway.match_route` with an outcome of `ok`.

| Field | Type | Presence | Meaning |
|---|---|---|---|
| `showrunner.event.name` | string | required | The event's name |
| `showrunner.subsystem` | string | required | The subsystem that owns the event |
| `showrunner.outcome` | string | required | `error` when the service failed: a 5xx, a panic, or a message it could not handle. Otherwise `ok`, including a 4xx, because the client caused it |
| `error.type` | string | when the outcome is `error` | A short, stable, `snake_case` class from a list the project owns, such as `timeout` or `panic`, never a Go type name or a status code |

- `otelhttp` v0.73.0 sets no `error.type` on a server span, so the platform code is its only writer. A telemetry test asserts its final value on a 5xx, which catches an instrumentation upgrade that starts writing it.
- On error, the platform code also records the error as an `exception` span event, whose `exception.message` is stable, and sets the span status to Error. The message goes on the event, not the status description, because HTTP instrumentation resets the status on a 5xx and the description is lost.

### Standard fields

These come from instrumentation, not from handlers. The names follow semantic conventions v1.45.0.

| Group | Fields | Units of work | Presence | Set on |
|---|---|---|---|---|
| HTTP | `http.request.method`, `http.response.status_code`, `url.scheme`, `url.path` | HTTP | required | span |
| HTTP | `server.address`, `network.protocol.version`, `user_agent.original`, `http.request.body.size`, `http.response.body.size` | HTTP | recommended | span |
| Route | `http.route`, the ServeMux pattern such as `/crawlers/{id}` | HTTP | when a route matched | span |
| Timing | Start time and duration, from the span itself | all | required | span |
| Service and build | `service.name`, `service.version` | all | required | resource |
| Service and build | `deployment.environment.name` | all | recommended | resource |
| Commit and PR | `vcs.ref.head.revision`, `vcs.repository.url.full` | all | recommended | resource |
| Commit and PR | `vcs.change.id`, `cicd.pipeline.run.id` | all | when CI built the binary | resource |
| Kubernetes | `k8s.container.name` | all | when running in Kubernetes | resource |
| Kubernetes | `k8s.namespace.name`, `k8s.deployment.name`, `k8s.pod.name`, `k8s.node.name` | all | when running in Kubernetes | collector |

- Duration stays on the span and is not copied into a field. A step inside the unit of work that needs its own timing gets a `{domain}.{step}.duration_ms` field, such as `box.roll.duration_ms`, not a child span that an SLI would have to join.
- HTTP instrumentation also records `client.address`, `network.peer.address`, `network.peer.port`, and `url.query`. An address is personal data and a query string can hold a token, so the process removes them before export. They are in no event's field list.
- Fields for a consumed NATS message are deferred to the first consumer. The messaging conventions are still in development, and that PR picks the names.
- Commit and PR fields describe the build. CI supplies them, because the Go toolchain stamps a commit only in some builds and never a PR number.
- "Set on" says where a test or query finds the field. A unit test can check `span` and `resource` fields in process. Only an end-to-end test in Kubernetes sees `collector` fields. An SLI query reads `span` fields from `SpanAttributes` and the others from `ResourceAttributes`.

### The event list

Every event, its fields, their types, and their presence are written down in one machine-readable list that tests and reviews check against. Its format and tooling are a separate decision, in their own ADR.

## Consequences

- Telemetry tests and SLI queries check field names against one list.
- A field used by an SLI cannot be renamed without changing the list, which shows up in review.
- Facts that would have gone on child spans go on the entry span, so managers pass the span's event down or return values up.
- Handlers set only domain fields. The contract fields come from shared code in `internal/platform`, and the standard fields from instrumentation, so they cannot drift between services.
- Names are longer than bare `snake_case`, in return for matching how OpenTelemetry names things and for a namespace that shows which domain owns each field.
- `vcs.*` and `cicd.*` are release candidates in semantic conventions, not stable. A rename arrives as part of a version upgrade PR.
- ClickHouse stores attribute values as strings, and a missing key reads as an empty string, so an SLI query casts with a function that tolerates both, as in `toInt64OrNull(SpanAttributes['http.response.status_code']) >= 500`.
- How the instrumentation is wired, and which libraries it uses, is a separate decision, in its own ADR.
