# Showrunner

The backend for an intergalactic dungeon game show. A portfolio project about open source observability: Go services, NATS, Postgres, wide structured events, and SLOs, with testing held to the same standard.

Status: milestones 0 and 1 are done. The repo has its gates, and the design is written down: six user journeys, the wide events they emit, and four SLOs. No game service exists yet. There is one binary, `gateway`, with a health endpoint. Milestone 2, the platform packages, is next. The [milestones](https://github.com/ncolesummers/showrunner/milestones) hold the backlog.

## Develop

Needs Go 1.27, Make, and curl.

```sh
make tools hooks   # install pinned linters and git hooks
make check         # everything CI runs
go run ./cmd/gateway
```

`make help` lists the other targets.

## How work lands

- Rules for contributors, agents, and the automated reviewer: [AGENTS.md](AGENTS.md)
- Decisions: [docs/adr/](docs/adr/)
- User journeys, each with its wide events and SLI: [docs/journeys/](docs/journeys/)
- Wide event registry, checked by Weaver: [telemetry/registry/](telemetry/registry/)
- SLOs, as OpenSLO files: [slo/](slo/)

## One-time repo setup

1. Install the [Claude GitHub App](https://github.com/apps/claude) on this repo. Run `claude setup-token`, then `gh secret set CLAUDE_CODE_OAUTH_TOKEN` and paste the token. Do not use `/install-github-app`: it adds its own workflow files, and this repo has its own.
2. Run `gh extension install github/gh-stack` and `gh skill install github/gh-stack`.
3. In repository settings, turn on secret scanning with push protection.
4. Add a ruleset on `main`: require the `make check`, `govulncheck`, `actionlint`, and `PR hygiene` checks, require linear history, and allow squash merges only.
5. Create the labels `debt`, `reliability`, `large-ok`, and `re-review`.
