package pingroom

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Error is the error every failing call returns. It carries the HTTP status,
// the API's machine-readable code and the response body, so callers can branch
// on Code (or Status) instead of matching message text.
//
// Use errors.As to reach it and errors.Is to test for a kind of failure:
//
//	var apiErr *pingroom.Error
//	if errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests {
//		time.Sleep(apiErr.RetryAfter)
//	}
//	if errors.Is(err, pingroom.ErrTimeout) { ... }
//	if errors.Is(err, &pingroom.Error{Code: pingroom.CodeRoomNotGranted}) { ... }
//
// An Error never contains the agent token or a webhook URL.
//
// When the caller's own context is cancelled or its deadline passes, the call
// returns that context's error (context.Canceled, context.DeadlineExceeded or
// the cancellation cause) and not an *Error. The SDK's own request deadline
// (see WithTimeout) is an *Error with Code CodeTimeout.
type Error struct {
	// Status is the HTTP status, or 0 for a failure that happened on the client
	// side (a refused input, a timeout, a network failure).
	Status int
	// Code is the API's machine code (the body's "code", else its "error"), or
	// a client-side code such as CodeInvalidRequest. It is "" when the API sent
	// none (for example a plain 404 or a proxy's 502).
	Code string
	// Message is the server's message, or Code, or "HTTP <status>".
	Message string
	// RetryAfter is how long the API asked the caller to wait before retrying,
	// from the body's retry_after (seconds) or the Retry-After header. It is
	// only meaningful when HasRetryAfter is true.
	RetryAfter time.Duration
	// HasRetryAfter reports whether the API gave a retry delay at all, so a
	// delay of zero can be told from none.
	HasRetryAfter bool
	// Body is the raw response body (not necessarily JSON), or, for a few
	// client-side errors, a small JSON object describing the failure. It holds
	// no credentials. It is nil for most client-side errors.
	Body []byte

	cause error
}

// Error implements the error interface.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("pingroom: ")
	b.WriteString(e.Message)
	switch {
	case e.Status > 0 && e.Code != "" && e.Code != e.Message:
		fmt.Fprintf(&b, " (HTTP %d, %s)", e.Status, e.Code)
	case e.Status > 0:
		fmt.Fprintf(&b, " (HTTP %d)", e.Status)
	case e.Code != "" && e.Code != e.Message:
		fmt.Fprintf(&b, " (%s)", e.Code)
	}
	return b.String()
}

// Unwrap returns the underlying failure, for example the network error behind
// a CodeNetworkError, or the last failure behind a CodeUnavailable.
func (e *Error) Unwrap() error { return e.cause }

// Is makes errors.Is(err, target) work for an *Error target: it matches when
// every non-zero Status and Code of the target equals the error's. The
// sentinels ErrTimeout, ErrNetwork and the like are such targets.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok || t == nil || (t.Status == 0 && t.Code == "") {
		return false
	}
	return (t.Status == 0 || t.Status == e.Status) && (t.Code == "" || t.Code == e.Code)
}

// Timeout reports whether the SDK's own request deadline (WithTimeout) passed.
// It makes *Error satisfy the Timeout() bool convention of net.Error.
func (e *Error) Timeout() bool { return e.Code == CodeTimeout }

// DecodeBody decodes the error's JSON body into v, for the typed refusals such
// as LiveClaimRefusal. It fails when the body is not JSON.
func (e *Error) DecodeBody(v any) error {
	if len(e.Body) == 0 {
		return fmt.Errorf("pingroom: error has no body")
	}
	return json.Unmarshal(e.Body, v)
}

// Sentinel errors for errors.Is. Each matches any *Error with the same Code.
var (
	// ErrTimeout matches the SDK's own request deadline passing.
	ErrTimeout = &Error{Code: CodeTimeout}
	// ErrNetwork matches a failure to reach the API (DNS, connection, TLS).
	ErrNetwork = &Error{Code: CodeNetworkError}
	// ErrRedirectRefused matches the API (or a webhook URL) answering with a
	// redirect, which the SDK never follows.
	ErrRedirectRefused = &Error{Code: CodeRedirectRefused}
	// ErrInvalidResponse matches a 2xx answer that is not what the API sends.
	ErrInvalidResponse = &Error{Code: CodeInvalidResponse}
	// ErrUnavailable matches a wait loop giving up on an unreachable API.
	ErrUnavailable = &Error{Code: CodeUnavailable}
	// ErrNoToken matches a call that needs an agent token when the client has none.
	ErrNoToken = &Error{Code: CodeNoToken}
	// ErrInvalidRequest matches an input the SDK refused before sending.
	ErrInvalidRequest = &Error{Code: CodeInvalidRequest}
	// ErrInvalidData matches a structured data object (or button) the SDK refused before sending.
	ErrInvalidData = &Error{Code: CodeInvalidData}
	// ErrInsecureURL matches a plain-http URL that would carry a credential.
	ErrInsecureURL = &Error{Code: CodeInsecureURL}
	// ErrInvalidURL matches a base or webhook URL that cannot be parsed.
	ErrInvalidURL = &Error{Code: CodeInvalidURL}
)

func newError(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func invalidRequest(format string, args ...any) *Error {
	return newError(CodeInvalidRequest, fmt.Sprintf(format, args...))
}

func invalidData(format string, args ...any) *Error {
	return newError(CodeInvalidData, fmt.Sprintf(format, args...))
}

func timeoutError() *Error {
	return &Error{Code: CodeTimeout, Message: "Request timed out", cause: context.DeadlineExceeded}
}

func networkError(prefix string, cause error) *Error {
	return &Error{Code: CodeNetworkError, Message: prefix + ": " + cause.Error(), cause: cause}
}

// retryAfterHeader matches the only Retry-After form the SDK reads: seconds.
var retryAfterHeader = regexp.MustCompile(`^\d+$`)

// errorFromResponse builds the Error for a non-2xx answer. body is the raw
// body; header is the response header (for Retry-After).
func errorFromResponse(status int, body []byte, header http.Header) *Error {
	var fields map[string]any
	if trimmed := strings.TrimSpace(string(body)); strings.HasPrefix(trimmed, "{") {
		_ = json.Unmarshal([]byte(trimmed), &fields)
	}
	code := ""
	if s, ok := fields["code"].(string); ok && s != "" {
		code = s
	} else if s, ok := fields["error"].(string); ok && s != "" {
		code = s
	}
	message := ""
	if s, ok := fields["message"].(string); ok && s != "" {
		message = s
	} else if code != "" {
		message = code
	} else {
		message = "HTTP " + strconv.Itoa(status)
	}
	e := &Error{Status: status, Code: code, Message: message, Body: body}
	if f, ok := fields["retry_after"].(float64); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
		e.RetryAfter, e.HasRetryAfter = secondsToDuration(f), true
	} else if header != nil {
		if h := strings.TrimSpace(header.Get("Retry-After")); retryAfterHeader.MatchString(h) {
			if n, err := strconv.ParseFloat(h, 64); err == nil {
				e.RetryAfter, e.HasRetryAfter = secondsToDuration(n), true
			}
		}
	}
	return e
}

func secondsToDuration(seconds float64) time.Duration {
	const max = float64(math.MaxInt64) / float64(time.Second)
	if seconds >= max {
		return time.Duration(math.MaxInt64)
	}
	if seconds <= -max {
		return time.Duration(math.MinInt64)
	}
	return time.Duration(seconds * float64(time.Second))
}

// invalidSuccessResponse is a 2xx the PingRoom API never sends: a gateway's or
// captive portal's page, or a URL that is not PingRoom's. The body is kept
// short, for inspection only.
func invalidSuccessResponse(status int, expected string, body []byte) *Error {
	if len(body) > 512 {
		body = body[:512]
	}
	return &Error{
		Code:    CodeInvalidResponse,
		Message: fmt.Sprintf("PingRoom returned an invalid response (HTTP %d): expected %s.", status, expected),
		Body:    append([]byte(nil), body...),
	}
}

// invalidWaitResponse is a wait answer that is not the object that was asked about.
func invalidWaitResponse(subject, expectedID string, received map[string]json.RawMessage, stateField string) *Error {
	details := map[string]any{"expected_id": expectedID, "received_id": nil, stateField: nil}
	if s, ok := rawString(received, "id"); ok {
		details["received_id"] = s
	}
	if s, ok := rawString(received, stateField); ok {
		details[stateField] = s
	}
	body, _ := json.Marshal(details)
	return &Error{
		Code:    CodeInvalidResponse,
		Message: "PingRoom returned an invalid " + subject + " wait response.",
		Body:    body,
	}
}
