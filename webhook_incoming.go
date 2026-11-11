package pingroom

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// IncomingWebhookMetric is the metric of an incoming webhook body: a metric
// key plus what MetricsService.Set takes.
type IncomingWebhookMetric struct {
	// Key is 1 to 40 characters of letters, digits, "-" and "_"; trimmed and lowercased by the server.
	Key    string       `json:"key"`
	Value  any          `json:"value"`
	Label  string       `json:"label,omitempty"`
	Format MetricFormat `json:"format,omitempty"`
	Unit   string       `json:"unit,omitempty"`
}

// IncomingWebhookPayload is the body of a room's incoming webhook. A field
// left at its zero value is not sent; fields where false, zero or null differ
// from "not set" are pointers or Nullable.
//
// The room's incoming-webhook URL carries its own secret, so no agent token is
// needed: it suits CI and deploy hooks.
type IncomingWebhookPayload struct {
	// Message is the visible Ping body (at most 120 characters in private rooms, 160 in public rooms).
	Message string
	// Title is the visible Ping title (at most 40 characters).
	Title string
	// Action is an optional Quick Ping preset (1 to 16). Null[int]() bypasses
	// the webhook's stored preset.
	Action Nullable[int]
	// Emoji is a per-Ping emoji override (at most 16 characters, so ZWJ sequences and skin tones fit).
	Emoji string
	// Icon is a per-Ping catalog icon override: a v3 room-icon id, validated server-side.
	Icon string
	// Color is a per-Ping color override: 6-digit hex, optional leading "#".
	Color string
	// Sound is a per-Ping sound override: a canonical sound id.
	Sound string
	// Data is structured data (see PingInput.Data). Its reserved "actions" key
	// holds up to three buttons; not with LiveStatus.
	Data          any
	CorrelationID string
	ReplyTo       string
	// Tags files the Ping under up to 10 labels (see PingInput.Tags). On a
	// LiveStatus stream they are set when the stream is created and never
	// changed by a later Ping.
	Tags []string
	// ReplaceKey is this webhook's own handle for "the Ping I keep updating"
	// (1 to 64 characters: letters, digits and . _ : -), sent as replace_key. A
	// fire carrying one replaces this webhook's earlier Ping with that key in
	// the room, in place, while that Ping is under 24 hours old, replaced
	// fewer than 20 times and replaceable: the result is the same
	// NotificationID with Replaced set. Otherwise a new Ping is sent and keeps
	// the key. A fire that asks for something a replacement cannot do
	// (RequiresAck, IsUrgent, Tags, or a different Action, Emoji, Icon, Color,
	// CorrelationID or ReplyTo) always sends a new Ping. Not for LiveStatus.
	ReplaceKey string
	// LiveStatus drives a Live Activity through this webhook. It is sent at
	// the top level of the body: the server routes on it there, and strips the
	// key from Data so a legacy-path caller cannot spoof completion alerts.
	// Requires CorrelationID. Build it with the constructors (StatusPing,
	// ProgressPing, ...) and LiveStatusPing.IncomingWebhookPayload.
	LiveStatus *LiveStatus
	// Metric updates a room metric instead of sending a Ping: no webhook
	// cooldown, nothing delivered to a phone, and the other Ping fields in the
	// body are ignored. It cannot be combined with LiveStatus (the server
	// answers 422). The result carries the stored Metric, plus Unchanged when
	// the value repeated what the metric already had.
	Metric *IncomingWebhookMetric
	// RequiresAck overrides the selected quick action and requires acknowledgement
	// for this Ping. It does not raise the delivery priority; that is IsUrgent.
	RequiresAck *bool
	// AckMode is the confirmation rule for a regular Ping (not LiveStatus); the default is AckAny.
	AckMode AckMode
	// IsUrgent delivers time-sensitive so the Ping breaks through Focus and
	// Do Not Disturb. Payload-only and independent of RequiresAck.
	IsUrgent *bool
	// AckTimeoutSeconds is an optional acknowledgement deadline in seconds.
	// Leave it unset (or Null) for no deadline.
	AckTimeoutSeconds Nullable[int]
	// IdempotencyKey is sent as the Idempotency-Key header (see
	// PingInput.IdempotencyKey); identical keys within about an hour replay
	// the first result, so retrying with the same key is safe. An empty key
	// sends no header.
	IdempotencyKey string
}

// incomingWebhookFields is every field the incoming-webhook endpoint accepts,
// in the server's own order (WebhookController::trigger's validate block, plus
// live_status, which it detects before that block and routes to the stream
// handler). replace_key is also a server field and is written last.
var incomingWebhookFields = []string{
	"title", "message", "action", "emoji", "icon", "color", "sound", "data",
	"correlation_id", "reply_to", "tags", "is_urgent", "requires_ack", "ack_mode",
	"ack_timeout_seconds", "live_status", "metric",
}

// IncomingWebhookFields returns the wire names of every field an incoming
// webhook body accepts, in the server's order, replace_key not included (it is
// always written last). A test pins this list to the server's contract.
func IncomingWebhookFields() []string {
	return append([]string(nil), incomingWebhookFields...)
}

// MarshalJSON encodes the request body: the fields that are set, in the
// server's order, with replace_key last. The idempotency key is not part of it.
func (p IncomingWebhookPayload) MarshalJSON() ([]byte, error) {
	var b objectBuilder
	if p.Title != "" {
		b.add("title", p.Title)
	}
	if p.Message != "" {
		b.add("message", p.Message)
	}
	addNullable(&b, "action", p.Action)
	if p.Emoji != "" {
		b.add("emoji", p.Emoji)
	}
	if p.Icon != "" {
		b.add("icon", p.Icon)
	}
	if p.Color != "" {
		b.add("color", p.Color)
	}
	if p.Sound != "" {
		b.add("sound", p.Sound)
	}
	if p.Data != nil {
		b.add("data", p.Data)
	}
	if p.CorrelationID != "" {
		b.add("correlation_id", p.CorrelationID)
	}
	if p.ReplyTo != "" {
		b.add("reply_to", p.ReplyTo)
	}
	if len(p.Tags) > 0 {
		b.add("tags", p.Tags)
	}
	if p.IsUrgent != nil {
		b.add("is_urgent", *p.IsUrgent)
	}
	if p.RequiresAck != nil {
		b.add("requires_ack", *p.RequiresAck)
	}
	if p.AckMode != "" {
		b.add("ack_mode", p.AckMode)
	}
	addNullable(&b, "ack_timeout_seconds", p.AckTimeoutSeconds)
	if p.LiveStatus != nil {
		b.add("live_status", p.LiveStatus)
	}
	if p.Metric != nil {
		b.add("metric", p.Metric)
	}
	if p.ReplaceKey != "" {
		b.add("replace_key", p.ReplaceKey)
	}
	return b.bytes()
}

func (p IncomingWebhookPayload) validate() error {
	if err := assertMaxLength(p.Message, MaxPingMessageLength, "Message"); err != nil {
		return err
	}
	if err := assertMaxLength(p.Title, MaxPingTitleLength, "Title"); err != nil {
		return err
	}
	if action, ok := p.Action.Get(); ok {
		if err := assertActionNumber(&action, "Action"); err != nil {
			return err
		}
	}
	obj, err := assertStructuredData(p.Data)
	if err != nil {
		return err
	}
	// Buttons ride an ordinary webhook Ping; a LiveStatus body is a stream,
	// whose Ping never carries them (the server answers 422).
	if p.LiveStatus != nil {
		err = refusePingActionsData(obj, "A live-progress stream")
	} else {
		err = assertPingActionsData(obj)
	}
	if err != nil {
		return err
	}
	if err := assertTags(p.Tags, "Tags"); err != nil {
		return err
	}
	if err := assertReplaceKey(p.ReplaceKey, "ReplaceKey"); err != nil {
		return err
	}
	return p.validateMetric()
}

// validateMetric checks a Metric the way MetricsService.Set checks its
// arguments, and refuses it beside LiveStatus: the server answers 422 rather
// than pick one.
func (p IncomingWebhookPayload) validateMetric() error {
	if p.Metric == nil {
		return nil
	}
	if p.LiveStatus != nil {
		return invalidRequest("`Metric` cannot be combined with `LiveStatus`; send them as separate requests.")
	}
	if _, err := normalizeMetricKey(p.Metric.Key, "Metric.Key"); err != nil {
		return err
	}
	return assertMetricFields(SetMetricInput{Value: p.Metric.Value, Label: p.Metric.Label, Format: p.Metric.Format, Unit: p.Metric.Unit}, true, "Metric.")
}

// IncomingWebhookResult is what a webhook answers with on success.
type IncomingWebhookResult struct {
	// Success is always true: a success:false answer is returned as an *Error.
	Success        bool   `json:"success"`
	NotificationID string `json:"notification_id"`
	// Replaced is true when a fire with a ReplaceKey replaced this webhook's
	// earlier Ping instead of sending a new one.
	Replaced    bool         `json:"replaced"`
	Message     string       `json:"message"`
	ActionState *ActionState `json:"action_state"`
	// Metric is set when the body carried a Metric: the metric as stored.
	Metric *RoomMetric `json:"metric"`
	// Unchanged is true when a Metric write repeated the stored value and changed nothing.
	Unchanged bool `json:"unchanged"`
	// Actions are the Ping's buttons as every recipient sees them, when the body carried data.actions.
	Actions []PingAction `json:"actions"`
	// ActionSigningSecret is the secret every delivery of this Ping's webhook
	// buttons is signed with; only when one of its buttons is a webhook
	// button. Keep it to verify deliveries.
	ActionSigningSecret string `json:"action_signing_secret"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (r *IncomingWebhookResult) UnmarshalJSON(b []byte) error {
	type plain IncomingWebhookResult
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*r = IncomingWebhookResult(p)
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// SendIncomingWebhook posts to a room's incoming-webhook URL (which embeds the
// secret in its path). No agent token is needed or sent. The options that
// apply are WithHTTPClient, WithTimeout, WithUserAgent and WithAllowInsecure;
// the base URL and token options are ignored.
//
// The URL must be https unless WithAllowInsecure is set (or it points at a
// loopback host). A redirect is never followed. No error contains the URL.
// Retrying with the same IdempotencyKey is safe.
func SendIncomingWebhook(ctx context.Context, webhookURL string, payload IncomingWebhookPayload, opts ...Option) (*IncomingWebhookResult, error) {
	cfg := newConfig(opts)
	c := &core{
		http:          noRedirectClient(cfg.httpClient),
		timeout:       cfg.timeout,
		userAgent:     cfg.userAgent,
		allowInsecure: cfg.allowInsecure,
		clk:           cfg.clk,
	}
	return sendIncomingWebhook(ctx, c, webhookURL, payload)
}

func sendIncomingWebhook(ctx context.Context, c *core, webhookURL string, payload IncomingWebhookPayload) (*IncomingWebhookResult, error) {
	parsed, err := parseSecureURL(webhookURL, c.allowInsecure)
	if err != nil {
		return nil, err
	}
	// A webhook URL does not reveal room visibility, so validate the public
	// ceiling here and let the server enforce 120 for private rooms.
	if err := payload.validate(); err != nil {
		return nil, err
	}
	body, err := marshalJSON(payload)
	if err != nil {
		return nil, invalidRequest("The request body is not JSON-serializable: %v", err)
	}

	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "application/json")
	headers.Set("User-Agent", c.userAgent)
	if payload.IdempotencyKey != "" {
		key, err := normalizeIdempotencyKey(payload.IdempotencyKey, "IdempotencyKey")
		if err != nil {
			return nil, err
		}
		headers.Set("Idempotency-Key", key)
	}

	// The token is never attached: the URL carries its own secret.
	res, err := c.exchange(ctx, http.MethodPost, webhookURL, headers, body, 0, false)
	if err != nil {
		var apiErr *Error
		if errors.As(err, &apiErr) && apiErr.Code == CodeNetworkError && apiErr.cause != nil {
			reason := redactURLInMessage(apiErr.cause.Error(), parsed, webhookURL)
			return nil, &Error{Code: CodeNetworkError, Message: "Webhook request failed: " + reason, cause: errors.New(reason)}
		}
		return nil, err
	}

	text := strings.TrimSpace(string(res.body))
	ok := res.status >= 200 && res.status < 300
	var fields map[string]any
	if strings.HasPrefix(text, "{") {
		_ = json.Unmarshal([]byte(text), &fields)
	}
	if !ok || fields["success"] == false {
		return nil, errorFromResponse(res.status, res.body, res.header)
	}
	// Every success the endpoint sends is a JSON object with success: true.
	// Anything else is a misrouted URL or a proxy's page, not a delivered Ping.
	if fields == nil || fields["success"] != true {
		return nil, invalidSuccessResponse(res.status, "a JSON object with `success: true`", res.body)
	}
	var out IncomingWebhookResult
	if err := decodeTolerant([]byte(text), &out); err != nil {
		return nil, invalidSuccessResponse(res.status, "a JSON object with `success: true`", res.body)
	}
	return &out, nil
}
