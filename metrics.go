package pingroom

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// MetricsService keeps room metrics: named values a script keeps in a room
// for a phone widget to show. Setting one sends no Ping and no push. Get it
// from Client.Metrics.
type MetricsService struct{ c *core }

// Room metric limits, mirroring the server's RoomMetricRules so a typo fails
// here, before a request, instead of as a 422. The server stays authoritative:
// it also knows the stored metric (a partial update is judged by the stored
// format) and the ISO 4217 code list, so nothing here is stricter than it.
const (
	// MaxMetricsPerRoom is the metrics one room can hold.
	MaxMetricsPerRoom = 8
	// MaxMetricKeyLength is a key's cap: a lowercase letter or digit first,
	// then lowercase letters, digits, "-" and "_".
	MaxMetricKeyLength = 40
	// MaxMetricLabelLength is a label's cap (characters).
	MaxMetricLabelLength = 24
	// MaxMetricUnitLength is a unit's cap (characters).
	MaxMetricUnitLength = 8
	// MaxMetricTextValueLength is a text value's cap (characters).
	MaxMetricTextValueLength = 24
	// MaxMetricAbsoluteValue is the largest magnitude a numeric value may have.
	MaxMetricAbsoluteValue = 1e15
)

// MetricFormat is how a client shows a metric's value.
type MetricFormat string

// The metric formats, in the server's order. Currency takes an ISO 4217 unit
// ("USD"), Unit takes a short free-text unit ("ms"), the others take none.
const (
	MetricNumber   MetricFormat = "number"
	MetricCurrency MetricFormat = "currency"
	MetricPercent  MetricFormat = "percent"
	MetricUnit     MetricFormat = "unit"
	MetricText     MetricFormat = "text"
)

// MetricFormats returns every format, in the server's order.
func MetricFormats() []MetricFormat {
	return []MetricFormat{MetricNumber, MetricCurrency, MetricPercent, MetricUnit, MetricText}
}

var (
	reMetricKey     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	reCurrencyShape = regexp.MustCompile(`^[A-Z]{3}$`)
	// A plain decimal, the only text the server reads as a number: no
	// exponent, hex, padding, NaN or Infinity.
	reDecimal = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)
)

// RoomMetric is one metric as the API returns it.
type RoomMetric struct {
	Key    string       `json:"key"`
	Label  string       `json:"label"`
	Format MetricFormat `json:"format"`
	// Unit is an ISO 4217 code for currency, free text for unit, nil otherwise.
	Unit *string `json:"unit"`
	// Value is raw JSON: a number for the numeric formats, a string for text,
	// null until a value is set. Clients format it for the reader's locale.
	// Use Number or Text to read it.
	Value json.RawMessage `json:"value"`
	// ValueUpdatedAt moves only when the value does: a write of the stored
	// value changes nothing, so it is the truthful "last changed". Nil until a value is set.
	ValueUpdatedAt *string `json:"value_updated_at"`

	// Raw is the object as the server sent it, including fields this version does not know.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the object and keeps the raw bytes in Raw.
func (m *RoomMetric) UnmarshalJSON(b []byte) error {
	type plain RoomMetric
	var p plain
	if err := decodeTolerant(b, &p); err != nil {
		return err
	}
	*m = RoomMetric(p)
	m.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Number returns the value of a numeric metric.
func (m RoomMetric) Number() (float64, bool) {
	var f float64
	if len(m.Value) == 0 || m.Value[0] == '"' || json.Unmarshal(m.Value, &f) != nil {
		return 0, false
	}
	return f, true
}

// Text returns the value of a text metric.
func (m RoomMetric) Text() (string, bool) {
	var s string
	if len(m.Value) == 0 || m.Value[0] != '"' || json.Unmarshal(m.Value, &s) != nil {
		return "", false
	}
	return s, true
}

// ListMetricsResult is what MetricsService.List returns.
type ListMetricsResult struct {
	// Metrics are the room's metrics, oldest first.
	Metrics []RoomMetric `json:"metrics"`
	// Limit is the metrics one room can hold.
	Limit int `json:"limit"`
}

// SetMetricInput is the fields of MetricsService.Set and of an incoming
// webhook's metric, besides the key.
type SetMetricInput struct {
	// Value is required: a finite number (absolute value at most 1e15, four
	// decimal places kept) for the number, currency, percent and unit formats,
	// or a string of at most 24 characters for text. A plain decimal string
	// such as "12.5" is also read as a number by a numeric metric. Any Go
	// integer or float type, or json.Number, is a number. Zero is a real value.
	Value any `json:"value"`
	// Label is shown beside the value, at most 24 characters. A new metric's label defaults to its key.
	Label string `json:"label,omitempty"`
	// Format: a new metric's format defaults to number for a number and text
	// for a string; an existing metric keeps its own. Changing it clears a
	// value that no longer fits (a number cannot be text).
	Format MetricFormat `json:"format,omitempty"`
	// Unit is, for currency, an ISO 4217 code ("USD", uppercased for you); for
	// unit, 1 to 8 characters such as "ms". Not allowed for the other formats.
	Unit string `json:"unit,omitempty"`
}

// normalizeMetricKey returns the key the server addresses a metric by:
// trimmed and lowercased (ASCII only, like PHP's strtolower), then checked
// against the stored shape.
func normalizeMetricKey(key, field string) (string, error) {
	normalized := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, strings.TrimSpace(key))
	if !reMetricKey.MatchString(normalized) {
		return "", invalidRequest("`%s` must be 1–%d characters: letters, digits, \"-\" and \"_\", starting with a letter or digit.", field, MaxMetricKeyLength)
	}
	return normalized, nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || (r >= 0x7F && r <= 0x9F) {
			return true
		}
	}
	return false
}

func assertShortText(value string, max int, field string) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" || characterLength(text) > max {
		return "", invalidRequest("`%s` must be 1–%d characters.", field, max)
	}
	if hasControlChar(text) {
		return "", invalidRequest("`%s` must not contain control characters.", field)
	}
	return text, nil
}

// numericOf reads a Go number (any integer or float type, or json.Number).
func numericOf(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := strconv.ParseFloat(string(n), 64)
		if err != nil && !math.IsInf(f, 0) {
			return math.NaN(), true
		}
		return f, true
	}
	return 0, false
}

func assertNumericValue(value any, format MetricFormat, field string) error {
	what := "a number"
	if format != "" {
		what = "a number for the " + string(format) + " format"
	}
	number, isNumber := numericOf(value)
	if !isNumber {
		s, isString := value.(string)
		if !isString || !reDecimal.MatchString(strings.TrimSpace(s)) {
			return invalidRequest("`%s` must be %s: a finite number, or a plain decimal string such as \"12.5\".", field, what)
		}
		number, _ = strconv.ParseFloat(strings.TrimSpace(s), 64)
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return invalidRequest("`%s` must be a finite number (not NaN or Infinity).", field)
	}
	if math.Abs(number) > MaxMetricAbsoluteValue {
		return invalidRequest("`%s` must have an absolute value of at most %s.", field, strconv.FormatFloat(MaxMetricAbsoluteValue, 'f', 0, 64))
	}
	return nil
}

func assertTextValue(value any, field string) error {
	s, ok := value.(string)
	if !ok {
		return invalidRequest("`%s` must be a string for the text format.", field)
	}
	if characterLength(trimLikeLaravel(s)) > MaxMetricTextValueLength || strings.TrimSpace(s) == "" {
		return invalidRequest("`%s` must be 1–%d characters for the text format.", field, MaxMetricTextValueLength)
	}
	if hasControlChar(s) {
		return invalidRequest("`%s` must not contain control characters.", field)
	}
	return nil
}

// assertMetricFields checks the fields of one metric write: the value
// (required when requireValue) and the optional label, format and unit. It is
// used by MetricsService.Set and by the Metric of an incoming webhook, which
// share the server rule. prefix names the fields in messages ("Metric.").
//
// A value with no format is a number or a string: the server makes a new
// metric number or text by its type and judges an existing one by its stored
// format, so only what holds for either is checked.
func assertMetricFields(in SetMetricInput, requireValue bool, prefix string) error {
	name := func(field string) string { return prefix + field }

	if in.Format != "" {
		known := false
		for _, f := range MetricFormats() {
			known = known || f == in.Format
		}
		if !known {
			return invalidRequest("`%s` must be one of: number, currency, percent, unit, text.", name("Format"))
		}
	}
	if in.Label != "" {
		if _, err := assertShortText(in.Label, MaxMetricLabelLength, name("Label")); err != nil {
			return err
		}
	}
	if in.Unit != "" {
		if in.Format != "" && in.Format != MetricCurrency && in.Format != MetricUnit {
			return invalidRequest("`%s` is only allowed with the currency and unit formats.", name("Unit"))
		}
		text, err := assertShortText(in.Unit, MaxMetricUnitLength, name("Unit"))
		if err != nil {
			return err
		}
		if in.Format == MetricCurrency && !reCurrencyShape.MatchString(strings.ToUpper(text)) {
			return invalidRequest("`%s` for the currency format must be an ISO 4217 code such as USD.", name("Unit"))
		}
	}

	if in.Value == nil {
		if requireValue {
			return invalidRequest("`%s` is required.", name("Value"))
		}
		return nil
	}
	_, isNumber := numericOf(in.Value)
	text, isString := in.Value.(string)
	if !isNumber && !isString {
		return invalidRequest("`%s` must be a number or a string.", name("Value"))
	}
	switch {
	case in.Format == MetricText:
		return assertTextValue(in.Value, name("Value"))
	case in.Format != "" || isNumber:
		return assertNumericValue(in.Value, in.Format, name("Value"))
	default:
		// No format and a string: text for a new metric, a number for an
		// existing numeric one. Hold it to the limits both would.
		if characterLength(trimLikeLaravel(text)) > MaxMetricTextValueLength || strings.TrimSpace(text) == "" || hasControlChar(text) {
			return invalidRequest("`%s` must be a number, or a string of 1–%d characters without control characters.", name("Value"), MaxMetricTextValueLength)
		}
	}
	return nil
}

// List returns the room's metrics, oldest first, with the per-room limit.
// Needs the pingroom:metrics:read scope; the agent's human only has to be a member.
func (s *MetricsService) List(ctx context.Context, inviteCode string) (*ListMetricsResult, error) {
	path, err := pathf("/api/agent/rooms/", inviteCode, "/metrics")
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodGet, path: path})
	if err != nil {
		return nil, err
	}
	var out ListMetricsResult
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Set sets a metric's value, creating the metric when the key is new (a PUT,
// an upsert). Needs the pingroom:metrics:write scope and a human who owns or
// administers the room. A new metric's label defaults to its key and its
// format to number or text by the value's type; a room holds at most 8
// (CodeMetricsLimitReached).
//
// Writing the value the metric already has changes nothing and keeps
// ValueUpdatedAt, so a script may repeat itself freely. The key is trimmed and
// lowercased; the value is raw, never pre-formatted (12400, not "$12,400").
func (s *MetricsService) Set(ctx context.Context, inviteCode, key string, in SetMetricInput) (*RoomMetric, error) {
	normalized, err := normalizeMetricKey(key, "Key")
	if err != nil {
		return nil, err
	}
	if err := assertMetricFields(in, true, ""); err != nil {
		return nil, err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/metrics/", normalized)
	if err != nil {
		return nil, err
	}
	raw, err := s.c.call(ctx, request{method: http.MethodPut, path: path, body: in})
	if err != nil {
		return nil, err
	}
	var out RoomMetric
	if err := decodeObject(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Delete deletes a metric. It fails with CodeMetricNotFound when the room has no such key.
func (s *MetricsService) Delete(ctx context.Context, inviteCode, key string) error {
	normalized, err := normalizeMetricKey(key, "Key")
	if err != nil {
		return err
	}
	path, err := pathf("/api/agent/rooms/", inviteCode, "/metrics/", normalized)
	if err != nil {
		return err
	}
	_, err = s.c.call(ctx, request{method: http.MethodDelete, path: path})
	return err
}
