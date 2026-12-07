# 9. Reach Postgres with pgx and sqlc

Date: 2026-12-06. Status: accepted.

## Context

ADR 1 gives each subsystem an `access/` package that owns its Postgres schema. Nothing says which driver it uses, how its queries become Go, or how its tables are created and changed. Two earlier ADRs leave questions here:

- ADR 7 runs one Postgres server and leaves how subsystems divide it to the first migration.
- ADR 8 leaves the names of sqlc queries to this ADR.

The project plan, a working note that is not in the repo, names `pgx` and `sqlc`, and says "Postgres per subsystem". AGENTS.md wants an ADR for each new dependency, and ADR 1 wants a tool to enforce structure, not a document.

A probe on 2026-12-06 ran against the Postgres 18.7 of the local stack, with pgx v5.13.0, goose v3.30.2, and sqlc v1.31.1 on arm64. Results marked as tested come from it.

## Decision

### Driver

Use `github.com/jackc/pgx/v5` through its own interface and `pgxpool`, not through `database/sql`. Tested: it adds six modules to the build, which are pgx, three more from the same author, and `golang.org/x/sync` and `golang.org/x/text`, which `go.mod` already has. `go mod tidy` also lists `kr/text` and `rogpeppe/go-internal` as indirect. Only the tests of modules already required use them, and neither is in the build.

### One schema per subsystem

The server has one database, `showrunner`. Each subsystem gets one Postgres schema, named for the subsystem, such as `loot`.

- Migrations and queries name tables with no schema. The subsystem's pool sets `search_path` to its schema. Tested: a pool with that runtime parameter resolves `boxes` to the schema's table.
- sqlc reads only the subsystem's own migrations. Tested: a `loot` query that names a `crawlers` table fails `sqlc generate`, with or without the schema in the name. That is the tool that enforces the boundary today.
- One role per subsystem waits for #129, which gives each service an identity. Tested: a role granted one schema reads it, and gets `permission denied` for another schema and for `public`.

### Queries

sqlc v1.31.1 generates the query code. `make tools` installs it at that version.

- One `sqlc.yaml` at the root has an entry per subsystem. Queries live in `access/queries/`, and the generated code goes into the `access` package itself.
- Every generated file ends in `.sql.go`, the name `.gitattributes` and the PR size check already treat as generated. Tested: five `output_*_file_name` settings rename the files that would otherwise be `db.go`, `models.go`, `querier.go`, `copyfrom.go`, and `batch.go`. The drift check compares `.sql.go` files only, so each entry sets all five.
- `timestamptz` maps to `time.Time`, and to `*time.Time` when nullable. A `uuid` stays `pgtype.UUID`, because a UUID type of our own choosing would be another dependency.
- Generated types stay inside `access/`. A hand-written type there satisfies the manager's interface and converts to the subsystem's own types.
- A sqlc query that is the whole of an access method takes that method's name, as ADR 8 writes it: `ReleaseBox`, `QueuedBoxes`. A query that is one step of a method is named the same way, for what the step does. The storage verbs ADR 8 rules out are ruled out here too.

### Migrations

Use `github.com/pressly/goose/v3`, as a library. Tested: it adds three modules beyond pgx, which are goose, `mfridman/interpolate`, and `go.uber.org/multierr`.

A migration is a goose SQL file, `NNNN_snake_case.sql`, in `access/migrations/`. It opens with `-- +goose Up`. Migrations only go forward: a mistake is fixed by the next file, and no file has a `-- +goose Down` section.

`Migrate` in `internal/platform/postgres` wraps goose's provider. The subsystem's `New()` calls it before it serves, with the files embedded in the binary. Tested, against v3.30.2:

- goose names no schema. With `search_path` set to the subsystem's schema, its history table, `goose_db_version`, lands there and not in `public`. So two subsystems in one binary, as in #108, each have their own history.
- sqlc reads a goose file as it is.
- Each file runs in one transaction. A file whose second statement failed left no table behind, and the file before it stayed applied.
- A file marked `-- +goose NO TRANSACTION` runs outside one, which `CREATE INDEX CONCURRENTLY` needs.
- A file numbered below the applied version is an error. That is the file of a branch that merged second.
- A schema ahead of the files is not an error, so an older binary starts during a rollout or a rollback.
- With goose's session lock, eight runners started at once on one schema: one applied both files, seven applied none, and none failed.

`Migrate` adds four things goose leaves out. Each is tested:

- It creates the schema, under an advisory lock of its own. Without one, five of eight runners failed on the catalog's unique index, because the schema has to exist before goose takes its lock.
- It gives goose's lock an ID made from the schema name. The default ID is one for the whole database and is retried every 5 seconds, so the tests of unrelated schemas waited on each other: 50 seconds for the package, against 4.
- It rejects a file whose name does not fit, and a file with no `-- +goose Up` line. goose skips the first and runs nothing from the second, both without an error.
- It returns when there are no files. goose treats that as an error.

### Transactions

A transaction never crosses the access boundary. An action that has to be atomic is one access method, and that method opens and commits the transaction. A manager never holds one. The outbox ADR, #94, builds on this: a fact is appended inside the access method that makes the change.

### Tests

An access test has the `integration` build tag and runs against the local stack. Each test migrates a schema of its own with a random name and drops it when it ends, so tests run in parallel and leave nothing in the kept volume. Tested: creating, migrating, and dropping such a schema took 38 ms.

## Rejected

- A database per subsystem, as the plan has it: a schema gives the same boundary with one pool target and one set of credentials until #129. A test would need `CREATE DATABASE`, which cannot run in a transaction.
- A runner of our own: tested, about 200 lines on pgx with no new module. It had no way to run a statement outside a transaction, no status command, and no way to migrate as a separate step of a deploy, which #116 is likely to want. Each of those would be ours to build.
- `golang-migrate`: tested, it adds two modules. Its files come in up and down pairs, and the down half would go unused.
- `tern`: tested, it adds twelve modules, most of them for templates in SQL files.
- `database/sql` with pgx as its driver, for queries: it hides `pgxpool` and the pgx types sqlc generates for. goose takes a `database/sql` handle, so `Migrate` opens one through pgx's `stdlib` package and closes it when it returns.
- An ORM: the plan rules it out, and a query would stop being a reviewed line of SQL.

## Consequences

- Tested: `sqlc generate` and `sqlc diff` ran with the network denied, so the drift check needs no database.
- Tested: `sqlc diff` exits 1 when a query or a migration changes without a regenerate. It exits 0 when a query file is deleted and its `.sql.go` file stays. So the drift check regenerates into an empty directory and compares the two directories, as `registry-drift` does.
- No subsystem exists yet, and sqlc rejects a configuration with no entry. Tested. So the root `sqlc.yaml` arrives with the first subsystem, and until then #98 runs the drift check on two fixtures: one in step with its SQL, and one that has to fail.
- Tested: sqlc installs with `go install` and cgo off, in 45 seconds with a cold cache.
- sqlc parses SQL itself, and lags Postgres. Tested: it accepts `uuidv7()` as a default and rejects a `VIRTUAL` generated column, both new in Postgres 18. A migration can use only what the pinned sqlc parses. A sqlc upgrade is its own PR.
- Tested: goose keeps no checksum, so a file edited after it was applied changes nothing and raises no error. Review has to catch that.
- goose's command-line tool reads the same files and the same history table. Nothing installs it yet.
- Running migrations at startup means a migration has to work with the previous version of the code, which is still serving during a rollout. It also means the service's role can change its own schema. #116 and #129 can move that to a separate step.
- Until #129, every subsystem connects as the one development user. Only sqlc stops a query from crossing schemas, and a query written by hand against pgx is not checked.
- Only integration tests reach access code and `Migrate`, so the coverage floor is computed from a run that includes them. Tested: without them `Migrate` took the total from 92.7% to 58.7%, under the floor of 83%. With them it stayed above the floor. So `make check` needs the local stack, and CI starts it first. #84 makes that change.
- The plan also names `testcontainers-go`. ADR 7 already rejected it.
- `.golangci.yml` already keeps pgx out of `engine/`.
