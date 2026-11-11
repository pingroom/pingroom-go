package pingroom

import (
	"net/url"
	"strings"
)

// escapeSegment percent-encodes one URL path segment exactly as JavaScript's
// encodeURIComponent does, so a request goes out with the same bytes the
// TypeScript SDK sends. Only A-Z a-z 0-9 - _ . ! ~ * ' ( ) stay as they are.
//
// It refuses an empty segment, "." and "..": URL parsing would resolve the dot
// segments, so a call for id ".." would request another route entirely.
func escapeSegment(segment string) (string, error) {
	if segment == "" || segment == "." || segment == ".." {
		return "", invalidRequest("A path parameter may not be empty, `.` or `..`.")
	}
	return encodeURIComponent(segment), nil
}

// pathf builds a request path from literal parts and escaped segments:
// pathf("/api/agent/rooms/", code, "/notifications"). The segments are the
// even-position arguments after the first literal.
func pathf(parts ...string) (string, error) {
	var b strings.Builder
	for i, p := range parts {
		if i%2 == 0 {
			b.WriteString(p)
			continue
		}
		seg, err := escapeSegment(p)
		if err != nil {
			return "", err
		}
		b.WriteString(seg)
	}
	return b.String(), nil
}

const uriUnreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()"

func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(uriUnreserved, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// isLoopbackHost reports whether hostname (without brackets or port) is a
// loopback development host.
func isLoopbackHost(hostname string) bool {
	h := strings.ToLower(hostname)
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost")
}

// parseSecureURL parses a base or webhook URL and refuses what must never
// carry a credential: https always passes; http passes only for a loopback
// host or when allowInsecure is set; anything else, and any URL with embedded
// credentials, is refused. The error never echoes the value, because an
// incoming-webhook URL carries its secret in the path and errors end up in logs.
func parseSecureURL(raw string, allowInsecure bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.User != nil || (u.Host == "" && (u.Scheme == "http" || u.Scheme == "https")) {
		return nil, newError(CodeInvalidURL, "Invalid URL (value withheld because it may contain a secret).")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u, nil
	case "http":
		if allowInsecure || isLoopbackHost(u.Hostname()) {
			return u, nil
		}
	}
	return nil, newError(CodeInsecureURL,
		"Refusing to send credentials over an insecure URL ("+u.Scheme+"://"+u.Host+"). "+
			"Use https, or pass WithAllowInsecure(true) for trusted local development.")
}

// redactURLInMessage strips a URL out of an error message, keeping only its
// origin. A webhook URL carries its secret in the path, and Go's network
// errors quote the URL they were given.
func redactURLInMessage(message string, u *url.URL, raw string) string {
	origin := u.Scheme + "://" + u.Host
	out := message
	for _, full := range []string{raw, u.String()} {
		if full != "" {
			out = strings.ReplaceAll(out, full, origin+"/[redacted]")
		}
	}
	for _, tail := range []string{u.EscapedPath() + queryPart(u) + fragmentPart(u), u.EscapedPath(), u.Path} {
		if len(tail) > 1 {
			out = strings.ReplaceAll(out, tail, "/[redacted]")
		}
	}
	return out
}

func queryPart(u *url.URL) string {
	if u.RawQuery == "" && !u.ForceQuery {
		return ""
	}
	return "?" + u.RawQuery
}

func fragmentPart(u *url.URL) string {
	if u.Fragment == "" {
		return ""
	}
	return "#" + u.EscapedFragment()
}
