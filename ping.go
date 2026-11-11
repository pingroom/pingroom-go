package pingroom

import (
	"encoding/json"
)

// PingInput is a visible Ping for Client.Broadcast. The JSON tags are the
// wire names, so json.Marshal(ping) is the request body.
//
// A field left at its zero value is not sent. Fields where false, zero or
// null differ from "not set" are pointers (use Bool, Int).
type PingInput struct {
	// Message is the visible body: required, at most 120 characters in a
	// private room and 160 in a public one (the SDK enforces 160; the server
	// applies the room's own limit).
	Message string `json:"message"`
	// Title is an optional visible title, at most 40 characters.
	Title string `json:"title,omitempty"`
	// ActionNumber is an optional quick-action slot (1 to 16) supplying the icon and sound.
	ActionNumber *int `json:"action_number,omitempty"`
	// ActionIcon is an optional icon override.
	ActionIcon string `json:"action_icon,omitempty"`
	// Data is structured data echoed on every read surface: a value that
	// encodes to a JSON object (a map[string]any, a struct, a json.RawMessage)
	// of at most 25 top-level keys and 8192 bytes, measured as PHP's escaped
	// json_encode measures it (see MaxDataBytes). Reserved keys: "url" and
	// "button_label" make the Ping a tappable link (see LinkPing); "location"
	// carries a map point (see LocationPing); "actions" holds up to three
	// buttons (see OpenURLAction and WebhookAction). nil is not sent.
	Data any `json:"data,omitempty"`
	// CorrelationID (at most 255 characters) is echoed on every read surface.
	CorrelationID string `json:"correlation_id,omitempty"`
	// ReplyTo (at most 255 characters) names the Ping this one answers.
	ReplyTo string `json:"reply_to,omitempty"`
	// Tags files the Ping under up to 10 labels, each 1 to 32 characters:
	// lowercase letters, digits, "-" and "_", starting with a letter or digit.
	// The server trims, lowercases and de-duplicates them, so "Deploy " and
	// "deploy" are one tag. An empty slice is not sent.
	Tags []string `json:"tags,omitempty"`
	// ReplaceKey is your own handle for "the Ping I keep updating" (1 to 64
	// characters: letters, digits and . _ : -), sent as replace_key. A send
	// carrying one replaces your earlier Ping with that key in this room, in
	// place, while that Ping is under 24 hours old, replaced fewer than 20
	// times and replaceable: the result is that Ping with Replaced set.
	// Otherwise a new Ping is sent and keeps the key. A send that asks for
	// something a replacement cannot do (RequiresAck, IsUrgent, AttachmentIDs,
	// Tags, ActionNumber, or a CorrelationID, ReplyTo or ActionIcon that
	// differs from the stored one) always sends a new Ping.
	ReplaceKey string `json:"replace_key,omitempty"`
	// AttachmentIDs are ordered ids from AttachmentsService.Upload (at most 4).
	// Ids are single-use: the send claims them, and an already-claimed or
	// expired id fails the whole Ping. File bytes never ride this body.
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
	// RequiresAck opens the acknowledgement lifecycle for this Ping: recipients
	// see a lock-screen card with an Acknowledge button. It does not raise the
	// delivery priority; that is IsUrgent, and the two are independent.
	RequiresAck *bool `json:"requires_ack,omitempty"`
	// AckMode is the confirmation rule; the default is AckAny.
	AckMode AckMode `json:"ack_mode,omitempty"`
	// IsUrgent delivers time-sensitive, so the Ping breaks through Focus and
	// Do Not Disturb and reaches members who muted the room or you (a block
	// still wins). Delivery priority only: no acknowledgement is requested.
	IsUrgent *bool `json:"is_urgent,omitempty"`
	// AckTimeoutSeconds is an optional acknowledgement deadline (60 to 86400).
	// It is validated on every send but takes effect only with RequiresAck.
	AckTimeoutSeconds *int `json:"ack_timeout_seconds,omitempty"`
	// IdempotencyKey is sent as the Idempotency-Key header (1 to 255 printable
	// ASCII characters, spaces allowed; surrounding whitespace is trimmed),
	// never in the body. Retrying a send with the same key is safe: the server
	// replays the first result instead of sending the Ping again. An empty key
	// sends no header.
	IdempotencyKey string `json:"-"`
}

// assertPing checks a Ping the way the server will, before any request.
func assertPing(p *PingInput) error {
	if err := requireNonEmpty(p.Message, "Message"); err != nil {
		return err
	}
	// The invite code does not expose room visibility. Permit the public-room
	// ceiling locally; the server applies 120 for private and 160 for public rooms.
	if err := assertMaxLength(p.Message, MaxPingMessageLength, "Message"); err != nil {
		return err
	}
	if err := assertMaxLength(p.Title, MaxPingTitleLength, "Title"); err != nil {
		return err
	}
	if err := assertActionNumber(p.ActionNumber, "ActionNumber"); err != nil {
		return err
	}
	obj, err := assertStructuredData(p.Data)
	if err != nil {
		return err
	}
	if err := assertPingActionsData(obj); err != nil {
		return err
	}
	if err := assertTags(p.Tags, "Tags"); err != nil {
		return err
	}
	return assertReplaceKey(p.ReplaceKey, "ReplaceKey")
}

// ReplaceInput is the new text and data of a Ping you already sent
// (NotificationsService.Replace). Only these three can change; everything else
// about the Ping (sender, time, tags, attachments, read state) stays.
type ReplaceInput struct {
	// Message is the new visible body (at most 120 characters in a private room). Required.
	Message string
	// Title is the new title (at most 40 characters). Leave it unset to keep
	// the current one; Null[string]() or Some("") clears it.
	Title Nullable[string]
	// Data is the new structured data, replacing the old (the rules of a send,
	// minus data.checklist and data.actions: a replacement never adds, changes
	// or removes buttons). Leave it unset to keep the current data;
	// Null[any]() clears it.
	Data Nullable[any]
}

// MarshalJSON encodes the fields that are set, null included.
func (r ReplaceInput) MarshalJSON() ([]byte, error) {
	var b objectBuilder
	b.add("message", r.Message)
	addNullable(&b, "title", r.Title)
	addNullable(&b, "data", r.Data)
	return b.bytes()
}

func (r ReplaceInput) validate() error {
	if err := requireNonEmpty(r.Message, "Message"); err != nil {
		return err
	}
	if err := assertMaxLength(r.Message, MaxPingMessageLength, "Message"); err != nil {
		return err
	}
	if title, ok := r.Title.Get(); ok {
		if err := assertMaxLength(title, MaxPingTitleLength, "Title"); err != nil {
			return err
		}
	}
	data, _ := r.Data.Get()
	// A replacement never adds, changes or removes buttons (the server answers
	// 422 on data.actions), and a Ping that has buttons cannot be replaced.
	return assertDataWithoutActions(data, "A replacement")
}

// Attachment is a file uploaded for a Ping or Question. Storage keys,
// checksums, owner ids and permanent URLs are deliberately not part of the
// contract: read the bytes through AttachmentsService.Content.
type Attachment struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (a *Attachment) UnmarshalJSON(b []byte) error {
	type plain Attachment
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*a = Attachment(p)
	a.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// PingAction is a button as every reader of the Ping sees it. An open_url
// button carries its link and the host the server derived from it; a webhook
// button never says where it goes.
type PingAction struct {
	ID    string          `json:"id"`
	Label string          `json:"label"`
	Type  PingActionType  `json:"type"`
	Style PingActionStyle `json:"style"`
	// URL is set for an open_url button only.
	URL string `json:"url,omitempty"`
	// Host is the host the app shows under an open_url button's label.
	Host string `json:"host,omitempty"`
}

// PingActionRun is one of the reading person's own taps on a webhook button.
type PingActionRun struct {
	ActionID string `json:"action_id"`
	// Status is "queued" until delivered, then "delivered"; "failed" or
	// "skipped" when the delivery did not happen.
	Status string  `json:"status"`
	RanAt  *string `json:"ran_at"`
}

// ActionStateUser is the person who acknowledged a Ping.
type ActionStateUser struct {
	ID           *string `json:"id"`
	Name         *string `json:"name"`
	ProfileImage *string `json:"profile_image"`
}

// ActionState is the server-authoritative acknowledgement lifecycle attached to a Ping.
type ActionState struct {
	// Mode is omitted by older servers and by the default any mode.
	Mode           AckMode `json:"mode,omitempty"`
	ConfirmedCount *int    `json:"confirmed_count,omitempty"`
	RequiredCount  *int    `json:"required_count,omitempty"`
	// ConfirmedUserIDs is REST only; public rooms redact identities.
	ConfirmedUserIDs []string `json:"confirmed_user_ids,omitempty"`
	// Status is "open", "acked" or "expired", or nil.
	Status      *string          `json:"status"`
	RequiresAck bool             `json:"requires_ack"`
	AckedBy     *ActionStateUser `json:"acked_by"`
	AckedAt     *string          `json:"acked_at"`
	ExpiresAt   *string          `json:"expires_at"`
	// EndedAt is set when the confirmation window was closed early.
	EndedAt *string `json:"ended_at,omitempty"`
	// CanAck is viewer-specific; agent read paths return false.
	CanAck *bool `json:"can_ack,omitempty"`
	// DismissedCount counts recipients who dismissed the card without confirming.
	DismissedCount   *int     `json:"dismissed_count,omitempty"`
	DismissedUserIDs []string `json:"dismissed_user_ids,omitempty"`
	DismissedAt      *string  `json:"dismissed_at,omitempty"`
}

// PingResult is what a send, a replacement or a withdrawal answers with.
type PingResult struct {
	ID            string  `json:"id"`
	Message       string  `json:"message"`
	ActionNumber  *int    `json:"action_number"`
	ActionIcon    *string `json:"action_icon"`
	TriggerSource *string `json:"trigger_source"`
	// Data is the stored structured data (JSON null or absent when none).
	Data          json.RawMessage `json:"data"`
	CorrelationID *string         `json:"correlation_id"`
	// Tags are the labels the sender put on the Ping, sorted; empty when none.
	Tags        []string     `json:"tags"`
	ReplyTo     *string      `json:"reply_to"`
	Attachments []Attachment `json:"attachments"`
	ActionState *ActionState `json:"action_state"`
	// EditedAt is when the sender last replaced this Ping's text, nil when never.
	EditedAt *string `json:"edited_at"`
	// Replaced is true on a Broadcast with a ReplaceKey that replaced your
	// earlier Ping (this result is that Ping, HTTP 200) instead of sending a new one.
	Replaced bool `json:"replaced"`
	// WithdrawnAt is when the sending agent took this Ping back, nil when never.
	WithdrawnAt    *string `json:"withdrawn_at"`
	CreatedAt      string  `json:"created_at"`
	RecipientCount *int    `json:"recipient_count"`
	MutedCount     *int    `json:"muted_count"`
	// ConfirmationReach says who cannot show Confirm for a Ping that requires
	// acknowledgement (raw JSON: {"checked":true,"unavailable_user_ids":[...],
	// "unavailable_count":n} or {"checked":false}); absent unless RequiresAck.
	ConfirmationReach json.RawMessage `json:"confirmation_reach"`
	// Actions are the Ping's buttons, in order; empty without buttons.
	Actions         []PingAction    `json:"actions"`
	ActionsExpireAt string          `json:"actions_expire_at"`
	ActionRuns      []PingActionRun `json:"action_runs"`
	// ActionSigningSecret is the secret every delivery of this Ping's webhook
	// buttons is signed with (X-PingRoom-Signature-V2; check it with
	// VerifyWebhookSignature). It is on the send result only, only when the
	// Ping has a webhook button, never on any read: keep it.
	ActionSigningSecret string `json:"action_signing_secret"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (r *PingResult) UnmarshalJSON(b []byte) error {
	type plain PingResult
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*r = PingResult(p)
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}
