package pingroom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// NotificationsService reads Pings and replaces, withdraws and waits on the
// ones this credential sent. Get it from Client.Notifications.
type NotificationsService struct{ c *core }

// NotificationRoom is the room a notification belongs to. The list route
// names it with invite_code; the listen and wait routes with code. On a list,
// Code is set to InviteCode, as the TypeScript SDK does.
type NotificationRoom struct {
	ID         string  `json:"id"`
	Code       string  `json:"code"`
	InviteCode string  `json:"invite_code"`
	Name       string  `json:"name"`
	Icon       *string `json:"icon"`
	Color      *string `json:"color"`
}

// NotificationSender is who sent a notification.
type NotificationSender struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

// OriginAgent is the display identity of the connected agent that originated a
// Ping (nil on human, webhook and trigger rows).
type OriginAgent struct {
	ID          string  `json:"id"`
	Handle      *string `json:"handle"`
	DisplayName *string `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
}

// Notification is a Ping as the read routes return it: a list entry, a single
// notification, or one yielded by Wait and Listen. Fields a route does not
// send are zero.
type Notification struct {
	ID            string  `json:"id"`
	Message       string  `json:"message"`
	ActionNumber  *int    `json:"action_number"`
	ActionIcon    *string `json:"action_icon"`
	TriggerSource *string `json:"trigger_source"`
	// IsHandoff is true when this Ping is an agent handoff rather than an ordinary Ping.
	IsHandoff bool `json:"is_handoff"`
	// Data is the stored structured data (JSON null or absent when none). The
	// stored data never holds "actions".
	Data          json.RawMessage `json:"data"`
	CorrelationID *string         `json:"correlation_id"`
	// Tags are the labels the sender put on the Ping, sorted; empty when none.
	Tags        []string     `json:"tags"`
	ReplyTo     *string      `json:"reply_to"`
	Attachments []Attachment `json:"attachments"`
	ActionState *ActionState `json:"action_state"`
	// EditedAt is when the sender last replaced the Ping's text, nil when never.
	EditedAt *string `json:"edited_at"`
	// WithdrawnAt is when the sending agent took the Ping back, nil when never.
	WithdrawnAt *string `json:"withdrawn_at"`
	// AckMode is the confirmation rule the Ping was sent with; empty on older rows.
	AckMode AckMode `json:"ack_mode"`
	// IsSilent is whether it was delivered without sound or haptics; nil on rows before 2026-09-16.
	IsSilent *bool `json:"is_silent"`
	// Question is the embedded Question when this Ping carries one.
	Question  *Question `json:"question"`
	CreatedAt string    `json:"created_at"`

	Room        *NotificationRoom   `json:"room"`
	Sender      *NotificationSender `json:"sender"`
	OriginAgent *OriginAgent        `json:"origin_agent"`

	// Single-notification fields.
	RoomID      string `json:"room_id"`
	SenderID    string `json:"sender_id"`
	Type        string `json:"type"`
	RequiresAck *bool  `json:"requires_ack"`
	// IsUrgent is whether the Ping was delivered time-sensitive; independent of RequiresAck.
	IsUrgent *bool `json:"is_urgent"`

	// Buttons, present only on a Ping that has them.
	Actions         []PingAction    `json:"actions"`
	ActionsExpireAt string          `json:"actions_expire_at"`
	ActionRuns      []PingActionRun `json:"action_runs"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (n *Notification) UnmarshalJSON(b []byte) error {
	type plain Notification
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*n = Notification(p)
	n.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// NotificationPage is one page of notification history.
type NotificationPage struct {
	CurrentPage int            `json:"current_page"`
	Data        []Notification `json:"data"`
	PerPage     int            `json:"per_page"`
	Total       int            `json:"total"`
	LastPage    int            `json:"last_page"`
	NextPageURL *string        `json:"next_page_url"`
	PrevPageURL *string        `json:"prev_page_url"`

	// Raw is the page as the server sent it.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the page and keeps the raw bytes in Raw.
func (p *NotificationPage) UnmarshalJSON(b []byte) error {
	type plain NotificationPage
	var v plain
	if err := decodeTolerant(b, &v); err != nil {
		return err
	}
	*p = NotificationPage(v)
	p.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// ListNotificationsInput filters and pages NotificationsService.List. Zero
// fields are not sent.
type ListNotificationsInput struct {
	// Type is "received" or "sent"; the server refuses any other value.
	Type string
	// RoomID limits the list to Pings in this room (the room's id, not its invite code).
	RoomID string
	// Tag limits the list to Pings carrying this tag. It is applied after the
	// room grant, what you can already read and the free plan's newest-100
	// window, so it only narrows. The server trims and lowercases it.
	Tag  string
	Date string
	// Limit is the page size (1 to 25). Zero keeps the server's legacy default.
	Limit int
	// Page is the page number, starting at 1.
	Page int
	// NotificationsPerPage is deprecated: use Limit. It is sent as limit when Limit is zero.
	NotificationsPerPage int
}

// List returns a page of notification history. It is a polling fallback:
// prefer Wait and Listen for real-time.
func (s *NotificationsService) List(ctx context.Context, in ListNotificationsInput) (*NotificationPage, error) {
	if err := assertTag(in.Tag, "Tag"); err != nil {
		return nil, err
	}
	q := url.Values{}
	setIf(q, "type", in.Type)
	setIf(q, "room_id", in.RoomID)
	setIf(q, "tag", in.Tag)
	setIf(q, "date", in.Date)
	setInt(q, "page", in.Page)
	limit := in.Limit
	if limit == 0 {
		limit = in.NotificationsPerPage
	}
	setInt(q, "limit", limit)

	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: "/api/agent/notifications", query: q})
	if err != nil {
		return nil, err
	}
	var page NotificationPage
	if err := decodeObject(raw, &page); err != nil {
		return nil, err
	}
	for i := range page.Data {
		// The list route names the room by invite_code; the other routes by code.
		if room := page.Data[i].Room; room != nil {
			room.Code = room.InviteCode
		}
	}
	return &page, nil
}

func setIf(q url.Values, key, value string) {
	if value != "" {
		q.Set(key, value)
	}
}

func setInt(q url.Values, key string, value int) {
	if value != 0 {
		q.Set(key, strconv.Itoa(value))
	}
}

// Get fetches one visible notification, including its current acknowledgement state.
func (s *NotificationsService) Get(ctx context.Context, notificationID string) (*Notification, error) {
	if err := requireNonEmpty(notificationID, "notificationID"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/notifications/", notificationID)
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return nil, err
	}
	var n Notification
	if err := decodeObject(raw, &n); err != nil {
		return nil, err
	}
	return &n, nil
}

// Replace changes the title, message and data of a Ping this credential
// already sent. The notification already on each recipient's phone changes in
// place: silently (no second notification, no sound) and with unread counts
// unchanged. The result is the Ping, with EditedAt set.
//
// Title and Data keep their current value when left unset; Null clears them.
// Sending the text and data the Ping already has is a no-op: it answers 200
// and pushes nothing. A replacement counts like a send against the free plan's
// daily agent Ping limit, and has no idempotency key.
//
// Only an ordinary Ping you sent in a private room, under 24 hours old and
// replaced fewer than 20 times, can be replaced. Every refusal has its own
// Error.Code (ReplaceErrorCodes); a 404 with no code means the server has
// replacing switched off.
func (s *NotificationsService) Replace(ctx context.Context, inviteCode, notificationID string, in ReplaceInput) (*PingResult, error) {
	if err := requireNonEmpty(inviteCode, "inviteCode"); err != nil {
		return nil, err
	}
	if err := requireNonEmpty(notificationID, "notificationID"); err != nil {
		return nil, err
	}
	if err := in.validate(); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/notifications/", notificationID)
	if err != nil {
		return nil, err
	}
	return s.pingCall(ctx, http.MethodPut, path, in)
}

// Withdraw takes back a Ping this credential already sent. The notification is
// removed from each recipient's Lock Screen and Notification Center, and the
// Ping stays in the room's history with its text and WithdrawnAt set. Unread
// counts do not change. The result is the Ping.
//
// Taking back a Ping that is already withdrawn is a harmless no-op (it
// answers 200 and pushes nothing). It does not count against the free plan's
// daily agent Ping limit, and a withdrawn Ping can no longer be replaced.
//
// Only an ordinary Ping you sent in a private room and under 24 hours old can
// be withdrawn, the same Pings that can be replaced. Every refusal has its own
// Error.Code (WithdrawErrorCodes); a 404 with no code means the server has
// withdrawing switched off. Removal is best effort: a phone that is offline,
// has the app force-quit or restricts background activity keeps the
// notification until it next opens the app.
func (s *NotificationsService) Withdraw(ctx context.Context, inviteCode, notificationID string) (*PingResult, error) {
	if err := requireNonEmpty(inviteCode, "inviteCode"); err != nil {
		return nil, err
	}
	if err := requireNonEmpty(notificationID, "notificationID"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/notifications/", notificationID, "/withdraw")
	if err != nil {
		return nil, err
	}
	return s.pingCall(ctx, http.MethodPost, path, struct{}{})
}

func (s *NotificationsService) pingCall(ctx context.Context, method, path string, body any) (*PingResult, error) {
	raw, err := s.c.call(ctx, request{method: method, path: path, body: body})
	if err != nil {
		return nil, err
	}
	var out PingResult
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WaitForAcknowledgementInput tunes one acknowledgement long poll.
type WaitForAcknowledgementInput struct {
	// TimeoutSeconds is how long the server holds the request (0 to 30);
	// nil uses the default of 20.
	TimeoutSeconds *int
}

// AcknowledgementWaitResult is the state of an ack-required Ping.
type AcknowledgementWaitResult struct {
	ID          string      `json:"id"`
	ActionState ActionState `json:"action_state"`

	// Raw is the object as the server sent it.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (r *AcknowledgementWaitResult) UnmarshalJSON(b []byte) error {
	type plain AcknowledgementWaitResult
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*r = AcknowledgementWaitResult(p)
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// WaitForAcknowledgement is one bounded long poll for an ack-required Ping.
// The returned state may still be "open" when the hold time elapses; call it
// again to keep waiting. It makes one request and does not retry.
func (s *NotificationsService) WaitForAcknowledgement(ctx context.Context, notificationID string, in WaitForAcknowledgementInput) (*AcknowledgementWaitResult, error) {
	if err := requireNonEmpty(notificationID, "notificationID"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/notifications/", notificationID, "/ack/wait")
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if in.TimeoutSeconds != nil {
		q.Set("timeout", strconv.Itoa(*in.TimeoutSeconds))
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path, query: q, timeout: holdTimeout(in.TimeoutSeconds)})
	if err != nil {
		return nil, err
	}
	var out AcknowledgementWaitResult
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WaitInput tunes one Wait long poll.
type WaitInput struct {
	// After is a cursor (a notification id). Empty starts from the current head.
	After string
	// TimeoutSeconds is how long the server holds the request (0 to 30);
	// nil uses the default of 20.
	TimeoutSeconds *int
	// Limit is the most notifications to return (1 to 100, default 50). Zero is not sent.
	Limit int
	// Tag limits the wait to Pings carrying this tag; others are skipped, not returned.
	Tag string
}

// WaitResult is what a Wait poll returns.
type WaitResult struct {
	Notifications []Notification `json:"notifications"`
	// Cursor is the position to continue from (pass it as WaitInput.After).
	Cursor string `json:"cursor"`
}

// Wait is one long poll: it returns as soon as new Pings land, or with an
// empty list at the hold timeout. It makes one request and does not retry.
func (s *NotificationsService) Wait(ctx context.Context, in WaitInput) (*WaitResult, error) {
	if err := assertTag(in.Tag, "Tag"); err != nil {
		return nil, err
	}
	raw, err := s.wait(ctx, in)
	if err != nil {
		return nil, err
	}
	var out WaitResult
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *NotificationsService) wait(ctx context.Context, in WaitInput) ([]byte, error) {
	q := url.Values{}
	setIf(q, "after", in.After)
	if in.TimeoutSeconds != nil {
		q.Set("timeout", strconv.Itoa(*in.TimeoutSeconds))
	}
	setInt(q, "limit", in.Limit)
	setIf(q, "tag", in.Tag)
	return s.c.call(ctx, request{method: http.MethodGet, path: "/api/agent/notifications/wait", query: q, timeout: holdTimeout(in.TimeoutSeconds)})
}

// ListenInput tunes Listen.
type ListenInput struct {
	// After is a cursor (a notification id). Empty starts from the current head,
	// so only Pings that land after the call are delivered.
	After string
	// TimeoutSeconds is how long each poll holds the connection (0 to 30;
	// default 20). Polls start at least 2.1 s apart after an empty answer, so
	// 0 (or a proxy that answers early) cannot use up the wait route's
	// 30-per-minute limit, which is shared with the human's other listeners.
	TimeoutSeconds *int
	// Limit is the most notifications per poll (1 to 100, default 50). Zero is not sent.
	Limit int
	// Tag limits the loop to Pings carrying this tag.
	Tag string
	// OnError, when set, is called with each transient error (network failure,
	// request timeout, 429, 5xx) before the loop backs off and retries.
	// Transient errors are retried whether or not it is set. Any other error
	// (401, 403, 422, ...) ends Listen, so a revoked credential never retries forever.
	OnError func(err error)
	// Backoff is the first backoff after a transient error (default 1 s,
	// minimum 250 ms: a smaller value is raised to 250 ms, so a persistent
	// failure never retries in a tight loop against the shared wait limit). It
	// doubles on each consecutive failure up to 30 s; a server Retry-After
	// replaces it.
	Backoff time.Duration
}

// Listen is the continuous real-time inbound loop: it long-polls, advancing
// the cursor, and calls fn for each new Ping in order. It returns the
// context's error (context.Canceled, context.DeadlineExceeded or the
// cancellation cause) when ctx ends, the error fn returns if it returns one,
// and any non-transient API error. It never busy-loops: empty polls start at
// least 2.1 s apart.
//
//	err := client.Notifications.Listen(ctx, pingroom.ListenInput{}, func(n *pingroom.Notification) error {
//		fmt.Println(n.Message)
//		return nil
//	})
func (s *NotificationsService) Listen(ctx context.Context, in ListenInput, fn func(*Notification) error) error {
	if err := assertTag(in.Tag, "Tag"); err != nil {
		return err
	}
	cursor := in.After
	headRead := cursor != ""
	backoff := in.Backoff
	if in.Backoff == 0 {
		backoff = transientBackoffBase
	}
	failures := 0
	for {
		if err := ctxErr(ctx); err != nil {
			return err
		}
		// The head read is an immediate answer by design; only polls ahead of
		// the cursor are spaced.
		polledForward := headRead
		pollStartedAt := s.c.clk.now()

		var raw []byte
		var err error
		if headRead {
			raw, err = s.wait(ctx, WaitInput{After: cursor, TimeoutSeconds: in.TimeoutSeconds, Limit: in.Limit, Tag: in.Tag})
		} else {
			// No cursor yet: read the current head (an immediate, empty answer)
			// so only Pings that land after this call are delivered.
			raw, err = s.wait(ctx, WaitInput{TimeoutSeconds: Int(0)})
		}
		var result WaitResult
		if err == nil {
			// The head read exists to obtain a cursor, so it must carry one.
			result, err = validateListenResult(raw, !headRead)
		}
		if err != nil {
			if cerr := ctxErr(ctx); cerr != nil {
				return cerr
			}
			// A revoked credential or a bad request never heals; only network
			// failures, deadlines, 429 and 5xx are retried.
			terr := transientOf(err)
			if terr == nil {
				return err
			}
			failures++
			if in.OnError != nil {
				in.OnError(terr)
			}
			delay := maxDuration(transientDelay(terr, failures, backoff), minPollInterval-s.c.clk.now().Sub(pollStartedAt))
			if serr := s.c.clk.sleep(ctx, delay); serr != nil {
				return serr
			}
			continue
		}
		failures = 0
		headRead = true
		if result.Cursor != "" {
			cursor = result.Cursor
		}
		for i := range result.Notifications {
			if err := fn(&result.Notifications[i]); err != nil {
				return err
			}
		}
		// Yield between polls so cancellation can run. After an empty answer
		// also keep polls a floor apart, so a zero hold or an early-answering
		// proxy cannot spin the loop.
		var spacing time.Duration
		if polledForward && len(result.Notifications) == 0 {
			spacing = maxDuration(0, minPollInterval-s.c.clk.now().Sub(pollStartedAt))
		}
		if err := s.c.clk.sleep(ctx, spacing); err != nil {
			return err
		}
	}
}

// validateListenResult checks that a 2xx is a wait answer (not a captive
// portal's HTML or a proxy's error page served as 200) before the cursor moves.
func validateListenResult(raw []byte, requireCursor bool) (WaitResult, error) {
	invalid := &Error{Code: CodeInvalidResponse, Message: "PingRoom returned an invalid notifications wait response."}
	fields, ok := decodeMap(raw)
	if !ok {
		return WaitResult{}, invalid
	}
	var list []json.RawMessage
	if err := json.Unmarshal(fields["notifications"], &list); err != nil || list == nil {
		return WaitResult{}, invalid
	}
	for _, item := range list {
		if _, isObject := decodeMap(item); !isObject {
			return WaitResult{}, invalid
		}
	}
	cursor, hasCursor := fields["cursor"]
	var cursorText string
	if hasCursor {
		if json.Unmarshal(cursor, &cursorText) != nil || cursor[0] != '"' {
			return WaitResult{}, invalid
		}
	} else if requireCursor {
		return WaitResult{}, invalid
	}
	var out WaitResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return WaitResult{}, invalid
	}
	return out, nil
}
