package pingroom

import (
	"context"
	"strings"
	"testing"
	"time"
)

// --- questions ------------------------------------------------------------------------

func TestQuestionsAskPostsThePromptAndOptionsToTheRoomQuestionsPath(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"id": "q1", "kind": "question", "prompt": "Deploy?", "state": "pending", "options": []any{}, "answer": nil}}))
	q, err := c.Questions.Ask(context.Background(), "ab12", QuestionInput{
		Prompt: "Deploy?", Options: QuestionOptions("ship", "hold"), ResponderScope: ScopeRoom, TTLSeconds: 600, CorrelationID: "d-1",
		AttachmentIDs: []string{"att_1", "att_2", "att_3", "att_4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if q.ID != "q1" || q.State != QuestionPending {
		t.Fatalf("question = %+v", q)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.URI != "/api/agent/rooms/ab12/questions" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	// Options carrying only a value go out as bare strings, as the TypeScript SDK sends them.
	sameJSON(t, r.Body, `{"prompt":"Deploy?","options":["ship","hold"],"responder_scope":"room","ttl":600,"correlation_id":"d-1","attachment_ids":["att_1","att_2","att_3","att_4"]}`)
}

func TestQuestionOptionsMarshalAsBareStringsOrObjects(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"id": "q1", "state": "pending"}}))
	_, err := c.Questions.Ask(context.Background(), "ab12", QuestionInput{
		Prompt: "Which?",
		Options: []QuestionOption{
			{Value: "a"},
			{Value: "b", Label: "Bee", Style: "primary"},
			{Value: "c", Primary: Bool(false), Destructive: Bool(true)},
		},
		TextInput:        &QuestionTextInput{Placeholder: "why", MaxLength: Int(40)},
		Context:          "build 42",
		TargetUserID:     "0197c3a0-0000-7000-8000-000000000001",
		ResolutionPolicy: ResolveFirst,
		ReplyTo:          "r1",
		Data:             map[string]any{"k": "v"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"prompt":"Which?","context":"build 42","options":["a",{"value":"b","label":"Bee","style":"primary"},{"value":"c","primary":false,"destructive":true}],"text_input":{"placeholder":"why","max_length":40},"resolution_policy":"first","target_user_id":"0197c3a0-0000-7000-8000-000000000001","reply_to":"r1","data":{"k":"v"}}`)
}

func TestAPollCannotBeDirectTargetedOrTakeTypedAnswers(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"id": "q1", "state": "pending"}}))
	ctx := context.Background()
	for _, in := range []QuestionInput{
		{Prompt: "x", ResolutionPolicy: ResolveAll, ResponderScope: ScopeDirect},
		{Prompt: "x", ResolutionPolicy: ResolveAll, TargetUserID: "0197c3a0-0000-7000-8000-000000000001"},
		{Prompt: "x", ResolutionPolicy: ResolveAll, TextInput: &QuestionTextInput{}},
	} {
		_, err := c.Questions.Ask(ctx, "ab12", in)
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused poll made a request")
	}
	if _, err := c.Questions.Ask(ctx, "ab12", QuestionInput{Prompt: "x", Options: QuestionOptions("a", "b"), ResolutionPolicy: ResolveAll, ResponderScope: ScopeRoom}); err != nil {
		t.Fatal(err)
	}
	_, err := c.Questions.Ask(ctx, "ab12", QuestionInput{Prompt: " "})
	wantCode(t, err, CodeInvalidRequest, 0)
}

func TestQuestionsListUnwrapsAndSendsTheStateFilter(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"questions": []any{map[string]any{"id": "q1", "kind": "question", "state": "answered"}}}}))
	list, err := c.Questions.List(context.Background(), QuestionListInput{State: "answered"})
	if err != nil || len(list) != 1 || list[0].ID != "q1" {
		t.Fatalf("%v, %v", list, err)
	}
	r := ft.only(t)
	if r.Path != "/api/agent/questions" || r.Query.Get("state") != "answered" {
		t.Fatalf("URI = %q", r.URI)
	}
	if _, err := c.Questions.List(context.Background(), QuestionListInput{}); err != nil {
		t.Fatal(err)
	}
	if len(ft.all()[1].Query) != 0 {
		t.Fatal("no state filter, no query")
	}
	c2, _ := newTestClient(t, always(reply{JSON: map[string]any{}}))
	if list, err := c2.Questions.List(context.Background(), QuestionListInput{}); err != nil || len(list) != 0 {
		t.Fatalf("%v, %v", list, err)
	}
}

func TestQuestionsGetCancelAndWaitUseTheirRoutes(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"id": "q1", "kind": "question", "state": "cancelled"}}))
	ctx := context.Background()
	if _, err := c.Questions.Get(ctx, "q1"); err != nil {
		t.Fatal(err)
	}
	q, err := c.Questions.Cancel(ctx, "q1")
	if err != nil || q.State != QuestionCancelled {
		t.Fatalf("%v, %v", q, err)
	}
	if _, err := c.Questions.Wait(ctx, "q1", Int(4)); err != nil {
		t.Fatal(err)
	}
	calls := ft.all()
	if calls[0].Method != "GET" || calls[0].URI != "/api/agent/questions/q1" {
		t.Fatalf("get = %s %s", calls[0].Method, calls[0].URI)
	}
	if calls[1].Method != "POST" || calls[1].URI != "/api/agent/questions/q1/cancel" {
		t.Fatalf("cancel = %s %s", calls[1].Method, calls[1].URI)
	}
	sameJSON(t, calls[1].Body, `{}`)
	if calls[2].URI != "/api/agent/questions/q1/wait?timeout=4" {
		t.Fatalf("wait = %s", calls[2].URI)
	}
}

func TestQuestionAnswerAndPollResultsDecode(t *testing.T) {
	c, _ := newTestClient(t, always(reply{JSON: map[string]any{
		"id": "q1", "kind": "question", "prompt": "Ship?", "state": "answered", "resolution_policy": "all", "responder_scope": "room",
		"options": []any{map[string]any{"value": "ship", "label": "Ship", "primary": true}},
		"answer":  map[string]any{"value": "ship", "label": "Ship", "text": nil, "responder": nil, "answered_at": "now"},
		"results": map[string]any{
			"audience_count": 3, "response_count": 2,
			"options":   []any{map[string]any{"value": "ship", "label": "Ship", "count": 2}},
			"responses": []any{map[string]any{"value": "ship", "label": "Ship", "responder": map[string]any{"id": nil, "display_name": nil, "profile_image_url": nil, "emoji": nil, "color": nil}, "answered_at": "now"}},
			"viewer":    nil,
		},
		"text_input": map[string]any{"placeholder": nil, "max_length": 60},
		"asker":      map[string]any{"type": "agent", "id": "a1", "handle": "agt", "display_name": "CI", "avatar_url": nil},
		"room":       map[string]any{"code": "AB12", "name": "Ops", "icon": nil, "color": nil},
		"data":       map[string]any{"k": 1},
	}}))
	q, err := c.Questions.Get(context.Background(), "q1")
	if err != nil {
		t.Fatal(err)
	}
	if *q.Answer.Value != "ship" || q.Results.ResponseCount != 2 || q.Results.Options[0].Count != 2 || q.Results.Responses[0].Responder.ID != nil {
		t.Fatalf("question = %+v", q)
	}
	if !q.Options[0].Primary || q.TextInput.MaxLength != 60 || q.Asker.Type != "agent" || q.Room.Code != "AB12" || string(q.Data) != `{"k":1}` {
		t.Fatalf("question = %+v", q)
	}
}

// --- approvals ---------------------------------------------------------------------------

func TestApprovalsRequestPostsAndGetWaitReadTheApproval(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{
		"id": "appr-1", "status": "pending", "question": "Ship it?", "title": nil, "options": []string{"approve", "deny"}, "decision": nil,
		"decided_at": nil, "expires_at": "2026-11-11T10:00:00Z", "correlation_id": nil, "data": nil, "room_code": "AB12",
	}}))
	ctx := context.Background()
	a, err := c.Approvals.Request(ctx, "AB12", ApprovalInput{Question: "Ship it?", Title: "Release", Options: []string{"approve", "deny"}, CorrelationID: "rel-1", Data: map[string]any{"v": 2}, TTLSeconds: 900, IdempotencyKey: "a-1"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "appr-1" || a.Status != ApprovalPending || *a.RoomCode != "AB12" {
		t.Fatalf("approval = %+v", a)
	}
	if _, err := c.Approvals.Get(ctx, "appr-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Approvals.Wait(ctx, "appr-1", Int(0)); err != nil {
		t.Fatal(err)
	}
	calls := ft.all()
	if calls[0].Method != "POST" || calls[0].URI != "/api/agent/rooms/AB12/approvals" || calls[0].Header.Get("Idempotency-Key") != "a-1" {
		t.Fatalf("request = %s %s %v", calls[0].Method, calls[0].URI, calls[0].Header)
	}
	sameJSON(t, calls[0].Body, `{"question":"Ship it?","title":"Release","options":["approve","deny"],"correlation_id":"rel-1","data":{"v":2},"ttl":900}`)
	if calls[1].URI != "/api/agent/approvals/appr-1" || calls[2].URI != "/api/agent/approvals/appr-1/wait?timeout=0" {
		t.Fatalf("URIs = %q, %q", calls[1].URI, calls[2].URI)
	}
	_, err = c.Approvals.Request(ctx, "AB12", ApprovalInput{Question: "  "})
	wantCode(t, err, CodeInvalidRequest, 0)
}

// --- handoffs ----------------------------------------------------------------------------

func TestHandoffsRequestAckPostsADirectAckHandoffWithTheIdempotencyKeyHeader(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"id": "h1", "kind": "ack", "prompt": "Ack me", "state": "open", "delivery_state": "enqueued"}}))
	h, err := c.Handoffs.RequestAck(context.Background(), HandoffInput{
		Prompt: "Ack me", ExpiresInSeconds: 600, CorrelationID: "deploy-1", Data: map[string]any{"commit": "abc"}, IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if h.ID != "h1" || h.Kind != HandoffAck || *h.DeliveryState != "enqueued" {
		t.Fatalf("handoff = %+v", h)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.URI != "/api/agent/handoffs" || r.Header.Get("Idempotency-Key") != "idem-1" {
		t.Fatalf("request = %s %s %v", r.Method, r.URI, r.Header)
	}
	sameJSON(t, r.Body, `{"kind":"ack","prompt":"Ack me","audience":{"type":"direct","user_id":"me"},"expires_in":600,"correlation_id":"deploy-1","data":{"commit":"abc"}}`)
}

func TestHandoffsSendNoKeyWhenOmittedAndHonourAnExplicitTarget(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"id": "h2", "kind": "ack", "state": "open"}}))
	if _, err := c.Handoffs.RequestAck(context.Background(), HandoffInput{Prompt: "hi", Target: "user-uuid-9", Urgency: "passive", ReplyTo: "r1"}); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if hasHeader(r.Header, "Idempotency-Key") {
		t.Fatal("no key was given")
	}
	sameJSON(t, r.Body, `{"kind":"ack","prompt":"hi","audience":{"type":"direct","user_id":"user-uuid-9"},"urgency":"passive","reply_to":"r1"}`)
}

func TestHandoffsAskNormalizesOptionsAndRequiresTwoToFour(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"id": "h3", "kind": "question", "prompt": "Ship?", "state": "pending", "options": []any{}}}))
	ctx := context.Background()
	h, err := c.Handoffs.Ask(ctx, AskInput{HandoffInput: HandoffInput{Prompt: "Ship?"}, Options: []HandoffOption{{Value: "deploy", Label: "deploy"}, {Value: "hold", Style: "danger"}}})
	if err != nil || h.Kind != HandoffQuestion {
		t.Fatalf("%v, %v", h, err)
	}
	sameJSON(t, ft.only(t).Body, `{"kind":"question","prompt":"Ship?","audience":{"type":"direct","user_id":"me"},"options":[{"value":"deploy","label":"deploy"},{"value":"hold","style":"danger"}]}`)

	n := len(ft.all())
	for _, opts := range [][]HandoffOption{nil, HandoffOptions("only-one"), HandoffOptions("one", "two", "three", "four", "five")} {
		_, err := c.Handoffs.Ask(ctx, AskInput{HandoffInput: HandoffInput{Prompt: "x"}, Options: opts})
		e := wantCode(t, err, CodeInvalidRequest, 0)
		if !strings.Contains(e.Message, "between 2 and 4") {
			t.Fatalf("message = %q", e.Message)
		}
	}
	if len(ft.all()) != n {
		t.Fatal("a refused option count made a request")
	}
}

func TestHandoffsListUnwrapsAndGetReadsOne(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"handoffs": []any{map[string]any{"id": "h5", "kind": "ack", "state": "open"}}}}))
	list, err := c.Handoffs.List(context.Background(), HandoffListInput{State: "all"})
	if err != nil || len(list) != 1 || list[0].ID != "h5" {
		t.Fatalf("%v, %v", list, err)
	}
	if r := ft.only(t); r.Path != "/api/agent/handoffs" || r.Query.Get("state") != "all" {
		t.Fatalf("URI = %q", r.URI)
	}
	c2, ft2 := newTestClient(t, always(reply{JSON: map[string]any{"id": "h5", "kind": "ack", "state": "acked", "acked_by": map[string]any{"id": nil, "display_name": "Sam"}, "acked_at": "now", "activation_completed": true}}))
	h, err := c2.Handoffs.Get(context.Background(), "h5")
	if err != nil || *h.AckedBy.DisplayName != "Sam" || !h.ActivationCompleted {
		t.Fatalf("%+v, %v", h, err)
	}
	if ft2.only(t).URI != "/api/agent/handoffs/h5" {
		t.Fatal("wrong get URI")
	}
}

func TestHandoffsSurfaceAnIdempotencyConflictAsATypedError(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 409, JSON: map[string]any{"code": "idempotency_conflict", "message": "reused key"}}))
	_, err := c.Handoffs.RequestAck(context.Background(), HandoffInput{Prompt: "hi", IdempotencyKey: "dup"})
	wantCode(t, err, CodeIdempotencyConflict, 409)
}

func TestHandoffWaitLoopSpacesImmediatePollsSoZeroTimeoutCannotBurnTheThrottle(t *testing.T) {
	fc := newFakeClock()
	ctx, cancel := context.WithCancel(context.Background())
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"id": "h-1", "kind": "ack", "state": "open"}}), withClock(fc))
	fc.at(1500*time.Millisecond, cancel)
	_, err := c.Handoffs.WaitForResult(ctx, "h-1", WaitOptions{TimeoutSeconds: Int(0)})
	if err == nil || len(ft.all()) != 1 {
		t.Fatalf("err = %v, requests = %d", err, len(ft.all()))
	}
}
