package pingroom

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestVersionIsInOnePlace(t *testing.T) {
	if Version != "0.1.0" {
		t.Fatalf("Version = %q", Version)
	}
	if defaultUserAgent != "pingroom-go/"+Version {
		t.Fatalf("user agent = %q", defaultUserAgent)
	}
}

func TestBaseURLDefaultAndEnvironmentFallbacks(t *testing.T) {
	cases := []struct {
		name      string
		api, base string
		opt       []Option
		want      string
		wantErr   string
	}{
		{name: "default", want: "https://api.pingroom.io"},
		{name: "PINGROOM_API_URL", api: "https://a.example.com", want: "https://a.example.com"},
		{name: "PINGROOM_BASE_URL", base: "https://b.example.com", want: "https://b.example.com"},
		{name: "API wins over BASE", api: "https://a.example.com", base: "https://b.example.com", want: "https://a.example.com"},
		{name: "option wins", api: "https://a.example.com", opt: []Option{WithBaseURL("https://c.example.com")}, want: "https://c.example.com"},
		{name: "trailing slash, query and fragment dropped", opt: []Option{WithBaseURL("https://c.example.com/?x=1#y")}, want: "https://c.example.com"},
		{name: "path prefix kept", opt: []Option{WithBaseURL("https://proxy.example.com/pingroom/")}, want: "https://proxy.example.com/pingroom"},
		{name: "loopback http", opt: []Option{WithBaseURL("http://localhost:8000")}, want: "http://localhost:8000"},
		{name: "127.0.0.1 http", opt: []Option{WithBaseURL("http://127.0.0.1:8000")}, want: "http://127.0.0.1:8000"},
		{name: "ipv6 loopback http", opt: []Option{WithBaseURL("http://[::1]:8000")}, want: "http://[::1]:8000"},
		{name: "subdomain of localhost", opt: []Option{WithBaseURL("http://api.localhost")}, want: "http://api.localhost"},
		{name: "insecure http refused", opt: []Option{WithBaseURL("http://api.evil.com")}, wantErr: CodeInsecureURL},
		{name: "insecure http allowed", opt: []Option{WithBaseURL("http://api.internal.example"), WithAllowInsecure(true)}, want: "http://api.internal.example"},
		{name: "other scheme refused", opt: []Option{WithBaseURL("ftp://api.example.com")}, wantErr: CodeInsecureURL},
		{name: "no scheme", opt: []Option{WithBaseURL("api.example.com")}, wantErr: CodeInvalidURL},
		{name: "empty option is not the default", opt: []Option{WithBaseURL("")}, wantErr: CodeInvalidURL},
		{name: "embedded credentials refused", opt: []Option{WithBaseURL("https://user:pass@api.example.com")}, wantErr: CodeInvalidURL},
		{name: "no host", opt: []Option{WithBaseURL("https://")}, wantErr: CodeInvalidURL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PINGROOM_API_URL", tc.api)
			t.Setenv("PINGROOM_BASE_URL", tc.base)
			c, err := NewClient("tok", tc.opt...)
			if tc.wantErr != "" {
				wantCode(t, err, tc.wantErr, 0)
				if c != nil {
					t.Fatal("a client was returned with the error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.BaseURL() != tc.want {
				t.Fatalf("BaseURL = %q, want %q", c.BaseURL(), tc.want)
			}
		})
	}
}

func TestInvalidURLErrorNeverEchoesTheValue(t *testing.T) {
	_, err := NewClient("tok", WithBaseURL("not-a-url/secret-SYNTHETIC"))
	e := wantCode(t, err, CodeInvalidURL, 0)
	if strings.Contains(e.Error(), "secret-SYNTHETIC") {
		t.Fatal("the URL leaked into the error")
	}
}

func TestRequestsCarryTheTokenAndStandardHeaders(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"metrics": []any{}, "limit": 8}}))
	if _, err := c.Metrics.List(context.Background(), "ab12"); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Method != "GET" || r.URI != "/api/agent/rooms/ab12/metrics" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
		t.Fatalf("Authorization = %q", got)
	}
	if got := r.Header.Get("Accept"); got != "application/json" {
		t.Fatalf("Accept = %q", got)
	}
	if got := r.Header.Get("User-Agent"); got != "pingroom-go/0.1.0" {
		t.Fatalf("User-Agent = %q", got)
	}
	if hasHeader(r.Header, "Content-Type") {
		t.Fatal("a GET must not send Content-Type")
	}
}

func TestDefaultBaseURLIsTheProductionAPI(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"metrics": []any{}, "limit": 8}}))
	if _, err := c.Metrics.List(context.Background(), "ab12"); err != nil {
		t.Fatal(err)
	}
	if r := ft.only(t); r.Host != "api.pingroom.io" || r.Scheme != "https" {
		t.Fatalf("request went to %s://%s", r.Scheme, r.Host)
	}
}

func TestCustomUserAgentAndPathPrefix(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{"metrics": []any{}, "limit": 8}}),
		WithUserAgent("my-agent/2"), WithBaseURL("https://proxy.example.com/pingroom/"))
	if _, err := c.Metrics.List(context.Background(), "ab12"); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Header.Get("User-Agent") != "my-agent/2" {
		t.Fatalf("User-Agent = %q", r.Header.Get("User-Agent"))
	}
	if r.URI != "/pingroom/api/agent/rooms/ab12/metrics" {
		t.Fatalf("URI = %q", r.URI)
	}
}

func TestNoTokenFailsBeforeAnyRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{}}))
	c.SetToken("")
	_, err := c.Metrics.List(context.Background(), "ab12")
	wantCode(t, err, CodeNoToken, 0)
	if !errorsIs(err, ErrNoToken) {
		t.Fatal("errors.Is(err, ErrNoToken) is false")
	}
	if len(ft.all()) != 0 {
		t.Fatal("a request was made without a token")
	}
	c.SetToken("tok2")
	if c.Token() != "tok2" {
		t.Fatalf("Token() = %q", c.Token())
	}
	if _, err := c.Metrics.List(context.Background(), "ab12"); err != nil {
		t.Fatal(err)
	}
	if got := ft.only(t).Header.Get("Authorization"); got != "Bearer tok2" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestTokenNeverAppearsInPrintedOrEncodedOutput(t *testing.T) {
	c, _ := newTestClient(t, always(reply{}))
	var renderings []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q", "%T"} {
		renderings = append(renderings, fmt.Sprintf(verb, c), fmt.Sprintf(verb, *c))
	}
	renderings = append(renderings, fmt.Sprint(c), fmt.Sprintln(c), c.String(), c.GoString())
	renderings = append(renderings, fmt.Sprintf("%v %+v", c.core, c.core), fmt.Sprintf("%+v", struct{ C *Client }{c}))
	j, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	renderings = append(renderings, string(j))
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("client", "client", c)
	slog.New(slog.NewTextHandler(&buf, nil)).Info("client", "client", c)
	renderings = append(renderings, buf.String())

	for _, r := range renderings {
		if strings.Contains(r, testToken) {
			t.Fatalf("the token leaked: %s", r)
		}
	}
	if got := c.String(); !strings.Contains(got, "[redacted]") || !strings.Contains(got, "https://api.pingroom.io") {
		t.Fatalf("String() = %q", got)
	}
	if string(j) != `{"baseUrl":"https://api.pingroom.io","token":"[redacted]"}` {
		t.Fatalf("JSON = %s", j)
	}
	if c.Token() != testToken {
		t.Fatal("the explicit accessor must still return the credential")
	}
}

func TestClientWithoutATokenSaysSo(t *testing.T) {
	isolateEnv(t)
	c, err := NewClient("")
	if err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(c)
	if string(j) != `{"baseUrl":"https://api.pingroom.io","token":null}` {
		t.Fatalf("JSON = %s", j)
	}
	if !strings.Contains(c.String(), "token: null") {
		t.Fatalf("String() = %s", c.String())
	}
}

func TestErrorsNeverContainTheToken(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 403, JSON: map[string]any{"code": "pings_closed", "message": "closed"}}))
	_, err := c.Broadcast(context.Background(), "AB12", PingInput{Message: "hi"})
	e := wantCode(t, err, "pings_closed", 403)
	if strings.Contains(e.Error(), testToken) || strings.Contains(mustJSON(t, e.Body), testToken) || strings.Contains(fmt.Sprintf("%+v", e), testToken) {
		t.Fatal("the token leaked into the error")
	}
}

func TestInjectedHTTPClientIsNotMutated(t *testing.T) {
	isolateEnv(t)
	ft := &fakeTransport{handler: always(reply{JSON: map[string]any{"metrics": []any{}, "limit": 8}})}
	user := &http.Client{Transport: ft, Timeout: 17 * time.Second}
	c, err := NewClient("tok", WithHTTPClient(user))
	if err != nil {
		t.Fatal(err)
	}
	if user.CheckRedirect != nil {
		t.Fatal("the caller's client had its redirect policy replaced")
	}
	if c.core.http == user {
		t.Fatal("the SDK must use a copy")
	}
	if c.core.http.Timeout != 17*time.Second || c.core.http.Transport != ft {
		t.Fatal("the copy must keep the caller's transport and timeout")
	}
	if c.core.http.CheckRedirect == nil {
		t.Fatal("the copy must refuse redirects")
	}
}

func TestNonPositiveTimeoutKeepsTheDefault(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		isolateEnv(t)
		c, err := NewClient("tok", WithTimeout(d))
		if err != nil {
			t.Fatal(err)
		}
		if c.core.timeout != DefaultTimeout {
			t.Fatalf("timeout = %v", c.core.timeout)
		}
	}
	c, _ := NewClient("tok", WithTimeout(5*time.Second))
	if c.core.timeout != 5*time.Second {
		t.Fatalf("timeout = %v", c.core.timeout)
	}
}

func TestErrorSentinelsMatchByCodeAndStatus(t *testing.T) {
	e := &Error{Status: 403, Code: CodeRoomNotGranted, Message: "no"}
	if !errorsIs(e, &Error{Code: CodeRoomNotGranted}) || !errorsIs(e, &Error{Status: 403}) || !errorsIs(e, &Error{Status: 403, Code: CodeRoomNotGranted}) {
		t.Fatal("errors.Is must match on the non-zero fields of the target")
	}
	if errorsIs(e, &Error{Status: 404}) || errorsIs(e, &Error{Code: CodeTimeout}) || errorsIs(e, &Error{}) || errorsIs(e, ErrTimeout) {
		t.Fatal("errors.Is matched the wrong error")
	}
	if !errorsIs(timeoutError(), ErrTimeout) || !errorsIs(timeoutError(), context.DeadlineExceeded) || !timeoutError().Timeout() {
		t.Fatal("a timeout must match ErrTimeout and context.DeadlineExceeded")
	}
	if !strings.Contains((&Error{Status: 429, Code: "rate_limited", Message: "Too Many Attempts."}).Error(), "HTTP 429, rate_limited") {
		t.Fatal("Error() should name the status and code")
	}
}
