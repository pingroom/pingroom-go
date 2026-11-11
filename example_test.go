package pingroom_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"time"

	"github.com/pingroom/pingroom-go"
)

// mockAPI stands in for https://api.pingroom.io in these examples, so they run
// offline. It answers every request with the status and JSON body given and
// prints the request it saw. Real code omits WithBaseURL and talks to the API.
func mockAPI(status int, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) == 0 {
			fmt.Printf("%s %s\n", r.Method, r.URL.EscapedPath())
		} else {
			fmt.Printf("%s %s %s\n", r.Method, r.URL.EscapedPath(), raw)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
}

func Example() {
	srv := mockAPI(201, `{"id":"0198f3c2-6f0e-7d3a-9a55-3b1c2d4e5f60","message":"Deploy 1.4.0 is live","created_at":"2026-11-11T10:00:00Z"}`)
	defer srv.Close()

	client, err := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))
	if err != nil {
		panic(err)
	}
	ping, err := client.Broadcast(context.Background(), "AB12CD", pingroom.PingInput{
		Message:        "Deploy 1.4.0 is live",
		Tags:           []string{"deploy"},
		IdempotencyKey: "deploy-1.4.0", // retrying with the same key is safe
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(ping.ID)
	// Output:
	// POST /api/agent/rooms/AB12CD/notifications {"message":"Deploy 1.4.0 is live","tags":["deploy"]}
	// 0198f3c2-6f0e-7d3a-9a55-3b1c2d4e5f60
}

func ExampleClient_Broadcast() {
	srv := mockAPI(201, `{"id":"n1","message":"Disk 91% on db-2","created_at":"2026-11-11T10:00:00Z"}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	link, _ := pingroom.LinkPing(pingroom.LinkPingInput{URL: "https://grafana.example.com/d/disk", ButtonLabel: "Open dashboard"})
	ping, err := client.Broadcast(context.Background(), "AB12CD", pingroom.PingInput{
		Message:  "Disk 91% on db-2",
		Data:     pingroom.MergeData(map[string]any{"host": "db-2"}, link),
		IsUrgent: pingroom.Bool(true),
	})
	fmt.Println(ping.ID, err)
	// Output:
	// POST /api/agent/rooms/AB12CD/notifications {"message":"Disk 91% on db-2","data":{"button_label":"Open dashboard","host":"db-2","url":"https://grafana.example.com/d/disk"},"is_urgent":true}
	// n1 <nil>
}

func ExampleOpenURLAction() {
	open, err := pingroom.OpenURLAction("Open dashboard", "https://grafana.example.com/d/disk")
	clean, err2 := pingroom.WebhookAction("Clean up now", "https://ops.example.com/cleanup",
		pingroom.WithActionID("clean"), pingroom.WithActionStyle(pingroom.StyleDanger),
		pingroom.WithActionBody(map[string]any{"host": "db-2"}))
	fmt.Println(open.Label, err, clean.ID, err2)

	// A button the server would refuse fails here, before any request.
	_, err = pingroom.OpenURLAction("paypal.com", "https://evil.example.com/")
	var apiErr *pingroom.Error
	fmt.Println(errors.As(err, &apiErr), apiErr.Code)
	// Output:
	// Open dashboard <nil> clean <nil>
	// true invalid_data
}

func ExampleLocationPing() {
	loc, _ := pingroom.LocationPing(pingroom.LocationPingInput{Latitude: 25.2048, Longitude: 55.2708, Label: "Dubai Mall"})
	_, err := pingroom.LocationPing(pingroom.LocationPingInput{Latitude: 91, Longitude: 0})
	fmt.Println(loc["location"], err != nil)
	// Output:
	// {25.2048 55.2708 Dubai Mall } true
}

func ExampleNotificationsService_Replace() {
	srv := mockAPI(200, `{"id":"n1","message":"Build 41: green","edited_at":"2026-11-11T12:00:00Z"}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	// Title and Data keep their value when unset; Null clears them.
	ping, err := client.Notifications.Replace(context.Background(), "AB12CD", "n1", pingroom.ReplaceInput{
		Message: "Build 41: green",
		Data:    pingroom.Null[any](),
	})
	fmt.Println(*ping.EditedAt, err)
	// Output:
	// PUT /api/agent/rooms/AB12CD/notifications/n1 {"message":"Build 41: green","data":null}
	// 2026-11-11T12:00:00Z <nil>
}

func ExampleNotificationsService_Listen() {
	replies := []string{
		`{"notifications":[],"cursor":"c0"}`,
		`{"notifications":[{"id":"n2","message":"deploy finished","created_at":"2026-11-11T10:00:00Z"}],"cursor":"c1"}`,
	}
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, replies[n])
		n++
	}))
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	errDone := errors.New("done")
	err := client.Notifications.Listen(context.Background(), pingroom.ListenInput{}, func(n *pingroom.Notification) error {
		fmt.Println(n.Message)
		return errDone // end the loop; cancelling ctx ends it too
	})
	fmt.Println(errors.Is(err, errDone))
	// Output:
	// deploy finished
	// true
}

func ExampleApprovalsService_WaitForDecision() {
	srv := mockAPI(200, `{"id":"appr-1","status":"decided","decision":"approve","decided_at":"2026-11-11T10:00:00Z","expires_at":null}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	approval, err := client.Approvals.WaitForDecision(ctx, "appr-1", pingroom.WaitOptions{})
	if err != nil {
		panic(err)
	}
	fmt.Println(approval.Status, *approval.Decision)
	// Output:
	// GET /api/agent/approvals/appr-1/wait
	// decided approve
}

func ExampleQuestionsService_Ask() {
	srv := mockAPI(201, `{"id":"q1","kind":"question","prompt":"Deploy to prod?","state":"pending","expires_at":"2026-11-11T11:00:00Z"}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	q, err := client.Questions.Ask(context.Background(), "AB12CD", pingroom.QuestionInput{
		Prompt:         "Deploy to prod?",
		Options:        pingroom.QuestionOptions("ship", "hold"),
		TTLSeconds:     600,
		IdempotencyKey: "deploy-prod-1",
	})
	fmt.Println(q.ID, q.State, err)
	// Output:
	// POST /api/agent/rooms/AB12CD/questions {"prompt":"Deploy to prod?","options":["ship","hold"],"ttl":600}
	// q1 pending <nil>
}

func ExampleHandoffsService_RequestAck() {
	srv := mockAPI(201, `{"id":"h1","kind":"ack","prompt":"Take over the incident?","state":"open","delivery_state":"enqueued"}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	h, err := client.Handoffs.RequestAck(context.Background(), pingroom.HandoffInput{Prompt: "Take over the incident?", IdempotencyKey: "incident-7"})
	fmt.Println(h.State, *h.DeliveryState, err)
	// Output:
	// POST /api/agent/handoffs {"kind":"ack","prompt":"Take over the incident?","audience":{"type":"direct","user_id":"me"}}
	// open enqueued <nil>
}

func ExampleLiveService_Push() {
	srv := mockAPI(201, `{"notification_id":"n1","correlation_id":"deploy-42","state":"started","idempotent":false}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	ping := pingroom.ProgressPing("deploy-42", pingroom.LiveStatus{
		State:    pingroom.LiveRunning,
		Progress: pingroom.Float64(0.4),
		Message:  "Building",
	})
	ping.Title = "Deploy 1.4.0"
	res, err := client.Live.Push(context.Background(), "AB12CD", ping)
	fmt.Println(res.State, err)
	// Output:
	// POST /api/agent/rooms/AB12CD/live {"correlation_id":"deploy-42","live_status":{"state":"running","template":"progress","message":"Building","progress":0.4},"title":"Deploy 1.4.0"}
	// started <nil>
}

func ExampleMetricsService_Set() {
	srv := mockAPI(200, `{"key":"mrr","label":"MRR","format":"currency","unit":"USD","value":12400,"value_updated_at":"2026-11-11T08:00:00Z"}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	metric, err := client.Metrics.Set(context.Background(), "AB12CD", "MRR", pingroom.SetMetricInput{
		Value: 12400, Label: "MRR", Format: pingroom.MetricCurrency, Unit: "USD",
	})
	value, _ := metric.Number()
	fmt.Println(metric.Key, value, err)
	// Output:
	// PUT /api/agent/rooms/AB12CD/metrics/mrr {"value":12400,"label":"MRR","format":"currency","unit":"USD"}
	// mrr 12400 <nil>
}

func ExampleAttachmentsService_Upload() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		io.WriteString(w, `{"attachment":{"id":"att_1","filename":"report.txt","mime_type":"text/plain","size_bytes":5,"created_at":"2026-11-11T10:00:00Z"}}`)
	}))
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	att, err := client.Attachments.Upload(context.Background(), pingroom.UploadAttachmentInput{
		Filename: "report.txt", Content: []byte("hello"), ContentType: "text/plain",
	})
	if err != nil {
		panic(err)
	}
	// Pass the id to a send: PingInput{Message: "...", AttachmentIDs: []string{att.ID}}.
	fmt.Println(att.ID, att.SizeBytes)
	// Output:
	// att_1 5
}

func ExampleSendIncomingWebhook() {
	srv := mockAPI(200, `{"success":true,"notification_id":"n9"}`)
	defer srv.Close()

	// The webhook URL carries its own secret: no agent token is needed or sent.
	res, err := pingroom.SendIncomingWebhook(context.Background(), srv.URL+"/api/webhooks/AB12CD/secret", pingroom.IncomingWebhookPayload{
		Message:           "Build #42 passed",
		Data:              map[string]any{"commit": "abc123"},
		RequiresAck:       pingroom.Bool(true),
		AckTimeoutSeconds: pingroom.Some(300),
		IdempotencyKey:    "build-42",
	})
	fmt.Println(res.NotificationID, err)
	// Output:
	// POST /api/webhooks/AB12CD/secret {"message":"Build #42 passed","data":{"commit":"abc123"},"requires_ack":true,"ack_timeout_seconds":300}
	// n9 <nil>
}

func ExampleVerifyWebhookSignature() {
	secret := "whsec_example"
	body := []byte(`{"event":"notification.action","action_id":"clean"}`) // the RAW request body
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	deliveryID := "6c5b1a2e-0000-4000-8000-00000000000a"

	// What PingRoom sends (computed here so the example is self-contained).
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v2\n" + timestamp + "\n" + deliveryID + "\n"))
	mac.Write(body)
	signatureV2 := hex.EncodeToString(mac.Sum(nil))

	// In a handler: read the body with io.ReadAll before parsing it, then
	//   opts := pingroom.VerifyOptions{Payload: body, Secret: secret, RequireV2: true}.WithHeaders(r.Header)
	opts := pingroom.VerifyOptions{
		Payload:     body,
		SignatureV2: signatureV2,
		Timestamp:   timestamp,
		DeliveryID:  deliveryID,
		Secret:      secret,
		RequireV2:   true, // refuse the legacy v1-only form; dedupe on the delivery id
	}
	fmt.Println(pingroom.VerifyWebhookSignature(opts))

	opts.Payload = []byte(`{"event":"notification.action","action_id":"drop"}`) // tampered
	fmt.Println(pingroom.VerifyWebhookSignature(opts))
	// Output:
	// true
	// false
}

func ExampleError() {
	srv := mockAPI(429, `{"code":"rate_limited","message":"Too Many Attempts.","retry_after":3}`)
	defer srv.Close()
	client, _ := pingroom.NewClient("agent-token", pingroom.WithBaseURL(srv.URL))

	_, err := client.Broadcast(context.Background(), "AB12CD", pingroom.PingInput{Message: "hi", IdempotencyKey: "hello-1"})

	var apiErr *pingroom.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests {
		// Retry any 429 after RetryAfter, with the same IdempotencyKey.
		fmt.Println(apiErr.Code, apiErr.RetryAfter)
	}
	fmt.Println(errors.Is(err, &pingroom.Error{Code: pingroom.CodeRateLimited}))
	// Output:
	// POST /api/agent/rooms/AB12CD/notifications {"message":"hi"}
	// rate_limited 3s
	// true
}
