# Journey: earn an achievement

## Actor and trigger

A crawler does something an achievement rewards, such as clearing a floor. The fact that records it, such as `crawlers.floor_cleared`, is the trigger.

## Steps

1. `achievements` consumes the qualifying fact and loads the achievements the crawler already has. Its engine, with the rules compiled in, takes the fact and that list and returns the achievements newly earned. `achievements` publishes one award message per new achievement on its own JetStream subject. Each award message is a unit of work of its own, so a fact that earns two achievements emits two award events.
2. `achievements` records the award and publishes `achievements.achievement_awarded`. A crawler earns each achievement once. Two facts handled at the same moment can both earn the same achievement, so the second award finds the pair already recorded. It records nothing, and its event says it was a duplicate. A duplicate still publishes the recorded fact again, so a publish that failed after the record is retried. It uses the `ce-id` the recording attempt worked out and stored with the award, not one from its own message, because it is the same fact. `loot` is idempotent on `ce-id`, as ADR 4 requires of every consumer, so a copy queues no second box.
3. `loot` consumes the award and queues a box with `box.source` of `achievement`. From here the journey continues as [open a loot box](open-loot-box.md).

## Wide events

Fields in bold feed the achievement latency SLI.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1, per fact | `achievements.evaluate_progress` | `achievements` | `crawler.id`, `achievement.trigger.type`, `achievement.match.count`, `floor.number`, `showrunner.outcome` |
| 2, per award | `achievements.award_achievement` | `achievements` | **`crawler.id`**, **`achievement.id`**, `achievement.qualified_at`, `achievement.award.attempt`, **`achievement.award.duplicate`**, **`achievement.award.latency_ms`**, `floor.number`, **`showrunner.outcome`** |
| 3 | `loot.queue_box` | `loot` | `crawler.id`, `box.id`, `box.tier`, `box.source`, `floor.number`, `showrunner.outcome` |

- `achievement.trigger.type` is the `ce-type` of the qualifying fact.
- `achievement.qualified_at` is the `ce-time` of the qualifying fact, carried on the award message.
- `achievement.award.duplicate` is `true` when the pair was already recorded. A duplicate has no `achievement.award.latency_ms`.
- `achievement.award.latency_ms` runs from `achievement.qualified_at` until this attempt records the award.
- `achievements.award_achievement` fires once per attempt. A redelivered award fires again with a higher `achievement.award.attempt`. A redelivered evaluation publishes its award messages again, which start over at attempt 1, until #73 gives them stable IDs that JetStream can drop as copies.

## SLI and target

- **Valid event:** one per `crawler.id` and `achievement.id`, across `achievements.award_achievement` events with `achievement.award.duplicate` of `false`: the attempt looked the pair up and found it not yet recorded. Attempts for the same pair count once. An attempt that failed before the lookup has no `achievement.award.duplicate` and is left out, like a duplicate, so a pair earned long ago cannot come back into the window.
- **Good event:** the pair has such an attempt with `achievement.award.latency_ms` from 0 to 2000. The field is set only when the attempt recorded the award, so the outcome is not part of the test: an attempt that records in time and then fails to publish is still good.
- **Target:** 99.5% over a rolling 28 days. Placeholder until there is data.

The latency starts at the qualifying fact, so a failed evaluation that JetStream redelivers shows up as a late, bad award. An evaluation that never succeeds publishes no award message, and a rule that should match but does not emits nothing either, so the SLI cannot see them. Nor can it count an award message that does not decode: that event has no `crawler.id` or `achievement.id`, however often JetStream redelivers it. Errors on `achievements.evaluate_progress` and undecodable awards need an alert of their own (#76).

The latency subtracts a time stamped by another host, so clock skew lands in it, as in the loot journey. Both hosts sync with NTP. A negative latency counts as bad and means the skew needs investigating.

The SLI ends when the award is recorded. Delay after that, until the crawler can open the box, belongs to loot delivery, which starts when `loot` queues the box. A publish that fails after the record delays the box in between, where neither SLI sees it. The errors alert covers it (#76).

A new pair whose attempts all fail before the lookup is not counted until one gets through, and then it counts as late.

One case reads as bad when the award was on time: the record commits, but `achievements` sees an error. That attempt has no latency, and the retry is a duplicate, so the pair stays bad.

## Scenario

`earn-achievement`: a seeded crawler clears a floor that an achievement rewards, earns the achievement, and has an achievement box queued.
