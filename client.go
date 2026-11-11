package pingroom

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
)

const redacted = "[redacted]"

// Client talks to the PingRoom agent API with an agent token. It is safe for
// concurrent use. Create one with NewClient.
//
// Printing a Client, with any fmt verb, JSON or slog, shows its base URL and
// "[redacted]" in place of the token. Use Token to read the token back.
type Client struct {
	// Notifications reads Pings and replaces, withdraws and waits on them.
	Notifications *NotificationsService
	// Approvals asks the human for a two-option decision.
	Approvals *ApprovalsService
	// Questions asks the human a question (2 to 4 options, or a typed answer) or a poll.
	Questions *QuestionsService
	// Handoffs sends a task or question to the one human the agent acts for.
	Handoffs *HandoffsService
	// Metrics keeps named values in a room for a phone widget to show.
	Metrics *MetricsService
	// Attachments uploads, reads and discards private files.
	Attachments *AttachmentsService
	// Live drives live-status streams (Live Activities) and "Who's on it?" requests.
	Live *LiveService

	core *core
}

// NewClient returns a Client for the agent credential token. The token may be
// empty if SetToken is called before the first authenticated call.
//
// NewClient fails with an *Error (CodeInvalidURL or CodeInsecureURL) when the
// base URL is not an https URL (or loopback http); see WithBaseURL.
func NewClient(token string, opts ...Option) (*Client, error) {
	core, err := newCore(newConfig(opts), token)
	if err != nil {
		return nil, err
	}
	c := &Client{core: core}
	c.Notifications = &NotificationsService{c: core}
	c.Approvals = &ApprovalsService{c: core}
	c.Questions = &QuestionsService{c: core}
	c.Handoffs = &HandoffsService{c: core}
	c.Metrics = &MetricsService{c: core}
	c.Attachments = &AttachmentsService{c: core}
	c.Live = &LiveService{c: core}
	return c, nil
}

// SetToken replaces the credential. An empty token clears it.
func (c *Client) SetToken(token string) { c.core.setToken(token) }

// Token returns the credential, the one place it can be read back.
func (c *Client) Token() string { return c.core.token() }

// BaseURL returns the API base URL the client sends to.
func (c *Client) BaseURL() string { return c.core.baseURL }

// String shows the API origin and never the token.
func (c *Client) String() string {
	token := "null"
	if c.core.token() != "" {
		token = redacted
	}
	return fmt.Sprintf("pingroom.Client{baseURL: %q, token: %s}", c.core.baseURL, token)
}

// GoString implements fmt.GoStringer (the %#v verb).
func (c *Client) GoString() string { return c.String() }

// Format implements fmt.Formatter so that no verb (%v, %+v, %#v, %s, %d)
// prints anything but String().
func (c *Client) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(c.String())) }

// MarshalJSON shows the base URL and a redacted token.
func (c *Client) MarshalJSON() ([]byte, error) {
	token := "null"
	if c.core.token() != "" {
		token = `"` + redacted + `"`
	}
	return []byte(fmt.Sprintf(`{"baseUrl":%q,"token":%s}`, c.core.baseURL, token)), nil
}

// LogValue implements slog.LogValuer.
func (c *Client) LogValue() slog.Value {
	token := slog.StringValue("null")
	if c.core.token() != "" {
		token = slog.StringValue(redacted)
	}
	return slog.GroupValue(slog.String("baseURL", c.core.baseURL), slog.Attr{Key: "token", Value: token})
}

// Broadcast sends a Ping to every member of a room the agent may write to.
//
// Set PingInput.IdempotencyKey and reuse the same key when retrying after a
// timeout or a network error: the server replays the first result instead of
// delivering the Ping twice. Retrying with the same key is safe.
//
// Set PingInput.ReplaceKey to keep updating one Ping instead of sending a new
// one each time: while your earlier Ping with that key is replaceable the call
// replaces it in place and returns that Ping with Replaced set.
//
// The result carries the Ping's ActionSigningSecret when one of its buttons is
// a webhook button; keep it to verify the deliveries (VerifyWebhookSignature).
func (c *Client) Broadcast(ctx context.Context, inviteCode string, ping PingInput) (*PingResult, error) {
	if err := assertPing(&ping); err != nil {
		return nil, err
	}
	headers, err := idempotencyHeader(ping.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/notifications")
	if err != nil {
		return nil, err
	}
	raw, err := c.core.call(ctx, request{method: http.MethodPost, path: path, body: ping, headers: headers})
	if err != nil {
		return nil, err
	}
	var out PingResult
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SendIncomingWebhook posts to a room's incoming-webhook URL with this
// client's HTTP settings (HTTP client, timeout, user agent, WithAllowInsecure).
// The client's token is never sent: the URL carries its own secret. See the
// package-level SendIncomingWebhook.
func (c *Client) SendIncomingWebhook(ctx context.Context, webhookURL string, payload IncomingWebhookPayload) (*IncomingWebhookResult, error) {
	return sendIncomingWebhook(ctx, c.core, webhookURL, payload)
}

func idempotencyHeader(key string) (map[string]string, error) {
	if key == "" {
		return nil, nil
	}
	normalized, err := normalizeIdempotencyKey(key, "IdempotencyKey")
	if err != nil {
		return nil, err
	}
	return map[string]string{"Idempotency-Key": normalized}, nil
}

// trimmedEmpty reports whether s is empty after trimming whitespace.
func trimmedEmpty(s string) bool { return strings.TrimSpace(s) == "" }
