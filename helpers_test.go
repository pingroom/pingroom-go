package pingroom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// rec is one request the fake transport saw.
type rec struct {
	Method string
	Scheme string
	Host   string
	// URI is the request target exactly as it went on the wire (path and query).
	URI    string
	Path   string // the decoded path
	Query  url.Values
	Header http.Header
	Body   []byte
	At     time.Time // the fake clock's time when the request arrived, if there is one
}

// jsonBody decodes the request body (UseNumber off) into a generic value.
func (r *rec) jsonBody(t testing.TB) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("request body is not a JSON object: %q (%v)", r.Body, err)
	}
	return m
}

// reply is what the fake transport answers with.
type reply struct {
	Status int // default 200
	JSON   any
	Text   string
	Header map[string]string
	Err    error // a transport failure instead of a response
	// Empty sends an empty body (also the default when JSON and Text are unset).
}

type fakeTransport struct {
	mu      sync.Mutex
	calls   []*rec
	handler func(r *rec) reply
	clk     *fakeClock
}

func (f *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	r := &rec{
		Method: req.Method,
		Scheme: req.URL.Scheme,
		Host:   req.URL.Host,
		URI:    req.URL.RequestURI(),
		Path:   req.URL.Path,
		Query:  req.URL.Query(),
		Header: req.Header.Clone(),
		Body:   body,
	}
	if f.clk != nil {
		r.At = f.clk.now()
	}
	f.mu.Lock()
	f.calls = append(f.calls, r)
	f.mu.Unlock()

	rep := f.handler(r)
	if rep.Err != nil {
		return nil, rep.Err
	}
	status := rep.Status
	if status == 0 {
		status = 200
	}
	text := rep.Text
	if text == "" && rep.JSON != nil {
		b, err := json.Marshal(rep.JSON)
		if err != nil {
			panic(err)
		}
		text = string(b)
	}
	h := http.Header{}
	for k, v := range rep.Header {
		h.Set(k, v)
	}
	var respBody io.ReadCloser = io.NopCloser(strings.NewReader(text))
	if status == http.StatusNoContent {
		respBody = http.NoBody
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     h,
		Body:       respBody,
		Request:    req,
	}, nil
}

func (f *fakeTransport) all() []*rec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*rec(nil), f.calls...)
}

func (f *fakeTransport) only(t testing.TB) *rec {
	t.Helper()
	calls := f.all()
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 request, got %d", len(calls))
	}
	return calls[0]
}

const testToken = "agt_live_fixture_credential_5f2c9e"

// isolateEnv keeps a developer's PINGROOM_* variables out of a test.
func isolateEnv(t testing.TB) {
	t.Helper()
	if tt, ok := t.(*testing.T); ok {
		tt.Setenv("PINGROOM_API_URL", "")
		tt.Setenv("PINGROOM_BASE_URL", "")
	}
}

// newTestClient returns a client whose HTTP traffic goes to handler in memory.
func newTestClient(t testing.TB, handler func(r *rec) reply, opts ...Option) (*Client, *fakeTransport) {
	t.Helper()
	isolateEnv(t)
	ft := &fakeTransport{handler: handler}
	all := append([]Option{WithHTTPClient(&http.Client{Transport: ft})}, opts...)
	c, err := NewClient(testToken, all...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ft.clk, _ = c.core.clk.(*fakeClock)
	return c, ft
}

// always answers every request with rep.
func always(rep reply) func(*rec) reply { return func(*rec) reply { return rep } }

// asError asserts err is an *Error and returns it.
func asError(t testing.TB, err error) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("expected a *pingroom.Error, got %T: %v", err, err)
	}
	return e
}

// wantCode asserts err is an *Error with the code (and status, when non-zero).
func wantCode(t testing.TB, err error, code string, status int) *Error {
	t.Helper()
	e := asError(t, err)
	if e.Code != code || e.Status != status {
		t.Fatalf("got code %q status %d (%v), want code %q status %d", e.Code, e.Status, e, code, status)
	}
	return e
}

func mustJSON(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// sameJSON compares two JSON documents by value.
func sameJSON(t testing.TB, gotAny any, want string) {
	t.Helper()
	var got []byte
	switch v := gotAny.(type) {
	case []byte:
		got = v
	case json.RawMessage:
		got = v
	case string:
		got = []byte(v)
	default:
		t.Fatalf("sameJSON: unsupported %T", gotAny)
	}
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %q (%v)", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want is not JSON: %q (%v)", want, err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if !bytes.Equal(gb, wb) {
		t.Fatalf("JSON differs\n got: %s\nwant: %s", gb, wb)
	}
}

func hasHeader(h http.Header, name string) bool {
	_, ok := h[http.CanonicalHeaderKey(name)]
	return ok
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// --- fake time ---------------------------------------------------------------

type fakeEvent struct {
	at time.Time
	fn func()
}

// fakeClock runs sleeps in virtual time: sleep(d) advances the clock by d at
// once, and a test schedules events (a context cancellation) at an offset.
type fakeClock struct {
	start  time.Time
	t      time.Time
	events []fakeEvent
}

func newFakeClock() *fakeClock {
	start := time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)
	return &fakeClock{start: start, t: start}
}

func (f *fakeClock) now() time.Time { return f.t }

func (f *fakeClock) elapsed() time.Duration { return f.t.Sub(f.start) }

// at schedules fn to run when the fake clock reaches start+offset.
func (f *fakeClock) at(offset time.Duration, fn func()) {
	f.events = append(f.events, fakeEvent{at: f.start.Add(offset), fn: fn})
	sort.SliceStable(f.events, func(i, j int) bool { return f.events[i].at.Before(f.events[j].at) })
}

func (f *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if d < 0 {
		d = 0
	}
	target := f.t.Add(d)
	for len(f.events) > 0 && !f.events[0].at.After(target) {
		ev := f.events[0]
		f.events = f.events[1:]
		if ev.at.After(f.t) {
			f.t = ev.at
		}
		ev.fn()
		if err := ctxErr(ctx); err != nil {
			return err
		}
	}
	f.t = target
	return nil
}

func ptr[T any](v T) *T { return &v }

func errorsIs(err, target error) bool { return errors.Is(err, target) }

func regexpMatch(pattern, s string) bool { return regexp.MustCompile(pattern).MatchString(s) }

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func nan() float64 { return math.NaN() }

func mustMarshal(t testing.TB, v any) string {
	t.Helper()
	b, err := marshalJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
