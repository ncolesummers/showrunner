# 7. Run the local stack with Docker Compose

Date: 2026-12-06. Status: accepted.

## Context

Integration tests need real Postgres and NATS, and every SLI is a ClickHouse query over `otel_traces`. So a laptop and CI both need Postgres, NATS, ClickHouse, and the OpenTelemetry Collector, started by one command.

Every SLO in `slo/` has a 28-day rolling window, and each query reads 28 days of `otel_traces`. The store has to keep spans longer than that, and nothing sets a retention yet.

A probe on 2026-12-06 ran the four pinned images with Docker 29.9.3 and Compose v5.7.0 on arm64. Results marked as tested come from it. Results marked as read come from the Collector's `clickhouseexporter` source at v0.166.0. The probe did not run on amd64. The integration tests in CI are the first run there.

## Decision

Run the stack with Docker Compose, from one file, `deploy/local/compose.yaml`. The Collector's configuration sits next to it. CI starts the same file.

- `make up` runs `docker compose up --detach --wait`, and `make down` removes the containers.
- Data lives in named volumes, which `make down` keeps. Removing them is a separate target.
- Every published port binds to `127.0.0.1`. The file holds fixed development credentials, which are not secrets.
- There is one Postgres server. How subsystems divide it is decided with the first migration.
- NATS runs with JetStream on.
- The Collector receives OTLP over HTTP only, as ADR 5 chose for the exporter, and writes traces with the `clickhouse` exporter.

### Images

Each image is written as `tag@sha256:digest`. Docker pulls by the digest, and the tag is there for the reader. Each digest names a multi-platform index that covers `linux/amd64` for CI and `linux/arm64` for an Apple laptop. All four come from Docker Hub.

| Service | Image and tag | Digest |
|---|---|---|
| Postgres | `postgres:18.7-alpine3.24` | `sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71` |
| NATS | `nats:2.15.3-alpine` | `sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a` |
| ClickHouse | `clickhouse/clickhouse-server:26.8.57.3` | `sha256:ceb5fa97b5df91f1f4226f1150351f82146b7eec783441da8ed567c77fd76294` |
| Collector | `otel/opentelemetry-collector-contrib:0.166.0` | `sha256:3e18fe04181de50bdd72e23ad4a4d6214b54351e63d496f1c58127cc4541ad7f` |

- Postgres 18.7, not 19.0. Docker Hub had no 19 patch release on the probe date.
- ClickHouse 26.8 is the current long-term support line.
- The Collector is the contrib distribution, because the core one has no `clickhouse` exporter. Tested: `components` lists it.
- Each upgrade is its own PR.

### Retention

The exporter sets `ttl: 840h`, which is 35 days: the 28-day window plus 7 days. The margin lets a query rebuild a window as it stood up to a week ago, to study an incident after the fact.

- Read: the default `ttl` is 0, which keeps spans forever.
- Tested: 840h becomes `TTL toDateTime(Timestamp) + toIntervalDay(35)` on `otel_traces`. `Timestamp` is the span's start time.
- Read: the table is partitioned by day and sets `ttl_only_drop_parts = 1`, so ClickHouse drops a whole expired part and rewrites none.
- Tested: a span that started 30 days ago stayed. One that started 40 days ago was accepted and was gone within 8 seconds.
- Read: the exporter creates the table with `CREATE TABLE IF NOT EXISTS`, so `ttl` applies only when the table is first created. Tested: a recreated Collector with 1200h gave a new table 50 days and left the existing one at 35.
- An integration test asserts that the TTL on the `otel_traces` table is at least the longest `timeWindow` in `slo/` plus 7 days. It reads the table, which is what the SLI queries read, so a volume older than a retention change fails it.

## Rejected

- `kind`: a local cluster needs manifests for each of the four services, which is the deploy work of a later milestone. Tests would wait on that work and gain nothing from it.
- `testcontainers-go`: it is a new Go dependency, and it starts containers from test code. Scenarios and a person at a terminal would still need `make up`, so the stack would be defined twice.
- HyperDX in the local stack: no test needs a UI. Adding one is its own decision.
- A tag with no digest: a tag can move, as ADR 6 notes for the upstream registry.

## Consequences

- Integration tests and scenarios need Docker with the Compose plugin. Unit tests under `-short` still need neither.
- There is no new Go dependency.
- The Collector image has no shell, so Compose cannot run a health check inside it, and `--wait` only sees it start. Tested. `make up` polls the Collector's `health_check` extension from the host until it answers 200. Tested: it answers 200 when the pipeline started, and never answers when it did not.
- The Collector starts after ClickHouse is healthy, with `depends_on` and `condition: service_healthy`. The exporter creates its tables at startup. Tested: with ClickHouse stopped, the Collector exits with an error. ClickHouse's health check runs `SELECT 1` with `clickhouse-client`. Tested.
- The default NATS image has no shell either. Tested. The Alpine one has `wget`, so its health check reads `/healthz` on the monitoring port. Tested.
- The Postgres 18 image declares its volume at `/var/lib/postgresql`, so the named volume mounts there. Tested by inspecting the image.
- Retention here covers `otel_traces` only. Tested: ClickHouse's own `query_log`, `trace_log`, `part_log`, `metric_log`, and `text_log` have no TTL in the pinned image, so they grow in the kept volume. Issue #160 bounds them.
- Changing retention on a stack that already has data needs `ALTER TABLE ... MODIFY TTL`, or a removed volume. Tested: the `ALTER` moved the table from 35 days to 50.
- Read: the exporter's sending queue and `async_insert` are on by default, so the Collector can accept a span before ClickHouse stores it. Tested: a span was queryable within 8 seconds. A test polls for its span and does not sleep.
- The `otel_traces` schema belongs to the exporter, which is beta for traces. Tested: the pinned version stores `SpanAttributes` and `ResourceAttributes` as maps of strings, as ADR 2 and the SLI queries assume. A Collector upgrade can change that, so the SLI query tests run in the upgrade PR.
- The local stack has no Kubernetes, so the `k8s.*` fields of ADR 2 are absent there. An end-to-end test in the cluster checks them, as ADR 5 says.
- `make up`, `make down`, and the CI job change the `Makefile` and `.github/`, which are gate files, so those PRs wait for the owner.
- `.github/dependabot.yml` covers Go modules and GitHub Actions only, so image upgrades are made by hand. Changing that file is a gate change for the owner.
