package pingroom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// maxResponseBytes bounds how much of a JSON or error body the SDK reads.
const maxResponseBytes = 16 << 20

// core is the HTTP machinery shared by a Client and its services. It holds the
// token privately; nothing prints it.
type core struct {
	baseURL       string
	http          *http.Client
	timeout       time.Duration
	userAgent     string
	allowInsecure bool
	clk           clock

	// The token lives behind two closures, not in a field: fmt prints any
	// field of a struct with reflection (unexported ones too, and a bad verb
	// such as %d dereferences pointers), so a plain string field would reach
	// the output of printing a Client. Printing a func shows an address.
	token    func() string
	setToken func(string)
}

func newCore(cfg *config, token string) (*core, error) {
	base, err := parseSecureURL(cfg.baseURL, cfg.allowInsecure)
	if err != nil {
		return nil, err
	}
	var (
		mu  sync.RWMutex
		tok = token
	)
	c := &core{
		// Origin plus any path prefix; query, fragment and a trailing slash dropped.
		baseURL:       strings.TrimRight(base.Scheme+"://"+base.Host+base.EscapedPath(), "/"),
		http:          noRedirectClient(cfg.httpClient),
		timeout:       cfg.timeout,
		userAgent:     cfg.userAgent,
		allowInsecure: cfg.allowInsecure,
		clk:           cfg.clk,
		token: func() string {
			mu.RLock()
			defer mu.RUnlock()
			return tok
		},
		setToken: func(t string) {
			mu.Lock()
			tok = t
			mu.Unlock()
		},
	}
	return c, nil
}

// noRedirectClient returns a copy of base (or a fresh client) that never
// follows a redirect. A 307/308 would replay the request body, and a 301/302
// can carry a header to another origin; the caller's client is left untouched.
func noRedirectClient(base *http.Client) *http.Client {
	var c http.Client
	if base != nil {
		c = *base
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// request describes one API call.
type request struct {
	method string
	path   string // relative to the base URL, already escaped
	query  url.Values
	// body is encoded as JSON when non-nil (and sent with Content-Type
	// application/json); multipart, when set, replaces it.
	body          any
	multipartBody []byte
	multipartType string
	headers       map[string]string
	// stream returns the undecoded body of a 2xx answer (the caller closes it).
	stream bool
	// timeout overrides the client's per-request deadline (long polls).
	timeout time.Duration
}

type response struct {
	status int
	header http.Header
	// body is the whole body of a JSON answer; nil for 204 and for a stream.
	body []byte
	// stream is set for a request with stream: true.
	stream io.ReadCloser
}

var absoluteScheme = regexp.MustCompile(`(?i)^[a-z][a-z\d+.-]*:`)

func (c *core) buildURL(path string, query url.Values) (string, error) {
	// Every call is relative to the base URL the token was configured for. An
	// absolute URL would carry the bearer token to another origin unchecked.
	if absoluteScheme.MatchString(path) {
		return "", invalidRequest("Request paths must be relative to the API base URL.")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	full := c.baseURL + path
	if len(query) > 0 {
		full += "?" + query.Encode()
	}
	return full, nil
}

var errRequestTimeout = errors.New("pingroom: request timed out")

// do performs one request. Failures are an *Error, or the caller's own
// context error when ctx ends first.
func (c *core) do(ctx context.Context, r request) (*response, error) {
	return c.send(ctx, r, true)
}

func (c *core) send(ctx context.Context, r request, auth bool) (*response, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	target, err := c.buildURL(r.path, r.query)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	if r.stream {
		headers.Set("Accept", "*/*")
	}
	headers.Set("User-Agent", c.userAgent)
	for k, v := range r.headers {
		headers.Set(k, v)
	}
	if auth {
		token := c.token()
		if token == "" {
			return nil, newError(CodeNoToken, "This call requires an agent token. Pass one to NewClient or call SetToken().")
		}
		headers.Set("Authorization", "Bearer "+token)
	}

	var payload []byte
	switch {
	case r.multipartBody != nil:
		payload = r.multipartBody
		headers.Set("Content-Type", r.multipartType)
	case r.body != nil:
		payload, err = marshalJSON(r.body)
		if err != nil {
			return nil, invalidRequest("The request body is not JSON-serializable: %v", err)
		}
		headers.Set("Content-Type", "application/json")
	}

	return c.exchange(ctx, r.method, target, headers, payload, r.timeout, r.stream)
}

// exchange sends one HTTP request under the SDK's deadline and returns the
// answer. It is shared by API calls and incoming-webhook sends.
func (c *core) exchange(ctx context.Context, method, target string, headers http.Header, payload []byte, timeout time.Duration, stream bool) (*response, error) {
	if timeout <= 0 {
		timeout = c.timeout
	}
	reqCtx, cancel := context.WithCancelCause(ctx)
	timer := time.AfterFunc(timeout, func() { cancel(errRequestTimeout) })
	finish := func() {
		timer.Stop()
		cancel(nil)
	}

	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, target, body)
	if err != nil {
		finish()
		return nil, newError(CodeInvalidRequest, "The request could not be built.")
	}
	req.Header = headers

	// A 307/308 can forward pairing secrets or uploaded bytes to another
	// origin, so no redirect is followed (see noRedirectClient); the 3xx comes
	// back here and is refused.
	resp, err := c.http.Do(req)
	if err != nil {
		defer finish()
		return nil, c.classify(ctx, reqCtx, err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		finish()
		return nil, &Error{
			Status:  resp.StatusCode,
			Code:    CodeRedirectRefused,
			Message: "Refusing to follow a redirect; credentials and request bodies are never forwarded.",
		}
	}

	if stream && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		// The deadline covers the headers; reading the body later is the
		// caller's to bound (with its context). Closing the body releases the context.
		timer.Stop()
		return &response{
			status: resp.StatusCode,
			header: resp.Header,
			stream: &cancelOnClose{ReadCloser: resp.Body, cancel: func() { cancel(nil) }},
		}, nil
	}

	// Keep the deadline active while reading the body, error bodies included.
	defer finish()
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, c.classify(ctx, reqCtx, err)
	}
	if len(raw) > maxResponseBytes {
		return nil, newError(CodeInvalidResponse, "PingRoom returned a response larger than the SDK reads.")
	}
	return &response{status: resp.StatusCode, header: resp.Header, body: raw}, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel func()
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// classify turns a failed exchange into the error the caller sees: the
// caller's own cancellation reason, the SDK's timeout, or a network failure.
func (c *core) classify(parent, reqCtx context.Context, err error) error {
	if parentErr := ctxErr(parent); parentErr != nil {
		return parentErr
	}
	if reqCtx.Err() != nil && errors.Is(context.Cause(reqCtx), errRequestTimeout) {
		return timeoutError()
	}
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return networkError("Network request failed", unwrapURLError(err))
}

// unwrapURLError drops the *url.Error wrapper net/http adds, which quotes the
// full request URL (an incoming-webhook URL holds its secret in the path).
func unwrapURLError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) && uerr.Err != nil {
		return uerr.Err
	}
	return err
}

// call performs a JSON call and returns the body of a 2xx answer. An empty
// body (and a 204) is returned as nil; a non-JSON 2xx is an invalid_response,
// and a non-2xx is the Error the answer describes.
func (c *core) call(ctx context.Context, r request) ([]byte, error) {
	res, err := c.do(ctx, r)
	if err != nil {
		return nil, err
	}
	return interpret(res)
}

func interpret(res *response) ([]byte, error) {
	if res.status == http.StatusNoContent {
		return nil, nil
	}
	text := strings.TrimSpace(string(res.body))
	ok := res.status >= 200 && res.status < 300
	if text != "" && ok && !json.Valid([]byte(text)) {
		// A non-JSON error stays text for the error mapping; a non-JSON
		// success is a proxy's page, not data.
		return nil, invalidSuccessResponse(res.status, "a JSON body", res.body)
	}
	if !ok {
		return nil, errorFromResponse(res.status, res.body, res.header)
	}
	if text == "" {
		return nil, nil
	}
	return []byte(text), nil
}

// callRaw performs a call whose 2xx answer is returned as an undecoded stream.
func (c *core) callRaw(ctx context.Context, r request) (*response, error) {
	r.stream = true
	res, err := c.do(ctx, r)
	if err != nil {
		return nil, err
	}
	if res.stream != nil {
		return res, nil
	}
	// A refusal: route it through the shared JSON error mapping.
	_, err = interpret(res)
	if err == nil {
		err = errorFromResponse(res.status, res.body, res.header)
	}
	return nil, err
}

// marshalJSON encodes v as compact JSON without HTML escaping, so the bytes on
// the wire are the ones a JavaScript client would send.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// decodeObject decodes a 2xx body that must be a JSON object into dst.
func decodeObject(raw []byte, dst any) error {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return &Error{
			Code:    CodeInvalidResponse,
			Message: "PingRoom returned an invalid response: expected a JSON object.",
			Body:    truncate(raw, 512),
		}
	}
	if err := decodeTolerant(raw, dst); err != nil {
		return &Error{
			Code:    CodeInvalidResponse,
			Message: "PingRoom returned a response the SDK could not decode: " + err.Error(),
			Body:    truncate(raw, 512),
		}
	}
	return nil
}

func truncate(b []byte, n int) []byte {
	if len(b) > n {
		b = b[:n]
	}
	return append([]byte(nil), b...)
}

// decodeTolerant decodes JSON into dst, ignoring a field whose JSON type does
// not match its Go type (the field stays zero, and Raw still holds the
// value). A delivered Ping must never look failed because an optional field
// of the answer changed shape. Malformed JSON is still an error.
func decodeTolerant(b []byte, dst any) error {
	err := json.Unmarshal(b, dst)
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return nil
	}
	return err
}
