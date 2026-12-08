package pingroom

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

var pingReply = reply{Status: 201, JSON: map[string]any{
	"id": "n1", "message": "hi", "created_at": "now", "action_number": nil, "action_icon": nil, "trigger_source": nil,
}}

func newPingClient(t testing.TB) (*Client, *fakeTransport) {
	return newTestClient(t, always(pingReply))
}

func TestBroadcastPostsThePingToTheRoomsNotificationsPath(t *testing.T) {
	c, ft := newPingClient(t)
	res, err := c.Broadcast(context.Background(), "ab12", PingInput{
		Message:           "hi",
		Data:              map[string]any{"commit": "abc"},
		CorrelationID:     "c1",
		RequiresAck:       Bool(true),
		AckTimeoutSeconds: Int(300),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "n1" || res.Message != "hi" || string(res.Raw) == "" {
		t.Fatalf("result = %+v", res)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.URI != "/api/agent/rooms/ab12/notifications" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	if r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q", r.Header.Get("Content-Type"))
	}
	sameJSON(t, r.Body, `{"message":"hi","data":{"commit":"abc"},"correlation_id":"c1","requires_ack":true,"ack_timeout_seconds":300}`)
}

func TestBroadcastSendsEveryField(t *testing.T) {
	c, ft := newPingClient(t)
	_, err := c.Broadcast(context.Background(), "ab12", PingInput{
		Message:           "hi",
		Title:             "Deploy",
		ActionNumber:      Int(3),
		ActionIcon:        "rocket",
		Data:              map[string]any{"a": 1},
		CorrelationID:     "c1",
		ReplyTo:           "r1",
		Tags:              []string{"Deploy ", "deploy", "prod_1"},
		ReplaceKey:        "build:41",
		AttachmentIDs:     []string{"att_1", "att_2"},
		RequiresAck:       Bool(true),
		AckMode:           AckAll,
		IsUrgent:          Bool(true),
		AckTimeoutSeconds: Int(60),
		IdempotencyKey:    "k-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	// The tags go out as given: the server normalizes them.
	sameJSON(t, r.Body, `{"message":"hi","title":"Deploy","action_number":3,"action_icon":"rocket","data":{"a":1},"correlation_id":"c1","reply_to":"r1","tags":["Deploy ","deploy","prod_1"],"replace_key":"build:41","attachment_ids":["att_1","att_2"],"requires_ack":true,"ack_mode":"all","is_urgent":true,"ack_timeout_seconds":60}`)
	if got := r.Header.Get("Idempotency-Key"); got != "k-1" {
		t.Fatalf("Idempotency-Key = %q", got)
	}
	if strings.Contains(string(r.Body), "IdempotencyKey") || strings.Contains(string(r.Body), "idempotency") {
		t.Fatalf("the key rode the body: %s", r.Body)
	}
}

func TestBroadcastKeepsFalseAndZeroWhereTheyAreRealValues(t *testing.T) {
	c, ft := newPingClient(t)
	_, err := c.Broadcast(context.Background(), "ab12", PingInput{Message: "prod is down", IsUrgent: Bool(false), RequiresAck: Bool(false)})
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"prod is down","is_urgent":false,"requires_ack":false}`)

	// Urgency and acknowledgement are independent: is_urgent alone implies no requires_ack.
	c2, ft2 := newPingClient(t)
	if _, err := c2.Broadcast(context.Background(), "ab12", PingInput{Message: "prod is down", IsUrgent: Bool(true)}); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft2.only(t).Body, `{"message":"prod is down","is_urgent":true}`)
}

func TestBroadcastSendsNoFieldsItWasNotGiven(t *testing.T) {
	c, ft := newPingClient(t)
	if _, err := c.Broadcast(context.Background(), "ab12", PingInput{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	sameJSON(t, r.Body, `{"message":"hi"}`)
	if hasHeader(r.Header, "Idempotency-Key") {
		t.Fatal("no key was given, none may be sent")
	}
}

func TestBroadcastDoesNotHTMLEscapeTheBody(t *testing.T) {
	c, ft := newPingClient(t)
	if _, err := c.Broadcast(context.Background(), "ab12", PingInput{Message: "a<b & c>d", Data: map[string]any{"q": "<x>"}}); err != nil {
		t.Fatal(err)
	}
	if got := string(ft.only(t).Body); strings.Contains(got, "\\u003c") || !strings.Contains(got, "a<b & c>d") {
		t.Fatalf("body = %s", got)
	}
}

func TestBroadcastAcceptsPublicRoomBoundariesAndForwardsTheTitle(t *testing.T) {
	c, ft := newPingClient(t)
	message, title := strings.Repeat("m", 160), strings.Repeat("t", 40)
	if _, err := c.Broadcast(context.Background(), "public1", PingInput{Message: message, Title: title}); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"`+message+`","title":"`+title+`"}`)
	// Characters, not bytes: 160 emoji fit.
	if _, err := c.Broadcast(context.Background(), "public1", PingInput{Message: strings.Repeat("😀", 160)}); err != nil {
		t.Fatalf("160 emoji must fit: %v", err)
	}
}

func TestBroadcastCountsAValueAfterTheServersTrimAndSendsItAsGiven(t *testing.T) {
	c, ft := newPingClient(t)
	ctx := context.Background()
	// Laravel's TrimStrings strips Unicode whitespace and invisible characters
	// before it counts; counted raw, these were refused here and accepted there.
	message := " \u00a0" + strings.Repeat("m", 160) + "\u200b\n"
	title := "\t" + strings.Repeat("t", 40) + "\u3000"
	if _, err := c.Broadcast(ctx, "public1", PingInput{Message: message, Title: title}); err != nil {
		t.Fatal(err)
	}
	var body struct{ Message, Title string }
	if err := json.Unmarshal(ft.only(t).Body, &body); err != nil || body.Message != message || body.Title != title {
		t.Fatalf("body = %+v (%v), want the padded values as given", body, err)
	}
	// What PCRE's \s does not strip still counts.
	_, err := c.Broadcast(ctx, "ab12", PingInput{Message: "\x1c" + strings.Repeat("m", 160)})
	wantCode(t, err, CodeInvalidRequest, 0)
	_, err = c.Broadcast(ctx, "ab12", PingInput{Message: " " + strings.Repeat("m", 161) + " "})
	e := wantCode(t, err, CodeInvalidRequest, 0)
	if !strings.Contains(e.Message, "160") || !strings.Contains(e.Message, "161") {
		t.Fatalf("message = %q", e.Message)
	}
	if len(ft.all()) != 1 {
		t.Fatalf("requests = %d, want only the padded one", len(ft.all()))
	}
}

func TestBroadcastRefusesOnlyThePublicCeilingLocally(t *testing.T) {
	c, ft := newPingClient(t)
	ctx := context.Background()
	_, err := c.Broadcast(ctx, "ab12", PingInput{Message: strings.Repeat("m", 161)})
	e := wantCode(t, err, CodeInvalidRequest, 0)
	if !strings.Contains(e.Message, "160") || !strings.Contains(e.Message, "161") || !strings.Contains(e.Message, "Message") {
		t.Fatalf("message = %q", e.Message)
	}
	_, err = c.Broadcast(ctx, "ab12", PingInput{Message: "ok", Title: strings.Repeat("t", 41)})
	e = wantCode(t, err, CodeInvalidRequest, 0)
	if !strings.Contains(e.Message, "40") || !strings.Contains(e.Message, "41") {
		t.Fatalf("message = %q", e.Message)
	}
	// 121 characters pass: the server applies 120 to a private room, the SDK cannot tell.
	if _, err := c.Broadcast(ctx, "ab12", PingInput{Message: strings.Repeat("m", 121)}); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{"", "   ", "\n\t"} {
		_, err := c.Broadcast(ctx, "ab12", PingInput{Message: msg})
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	if len(ft.all()) != 1 {
		t.Fatalf("requests = %d, want only the 121-character one", len(ft.all()))
	}
}

func TestBroadcastChecksActionNumberTagsAndReplaceKeyBeforeAnyRequest(t *testing.T) {
	c, ft := newPingClient(t)
	ctx := context.Background()
	for _, n := range []int{0, -1, 17} {
		_, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", ActionNumber: Int(n)})
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	tooMany := make([]string, 11)
	for i := range tooMany {
		tooMany[i] = "t" + string(rune('a'+i))
	}
	badTags := [][]string{{"bad tag"}, {"a.b"}, {"café"}, {"-lead"}, {"_lead"}, {strings.Repeat("a", 33)}, tooMany}
	for _, tags := range badTags {
		_, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Tags: tags})
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	for _, key := range []string{"has space", "ünï", "a/b", strings.Repeat("x", 65)} {
		_, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", ReplaceKey: key})
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused input made a request")
	}

	ten := make([]string, 10)
	for i := range ten {
		ten[i] = strings.Repeat(string(rune('0'+i)), 32)
	}
	accepted := []PingInput{
		{Message: "hi", Tags: ten},
		// Eleven that collapse to ten once trimmed, lowercased and de-duplicated.
		{Message: "hi", Tags: append(append([]string(nil), tooMany[:10]...), " T"+tooMany[0][1:]+" ")},
		// Blanks are dropped, as on the server.
		{Message: "hi", Tags: []string{"", "  ", "ok"}},
		{Message: "hi", Tags: []string{}},
		{Message: "hi", Tags: []string{strings.Repeat("a", 32), "0", "a-b_c"}},
		{Message: "hi", ReplaceKey: "a"},
		{Message: "hi", ReplaceKey: strings.Repeat("x", 64)},
		{Message: "hi", ReplaceKey: "build.41_prod:eu-1"},
		{Message: "hi", ReplaceKey: "A9"},
		{Message: "hi", ActionNumber: Int(1)},
		{Message: "hi", ActionNumber: Int(16)},
	}
	for i, in := range accepted {
		if _, err := c.Broadcast(ctx, "ab12", in); err != nil {
			t.Fatalf("accepted[%d]: %v", i, err)
		}
	}
	if len(ft.all()) != len(accepted) {
		t.Fatalf("requests = %d", len(ft.all()))
	}
}

func TestBroadcastReadsReplacedAndEditedAtBack(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 200, JSON: map[string]any{
		"id": "n1", "message": "Build 41: green", "action_number": nil, "action_icon": nil, "trigger_source": "manual",
		"created_at": "now", "edited_at": "2026-11-11T12:00:00.000000Z", "replaced": true, "tags": []string{"deploy"},
		"withdrawn_at": nil, "recipient_count": 3, "muted_count": 1, "unknown_future_field": 7,
		"action_signing_secret": strings.Repeat("ab", 32),
		"actions":               []any{map[string]any{"id": "a1", "label": "Open", "type": "open_url", "style": "default", "url": "https://x.example.com/", "host": "x.example.com"}},
	}}))
	res, err := c.Broadcast(context.Background(), "ab12", PingInput{Message: "Build 41: green", ReplaceKey: "build:41", IdempotencyKey: "k-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Replaced || res.EditedAt == nil || *res.EditedAt != "2026-11-11T12:00:00.000000Z" || res.Tags[0] != "deploy" {
		t.Fatalf("result = %+v", res)
	}
	if *res.RecipientCount != 3 || res.ActionSigningSecret != strings.Repeat("ab", 32) || res.Actions[0].Host != "x.example.com" {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(string(res.Raw), "unknown_future_field") {
		t.Fatal("Raw must keep fields this version does not know")
	}
	sameJSON(t, ft.only(t).Body, `{"message":"Build 41: green","replace_key":"build:41"}`)
}

func TestResultsToleratesAFieldChangingShape(t *testing.T) {
	// A delivered Ping must not look failed because an optional answer field changed type.
	c, _ := newTestClient(t, always(reply{Status: 201, Text: `{"id":"n1","message":"hi","recipient_count":"three","tags":"deploy","created_at":"now"}`}))
	res, err := c.Broadcast(context.Background(), "ab12", PingInput{Message: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "n1" || res.Message != "hi" || res.CreatedAt != "now" {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(string(res.Raw), `"recipient_count":"three"`) {
		t.Fatal("Raw keeps the value that did not fit")
	}
}

// --- idempotency keys ---------------------------------------------------------------

func TestIdempotencyKeyIsAHeaderNeverTheBody(t *testing.T) {
	c, ft := newPingClient(t)
	ctx := context.Background()
	if _, err := c.Broadcast(ctx, "AB12", PingInput{Message: "Deploy shipped", IdempotencyKey: "deploy-1.4.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Broadcast(ctx, "AB12", PingInput{Message: "Deploy shipped"}); err != nil {
		t.Fatal(err)
	}
	calls := ft.all()
	if calls[0].Header.Get("Idempotency-Key") != "deploy-1.4.0" || hasHeader(calls[1].Header, "Idempotency-Key") {
		t.Fatal("the header must be sent exactly when a key was given")
	}
	sameJSON(t, calls[0].Body, `{"message":"Deploy shipped"}`)
	sameJSON(t, calls[1].Body, `{"message":"Deploy shipped"}`)
}

func TestIdempotencyKeyIsTrimmedAndCheckedLikeTheServer(t *testing.T) {
	printable := ""
	for c := 0x21; c < 0x7f; c++ {
		printable += string(rune(c))
	}
	accepted := map[string]string{
		"deploy 1.4.0 abc123":                "deploy 1.4.0 abc123",
		" \t deploy-2\n":                     "deploy-2",
		" " + strings.Repeat("k", 255) + " ": strings.Repeat("k", 255),
		"a " + printable:                     "a " + printable,
		"\x00\x0bnul\x00":                    "nul",
		"  padded key  ":                     "padded key",
	}
	for in, want := range accepted {
		c, ft := newPingClient(t)
		if _, err := c.Broadcast(context.Background(), "AB12", PingInput{Message: "hi", IdempotencyKey: in}); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := ft.only(t).Header.Get("Idempotency-Key"); got != want {
			t.Fatalf("%q: header = %q, want %q", in, got, want)
		}
	}
	refused := []string{"   ", "\t\n\r", strings.Repeat("k", 256), "deploy-✅", "ключ", "café", "line\nbreak", "tab\there", "nul\x00inside", "del\x7f", "\f\f", string(rune(0xA0)) + "nbsp" + string(rune(0xA0))}
	for _, key := range refused {
		c, ft := newPingClient(t)
		_, err := c.Broadcast(context.Background(), "AB12", PingInput{Message: "hi", IdempotencyKey: key})
		e := wantCode(t, err, CodeInvalidRequest, 0)
		if !strings.Contains(e.Message, "IdempotencyKey") {
			t.Fatalf("%q: message = %q", key, e.Message)
		}
		if len(ft.all()) != 0 {
			t.Fatalf("%q: a request was made", key)
		}
	}
}

func TestEverySenderSendsItsKeyAsTheIdempotencyKeyHeader(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"id": "x", "kind": "ack", "state": "open", "status": "pending", "success": true}}))
	ctx := context.Background()
	if _, err := c.Questions.Ask(ctx, "AB12", QuestionInput{Prompt: "Ship?", IdempotencyKey: "q-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Approvals.Request(ctx, "AB12", ApprovalInput{Question: "Ship?", IdempotencyKey: "a-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Handoffs.RequestAck(ctx, HandoffInput{Prompt: "Ship?", IdempotencyKey: "h-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Handoffs.Ask(ctx, AskInput{HandoffInput: HandoffInput{Prompt: "Ship?", IdempotencyKey: " h-2 "}, Options: HandoffOptions("a", "b")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendIncomingWebhook(ctx, "https://api.pingroom.io/api/webhooks/AB12/s", IncomingWebhookPayload{Message: "hi", IdempotencyKey: "w-1"}); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range ft.all() {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if strings.Contains(strings.ToLower(string(r.Body)), "idempotency") {
			t.Fatalf("the key rode a body: %s", r.Body)
		}
	}
	if strings.Join(keys, ",") != "q-1,a-1,h-1,h-2,w-1" {
		t.Fatalf("keys = %v", keys)
	}
}

// --- structured data ------------------------------------------------------------------

func TestDataIsMeasuredTheWayTheServerMeasuresIt(t *testing.T) {
	c, ft := newPingClient(t)
	ctx := context.Background()
	// 2,000 Persian letters are 4 KB of UTF-8 but 12 KB of json_encode output.
	_, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Data: map[string]any{"note": strings.Repeat("س", 2000)}})
	wantCode(t, err, CodeInvalidData, 0)
	// json_encode escapes every slash, so 4,100 of them pass 8 KB too.
	_, err = c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Data: map[string]any{"path": strings.Repeat("/", 4100)}})
	wantCode(t, err, CodeInvalidData, 0)
	if len(ft.all()) != 0 {
		t.Fatal("an oversized data object made a request")
	}
	if _, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Data: map[string]any{"note": strings.Repeat("a", 8000)}}); err != nil {
		t.Fatal(err)
	}
	if len(ft.all()) != 1 {
		t.Fatal("a 8 KB-ish ASCII object must be sent")
	}
}

func TestDataShapes(t *testing.T) {
	type payload struct {
		Commit string `json:"commit"`
		Count  int    `json:"count"`
	}
	c, ft := newPingClient(t)
	ctx := context.Background()
	for i, data := range []any{
		map[string]any{"commit": "abc"},
		payload{Commit: "abc", Count: 3},
		&payload{Commit: "abc"},
		map[string]any{},
		map[string]any(nil),
	} {
		if _, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Data: data}); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	bodies := ft.all()
	sameJSON(t, bodies[0].Body, `{"message":"hi","data":{"commit":"abc"}}`)
	sameJSON(t, bodies[1].Body, `{"message":"hi","data":{"commit":"abc","count":3}}`)
	sameJSON(t, bodies[2].Body, `{"message":"hi","data":{"commit":"abc","count":0}}`)
	sameJSON(t, bodies[3].Body, `{"message":"hi","data":{}}`)
	sameJSON(t, bodies[4].Body, `{"message":"hi","data":null}`)

	for name, data := range map[string]any{
		"array":    []int{1},
		"string":   "x",
		"number":   5,
		"channel":  make(chan int),
		"function": func() {},
	} {
		_, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Data: data})
		wantCode(t, err, CodeInvalidData, 0)
		_ = name
	}
	keys := map[string]any{}
	for i := 0; i < 26; i++ {
		keys[string(rune('a'+i))] = i
	}
	_, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Data: keys})
	wantCode(t, err, CodeInvalidData, 0)
	delete(keys, "z")
	if _, err := c.Broadcast(ctx, "ab12", PingInput{Message: "hi", Data: keys}); err != nil {
		t.Fatalf("25 keys must pass: %v", err)
	}
}

func TestLinkAndLocationFragmentsMergeIntoData(t *testing.T) {
	c, ft := newPingClient(t)
	link, err := LinkPing(LinkPingInput{URL: "https://ci.example.com/b/512", ButtonLabel: "Open build"})
	if err != nil {
		t.Fatal(err)
	}
	loc, err := LocationPing(LocationPingInput{Latitude: 25.2048, Longitude: 55.2708, Label: "Dubai Mall"})
	if err != nil {
		t.Fatal(err)
	}
	data := MergeData(map[string]any{"commit": "abc123"}, link, loc)
	if _, err := c.Broadcast(context.Background(), "ab12", PingInput{Message: "Build 512 ready", Data: data}); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"Build 512 ready","data":{"commit":"abc123","url":"https://ci.example.com/b/512","button_label":"Open build","location":{"latitude":25.2048,"longitude":55.2708,"label":"Dubai Mall"}}}`)
}

func TestBroadcastWithButtons(t *testing.T) {
	secret := strings.Repeat("ab", 32)
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{
		"id": "n1", "message": "Disk 91%", "created_at": "now",
		"actions": []any{
			map[string]any{"id": "a1", "label": "Open dashboard", "type": "open_url", "style": "default", "url": "https://grafana.example.com/d/disk", "host": "grafana.example.com"},
			map[string]any{"id": "clean", "label": "Clean up now", "type": "webhook", "style": "danger"},
		},
		"actions_expire_at": "2026-11-12T10:00:00+00:00", "action_runs": []any{}, "action_signing_secret": secret,
	}}))
	open, err := OpenURLAction("Open dashboard", "https://grafana.example.com/d/disk")
	if err != nil {
		t.Fatal(err)
	}
	hook, err := WebhookAction("Clean up now", "https://ops.example.com/cleanup", WithActionID("clean"), WithActionStyle(StyleDanger), WithActionBody(map[string]any{"host": "db-2"}))
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Broadcast(context.Background(), "AB12", PingInput{
		Message: "Disk 91%",
		Data:    map[string]any{"actions": []PingActionInput{open, hook}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"Disk 91%","data":{"actions":[
		{"label":"Open dashboard","type":"open_url","url":"https://grafana.example.com/d/disk"},
		{"id":"clean","label":"Clean up now","type":"webhook","url":"https://ops.example.com/cleanup","style":"danger","body":{"host":"db-2"}}]}}`)
	if res.ActionSigningSecret != secret || res.Actions[1].URL != "" || res.Actions[0].Host != "grafana.example.com" || res.ActionsExpireAt == "" {
		t.Fatalf("result = %+v", res)
	}
}

func TestBroadcastRefusesInvalidRawButtonsNamingEveryField(t *testing.T) {
	c, ft := newPingClient(t)
	ctx := context.Background()
	open := map[string]any{"label": "Open dashboard", "type": "open_url", "url": "https://grafana.example.com/d/disk"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range open {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	cases := []struct {
		actions any
		pattern string
	}{
		{[]any{map[string]any{"label": "paypal.com", "type": "open_url", "url": "http://x"}}, "data.actions.0.label: .*data.actions.0.url:"},
		{[]any{open, open, open, open}, "1 to 3 buttons"},
		{[]any{with(map[string]any{"id": "x"}), with(map[string]any{"id": "x"})}, "data.actions.1.id: Each button on a Ping needs its own id"},
		{[]any{with(map[string]any{"method": "POST"})}, "Unknown button field: method"},
		{map[string]any{}, "must be a list"},
		{[]any{}, "1 to 3 buttons"},
		{[]any{"x"}, "Each button must be an object"},
		{[]any{with(map[string]any{"type": "sms"})}, "open_url or webhook"},
		{[]any{with(map[string]any{"style": "red"})}, "default, primary or danger"},
		{[]any{with(map[string]any{"id": "Bad Id"})}, "A button id is 1 to 24 characters"},
		{[]any{with(map[string]any{"body": map[string]any{"x": 1}})}, "Only a webhook button takes a body"},
	}
	for _, tc := range cases {
		_, err := c.Broadcast(ctx, "AB12", PingInput{Message: "x", Data: map[string]any{"actions": tc.actions}})
		e := wantCode(t, err, CodeInvalidData, 0)
		if !strings.HasPrefix(e.Message, "Invalid buttons: ") || !regexpMatch(tc.pattern, e.Message) {
			t.Errorf("message %q does not match %q", e.Message, tc.pattern)
		}
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused button made a request")
	}
	// null is absent, as on the server.
	if _, err := c.Broadcast(ctx, "AB12", PingInput{Message: "x", Data: map[string]any{"actions": nil}}); err != nil {
		t.Fatal(err)
	}
}

func TestTheDoorsThatNeverCarryButtonsRefuseThemBeforeTheRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"id": "q", "state": "pending"}}))
	ctx := context.Background()
	open, _ := OpenURLAction("Open dashboard", "https://grafana.example.com/d/disk")
	data := map[string]any{"actions": []PingActionInput{open}}
	doors := []struct {
		where string
		send  func() error
	}{
		{"A replacement", func() error {
			_, err := c.Notifications.Replace(ctx, "AB12", "n1", ReplaceInput{Message: "x", Data: Some[any](data)})
			return err
		}},
		{"A Question", func() error {
			_, err := c.Questions.Ask(ctx, "AB12", QuestionInput{Prompt: "Ship?", Data: data})
			return err
		}},
		{"An approval", func() error {
			_, err := c.Approvals.Request(ctx, "AB12", ApprovalInput{Question: "Ship?", Data: data})
			return err
		}},
		{"A handoff", func() error {
			_, err := c.Handoffs.RequestAck(ctx, HandoffInput{Prompt: "Look", Data: data})
			return err
		}},
		{"A handoff", func() error {
			_, err := c.Handoffs.Ask(ctx, AskInput{HandoffInput: HandoffInput{Prompt: "Which?", Data: data}, Options: HandoffOptions("a", "b")})
			return err
		}},
		{"A live-progress stream", func() error {
			_, err := c.Live.Push(ctx, "AB12", LiveStatusPing{CorrelationID: "c1", LiveStatus: LiveStatus{State: "active"}, Data: data})
			return err
		}},
	}
	for _, door := range doors {
		e := wantCode(t, door.send(), CodeInvalidData, 0)
		if !strings.HasPrefix(e.Message, door.where+" cannot carry buttons") {
			t.Errorf("%s: message = %q", door.where, e.Message)
		}
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused button made a request")
	}
}

func TestEveryButtonRefusalSurfacesItsStatusAndCode(t *testing.T) {
	refusals := []struct {
		status int
		code   string
	}{
		{422, "ping_buttons_agents_only"}, {422, "ping_buttons_unsupported_room"}, {422, "ping_buttons_with_ack"}, {403, "ping_buttons_require_pro"},
	}
	var codes []string
	for _, r := range refusals {
		codes = append(codes, r.code)
	}
	if strings.Join(codes, ",") != strings.Join(PingActionErrorCodes(), ",") {
		t.Fatalf("PingActionErrorCodes = %v", PingActionErrorCodes())
	}
	open, _ := OpenURLAction("Open dashboard", "https://grafana.example.com/d/disk")
	for _, r := range refusals {
		c, _ := newTestClient(t, always(reply{Status: r.status, JSON: map[string]any{"code": r.code, "message": r.code}}))
		_, err := c.Broadcast(context.Background(), "AB12", PingInput{Message: "x", Data: map[string]any{"actions": []PingActionInput{open}}})
		wantCode(t, err, r.code, r.status)
	}
}
