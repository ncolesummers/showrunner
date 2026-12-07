# Journey: watch the feed

## Actor and trigger

A viewer opens the show page. Viewers need no account.

## Steps

1. Other subsystems publish facts as the show runs, such as `crawlers.floor_cleared`, `achievements.achievement_awarded`, `sponsors.auction_closed`, and `floors.floor_collapsed`. `feed` consumes the ones viewers see and appends an entry to its own projection.
2. The viewer's browser asks `feed` for the entries after the last one it has, every few seconds. `feed` reads a page from its projection, and the viewer sees the new entries.

The browser polls, and each poll is one short request. A stream that stays open would make the request's duration meaningless as a measure of the viewer's wait.

## Wide events

Fields in bold feed the feed availability SLI.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1, per fact | `feed.append_entry` | `feed` | `feed.entry.kind`, `feed.entry.id`, `feed.entry.lag_ms`, `crawler.id`, `floor.number`, `showrunner.outcome` |
| 2 | `feed.read_feed` | `feed` | `feed.entry.count`, `feed.newest_entry.age_ms`, **`showrunner.outcome`** |

- `feed.entry.kind` is the `ce-type` of the fact.
- `feed.entry.lag_ms` runs from the fact's `ce-time` until the entry is appended.
- `feed.newest_entry.age_ms` is the age of the newest entry on the page, so a stale page is visible.
- The cursor travels in the query string, which the process removes before export, so no field holds it.

## SLI and target

- **Valid event:** every `feed.read_feed`.
- **Good event:** `showrunner.outcome` of `ok` and a span duration of 300 ms or less. The duration is the span's own, as ADR 2 says, not a field.
- **Target:** 99.9% over a rolling 28 days. Placeholder until there is data.

The span covers `feed` only. Time in the gateway, the network, and the browser is not in it, and a request that never reaches `feed` emits nothing.

A fast 4xx, such as a bad cursor, counts as good, because the client caused it.

A fast page can still be stale, when `feed` falls behind the facts it consumes. That is freshness, not availability, and this SLI does not measure it. `feed.entry.lag_ms` and `feed.newest_entry.age_ms` show it, and a freshness SLI can be built on them later.

## Scenario

`watch-feed`: a viewer opens the show page while a seeded crawler clears a floor, and the clear appears in the feed.
