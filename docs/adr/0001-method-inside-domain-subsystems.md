# 1. The Method inside domain-shaped subsystems

Date: 2026-12-03. Status: accepted.

## Context

Two goals pull apart. Splitting services by domain keeps each one easy to explain. Juval Lowy's Method says to decompose by volatility instead, into Managers, Engines, and ResourceAccess, and warns that domain decomposition spreads each change across services.

Agents write most of the code here, so structure has to be enforced by tools, not by a document.

## Decision

Each domain is a subsystem under `internal/<subsystem>/`. Inside it, code is layered the Method's way:

- `manager/` owns workflow and is the only layer that handles HTTP or NATS.
- `engine/` holds business rules and does no I/O.
- `access/` owns the subsystem's Postgres schema.
- `events/` is the public contract.

Managers reach other subsystems only through events on NATS JetStream. Shared, business-free utilities live in `internal/platform/`.

Enforcement:

- A nested `internal/` makes the compiler reject imports across subsystems.
- `depguard` rejects I/O imports in `engine/`.

## Consequences

- A deployable is a Manager plus its Engines and ResourceAccess. Engines become separate services only when they need to scale alone.
- Cross-subsystem reads cost an event and a local projection, not a function call.
- Package names carry a layer name, which Go style usually avoids. The compiler-enforced boundary is worth that.
