# Journey: name

<!--
Copy this file to docs/journeys/<scenario-name>.md and fill in every section.
One journey drives one SLO, one scenario, one end-to-end test, and one evidence check.
-->

## Actor and trigger

Who starts this journey, and what they do to start it. One or two sentences.

## Steps

What happens, in order, as the actor sees it. Name the subsystem that handles each step.

1. First step, and the subsystem that handles it.
2. Second step.

## Wide events

One row per event. Every step emits at least one. Name each event and its fields as ADR 2 says, and list the fields you would group or filter by.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1 | `subsystem.verb_object` | `subsystem` | `crawler.id`, `floor.number` |

## SLI and target

- **Valid event:** which attempts count at all.
- **Good event:** the condition that makes one attempt count as good.
- **Target:** the percentage and the window. Mark it as a placeholder until there is data.

## Scenario

`scenario-name`: the name that `make scenario`, the end-to-end test, and `/verify` all use. Lowercase, hyphenated, and the same as this file's name.
