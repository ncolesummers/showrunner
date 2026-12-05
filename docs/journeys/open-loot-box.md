# Journey: open a loot box

## Actor and trigger

A crawler with at least one earned loot box walks into a safe room.

## Steps

1. The crawler earns a box from an achievement or a floor clear. `loot` records the box as queued.
2. The crawler enters a safe room. `crawlers` records the entry and publishes it with its timestamp.
3. `loot` releases each queued box, one unit of work per box. The crawler sees the box as openable.
4. The crawler opens the box. `loot` rolls the contents and marks the box opened. The crawler sees the items.

A box earned while the crawler is already in a safe room skips step 2. `loot` releases it at once.

## Wide events

Event names are `subsystem.verb_object`. Fields in bold feed the loot delivery SLI.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1 | `loot.queue_box` | `loot` | `crawler_id`, `box_id`, `box_tier`, `box_source`, `floor`, `outcome` |
| 2 | `crawlers.enter_safe_room` | `crawlers` | `crawler_id`, `safe_room_id`, `floor`, `entered_at`, `outcome` |
| 3 | `loot.release_box` | `loot` | `crawler_id`, **`box_id`**, `box_tier`, `floor`, `safe_room_id`, **`entered_at`**, `attempt`, **`release_trigger`**, **`release_latency_ms`**, **`outcome`** |
| 4 | `loot.open_box` | `loot` | `crawler_id`, `box_id`, `box_tier`, `floor`, `safe_room_id`, `item_count`, `outcome` |

- `box_source` is `achievement` or `floor_clear`.
- `release_trigger` is `safe_room_entry`, or `earned_in_safe_room` for a box that skipped step 2.
- `release_latency_ms` runs from `entered_at`, as stamped by `crawlers`, to the moment the box is openable. Time spent in NATS counts. It is unset when `release_trigger` is `earned_in_safe_room`.
- `outcome` is `ok` or `error`.
- `loot.release_box` fires once per attempt. A failed or redelivered release fires again with a higher `attempt`.

## SLI and target

- **Valid event:** one per `box_id` per `entered_at`, across `loot.release_box` events with `release_trigger` of `safe_room_entry`. Attempts for the same box and entry count once.
- **Good event:** the box has an attempt with `outcome` of `ok` and `release_latency_ms` of 5000 or less.
- **Target:** 99% over a rolling 28 days. Placeholder until there is data.

A release that `loot` never attempts emits no event, so the SLI cannot see it. JetStream redelivery turns a delayed entry into a late, bad event when `loot` recovers.

## Scenario

`open-loot-box`: a seeded crawler earns one box, enters a safe room, and opens the box.
