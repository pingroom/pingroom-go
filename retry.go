package pingroom

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// Wait-loop timing, the same as the TypeScript SDK and the CLI.
const (
	// longPollBuffer is the allowance over the server's hold time for a long-poll call's deadline.
	longPollBuffer = 10 * time.Second
	// defaultWaitSeconds is the server's default hold time.
	defaultWaitSeconds = 20

	// minPollInterval is the minimum spacing between the starts of two polls
	// of a wait route. Each route is throttled at 30 requests a minute per
	// human; a short or zero hold, or a proxy that answers early, would
	// otherwise let one loop exhaust it. 2100 ms keeps one loop under 30 a minute.
	minPollInterval = 2100 * time.Millisecond

	// transientBackoffBase is the first retry delay after a transient failure.
	transientBackoffBase = time.Second
	// minTransientBackoff is the smallest backoff base, whatever a caller asks
	// for: a persistent failure would otherwise retry in a tight loop (a base
	// of 0 never grows at all) against routes limited to 30 requests a minute.
	minTransientBackoff = 250 * time.Millisecond
	// transientBackoffCap is the ceiling on the exponential backoff (a server
	// Retry-After may ask for longer).
	transientBackoffCap = 30 * time.Second
	// maxTimer bounds any delay: the TypeScript SDK's timers cannot exceed it.
	maxTimer = 2147483647 * time.Millisecond

	// waitExpiryGrace is how long past the last-seen expires_at a wait keeps
	// retrying an unreachable API. The server reports "expired" once expires_at
	// passes, so after this the only outcome left is one that cannot be read.
	// It covers clock skew.
	waitExpiryGrace = 5 * time.Minute
	// waitUnknownExpiryOutage bounds an unbroken outage while no response has
	// carried an expires_at.
	waitUnknownExpiryOutage = 15 * time.Minute
)

// holdTimeout is the request deadline of a long poll: the hold time plus ten seconds.
func holdTimeout(seconds *int) time.Duration {
	s := defaultWaitSeconds
	if seconds != nil {
		s = *seconds
	}
	return time.Duration(s)*time.Second + longPollBuffer
}

// transientOf returns err as an *Error when it is a failure a read loop may
// retry: a dropped connection, a request deadline, a 429 (each wait route has
// its own 30/min bucket per human), or a 5xx. Everything else (401, 403, 404,
// 422, a refused redirect, a malformed response, the caller's cancellation) is
// permanent and must surface to the caller.
func transientOf(err error) *Error {
	var e *Error
	if !errors.As(err, &e) {
		return nil
	}
	if e.Code == CodeNetworkError || e.Code == CodeTimeout || e.Status == 429 || e.Status >= 500 {
		return e
	}
	return nil
}

// transientDelay is the delay before retrying after the failures-th
// consecutive transient failure: exponential from base, capped at 30 s. A
// server retry delay replaces the exponential step but is never waited for
// less than base. A base below minTransientBackoff is raised to it; a negative
// base falls back to the default.
func transientDelay(e *Error, failures int, base time.Duration) time.Duration {
	if base < 0 {
		base = transientBackoffBase
	}
	if base < minTransientBackoff {
		base = minTransientBackoff
	}
	if e.HasRetryAfter && e.RetryAfter >= 0 {
		return minDuration(maxTimer, maxDuration(e.RetryAfter, base))
	}
	limit := maxDuration(base, transientBackoffCap)
	d := base
	for step := 0; step < failures-1 && step < 30 && d < limit; step++ {
		d *= 2
	}
	return minDuration(maxTimer, minDuration(limit, d))
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

// pollConfig describes one bounded wait for an object to settle.
type pollConfig[T any] struct {
	// poll is one bounded long poll. Its errors are retried only when transient.
	poll func(ctx context.Context) ([]byte, error)
	// validate checks the answer's shape and decodes it; it returns an
	// invalid_response *Error otherwise.
	validate func(raw []byte) (T, error)
	// settled reports whether the validated value is terminal.
	settled func(T) bool
	// minInterval is the minimum time between the starts of two polls.
	minInterval time.Duration
	// expiresAt returns the value's expires_at (an ISO time), or "".
	expiresAt func(T) string
	// what names what is waited on in the give-up message, e.g. "approval a1".
	what string
	// onRetry is called before each retry of a transient failure; attempt
	// counts consecutive failures from 1. A non-nil return ends the wait.
	onRetry func(err *Error, attempt int) error
}

func parseTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func unavailable(last *Error, since time.Time, what string) *Error {
	reason := last.Code
	if last.Status > 0 {
		reason = "HTTP " + strconv.Itoa(last.Status)
	}
	if reason == "" {
		reason = "network error"
	}
	return &Error{
		Code:    CodeUnavailable,
		Message: "PingRoom unavailable since " + since.UTC().Format("2006-01-02T15:04:05.000Z") + " (" + reason + "); stopped waiting for " + what + ".",
		cause:   last,
	}
}

// pollUntilSettled is the shared human-in-the-loop wait loop. It polls until a
// validated answer is terminal; retries transient failures with backoff;
// returns the context's error once it ends. An answer that fails validation is
// never returned as an outcome.
//
// The retries are bounded even without a deadline on ctx. Once only failures
// have come back since the last valid answer, and the last-seen expires_at
// plus waitExpiryGrace has passed (or, before any expires_at was seen, after
// waitUnknownExpiryOutage of unbroken failures), the wait fails with
// CodeUnavailable, the last failure as its cause.
func pollUntilSettled[T any](ctx context.Context, clk clock, cfg pollConfig[T]) (T, error) {
	var zero T
	failures := 0
	var failingSince time.Time
	var deadline time.Time // expires_at plus grace, from the last valid answer that carried one
	for {
		if err := ctxErr(ctx); err != nil {
			return zero, err
		}
		startedAt := clk.now()
		var (
			value T
			err   error
		)
		raw, err := cfg.poll(ctx)
		if err == nil {
			value, err = cfg.validate(raw)
		}
		if err != nil {
			if cerr := ctxErr(ctx); cerr != nil {
				return zero, cerr
			}
			terr := transientOf(err)
			if terr == nil {
				return zero, err
			}
			failures++
			if failingSince.IsZero() {
				failingSince = clk.now()
			}
			limit := deadline
			if limit.IsZero() {
				limit = failingSince.Add(waitUnknownExpiryOutage)
			}
			remaining := limit.Sub(clk.now())
			if remaining <= 0 {
				return zero, unavailable(terr, failingSince, cfg.what)
			}
			if cfg.onRetry != nil {
				if rerr := cfg.onRetry(terr, failures); rerr != nil {
					return zero, rerr
				}
			}
			// A fast failure still consumes a poll. Keep retries spaced even
			// when a pending answer between failures resets the backoff.
			delay := maxDuration(transientDelay(terr, failures, transientBackoffBase), cfg.minInterval-clk.now().Sub(startedAt))
			// Do not retry earlier than the interval or Retry-After just to fit
			// the outage bound. Wait out the budget, then stop without another request.
			if delay > remaining {
				if serr := clk.sleep(ctx, remaining); serr != nil {
					return zero, serr
				}
				return zero, unavailable(terr, failingSince, cfg.what)
			}
			if serr := clk.sleep(ctx, delay); serr != nil {
				return zero, serr
			}
			continue
		}
		failures = 0
		failingSince = time.Time{}
		if cfg.expiresAt != nil {
			if expiry, ok := parseTime(cfg.expiresAt(value)); ok {
				deadline = expiry.Add(waitExpiryGrace)
			}
		}
		if cfg.settled(value) {
			return value, nil
		}
		// Yield between polls so cancellation and deadlines can run, and keep
		// the polls a floor apart.
		if serr := clk.sleep(ctx, maxDuration(0, cfg.minInterval-clk.now().Sub(startedAt))); serr != nil {
			return zero, serr
		}
	}
}

// WaitOptions tunes the blocking waits (ApprovalsService.WaitForDecision,
// QuestionsService.WaitForAnswer, HandoffsService.WaitForResult).
//
// Network errors, request timeouts, 429 and 5xx are retried with backoff,
// honouring Retry-After. The retries stop with an *Error with CodeUnavailable
// (the last failure as its cause) once only failures have come back since the
// last valid answer and the last-seen expires_at is more than 5 minutes past,
// or, before any expires_at was seen, after 15 minutes of unbroken failures.
// The wait ends with the context's error when ctx ends first.
type WaitOptions struct {
	// TimeoutSeconds is how long the server holds each poll (0 to 30; the
	// default is 20; a handoff caps at 25). Polls start at least 2.1 s apart
	// whatever it is, so a short hold stays under the route's 30-per-minute
	// limit. Nil uses the default.
	TimeoutSeconds *int
	// OnRetry, when set, is called before each retry of a transient failure,
	// with that failure and the number of consecutive failures so far (1 on
	// the first). Returning an error ends the wait with that error.
	OnRetry func(err *Error, attempt int) error
}
