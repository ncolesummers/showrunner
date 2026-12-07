# Journey: open a loot box

## Actor and trigger

A crawler with at least one earned loot box walks into a safe room.

## Steps

1. The crawler earns a box from an achievement or a floor clear. `loot` records the box as queued.
2. The crawler enters a safe room. `crawlers` starts a visit with a new `safe_room.visit.id` and publishes the entry with its timestamp.
3. `loot` consumes the entry and publishes one release message per queued box on its own JetStream subject. Each release message is a unit of work of its own, so a visit with three boxes emits three release events. The crawler sees each box as openable.
4. The crawler opens the box. `loot` rolls the contents and marks the box opened. The crawler sees the items.
5. The crawler leaves the safe room. `crawlers` ends the visit and publishes the exit.

`loot` tracks whether a crawler is in a safe room from the entry and exit in steps 2 and 5. A box earned during a visit skips step 2: `loot` publishes its release message as soon as it queues the box.

## Wide events

Fields in bold feed the loot delivery SLI.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1 | `loot.queue_box` | `loot` | `crawler.id`, `box.id`, `box.tier`, `box.source`, `floor.number`, `showrunner.outcome` |
| 2 | `crawlers.enter_safe_room` | `crawlers` | `crawler.id`, `safe_room.visit.id`, `safe_room.id`, `floor.number`, `safe_room.visit.entered_at`, `showrunner.outcome` |
| 3, per entry | `loot.queue_releases` | `loot` | `crawler.id`, `safe_room.visit.id`, `box.count`, `showrunner.outcome` |
| 3, per box | `loot.release_box` | `loot` | `crawler.id`, **`box.id`**, `box.tier`, `floor.number`, `safe_room.id`, **`safe_room.visit.id`**, `safe_room.visit.entered_at`, `box.release.attempt`, **`box.release.trigger`**, **`box.release.latency_ms`**, **`showrunner.outcome`** |
| 4 | `loot.open_box` | `loot` | `crawler.id`, `box.id`, `box.tier`, `floor.number`, `safe_room.id`, `box.item_count`, `showrunner.outcome` |
| 5 | `crawlers.leave_safe_room` | `crawlers` | `crawler.id`, `safe_room.visit.id`, `safe_room.id`, `floor.number`, `showrunner.outcome` |

- `box.source` is `achievement` or `floor_clear`.
- `box.release.trigger` is `safe_room_entry`, or `earned_in_safe_room` for a box earned during a visit.
- `box.release.latency_ms` ends when the box is openable. For `safe_room_entry` it starts at `safe_room.visit.entered_at`, as stamped by `crawlers`, so time spent in NATS counts. For `earned_in_safe_room` it starts when `loot` queued the box.
- `showrunner.outcome` is `ok` or `error`.
- `loot.release_box` fires once per attempt. A failed or redelivered release fires again with a higher `box.release.attempt`.

## SLI and target

- **Valid event:** one per `box.id` per `safe_room.visit.id`, across `loot.release_box` events with either `box.release.trigger`. Attempts for the same box and visit count once.
- **Good event:** the box has an attempt with `showrunner.outcome` of `ok` and `box.release.latency_ms` of 5000 or less.
- **Target:** 99% over a rolling 28 days. Placeholder until there is data.

A release that `loot` never attempts emits no event, so the SLI cannot see it. Nor can it count a release message that does not decode: that event has no `box.id`, however often JetStream redelivers it. Those events need an alert of their own, which does not exist yet (#66). JetStream redelivery turns a delayed entry into a late, bad event when `loot` recovers.

For `safe_room_entry`, the latency subtracts a `crawlers` timestamp from a `loot` time, so clock skew between the two hosts lands in it. This SLI requires both hosts to sync with NTP, which keeps skew to tens of milliseconds, small next to the 5000 ms threshold. A negative `box.release.latency_ms` means the skew is worse than that and should be investigated.

## Scenario

`open-loot-box`: a seeded crawler earns one box, enters a safe room, opens the box, and leaves.
