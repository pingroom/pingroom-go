package pingroom

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
)

// LiveService drives live-status streams: a self-updating card on the room
// members' lock screen. Get it from Client.Live.
//
// Requires the pingroom:live:write scope. Free accounts get a small daily
// budget of NEW streams; updates and the terminal Ping of an open stream are
// never charged, so a card can never be quota-blocked into hanging open. A
// first Ping that is already "done" or "failed" is a new stream and is charged.
type LiveService struct{ c *core }

// LiveClaimAction is what a member can do to a "Who's on it?" request.
type LiveClaimAction string

// The claim actions.
const (
	// ClaimTake takes an open request (anyone but its asker).
	ClaimTake LiveClaimAction = "claim"
	// ClaimRelease lets go of one you hold.
	ClaimRelease LiveClaimAction = "release"
	// ClaimDone finishes it (its claimer, or its asker at any time).
	ClaimDone LiveClaimAction = "done"
	// ClaimCancel withdraws it (its asker, or a room owner or admin).
	ClaimCancel LiveClaimAction = "cancel"
)

// Where a claim request stands. "open" and "claimed" are live; the rest are
// final. A request ends as "expired" when nobody took it by its deadline, or
// when its claimer let go of it after that deadline.
const (
	ClaimOpen       = "open"
	ClaimClaimed    = "claimed"
	ClaimStatusDone = "done"
	ClaimCancelled  = "cancelled"
	ClaimExpired    = "expired"
	ClaimUnfinished = "unfinished"
)

// LiveClaimParty is the person who holds a claim request, or who finished it.
type LiveClaimParty struct {
	// ID is the user id (a UUID).
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Color    string  `json:"color"`
	Emoji    string  `json:"emoji"`
	ImageURL *string `json:"image_url"`
}

// LiveClaim is the server-owned claim block of a claim request.
type LiveClaim struct {
	Status string `json:"status"`
	// By is who holds the request (or finished it); nil while nobody does.
	By *LiveClaimParty `json:"by"`
	// At is the epoch seconds the holder took it; nil while nobody holds it.
	At *float64 `json:"at"`
	// Late is true when a claimed request is past its deadline. It stays live.
	Late         bool     `json:"late"`
	LateNudgedAt *float64 `json:"late_nudged_at"`
	RealertedAt  *float64 `json:"realerted_at"`
	EndedBy      string   `json:"ended_by"`
	ReleasedBy   string   `json:"released_by"`
	// ClaimerAlertedID is the last claimer the asker was alerted about: a take alerts the asker once per claimer.
	ClaimerAlertedID string `json:"claimer_alerted_id"`
}

// LiveClaimResult is the 200 body of LiveService.Claim. Idempotent is true
// when the same person repeated the action that already produced the current
// status, so nothing changed and nothing was sent.
//
// Each action resolves with one Claim.Status and State pair: claim is
// "claimed" and "running", done is "done" and "done", cancel is "cancelled"
// and "failed". Release is "open" and "running", or "expired" and "failed"
// when the request was already past its deadline, so letting go ended it
// instead of reopening it.
type LiveClaimResult struct {
	NotificationID string    `json:"notification_id"`
	CorrelationID  string    `json:"correlation_id"`
	Claim          LiveClaim `json:"claim"`
	// State is the stream state: "running" for open and claimed, "done", or "failed".
	State      string `json:"state"`
	Idempotent bool   `json:"idempotent"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (r *LiveClaimResult) UnmarshalJSON(b []byte) error {
	type plain LiveClaimResult
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*r = LiveClaimResult(p)
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// LiveClaimRefusal is the body of a refused claim transition (Error.DecodeBody).
// Claim and State are the request as it now stands on 409 and 422, so a client
// can show who got it first. A 403 or 404 carries only Code and Message.
type LiveClaimRefusal struct {
	Code    string     `json:"code"`
	Message string     `json:"message"`
	Claim   *LiveClaim `json:"claim"`
	State   string     `json:"state"`
}

// LiveStatusResult is what Push answers with.
type LiveStatusResult struct {
	NotificationID string `json:"notification_id"`
	CorrelationID  string `json:"correlation_id"`
	// State is "started" on creation, then "running", "done" or "failed".
	State       string          `json:"state"`
	Idempotent  bool            `json:"idempotent"`
	ActionState json.RawMessage `json:"action_state"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (r *LiveStatusResult) UnmarshalJSON(b []byte) error {
	type plain LiveStatusResult
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*r = LiveStatusResult(p)
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// LiveStatusSnapshot is the read-back shape from Get. Every stored live_status
// field is returned, not a step/progress subset, so a producer can resume any
// stream after a restart. Fields you never set come back as nil (or JSON
// null in the Raw object), so read them defensively. The server-side ownership
// stamps are deliberately not returned.
type LiveStatusSnapshot struct {
	NotificationID string `json:"notification_id"`
	CorrelationID  string `json:"correlation_id"`
	// Tags are the tags the stream was created with, sorted; empty when none.
	Tags           []string `json:"tags"`
	State          *string  `json:"state"`
	Progress       *float64 `json:"progress"`
	Message        *string  `json:"message"`
	Category       *string  `json:"category"`
	Template       *string  `json:"template"`
	AgentID        *string  `json:"agent_id"`
	AccentOverride *string  `json:"accent_override"`
	EtaAt          *int64   `json:"eta_at"`
	DeadlineAt     *int64   `json:"deadline_at"`
	// DurationSeconds is the countdown length following any DeadlineAt move; on
	// a finished timer, its final elapsed seconds; nil otherwise.
	DurationSeconds *int64             `json:"duration_seconds"`
	Metrics         []LiveStatusMetric `json:"metrics"`
	Prompt          *string            `json:"prompt"`
	Options         []LiveStatusOption `json:"options"`
	Left            *LiveStatusSide    `json:"left"`
	Right           *LiveStatusSide    `json:"right"`
	Center          *string            `json:"center"`
	Steps           []string           `json:"steps"`
	CurrentStep     *int               `json:"current_step"`
	// The layouts added later are nil here when a server predates one.
	Segments       *int               `json:"segments"`
	CurrentSegment *int               `json:"current_segment"`
	StartedAt      *int64             `json:"started_at"`
	Value          *string            `json:"value"`
	ValueLabel     *string            `json:"value_label"`
	Delta          *string            `json:"delta"`
	Trend          *string            `json:"trend"`
	Stats          []LiveStatusMetric `json:"stats"`
	ActionState    json.RawMessage    `json:"action_state"`
	UpdatedAt      *string            `json:"updated_at"`
	// Title and Claim are set for the "claim" template only.
	Title string     `json:"title"`
	Claim *LiveClaim `json:"claim"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (r *LiveStatusSnapshot) UnmarshalJSON(b []byte) error {
	type plain LiveStatusSnapshot
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*r = LiveStatusSnapshot(p)
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Push sends one stream Ping: start, update or end, chosen by LiveStatus.State
// and whether the correlation already exists. Build the body with the
// constructors (StatusPing, ProgressPing, DonePing, ...).
func (s *LiveService) Push(ctx context.Context, inviteCode string, ping LiveStatusPing) (*LiveStatusResult, error) {
	if err := requireNonEmpty(inviteCode, "inviteCode"); err != nil {
		return nil, err
	}
	if err := requireNonEmpty(ping.CorrelationID, "CorrelationID"); err != nil {
		return nil, err
	}
	if err := assertDataWithoutActions(ping.Data, "A live-progress stream"); err != nil {
		return nil, err
	}
	if err := assertTags(ping.Tags, "Tags"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/live")
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodPost, path: path, body: ping})
	if err != nil {
		return nil, err
	}
	var out LiveStatusResult
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Get reads back a stream this credential started, so a restarted producer
// can reconcile instead of opening a duplicate.
//
// It returns (nil, nil) ONLY for a 404 stream_not_found: no stream with that
// correlation id in the last 24 hours. Every other failure is an error: a 404
// for an unknown or deleted room code, and a 403 room_not_granted when the
// room is outside the grant the human gave this agent, both propagate rather
// than being reported as "no stream".
func (s *LiveService) Get(ctx context.Context, inviteCode, correlationID string) (*LiveStatusSnapshot, error) {
	if err := requireNonEmpty(inviteCode, "inviteCode"); err != nil {
		return nil, err
	}
	if err := requireNonEmpty(correlationID, "correlationID"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/live/", correlationID)
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		var apiErr *Error
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && apiErr.Code == CodeStreamNotFound {
			return nil, nil
		}
		return nil, err
	}
	var out LiveStatusSnapshot
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// claimOutcomes is what each action's 200 receipt may say, as
// {claim.status, stream state} pairs. Release has two: letting go reopens a
// request that can still be taken, but a request past its deadline (or four
// hours old with none) ends as "expired" with stream state "failed", exactly
// as time ends an open one. That is still a 200, and a retry replays it. Only
// release can end that way.
var claimOutcomes = map[LiveClaimAction][][2]string{
	ClaimTake:    {{ClaimClaimed, "running"}},
	ClaimRelease: {{ClaimOpen, "running"}, {ClaimExpired, "failed"}},
	ClaimDone:    {{ClaimStatusDone, "done"}},
	ClaimCancel:  {{ClaimCancelled, "failed"}},
}

func validateClaimResult(raw []byte, notificationID string, action LiveClaimAction) (*LiveClaimResult, error) {
	invalid := func() error {
		body, _ := json.Marshal(map[string]any{"expected_notification_id": notificationID, "action": string(action)})
		return &Error{Code: CodeInvalidResponse, Message: "PingRoom returned an invalid claim transition receipt.", Body: body}
	}
	value, ok := decodeMap(raw)
	if !ok {
		return nil, invalid()
	}
	id, _ := rawString(value, "notification_id")
	correlation, _ := rawString(value, "correlation_id")
	state, _ := rawString(value, "state")
	if flag, present := value["idempotent"]; !present || (string(flag) != "true" && string(flag) != "false") {
		return nil, invalid()
	}
	claim, claimOK := decodeMap(value["claim"])
	if !sameID(id, notificationID) || trimmedEmpty(correlation) || !claimOK {
		return nil, invalid()
	}
	status, _ := rawString(claim, "status")
	matched := false
	for _, pair := range claimOutcomes[action] {
		matched = matched || (status == pair[0] && state == pair[1])
	}
	if !matched {
		return nil, invalid()
	}
	if late, present := claim["late"]; !present || (string(late) != "true" && string(late) != "false") {
		return nil, invalid()
	}
	// by: null, or an object with a non-empty id and a string name.
	by, present := claim["by"]
	if !present {
		return nil, invalid()
	}
	if string(by) != "null" {
		party, isObject := decodeMap(by)
		partyID, _ := rawString(party, "id")
		_, nameOK := rawString(party, "name")
		if !isObject || trimmedEmpty(partyID) || !nameOK {
			return nil, invalid()
		}
	}
	// at: null, or a finite number.
	at, present := claim["at"]
	if !present {
		return nil, invalid()
	}
	if string(at) != "null" {
		var f float64
		if len(at) == 0 || at[0] == '"' || json.Unmarshal(at, &f) != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, invalid()
		}
	}
	var out LiveClaimResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, invalid()
	}
	return &out, nil
}

// Claim acts on a "Who's on it?" request as the human this credential acts
// for: ClaimTake takes an open request (anyone but its asker), ClaimRelease
// lets go of one you hold, ClaimDone finishes it (its claimer, or its asker at
// any time) and ClaimCancel withdraws it (its asker, or a room owner or
// admin).
//
// ClaimRelease returns the request to "open" only while it can still be taken.
// Past its deadline (or four hours after it was made, when it has none) it
// ends the request as "expired" instead: a 200 whose Claim.Status is
// "expired" and whose State is "failed", with Claim.By and Claim.At nil. It is
// not an error, and the asker hears "No one took it". No other action
// resolves that way.
//
// notificationID is the request's notification id, from the Push result or
// NotificationsService.List. It needs only room membership, not room
// ownership, and the pingroom:live:write scope.
//
// Repeating your own last action resolves with Idempotent set. A refusal is an
// *Error: CodeClaimConflict (409), CodeClaimOwnRequest (422),
// CodeClaimPrivateRoomsOnly (422), CodeClaimNotFound (404) or "forbidden"
// (403). On 409 and 422 Error.DecodeBody into a LiveClaimRefusal gives the
// request as it stands, so you can say who got it first. A malformed or
// mismatched success is CodeInvalidResponse; the SDK never repeats the
// transition POST automatically.
func (s *LiveService) Claim(ctx context.Context, inviteCode, notificationID string, action LiveClaimAction) (*LiveClaimResult, error) {
	if err := requireNonEmpty(inviteCode, "inviteCode"); err != nil {
		return nil, err
	}
	if err := requireNonEmpty(notificationID, "notificationID"); err != nil {
		return nil, err
	}
	if _, known := claimOutcomes[action]; !known {
		return nil, invalidRequest("`action` must be claim, release, done or cancel.")
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/live/", notificationID, "/claim")
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodPost, path: path, body: map[string]string{"action": string(action)}})
	if err != nil {
		return nil, err
	}
	return validateClaimResult(raw, notificationID, action)
}
