# Showrunner

The backend for an intergalactic dungeon game show. A portfolio project about open source observability: Go services, NATS, Postgres, wide structured events, and SLOs, with testing held to the same standard.

Status: milestones 0 and 1 are done. The repo has its gates, and the design is written down: six user journeys, the wide events they emit, and four SLOs. No game service exists yet. There is one binary, `gateway`, with a health endpoint. Milestone 2, the platform packages, is next. The [milestones](https://github.com/ncolesummers/showrunner/milestones) hold the backlog.

## Develop

Needs Go 1.27.5 or later, Make, curl, and Docker with the Compose plugin.

```sh
make tools hooks   # install pinned linters and git hooks
make up            # start the local stack and wait until it is ready
make check         # everything CI runs
go run ./cmd/gateway
```

`make check` runs the integration tests, so it needs the local stack: Postgres, NATS, ClickHouse, and the OpenTelemetry Collector. `make test` runs the unit tests alone and needs no stack. The pre-push hook runs `make test-race` and `make vuln`, so `git push` needs no stack, and CI enforces the coverage floor.

```sh
make down          # stop the stack and keep its data; make wipe deletes the data
```

The host ports are in [deploy/local/ports.env](deploy/local/ports.env). A variable of the same name in the environment overrides one.

`make help` lists the other targets.

## How work lands

- Rules for contributors, agents, and the automated reviewer: [AGENTS.md](AGENTS.md)
- Decisions: [docs/adr/](docs/adr/)
- User journeys, with their wide events and SLIs: [docs/journeys/](docs/journeys/)
- Wide event registry, checked by Weaver: [telemetry/registry/](telemetry/registry/)
- SLOs, as OpenSLO files: [slo/](slo/)

## One-time repo setup

1. Install the [Claude GitHub App](https://github.com/apps/claude) on this repo. Run `claude setup-token`, then `gh secret set CLAUDE_CODE_OAUTH_TOKEN` and paste the token. Do not use `/install-github-app`: it adds its own workflow files, and this repo has its own.
2. Run `gh extension install github/gh-stack` and `gh skill install github/gh-stack`.
3. In repository settings, turn on secret scanning with push protection.
4. Add a ruleset on `main`: require the `make check`, `govulncheck`, `actionlint`, and `PR hygiene` checks, require linear history, and allow squash merges only.
5. Create the labels `debt`, `reliability`, `large-ok`, and `re-review`.
