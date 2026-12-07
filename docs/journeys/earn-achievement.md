# Journey: earn an achievement

## Actor and trigger

A crawler does something an achievement rewards, such as clearing a floor. The fact that records it, such as `crawlers.floor_cleared`, is the trigger.

## Steps

1. `achievements` consumes the qualifying fact and evaluates its rules. The rules are compiled into its engine, so a rule match needs no I/O. It publishes one award message per matched achievement on its own JetStream subject. Each award message is a unit of work of its own, so a fact that matches two achievements emits two award events.
2. `achievements` records the award and publishes `achievements.achievement_awarded`. A crawler earns each achievement once, so a second match for the same crawler and achievement records nothing new.
3. `loot` consumes the award and queues a box with `box.source` of `achievement`. From here the journey continues as [open a loot box](open-loot-box.md).

## Wide events

Fields in bold feed the achievement latency SLI.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1, per fact | `achievements.evaluate_progress` | `achievements` | `crawler.id`, `achievement.trigger.type`, `achievement.match.count`, `floor.number`, `showrunner.outcome` |
| 2, per award | `achievements.award_achievement` | `achievements` | **`crawler.id`**, **`achievement.id`**, `achievement.qualified_at`, `achievement.award.attempt`, **`achievement.award.latency_ms`**, `floor.number`, **`showrunner.outcome`** |
| 3 | `loot.queue_box` | `loot` | `crawler.id`, `box.id`, `box.tier`, `box.source`, `floor.number`, `showrunner.outcome` |

- `achievement.trigger.type` is the `ce-type` of the qualifying fact.
- `achievement.qualified_at` is the `ce-time` of the qualifying fact, carried on the award message.
- `achievement.award.latency_ms` runs from `achievement.qualified_at` until the award is recorded.
- `achievements.award_achievement` fires once per attempt. A redelivered award fires again with a higher `achievement.award.attempt`.

## SLI and target

- **Valid event:** one per `crawler.id` and `achievement.id`, across `achievements.award_achievement` events. Attempts for the same pair count once.
- **Good event:** the pair has an attempt with `showrunner.outcome` of `ok` and `achievement.award.latency_ms` from 0 to 2000.
- **Target:** 99.5% over a rolling 28 days. Placeholder until there is data.

The latency starts at the qualifying fact, so a failed evaluation that JetStream redelivers shows up as a late, bad award. An evaluation that never succeeds publishes no award message, and a rule that should match but does not emits nothing either, so the SLI cannot see them. Errors on `achievements.evaluate_progress` need an alert of their own.

The latency subtracts a time stamped by another host, so clock skew lands in it, as in the loot journey. Both hosts sync with NTP. A negative latency counts as bad and means the skew needs investigating.

The SLI ends when the award is recorded. Delay after that, until the crawler can open the box, belongs to loot delivery.

## Scenario

`earn-achievement`: a seeded crawler clears a floor that an achievement rewards, earns the achievement, and has an achievement box queued.
