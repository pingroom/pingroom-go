package pingroom

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// --- redirects -----------------------------------------------------------------

func TestRedirectsAreNeverFollowedAndNothingReachesTheTarget(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var hits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				io.WriteString(w, `{"success":true}`)
			}))
			defer target.Close()
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", target.URL+"/collect")
				w.WriteHeader(status)
			}))
			defer source.Close()
			isolateEnv(t)
			c, err := NewClient("fixture-token", WithBaseURL(source.URL))
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()

			_, err = c.Broadcast(ctx, "AB12", PingInput{Message: "fixture-private-message"})
			e := wantCode(t, err, CodeRedirectRefused, status)
			if !errorsIs(err, ErrRedirectRefused) {
				t.Fatal("errors.Is(ErrRedirectRefused) is false")
			}
			if strings.Contains(e.Error(), target.URL) {
				t.Fatal("the redirect target leaked into the error")
			}
			_, err = c.Attachments.Upload(ctx, UploadAttachmentInput{Filename: "notes.txt", Content: []byte("fixture-private-attachment")})
			wantCode(t, err, CodeRedirectRefused, status)
			_, err = c.Attachments.Content(ctx, "att_1")
			wantCode(t, err, CodeRedirectRefused, status)
			_, err = SendIncomingWebhook(ctx, source.URL+"/hook/fixture-secret", IncomingWebhookPayload{Message: "m"})
			wantCode(t, err, CodeRedirectRefused, status)
			_, err = c.SendIncomingWebhook(ctx, source.URL+"/hook/fixture-secret", IncomingWebhookPayload{Message: "m"})
			wantCode(t, err, CodeRedirectRefused, status)
			if hits.Load() != 0 {
				t.Fatalf("the redirect target was contacted %d times", hits.Load())
			}
		})
	}
}

// --- deadlines -----------------------------------------------------------------

// stall answers with headers only, then holds the connection until the client leaves.
func stall(status int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
}

func TestTheDeadlineIncludesAResponseBodyStalledAfterHeaders(t *testing.T) {
	for _, name := range []string{"api", "webhook", "raw-error"} {
		t.Run(name, func(t *testing.T) {
			status := 200
			if name == "raw-error" {
				status = 503
			}
			srv := httptest.NewServer(stall(status))
			defer srv.Close()
			isolateEnv(t)
			c, err := NewClient("fixture-token", WithBaseURL(srv.URL), WithTimeout(100*time.Millisecond))
			if err != nil {
				t.Fatal(err)
			}
			// Bounds the test if the request deadline regresses.
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			start := time.Now()
			switch name {
			case "api":
				_, err = c.Metrics.List(ctx, "ab12")
			case "webhook":
				_, err = SendIncomingWebhook(ctx, srv.URL+"/hook", IncomingWebhookPayload{}, WithTimeout(100*time.Millisecond))
			default:
				_, err = c.Attachments.Content(ctx, "att_1")
			}
			e := wantCode(t, err, CodeTimeout, 0)
			if !errorsIs(err, ErrTimeout) || !errorsIs(err, context.DeadlineExceeded) || !e.Timeout() {
				t.Fatal("a timeout must match ErrTimeout and context.DeadlineExceeded")
			}
			if ctx.Err() != nil || time.Since(start) > time.Second {
				t.Fatalf("the SDK deadline did not fire (%v)", time.Since(start))
			}
		})
	}
}

func TestTheDeadlineAlsoCoversAServerThatNeverAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	isolateEnv(t)
	c, _ := NewClient("fixture-token", WithBaseURL(srv.URL), WithTimeout(100*time.Millisecond))
	start := time.Now()
	_, err := c.Metrics.List(context.Background(), "ab12")
	wantCode(t, err, CodeTimeout, 0)
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
	// A long poll's deadline is its hold time plus ten seconds, never the client's default.
	if d := holdTimeout(Int(1)); d != 11*time.Second {
		t.Fatalf("holdTimeout = %v", d)
	}
}

func TestACallersCancellationReasonSurvivesWhileReadingTheBody(t *testing.T) {
	srv := httptest.NewServer(stall(200))
	defer srv.Close()
	isolateEnv(t)
	c, _ := NewClient("fixture-token", WithBaseURL(srv.URL), WithTimeout(time.Second))
	reason := errors.New("fixture cancellation")
	ctx, cancel := context.WithCancelCause(context.Background())
	time.AfterFunc(20*time.Millisecond, func() { cancel(reason) })
	_, err := c.Metrics.List(ctx, "ab12")
	if err != reason {
		t.Fatalf("err = %v, want the caller's own reason", err)
	}
	if errorsIs(err, ErrTimeout) {
		t.Fatal("a caller's cancellation is not the SDK timeout")
	}
}

func TestACallersDeadlineIsTheirsNotTheSDKs(t *testing.T) {
	srv := httptest.NewServer(stall(200))
	defer srv.Close()
	isolateEnv(t)
	c, _ := NewClient("fixture-token", WithBaseURL(srv.URL), WithTimeout(5*time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.Metrics.List(ctx, "ab12")
	if !errors.Is(err, context.DeadlineExceeded) || errorsIs(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	var apiErr *Error
	if errors.As(err, &apiErr) {
		t.Fatalf("the caller's own deadline must not be an *Error: %v", err)
	}
}

func TestACancelledContextMakesNoRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{}}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Metrics.List(ctx, "ab12"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(ft.all()) != 0 {
		t.Fatal("a request was made on a cancelled context")
	}
}

func TestJSONBodyReadingFinishesBeforeTheDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/metrics") {
			w.WriteHeader(403)
		}
		w.(http.Flusher).Flush()
		time.Sleep(20 * time.Millisecond)
		if strings.HasSuffix(r.URL.Path, "/metrics") {
			io.WriteString(w, `{"code":"room_not_granted"}`)
			return
		}
		io.WriteString(w, `{"success":true}`)
	}))
	defer srv.Close()
	isolateEnv(t)
	c, _ := NewClient("fixture-token", WithBaseURL(srv.URL), WithTimeout(time.Second))
	_, err := c.Metrics.List(context.Background(), "ab12")
	wantCode(t, err, CodeRoomNotGranted, 403)
	res, err := SendIncomingWebhook(context.Background(), srv.URL+"/ok", IncomingWebhookPayload{})
	if err != nil || !res.Success {
		t.Fatalf("webhook = %v, %v", res, err)
	}
}

func TestAttachmentContentIsNotBoundByTheDeadlineAfterTheHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Length", "5")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		time.Sleep(250 * time.Millisecond)
		io.WriteString(w, "%PDF-")
	}))
	defer srv.Close()
	isolateEnv(t)
	c, _ := NewClient("fixture-token", WithBaseURL(srv.URL), WithTimeout(100*time.Millisecond))
	content, err := c.Attachments.Content(context.Background(), "att_1")
	if err != nil {
		t.Fatal(err)
	}
	defer content.Body.Close()
	if content.ContentType != "application/pdf" || content.ContentLength != 5 {
		t.Fatalf("content = %+v", content)
	}
	b, err := io.ReadAll(content.Body)
	if err != nil || string(b) != "%PDF-" {
		t.Fatalf("body = %q, %v", b, err)
	}
}

func TestNetworkFailuresAreNetworkErrors(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Err: errors.New("dial tcp: connection refused")}))
	_, err := c.Metrics.List(context.Background(), "ab12")
	e := wantCode(t, err, CodeNetworkError, 0)
	if !errorsIs(err, ErrNetwork) || e.Unwrap() == nil || !strings.Contains(e.Error(), "connection refused") {
		t.Fatalf("err = %v", err)
	}
}

// --- response interpretation ---------------------------------------------------------

func TestA2xxWithANonJSONBodyIsInvalidResponseNeverData(t *testing.T) {
	pages := []string{"<html>Please sign in to the hotspot</html>", "OK", `{"rooms": [`, "undefined"}
	for _, page := range pages {
		for _, status := range []int{200, 201, 202} {
			c, _ := newTestClient(t, always(reply{Status: status, Text: page}))
			_, err := c.Metrics.List(context.Background(), "ab12")
			wantCode(t, err, CodeInvalidResponse, 0)
			if !errorsIs(err, ErrInvalidResponse) {
				t.Fatal("errors.Is(ErrInvalidResponse) is false")
			}
		}
	}
	c, _ := newTestClient(t, always(reply{Text: "<html>" + strings.Repeat("x", 5000) + "</html>"}))
	_, err := c.Metrics.List(context.Background(), "ab12")
	if e := asError(t, err); len(e.Body) > 512 {
		t.Fatalf("the body kept %d bytes", len(e.Body))
	}
}

func TestEmptyAndNullSuccessesAreStillSuccesses(t *testing.T) {
	for name, rep := range map[string]reply{
		"204":        {Status: 204},
		"empty 200":  {},
		"empty 202":  {Status: 202},
		"whitespace": {Text: " \n"},
		"null":       {Text: "null"},
	} {
		c, _ := newTestClient(t, always(rep))
		if err := c.Attachments.Delete(context.Background(), "att_1"); err != nil {
			t.Fatalf("%s: delete: %v", name, err)
		}
	}
	// A typed read still needs an object.
	c, _ := newTestClient(t, always(reply{Status: 204}))
	_, err := c.Metrics.List(context.Background(), "ab12")
	wantCode(t, err, CodeInvalidResponse, 0)
}

func TestANonJSONErrorBodyStillMapsToAnErrorWithItsStatus(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 502, Text: "<html>Bad gateway</html>"}))
	_, err := c.Metrics.List(context.Background(), "ab12")
	e := wantCode(t, err, "", 502)
	if e.Message != "HTTP 502" || string(e.Body) != "<html>Bad gateway</html>" {
		t.Fatalf("err = %#v", e)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		header     map[string]string
		code, msg  string
		retryAfter time.Duration
		hasRetry   bool
	}{
		{"code and message", 403, `{"code":"pings_closed","message":"closed"}`, nil, "pings_closed", "closed", 0, false},
		{"error key", 429, `{"success":false,"error":"cooldown_active","message":"wait","retry_after":5}`, nil, "cooldown_active", "wait", 5 * time.Second, true},
		{"code wins over error", 409, `{"code":"a","error":"b"}`, nil, "a", "a", 0, false},
		{"message falls back to the code", 422, `{"code":"invalid_target"}`, nil, "invalid_target", "invalid_target", 0, false},
		{"message falls back to the status", 500, `{}`, nil, "", "HTTP 500", 0, false},
		{"empty code ignored", 404, `{"code":"","message":"Resource not found."}`, nil, "", "Resource not found.", 0, false},
		{"Retry-After header", 429, `{"code":"rate_limited","message":"Too Many Attempts."}`, map[string]string{"Retry-After": "3"}, "rate_limited", "Too Many Attempts.", 3 * time.Second, true},
		{"body retry_after wins over the header", 429, `{"retry_after":2}`, map[string]string{"Retry-After": "30"}, "", "HTTP 429", 2 * time.Second, true},
		{"Retry-After zero is still a delay", 429, `{}`, map[string]string{"Retry-After": "0"}, "", "HTTP 429", 0, true},
		{"Retry-After as a date is not read", 429, `{}`, map[string]string{"Retry-After": "Wed, 21 Oct 2026 07:28:00 GMT"}, "", "HTTP 429", 0, false},
		{"fractional body retry_after", 429, `{"retry_after":1.5}`, nil, "", "HTTP 429", 1500 * time.Millisecond, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newTestClient(t, always(reply{Status: tc.status, Text: tc.body, Header: tc.header}))
			_, err := c.Metrics.List(context.Background(), "ab12")
			e := wantCode(t, err, tc.code, tc.status)
			if e.Message != tc.msg || e.RetryAfter != tc.retryAfter || e.HasRetryAfter != tc.hasRetry {
				t.Fatalf("message %q retryAfter %v/%v, want %q %v/%v", e.Message, e.RetryAfter, e.HasRetryAfter, tc.msg, tc.retryAfter, tc.hasRetry)
			}
			if string(e.Body) != tc.body {
				t.Fatalf("Body = %q", e.Body)
			}
		})
	}
}

func TestErrorDecodeBody(t *testing.T) {
	e := &Error{Body: []byte(`{"code":"claim_conflict","message":"Sam is already on it.","claim":{"status":"claimed","by":{"id":"u2","name":"Sam"},"at":1794146700,"late":false},"state":"running"}`)}
	var refusal LiveClaimRefusal
	if err := e.DecodeBody(&refusal); err != nil || refusal.Claim == nil || refusal.Claim.By.Name != "Sam" || refusal.State != "running" {
		t.Fatalf("refusal = %+v, %v", refusal, err)
	}
	if err := (&Error{}).DecodeBody(&refusal); err == nil {
		t.Fatal("an error without a body cannot be decoded")
	}
}

// --- URL building --------------------------------------------------------------------

func TestEscapeSegmentMatchesEncodeURIComponent(t *testing.T) {
	cases := map[string]string{
		"n/1 ?":             "n%2F1%20%3F",
		"ab 12":             "ab%2012",
		"a:b@c&d=e+f$g,h;i": "a%3Ab%40c%26d%3De%2Bf%24g%2Ch%3Bi",
		"!~*'()-_.":         "!~*'()-_.",
		"é":                 "%C3%A9",
		"😀":                 "%F0%9F%98%80",
		"..a":               "..a",
		"a%b":               "a%25b",
		"x#y":               "x%23y",
	}
	for in, want := range cases {
		got, err := escapeSegment(in)
		if err != nil || got != want {
			t.Errorf("escapeSegment(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", ".", ".."} {
		if _, err := escapeSegment(bad); err == nil {
			t.Errorf("escapeSegment(%q) must fail", bad)
		} else {
			wantCode(t, err, CodeInvalidRequest, 0)
		}
	}
}

func TestPathParametersOfDotsAndNothingAreRefusedBeforeAnyRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{}}))
	ctx := context.Background()
	attempts := []func() error{
		func() error { _, err := c.Live.Get(ctx, "AB12", ".."); return err },
		func() error { _, err := c.Approvals.Get(ctx, ".."); return err },
		func() error { _, err := c.Approvals.WaitForDecision(ctx, ".", WaitOptions{}); return err },
		func() error { _, err := c.Questions.Cancel(ctx, "."); return err },
		func() error { _, err := c.Questions.Get(ctx, ".."); return err },
		func() error { _, err := c.Metrics.List(ctx, ""); return err },
		func() error { _, err := c.Notifications.Get(ctx, ".."); return err },
		func() error { _, err := c.Broadcast(ctx, "..", PingInput{Message: "hi"}); return err },
	}
	for i, attempt := range attempts {
		wantCode(t, attempt(), CodeInvalidRequest, 0)
		if len(ft.all()) != 0 {
			t.Fatalf("attempt %d made a request", i)
		}
	}
	// Dots inside a segment are ordinary characters.
	ft.handler = always(reply{JSON: map[string]any{"id": "..a"}})
	if _, err := c.Approvals.Get(ctx, "..a"); err != nil {
		t.Fatal(err)
	}
	if got := ft.only(t).URI; got != "/api/agent/approvals/..a" {
		t.Fatalf("URI = %q", got)
	}
}

func TestBuildURLRefusesAbsoluteURLs(t *testing.T) {
	c, _ := newTestClient(t, always(reply{}))
	for _, path := range []string{"https://elsewhere.invalid/collect", "HTTP://elsewhere.invalid/", "javascript:alert(1)"} {
		if _, err := c.core.buildURL(path, nil); err == nil {
			t.Errorf("%q was accepted", path)
		} else {
			wantCode(t, err, CodeInvalidRequest, 0)
		}
	}
	got, err := c.core.buildURL("api/agent/rooms", nil)
	if err != nil || got != "https://api.pingroom.io/api/agent/rooms" {
		t.Fatalf("buildURL = %q, %v", got, err)
	}
}

func TestEscapedPathsReachTheWireIntact(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"id": "n/1 ?", "message": "x"}}))
	if _, err := c.Notifications.Get(context.Background(), "n/1 ?"); err != nil {
		t.Fatal(err)
	}
	if got := ft.only(t).URI; got != "/api/agent/notifications/n%2F1%20%3F" {
		t.Fatalf("URI = %q", got)
	}
}
