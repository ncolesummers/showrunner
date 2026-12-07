# Journey: place a sponsor bid

## Actor and trigger

A signed-in sponsor bids on an open auction to back a crawler. Each auction backs one crawler and closes at a set time.

## Steps

1. The sponsor posts a bid with an idempotency key. `sponsors` checks that the auction is open and that the amount beats the current high bid by the minimum increment. It commits the bid, publishes `sponsors.bid_accepted`, waits for JetStream to acknowledge it, and only then tells the sponsor the bid is accepted. A low bid or a closed auction gets a rejection the sponsor can read.
2. At the auction's closing time, `sponsors` closes it, picks the winner from its bids table, and publishes `sponsors.auction_closed`. It then replays the auction's `sponsors.bid_accepted` facts from JetStream and publishes one audit message per accepted bid on its own subject.
3. `sponsors` checks each audited bid: the row is in the bids table with the accepted amount.

A sponsor whose bid fails with a server error retries with the same idempotency key and gets the same bid back, not a second one.

## Wide events

Fields in bold feed the bid durability SLI.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1 | `sponsors.place_bid` | `sponsors` | `auction.id`, `sponsor.id`, `crawler.id`, `bid.amount`, `bid.result`, `bid.id`, `showrunner.outcome` |
| 2 | `sponsors.close_auction` | `sponsors` | `auction.id`, `crawler.id`, `auction.bid.count`, `auction.close.lag_ms`, `showrunner.outcome` |
| 3, per bid | `sponsors.audit_bid` | `sponsors` | **`bid.id`**, `auction.id`, `bid.audit.attempt`, **`bid.present`**, **`showrunner.outcome`** |

- `bid.result` is `accepted`, `too_low`, or `auction_closed`. A rejection is a 4xx, so its outcome is `ok`.
- `sponsors.close_auction` is a scheduled job, one run per auction. `auction.bid.count` is the number of accepted bids it replayed, and `auction.close.lag_ms` is how late the run started after the closing time.
- `bid.present` is `true` when the row is in the table with the accepted amount. A missing bid is a finding, not a failure, so its outcome is `ok`.

## SLI and target

- **Valid event:** one per `bid.id`, across `sponsors.audit_bid` events. Attempts for the same bid count once.
- **Good event:** the bid has an attempt with `showrunner.outcome` of `ok` and `bid.present` of `true`.
- **Target:** 99.99% over a rolling 28 days. Placeholder until there is data.

`sponsors.place_bid` cannot measure durability, because it ends before anything is lost. The audit at close can, but only against a record that is independent of the table it checks. Re-reading the table would find a lost bid missing from both sides. The JetStream stream is that record, so it must be replicated and must keep each fact until its auction's audit finishes. Both are requirements for the ADR that configures the stream.

An auction whose close never runs publishes no audit messages, so the SLI cannot see its bids. Overdue auctions need an alert of their own, from `auction.close.lag_ms`.

`sponsors` commits a bid before it publishes the fact, and ADR 4 does not yet tie the two together. A crash between them leaves a committed bid that the sponsor was told failed, which can still win. The transactional outbox ADR closes this gap.

99.99% allows one lost bid in 10,000. With fewer bids in the window, one loss spends the whole budget, which is the intent for money.

## Scenario

`place-sponsor-bid`: a seeded sponsor bids on a seeded auction, is outbid once, bids again, and the auction closes with every accepted bid audited present.
