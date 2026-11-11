# Changelog

## 0.1.0 (2026-11-11)

First release. It follows the TypeScript SDK (`@pingroom/sdk`, 0.9.0 plus its unreleased changes of 2026-11-11) call for call, and sends the same requests.

### Added

- `Client` (`NewClient`): agent token, base URL (`WithBaseURL`, else `PINGROOM_API_URL`, else `PINGROOM_BASE_URL`, else `https://api.pingroom.io`), per-request timeout (`WithTimeout`, default 30 s; long polls use their hold time plus 10 s), injectable HTTP client (`WithHTTPClient`, never modified: the SDK uses a copy), user agent `pingroom-go/0.1.0`. HTTPS is required unless the host is loopback or `WithAllowInsecure` is set. A redirect is never followed, so a token, an upload or a webhook body cannot reach another origin. The token never appears in `String()`, any `fmt` verb, JSON or `slog` output, or an error.
- `Error` with the HTTP status, the API's `Code`, `Message`, `RetryAfter` and raw `Body`; `errors.As` and `errors.Is` (sentinels `ErrTimeout`, `ErrNetwork`, `ErrRedirectRefused`, `ErrInvalidResponse`, `ErrUnavailable`, and matching on a target's `Status` and `Code`). Every error-code constant and list the TypeScript SDK exports.
- `Client.Broadcast` with message, title, data, tags, correlation id, reply to, urgent, acknowledgement options, attachment ids, replace key, buttons in `data.actions` (`OpenURLAction`, `WebhookAction`) and an idempotency key. `LinkPing`, `LocationPing`, `MergeData`.
- Notifications: `List`, `Get`, `Wait`, `Listen`, `WaitForAcknowledgement`, `Replace` (with `Nullable` to clear `title` or `data`), `Withdraw`.
- Questions and polls (`Ask`, `Get`, `Wait`, `WaitForAnswer`, `List`, `Cancel`), approvals (`Request`, `Get`, `Wait`, `WaitForDecision`), handoffs (`RequestAck`, `Ask`, `Get`, `WaitForResult`, `List`), room metrics (`List`, `Set`, `Delete`), attachments (`Upload`, `Content`, `Manifest`, `Delete`).
- Live status: `Push`, `Get`, `Claim` and a constructor for every template (status, steps, progress with segments, metrics, countdown, question, matchup, claim, timer, value, stats) plus `AlertPing`, `DonePing`, `FailedPing`.
- `SendIncomingWebhook` (also `Client.SendIncomingWebhook`) with every field of the incoming-webhook body, including `tags`, `replace_key`, `metric`, `live_status` and `data.actions`.
- `VerifyWebhookSignature` for the v1 and v2 schemes, with `hmac.Equal`, a replay window, `RequireV2`, and a raw `[]byte` body only. It verifies Ping button deliveries.
- Wait loops with the TypeScript SDK's timing: polls at least 2.1 s apart, exponential backoff from 1 s (floor 250 ms) to 30 s, `Retry-After` honoured, an outage bound of 5 minutes past the last seen `expires_at` (15 minutes before one was seen), and cancellation through the context.
- Client-side validation that mirrors the server and is never stricter: the 8 KB `data` cap measured as PHP's escaped `json_encode`, 25 keys, text limits counted in code points, tags, replace keys, idempotency keys, buttons, metrics. The four contract fixtures are replayed by the tests (`testdata/contracts`).

### Not yet

Agent registration, pairing and OAuth helpers; rooms, webhooks and quick-action management; the agent directory; profile; the inbox; the MCP JSON-RPC client; redeeming gift codes.
