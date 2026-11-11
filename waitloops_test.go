package pingroom

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The three human-in-the-loop wait loops share one engine; every test below
// runs against each of them, in fake time, with the scenarios of the
// TypeScript SDK's wait-loops-* tests.

type loopCase struct {
	name    string
	what    string
	path    string
	pending func(expiresAt any) map[string]any
	done    map[string]any
	// run starts the wait and returns the raw object it resolved with.
	run func(c *Client, ctx context.Context, o WaitOptions) (json.RawMessage, error)
	// stateField is the field the answer's state lives in.
	stateField string
}

func loopCases() []loopCase {
	return []loopCase{
		{
			name: "approvals.WaitForDecision", what: "approval appr-1", path: "/api/agent/approvals/appr-1/wait", stateField: "status",
			pending: func(expiresAt any) map[string]any {
				return map[string]any{"id": "appr-1", "status": "pending", "decision": nil, "decided_at": nil, "expires_at": expiresAt}
			},
			done: map[string]any{"id": "appr-1", "status": "decided", "decision": "approve", "decided_at": "2026-10-27T10:00:00+00:00", "expires_at": nil},
			run: func(c *Client, ctx context.Context, o WaitOptions) (json.RawMessage, error) {
				a, err := c.Approvals.WaitForDecision(ctx, "appr-1", o)
				if err != nil {
					return nil, err
				}
				return a.Raw, nil
			},
		},
		{
			name: "questions.WaitForAnswer", what: "question q-1", path: "/api/agent/questions/q-1/wait", stateField: "state",
			pending: func(expiresAt any) map[string]any {
				return map[string]any{"id": "q-1", "kind": "question", "state": "pending", "answer": nil, "expires_at": expiresAt}
			},
			done: map[string]any{"id": "q-1", "kind": "question", "state": "answered", "answer": map[string]any{"value": "ship", "label": "Ship"}, "expires_at": nil},
			run: func(c *Client, ctx context.Context, o WaitOptions) (json.RawMessage, error) {
				q, err := c.Questions.WaitForAnswer(ctx, "q-1", o)
				if err != nil {
					return nil, err
				}
				return q.Raw, nil
			},
		},
		{
			name: "handoffs.WaitForResult", what: "handoff h-1", path: "/api/agent/handoffs/h-1/wait", stateField: "state",
			pending: func(expiresAt any) map[string]any {
				return map[string]any{"id": "h-1", "kind": "ack", "state": "open", "expires_at": expiresAt}
			},
			done: map[string]any{"id": "h-1", "kind": "ack", "state": "acked", "acked_at": "2026-10-27T10:00:00+00:00", "expires_at": nil},
			run: func(c *Client, ctx context.Context, o WaitOptions) (json.RawMessage, error) {
				h, err := c.Handoffs.WaitForResult(ctx, "h-1", o)
				if err != nil {
					return nil, err
				}
				return h.Raw, nil
			},
		},
	}
}

var unavailable503 = reply{Status: 503, Text: "<html>Service Unavailable</html>"}

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// loopClient builds a client on a fake clock whose answer to the n-th
// request (1-based) is respond(n, elapsed).
func loopClient(t *testing.T, respond func(n int, elapsed time.Duration) reply) (*Client, *fakeTransport, *fakeClock) {
	t.Helper()
	fc := newFakeClock()
	n := 0
	c, ft := newTestClient(t, func(*rec) reply {
		n++
		return respond(n, fc.elapsed())
	}, withClock(fc))
	return c, ft, fc
}

func offsets(ft *fakeTransport, fc *fakeClock) []int {
	var out []int
	for _, r := range ft.all() {
		out = append(out, int(r.At.Sub(fc.start).Milliseconds()))
	}
	return out
}

func TestTheOutageBoundsMatchTheCLI(t *testing.T) {
	if waitExpiryGrace != 5*time.Minute || waitUnknownExpiryOutage != 15*time.Minute {
		t.Fatalf("bounds = %v, %v", waitExpiryGrace, waitUnknownExpiryOutage)
	}
	if minPollInterval != 2100*time.Millisecond || transientBackoffBase != time.Second || minTransientBackoff != 250*time.Millisecond || transientBackoffCap != 30*time.Second {
		t.Fatal("wait-loop timing drifted from the TypeScript SDK")
	}
}

func assertGaveUp(t *testing.T, loop loopCase, err error, wantReason string) *Error {
	t.Helper()
	e := wantCode(t, err, CodeUnavailable, 0)
	if !errorsIs(err, ErrUnavailable) {
		t.Fatal("errors.Is(ErrUnavailable) is false")
	}
	cause := asError(t, e.Unwrap())
	if !strings.Contains(e.Message, "stopped waiting for "+loop.what) || !strings.Contains(e.Message, "("+wantReason+")") {
		t.Fatalf("message = %q", e.Message)
	}
	_ = cause
	return e
}

func TestWaitLoopsGiveUpAfter15MinutesOfUnbrokenFailuresWhenNoExpiryWasSeen(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, fc := loopClient(t, func(int, time.Duration) reply { return unavailable503 })
			_, err := loop.run(c, context.Background(), WaitOptions{})
			e := assertGaveUp(t, loop, err, "HTTP 503")
			if cause := asError(t, e.Unwrap()); cause.Status != 503 {
				t.Fatalf("cause = %v", cause)
			}
			if !strings.Contains(e.Message, "since "+iso(fc.start)+" (HTTP 503)") {
				t.Fatalf("message = %q", e.Message)
			}
			if fc.elapsed() != 15*time.Minute {
				t.Fatalf("gave up after %v", fc.elapsed())
			}
			// If the next backoff will not fit, give up at the bound without an early retry.
			last := ft.all()[len(ft.all())-1]
			if fc.t.Sub(last.At) > 30*time.Second {
				t.Fatalf("waited %v after the last request", fc.t.Sub(last.At))
			}
		})
	}
}

func TestWaitLoopsGiveUpAtTheLastSeenExpiryPlusFiveMinutes(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			// Expiry 30 minutes out: the bound is 35, past the 15-minute unknown-expiry cap.
			var expiresAt time.Time
			c, _, fc := loopClient(t, func(n int, _ time.Duration) reply {
				if n == 1 {
					return reply{JSON: loop.pending(iso(expiresAt))}
				}
				return unavailable503
			})
			expiresAt = fc.start.Add(30 * time.Minute)
			_, err := loop.run(c, context.Background(), WaitOptions{})
			wantCode(t, err, CodeUnavailable, 0)
			if fc.elapsed() != 35*time.Minute {
				t.Fatalf("gave up at +%v", fc.elapsed())
			}
		})
	}
}

func TestWaitLoopsWithAnExpirySoonGiveUpBeforeThe15MinuteCap(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			var expiresAt time.Time
			c, _, fc := loopClient(t, func(n int, _ time.Duration) reply {
				if n == 1 {
					return reply{JSON: loop.pending(iso(expiresAt))}
				}
				return reply{Err: errors.New("fetch failed")}
			})
			expiresAt = fc.start.Add(time.Minute)
			_, err := loop.run(c, context.Background(), WaitOptions{})
			e := assertGaveUp(t, loop, err, "network_error")
			if cause := asError(t, e.Unwrap()); cause.Code != CodeNetworkError {
				t.Fatalf("cause = %v", cause)
			}
			if fc.elapsed() != 6*time.Minute {
				t.Fatalf("gave up at +%v", fc.elapsed())
			}
		})
	}
}

func TestWaitLoopsRestartTheOutageClockAfterAnyValidResponse(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			// 10 min of 503, one pending read with no expiry, 10 more min of 503,
			// then the outcome. No unbroken 15-minute outage, so the wait never gives up.
			recovered := false
			c, _, fc := loopClient(t, func(n int, elapsed time.Duration) reply {
				if elapsed < 10*time.Minute {
					return unavailable503
				}
				if !recovered {
					recovered = true
					return reply{JSON: loop.pending(nil)}
				}
				if elapsed < 21*time.Minute {
					return unavailable503
				}
				return reply{JSON: loop.done}
			})
			raw, err := loop.run(c, context.Background(), WaitOptions{})
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, raw, mustJSON(t, loop.done))
			if fc.elapsed() < 21*time.Minute {
				t.Fatalf("finished at +%v", fc.elapsed())
			}
		})
	}
}

func TestWaitLoopsReportEachRetryToOnRetryWithTheConsecutiveAttemptNumber(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			script := []reply{unavailable503, unavailable503, {JSON: loop.pending(nil)}, unavailable503, {JSON: loop.done}}
			c, _, _ := loopClient(t, func(n int, _ time.Duration) reply { return script[min(n, len(script))-1] })
			var seen [][2]int
			_, err := loop.run(c, context.Background(), WaitOptions{OnRetry: func(e *Error, attempt int) error {
				seen = append(seen, [2]int{e.Status, attempt})
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			// The count restarts after the pending read in the middle.
			if len(seen) != 3 || seen[0] != [2]int{503, 1} || seen[1] != [2]int{503, 2} || seen[2] != [2]int{503, 1} {
				t.Fatalf("seen = %v", seen)
			}
		})
	}
}

func TestWaitLoopsEndWithTheErrorOnRetryReturns(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, _ := loopClient(t, func(int, time.Duration) reply { return unavailable503 })
			stop := errors.New("three strikes")
			_, err := loop.run(c, context.Background(), WaitOptions{OnRetry: func(_ *Error, attempt int) error {
				if attempt == 3 {
					return stop
				}
				return nil
			}})
			if err != stop || len(ft.all()) != 3 {
				t.Fatalf("err = %v, requests = %d", err, len(ft.all()))
			}
		})
	}
}

func TestWaitLoopsStayBelow30PollsAMinuteAcrossAlternatingFailuresAndPendingAnswers(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, fc := loopClient(t, func(n int, _ time.Duration) reply {
				if n%2 == 1 {
					return unavailable503
				}
				return reply{JSON: loop.pending(nil)}
			})
			ctx, cancel := context.WithCancelCause(context.Background())
			reason := errors.New("one minute elapsed")
			fc.at(time.Minute, func() { cancel(reason) })
			_, err := loop.run(c, ctx, WaitOptions{TimeoutSeconds: Int(0)})
			if err != reason || fc.elapsed() != time.Minute {
				t.Fatalf("err = %v at %v", err, fc.elapsed())
			}
			if len(ft.all()) != 29 {
				t.Fatalf("requests = %d: one loop must not exhaust the shared 30/minute wait bucket", len(ft.all()))
			}
			for _, g := range gaps(ft.all()) {
				if g < 2100 || g >= 2200 {
					t.Fatalf("poll gaps = %v", gaps(ft.all()))
				}
			}
		})
	}
}

func TestWaitLoopsAbortDuringTheRetryIntervalWithoutAnotherRequest(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, fc := loopClient(t, func(int, time.Duration) reply { return unavailable503 })
			ctx, cancel := context.WithCancelCause(context.Background())
			reason := errors.New("caller deadline")
			fc.at(1500*time.Millisecond, func() { cancel(reason) })
			_, err := loop.run(c, ctx, WaitOptions{})
			if err != reason || fc.elapsed() != 1500*time.Millisecond || len(ft.all()) != 1 {
				t.Fatalf("err = %v at %v after %d requests", err, fc.elapsed(), len(ft.all()))
			}
		})
	}
}

func TestWaitLoopsStopAtTheOutageDeadlineWithoutAnEarlyRetry(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			var expiry string
			c, ft, fc := loopClient(t, func(n int, _ time.Duration) reply {
				if n == 1 {
					return reply{JSON: loop.pending(expiry)}
				}
				return unavailable503
			})
			deadline := fc.start.Add(2500 * time.Millisecond)
			expiry = iso(deadline.Add(-waitExpiryGrace))
			_, err := loop.run(c, context.Background(), WaitOptions{})
			wantCode(t, err, CodeUnavailable, 0)
			if fc.t != deadline || !equalInts(offsets(ft, fc), []int{0, 2100}) {
				t.Fatalf("stopped at %v, requests at %v", fc.elapsed(), offsets(ft, fc))
			}
		})
	}
}

func TestWaitLoopsRetryAtTheOutageDeadlineWhenTheFullIntervalFits(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			var expiry string
			c, ft, fc := loopClient(t, func(n int, _ time.Duration) reply {
				if n == 1 {
					return reply{JSON: loop.pending(expiry)}
				}
				return unavailable503
			})
			deadline := fc.start.Add(4200 * time.Millisecond)
			expiry = iso(deadline.Add(-waitExpiryGrace))
			_, err := loop.run(c, context.Background(), WaitOptions{})
			wantCode(t, err, CodeUnavailable, 0)
			if fc.t != deadline || !equalInts(offsets(ft, fc), []int{0, 2100, 4200}) {
				t.Fatalf("stopped at %v, requests at %v", fc.elapsed(), offsets(ft, fc))
			}
		})
	}
}

func TestWaitLoopsPreserveCallerCancellationWhileWaitingOutTheOutageBudget(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			var expiry string
			c, ft, fc := loopClient(t, func(n int, _ time.Duration) reply {
				if n == 1 {
					return reply{JSON: loop.pending(expiry)}
				}
				return unavailable503
			})
			expiry = iso(fc.start.Add(2500*time.Millisecond - waitExpiryGrace))
			ctx, cancel := context.WithCancelCause(context.Background())
			reason := errors.New("caller stopped before outage deadline")
			fc.at(2300*time.Millisecond, func() { cancel(reason) })
			_, err := loop.run(c, ctx, WaitOptions{})
			if err != reason || fc.elapsed() != 2300*time.Millisecond || !equalInts(offsets(ft, fc), []int{0, 2100}) {
				t.Fatalf("err = %v at %v, requests at %v", err, fc.elapsed(), offsets(ft, fc))
			}
		})
	}
}

func TestWaitLoopsStartPollsAtLeast2100msApartWhenTheServerAnswersPendingAtOnce(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, fc := loopClient(t, func(n int, _ time.Duration) reply {
				if n < 4 {
					return reply{JSON: loop.pending(nil)}
				}
				return reply{JSON: loop.done}
			})
			if _, err := loop.run(c, context.Background(), WaitOptions{}); err != nil {
				t.Fatal(err)
			}
			if !equalInts(offsets(ft, fc), []int{0, 2100, 4200, 6300}) {
				t.Fatalf("requests at %v", offsets(ft, fc))
			}
		})
	}
}

func TestATerminalAnswerReturnsAtOnceWithoutApplyingThePollInterval(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, fc := loopClient(t, func(int, time.Duration) reply { return reply{JSON: loop.done} })
			raw, err := loop.run(c, context.Background(), WaitOptions{})
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, raw, mustJSON(t, loop.done))
			if fc.elapsed() != 0 || len(ft.all()) != 1 {
				t.Fatalf("elapsed %v after %d requests", fc.elapsed(), len(ft.all()))
			}
			if r := ft.all()[0]; r.Method != "GET" || r.Path != loop.path {
				t.Fatalf("request = %s %s", r.Method, r.URI)
			}
		})
	}
}

func TestWaitLoopsSendTheHoldTimeoutOnlyWhenAsked(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, _ := loopClient(t, func(int, time.Duration) reply { return reply{JSON: loop.done} })
			if _, err := loop.run(c, context.Background(), WaitOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := loop.run(c, context.Background(), WaitOptions{TimeoutSeconds: Int(3)}); err != nil {
				t.Fatal(err)
			}
			calls := ft.all()
			if calls[0].Query.Has("timeout") || calls[1].Query.Get("timeout") != "3" {
				t.Fatalf("queries = %v, %v", calls[0].Query, calls[1].Query)
			}
		})
	}
}

func TestWaitLoopsRefuseAMalformed2xxInsteadOfReturningItAsAnOutcome(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			withState := func(state any) map[string]any {
				m := map[string]any{}
				for k, v := range loop.done {
					m[k] = v
				}
				if state == nil {
					delete(m, loop.stateField)
				} else {
					m[loop.stateField] = state
				}
				return m
			}
			someoneElse := withState("")
			delete(someoneElse, loop.stateField)
			for k, v := range loop.done {
				someoneElse[k] = v
			}
			someoneElse["id"] = "someone-else"
			bodies := []string{
				"<html>captive portal</html>", "{}", "[]", `"text"`, "null",
				mustJSON(t, someoneElse),
				mustJSON(t, withState("approved")),
				mustJSON(t, withState(nil)),
				mustJSON(t, withState(7)),
			}
			for _, body := range bodies {
				c, ft, _ := loopClient(t, func(int, time.Duration) reply { return reply{Text: body} })
				_, err := loop.run(c, context.Background(), WaitOptions{})
				wantCode(t, err, CodeInvalidResponse, 0)
				if len(ft.all()) != 1 {
					t.Fatalf("%s: a malformed response was polled again (%d requests)", body, len(ft.all()))
				}
			}
		})
	}
}

func TestWaitLoopsAcceptTheRequestedIDInEitherCase(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			done := map[string]any{}
			for k, v := range loop.done {
				done[k] = v
			}
			done["id"] = strings.ToUpper(loop.done["id"].(string))
			c, _, _ := loopClient(t, func(int, time.Duration) reply { return reply{JSON: done} })
			raw, err := loop.run(c, context.Background(), WaitOptions{})
			if err != nil || !strings.Contains(string(raw), strings.ToUpper(loop.done["id"].(string))) {
				t.Fatalf("raw = %s, err = %v", raw, err)
			}
		})
	}
}

func TestEveryWaitLoopRetriesA429AfterItsRetryAfterThenReturnsTheOutcome(t *testing.T) {
	cases := []struct {
		name string
		rep  reply
		want int
	}{
		{"header 1 s (the poll floor wins)", reply{Status: 429, Header: map[string]string{"Retry-After": "1"}, JSON: map[string]any{"code": "rate_limited", "message": "Too Many Attempts."}}, 2100},
		{"header 3 s", reply{Status: 429, Header: map[string]string{"Retry-After": "3"}, JSON: map[string]any{"code": "rate_limited"}}, 3000},
		{"body 3 s", reply{Status: 429, JSON: map[string]any{"code": "rate_limited", "retry_after": 3}}, 3000},
		{"another 429 code", reply{Status: 429, Header: map[string]string{"Retry-After": "4"}, JSON: map[string]any{"code": "public_room_rate_limited"}}, 4000},
	}
	for _, loop := range loopCases() {
		for _, tc := range cases {
			t.Run(loop.name+"/"+tc.name, func(t *testing.T) {
				c, ft, fc := loopClient(t, func(n int, _ time.Duration) reply {
					if n == 1 {
						return tc.rep
					}
					return reply{JSON: loop.done}
				})
				if _, err := loop.run(c, context.Background(), WaitOptions{}); err != nil {
					t.Fatal(err)
				}
				if !equalInts(offsets(ft, fc), []int{0, tc.want}) {
					t.Fatalf("requests at %v", offsets(ft, fc))
				}
			})
		}
	}
}

func TestEveryWaitLoopRetriesA5xxAndADroppedConnectionWithBackoff(t *testing.T) {
	for _, loop := range loopCases() {
		for name, failure := range map[string]reply{"503": unavailable503, "dropped": {Err: errors.New("fetch failed")}} {
			t.Run(loop.name+"/"+name, func(t *testing.T) {
				c, ft, fc := loopClient(t, func(n int, _ time.Duration) reply {
					if n == 1 {
						return failure
					}
					return reply{JSON: loop.done}
				})
				if _, err := loop.run(c, context.Background(), WaitOptions{}); err != nil {
					t.Fatal(err)
				}
				if len(ft.all()) != 2 || fc.elapsed() < time.Second {
					t.Fatalf("requests = %d, elapsed %v", len(ft.all()), fc.elapsed())
				}
			})
		}
	}
}

func TestEveryWaitLoopReturnsAPermanentFailureAtOnce(t *testing.T) {
	for _, loop := range loopCases() {
		for _, status := range []int{401, 403, 404, 422} {
			t.Run(loop.name+"/"+strconv.Itoa(status), func(t *testing.T) {
				c, ft, _ := loopClient(t, func(int, time.Duration) reply {
					return reply{Status: status, JSON: map[string]any{"message": "HTTP " + strconv.Itoa(status)}}
				})
				_, err := loop.run(c, context.Background(), WaitOptions{})
				wantCode(t, err, "", status)
				if len(ft.all()) != 1 {
					t.Fatalf("requests = %d", len(ft.all()))
				}
			})
		}
	}
}

func TestWaitLoopsHonourAContextDeadlineToo(t *testing.T) {
	for _, loop := range loopCases() {
		t.Run(loop.name, func(t *testing.T) {
			c, ft, _ := loopClient(t, func(int, time.Duration) reply { return reply{JSON: loop.pending(nil)} })
			ctx, cancel := context.WithCancel(context.Background())
			n := 0
			ft.handler = func(*rec) reply {
				n++
				if n == 2 {
					cancel()
				}
				return reply{JSON: loop.pending(nil)}
			}
			_, err := loop.run(c, ctx, WaitOptions{})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v", err)
			}
			if len(ft.all()) != 2 {
				t.Fatalf("requests = %d", len(ft.all()))
			}
		})
	}
}

func TestWaitLoopsRefuseAnEmptyIDBeforeAnyRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{}), withClock(newFakeClock()))
	ctx := context.Background()
	for _, err := range []error{
		func() error { _, err := c.Approvals.WaitForDecision(ctx, " ", WaitOptions{}); return err }(),
		func() error { _, err := c.Questions.WaitForAnswer(ctx, "", WaitOptions{}); return err }(),
		func() error { _, err := c.Handoffs.WaitForResult(ctx, "..", WaitOptions{}); return err }(),
	} {
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused id made a request")
	}
}

func TestApprovalWaitRefusesWhatAGateCouldNotActOn(t *testing.T) {
	decided := map[string]any{"id": "appr-1", "status": "decided", "decision": "approve", "decided_at": "2026-10-27T10:00:00+00:00"}
	pending := map[string]any{"id": "appr-1", "status": "pending", "decision": nil, "decided_at": nil}
	with := func(base map[string]any, k string, v any) map[string]any {
		m := map[string]any{}
		for key, val := range base {
			m[key] = val
		}
		if v == "__delete" {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}
	for _, body := range []map[string]any{
		with(decided, "decision", nil),
		with(decided, "decision", ""),
		with(pending, "decided_at", "2026-10-27T10:00:00+00:00"),
		with(decided, "decided_at", "__delete"),
		with(decided, "decided_at", 5),
	} {
		c, _, _ := loopClient(t, func(int, time.Duration) reply { return reply{JSON: body} })
		_, err := c.Approvals.WaitForDecision(context.Background(), "appr-1", WaitOptions{})
		wantCode(t, err, CodeInvalidResponse, 0)
	}
	for _, status := range []string{"decided", "expired", "cancelled"} {
		body := map[string]any{"id": "appr-1", "status": status, "decision": nil, "decided_at": nil}
		if status == "decided" {
			body["decision"] = "deny"
		}
		c, _, fc := loopClient(t, func(int, time.Duration) reply { return reply{JSON: body} })
		a, err := c.Approvals.WaitForDecision(context.Background(), "appr-1", WaitOptions{})
		if err != nil || a.Status != status || fc.elapsed() != 0 {
			t.Fatalf("%s: %v, %v", status, a, err)
		}
	}
}

func TestHandoffTerminalStatesStopTheWaitAndNegativeAnswersAreSuccess(t *testing.T) {
	for _, state := range []string{"acked", "answered", "expired", "cancelled"} {
		body := map[string]any{"id": "h4", "kind": "question", "state": state, "answer": map[string]any{"value": "hold", "label": "Hold"}}
		c, ft, _ := loopClient(t, func(int, time.Duration) reply { return reply{JSON: body} })
		h, err := c.Handoffs.WaitForResult(context.Background(), "h4", WaitOptions{TimeoutSeconds: Int(5)})
		if err != nil || h.State != state || len(ft.all()) != 1 {
			t.Fatalf("%s: %v, %v", state, h, err)
		}
		if state == "answered" && *h.Answer.Value != "hold" {
			t.Fatalf("answer = %+v", h.Answer)
		}
	}
	// Non-terminal states keep waiting.
	n := 0
	c, ft, _ := loopClient(t, func(int, time.Duration) reply {
		n++
		state := "pending"
		if n == 2 {
			state = "answered"
		}
		return reply{JSON: map[string]any{"id": "h4", "kind": "question", "state": state}}
	})
	if h, err := c.Handoffs.WaitForResult(context.Background(), "h4", WaitOptions{}); err != nil || h.State != "answered" || len(ft.all()) != 2 {
		t.Fatalf("%v, %v", h, err)
	}
}

// --- classification and delays ---------------------------------------------------------------

func TestTransientFailureClassificationMatchesThePairingAndCLIRetrySet(t *testing.T) {
	transient := []*Error{
		{Code: CodeNetworkError}, timeoutError(), {Status: 429, Code: "public_room_rate_limited"}, {Status: 502}, {Status: 500}, {Status: 599},
	}
	for _, e := range transient {
		if transientOf(e) == nil {
			t.Errorf("%v must be transient", e)
		}
	}
	permanent := []*Error{
		{Status: 400}, {Status: 401}, {Status: 403}, {Status: 404}, {Status: 409}, {Status: 422},
		{Code: CodeInvalidResponse}, {Code: CodeRedirectRefused, Status: 307}, {Code: CodeInvalidRequest},
	}
	for _, e := range permanent {
		if transientOf(e) != nil {
			t.Errorf("%v must not be transient", e)
		}
	}
	for _, err := range []error{errors.New("plain"), context.Canceled, context.DeadlineExceeded} {
		if transientOf(err) != nil {
			t.Errorf("%v must not be transient", err)
		}
	}
}

func TestTransientBackoffDoublesToA30sCapAndYieldsToARetryAfter(t *testing.T) {
	e := &Error{Status: 503}
	ms := func(d time.Duration) int { return int(d / time.Millisecond) }
	var got []int
	for _, n := range []int{1, 2, 3, 4, 5, 6, 7, 50} {
		got = append(got, ms(transientDelay(e, n, transientBackoffBase)))
	}
	if !equalInts(got, []int{1000, 2000, 4000, 8000, 16000, 30000, 30000, 30000}) {
		t.Fatalf("delays = %v", got)
	}
	got = nil
	for _, n := range []int{1, 2, 3} {
		got = append(got, ms(transientDelay(e, n, 400*time.Millisecond)))
	}
	if !equalInts(got, []int{400, 800, 1600}) {
		t.Fatalf("delays = %v", got)
	}
	throttled := &Error{Status: 429, RetryAfter: 42 * time.Second, HasRetryAfter: true}
	if transientDelay(throttled, 1, transientBackoffBase) != 42*time.Second || transientDelay(throttled, 9, transientBackoffBase) != 42*time.Second {
		t.Fatal("a server retry delay replaces the exponential step")
	}
	// Retry-After: 0 must not turn into a tight loop.
	if got := transientDelay(&Error{Status: 429, HasRetryAfter: true}, 1, transientBackoffBase); got != time.Second {
		t.Fatalf("Retry-After 0 delay = %v", got)
	}
	// A negative retry delay is not a delay.
	if got := transientDelay(&Error{Status: 429, RetryAfter: -time.Second, HasRetryAfter: true}, 2, transientBackoffBase); got != 2*time.Second {
		t.Fatalf("negative Retry-After delay = %v", got)
	}
}

func TestEveryBackoffBaseIsFlooredAt250msAndDoublesUntilTheCap(t *testing.T) {
	e := &Error{Status: 503}
	doubling := []int{250, 500, 1000, 2000, 4000, 8000, 16000, 30000, 30000, 30000}
	for _, base := range []time.Duration{0, 1, 10 * time.Millisecond, 249 * time.Millisecond, 250 * time.Millisecond} {
		var got []int
		for _, n := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 100} {
			got = append(got, int(transientDelay(e, n, base)/time.Millisecond))
		}
		if !equalInts(got, doubling) {
			t.Fatalf("base %v: %v", base, got)
		}
		if d := transientDelay(&Error{Status: 429, HasRetryAfter: true}, 1, base); d != 250*time.Millisecond {
			t.Fatalf("base %v: Retry-After 0 = %v", base, d)
		}
	}
	if d := transientDelay(&Error{Status: 429, RetryAfter: 3 * time.Second, HasRetryAfter: true}, 1, 0); d != 3*time.Second {
		t.Fatalf("delay = %v", d)
	}
	var got []int
	for _, n := range []int{1, 2, 3, 4, 5, 6, 7} {
		got = append(got, int(transientDelay(e, n, 300*time.Millisecond)/time.Millisecond))
	}
	if !equalInts(got, []int{300, 600, 1200, 2400, 4800, 9600, 19200}) {
		t.Fatalf("delays = %v", got)
	}
	// A base past the cap stays put.
	for _, n := range []int{1, 2, 3} {
		if d := transientDelay(e, n, time.Minute); d != time.Minute {
			t.Fatalf("delay = %v", d)
		}
	}
	// A nonsense base falls back to the default, not to the floor.
	if d := transientDelay(e, 1, -5*time.Second); d != time.Second {
		t.Fatalf("delay = %v", d)
	}
}
