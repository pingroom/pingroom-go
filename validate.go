package pingroom

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Limits the SDK checks before sending, mirroring the server's rules so that
// an oversized input fails fast and locally. The server stays authoritative:
// nothing here is stricter than it. Pinned to docs/contracts by the tests.
const (
	// MaxDataBytes is the cap on a structured data object, measured the way
	// the server measures it: the bytes of PHP's default json_encode output,
	// where every non-ASCII UTF-16 unit is a six-byte \uXXXX escape and "/"
	// is "\/". Non-Latin text is several times larger there than in UTF-8.
	MaxDataBytes = 8 * 1024
	// MaxDataKeys is the cap on the top-level keys of a data object.
	MaxDataKeys = 25
	// MaxPrivatePingMessageLength is a Ping message's cap in a private room (characters).
	MaxPrivatePingMessageLength = 120
	// MaxPingMessageLength is a Ping message's cap in a public room, the
	// highest the SDK allows locally: an invite code does not reveal a room's
	// visibility, so the server applies 120 for private rooms.
	MaxPingMessageLength = 160
	// MaxPingTitleLength is a Ping title's cap (characters).
	MaxPingTitleLength = 40
	// MaxPingTags is the most tags one Ping carries.
	MaxPingTags = 10
	// MaxPingTagLength is a tag's cap (characters).
	MaxPingTagLength = 32
	// MaxReplaceKeyLength is a replace key's cap.
	MaxReplaceKeyLength = 64
	// MaxIdempotencyKeyLength is an Idempotency-Key's cap, after trimming.
	MaxIdempotencyKeyLength = 255
	// MaxAttachmentBytes is the cap on one uploaded file (5 MiB).
	MaxAttachmentBytes = 5 * 1024 * 1024
)

// characterLength counts Unicode code points, matching Laravel's multibyte
// string validation (an emoji is one character, not two).
func characterLength(s string) int { return utf8.RuneCountInString(s) }

// isLaravelTrim is the set the server's TrimStrings middleware strips from both
// ends of every string field before it validates (Illuminate\Support\Str::trim):
// PCRE's \s (JavaScript's whitespace plus U+0085), NUL, and
// Str::INVISIBLE_CHARACTERS. unicode.IsSpace is not it: it misses U+FEFF, NUL
// and the invisible characters.
func isLaravelTrim(r rune) bool {
	switch r {
	case 0x0000, 0x0009, 0x000A, 0x000B, 0x000C, 0x000D, 0x0020, 0x0085, 0x00A0, 0x00AD, 0x034F, 0x061C,
		0x115F, 0x1160, 0x1680, 0x17B4, 0x17B5, 0x180E, 0x2028, 0x2029, 0x202F, 0x205F, 0x2800, 0x3000,
		0x3164, 0xFEFF, 0xFFA0, 0x1D159, 0xE0020:
		return true
	}
	return r >= 0x2000 && r <= 0x200F || r >= 0x2060 && r <= 0x2065 || r >= 0x206A && r <= 0x206F ||
		r >= 0x1D173 && r <= 0x1D17A
}

// trimLikeLaravel is a string as the server measures it: trimmed the way
// TrimStrings trims it. A length cap counts this; what is sent stays as given.
func trimLikeLaravel(s string) string { return strings.TrimFunc(s, isLaravelTrim) }

func assertMaxLength(value string, max int, field string) error {
	// Measured after the server's trim: padding it strips never counts.
	if n := characterLength(trimLikeLaravel(value)); n > max {
		return invalidRequest("`%s` may have at most %d characters (got %d).", field, max, n)
	}
	return nil
}

func requireNonEmpty(value, field string) error {
	if trimmedEmpty(value) {
		return invalidRequest("`%s` is required.", field)
	}
	return nil
}

// serverJSONByteLength is the size of a JSON text as PHP's default
// json_encode() would write the same value, which is what the server's 8 KB
// cap measures: every non-ASCII UTF-16 unit becomes a six-byte \uXXXX escape
// (twelve for a code point outside the BMP) and "/" becomes "\/".
func serverJSONByteLength(encoded []byte) int {
	n := 0
	for _, r := range string(encoded) {
		switch {
		case r > 0xFFFF:
			n += 12
		case r > 0x7F:
			n += 6
		case r == '/':
			n += 2
		default:
			n++
		}
	}
	return n
}

// assertStructuredData checks a structured data value the way the server
// does and returns it decoded (numbers kept as json.Number), or nil when data
// is absent or JSON null. data must encode to a JSON object of at most 25
// top-level keys and 8192 bytes by serverJSONByteLength.
func assertStructuredData(data any) (map[string]any, error) {
	if data == nil {
		return nil, nil
	}
	encoded, err := marshalJSON(data)
	if err != nil {
		return nil, invalidData("`Data` must be JSON-serializable.")
	}
	trimmed := bytes.TrimSpace(encoded)
	if string(trimmed) == "null" {
		return nil, nil
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, invalidData("`Data` must be a JSON object (not an array or scalar).")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, invalidData("`Data` must be JSON-serializable.")
	}
	if len(obj) > MaxDataKeys {
		return nil, invalidData("`Data` may have at most %d keys (got %d).", MaxDataKeys, len(obj))
	}
	if n := serverJSONByteLength(trimmed); n > MaxDataBytes {
		return nil, invalidData("`Data` is too large (%d bytes, max %d).", n, MaxDataBytes)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, nil
}

// isTagSpace is the set JavaScript's trim() and the server strip from a tag's
// ends, a superset of the server's, so a tag is never refused for padding.
func isTagSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF, 0x200B:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// normalizeTag is what the server does to a tag before it checks it: trim,
// then lowercase ASCII only (PHP 8's strtolower), so a non-ASCII letter never
// folds into a valid one.
func normalizeTag(tag string) string {
	tag = strings.TrimFunc(tag, isTagSpace)
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, tag)
}

func validTagText(tag string) bool {
	if tag == "" || len(tag) > MaxPingTagLength {
		return false
	}
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		alnum := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if i == 0 && !alnum || i > 0 && !alnum && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func assertTagText(tag, field string) error {
	if validTagText(tag) {
		return nil
	}
	shown := tag
	if r := []rune(tag); len(r) > 40 {
		shown = string(r[:40]) + "…"
	}
	return invalidRequest("`%s` %q is not a valid tag: a tag is 1 to %d characters: lowercase letters, digits, \"-\" and \"_\", starting with a letter or digit.",
		field, shown, MaxPingTagLength)
}

// assertTags checks a Ping's tags the way the server does: trimmed,
// lowercased, blanks dropped and duplicates removed first, then at most 10,
// each matching the tag rule. The payload is sent as given; the server
// normalizes it the same way, so "Deploy " and "deploy" are one tag.
func assertTags(tags []string, field string) error {
	seen := map[string]struct{}{}
	var normalized []string
	for _, t := range tags {
		n := normalizeTag(t)
		if n == "" {
			continue
		}
		if _, dup := seen[n]; !dup {
			seen[n] = struct{}{}
			normalized = append(normalized, n)
		}
	}
	if len(normalized) > MaxPingTags {
		return invalidRequest("`%s` may have at most %d tags (got %d).", field, MaxPingTags, len(normalized))
	}
	for _, n := range normalized {
		if err := assertTagText(n, field); err != nil {
			return err
		}
	}
	return nil
}

// assertTag checks the single tag a read filters by, with the same rule as one
// entry of tags. An empty tag means no filter.
func assertTag(tag, field string) error {
	if tag == "" {
		return nil
	}
	return assertTagText(normalizeTag(tag), field)
}

// assertReplaceKey checks a replace key the way the server does: 1 to 64
// characters of letters, digits and . _ : -. The key is sent as given (the
// server does not trim it), so one with a space is refused here rather than
// as a 422. An empty key means none.
func assertReplaceKey(key, field string) error {
	if key == "" {
		return nil
	}
	if len(key) > MaxReplaceKeyLength {
		return invalidRequest("`%s` must be 1–%d characters: letters, digits, \".\", \"_\", \":\" and \"-\".", field, MaxReplaceKeyLength)
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == ':' || c == '-') {
			return invalidRequest("`%s` must be 1–%d characters: letters, digits, \".\", \"_\", \":\" and \"-\".", field, MaxReplaceKeyLength)
		}
	}
	return nil
}

func assertActionNumber(n *int, field string) error {
	if n != nil && (*n < 1 || *n > 16) {
		return invalidRequest("`%s` must be an integer 1–16.", field)
	}
	return nil
}

// phpTrimSet is what PHP's trim() strips by default: what the server removes
// from both ends of an Idempotency-Key.
const phpTrimSet = " \t\n\r\x00\x0b"

// normalizeIdempotencyKey normalizes a key the way the server reads it
// (RequestIdempotency::keyFrom): trimmed, then 1 to 255 characters. It travels
// as the Idempotency-Key header, so it must also be printable ASCII (space
// included): a header cannot carry more, and a byte above 0x7E reaches the
// server as invalid UTF-8.
func normalizeIdempotencyKey(value, field string) (string, error) {
	key := strings.Trim(value, phpTrimSet)
	ok := len(key) >= 1 && len(key) <= MaxIdempotencyKeyLength
	for i := 0; ok && i < len(key); i++ {
		ok = key[i] >= 0x20 && key[i] <= 0x7E
	}
	if !ok {
		return "", invalidRequest("`%s` must be 1–%d printable ASCII characters (letters, digits, punctuation or spaces).", field, MaxIdempotencyKeyLength)
	}
	return key, nil
}

// rawString reads a string field out of a decoded JSON object.
func rawString(m map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := m[key]
	if !ok {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// rawIsNull reports whether the field is present and JSON null.
func rawIsNull(m map[string]json.RawMessage, key string) bool {
	raw, ok := m[key]
	return ok && string(bytes.TrimSpace(raw)) == "null"
}

// rawNullableString reports whether the field is present and a string or null.
func rawNullableString(m map[string]json.RawMessage, key string) bool {
	if rawIsNull(m, key) {
		return true
	}
	_, ok := rawString(m, key)
	return ok
}

// decodeMap decodes a JSON object into its raw fields.
func decodeMap(raw []byte) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) && json.Unmarshal(raw, &m) == nil {
		return m, true
	}
	return nil, false
}

// sameID compares ids case-insensitively: UUIDs may be held in either case.
func sameID(received, expected string) bool { return strings.EqualFold(received, expected) }
