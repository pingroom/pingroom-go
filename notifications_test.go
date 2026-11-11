package pingroom

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const replacePath = "/api/agent/rooms/ab12/notifications/n1"

var replaceReply = map[string]any{
	"id": "n1", "message": "Build 41: green", "action_number": nil, "action_icon": nil, "trigger_source": "manual",
	"created_at": "now", "edited_at": "2026-11-11T12:00:00.000000Z",
}

func TestNotificationsListSendsItsFiltersAndAddsTheRoomCode(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{
		"current_page": 1, "per_page": 5, "total": 2, "last_page": 1, "next_page_url": nil, "prev_page_url": nil,
		"data": []any{
			map[string]any{"id": "n1", "message": "a", "tags": []string{"deploy"}, "room": map[string]any{"id": "r1", "name": "Ops", "invite_code": "AB12CD", "icon": nil, "color": "#e33122"}},
			map[string]any{"id": "n2", "message": "b", "room": map[string]any{"id": "r2", "code": "ZZ99", "invite_code": "ZZ99", "name": "X"}},
			map[string]any{"id": "n3", "message": "c"},
		},
	}}))
	page, err := c.Notifications.List(context.Background(), ListNotificationsInput{
		Type: "received", RoomID: "0197c3a0-0000-7000-8000-000000000001", Tag: "deploy", Date: "2026-11-11", Limit: 5, Page: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Method != "GET" || r.Path != "/api/agent/notifications" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	want := map[string]string{"type": "received", "room_id": "0197c3a0-0000-7000-8000-000000000001", "tag": "deploy", "date": "2026-11-11", "limit": "5", "page": "2"}
	for k, v := range want {
		if r.Query.Get(k) != v {
			t.Errorf("query %s = %q, want %q", k, r.Query.Get(k), v)
		}
	}
	if len(r.Query) != len(want) {
		t.Errorf("query = %v", r.Query)
	}
	if page.Total != 2 || len(page.Data) != 3 || page.NextPageURL != nil {
		t.Fatalf("page = %+v", page)
	}
	if got := page.Data[0].Room.Code; got != "AB12CD" {
		t.Fatalf("room code = %q: the list route's invite_code must fill code", got)
	}
	if page.Data[1].Room.Code != "ZZ99" || page.Data[2].Room != nil {
		t.Fatalf("rooms = %+v / %+v", page.Data[1].Room, page.Data[2].Room)
	}
	if page.Data[0].Tags[0] != "deploy" || !strings.Contains(string(page.Data[0].Raw), `"invite_code":"AB12CD"`) {
		t.Fatalf("entry = %+v", page.Data[0])
	}
}

func TestNotificationsListLeavesTheQueryAloneWithoutFilters(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"data": []any{}}}))
	if _, err := c.Notifications.List(context.Background(), ListNotificationsInput{Type: "sent"}); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if len(r.Query) != 1 || r.Query.Get("type") != "sent" {
		t.Fatalf("query = %v", r.Query)
	}
	// The deprecated page size is sent as limit when limit is absent.
	if _, err := c.Notifications.List(context.Background(), ListNotificationsInput{NotificationsPerPage: 7}); err != nil {
		t.Fatal(err)
	}
	if got := ft.all()[1].Query.Get("limit"); got != "7" {
		t.Fatalf("limit = %q", got)
	}
	if _, err := c.Notifications.List(context.Background(), ListNotificationsInput{Limit: 3, NotificationsPerPage: 7}); err != nil {
		t.Fatal(err)
	}
	if got := ft.all()[2].Query.Get("limit"); got != "3" {
		t.Fatalf("limit = %q", got)
	}
}

func TestNotificationsListChecksTheTagLikeTheServer(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"data": []any{}}}))
	ctx := context.Background()
	// The server lowercases the filter, so a padded, mixed-case tag is accepted.
	if _, err := c.Notifications.List(ctx, ListNotificationsInput{Tag: " Deploy "}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Notifications.List(ctx, ListNotificationsInput{Tag: "bad tag"}); err == nil {
		t.Fatal("a tag that cannot exist must be refused")
	} else {
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	if len(ft.all()) != 1 {
		t.Fatalf("requests = %d", len(ft.all()))
	}
}

func TestNotificationsGetEncodesTheIDAndReadsTheAckState(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{
		"id": "n/1 ?", "message": "Please acknowledge", "action_number": nil, "action_icon": nil, "trigger_source": "webhook",
		"created_at": "now", "edited_at": nil, "withdrawn_at": "2026-11-11T12:00:00.000000Z", "is_urgent": true, "requires_ack": true, "type": "received",
		"action_state": map[string]any{"status": "open", "requires_ack": true, "acked_by": nil, "acked_at": nil, "expires_at": nil, "mode": "all", "confirmed_count": 1, "required_count": 3},
	}}))
	n, err := c.Notifications.Get(context.Background(), "n/1 ?")
	if err != nil {
		t.Fatal(err)
	}
	if got := ft.only(t).URI; got != "/api/agent/notifications/n%2F1%20%3F" {
		t.Fatalf("URI = %q", got)
	}
	if *n.ActionState.Status != "open" || n.ActionState.Mode != AckAll || *n.ActionState.RequiredCount != 3 || n.EditedAt != nil || *n.WithdrawnAt == "" || !*n.IsUrgent {
		t.Fatalf("notification = %+v", n)
	}
	if _, err := c.Notifications.Get(context.Background(), " "); err == nil {
		t.Fatal("an empty id must be refused")
	}
}

func TestWaitForAcknowledgementSendsTheTimeoutAndReturnsTheTerminalState(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{
		"id": "n/1", "action_state": map[string]any{
			"status": "acked", "requires_ack": true, "acked_by": map[string]any{"id": "u1", "name": "Sam", "profile_image": nil}, "acked_at": "now", "expires_at": nil,
		},
	}}))
	res, err := c.Notifications.WaitForAcknowledgement(context.Background(), "n/1", WaitForAcknowledgementInput{TimeoutSeconds: Int(7)})
	if err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Path != "/api/agent/notifications/n/1/ack/wait" || r.URI != "/api/agent/notifications/n%2F1/ack/wait?timeout=7" {
		t.Fatalf("URI = %q", r.URI)
	}
	if *res.ActionState.Status != "acked" || *res.ActionState.AckedBy.Name != "Sam" {
		t.Fatalf("result = %+v", res)
	}
}

func TestWaitAndTheHoldTimeout(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{
		"notifications": []any{map[string]any{"id": "n2", "message": "yo", "created_at": "now"}}, "cursor": "cur2",
	}}))
	res, err := c.Notifications.Wait(context.Background(), WaitInput{After: "cur1", TimeoutSeconds: Int(5), Limit: 10, Tag: "billing"})
	if err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Path != "/api/agent/notifications/wait" || r.Query.Get("after") != "cur1" || r.Query.Get("timeout") != "5" || r.Query.Get("limit") != "10" || r.Query.Get("tag") != "billing" {
		t.Fatalf("URI = %q", r.URI)
	}
	if res.Cursor != "cur2" || res.Notifications[0].ID != "n2" {
		t.Fatalf("result = %+v", res)
	}
	// A zero hold is a real value and is sent.
	if _, err := c.Notifications.Wait(context.Background(), WaitInput{TimeoutSeconds: Int(0)}); err != nil {
		t.Fatal(err)
	}
	if q := ft.all()[1].Query; q.Get("timeout") != "0" || len(q) != 1 {
		t.Fatalf("query = %v", q)
	}
	if _, err := c.Notifications.Wait(context.Background(), WaitInput{Tag: "bad tag"}); err == nil {
		t.Fatal("a bad tag must be refused")
	}
	// A long poll's deadline is its hold time plus ten seconds.
	if got := holdTimeout(Int(5)); got.Seconds() != 15 {
		t.Fatalf("holdTimeout(5) = %v", got)
	}
	if got := holdTimeout(nil); got.Seconds() != 30 {
		t.Fatalf("holdTimeout(nil) = %v", got)
	}
	if got := holdTimeout(Int(0)); got.Seconds() != 10 {
		t.Fatalf("holdTimeout(0) = %v", got)
	}
}

func TestReplacePutsTheNewTextAndReturnsThePingWithEditedAt(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: replaceReply}))
	res, err := c.Notifications.Replace(context.Background(), "ab12", "n1", ReplaceInput{Message: "Build 41: green"})
	if err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Method != "PUT" || r.URI != replacePath {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	if res.ID != "n1" || *res.EditedAt != "2026-11-11T12:00:00.000000Z" {
		t.Fatalf("result = %+v", res)
	}
	// Title and data were omitted, so they are not on the wire: the server keeps them.
	sameJSON(t, r.Body, `{"message":"Build 41: green"}`)
	if hasHeader(r.Header, "Idempotency-Key") {
		t.Fatal("a replacement has no idempotency key")
	}
}

func TestReplaceSendsTitleAndDataAsGivenAndNullClearsThem(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: replaceReply}))
	ctx := context.Background()
	inputs := []ReplaceInput{
		{Message: "m", Title: Some("Deploy"), Data: Some[any](map[string]any{"build": 41})},
		{Message: "m", Title: Null[string](), Data: Null[any]()},
		{Message: "m", Title: Some("")},
		{Message: "m", Data: Some[any](map[string]any{})},
	}
	for _, in := range inputs {
		if _, err := c.Notifications.Replace(ctx, "ab12", "n1", in); err != nil {
			t.Fatal(err)
		}
	}
	calls := ft.all()
	sameJSON(t, calls[0].Body, `{"message":"m","title":"Deploy","data":{"build":41}}`)
	sameJSON(t, calls[1].Body, `{"message":"m","title":null,"data":null}`)
	sameJSON(t, calls[2].Body, `{"message":"m","title":""}`)
	sameJSON(t, calls[3].Body, `{"message":"m","data":{}}`)
}

func TestReplaceAndWithdrawEncodeBothSegmentsAndRefuseEmptyOnes(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: replaceReply}))
	ctx := context.Background()
	if _, err := c.Notifications.Replace(ctx, "ab 12", "n/1", ReplaceInput{Message: "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Notifications.Withdraw(ctx, "ab 12", "n/1"); err != nil {
		t.Fatal(err)
	}
	calls := ft.all()
	if calls[0].URI != "/api/agent/rooms/ab%2012/notifications/n%2F1" || calls[1].URI != "/api/agent/rooms/ab%2012/notifications/n%2F1/withdraw" {
		t.Fatalf("URIs = %q, %q", calls[0].URI, calls[1].URI)
	}
	for _, bad := range []func() error{
		func() error { _, err := c.Notifications.Replace(ctx, "", "n1", ReplaceInput{Message: "m"}); return err },
		func() error {
			_, err := c.Notifications.Replace(ctx, "ab12", " ", ReplaceInput{Message: "m"})
			return err
		},
		func() error {
			_, err := c.Notifications.Replace(ctx, "ab12", "n1", ReplaceInput{Message: ""})
			return err
		},
		func() error { _, err := c.Notifications.Replace(ctx, "ab12", "n1", ReplaceInput{}); return err },
		func() error { _, err := c.Notifications.Withdraw(ctx, "", "n1"); return err },
		func() error { _, err := c.Notifications.Withdraw(ctx, "ab12", " "); return err },
	} {
		wantCode(t, bad(), CodeInvalidRequest, 0)
	}
	if len(ft.all()) != 2 {
		t.Fatalf("requests = %d", len(ft.all()))
	}
}

func TestReplaceChecksLengthAndDataLikeASend(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: replaceReply}))
	ctx := context.Background()
	_, err := c.Notifications.Replace(ctx, "ab12", "n1", ReplaceInput{Message: strings.Repeat("m", 161)})
	wantCode(t, err, CodeInvalidRequest, 0)
	_, err = c.Notifications.Replace(ctx, "ab12", "n1", ReplaceInput{Message: "m", Title: Some(strings.Repeat("t", 41))})
	wantCode(t, err, CodeInvalidRequest, 0)
	_, err = c.Notifications.Replace(ctx, "ab12", "n1", ReplaceInput{Message: "m", Data: Some[any]([]int{1})})
	wantCode(t, err, CodeInvalidData, 0)
	if len(ft.all()) != 0 {
		t.Fatal("a refused input made a request")
	}
}

func TestWithdrawPostsAnEmptyObjectToTheWithdrawRoute(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{
		"id": "n1", "message": "Deploy started", "created_at": "now", "edited_at": nil, "withdrawn_at": "2026-11-11T12:00:00.000000Z",
	}}))
	res, err := c.Notifications.Withdraw(context.Background(), "ab12", "n1")
	if err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.URI != replacePath+"/withdraw" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	sameJSON(t, r.Body, `{}`)
	if hasHeader(r.Header, "Idempotency-Key") {
		t.Fatal("withdrawing twice is a no-op by itself: no key")
	}
	// The text stays: the Ping is still in the room's history.
	if res.Message != "Deploy started" || *res.WithdrawnAt != "2026-11-11T12:00:00.000000Z" {
		t.Fatalf("result = %+v", res)
	}
}

func TestEveryReplaceAndWithdrawRefusalSurfacesItsStatusAndCode(t *testing.T) {
	replaceRefusals := []struct {
		status int
		code   string
	}{
		{404, "notification_not_found"}, {403, "not_ping_owner"}, {422, "unsupported_room"}, {422, "unsupported_question"},
		{422, "unsupported_handoff"}, {422, "unsupported_live_status"}, {422, "unsupported_claim"}, {422, "unsupported_ack"},
		{422, "unsupported_checklist"}, {422, "unsupported_source"}, {422, "unsupported_actions"},
		{409, "replace_window_closed"}, {409, "replace_limit_reached"}, {409, "ping_withdrawn"},
	}
	var codes []string
	for _, r := range replaceRefusals {
		codes = append(codes, r.code)
	}
	if strings.Join(codes, ",") != strings.Join(ReplaceErrorCodes(), ",") {
		t.Fatalf("ReplaceErrorCodes = %v", ReplaceErrorCodes())
	}
	for _, r := range replaceRefusals {
		c, _ := newTestClient(t, always(reply{Status: r.status, JSON: map[string]any{"code": r.code, "message": "refused: " + r.code}}))
		_, err := c.Notifications.Replace(context.Background(), "ab12", "n1", ReplaceInput{Message: "m"})
		wantCode(t, err, r.code, r.status)
	}

	withdrawRefusals := append(append([]struct {
		status int
		code   string
	}{}, replaceRefusals[:10]...), struct {
		status int
		code   string
	}{409, "withdraw_window_closed"})
	codes = nil
	for _, r := range withdrawRefusals {
		codes = append(codes, r.code)
	}
	if strings.Join(codes, ",") != strings.Join(WithdrawErrorCodes(), ",") {
		t.Fatalf("WithdrawErrorCodes = %v", WithdrawErrorCodes())
	}
	for _, r := range withdrawRefusals {
		c, _ := newTestClient(t, always(reply{Status: r.status, JSON: map[string]any{"code": r.code, "message": "refused"}}))
		_, err := c.Notifications.Withdraw(context.Background(), "ab12", "n1")
		wantCode(t, err, r.code, r.status)
	}
}

func TestAReplaceOrWithdraw404WithNoCodeIsAPlain404(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 404, JSON: map[string]any{"message": "The route could not be found."}}))
	_, err := c.Notifications.Replace(context.Background(), "ab12", "n1", ReplaceInput{Message: "m"})
	wantCode(t, err, "", 404)
	_, err = c.Notifications.Withdraw(context.Background(), "ab12", "n1")
	wantCode(t, err, "", 404)
}

func TestErrorCodeListsAreDistinctSnakeCaseAndPinned(t *testing.T) {
	lists := map[string][]string{
		"common": CommonErrorCodes(), "limits": RequestLimitErrorCodes(), "room": RoomScopedErrorCodes(), "handoff": HandoffErrorCodes(),
		"inbox": AgentInboxErrorCodes(), "quick": QuickActionErrorCodes(), "claim": LiveClaimErrorCodes(), "replace": ReplaceErrorCodes(),
		"withdraw": WithdrawErrorCodes(), "metric": MetricErrorCodes(), "buttons": PingActionErrorCodes(),
	}
	for name, codes := range lists {
		seen := map[string]bool{}
		for _, code := range codes {
			if seen[code] || !regexpMatch(`^[a-z][a-z0-9_]*$`, code) {
				t.Errorf("%s: %q is duplicated or not snake_case", name, code)
			}
			seen[code] = true
		}
	}
	common := map[string]bool{}
	for _, c := range CommonErrorCodes() {
		common[c] = true
	}
	for _, c := range append(ReplaceErrorCodes(), WithdrawErrorCodes()...) {
		if common[c] {
			t.Errorf("%s is common, not a replace/withdraw code", c)
		}
	}
	want := map[string]string{
		"handoff": "feature_temporarily_unavailable,handoff_room_unsupported,invalid_target,no_room_configured,target_not_permitted,recipient_not_ready,idempotency_conflict,invalid_idempotency_key,capability_check_unavailable,insufficient_scope,free_limit_reached",
		"room":    "room_not_granted",
		"inbox":   "activation_evidence_unavailable,no_room_configured,activation_room_muted,activation_delivery_unavailable,feature_temporarily_unavailable",
		"quick":   "quick_action_input_required,quick_action_input_type,action_not_configured,pro_required,quick_action_layout_changed,quick_action_page_in_use,location_trigger_owner_only,location_trigger_inactive",
		"claim":   "claim_conflict,claim_own_request,claim_private_rooms_only,claim_not_found,claim_request_invalid,claim_must_start_running,claim_deadline_out_of_range",
		"metric":  "metrics_limit_reached,metric_not_found,metric_exists",
		"common":  "rate_limited,feature_disabled",
		"limits":  "payload_too_large,attachment_too_large",
	}
	for name, joined := range want {
		if got := strings.Join(lists[name], ","); got != joined {
			t.Errorf("%s codes = %s", name, got)
		}
	}
}

// --- Listen ------------------------------------------------------------------------------

func listenReplies(steps []reply) func(r *rec) reply {
	n := 0
	return func(r *rec) reply {
		step := steps[min(n, len(steps)-1)]
		n++
		return step
	}
}

func waitReply(cursor string, ids ...string) reply {
	notes := []any{}
	for _, id := range ids {
		notes = append(notes, map[string]any{"id": id, "message": id, "created_at": "now"})
	}
	return reply{JSON: map[string]any{"notifications": notes, "cursor": cursor}}
}

func gaps(calls []*rec) []int {
	var out []int
	for i := 1; i < len(calls); i++ {
		out = append(out, int(calls[i].At.Sub(calls[i-1].At).Milliseconds()))
	}
	return out
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var stopListening = errors.New("stop")

func TestListenReadsTheHeadThenPollsAheadOfTheCursor(t *testing.T) {
	fc := newFakeClock()
	c, ft := newTestClient(t, listenReplies([]reply{waitReply("head"), waitReply("c1", "a"), waitReply("c2", "b")}), withClock(fc))
	var got []string
	err := c.Notifications.Listen(context.Background(), ListenInput{TimeoutSeconds: Int(5), Tag: "billing", Limit: 20}, func(n *Notification) error {
		got = append(got, n.ID)
		if len(got) == 2 {
			return stopListening
		}
		return nil
	})
	if err != stopListening {
		t.Fatalf("err = %v", err)
	}
	if strings.Join(got, ",") != "a,b" {
		t.Fatalf("got = %v", got)
	}
	calls := ft.all()
	// The head read is immediate and carries no cursor, no filter.
	if q := calls[0].Query; q.Get("timeout") != "0" || q.Has("after") || q.Has("tag") || q.Has("limit") {
		t.Fatalf("head read = %v", q)
	}
	for i, after := range []string{"head", "c1"} {
		q := calls[i+1].Query
		if q.Get("after") != after || q.Get("timeout") != "5" || q.Get("tag") != "billing" || q.Get("limit") != "20" {
			t.Fatalf("poll %d = %v", i, q)
		}
	}
}

func TestListenStopsWhenTheContextEndsAndReturnsItsError(t *testing.T) {
	fc := newFakeClock()
	ctx, cancel := context.WithCancel(context.Background())
	c, ft := newTestClient(t, listenReplies([]reply{waitReply("c0")}), withClock(fc))
	fc.at(1500*time.Millisecond, cancel)
	err := c.Notifications.Listen(ctx, ListenInput{After: "c0", TimeoutSeconds: Int(0)}, func(*Notification) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	// An empty poll is followed by a 2.1 s wait that the cancellation cuts short.
	if len(ft.all()) != 1 || fc.elapsed().Milliseconds() != 1500 {
		t.Fatalf("requests = %d, elapsed = %v", len(ft.all()), fc.elapsed())
	}
}

func TestListenStartsEmptyPollsAtLeast2100msApartAndRepollsANonEmptyBatchAtOnce(t *testing.T) {
	fc := newFakeClock()
	ctx, cancel := context.WithCancel(context.Background())
	steps := []reply{waitReply("c1", "a"), waitReply("c1"), waitReply("c1")}
	n := 0
	c, ft := newTestClient(t, func(*rec) reply {
		step := steps[min(n, len(steps)-1)]
		n++
		if n == 3 {
			cancel()
		}
		return step
	}, withClock(fc))
	var got []string
	err := c.Notifications.Listen(ctx, ListenInput{After: "c0", TimeoutSeconds: Int(0)}, func(x *Notification) error {
		got = append(got, x.ID)
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if strings.Join(got, ",") != "a" || len(ft.all()) != 3 {
		t.Fatalf("got = %v, requests = %d", got, len(ft.all()))
	}
	if g := gaps(ft.all()); !equalInts(g, []int{0, 2100}) {
		t.Fatalf("gaps = %v", g)
	}
}

func TestListenRetriesOnlyTransientFailuresAndSpacesTheRetries(t *testing.T) {
	fc := newFakeClock()
	var handled []*Error
	steps := []reply{{Status: 503, JSON: map[string]any{}}, {Err: errors.New("fetch failed")}, waitReply("c1", "a")}
	c, ft := newTestClient(t, listenReplies(steps), withClock(fc))
	err := c.Notifications.Listen(context.Background(), ListenInput{After: "c0", Backoff: 400 * time.Millisecond, OnError: func(err error) { handled = append(handled, asError(t, err)) }},
		func(n *Notification) error { return stopListening })
	if err != stopListening {
		t.Fatalf("err = %v", err)
	}
	if len(handled) != 2 || handled[0].Status != 503 || handled[1].Code != CodeNetworkError {
		t.Fatalf("handled = %+v", handled)
	}
	// The 400/800 ms backoff steps must also respect the poll interval.
	if g := gaps(ft.all()); !equalInts(g, []int{2100, 2100}) {
		t.Fatalf("gaps = %v", g)
	}
}

func TestListenEndsByReturningAnAuthFailureEvenWithOnError(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 401, JSON: map[string]any{"message": "Unauthenticated."}}), withClock(newFakeClock()))
	called := 0
	err := c.Notifications.Listen(context.Background(), ListenInput{After: "c0", Backoff: 1, OnError: func(error) { called++ }}, func(*Notification) error { return nil })
	wantCode(t, err, "", 401)
	if len(ft.all()) != 1 || called != 0 {
		t.Fatalf("requests = %d, OnError calls = %d", len(ft.all()), called)
	}
}

func TestListenWaitsOutARetryAfterLongerThanThePollInterval(t *testing.T) {
	fc := newFakeClock()
	steps := []reply{
		{Status: 429, JSON: map[string]any{"code": "rate_limited", "message": "Too Many Attempts.", "retry_after": 3}},
		waitReply("c2", "b"),
	}
	c, ft := newTestClient(t, listenReplies(steps), withClock(fc))
	err := c.Notifications.Listen(context.Background(), ListenInput{After: "c0", Backoff: 1}, func(*Notification) error { return stopListening })
	if err != stopListening {
		t.Fatalf("err = %v", err)
	}
	if g := gaps(ft.all()); !equalInts(g, []int{3000}) {
		t.Fatalf("gaps = %v", g)
	}
}

func TestListenRetriesATransientFailureOfItsFirstHeadRead(t *testing.T) {
	fc := newFakeClock()
	c, ft := newTestClient(t, listenReplies([]reply{{Status: 502, JSON: map[string]any{}}, waitReply("head"), waitReply("c3", "c")}), withClock(fc))
	err := c.Notifications.Listen(context.Background(), ListenInput{}, func(n *Notification) error {
		if n.ID != "c" {
			t.Errorf("id = %q", n.ID)
		}
		return stopListening
	})
	if err != stopListening {
		t.Fatalf("err = %v", err)
	}
	calls := ft.all()
	if calls[1].Query.Get("timeout") != "0" || calls[1].Query.Has("after") || calls[2].Query.Get("after") != "head" {
		t.Fatalf("queries = %v %v", calls[1].Query, calls[2].Query)
	}
}

func TestListenBackoffGrowsFromTheFloorAndCapsAt30s(t *testing.T) {
	for _, backoff := range []time.Duration{1, 40 * time.Millisecond, 250 * time.Millisecond} {
		fc := newFakeClock()
		ctx, cancel := context.WithCancel(context.Background())
		c, ft := newTestClient(t, always(reply{Status: 503, JSON: map[string]any{}}), withClock(fc))
		fc.at(100*time.Second, cancel)
		err := c.Notifications.Listen(ctx, ListenInput{After: "c0", Backoff: backoff}, func(*Notification) error { return nil })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		want := []int{2100, 2100, 2100, 2100, 4000, 8000, 16000, 30000, 30000}
		if g := gaps(ft.all()); !equalInts(g, want) {
			t.Fatalf("backoff %v: gaps = %v, want %v", backoff, g, want)
		}
	}
}

func TestListenWithoutABackoffStartsFromTheDefaultOneSecond(t *testing.T) {
	fc := newFakeClock()
	ctx, cancel := context.WithCancel(context.Background())
	c, ft := newTestClient(t, always(reply{Status: 503, JSON: map[string]any{}}), withClock(fc))
	fc.at(100*time.Second, cancel)
	_ = c.Notifications.Listen(ctx, ListenInput{After: "c0"}, func(*Notification) error { return nil })
	if g := gaps(ft.all()); !equalInts(g, []int{2100, 2100, 4000, 8000, 16000, 30000, 30000}) {
		t.Fatalf("gaps = %v", g)
	}
}

func TestListenKeepsABackoffAboveThePollIntervalAndStillCapsAt30s(t *testing.T) {
	fc := newFakeClock()
	ctx, cancel := context.WithCancel(context.Background())
	c, ft := newTestClient(t, always(reply{Status: 503, JSON: map[string]any{}}), withClock(fc))
	fc.at(100*time.Second, cancel)
	_ = c.Notifications.Listen(ctx, ListenInput{After: "c0", Backoff: 5 * time.Second}, func(*Notification) error { return nil })
	if g := gaps(ft.all()); !equalInts(g, []int{5000, 10000, 20000, 30000, 30000}) {
		t.Fatalf("gaps = %v", g)
	}
}

func TestListenStaysBelow30PollsAMinuteAcrossAlternatingFailuresAndEmptyAnswers(t *testing.T) {
	fc := newFakeClock()
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	c, ft := newTestClient(t, func(*rec) reply {
		n++
		if n%2 == 1 {
			return reply{Status: 503, JSON: map[string]any{}}
		}
		return waitReply("c0")
	}, withClock(fc))
	fc.at(time.Minute, cancel)
	_ = c.Notifications.Listen(ctx, ListenInput{After: "c0", TimeoutSeconds: Int(0)}, func(*Notification) error { return nil })
	if len(ft.all()) != 29 {
		t.Fatalf("requests = %d, want 29", len(ft.all()))
	}
	for _, g := range gaps(ft.all()) {
		if g != 2100 {
			t.Fatalf("gaps = %v", gaps(ft.all()))
		}
	}
}

func TestListenTurnsA2xxThatIsNotAWaitAnswerIntoInvalidResponse(t *testing.T) {
	bodies := []string{
		"<html>Please sign in to the hotspot</html>",
		`{}`,
		`{"notifications":"none","cursor":"c1"}`,
		`{"notifications":[null],"cursor":"c1"}`,
		`{"notifications":[],"cursor":7}`,
		`{"notifications":[],"cursor":null}`,
		`{"notifications":null,"cursor":"c1"}`,
	}
	for _, body := range bodies {
		c, ft := newTestClient(t, always(reply{Text: body}), withClock(newFakeClock()))
		err := c.Notifications.Listen(context.Background(), ListenInput{After: "c0"}, func(*Notification) error { return nil })
		wantCode(t, err, CodeInvalidResponse, 0)
		if len(ft.all()) != 1 {
			t.Fatalf("%s: requests = %d", body, len(ft.all()))
		}
	}
	// The initial head read exists to obtain a cursor: one without it is invalid.
	c, _ := newTestClient(t, always(reply{Text: `{"notifications":[]}`}), withClock(newFakeClock()))
	err := c.Notifications.Listen(context.Background(), ListenInput{}, func(*Notification) error { return nil })
	wantCode(t, err, CodeInvalidResponse, 0)
}

func TestListenRefusesABadTagBeforeAnyRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{}))
	err := c.Notifications.Listen(context.Background(), ListenInput{Tag: "bad tag"}, func(*Notification) error { return nil })
	wantCode(t, err, CodeInvalidRequest, 0)
	if len(ft.all()) != 0 {
		t.Fatal("a refused tag made a request")
	}
}
