// Package pingroom is the official Go SDK for the PingRoom agent API: it
// sends Pings to the humans an agent works for, asks them questions and
// approvals, shows live progress on their lock screens, and verifies the
// webhooks PingRoom sends back.
//
// # Quick start
//
//	client, err := pingroom.NewClient(os.Getenv("PINGROOM_TOKEN"))
//	if err != nil {
//		log.Fatal(err)
//	}
//	ping, err := client.Broadcast(ctx, "AB12CD", pingroom.PingInput{
//		Message:        "Deploy 1.4.0 is live",
//		IdempotencyKey: "deploy-1.4.0",
//	})
//
// Every network method takes a context.Context first and honours its
// cancellation and deadline, including inside the wait loops.
//
// # Responses
//
// Result types mirror the API's JSON field for field (snake_case on the wire,
// CamelCase here). A field the answer lacks is the zero value, or nil for a
// pointer. A field the SDK does not know is ignored, and every result keeps
// the object as the server sent it in its Raw field, so a field added to the
// API tomorrow is readable today. Open-ended objects such as a Ping's data
// are json.RawMessage. A field whose JSON type is not the one expected is left
// at its zero value instead of failing a call that already succeeded; check Raw.
//
// # Errors
//
// Failures are *Error values carrying the HTTP status, the API's machine code
// and the response body; reach them with errors.As, or test a kind of failure
// with errors.Is(err, pingroom.ErrTimeout) and the other sentinels. When your
// own context ends first, the call returns that context's error instead.
//
// # Idempotency
//
// Every send takes an IdempotencyKey, sent as the Idempotency-Key header.
// Retrying a send with the same key after a timeout or a network error is
// safe: the server replays the first result instead of sending twice.
//
// # Webhooks
//
// SendIncomingWebhook posts to a room's incoming-webhook URL with no token.
// VerifyWebhookSignature checks the signature of a delivery PingRoom sends to
// your server, including the deliveries of a Ping's webhook buttons.
//
// The module depends on the standard library only, and has no telemetry: it
// never logs a body or a token.
package pingroom
