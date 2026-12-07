# Journey: collapse a floor

## Actor and trigger

The clock. Every floor has a countdown, and when it reaches zero the floor collapses. This is the demo incident: it burns the loot delivery budget with no fault injected.

## Steps

1. `floors` runs the collapse for the floor, a scheduled job with one run per floor. It marks the floor collapsed and publishes `floors.floor_collapsed`.
2. `crawlers` consumes the collapse, lists every crawler still on the floor, and publishes one evacuation message per crawler on its own subject.
3. For each crawler, `crawlers` ends any open safe-room visit on the collapsed floor and drops the crawler into the landing safe room of the next floor down. That starts a visit, and `crawlers` publishes the same safe-room entry it publishes when a crawler walks in. Viewers see the whole floor fall at once.
4. `loot` handles each entry as in [open a loot box](open-loot-box.md): one release message per queued box.

No crawler is eliminated in this version. Elimination is a later game rule, and when it lands, an eliminated crawler's boxes leave the loot delivery SLI without a trace, which that change must say.

## Wide events

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1 | `floors.collapse_floor` | `floors` | `floor.number`, `floor.collapse.lag_ms`, `showrunner.outcome` |
| 2 | `crawlers.evacuate_floor` | `crawlers` | `floor.number`, `floor.evacuation.crawler_count`, `showrunner.outcome` |
| 3, per crawler | `crawlers.evacuate_crawler` | `crawlers` | `crawler.id`, `floor.number`, `safe_room.id`, `safe_room.visit.id`, `safe_room.visit.entered_at`, `showrunner.outcome` |
| 4, per entry | `loot.queue_releases` | `loot` | `crawler.id`, `safe_room.visit.id`, `box.count`, `showrunner.outcome` |
| 4, per box | `loot.release_box` | `loot` | `crawler.id`, `box.id`, `box.tier`, `floor.number`, `safe_room.id`, `safe_room.visit.id`, `safe_room.visit.entered_at`, `box.release.attempt`, `box.release.trigger`, `box.release.latency_ms`, `showrunner.outcome` |

- `floor.collapse.lag_ms` is how late the run started after the countdown reached zero.
- On `crawlers.evacuate_crawler`, `floor.number` is the collapsed floor. The landing safe room is on the floor below.

## SLI and target

This journey has no SLI of its own. It spends the loot delivery budget, and its evidence is a loot delivery query over the collapse window.

- **Valid event:** a loot delivery valid event, as that journey defines it.
- **Good event:** a loot delivery good event.
- **Target:** none. The scenario passes when loot delivery has bad events in the collapse window and recovers after it.

How the budget burns: every evacuated crawler enters a safe room in the same second, and each entry releases every box the crawler queued on the floor. `loot` drains release messages at a fixed rate, so the messages wait in JetStream. `box.release.latency_ms` starts at `safe_room.visit.entered_at`, so the wait counts, and the tail passes 5000 ms. `loot` handles the burst exactly as it handles one crawler, and nothing in it knows about collapses.

The burn has to come from lateness. Under the loot delivery SLI, a release that never happens emits nothing, and an error retried within 5 s still counts as good. Neither burns budget.

`box.release.latency_ms` is recorded when a release ends, so the burn shows up as `loot` drains the backlog, not while it builds. During the backlog the SLI looks healthy. Consumer lag needs a signal of its own.

## Scenario

`collapse-floor`: seed one floor with crawlers outside safe rooms, each holding queued boxes, and set its countdown to a few seconds. Size it so that the releases take longer than 5 s to drain at `loot`'s configured consumer concurrency. The concurrency is set in configuration, and no sleep is added to `loot`. `make collapse` runs this scenario.
