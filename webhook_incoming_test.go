package pingroom

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const hookURL = "https://api.pingroom.io/api/webhooks/AB12/secret"

func hookClient(t testing.TB, rep reply) (*fakeTransport, []Option) {
	ft := &fakeTransport{handler: always(rep)}
	return ft, []Option{WithHTTPClient(&http.Client{Transport: ft})}
}

func TestSendIncomingWebhookPostsJSONAndReturnsTheResult(t *testing.T) {
	ft, opts := hookClient(t, reply{Status: 201, JSON: map[string]any{"success": true, "notification_id": "n9", "future": 1}})
	res, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{
		Message: "hi", Action: Some(2), Data: map[string]any{"a": 1}, RequiresAck: Bool(true), AckTimeoutSeconds: Some(120), IdempotencyKey: "k1",
	}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success || res.NotificationID != "n9" || !strings.Contains(string(res.Raw), `"future":1`) {
		t.Fatalf("result = %+v", res)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.Scheme+"://"+r.Host+r.URI != hookURL {
		t.Fatalf("request = %s %s://%s%s", r.Method, r.Scheme, r.Host, r.URI)
	}
	if r.Header.Get("Idempotency-Key") != "k1" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" || r.Header.Get("User-Agent") != "pingroom-go/0.1.0" {
		t.Fatalf("headers = %v", r.Header)
	}
	if hasHeader(r.Header, "Authorization") {
		t.Fatal("a webhook URL carries its own secret: no bearer token")
	}
	sameJSON(t, r.Body, `{"message":"hi","action":2,"data":{"a":1},"requires_ack":true,"ack_timeout_seconds":120}`)
}

func TestTheClientsWebhookMethodNeverSendsTheClientsToken(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"success": true}}))
	if _, err := c.SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if hasHeader(r.Header, "Authorization") {
		t.Fatal("the bearer token must never go to a webhook URL")
	}
	if r.Host != "api.pingroom.io" || r.URI != "/api/webhooks/AB12/secret" {
		t.Fatalf("request went to %s%s", r.Host, r.URI)
	}
}

func TestIncomingWebhookPreservesAnExplicitNullActionToBypassAStoredPreset(t *testing.T) {
	ft, opts := hookClient(t, reply{Text: `{"success":true,"action":null}`})
	_, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Title: "Deployment", Message: "Version 2 is live", Action: Null[int]()}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"title":"Deployment","message":"Version 2 is live","action":null}`)

	ft2, opts2 := hookClient(t, reply{Text: `{"success":true}`})
	if _, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "m", AckTimeoutSeconds: Null[int]()}, opts2...); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft2.only(t).Body, `{"message":"m","ack_timeout_seconds":null}`)
}

func TestIncomingWebhookKeepsFalseAndOmitsWhatWasNotSet(t *testing.T) {
	ft, opts := hookClient(t, reply{Text: `{"success":true}`})
	if _, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "m", RequiresAck: Bool(false), IsUrgent: Bool(false)}, opts...); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"m","is_urgent":false,"requires_ack":false}`)
	if hasHeader(ft.only(t).Header, "Idempotency-Key") {
		t.Fatal("no key was given")
	}
}

func TestIncomingWebhookForwardsEveryFieldTheServerAccepts(t *testing.T) {
	live := LiveStatus{State: "running", Template: "status"}
	payload := IncomingWebhookPayload{
		Title: "Build 512", Message: "green", Action: Some(3), Emoji: "🚀", Icon: "rocket", Color: "#e33122", Sound: "ting",
		Data: map[string]any{"commit": "abc123"}, CorrelationID: "c-1", ReplyTo: "r-1", Tags: []string{"deploy", "prod"},
		IsUrgent: Bool(true), RequiresAck: Bool(true), AckMode: AckAll, AckTimeoutSeconds: Some(300), LiveStatus: &live,
	}
	metricPayload := payload
	metricPayload.LiveStatus = nil
	metricPayload.Metric = &IncomingWebhookMetric{Key: "mrr", Value: 12400, Label: "MRR", Format: MetricCurrency, Unit: "USD"}
	payload.ReplaceKey = "build:512"

	// Every documented field is exercised in one of the two bodies, or a dropped one slips past.
	covered := map[string]bool{}
	for _, p := range []IncomingWebhookPayload{payload, metricPayload} {
		raw, err := marshalJSON(p)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = jsonUnmarshal(raw, &m)
		for k := range m {
			covered[k] = true
		}
	}
	for _, field := range append(IncomingWebhookFields(), "replace_key") {
		if !covered[field] {
			t.Errorf("field %q is not exercised", field)
		}
	}
	if len(covered) != len(IncomingWebhookFields())+1 {
		t.Errorf("covered = %v", covered)
	}

	wantBodies := []string{
		`{"title":"Build 512","message":"green","action":3,"emoji":"🚀","icon":"rocket","color":"#e33122","sound":"ting","data":{"commit":"abc123"},"correlation_id":"c-1","reply_to":"r-1","tags":["deploy","prod"],"is_urgent":true,"requires_ack":true,"ack_mode":"all","ack_timeout_seconds":300,"live_status":{"state":"running","template":"status"},"replace_key":"build:512"}`,
		`{"title":"Build 512","message":"green","action":3,"emoji":"🚀","icon":"rocket","color":"#e33122","sound":"ting","data":{"commit":"abc123"},"correlation_id":"c-1","reply_to":"r-1","tags":["deploy","prod"],"is_urgent":true,"requires_ack":true,"ack_mode":"all","ack_timeout_seconds":300,"metric":{"key":"mrr","value":12400,"label":"MRR","format":"currency","unit":"USD"}}`,
	}
	for i, p := range []IncomingWebhookPayload{payload, metricPayload} {
		ft, opts := hookClient(t, reply{Text: `{"success":true}`})
		if _, err := SendIncomingWebhook(context.Background(), hookURL, p, opts...); err != nil {
			t.Fatalf("body %d: %v", i, err)
		}
		sameJSON(t, ft.only(t).Body, wantBodies[i])
	}
	// The body keeps the server's field order, replace_key last.
	raw, _ := marshalJSON(payload)
	order := strings.Index(string(raw), `"title"`) < strings.Index(string(raw), `"message"`) &&
		strings.Index(string(raw), `"live_status"`) < strings.Index(string(raw), `"replace_key"`)
	if !order {
		t.Fatalf("field order = %s", raw)
	}
}

// The allowlist that builds the request body has silently dropped fields twice
// in the TypeScript SDK. This pins it to the server contract
// (WebhookController::trigger), in the server's order.
func TestTheIncomingWebhookFieldListMatchesTheServerContractExactly(t *testing.T) {
	want := []string{"title", "message", "action", "emoji", "icon", "color", "sound", "data", "correlation_id", "reply_to", "tags", "is_urgent", "requires_ack", "ack_mode", "ack_timeout_seconds", "live_status", "metric"}
	if got := IncomingWebhookFields(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("fields = %v", got)
	}
}

func TestIncomingWebhookSendsTagsAlsoWithAStreamAndValidatesThem(t *testing.T) {
	ft, opts := hookClient(t, reply{Text: `{"success":true}`})
	ctx := context.Background()
	if _, err := SendIncomingWebhook(ctx, hookURL, IncomingWebhookPayload{Message: "green", Tags: []string{"ci", "main"}}, opts...); err != nil {
		t.Fatal(err)
	}
	live := LiveStatus{State: "running"}
	if _, err := SendIncomingWebhook(ctx, hookURL, IncomingWebhookPayload{CorrelationID: "c1", Tags: []string{"nightly"}, LiveStatus: &live}, opts...); err != nil {
		t.Fatal(err)
	}
	calls := ft.all()
	sameJSON(t, calls[0].Body, `{"message":"green","tags":["ci","main"]}`)
	sameJSON(t, calls[1].Body, `{"correlation_id":"c1","tags":["nightly"],"live_status":{"state":"running"}}`)
	_, err := SendIncomingWebhook(ctx, hookURL, IncomingWebhookPayload{Message: "x", Tags: []string{"bad tag"}}, opts...)
	wantCode(t, err, CodeInvalidRequest, 0)
	if len(ft.all()) != 2 {
		t.Fatal("a refused tag made a request")
	}
}

func TestIncomingWebhookSendsReplaceKeyAndReturnsReplaced(t *testing.T) {
	ft, opts := hookClient(t, reply{JSON: map[string]any{"success": true, "notification_id": "n1", "replaced": true}})
	res, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "Build 41: green", ReplaceKey: "build:41"}, opts...)
	if err != nil || !res.Replaced {
		t.Fatalf("%+v, %v", res, err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"Build 41: green","replace_key":"build:41"}`)
	_, err = SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "m", ReplaceKey: "no spaces allowed"}, opts...)
	wantCode(t, err, CodeInvalidRequest, 0)
	if len(ft.all()) != 1 {
		t.Fatal("a refused key made a request")
	}
}

func TestIncomingWebhookValidatesLocallyBeforeFetching(t *testing.T) {
	ft, opts := hookClient(t, reply{Text: `{"success":true}`})
	ctx := context.Background()
	// Public-room boundaries pass.
	if _, err := SendIncomingWebhook(ctx, hookURL, IncomingWebhookPayload{Message: strings.Repeat("m", 160), Title: strings.Repeat("t", 40)}, opts...); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"title":"`+strings.Repeat("t", 40)+`","message":"`+strings.Repeat("m", 160)+`"}`)
	n := len(ft.all())
	for _, p := range []IncomingWebhookPayload{
		{Message: strings.Repeat("m", 161)},
		{Message: "ok", Title: strings.Repeat("t", 41)},
		{Action: Some(17)},
		{Action: Some(0)},
		{Message: "x", Data: []int{1}},
		{Message: "x", IdempotencyKey: "deploy-✅"},
		{Message: "x", IdempotencyKey: "   "},
	} {
		_, err := SendIncomingWebhook(ctx, hookURL, p, opts...)
		asError(t, err)
	}
	if len(ft.all()) != n {
		t.Fatal("a refused payload made a request")
	}
}

func TestIncomingWebhookRefusesAnInsecureOrMalformedURL(t *testing.T) {
	_, err := SendIncomingWebhook(context.Background(), "http://evil.example.com/x", IncomingWebhookPayload{Message: "x"})
	wantCode(t, err, CodeInsecureURL, 0)
	_, err = SendIncomingWebhook(context.Background(), "not-a-url/secret-SYNTHETIC", IncomingWebhookPayload{Message: "hi"})
	e := wantCode(t, err, CodeInvalidURL, 0)
	if strings.Contains(e.Error(), "secret-SYNTHETIC") {
		t.Fatal("a malformed webhook URL was echoed")
	}
	ft, opts := hookClient(t, reply{Text: `{"success":true}`})
	opts = append(opts, WithAllowInsecure(true))
	if _, err := SendIncomingWebhook(context.Background(), "http://hooks.internal.example/x", IncomingWebhookPayload{Message: "x"}, opts...); err != nil {
		t.Fatal(err)
	}
	if ft.only(t).Scheme != "http" {
		t.Fatal("WithAllowInsecure must allow an http webhook URL")
	}
}

func TestIncomingWebhookMapsFailureBodies(t *testing.T) {
	_, opts := hookClient(t, reply{Status: 429, JSON: map[string]any{"success": false, "error": "cooldown_active", "message": "wait", "retry_after": 5}})
	_, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "hi"}, opts...)
	e := wantCode(t, err, "cooldown_active", 429)
	if e.RetryAfter.Seconds() != 5 || !e.HasRetryAfter {
		t.Fatalf("retry after = %v", e.RetryAfter)
	}

	// A 2xx that says success: false is the server's error, with the 2xx status.
	_, opts = hookClient(t, reply{JSON: map[string]any{"success": false, "error": "webhook_disabled", "message": "Webhook is currently disabled"}})
	_, err = SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "hi"}, opts...)
	wantCode(t, err, "webhook_disabled", 200)

	_, opts = hookClient(t, reply{Status: 422, JSON: map[string]any{"success": false, "error": "metrics_limit_reached", "code": "metrics_limit_reached", "message": "Maximum of 8 metrics per room reached."}})
	_, err = SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "ninth", Value: 1}}, opts...)
	wantCode(t, err, CodeMetricsLimitReached, 422)
}

func TestIncomingWebhookRefusesA2xxThatIsNotAJSONObjectWithSuccessTrue(t *testing.T) {
	url := "https://api.pingroom.io/api/webhooks/AB12/secret-SYNTHETIC"
	cases := map[string]reply{
		"an HTML page":              {Text: "<html>Please sign in to the hotspot</html>"},
		"plain text":                {Text: "OK"},
		"an empty body":             {},
		"an empty 204":              {Status: 204},
		"a JSON null":               {Text: "null"},
		"an array":                  {Text: "[]"},
		"an object without success": {Text: `{"notification_id":"n1"}`},
		"a non-boolean success":     {Text: `{"success":"true"}`},
	}
	for name, rep := range cases {
		_, opts := hookClient(t, rep)
		_, err := SendIncomingWebhook(context.Background(), url, IncomingWebhookPayload{Message: "hi"}, opts...)
		e := wantCode(t, err, CodeInvalidResponse, 0)
		if strings.Contains(e.Error(), "secret-SYNTHETIC") {
			t.Errorf("%s: the URL leaked", name)
		}
	}
}

func TestIncomingWebhookStillReturnsEverySuccessShapeTheServerSends(t *testing.T) {
	bodies := []string{
		`{"success":true,"message":"Webhook triggered successfully","notification_id":"n1","room":{"id":"r1","name":"Builds"},"webhook":{"id":"w1","name":"CI","emoji":null,"icon":null},"action":null,"notification_title":null,"notification_message":"hi","action_state":null,"triggered_at":"2026-11-07T10:00:00+00:00"}`,
		`{"success":true,"notification_id":"n2","correlation_id":"deploy-1","action_state":null,"live_status":{"state":"running"},"idempotent":true}`,
		`{"success":true,"unchanged":true,"metric":{"key":"mrr","label":"MRR","format":"currency","unit":"USD","value":12400,"value_updated_at":"2026-11-11T08:12:30.000000Z"}}`,
		`{"success":true,"notification_id":"n3","actions":[{"id":"clean","label":"Clean up now","type":"webhook","style":"danger"}],"action_signing_secret":"cdcd"}`,
	}
	for _, body := range bodies {
		for _, status := range []int{200, 201} {
			_, opts := hookClient(t, reply{Status: status, Text: body})
			res, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "hi"}, opts...)
			if err != nil || string(res.Raw) != body {
				t.Fatalf("%s: %v", body, err)
			}
		}
	}
	_, opts := hookClient(t, reply{Text: bodies[2]})
	res, _ := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "mrr", Value: 12400}}, opts...)
	if !res.Unchanged || res.Metric.Key != "mrr" {
		t.Fatalf("result = %+v", res)
	}
	if n, ok := res.Metric.Number(); !ok || n != 12400 {
		t.Fatalf("metric value = %s", res.Metric.Value)
	}
	_, opts = hookClient(t, reply{Text: bodies[3]})
	res, _ = SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "hi"}, opts...)
	if res.ActionSigningSecret != "cdcd" || len(res.Actions) != 1 || res.Actions[0].Type != ActionWebhook {
		t.Fatalf("result = %+v", res)
	}
}

func TestIncomingWebhookForwardsEveryoneConfirmationAndReturnsPartialProgress(t *testing.T) {
	ft, opts := hookClient(t, reply{JSON: map[string]any{"success": true, "action_state": map[string]any{"status": "open", "mode": "all", "confirmed_count": 1, "required_count": 3}}})
	res, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Message: "Confirm", RequiresAck: Bool(true), AckMode: AckAll}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"Confirm","requires_ack":true,"ack_mode":"all"}`)
	if res.ActionState.Mode != AckAll || *res.ActionState.ConfirmedCount != 1 || *res.ActionState.RequiredCount != 3 {
		t.Fatalf("action state = %+v", res.ActionState)
	}
}

func TestIncomingWebhookNetworkErrorsNeverContainTheWebhookURL(t *testing.T) {
	url := "https://example.invalid/webhooks/secret-SYNTHETIC?x=1"
	failing := errors.New("request to " + url + " failed, reason: getaddrinfo ENOTFOUND (path /webhooks/secret-SYNTHETIC)")
	_, opts := hookClient(t, reply{Err: failing})
	_, err := SendIncomingWebhook(context.Background(), url, IncomingWebhookPayload{Message: "hi"}, opts...)
	e := wantCode(t, err, CodeNetworkError, 0)
	if strings.Contains(e.Error(), "secret-SYNTHETIC") || strings.Contains(errors.Unwrap(e).Error(), "secret-SYNTHETIC") {
		t.Fatalf("the URL leaked: %v / %v", e, errors.Unwrap(e))
	}
	if !strings.Contains(e.Error(), "https://example.invalid/[redacted]") || !strings.Contains(e.Error(), "ENOTFOUND") {
		t.Fatalf("message = %q: the origin and the useful part of the reason must survive", e.Message)
	}
	if !strings.HasPrefix(e.Message, "Webhook request failed: ") {
		t.Fatalf("message = %q", e.Message)
	}
}

func TestIncomingWebhookNetworkErrorsFromNetHTTPAreRedacted(t *testing.T) {
	// A real net/http failure quotes the URL in its *url.Error.
	_, err := SendIncomingWebhook(context.Background(), "https://127.0.0.1:1/hook/secret-SYNTHETIC", IncomingWebhookPayload{Message: "hi"})
	e := wantCode(t, err, CodeNetworkError, 0)
	if strings.Contains(e.Error(), "secret-SYNTHETIC") {
		t.Fatalf("the URL leaked: %v", e)
	}
}

func TestIncomingWebhookValidatesAMetricLikeMetricsSetAndRefusesItWithLiveStatus(t *testing.T) {
	ft, opts := hookClient(t, reply{Text: `{"success":true}`})
	live := LiveStatus{State: "running"}
	cases := []struct {
		p       IncomingWebhookPayload
		pattern string
	}{
		{IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "bad key", Value: 1}}, "`Metric.Key` must be 1–40"},
		{IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "mrr"}}, "`Metric.Value` is required"},
		{IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "mrr", Value: nan()}}, "finite number"},
		{IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "mrr", Value: 1, Format: MetricCurrency, Unit: "US"}}, "`Metric.Unit` for the currency format"},
		{IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "mrr", Value: 1, Format: MetricNumber, Unit: "ms"}}, "`Metric.Unit` is only allowed"},
		{IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "mrr", Value: strings.Repeat("x", 25), Format: MetricText}}, "`Metric.Value` must be 1–24"},
		{IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "mrr", Value: 1}, LiveStatus: &live, CorrelationID: "c"}, "cannot be combined with `LiveStatus`"},
	}
	for _, tc := range cases {
		_, err := SendIncomingWebhook(context.Background(), hookURL, tc.p, opts...)
		e := wantCode(t, err, CodeInvalidRequest, 0)
		if !regexpMatch(tc.pattern, e.Message) {
			t.Errorf("message %q does not match %q", e.Message, tc.pattern)
		}
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused metric made a request")
	}
	// The key goes out as given (the server lowercases it), the optional fields only when set.
	if _, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "MRR", Value: 12400, Label: "MRR", Format: MetricCurrency, Unit: "USD"}}, opts...); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"metric":{"key":"MRR","value":12400,"label":"MRR","format":"currency","unit":"USD"}}`)
	if _, err := SendIncomingWebhook(context.Background(), hookURL, IncomingWebhookPayload{Metric: &IncomingWebhookMetric{Key: "z", Value: 0}}, opts...); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.all()[1].Body, `{"metric":{"key":"z","value":0}}`)
}

func TestIncomingWebhookCarriesButtonsOnAnOrdinaryPingAndRefusesThemOnAStream(t *testing.T) {
	hook, err := WebhookAction("Clean up now", "https://ops.example.com/cleanup", WithActionID("clean"), WithActionStyle(StyleDanger), WithActionBody(map[string]any{"host": "db-2"}))
	if err != nil {
		t.Fatal(err)
	}
	ft, opts := hookClient(t, reply{JSON: map[string]any{"success": true, "notification_id": "n1", "action_signing_secret": strings.Repeat("cd", 32)}})
	ctx := context.Background()
	res, err := SendIncomingWebhook(ctx, hookURL, IncomingWebhookPayload{Message: "Disk 91%", Data: map[string]any{"actions": []PingActionInput{hook}}}, opts...)
	if err != nil || res.ActionSigningSecret != strings.Repeat("cd", 32) {
		t.Fatalf("%+v, %v", res, err)
	}
	sameJSON(t, ft.only(t).Body, `{"message":"Disk 91%","data":{"actions":[{"id":"clean","label":"Clean up now","type":"webhook","url":"https://ops.example.com/cleanup","style":"danger","body":{"host":"db-2"}}]}}`)

	live := LiveStatus{State: "active", Message: "x"}
	_, err = SendIncomingWebhook(ctx, hookURL, IncomingWebhookPayload{Data: map[string]any{"actions": []PingActionInput{hook}}, LiveStatus: &live, CorrelationID: "c"}, opts...)
	e := wantCode(t, err, CodeInvalidData, 0)
	if !strings.Contains(e.Message, "live-progress stream cannot carry buttons") {
		t.Fatalf("message = %q", e.Message)
	}
	bad := map[string]any{"label": "Run", "type": "webhook", "url": "https://10.0.0.5/"}
	_, err = SendIncomingWebhook(ctx, hookURL, IncomingWebhookPayload{Message: "x", Data: map[string]any{"actions": []any{bad}}}, opts...)
	e = wantCode(t, err, CodeInvalidData, 0)
	if !strings.Contains(e.Message, "public hostname") {
		t.Fatalf("message = %q", e.Message)
	}
	if len(ft.all()) != 1 {
		t.Fatalf("requests = %d", len(ft.all()))
	}
}

func TestALiveStatusPingConvertsToAWebhookPayload(t *testing.T) {
	ping := ProgressPing("deploy-42", LiveStatus{State: LiveRunning, Progress: Float64(0.4)})
	ping.Title = "Deploy"
	ping.Action = Int(2)
	ping.Tags = []string{"nightly"}
	ping.RequiresAck = Bool(true)
	ping.AckTimeoutSeconds = Int(300)
	ft, opts := hookClient(t, reply{Text: `{"success":true}`})
	if _, err := SendIncomingWebhook(context.Background(), hookURL, ping.IncomingWebhookPayload(), opts...); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, ft.only(t).Body, `{"title":"Deploy","action":2,"correlation_id":"deploy-42","tags":["nightly"],"requires_ack":true,"ack_timeout_seconds":300,"live_status":{"state":"running","template":"progress","progress":0.4}}`)
}
