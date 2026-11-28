package pingroom

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strings"
)

// Reserved keys inside a Ping's structured data. LinkPing and LocationPing
// build those fragments with client-side validation, so a bad value fails
// fast instead of at the API boundary. Merge a fragment into the data with
// MergeData.

const (
	maxLinkURLLength     = 2048
	maxLinkLabelLength   = 26
	maxLocationLabel     = 100
	maxLocationAddress   = 255
	linkSchemeSeparators = "/?#"
)

// MergeData merges data objects into one new map, later maps winning on a
// duplicate key. It is for combining your own data with a LinkPing or
// LocationPing fragment:
//
//	data := pingroom.MergeData(map[string]any{"commit": "abc123"}, link)
func MergeData(parts ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, part := range parts {
		for k, v := range part {
			out[k] = v
		}
	}
	return out
}

// LinkPingInput is a link Ping: a Ping with a tappable button that opens a URL.
type LinkPingInput struct {
	// URL is an absolute http(s) URL opened when the recipient taps the link button. At most 2048 characters.
	URL string
	// ButtonLabel is the text on the link button, at most 26 characters. The
	// device shows a generic label when it is empty.
	ButtonLabel string
}

var reAnyScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// LinkPing builds the data fragment for a link Ping: the reserved "url" and
// "button_label" keys. Merge it into a Ping's Data (MergeData).
//
//	link, err := pingroom.LinkPing(pingroom.LinkPingInput{URL: "https://ci.example.com/b/512", ButtonLabel: "Open build"})
//	ping := pingroom.PingInput{Message: "Build 512 ready", Data: pingroom.MergeData(map[string]any{"commit": "abc123"}, link)}
//
// It returns an *Error with CodeInvalidData for a URL that is not an absolute
// http(s) URL, a URL over 2048 characters, or a label over 26 characters
// (counted in code points, as the server counts them).
func LinkPing(in LinkPingInput) (map[string]any, error) {
	if !reAnyScheme.MatchString(in.URL) {
		return nil, invalidData("pingroom.LinkPing: URL is not a valid URL")
	}
	lower := strings.ToLower(in.URL)
	if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return nil, invalidData("pingroom.LinkPing: URL must be an absolute http(s) URL")
	}
	// A URL needs a host: whatever follows the scheme up to the first / ? or #.
	// Spaces are fine in a path or query (a browser encodes them) but not in the host.
	rest := in.URL[strings.Index(in.URL, "://")+3:]
	authority := rest
	if end := strings.IndexAny(rest, linkSchemeSeparators); end >= 0 {
		authority = rest[:end]
	}
	if authority == "" || strings.ContainsAny(authority, " \t\r\n") || !validLinkHostPort(authority) {
		return nil, invalidData("pingroom.LinkPing: URL is not a valid URL")
	}
	if characterLength(in.URL) > maxLinkURLLength {
		return nil, invalidData("pingroom.LinkPing: URL must be at most %d characters", maxLinkURLLength)
	}
	if characterLength(in.ButtonLabel) > maxLinkLabelLength {
		return nil, invalidData("pingroom.LinkPing: ButtonLabel must be at most %d characters", maxLinkLabelLength)
	}
	out := map[string]any{"url": in.URL}
	if in.ButtonLabel != "" {
		out["button_label"] = in.ButtonLabel
	}
	return out, nil
}

// LocationPingInput is a location Ping: a map-ready point attached to a Ping.
type LocationPingInput struct {
	// Latitude is in decimal degrees, inclusive -90 to 90.
	Latitude float64
	// Longitude is in decimal degrees, inclusive -180 to 180.
	Longitude float64
	// Label is an optional display label, at most 100 Unicode characters.
	Label string
	// Address is an optional human-readable address, at most 255 Unicode characters.
	Address string
}

// LocationPingLocation is the validated value stored under the reserved
// "location" key of a Ping's data.
type LocationPingLocation struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Label     string  `json:"label,omitempty"`
	Address   string  `json:"address,omitempty"`
}

// LocationPing builds and validates the reserved "location" fragment for a
// location Ping. Merge it into a Ping's Data (MergeData).
//
// It returns an *Error with CodeInvalidData for a coordinate that is not
// finite or is out of range, or a label or address over its cap.
func LocationPing(in LocationPingInput) (map[string]any, error) {
	loc, err := validateLocation(in.Latitude, in.Longitude, in.Label, in.Address)
	if err != nil {
		return nil, err
	}
	return map[string]any{"location": loc}, nil
}

func validateLocation(lat, lon float64, label, address string) (LocationPingLocation, error) {
	if math.IsNaN(lat) || math.IsInf(lat, 0) {
		return LocationPingLocation{}, invalidData("pingroom.LocationPing: Latitude must be a finite JSON number")
	}
	if math.IsNaN(lon) || math.IsInf(lon, 0) {
		return LocationPingLocation{}, invalidData("pingroom.LocationPing: Longitude must be a finite JSON number")
	}
	if lat < -90 || lat > 90 {
		return LocationPingLocation{}, invalidData("pingroom.LocationPing: Latitude must be between -90 and 90")
	}
	if lon < -180 || lon > 180 {
		return LocationPingLocation{}, invalidData("pingroom.LocationPing: Longitude must be between -180 and 180")
	}
	if characterLength(label) > maxLocationLabel {
		return LocationPingLocation{}, invalidData("pingroom.LocationPing: Label must be at most %d characters", maxLocationLabel)
	}
	if characterLength(address) > maxLocationAddress {
		return LocationPingLocation{}, invalidData("pingroom.LocationPing: Address must be at most %d characters", maxLocationAddress)
	}
	return LocationPingLocation{Latitude: lat, Longitude: lon, Label: label, Address: address}, nil
}

// ExtractLocationPing reads a valid reserved location out of a received data
// value (Notification.Data, for example). Invalid or absent location metadata
// is ignored, with false, instead of failing while a notification feed is
// being processed.
func ExtractLocationPing(data json.RawMessage) (LocationPingLocation, bool) {
	var holder struct {
		Location *struct {
			Latitude  *float64 `json:"latitude"`
			Longitude *float64 `json:"longitude"`
			Label     *string  `json:"label"`
			Address   *string  `json:"address"`
		} `json:"location"`
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) || json.Unmarshal(data, &holder) != nil || holder.Location == nil {
		return LocationPingLocation{}, false
	}
	l := holder.Location
	if l.Latitude == nil || l.Longitude == nil {
		return LocationPingLocation{}, false
	}
	var label, address string
	if l.Label != nil {
		label = *l.Label
	}
	if l.Address != nil {
		address = *l.Address
	}
	loc, err := validateLocation(*l.Latitude, *l.Longitude, label, address)
	if err != nil {
		return LocationPingLocation{}, false
	}
	return loc, true
}

// validLinkHostPort reports whether a URL's authority has a host and, when it
// names a port, a numeric one a URL can carry. The TypeScript SDK's URL parser
// and the server both refuse "https://h:abc/" and "https://h:99999/", so this
// refuses them before the request instead of after a 422.
func validLinkHostPort(authority string) bool {
	hostport := authority
	if at := strings.LastIndex(hostport, "@"); at >= 0 {
		hostport = hostport[at+1:]
	}
	host, port := hostport, ""
	if strings.HasPrefix(hostport, "[") {
		end := strings.Index(hostport, "]")
		if end < 0 {
			return false
		}
		host, port = hostport[:end+1], hostport[end+1:]
		if port != "" && !strings.HasPrefix(port, ":") {
			return false
		}
		port = strings.TrimPrefix(port, ":")
	} else if colon := strings.LastIndex(hostport, ":"); colon >= 0 {
		host, port = hostport[:colon], hostport[colon+1:]
	}
	if host == "" {
		return false
	}
	if port == "" {
		return true
	}
	if len(port) > 5 {
		return false
	}
	n := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n <= 65535
}
