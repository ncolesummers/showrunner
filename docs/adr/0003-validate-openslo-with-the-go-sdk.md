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
- `slo/slo_test.go` decodes and validates every `.yaml` file under `slo/`. It fails on a file that does not parse, has an unknown field, breaks an OpenSLO rule, or has an extension that is not exactly `.yaml`, such as `.yml` or `.YAML`.
- It also fails on a file that holds anything other than exactly one object of kind SLO, and on an SLO that uses `indicatorRef`. Indicators are defined inline, so each file stands alone.
- `make check` and `make test` already run `go test ./...`, so there is no new Make target and no new binary in `./bin`.
- The same function is tested against broken files written to a temporary directory. No broken file is committed.
- No package outside `slo/` imports the SDK. It does not ship in any service binary.

The CLI lost because a test would have to shell out to a binary that exists only after `make tools`, and unit tests must pass with nothing but Go.

## Consequences

- `go.mod` gains the SDK and six indirect modules: `nobl9/govy`, `sigs.k8s.io/yaml`, `go.yaml.in/yaml/v2`, `golang.org/x/mod`, `golang.org/x/sync`, and `golang.org/x/tools`. Dependabot updates them.
- `make vuln` does not scan them, because `govulncheck` skips test files unless it is given `-test`. A run with `-test` on 2026-12-04 found nothing that this code calls.
- `spec.service` is a name only. No Service object exists to check it against.
- Validation is structural. It does not run the ClickHouse query in an SLI or check its field names against the event schema. Those checks belong to the SLO definition issues.
- The SDK is pre-1.0. An upgrade can tighten or loosen validation, so each upgrade is its own PR.
