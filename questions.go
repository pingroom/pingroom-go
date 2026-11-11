package pingroom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// QuestionsService asks the human a question in a room: 2 to 4 options, a
// short typed answer, or a poll of the whole room. An approval
// (ApprovalsService) is the two-option case; use a Question when you need more
// choices, a typed reply, or room-scope answering. Get it from Client.Questions.
type QuestionsService struct{ c *core }

// Question states. Terminal states are immutable.
const (
	QuestionPending   = "pending"
	QuestionAnswered  = "answered"
	QuestionExpired   = "expired"
	QuestionCancelled = "cancelled"
)

// Who may answer a Question (QuestionInput.ResponderScope).
const (
	// ScopeDirect is one named person (by default the human the agent acts for).
	ScopeDirect = "direct"
	// ScopeRoom is any eligible room member.
	ScopeRoom = "room"
)

// How a room Question resolves (QuestionInput.ResolutionPolicy).
const (
	// ResolveFirst: the first valid answer wins (the default).
	ResolveFirst = "first"
	// ResolveAll: a poll. Everyone asked votes once; it closes when they all have, or at its deadline.
	ResolveAll = "all"
)

// QuestionOption is one option offered on a Question. An option with only a
// Value is sent as a bare string (the shorthand for {value, label: value}).
type QuestionOption struct {
	// Value is the stable machine token returned as the answer (1 to 40 characters, unique per question).
	Value string
	// Label is the human text on the button (defaults to Value; 1 to 40 characters).
	Label string
	// Style is a presentation hint: "primary" is the affirmative, "danger" the cancel, or "default".
	Style string
	// Primary is the legacy boolean form of Style "primary".
	Primary *bool
	// Destructive is the legacy boolean form of Style "danger".
	Destructive *bool
}

// MarshalJSON sends a bare string for an option that carries only a Value.
func (o QuestionOption) MarshalJSON() ([]byte, error) {
	if o.Label == "" && o.Style == "" && o.Primary == nil && o.Destructive == nil {
		return marshalJSON(o.Value)
	}
	var b objectBuilder
	b.add("value", o.Value)
	if o.Label != "" {
		b.add("label", o.Label)
	}
	if o.Style != "" {
		b.add("style", o.Style)
	}
	if o.Primary != nil {
		b.add("primary", *o.Primary)
	}
	if o.Destructive != nil {
		b.add("destructive", *o.Destructive)
	}
	return b.bytes()
}

// QuestionOptions returns options carrying only their values, each sent as a bare string.
func QuestionOptions(values ...string) []QuestionOption {
	out := make([]QuestionOption, len(values))
	for i, v := range values {
		out[i] = QuestionOption{Value: v}
	}
	return out
}

// QuestionTextInput invites a short typed answer, on its own or alongside options.
type QuestionTextInput struct {
	Placeholder string `json:"placeholder,omitempty"`
	// MaxLength is 1 to 60 (default 60); a value outside that range is refused with a 422.
	MaxLength *int `json:"max_length,omitempty"`
}

// QuestionInput is a Question to ask.
type QuestionInput struct {
	// Prompt is the question the human reads (required, at most 500 characters).
	Prompt string `json:"prompt"`
	// Context is an optional secondary line, such as a build number (at most 40 characters).
	Context string `json:"context,omitempty"`
	// Options are 2 to 4 options. Omit for the binary Approve/Deny default
	// (the lock-screen fast path).
	Options []QuestionOption `json:"options,omitempty"`
	// TextInput offers a typed answer instead of or alongside options.
	TextInput *QuestionTextInput `json:"text_input,omitempty"`
	// ResponderScope is ScopeDirect (the default: your bound user, or TargetUserID) or ScopeRoom.
	ResponderScope string `json:"responder_scope,omitempty"`
	// ResolutionPolicy is ResolveFirst (the default) or ResolveAll to poll the
	// room: every member except your bound human gets one final vote. A poll
	// implies room scope when ResponderScope is empty, and cannot be combined
	// with ScopeDirect, TargetUserID or TextInput. If your bound human is the
	// room's only member the server falls back to a direct ResolveFirst
	// Question: check ResolutionPolicy on the returned Question.
	ResolutionPolicy string `json:"resolution_policy,omitempty"`
	// TargetUserID is, for direct scope, a specific room member (UUID).
	TargetUserID string `json:"target_user_id,omitempty"`
	// TTLSeconds is the seconds until expiry. Zero uses the server default (1
	// hour); it is clamped to 30..86400. A poll with at least one vote closes
	// "answered" at this deadline.
	TTLSeconds int `json:"ttl,omitempty"`
	// Data is structured data (see PingInput.Data); it cannot carry buttons.
	Data          any    `json:"data,omitempty"`
	CorrelationID string `json:"correlation_id,omitempty"`
	ReplyTo       string `json:"reply_to,omitempty"`
	// AttachmentIDs are ordered ids from AttachmentsService.Upload (at most 4), with the same single-use rules as a Ping.
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
	// IdempotencyKey is sent as the Idempotency-Key header (see PingInput.IdempotencyKey).
	// Reuse it when retrying the same question creation: retrying is safe.
	IdempotencyKey string `json:"-"`
}

// QuestionResponder is the authenticated human who answered a Question or
// handoff (never caller-supplied). Every field is nil together when the caller
// may not see who answered.
type QuestionResponder struct {
	ID              *string `json:"id"`
	DisplayName     *string `json:"display_name"`
	ProfileImageURL *string `json:"profile_image_url"`
	Emoji           *string `json:"emoji"`
	Color           *string `json:"color"`
}

// QuestionChoice is a resolved option on the Question wire shape.
type QuestionChoice struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Primary     bool   `json:"primary"`
	Destructive bool   `json:"destructive"`
}

// QuestionAnswer is the resolution, present once State is "answered", except
// on a tied poll, which is "answered" with a nil Answer (read Results instead).
type QuestionAnswer struct {
	// Value is the chosen option's value (a poll's leading option), nil for a text-only answer.
	Value *string `json:"value"`
	Label *string `json:"label"`
	// Text is the typed answer, when the question invited one. Always nil on a poll.
	Text *string `json:"text"`
	// Responder is the human who answered; nil on a poll (the voters are in Results.Responses).
	Responder  *QuestionResponder `json:"responder"`
	AnsweredAt *string            `json:"answered_at"`
}

// QuestionPollOptionResult is one option's tally in a poll.
type QuestionPollOptionResult struct {
	Value string `json:"value"`
	Label string `json:"label"`
	// Count is the votes cast for this option (0 when nobody chose it).
	Count int `json:"count"`
}

// QuestionPollResponse is one cast vote in a poll.
type QuestionPollResponse struct {
	Value      string            `json:"value"`
	Label      string            `json:"label"`
	Responder  QuestionResponder `json:"responder"`
	AnsweredAt *string           `json:"answered_at"`
}

// QuestionPollViewer is the reading person's own seat in a poll.
type QuestionPollViewer struct {
	Asked    bool    `json:"asked"`
	Response *string `json:"response"`
}

// QuestionPollResults is a poll's tally (ResolutionPolicy "all"). It is
// present on every read of a poll, including while it is pending.
type QuestionPollResults struct {
	// AudienceCount is the people the poll asked, fixed when it was created.
	AudienceCount int `json:"audience_count"`
	// ResponseCount is the votes cast so far.
	ResponseCount int `json:"response_count"`
	// Options is every option, in display order, with its count.
	Options []QuestionPollOptionResult `json:"options"`
	// Responses is up to the 100 most recent votes, oldest first.
	Responses []QuestionPollResponse `json:"responses"`
	// Viewer is nil on agent reads and webhook events.
	Viewer *QuestionPollViewer `json:"viewer"`
}

// QuestionAsker is who asked a Question.
type QuestionAsker struct {
	// Type is "agent" when an agent asked it, "user" for a human-asked Question.
	Type        string  `json:"type"`
	ID          *string `json:"id"`
	Handle      *string `json:"handle"`
	DisplayName *string `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
}

// Question is the public Question wire shape, identical across Ask, Get, Wait and List.
type Question struct {
	ID string `json:"id"`
	// NotificationID is the canonical delivery notification, when the server supplies it.
	NotificationID *string          `json:"notification_id"`
	Kind           string           `json:"kind"`
	Prompt         string           `json:"prompt"`
	Context        *string          `json:"context"`
	Options        []QuestionChoice `json:"options"`
	// TextInput is set when the question invites a typed answer.
	TextInput *struct {
		Placeholder *string `json:"placeholder"`
		MaxLength   int     `json:"max_length"`
	} `json:"text_input"`
	ResponderScope string  `json:"responder_scope"`
	TargetUserID   *string `json:"target_user_id"`
	// ResolutionPolicy is "first" or "all"; a future policy does not break callers.
	ResolutionPolicy string `json:"resolution_policy"`
	// State is one of the Question* constants.
	State string `json:"state"`
	// Answer is nil until answered, and on a tied poll even once answered.
	Answer *QuestionAnswer `json:"answer"`
	// Results is a poll's tally; nil on a "first" Question.
	Results       *QuestionPollResults `json:"results"`
	ExpiresAt     *string              `json:"expires_at"`
	ResolvedAt    *string              `json:"resolved_at"`
	CorrelationID *string              `json:"correlation_id"`
	ReplyTo       *string              `json:"reply_to"`
	// Data is the structured data (JSON null or absent when none).
	Data      json.RawMessage `json:"data"`
	CreatedAt *string         `json:"created_at"`
	Room      *struct {
		Code  string  `json:"code"`
		Name  string  `json:"name"`
		Icon  *string `json:"icon"`
		Color *string `json:"color"`
	} `json:"room"`
	RoomCode string         `json:"room_code"`
	Asker    *QuestionAsker `json:"asker"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (q *Question) UnmarshalJSON(b []byte) error {
	type plain Question
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*q = Question(p)
	q.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Ask asks a Question in a room and returns the pending Question (id and
// computed expiry). Retrying with the same IdempotencyKey is safe.
func (s *QuestionsService) Ask(ctx context.Context, inviteCode string, in QuestionInput) (*Question, error) {
	if err := requireNonEmpty(in.Prompt, "Prompt"); err != nil {
		return nil, err
	}
	if err := assertDataWithoutActions(in.Data, "A Question"); err != nil {
		return nil, err
	}
	if err := assertPollShape(in); err != nil {
		return nil, err
	}
	headers, err := idempotencyHeader(in.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/questions")
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodPost, path: path, body: in, headers: headers})
	if err != nil {
		return nil, err
	}
	return decodeQuestion(raw)
}

func decodeQuestion(raw []byte) (*Question, error) {
	var q Question
	if err := decodeObject(raw, &q); err != nil {
		return nil, err
	}
	return &q, nil
}

// assertPollShape refuses what the server refuses on a poll: it asks the whole
// room and counts option votes, so it cannot use a direct scope, a named
// target, or a typed answer.
func assertPollShape(in QuestionInput) error {
	if in.ResolutionPolicy != ResolveAll {
		return nil
	}
	if in.ResponderScope == ScopeDirect || in.TargetUserID != "" || in.TextInput != nil {
		return invalidRequest("A poll (`ResolutionPolicy: \"all\"`) asks the whole room with options only; it cannot use `ResponderScope: \"direct\"`, `TargetUserID`, or `TextInput`.")
	}
	return nil
}

// Get fetches a Question's current state.
func (s *QuestionsService) Get(ctx context.Context, questionID string) (*Question, error) {
	path, err := pathf("/api/agent/questions/", questionID)
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return nil, err
	}
	return decodeQuestion(raw)
}

// Wait is one long poll for the answer; it returns the (possibly still
// pending) Question. timeoutSeconds is how long the server holds the request
// (0 to 30); nil uses the default of 20. It makes one request and does not
// retry: use WaitForAnswer for a loop.
func (s *QuestionsService) Wait(ctx context.Context, questionID string, timeoutSeconds *int) (*Question, error) {
	raw, err := s.wait(ctx, questionID, timeoutSeconds)
	if err != nil {
		return nil, err
	}
	return decodeQuestion(raw)
}

func (s *QuestionsService) wait(ctx context.Context, questionID string, timeoutSeconds *int) ([]byte, error) {
	path, err := pathf("/api/agent/questions/", questionID, "/wait")
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if timeoutSeconds != nil {
		q.Set("timeout", strconv.Itoa(*timeoutSeconds))
	}
	return s.c.call(ctx, request{method: http.MethodGet, path: path, query: q, timeout: holdTimeout(timeoutSeconds)})
}

var questionStates = map[string]bool{QuestionPending: true, QuestionAnswered: true, QuestionExpired: true, QuestionCancelled: true}

func validateQuestionWait(raw []byte, questionID string) (*Question, error) {
	fields, ok := decodeMap(raw)
	state, _ := rawString(fields, "state")
	id, _ := rawString(fields, "id")
	if !ok || !sameID(id, questionID) || !questionStates[state] {
		return nil, invalidWaitResponse("question", questionID, fields, "state")
	}
	return decodeQuestion(raw)
}

// WaitForAnswer blocks until the human answers (or the question expires or is
// cancelled), looping Wait under the hood. It returns the resolved Question:
// inspect State and Answer to branch. A poll returns once it closes; its
// Answer is the leading option, or nil on a tie, and Results holds the tally.
//
// Polls start at least 2.1 s apart. A response that is not this Question in a
// known state fails with CodeInvalidResponse. See WaitOptions for retries and
// the point at which the wait gives up with CodeUnavailable.
func (s *QuestionsService) WaitForAnswer(ctx context.Context, questionID string, opts WaitOptions) (*Question, error) {
	if err := requireNonEmpty(questionID, "questionID"); err != nil {
		return nil, err
	}
	return pollUntilSettled(ctx, s.c.clk, pollConfig[*Question]{
		poll:        func(ctx context.Context) ([]byte, error) { return s.wait(ctx, questionID, opts.TimeoutSeconds) },
		validate:    func(raw []byte) (*Question, error) { return validateQuestionWait(raw, questionID) },
		settled:     func(q *Question) bool { return q.State != QuestionPending },
		expiresAt:   func(q *Question) string { return deref(q.ExpiresAt) },
		what:        "question " + questionID,
		minInterval: minPollInterval,
		onRetry:     opts.OnRetry,
	})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// QuestionListInput filters QuestionsService.List.
type QuestionListInput struct {
	// State filters by state ("pending", "answered", "expired", "cancelled"),
	// or "all" for every state. Empty returns the recent window across states.
	State string
}

// List returns the asker's Questions, optionally filtered by state.
func (s *QuestionsService) List(ctx context.Context, in QuestionListInput) ([]Question, error) {
	q := url.Values{}
	setIf(q, "state", in.State)
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: "/api/agent/questions", query: q})
	if err != nil {
		return nil, err
	}
	var res struct {
		Questions []Question `json:"questions"`
	}
	if err := decodeObject(raw, &res); err != nil {
		return nil, err
	}
	return res.Questions, nil
}

// Cancel withdraws a still-pending Question (409 if it already resolved).
func (s *QuestionsService) Cancel(ctx context.Context, questionID string) (*Question, error) {
	path, err := pathf("/api/agent/questions/", questionID, "/cancel")
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodPost, path: path, body: struct{}{}})
	if err != nil {
		return nil, err
	}
	return decodeQuestion(raw)
}
