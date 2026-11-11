package pingroom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// ApprovalsService asks the human the agent acts for to decide between two
// options and waits for the answer. Get it from Client.Approvals.
type ApprovalsService struct{ c *core }

// Approval statuses. A human answer has status "decided"; inspect Decision for
// the chosen option ("approved" and "denied" are never sent).
const (
	ApprovalPending   = "pending"
	ApprovalDecided   = "decided"
	ApprovalExpired   = "expired"
	ApprovalCancelled = "cancelled"
)

// ApprovalInput is a decision to ask for.
type ApprovalInput struct {
	// Question is what the human decides (required, at most 500 characters).
	Question string `json:"question"`
	// Title is an optional title (at most 40 characters).
	Title string `json:"title,omitempty"`
	// Options are 2 or more option labels (at most 40 characters each, distinct).
	Options       []string `json:"options,omitempty"`
	CorrelationID string   `json:"correlation_id,omitempty"`
	// Data is structured data (see PingInput.Data); it cannot carry buttons.
	Data any `json:"data,omitempty"`
	// TTLSeconds is the seconds until expiry; zero uses the server default.
	TTLSeconds int `json:"ttl,omitempty"`
	// IdempotencyKey is sent as the Idempotency-Key header, never in the body.
	// Reuse the same key when retrying after a timeout or network error: the
	// server replays the first result instead of asking the human a second time.
	IdempotencyKey string `json:"-"`
}

// Approval is the wire shape of an approval request.
type Approval struct {
	ID string `json:"id"`
	// Status is one of the Approval* constants.
	Status   string   `json:"status"`
	Question string   `json:"question"`
	Title    *string  `json:"title"`
	Options  []string `json:"options"`
	// Decision is the chosen option once Status is "decided".
	Decision      *string `json:"decision"`
	DecidedAt     *string `json:"decided_at"`
	ExpiresAt     *string `json:"expires_at"`
	CorrelationID *string `json:"correlation_id"`
	// Data is the structured data (JSON null or absent when none).
	Data json.RawMessage `json:"data"`
	// RoomCode is nil when the approval's room no longer exists.
	RoomCode *string `json:"room_code"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (a *Approval) UnmarshalJSON(b []byte) error {
	type plain Approval
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*a = Approval(p)
	a.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Request asks the human you act for to decide, and returns the pending
// approval. Retrying with the same IdempotencyKey is safe.
func (s *ApprovalsService) Request(ctx context.Context, inviteCode string, in ApprovalInput) (*Approval, error) {
	if err := requireNonEmpty(in.Question, "Question"); err != nil {
		return nil, err
	}
	if err := assertDataWithoutActions(in.Data, "An approval"); err != nil {
		return nil, err
	}
	headers, err := idempotencyHeader(in.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/approvals")
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodPost, path: path, body: in, headers: headers})
	if err != nil {
		return nil, err
	}
	return decodeApproval(raw)
}

func decodeApproval(raw []byte) (*Approval, error) {
	var a Approval
	if err := decodeObject(raw, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// Get fetches an approval's current state.
func (s *ApprovalsService) Get(ctx context.Context, approvalID string) (*Approval, error) {
	path, err := pathf("/api/agent/approvals/", approvalID)
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return nil, err
	}
	return decodeApproval(raw)
}

// Wait is one long poll for the decision; it returns the (possibly still
// pending) approval. timeoutSeconds is how long the server holds the request
// (0 to 30); nil uses the default of 20. It makes one request and does not
// retry: use WaitForDecision for a loop.
func (s *ApprovalsService) Wait(ctx context.Context, approvalID string, timeoutSeconds *int) (*Approval, error) {
	raw, err := s.wait(ctx, approvalID, timeoutSeconds)
	if err != nil {
		return nil, err
	}
	return decodeApproval(raw)
}

func (s *ApprovalsService) wait(ctx context.Context, approvalID string, timeoutSeconds *int) ([]byte, error) {
	path, err := pathf("/api/agent/approvals/", approvalID, "/wait")
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if timeoutSeconds != nil {
		q.Set("timeout", strconv.Itoa(*timeoutSeconds))
	}
	return s.c.call(ctx, request{method: http.MethodGet, path: path, query: q, timeout: holdTimeout(timeoutSeconds)})
}

var approvalStatuses = map[string]bool{ApprovalPending: true, ApprovalDecided: true, ApprovalExpired: true, ApprovalCancelled: true}

// validateApprovalWait trusts a wait answer as an outcome only when it is the
// approval that was asked about, in a known status. A captive portal's HTML,
// {}, or another approval must not read as "decided".
func validateApprovalWait(raw []byte, approvalID string) (*Approval, error) {
	fields, ok := decodeMap(raw)
	id, _ := rawString(fields, "id")
	status, _ := rawString(fields, "status")
	decision, _ := rawString(fields, "decision")
	valid := ok && sameID(id, approvalID) && approvalStatuses[status] &&
		rawNullableString(fields, "decided_at") &&
		// A gate acts on the decision: a decided approval without one, or a
		// pending one already stamped decided, is not an outcome it can act on.
		!(status == ApprovalDecided && trimmedEmpty(decision)) &&
		!(status == ApprovalPending && !rawIsNull(fields, "decided_at"))
	if !valid {
		return nil, invalidWaitResponse("approval", approvalID, fields, "status")
	}
	return decodeApproval(raw)
}

// WaitForDecision blocks until the human decides (or the request expires or is
// cancelled), looping Wait under the hood, with polls started at least 2.1 s
// apart. A response that is not this approval in a known status fails with
// CodeInvalidResponse. See WaitOptions for retries and the point at which the
// wait gives up with CodeUnavailable.
func (s *ApprovalsService) WaitForDecision(ctx context.Context, approvalID string, opts WaitOptions) (*Approval, error) {
	if err := requireNonEmpty(approvalID, "approvalID"); err != nil {
		return nil, err
	}
	return pollUntilSettled(ctx, s.c.clk, pollConfig[*Approval]{
		poll:        func(ctx context.Context) ([]byte, error) { return s.wait(ctx, approvalID, opts.TimeoutSeconds) },
		validate:    func(raw []byte) (*Approval, error) { return validateApprovalWait(raw, approvalID) },
		settled:     func(a *Approval) bool { return a.Status != ApprovalPending },
		expiresAt:   func(a *Approval) string { return deref(a.ExpiresAt) },
		what:        "approval " + approvalID,
		minInterval: minPollInterval,
		onRetry:     opts.OnRetry,
	})
}
