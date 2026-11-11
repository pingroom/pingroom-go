package pingroom

import (
	"bytes"
	"encoding/json"
)

// Bool returns a pointer to b, for the optional boolean fields where false and
// "not set" differ on the wire (IsUrgent: Bool(false) sends is_urgent: false).
func Bool(b bool) *bool { return &b }

// Int returns a pointer to i, for optional integer fields where zero is a
// real value (a metric of 0, a long-poll hold of 0 seconds, a step index of 0).
func Int(i int) *int { return &i }

// Int64 returns a pointer to i, for optional epoch-second fields.
func Int64(i int64) *int64 { return &i }

// Float64 returns a pointer to f, for optional numeric fields where zero is a
// real value (a progress of 0).
func Float64(f float64) *float64 { return &f }

// Nullable is a JSON field with three states: absent (the zero value), null,
// or a value. It is for the few request fields where the API tells them apart,
// such as clearing a Ping's data on replace with Null, or an incoming
// webhook's action: null, which bypasses the webhook's stored preset.
type Nullable[T any] struct {
	value T
	state uint8 // 0 absent, 1 null, 2 value
}

// Some returns a Nullable holding v.
func Some[T any](v T) Nullable[T] { return Nullable[T]{value: v, state: 2} }

// Null returns a Nullable that is sent as JSON null.
func Null[T any]() Nullable[T] { return Nullable[T]{state: 1} }

// IsSet reports whether the field is present in the request, as a value or as null.
func (n Nullable[T]) IsSet() bool { return n.state != 0 }

// IsNull reports whether the field is sent as JSON null.
func (n Nullable[T]) IsNull() bool { return n.state == 1 }

// Get returns the value and true when the field holds a value.
func (n Nullable[T]) Get() (T, bool) { return n.value, n.state == 2 }

// MarshalJSON encodes null, or the value. An absent field encodes as null too;
// the structs in this package leave an absent field out of the object.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if n.state != 2 {
		return []byte("null"), nil
	}
	return marshalJSON(n.value)
}

// UnmarshalJSON decodes null as Null and anything else as a value.
func (n *Nullable[T]) UnmarshalJSON(b []byte) error {
	if string(bytes.TrimSpace(b)) == "null" {
		*n = Null[T]()
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*n = Some(v)
	return nil
}

// AckMode is when an acknowledgement-requiring Ping resolves.
type AckMode string

// The acknowledgement modes.
const (
	// AckAny resolves on the first acknowledgement (the default).
	AckAny AckMode = "any"
	// AckAll waits for every original eligible recipient.
	AckAll AckMode = "all"
)

// objectBuilder writes a JSON object key by key, in the order given, so a
// request body goes out with its fields in a stable order and without HTML
// escaping. It is for the request types whose absent/null/value fields
// struct tags cannot express.
type objectBuilder struct {
	buf bytes.Buffer
	n   int
	err error
}

func (b *objectBuilder) add(key string, value any) {
	if b.err != nil {
		return
	}
	k, err := marshalJSON(key)
	if err != nil {
		b.err = err
		return
	}
	v, err := marshalJSON(value)
	if err != nil {
		b.err = err
		return
	}
	if b.n > 0 {
		b.buf.WriteByte(',')
	}
	b.buf.Write(k)
	b.buf.WriteByte(':')
	b.buf.Write(v)
	b.n++
}

func (b *objectBuilder) bytes() ([]byte, error) {
	if b.err != nil {
		return nil, b.err
	}
	return append(append([]byte{'{'}, b.buf.Bytes()...), '}'), nil
}

// addNullable adds the field when it is set (as a value or as null).
func addNullable[T any](b *objectBuilder, key string, n Nullable[T]) {
	if n.IsSet() {
		b.add(key, n)
	}
}

// Paginated metadata shared by list answers.
type pageMeta struct {
	CurrentPage int     `json:"current_page"`
	PerPage     int     `json:"per_page"`
	Total       int     `json:"total"`
	LastPage    int     `json:"last_page"`
	NextPageURL *string `json:"next_page_url"`
	PrevPageURL *string `json:"prev_page_url"`
}
