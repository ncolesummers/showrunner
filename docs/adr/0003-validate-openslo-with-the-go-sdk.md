# 3. Validate OpenSLO files with the OpenSLO Go SDK

Date: 2026-12-04. Status: accepted.

## Context

Each journey SLO is an OpenSLO YAML file. `make check` has to fail when one does not parse or does not validate. The standard library has no YAML parser and knows nothing about OpenSLO, so this needs a dependency, and a new dependency needs an ADR.

Two tools exist, both from the OpenSLO project:

- `oslo`, a CLI. Its last release was in June 2025.
- `github.com/OpenSLO/go-sdk`, a library. Its last release was in May 2026, and it is still being changed.

## Decision

Use `github.com/OpenSLO/go-sdk`, pinned in `go.mod`, from a test only.

- OpenSLO files live in `slo/`, one file per SLO, with the `.yaml` extension.
- `slo/` holds OpenSLO files, the Go test, and Markdown. The test fails on any other file, such as `.yml`, `.YAML`, or `.json`, so no SLO goes unvalidated. It skips dotfiles, which editors and the OS create, and fails on a symlink, which it would not follow.
- `slo/slo_test.go` decodes and validates every `.yaml` file under `slo/`. It fails on a file that does not parse, repeats a key, has an unknown field, or breaks an OpenSLO rule.
- It also fails on a file that holds anything other than exactly one `openslo/v1` object of kind SLO, and on any reference to another object. OpenSLO names every reference with a key ending in `Ref`, such as `indicatorRef`, `alertPolicyRef`, or `metricSourceRef`, and the test rejects all of them. Keys inside `labels` and `annotations` are free-form names, not references, so the test skips them. Each file stands alone.
- `make check` and `make test` already run `go test ./...`, so there is no new Make target and no new binary in `./bin`.
- The same function is tested against broken files written to a temporary directory. No broken file is committed.
- No package outside `slo/` imports the SDK. It does not ship in any service binary.

The CLI lost because a test would have to shell out to a binary that exists only after `make tools`, and unit tests must pass with nothing but Go.

## Consequences

- `go.mod` gains the SDK and six modules it needs: `nobl9/govy`, `sigs.k8s.io/yaml`, `go.yaml.in/yaml/v2`, `golang.org/x/mod`, `golang.org/x/sync`, and `golang.org/x/tools`. Dependabot updates them.
- The test also imports `go.yaml.in/yaml/v2` directly, for a strict pass that rejects duplicate keys, because the SDK's decoder keeps the last value. That makes it a direct requirement, not a new module.
- `make vuln` does not scan them, because `govulncheck` skips test files unless it is given `-test`. A run with `-test` on 2026-12-04 found nothing that this code calls.
- `spec.service` is a name only. No Service object exists to check it against.
- The test does not run the ClickHouse query in an SLI. Since #22 it does check the query's field names: each query must filter on `showrunner.event.name`, and every span field it reads must be a field of each event it names, in the registry from ADR 6. The check reads text, not SQL, so it accepts only what it can verify: ClickHouse metric sources, reads written as `SpanAttributes['key']`, an event filter written with `=`, `==`, or `IN`, and conditions joined by `AND`, never `OR` or `NOT`. A query that reads `ResourceAttributes` fails, because the registry does not describe resource fields yet. The check does not look at the table's own columns, such as `Duration` or `Timestamp`, so a misspelled column passes.
- The SDK is pre-1.0. An upgrade can tighten or loosen validation, so each upgrade is its own PR.
