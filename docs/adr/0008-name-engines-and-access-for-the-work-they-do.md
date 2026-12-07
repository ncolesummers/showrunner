# 8. Name engines and access for the work they do

Date: 2026-12-06. Status: accepted.

## Context

ADR 1 layers each subsystem the Method's way, and the layer is the package name. ADR 2 names wide events, and ADR 4 names domain events. Nothing says how the code inside `engine/` and `access/` is named. No such package exists yet, so the first ones, in #101, #104, and #105, will set the pattern.

Left alone, each layer drifts toward a name that hides its job:

- Access drifts toward storage: `UpdateBoxStatus`, `GetBoxesByStatus`. Then the manager decides which status follows which, and that is a business rule inside a manager, a smell AGENTS.md lists.
- An engine drifts toward the thing it works on: `Box`. That says nothing about what it decides, and every rule about boxes ends up in it.

The Method has a naming convention for both layers. This ADR adapts it to Go. It follows summaries of *Righting Software*, and the book's own wording was not checked.

## Decision

The rules cover Go identifiers. An issue or a sentence can still say "the box engine".

### Engines

These rules cover the exported functions and types of an `engine/` package.

- A function, or a method on an engine type, is a verb phrase for the rule or calculation it performs, such as `RollBox` or `JudgeBid`.
- A type that carries values in or out is a noun from the journey, such as `Tier`.
- No name repeats the layer. `engine.BoxEngine` says engine twice and nothing about the work.

### Access

These rules cover the methods of the interface a manager declares for its storage, and the methods of `access/` that satisfy it. The interface lives in `manager/`, because interfaces live with the consumer.

- A write is the business action, verb then object, in the journey's words: `QueueBox`, `ReleaseBox`, `OpenBox`, `EnterSafeRoom`, `LeaveSafeRoom`.
- No write is named for storage. That rules out the verbs `Insert`, `Update`, `Upsert`, `Delete`, `Select`, `Save`, and `Set`, and a column in the name, such as `Status` in `UpdateBoxStatus`.
- A read is named for what it returns, as the manager would ask for it: `QueuedBoxes`, `CurrentVisit`. It does not start with `Get`, and it does not end with a column, as `BoxesByStatus` does.
- sqlc query names are generated code inside `access/`. The Postgres access ADR, #97, decides those.

### Not covered

Managers, subsystem names, and the words a journey uses. Event names stay with ADR 2 and ADR 4.

## Consequences

- One action reads the same at every layer: the wide event `loot.release_box`, the access method `ReleaseBox`, and the domain event `loot.box_released`.
- An access method can make only the change its name says. A caller of `ReleaseBox` cannot pass an arbitrary status.
- An access interface has one method per action, not a few general ones. It is longer, and so is its hand-written fake.
- Review enforces this, not a tool. ADR 1 prefers tools, but there is no engine or access code yet to try a lint rule against. AGENTS.md gains a line in its report list. A lint rule can follow in its own PR.
- Issues #105, #139, and #143 name their engines by a noun: box, rule, and bid. Their titles stay, and their Go identifiers follow this ADR.
