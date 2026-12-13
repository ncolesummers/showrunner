# AGENTS.md

Rules for any agent working in this repo. Humans follow them too. The automated reviewer checks every PR against this file.

## Commands

| Task | Command |
|---|---|
| Install tools and hooks | `make tools hooks` |
| Start the local stack, which `make check` needs | `make up` |
| Everything CI runs | `make check` |
| Fast loop | `make test` |

Run `make check` before you call work done. If it fails, the work is not done.

## Layout

```
cmd/<service>/main.go      wiring only, no logic
internal/<subsystem>/      root package exposes New(); the only entry point
  events/                  public contract: event types and NATS subjects
  internal/manager/        workflow; HTTP and NATS handlers
  internal/engine/         pure rules; no I/O
  internal/access/         Postgres via sqlc
internal/platform/         shared utilities: telemetry, natsx, authn, spiffe
web/                       React app, embedded in the gateway binary
```

## Where code goes

| You are adding | Put it in |
|---|---|
| A business rule or calculation | `engine/` |
| A sequence of steps, a saga, a handler | `manager/` |
| A SQL query | `access/` |
| An event another subsystem consumes | `events/` |
| Something two subsystems need, with no business meaning | `internal/platform/` |

## Architecture rules

- A subsystem never imports another subsystem's `internal/`. The compiler enforces this.
- Subsystems talk to each other only through events on NATS JetStream.
- `engine/` does no I/O: no database, network, clock, or filesystem. Pass values in.
- A manager calls engines and access. Engines and access never call each other.
- Interfaces live with the consumer. Use hand-written fakes, not a mocking framework.
- Standard library first. A new dependency needs an ADR.
- No package named `util`, `common`, `helpers`, or `models`.

## Naming

Engine and access names follow `docs/adr/0008-name-engines-and-access-for-the-work-they-do.md`. In short: an engine function is named for the rule it performs, and an access method for the business action, never for storage. A sqlc query follows the same rule, as `docs/adr/0009-reach-postgres-with-pgx-and-sqlc.md` says.

## Definition of done

1. A failing test existed before the code.
2. Every new or changed wide event has a test asserting its fields.
3. `make check` passes.
4. The PR description has What, Why, Verify, and Rollback filled in.
5. The issue names the journey and the SLI it touches.

## Tests

- Table-driven, standard `testing` package, `t.Parallel()` where safe.
- Unit tests pass under `-short` with no network and no containers.
- Integration tests use the `integration` build tag and real Postgres and NATS.
- Never weaken a test to make it pass. `t.Skip` and `//nolint` need a reason and an issue number.

## Telemetry

- One wide event per unit of work per service, carried on the service's entry span. See `docs/adr/0002-wide-event-conventions.md`.
- Add a field for anything you would group or filter by. Name it domain first, such as `box.release.latency_ms`, with `snake_case` within each level. A field the OpenTelemetry semantic conventions define, such as `http.route`, keeps its own name.
- Log with `slog` and pass the context.

## Pull requests

- Use stacked PRs (`gh stack`), in order: contract, migration, engine, access, manager, UI. One reason to change per PR.
- Aim for under 400 changed lines and about ten files, not counting tests and generated code. Group changes that share one reason to change, instead of one PR per item.
- Refactors and renames get their own PR. Generated code ships with the source it is generated from, and tests with the code they cover.
- Every PR leaves `main` green and deployable.
- The reviewer runs once, when a PR opens or leaves draft. Add the `re-review` label only when a change adds a decision that no review, test, or probe has seen. In that pass, fix the important findings, file nits as `debt` issues or drop them, then merge. A PR that touches a gate file waits for the owner instead.
- After a workflow change merges, rebase open stacks onto `main` (`gh stack rebase`), then add the `re-review` label to each PR whose review was skipped. The reviewer skips a PR whose workflow file differs from `main`, and still reports success.

## Writing

- Commit subject: `<area>: <lowercase imperative summary>`. 72 characters at most, no trailing period. Example: `loot: award box on floor clear`. Add a body only when the why is not obvious.
- PR description: 200 words at most, outside the Evidence section.
- Docs: one job per file. Say it once. No em dashes.

## Debt and priorities

Do not fix debt inside a feature PR. File an issue labeled `debt`, or put the refactor in its own PR at the bottom of the stack. Mark the spot with `TODO(#123)`.

Report these when you see them:

- I/O or `time.Now` inside an engine
- A business rule inside a manager or handler
- A hand-written access method named for storage, such as `UpdateBoxStatus`
- A third copy of the same logic
- An event with no telemetry test

When an SLO's error budget is spent, take `reliability` issues before features.

## Gates

These files judge the work, so a PR that changes them gets flagged for the owner: `.github/`, `.claude/`, `.vale/`, `scripts/`, `AGENTS.md`, `DESIGN.md`, `.golangci.yml`, `lefthook.yml`, `Makefile`, `.coverage-floor`. Do not add a `CLAUDE.md`: Claude Code would read it in place of this file.
