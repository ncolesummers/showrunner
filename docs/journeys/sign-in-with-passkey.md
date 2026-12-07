# Journey: sign in with a passkey

## Actor and trigger

A person with a registered passkey clicks "Sign in" in the web app.

## Steps

1. The browser asks for a challenge. `identity`, mounted in the gateway binary, stores a random challenge that expires after five minutes and can be used once, and returns it. The person does not type a username, because the passkey names its account.
2. The person unlocks their passkey, and the authenticator signs the challenge. No server is involved.
3. The browser posts the signed challenge. `identity` uses up the challenge, finds the passkey, checks the signature, and starts a session. The person sees the show, signed in.

Both requests are rate limited per client before `identity` decides anything. A scheduled job deletes expired challenges. Challenges and passkeys live in `identity`'s own Postgres schema. The WebAuthn library it uses is a new dependency, so it needs an ADR.

## Wide events

Fields in bold feed the sign-in success SLI.

| Step | Event | Emitted by | Fields |
|---|---|---|---|
| 1 | `identity.begin_sign_in` | `identity` | `passkey.challenge.id`, `showrunner.outcome` |
| 3 | `identity.finish_sign_in` | `identity` | `passkey.challenge.id`, **`passkey.sign_in.result`**, **`showrunner.outcome`** |

- `passkey.sign_in.result` is set on every response `identity`'s handler returns, and is one of:
  - `verified`
  - `unknown_credential`
  - `bad_signature`
  - `challenge_not_found`
  - `challenge_expired`
  - `malformed`, when the body does not decode or is too large
  - `rate_limited`
  - `server_error`, for any 5xx, even one after the signature checked out
- Every result but `verified` and `server_error` is a 4xx, so its outcome is `ok`. Only a panic leaves the result unset.
- No field holds the passkey's credential ID, the account, a username, or the challenge itself.

## SLI and target

- **Valid event:** every `identity.finish_sign_in` whose `passkey.sign_in.result` is not `malformed`, `challenge_expired`, or `rate_limited`. An event with no result, a panic, is valid.
- **Good event:** `showrunner.outcome` of `ok` and `passkey.sign_in.result` of `verified`.
- **Target:** 99% over a rolling 28 days. Placeholder until there is data.

This SLI departs from the rule that a 4xx is the client's fault. `identity`'s own bugs look exactly like rejections: a lost passkey row reads as `unknown_credential`, and a wrong relying party ID reads as `bad_signature` for every person. An SLI on the outcome alone would read 100% while nobody could sign in. So the outcome stays `ok`, as ADR 2 says, and the SLI reads the result instead.

The three results left out are usually caused by the client: a broken request, a person who waited too long, or too many requests. A server fault can cause them too, such as a challenge expiry set too short or a web app that sends the wrong body, and the SLI would not see it. Their rate needs an alert of its own (#76).

`challenge_not_found` stays valid, because a challenge the server lost is a server fault. A replayed or made-up challenge also lands there, and a made-up passkey lands in `unknown_credential`. `finish_sign_in` takes requests from anyone, so a bot can spend this budget until the rate limit stops it. A burn while the scenario keeps passing points to abuse, not a fault.

A person who gives up before step 3 emits no `identity.finish_sign_in`, so the SLI cannot see them. Counting distinct `passkey.challenge.id` on both events gives the drop-off as a funnel, outside the SLI.

Real people still pick a passkey they removed from their account, so the target sits below the others. The scenario, run on a schedule with a virtual authenticator, is the only signal with no human noise in it.

## Scenario

`sign-in-with-passkey`: a seeded account with a virtual authenticator signs in and reaches a signed-in page.
