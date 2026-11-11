package pingroom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// HandoffsService is the direct, private agent-to-human loop: ask exactly one
// human (the one the agent acts for) to acknowledge a task, or to answer a
// question, and wait for the result. A handoff is always DIRECT and PRIVATE: no
// other room member can read it. Get it from Client.Handoffs.
//
// It sits on the acknowledgement and question primitives, so its state space
// is their union, kept distinct per kind. A negative answer to a question
// handoff (such as "hold") is a successful "answered" result, not an error.
type HandoffsService struct{ c *core }

// Handoff kinds.
const (
	HandoffAck      = "ack"
	HandoffQuestion = "question"
)

// Handoff states. An ack handoff moves open, then acked or expired. A question
// handoff moves pending, then answered, expired or cancelled.
const (
	HandoffOpen      = "open"
	HandoffAcked     = "acked"
	HandoffPending   = "pending"
	HandoffAnswered  = "answered"
	HandoffExpired   = "expired"
	HandoffCancelled = "cancelled"
)

// HandoffInput is a task to hand to the human (RequestAck).
type HandoffInput struct {
	// Prompt is what the human reads (required, at most 500 characters).
	Prompt string
	// Target is who to reach: "me" (the default and, empty, the same), the
	// bound human. The bound human's own user id is accepted as an alias; any
	// other id is refused with 403 target_not_permitted.
	Target string
	// ExpiresInSeconds is the seconds until expiry, clamped server-side to
	// 120..86400 (default 900). Zero is not sent.
	ExpiresInSeconds int
	// Urgency is the interruption level: "active" (the default) or "passive".
	Urgency       string
	CorrelationID string
	ReplyTo       string
	// Data is structured data (see PingInput.Data); it cannot carry buttons.
	Data any
	// IdempotencyKey is sent as the Idempotency-Key header (see PingInput.IdempotencyKey):
	// the same key and body replays the original resource, and a different
	// body for the same key is a 409 idempotency_conflict. Reuse it verbatim on
	// network retries; retrying is safe. An empty key sends no header.
	IdempotencyKey string
}

// HandoffOption is one option offered on a question handoff.
type HandoffOption struct {
	// Value is the stable machine token returned as the answer.
	Value string `json:"value"`
	// Label is the human text on the button (defaults to Value).
	Label string `json:"label,omitempty"`
	// Style is a presentation hint: "primary" is the affirmative, "danger" the negative, or "default".
	Style string `json:"style,omitempty"`
}

// HandoffOptions returns options whose label is their value, the shorthand for
// a bare string option.
func HandoffOptions(values ...string) []HandoffOption {
	out := make([]HandoffOption, len(values))
	for i, v := range values {
		out[i] = HandoffOption{Value: v, Label: v}
	}
	return out
}

// AskInput is a multi-option question handed to the human (Ask).
type AskInput struct {
	HandoffInput
	// Options are 2 to 4 options.
	Options []HandoffOption
}

// HandoffChoice is a resolved option on the handoff wire shape.
type HandoffChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// HandoffAcker is the human who acknowledged an ack handoff.
type HandoffAcker struct {
	// ID is nil when the actor is redacted.
	ID          *string `json:"id"`
	DisplayName *string `json:"display_name"`
}

// HandoffAnswer is the resolution of a question handoff.
type HandoffAnswer struct {
	Value      *string            `json:"value"`
	Label      *string            `json:"label"`
	Text       *string            `json:"text"`
	Responder  *QuestionResponder `json:"responder"`
	AnsweredAt *string            `json:"answered_at"`
}

// Handoff is the public handoff wire shape, identical across create, get, wait and list.
type Handoff struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Prompt string `json:"prompt"`
	// State is one of the Handoff* state constants.
	State string `json:"state"`
	// DeliveryState is "enqueued", "pending" or "failed"; set on create, nil on reads.
	DeliveryState *string `json:"delivery_state"`
	CorrelationID *string `json:"correlation_id"`
	ReplyTo       *string `json:"reply_to"`
	// Data is the structured data (JSON null or absent when none).
	Data      json.RawMessage `json:"data"`
	ExpiresAt *string         `json:"expires_at"`
	CreatedAt *string         `json:"created_at"`
	// AckedBy and AckedAt are set on an ack handoff once it is acknowledged.
	AckedBy *HandoffAcker `json:"acked_by"`
	AckedAt *string       `json:"acked_at"`
	// Options and Answer are set on a question handoff.
	Options []HandoffChoice `json:"options"`
	Answer  *HandoffAnswer  `json:"answer"`
	// ActivationCompleted says whether the server recorded the exact delivery,
	// answer and agent observation for Agent Inbox onboarding.
	ActivationCompleted bool `json:"activation_completed"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (h *Handoff) UnmarshalJSON(b []byte) error {
	type plain Handoff
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*h = Handoff(p)
	h.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// RequestAck asks the human to acknowledge (an ack handoff). It resolves on
// the first acknowledgement. Retrying with the same IdempotencyKey is safe.
func (s *HandoffsService) RequestAck(ctx context.Context, in HandoffInput) (*Handoff, error) {
	if err := requireNonEmpty(in.Prompt, "Prompt"); err != nil {
		return nil, err
	}
	if err := assertDataWithoutActions(in.Data, "A handoff"); err != nil {
		return nil, err
	}
	return s.create(ctx, HandoffAck, in, nil)
}

// Ask asks the human a multi-option question (a question handoff). It
// resolves on the first tapped answer. Retrying with the same IdempotencyKey is safe.
func (s *HandoffsService) Ask(ctx context.Context, in AskInput) (*Handoff, error) {
	if err := requireNonEmpty(in.Prompt, "Prompt"); err != nil {
		return nil, err
	}
	if err := assertDataWithoutActions(in.Data, "A handoff"); err != nil {
		return nil, err
	}
	if len(in.Options) < 2 || len(in.Options) > 4 {
		return nil, invalidRequest("`Options` must contain between 2 and 4 entries for a question handoff.")
	}
	return s.create(ctx, HandoffQuestion, in.HandoffInput, in.Options)
}

func (s *HandoffsService) create(ctx context.Context, kind string, in HandoffInput, options []HandoffOption) (*Handoff, error) {
	target := in.Target
	if target == "" {
		target = "me"
	}
	var b objectBuilder
	b.add("kind", kind)
	b.add("prompt", in.Prompt)
	b.add("audience", map[string]string{"type": "direct", "user_id": target})
	if in.ExpiresInSeconds != 0 {
		b.add("expires_in", in.ExpiresInSeconds)
	}
	if in.Urgency != "" {
		b.add("urgency", in.Urgency)
	}
	if options != nil {
		b.add("options", options)
	}
	if in.CorrelationID != "" {
		b.add("correlation_id", in.CorrelationID)
	}
	if in.ReplyTo != "" {
		b.add("reply_to", in.ReplyTo)
	}
	if in.Data != nil {
		b.add("data", in.Data)
	}
	body, err := b.bytes()
	if err != nil {
		return nil, invalidRequest("The request body is not JSON-serializable: %v", err)
	}
	headers, err := idempotencyHeader(in.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodPost, path: "/api/agent/handoffs", body: json.RawMessage(body), headers: headers})
	if err != nil {
		return nil, err
	}
	return decodeHandoff(raw)
}

func decodeHandoff(raw []byte) (*Handoff, error) {
	var h Handoff
	if err := decodeObject(raw, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

// Get fetches a handoff's current state.
func (s *HandoffsService) Get(ctx context.Context, id string) (*Handoff, error) {
	if err := requireNonEmpty(id, "id"); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/handoffs/", id)
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return nil, err
	}
	return decodeHandoff(raw)
}

func (s *HandoffsService) wait(ctx context.Context, id string, timeoutSeconds *int) ([]byte, error) {
	path, err := pathf("/api/agent/handoffs/", id, "/wait")
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if timeoutSeconds != nil {
		q.Set("timeout", strconv.Itoa(*timeoutSeconds))
	}
	return s.c.call(ctx, request{method: http.MethodGet, path: path, query: q, timeout: holdTimeout(timeoutSeconds)})
}

var handoffStates = map[string]bool{
	HandoffOpen: true, HandoffAcked: true, HandoffPending: true,
	HandoffAnswered: true, HandoffExpired: true, HandoffCancelled: true,
}

func validateHandoffWait(raw []byte, id string) (*Handoff, error) {
	fields, ok := decodeMap(raw)
	got, _ := rawString(fields, "id")
	state, _ := rawString(fields, "state")
	if !ok || !sameID(got, id) || !handoffStates[state] {
		return nil, invalidWaitResponse("handoff", id, fields, "state")
	}
	return decodeHandoff(raw)
}

// handoffTerminal: terminal states never change again, so the wait loop can
// stop as soon as one lands.
func handoffTerminal(h *Handoff) bool {
	switch h.State {
	case HandoffAcked, HandoffAnswered, HandoffExpired, HandoffCancelled:
		return true
	}
	return false
}

// WaitForResult blocks until the handoff resolves (or expires or is
// cancelled), looping the bounded long poll under the hood. "expired" and
// "cancelled" and a negative answer (such as "hold") all come back as normal
// terminal results: nothing is returned as an error for them.
//
// Polls start at least 2.1 s apart, so a short hold stays under the route's
// 30-per-minute limit. A response that is not this handoff in a known state
// fails with CodeInvalidResponse. See WaitOptions for retries and the point at
// which the wait gives up with CodeUnavailable.
func (s *HandoffsService) WaitForResult(ctx context.Context, id string, opts WaitOptions) (*Handoff, error) {
	if err := requireNonEmpty(id, "id"); err != nil {
		return nil, err
	}
	return pollUntilSettled(ctx, s.c.clk, pollConfig[*Handoff]{
		poll:        func(ctx context.Context) ([]byte, error) { return s.wait(ctx, id, opts.TimeoutSeconds) },
		validate:    func(raw []byte) (*Handoff, error) { return validateHandoffWait(raw, id) },
		settled:     handoffTerminal,
		expiresAt:   func(h *Handoff) string { return deref(h.ExpiresAt) },
		what:        "handoff " + id,
		minInterval: minPollInterval,
		onRetry:     opts.OnRetry,
	})
}

// HandoffListInput filters HandoffsService.List.
type HandoffListInput struct {
	// State is "open" for unresolved work, or "all" for recent history (up to
	// 200 per kind). Empty sends no filter.
	State string
}

// List returns the agent's open handoffs or bounded recent history.
func (s *HandoffsService) List(ctx context.Context, in HandoffListInput) ([]Handoff, error) {
	q := url.Values{}
	setIf(q, "state", in.State)
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: "/api/agent/handoffs", query: q})
	if err != nil {
		return nil, err
	}
	var res struct {
		Handoffs []Handoff `json:"handoffs"`
	}
	if err := decodeObject(raw, &res); err != nil {
		return nil, err
	}
	return res.Handoffs, nil
}
