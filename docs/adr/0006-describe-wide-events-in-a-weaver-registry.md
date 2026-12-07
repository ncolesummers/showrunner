# 6. Describe wide events in a Weaver registry

Date: 2026-12-06. Status: accepted.

## Context

ADR 2 requires one machine-readable list of every wide event, its fields, their types, and their presence. Tests and reviews check against it. It has to reference upstream semantic convention fields, such as `http.route`, without copying them, and it has to enforce ADR 2's naming rules.

A hand-written JSON file and a Go test could do that, but the project would invent its own format for presence, upstream references, and naming checks. OpenTelemetry Weaver already does all of it, in the same format the upstream semantic conventions and the GenAI conventions are written in.

A spike on 2026-12-06 ran Weaver v0.29.0 against a registry for two loot events. Results below marked as tested come from it.

## Decision

The event list is a Weaver registry in `telemetry/registry/`, in Weaver's `definition/2` format.

- **Dependency.** The manifest depends on semantic conventions v1.45.0, the version ADR 2 pins. Upstream fields are referenced by name, never redefined.
- **Events.** Each wide event is a span definition whose `type` is the event's name, such as `loot.open_box`. A live check matches a span to its definition by `showrunner.event.name`.
- **Presence.** ADR 2's levels map to Weaver's `requirement_level`: `required`, `conditionally_required` with the condition in words, and `recommended`. A policy fails on any other level, such as Weaver's `opt_in`, which ADR 2 does not allow. The contract fields are one attribute group that every span definition includes.
- **Policies.** Rego policies in `telemetry/registry/policies/` enforce ADR 2. Each fails the check on one of these:
  - a field the project defines without a dot, or with a level that is not `snake_case`
  - a type ADR 2 does not allow, such as an array, or one that does not match the last level's suffix. A string enum counts as a string.
  - a field the project defines whose first level is any upstream namespace, so neither a new namespace nor a field inside an upstream one gets through
  - a reference to a field that holds personal data or can hold a token: `client.address`, `network.peer.*`, and `url.query`
  - a field the project defines whose name contains `token`, `secret`, or `password`

  `telemetry/testdata/violations/` breaks each policy exactly once, and `make registry-check` fails unless every policy fires there once. A secret under an innocent name still depends on review.
- **Generated Go.** A project template in `telemetry/templates/` generates `internal/platform/telemetry/wideevent`: attribute keys, enum values, and a table of each event's fields with their presence. `make registry-gen` writes it and runs `gofmt`. The generated file is committed, so `-short` tests need no Weaver. Typed setters such as `BoxID(v string)` wait for the first code that sets a field, so their tests ship with them. The condition text cannot be executed, so a test checks each condition, such as `error.type` present exactly when the outcome is `error`, by hand.
- **Tool.** `make tools` installs Weaver v0.29.0 into `./bin`, pinned by version and SHA-256. CI uses the same pinned version. Each upgrade is its own PR, because v0.29.0 alone had 12 breaking changes.

### What gates now

- `weaver registry check --v2` with the project policies. It fails on errors and policy violations.
- Generated-code drift: CI regenerates the Go package and fails if it differs from the committed file.

### What waits

- Live checking. `weaver registry live-check` compares real spans with the registry and exits non-zero on a violation. Tested: it caught a missing required field, both sides of the `error.type` condition with a custom policy, and the personal-data fields. It waits for the first end-to-end test with real traffic.
- `--future`. It turns every upstream warning into an error, and the v1.45.0 dependency has about 90 of them. Tested: the check fails on upstream files the project cannot change. Revisit when upstream is clean.
- Failing on warnings from the project's own files. The spike found no way to do it without also failing on upstream warnings.

## Rejected

- A hand-written JSON schema, read by a Go test. It would need its own format for presence, upstream references, and naming checks, and it would teach a format nobody else uses.

## Consequences

- The registry checks run from the Makefile, a gate file, so changing them needs the owner's approval. CI runs `make tools` and `make check`, so it picks them up unchanged.
- Each check clones the upstream semantic conventions at the pinned commit into `~/.weaver`, so the registry check and the drift check need the network and a writable home directory. Unit tests do not. A tag can move, so the manifest pins the dependency to the commit the tag pointed to on 2026-12-06, `fb30ca1`. Tested: Weaver accepts a commit in `registry_path`.
- `definition/2` is labeled alpha. A format change arrives with a Weaver upgrade PR.
- A rename keeps the old field as deprecated, with `renamed_to`, so `weaver registry diff` reports it as a rename and not as one field removed and another added. Tested.
- Weaver's `missing_namespace` advice flags fields without a namespace. Every field of ours has one, so the live check should need no filter for it. The spike's live check ran before the fields were renamed domain first, so this is untested.
- Contributors learn the format and tools that upstream semantic convention work uses.
