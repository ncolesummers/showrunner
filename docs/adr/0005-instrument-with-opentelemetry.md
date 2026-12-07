# 5. Instrument with OpenTelemetry

Date: 2026-12-06. Status: accepted.

## Context

ADR 2 lists the fields every wide event carries and where each is set. Something has to set them. The project prefers automatic instrumentation, because a field that no handler writes by hand cannot be forgotten or misspelled. The standard library has no tracing, so this needs dependencies, and a new dependency needs an ADR.

Go offers three kinds of automatic instrumentation:

- Library instrumentation: a wrapper around a handler or client, such as `otelhttp`.
- Compile-time instrumentation: `otelc` rewrites the build to insert hooks. It is stable, at v1.3.0.
- eBPF instrumentation: OBI watches the process from the kernel. The older Go-only project is archived.

## Decision

Use the OpenTelemetry Go SDK with library instrumentation, and push everything else to configuration. Each field group from ADR 2 lands in the cheapest tier that can set it.

| Tier | What sets it | Field groups |
|---|---|---|
| Configuration | `OTEL_SERVICE_NAME` and `OTEL_RESOURCE_ATTRIBUTES`, read by the SDK's default resource | `service.name`, `deployment.environment.name` |
| Configuration | The Collector's `k8sattributes` processor | `k8s.namespace.name`, `k8s.deployment.name`, `k8s.pod.name`, `k8s.node.name` |
| Configuration | The Kubernetes Downward API, into `OTEL_RESOURCE_ATTRIBUTES` | `k8s.container.name`, which the processor does not add by default |
| Configuration | The Collector's `transform` processor, with `delete_key` | Removes `client.address`, `network.peer.address`, `network.peer.port`, and `url.query` |
| One wrap | `otelhttp.NewHandler(otelhttp.RouteMiddleware(mux), name, otelhttp.WithRouteTracking())` | HTTP, route, and timing, and Error status on a 5xx |
| Hand-written | The middleware in `internal/platform/telemetry`, inside the `otelhttp` wrap | `event_name`, `subsystem`, `outcome`, `error.type`, the `exception` event, and panics |
| Hand-written | A `telemetry` helper that wraps a scheduled job's function | The entry span and the contract fields for a job run |
| Hand-written | Build flags, read by `internal/platform/telemetry` | `service.version` and the commit and PR fields |
| Hand-written | The helper in `internal/platform/natsx` | Trace context on NATS messages, and, from the first consumer, the entry span and contract fields for a consumed message |

- Dependencies: `go.opentelemetry.io/otel` and its SDK at v1.48.0, the OTLP trace exporter, and `otelhttp` v0.73.0, pinned in `go.mod`. `otelhttp` v0.73.0 emits semantic conventions v1.45.0, the version ADR 2 pins, and the telemetry test checks its field names against the schema, so a mismatch after an upgrade fails the build. The first PR that emits a span adds them. Each upgrade is its own PR, because it can change field names.
- `otelhttp` must use `RouteMiddleware` and `WithRouteTracking`. Wrapping the ServeMux alone names the span after the route but leaves `http.route` unset.
- `otelhttp` sets no `error.type` on a server span, and on a 5xx it sets Error status with an empty description after the inner handler returns. So the middleware owns `error.type`, and puts the message on an `exception` event, which the reset does not touch.
- The process builds one resource with `resource.New`, using `WithFromEnv`, `WithTelemetrySDK`, the semantic conventions v1.45.0 schema URL, and the build attributes. It does not merge with `resource.Default()`, whose schema URL can differ and make the merge fail. A unit test asserts that fields from both the environment and the build flags are on it.
- CI passes the commit SHA, PR number, repository URL, and pipeline run ID with `-ldflags -X`. A local build falls back to `vcs.revision` from `runtime/debug.ReadBuildInfo`, and leaves the commit unset when `vcs.modified` is true, because then the revision does not match the code. A missing `vcs.change.id` or `cicd.pipeline.run.id` marks a build that CI did not make.
- NATS has no Go instrumentation, so `natsx` injects and extracts trace context itself, as ADR 4 describes.
- A unit test uses the SDK's in-memory exporter to assert the span and resource fields. It cannot see the fields the Collector adds or removes.

### Rejected

- `otelc`: it installs its own tracer provider from `OTEL_*` variables and silently skips the application's own `otel.SetTracerProvider` call, so the resource from build flags would be lost. It pins semantic conventions v1.37.0, not v1.45.0. Plain `go test` is not instrumented, so a `-short` telemetry test would see no HTTP fields. Its builds also edit `go.mod` for their duration. These come from reading its v1.3.0 source, not from a run. Revisit when it can defer to an application's provider.
- OBI: it needs a privileged container with host PID, it does not carry trace context over NATS, and it steps aside when the application registers its own provider. It cannot produce the entry span that handlers add fields to.
- Removing personal data in process: `otelhttp` has no option to skip an attribute, and the SDK cannot delete one from a live span. The only in-process way wraps the exporter with the `tracetest` package, a test helper in production code.

## Consequences

- Handlers add only domain fields, with `trace.SpanFromContext`.
- The Collector is part of the contract. Without its two processors, events lack Kubernetes fields and keep personal data. The deploy PR that adds it must configure both, and an end-to-end test must check them.
- Personal data reaches the Collector before it is removed. The Collector runs inside the cluster, so the data never reaches storage.
- NATS consumer fields wait for the first consumer, as ADR 2 says. Until then, every unit of work that exists, a request or a job, has an entry span with the contract fields.
