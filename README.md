# Showrunner

The backend for an intergalactic dungeon game show. A portfolio project about open source observability: Go services, NATS, Postgres, wide structured events, and SLOs, with testing held to the same standard.

Status: milestone 0, repo and gates. There is one service, `gateway`, with a health endpoint.

## Develop

Needs Go 1.27, Make, and curl.

```sh
make tools hooks   # install pinned linters and git hooks
make check         # everything CI runs
go run ./cmd/gateway
```

`make help` lists the other targets.

## How work lands

- Rules for contributors and agents: [AGENTS.md](AGENTS.md)
- What the automated reviewer checks: [REVIEW.md](REVIEW.md)
- Decisions: [docs/adr/](docs/adr/)

## One-time repo setup

1. Install the [Claude GitHub App](https://github.com/apps/claude) on this repo. Run `claude setup-token`, then `gh secret set CLAUDE_CODE_OAUTH_TOKEN` and paste the token. Do not use `/install-github-app`: it adds its own workflow files, and this repo has its own.
2. Run `gh extension install github/gh-stack` and `gh skill install github/gh-stack`.
3. In repository settings, turn on secret scanning with push protection.
4. Add a ruleset on `main`: require the `make check`, `govulncheck`, `actionlint`, and `PR hygiene` checks, require linear history, and allow squash merges only.
5. Create the labels `debt`, `reliability`, and `large-ok`.
