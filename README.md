# pingroom-go

The official Go SDK for the [PingRoom](https://pingroom.io) agent API. An agent uses it to send Pings to the human it works for, ask questions and approvals, show live progress on a lock screen, and verify the webhooks PingRoom sends back.

- Standard library only. No dependencies, no telemetry. It never logs a body or a token.
- Go 1.22 or newer.
- Every network call takes a `context.Context` first and honours its cancellation and deadline, including inside the wait loops.
- It sends the same requests as the TypeScript SDK (`@pingroom/sdk`).

## Install

```sh
go get github.com/pingroom/pingroom-go
```

```go
import "github.com/pingroom/pingroom-go"
```

The package name is `pingroom`.

## Quick start

You need an agent token and the invite code of a room the agent may write to.

```go
client, err := pingroom.NewClient(os.Getenv("PINGROOM_TOKEN"))
if err != nil {
	log.Fatal(err)
}

ping, err := client.Broadcast(ctx, "AB12CD", pingroom.PingInput{
	Message:        "Deploy 1.4.0 is live",
	Tags:           []string{"deploy"},
	IdempotencyKey: "deploy-1.4.0",
})
if err != nil {
	log.Fatal(err)
}
fmt.Println(ping.ID)
```

A `Client` is safe for concurrent use. Services hang off it: `client.Notifications`, `client.Approvals`, `client.Questions`, `client.Handoffs`, `client.Metrics`, `client.Attachments`, `client.Live`.

## Idempotency: retrying is safe

Every send takes an `IdempotencyKey`, sent as the `Idempotency-Key` header. If a send times out or the network drops, send it again with the same key: the server replays the first result instead of delivering twice. A key is 1 to 255 printable ASCII characters (spaces allowed, trimmed at both ends). An empty key sends no header.

This holds for `Broadcast`, `Approvals.Request`, `Questions.Ask`, `Handoffs.RequestAck`, `Handoffs.Ask` and `SendIncomingWebhook`.

## Sending Pings

```go
ping, err := client.Broadcast(ctx, "AB12CD", pingroom.PingInput{
	Message:           "Disk 91% on db-2", // required; 160 characters at most here, the room's own limit on the server
	Title:             "db-2",             // 40 characters at most
	Data:              map[string]any{"host": "db-2"},
	CorrelationID:     "disk-alert-7",
	Tags:              []string{"ops", "disk"},
	IsUrgent:          pingroom.Bool(true),     // breaks through Focus
	RequiresAck:       pingroom.Bool(true),     // shows an Acknowledge button
	AckTimeoutSeconds: pingroom.Int(300),
	AttachmentIDs:     []string{attachment.ID}, // from Attachments.Upload
})
```

Fields where `false`, `0` or `null` differ from "not set" are pointers (`pingroom.Bool`, `pingroom.Int`) or `pingroom.Nullable`. A string, slice or map left empty is not sent.

`Data` takes anything that encodes to a JSON object: a `map[string]any`, a struct, a `json.RawMessage`. It holds at most 25 top-level keys and 8192 bytes. The server measures the bytes the way PHP's `json_encode` writes them (every non-ASCII UTF-16 unit is six bytes, every `/` is two), and so does the SDK, so a Persian note is about three times larger than its UTF-8 size. An oversized object fails with `CodeInvalidData` before any request.

### Link and location Pings

```go
link, _ := pingroom.LinkPing(pingroom.LinkPingInput{URL: "https://ci.example.com/b/512", ButtonLabel: "Open build"})
where, _ := pingroom.LocationPing(pingroom.LocationPingInput{Latitude: 25.2048, Longitude: 55.2708, Label: "Dubai Mall"})

client.Broadcast(ctx, "AB12CD", pingroom.PingInput{
	Message: "Build 512 ready",
	Data:    pingroom.MergeData(map[string]any{"commit": "abc123"}, link, where),
})
```

### Buttons

A Ping carries up to three buttons in the reserved `actions` key of `Data`. An `open_url` button opens an https page. A `webhook` button makes PingRoom POST a signed `notification.action` event to your https URL when someone taps it (the room owner must be on Pro).

```go
open, _ := pingroom.OpenURLAction("Open dashboard", "https://grafana.example.com/d/disk")
clean, _ := pingroom.WebhookAction("Clean up now", "https://ops.example.com/cleanup",
	pingroom.WithActionID("clean"),
	pingroom.WithActionStyle(pingroom.StyleDanger),
	pingroom.WithActionBody(map[string]any{"host": "db-2"}))

ping, _ := client.Broadcast(ctx, "AB12CD", pingroom.PingInput{
	Message: "Disk 91% on db-2",
	Data:    map[string]any{"actions": []pingroom.PingActionInput{open, clean}},
})
// Keep ping.ActionSigningSecret: every tap on "Clean up now" is signed with it.
```

The builders check each button the way the server does (label, URL, body) and return an `*Error` with `CodeInvalidData` for one the server would refuse. Buttons are not allowed in public or personal rooms, with `RequiresAck`, or on a Question, approval, handoff, live stream or replacement.

### Replace and withdraw

Keep updating one Ping instead of sending a new one each time:

```go
client.Broadcast(ctx, "AB12CD", pingroom.PingInput{Message: "Build 41: running", ReplaceKey: "build:41"})
client.Broadcast(ctx, "AB12CD", pingroom.PingInput{Message: "Build 41: green", ReplaceKey: "build:41"}) // ping.Replaced is true
```

Or change a Ping you already sent, by id. Title and data keep their value when unset; `Null` clears them:

```go
client.Notifications.Replace(ctx, "AB12CD", ping.ID, pingroom.ReplaceInput{
	Message: "Build 41: green",
	Title:   pingroom.Some("Build 41"),
	Data:    pingroom.Null[any](), // clear the data
})
client.Notifications.Withdraw(ctx, "AB12CD", ping.ID) // removes it from lock screens; it stays in history
```

Only an ordinary Ping in a private room, under 24 hours old, can be replaced (up to 20 times) or withdrawn. Each refusal has its own `Error.Code` (`ReplaceErrorCodes()`, `WithdrawErrorCodes()`). A 404 with no code means the server has the feature switched off.

### Attachments

```go
att, err := client.Attachments.Upload(ctx, pingroom.UploadAttachmentInput{
	Filename: "report.pdf", Content: pdfBytes, ContentType: "application/pdf",
})
// Pass att.ID in PingInput.AttachmentIDs (at most 4). Ids are single-use.

content, err := client.Attachments.Content(ctx, att.ID) // a stream; close content.Body
manifest, err := client.Attachments.Manifest(ctx, zipID) // nil for a non-archive
err = client.Attachments.Delete(ctx, att.ID)
```

A file is 1 byte to 5 MiB with an md, pdf, html, txt, jpg, jpeg, png or zip name. Uploading needs a Pro account. An upload over 5 MiB fails locally with `CodeAttachmentTooLarge`.

## Reading Pings and waiting

```go
page, err := client.Notifications.List(ctx, pingroom.ListNotificationsInput{Type: "received", Tag: "deploy", Limit: 25})
n, err := client.Notifications.Get(ctx, id)

// One long poll, then another, advancing the cursor yourself:
res, err := client.Notifications.Wait(ctx, pingroom.WaitInput{After: cursor, TimeoutSeconds: pingroom.Int(20)})

// Or the loop. Listen returns when ctx ends (with its error), when fn returns an error, or on a
// non-transient API error such as a revoked token.
err = client.Notifications.Listen(ctx, pingroom.ListenInput{Tag: "deploy"}, func(n *pingroom.Notification) error {
	fmt.Println(n.Message)
	return nil
})

state, err := client.Notifications.WaitForAcknowledgement(ctx, id, pingroom.WaitForAcknowledgementInput{}) // one poll
```

All the waits share the same rules, the TypeScript SDK's:

- Each poll holds the connection for `TimeoutSeconds` (0 to 30, default 20), and the request deadline is that plus 10 seconds.
- Polls start at least 2.1 seconds apart, so a zero hold or a proxy that answers early cannot use up the route's 30 requests a minute.
- Network errors, request timeouts, 429 and 5xx are retried with a backoff that starts at 1 second (never below 250 ms), doubles up to 30 seconds, and gives way to the server's `Retry-After`. Anything else (401, 403, 404, 422, a refused redirect, a malformed answer) ends the wait.
- The blocking waits (`WaitForAnswer`, `WaitForDecision`, `WaitForResult`) stop with `CodeUnavailable` once only failures have come back since the last good answer and the last seen `expires_at` is more than 5 minutes past, or after 15 minutes of unbroken failures if none was seen. The last failure is the error's cause. `WaitOptions.OnRetry` sees each retry and can end the wait.
- Cancel through the context. A cancelled wait returns the context's error.

## Approvals, questions and handoffs

```go
approval, err := client.Approvals.Request(ctx, "AB12CD", pingroom.ApprovalInput{Question: "Ship 1.4.0?", IdempotencyKey: "ship-1.4.0"})
approval, err = client.Approvals.WaitForDecision(ctx, approval.ID, pingroom.WaitOptions{})
if approval.Status == pingroom.ApprovalDecided && *approval.Decision == "approve" { /* go */ }

q, err := client.Questions.Ask(ctx, "AB12CD", pingroom.QuestionInput{
	Prompt:  "Which region?",
	Options: pingroom.QuestionOptions("eu", "us", "apac"),
})
q, err = client.Questions.WaitForAnswer(ctx, q.ID, pingroom.WaitOptions{})
// q.State is "answered", "expired" or "cancelled"; q.Answer.Value is the chosen option.
```

A poll asks the whole room: set `ResolutionPolicy: pingroom.ResolveAll`. It cannot use direct scope, a target user or a typed answer.

A handoff goes to exactly one human, privately:

```go
h, err := client.Handoffs.RequestAck(ctx, pingroom.HandoffInput{Prompt: "Take over the incident?", IdempotencyKey: "incident-7"})
h, err = client.Handoffs.WaitForResult(ctx, h.ID, pingroom.WaitOptions{})

h, err = client.Handoffs.Ask(ctx, pingroom.AskInput{
	HandoffInput: pingroom.HandoffInput{Prompt: "Deploy?"},
	Options:      pingroom.HandoffOptions("deploy", "hold"),
})
```

A negative answer such as `hold` is a successful `answered` result, not an error.

## Live status

A live status is a card on the lock screen that you update. The first Ping starts it (one alert), later `running` Pings move it silently, and the first `done` or `failed` ends it (one alert). A constructor stamps the template for you:

```go
ping := pingroom.ProgressPing("deploy-42", pingroom.LiveStatus{
	State:    pingroom.LiveRunning,
	Progress: pingroom.Float64(0.4),
	Message:  "Building",
})
ping.Title = "Deploy 1.4.0"
client.Live.Push(ctx, "AB12CD", ping)

client.Live.Push(ctx, "AB12CD", pingroom.DonePing("deploy-42", "Live"))
```

There is a constructor for each template: `StatusPing`, `StepsPing`, `ProgressPing` (with `Segments` and `CurrentSegment`), `MetricsPing`, `CountdownPing`, `QuestionPing`, `MatchupPing`, `ClaimPing`, `TimerPing`, `ValuePing`, `StatsPing`, plus `AlertPing`, `DonePing` and `FailedPing`. The SDK does not enforce the per-template limits (the server answers 422 with the rule it broke); they are exported as `Live...` constants.

`client.Live.Get(ctx, room, correlationID)` reads a stream back after a restart. It returns `(nil, nil)` only for a 404 `stream_not_found`; every other failure is an error. `client.Live.Claim` acts on a "Who's on it?" request (`ClaimTake`, `ClaimRelease`, `ClaimDone`, `ClaimCancel`); a refusal's body says who got it first (`Error.DecodeBody` into a `LiveClaimRefusal`).

## Room metrics

```go
metric, err := client.Metrics.Set(ctx, "AB12CD", "mrr", pingroom.SetMetricInput{
	Value: 12400, Label: "MRR", Format: pingroom.MetricCurrency, Unit: "USD",
})
list, err := client.Metrics.List(ctx, "AB12CD")
err = client.Metrics.Delete(ctx, "AB12CD", "mrr")
```

A metric is a named value a phone widget shows. Setting one sends no Ping. A room holds 8. Zero is a real value and is sent.

## Incoming webhooks

A room's incoming-webhook URL carries its own secret, so no token is needed (and none is sent):

```go
res, err := pingroom.SendIncomingWebhook(ctx, os.Getenv("PINGROOM_WEBHOOK_URL"), pingroom.IncomingWebhookPayload{
	Message:        "Build #42 passed",
	Data:           map[string]any{"commit": "abc123"},
	IdempotencyKey: "build-42",
})
```

The payload takes every field the endpoint accepts: `Title`, `Message`, `Action` (use `pingroom.Null[int]()` to bypass the webhook's stored preset), `Emoji`, `Icon`, `Color`, `Sound`, `Data` (with buttons), `CorrelationID`, `ReplyTo`, `Tags`, `ReplaceKey`, `IsUrgent`, `RequiresAck`, `AckMode`, `AckTimeoutSeconds`, `LiveStatus` and `Metric`. `LiveStatus` and `Metric` go at the top level of the body, which is where the server looks for them. Use `LiveStatusPing.IncomingWebhookPayload()` to turn a stream constructor's result into a payload.

`SendIncomingWebhook` takes the options `WithHTTPClient`, `WithTimeout`, `WithUserAgent` and `WithAllowInsecure`. No error contains the webhook URL.

## Verifying webhooks

When PingRoom POSTs an event to your server (an outgoing webhook, or a tap on a Ping's webhook button), verify it before you trust it. Verify over the exact raw bytes of the body: re-encoding parsed JSON changes them.

```go
func handler(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ok := pingroom.VerifyWebhookSignature(pingroom.VerifyOptions{
		Payload:   body,
		Secret:    signingSecret, // the webhook's signing secret; for a button, the Ping's ActionSigningSecret
		RequireV2: true,          // refuse the legacy v1-only form
	}.WithHeaders(r.Header))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	// A delivery can arrive more than once: handle each X-PingRoom-Delivery once.
	w.WriteHeader(http.StatusNoContent)
}
```

Two HMAC-SHA256 signatures arrive. `X-PingRoom-Signature-V2` signs `v2\n<timestamp>\n<delivery id>\n<body>`; `X-PingRoom-Signature` signs `<timestamp>.<body>`. When a v2 signature is present it must verify and v1 is not tried. `RequireV2` refuses a delivery with no v2 signature: v1 does not sign the delivery id, so without it a captured body replayed under a new delivery id still passes. Set it, and always set it if you dedupe on the delivery id. The comparison is constant time (`hmac.Equal`). A timestamp more than 5 minutes off (either way) fails; change it with `MaxAge`. An absent header and an empty header are the same thing in Go, so an empty `SignatureV2` counts as absent.

## Errors

Every failure is an `*Error`: the HTTP `Status`, the API's machine `Code`, the `Message`, the raw `Body`, and `RetryAfter` when the server gave one.

```go
var apiErr *pingroom.Error
if errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests {
	time.Sleep(apiErr.RetryAfter)
	// retry with the same IdempotencyKey
}
if errors.Is(err, pingroom.ErrTimeout) { /* the SDK's request deadline passed */ }
if errors.Is(err, &pingroom.Error{Code: pingroom.CodeRoomNotGranted}) { /* match any field you set */ }
```

Retry on the status, not on one code: every 429 can be retried after `RetryAfter`. Route throttles answer `rate_limited`, but a public room answers `public_room_rate_limited` and a quick action `cooldown_active`.

When your own context is cancelled or its deadline passes, the call returns that context's error (`context.Canceled`, `context.DeadlineExceeded` or your cancellation cause), not an `*Error`. The SDK's own deadline is an `*Error` with `CodeTimeout`.

The SDK raises these codes itself, with `Status` 0 unless noted: `CodeNoToken`, `CodeInvalidRequest` (an input refused before sending), `CodeInvalidData` (a data object or button refused before sending), `CodeInvalidURL`, `CodeInsecureURL`, `CodeRedirectRefused` (`Status` is the 3xx), `CodeInvalidResponse` (a 2xx that is not what the API sends, such as a proxy's page), `CodeTimeout`, `CodeNetworkError`, `CodeUnavailable` (a wait gave up) and `CodeAttachmentTooLarge`.

The server's codes are constants too, grouped as the TypeScript SDK groups them: `HandoffErrorCodes()`, `RoomScopedErrorCodes()`, `QuickActionErrorCodes()`, `LiveClaimErrorCodes()`, `ReplaceErrorCodes()`, `WithdrawErrorCodes()`, `MetricErrorCodes()`, `PingActionErrorCodes()`, `CommonErrorCodes()`, `RequestLimitErrorCodes()` and `AgentInboxErrorCodes()`.

An `Error` never holds the agent token or a webhook URL. Printing a `Client` (any `fmt` verb, JSON, `slog`) shows its base URL and `[redacted]`; `client.Token()` is the one way to read the token back.

## Configuration

```go
client, err := pingroom.NewClient(token,
	pingroom.WithBaseURL("https://api.pingroom.io"), // else $PINGROOM_API_URL, else $PINGROOM_BASE_URL, else this
	pingroom.WithTimeout(30*time.Second),            // per request, including the body; long polls use hold time + 10 s
	pingroom.WithHTTPClient(myHTTPClient),           // custom transport, proxy, or a test double
	pingroom.WithUserAgent("my-agent/2"),            // default "pingroom-go/0.1.0"
	pingroom.WithAllowInsecure(false),               // plain http to a non-loopback host, off by default
)
```

- The base URL must be https. Plain http is allowed only for `localhost`, `127.0.0.1`, `::1` and `*.localhost`, or with `WithAllowInsecure(true)`. A base URL with a user name or password is refused. A path prefix is kept.
- No redirect is ever followed, to any origin: a 3xx fails with `CodeRedirectRefused`. The SDK uses a copy of the `http.Client` you pass, with that policy, and leaves yours untouched.
- `WithTimeout` with zero or a negative value keeps the 30 second default.
- To test code that uses the SDK without a network, give `WithHTTPClient` a client whose `Transport` is your own `http.RoundTripper`, or point `WithBaseURL` at an `httptest.Server` (loopback http is allowed).

## What the SDK checks before sending

Input the server would refuse fails with `CodeInvalidRequest` or `CodeInvalidData` before any request: an empty or over-long message, title, tag, replace key, idempotency key, a `data` object over its limits, a bad button, a bad metric. The checks match the TypeScript SDK's and are never stricter than the server's; the server stays authoritative. Lengths count Unicode code points, as Laravel does. The limits are pinned to the server's contract fixtures (`testdata/contracts`) by the tests.

Differences from the TypeScript SDK, all for the language:

- An empty string, an empty slice and a nil map mean "not set". Where TypeScript sends `''` or `[]` and the server treats it the same as absent, Go sends nothing. An empty `IdempotencyKey` sends no header on every method (TypeScript refuses it on some).
- Button labels are cleaned with Unicode NFC and compared in NFKC. The standard library has none, so the SDK carries its own tables (`internal/norm`, Unicode 15.0.0, generated by `internal/norm/gen/gen.py`). A character added in a later Unicode version is passed through unchanged, and the server still checks it.
- The button URL check does not re-parse the URL with a WHATWG parser, because the standard library has none that tolerates everything it does. The server does.
- A response field with an unexpected JSON type is left at its zero value rather than failing the call. Every result has a `Raw` field with the object as the server sent it.

## Contract fixtures

`testdata/contracts/` holds copies of four fixtures that the PingRoom API's own tests write: `structured-ping-vectors.json`, `text-limits.json`, `ping-actions.json` and `live-templates.json`. The tests replay them through the SDK's validators. To refresh them, copy the files from `docs/contracts/` in the PingRoom workspace and run `go test ./...`. See `testdata/contracts/README.md`.

## Compatibility

Covers the PingRoom agent API as of 2026-11-11, matching the TypeScript SDK 0.9.0 plus its unreleased changes of that day: Pings with structured data, tags, buttons (`data.actions`) and replace keys; replacing and withdrawing a Ping; link and location Pings; attachments (upload, read, manifest, delete); Questions and polls; approvals; handoffs; live-status templates (status, steps, progress with segments, metrics, countdown, question, matchup, claim, timer, value, stats) and "Who's on it?"; room metrics; incoming webhooks including `live_status`, `metric` and `data.actions`; and the v1 and v2 webhook signatures, Ping button deliveries included.

## Not yet

These are in the TypeScript SDK and not in 0.1.0:

- Agent registration, pairing and OAuth helpers.
- Rooms, webhooks and quick-action management (create, update, list, trigger).
- The agent directory.
- Profile (avatar, handle).
- The inbox.
- The MCP JSON-RPC client.
- Redeeming gift and promotional codes.

## License

MIT. See `LICENSE`.
