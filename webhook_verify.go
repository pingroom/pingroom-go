package pingroom

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The headers of an outgoing webhook delivery. Ping button deliveries (the
// notification.action event) carry the same headers and the same signature
// scheme; the secret is then the Ping's ActionSigningSecret.
const (
	// WebhookSignatureHeader carries the legacy HMAC of "<timestamp>.<body>".
	WebhookSignatureHeader = "X-PingRoom-Signature"
	// WebhookSignatureV2Header carries the HMAC of "v2\n<timestamp>\n<delivery id>\n<body>".
	WebhookSignatureV2Header = "X-PingRoom-Signature-V2"
	// WebhookTimestampHeader carries the Unix-seconds timestamp.
	WebhookTimestampHeader = "X-PingRoom-Timestamp"
	// WebhookDeliveryHeader carries the delivery id.
	WebhookDeliveryHeader = "X-PingRoom-Delivery"
	// WebhookEventHeader carries the event name (for example "notification.action").
	WebhookEventHeader = "X-PingRoom-Event"
)

// DefaultWebhookMaxAge is the allowed timestamp skew when VerifyOptions.MaxAge is zero.
const DefaultWebhookMaxAge = 5 * time.Minute

// VerifyOptions is what VerifyWebhookSignature needs to check one delivery.
type VerifyOptions struct {
	// Payload is the raw request body: the exact bytes received, NOT a
	// re-encoded value. Re-serializing parsed JSON will not match. Read the
	// body with io.ReadAll before any JSON decoding.
	Payload []byte
	// Signature is the legacy X-PingRoom-Signature value (with or without the
	// "sha256=" prefix). It is tried only when SignatureV2 is empty and
	// RequireV2 is not set.
	Signature string
	// SignatureV2 is the X-PingRoom-Signature-V2 value. When present, v2 MUST
	// verify; v1 is not tried. An empty string means the header was absent.
	SignatureV2 string
	// RequireV2 rejects a delivery that carries no v2 signature instead of
	// falling back to the legacy v1 HMAC. v1 does not sign
	// X-PingRoom-Delivery, so a captured body replayed without its v2 header
	// under a new delivery id still passes v1. Every current delivery carries
	// v2: set this, and always set it when you dedupe on the delivery id.
	// Leave it false only for receivers that predate v2.
	RequireV2 bool
	// Timestamp is the X-PingRoom-Timestamp header value (Unix seconds).
	Timestamp string
	// DeliveryID is the X-PingRoom-Delivery value, required by the v2 signed message.
	DeliveryID string
	// Secret is the webhook's signing secret (for a button delivery, the
	// Ping's ActionSigningSecret).
	Secret string
	// MaxAge is the allowed timestamp skew, in either direction. Zero means
	// DefaultWebhookMaxAge (5 minutes); a negative value fails every check.
	MaxAge time.Duration

	// now is a test hook for the clock.
	now func() time.Time
}

// WithHeaders returns the options with Signature, SignatureV2, Timestamp and
// DeliveryID read from a delivery's request headers.
func (o VerifyOptions) WithHeaders(h http.Header) VerifyOptions {
	o.Signature = h.Get(WebhookSignatureHeader)
	o.SignatureV2 = h.Get(WebhookSignatureV2Header)
	o.Timestamp = h.Get(WebhookTimestampHeader)
	o.DeliveryID = h.Get(WebhookDeliveryHeader)
	return o
}

// VerifyWebhookSignature verifies an outgoing-webhook delivery (including a
// Ping button's notification.action delivery, which uses the same scheme)
// with a constant-time comparison. It returns false for a signature that does
// not match, a missing or malformed header, a stale timestamp, or a missing
// secret, and never panics on bad input.
//
// New deliveries carry both the legacy timestamp-and-body HMAC (v1) and a v2
// HMAC that also binds the delivery id. Set RequireV2 so a delivery without
// the v2 signature is refused rather than checked against v1.
//
// Payload must be the raw body bytes. A nil or empty Payload cannot match a
// real signature, but is not reported separately from a forged one: make sure
// your HTTP handler read the body before anything parsed it.
func VerifyWebhookSignature(opts VerifyOptions) bool {
	hasV2 := opts.SignatureV2 != ""
	if opts.RequireV2 && !hasV2 {
		return false
	}
	selected := opts.Signature
	if hasV2 {
		selected = opts.SignatureV2
	}
	if selected == "" || opts.Secret == "" {
		return false
	}
	timestamp, ok := normalizeTimestamp(opts.Timestamp)
	if !ok {
		return false
	}
	maxAge := opts.MaxAge
	if maxAge == 0 {
		maxAge = DefaultWebhookMaxAge
	}
	if maxAge < 0 {
		return false
	}
	now := time.Now
	if opts.now != nil {
		now = opts.now
	}
	seconds, _ := strconv.ParseFloat(timestamp, 64)
	if diff := float64(now().UnixNano())/1e9 - seconds; diff > maxAge.Seconds() || -diff > maxAge.Seconds() {
		return false
	}
	provided, ok := decodeSignature(selected)
	if !ok {
		return false
	}

	mac := hmac.New(sha256.New, []byte(opts.Secret))
	if hasV2 {
		if !validDeliveryID(opts.DeliveryID) {
			return false
		}
		mac.Write([]byte("v2\n" + timestamp + "\n" + opts.DeliveryID + "\n"))
	} else {
		mac.Write([]byte(timestamp + "."))
	}
	mac.Write(opts.Payload)
	return hmac.Equal(provided, mac.Sum(nil))
}

// decodeSignature reads a hex HMAC-SHA256, with or without a "sha256=" prefix,
// in either case. It must be exactly 64 hex digits.
func decodeSignature(sig string) ([]byte, bool) {
	s := strings.TrimSpace(sig)
	s = strings.TrimPrefix(s, "sha256=")
	if len(s) != 64 {
		return nil, false
	}
	b, err := hex.DecodeString(s)
	return b, err == nil
}

// normalizeTimestamp accepts the Unix-seconds digits the header carries
// (surrounding whitespace allowed) and returns them as they will be signed.
func normalizeTimestamp(ts string) (string, bool) {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return "", false
	}
	for i := 0; i < len(ts); i++ {
		if ts[i] < '0' || ts[i] > '9' {
			return "", false
		}
	}
	// A safe integer, as a JavaScript receiver reads it.
	n, err := strconv.ParseUint(ts, 10, 64)
	if err != nil || n > 1<<53-1 {
		return "", false
	}
	return ts, true
}

// validDeliveryID is printable ASCII, 1 to 255 characters, no spaces.
func validDeliveryID(id string) bool {
	if len(id) < 1 || len(id) > 255 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7E {
			return false
		}
	}
	return true
}
