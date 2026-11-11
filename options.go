package pingroom

import (
	"net/http"
	"os"
	"time"
)

const (
	// DefaultBaseURL is the PingRoom API origin.
	DefaultBaseURL = "https://api.pingroom.io"
	// DefaultTimeout is the per-request deadline, covering the response body.
	// Long-poll calls use their own hold time plus ten seconds instead.
	DefaultTimeout = 30 * time.Second
)

// Option configures a Client (NewClient) or a standalone SendIncomingWebhook.
type Option func(*config)

type config struct {
	baseURL       string
	baseURLSet    bool
	httpClient    *http.Client
	timeout       time.Duration
	userAgent     string
	allowInsecure bool
	clk           clock
}

// WithBaseURL sets the API base URL. Without it the client reads the
// PINGROOM_API_URL environment variable, then PINGROOM_BASE_URL, then uses
// DefaultBaseURL. The URL must be https, or http to a loopback host
// (localhost, 127.0.0.1, ::1), unless WithAllowInsecure is set. A path prefix
// is kept: "https://proxy.example/pingroom" sends to
// "https://proxy.example/pingroom/api/agent/...".
func WithBaseURL(rawURL string) Option {
	return func(c *config) { c.baseURL, c.baseURLSet = rawURL, true }
}

// WithHTTPClient sets the HTTP client, for tests or custom transports and
// proxies. The SDK never changes the client you pass: it makes a shallow copy
// whose redirect policy refuses every redirect (see CodeRedirectRefused). Keep
// any Timeout on your client at zero or generous: the SDK applies its own
// deadline per request.
func WithHTTPClient(client *http.Client) Option {
	return func(c *config) { c.httpClient = client }
}

// WithTimeout sets the per-request deadline, covering the response body. A
// zero or negative value keeps DefaultTimeout. Long-poll calls (waits and
// listening) use their own hold time plus ten seconds instead, and a call's
// context always applies as well.
func WithTimeout(d time.Duration) Option {
	return func(c *config) { c.timeout = d }
}

// WithUserAgent overrides the User-Agent header (default "pingroom-go/<Version>").
func WithUserAgent(userAgent string) Option {
	return func(c *config) { c.userAgent = userAgent }
}

// WithAllowInsecure allows a plain-http base URL (or webhook URL) to a
// non-loopback host. It is off by default, because a token sent over http is
// a leaked token. Use it only for trusted local development.
func WithAllowInsecure(allow bool) Option {
	return func(c *config) { c.allowInsecure = allow }
}

// withClock replaces the clock, so tests can run wait loops in fake time.
func withClock(clk clock) Option {
	return func(c *config) { c.clk = clk }
}

func newConfig(opts []Option) *config {
	c := &config{}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if !c.baseURLSet {
		c.baseURL = firstNonEmpty(os.Getenv("PINGROOM_API_URL"), os.Getenv("PINGROOM_BASE_URL"), DefaultBaseURL)
	}
	if c.timeout <= 0 {
		c.timeout = DefaultTimeout
	}
	if c.userAgent == "" {
		c.userAgent = defaultUserAgent
	}
	if c.clk == nil {
		c.clk = realClock{}
	}
	return c
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
