package pingroom

// Buttons on a Ping: the reserved data.actions key, checked client-side the
// way the server's PingActionRules checks it, so a button the server would
// refuse fails here, before any request, with the same reason. Pinned by
// testdata/contracts/ping-actions.json (a copy of docs/contracts/ping-actions.json).
//
// One difference from the TypeScript SDK, which has the same checks: Go's
// standard library has no URL parser that tolerates everything WHATWG's does,
// so the second "read it again as a URL" pass over a button URL is left to the
// server. Nothing here is stricter than the server.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pingroom/pingroom-go/internal/norm"
)

// Limits on the buttons of one Ping (pinned to docs/contracts/ping-actions.json).
const (
	// MaxPingActions is the most buttons one Ping carries.
	MaxPingActions = 3
	// MaxPingActionLabelLength is a button label's cap, in characters, after cleaning.
	MaxPingActionLabelLength = 26
	// MaxPingActionURLLength is a button URL's cap, in bytes.
	MaxPingActionURLLength = 2048
	// MaxPingActionBodyBytes is a webhook button body's cap, measured like MaxDataBytes.
	MaxPingActionBodyBytes = 1024
	// MaxPingActionBodyKeys is the most top-level keys of a webhook button body.
	MaxPingActionBodyKeys = 10
	// PingActionRunWindowHours is how long a webhook button can be run after its Ping was sent.
	PingActionRunWindowHours = 24
)

// PingActionIDPattern is what a button id must match.
var PingActionIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,24}$`)

// PingActionType is what a button does when tapped.
type PingActionType string

// The button types.
const (
	// ActionOpenURL opens an https page in the app's browser.
	ActionOpenURL PingActionType = "open_url"
	// ActionWebhook tells your server: PingRoom POSTs a signed notification.action event to the URL.
	ActionWebhook PingActionType = "webhook"
)

// PingActionStyle is how a button is drawn.
type PingActionStyle string

// The button styles.
const (
	StyleDefault PingActionStyle = "default"
	StylePrimary PingActionStyle = "primary"
	// StyleDanger draws a destructive-looking button.
	StyleDanger PingActionStyle = "danger"
)

var actionKeys = map[string]bool{"id": true, "label": true, "type": true, "url": true, "style": true, "body": true}

// nonPublicTLDs are last labels that never name a public host (server: NON_PUBLIC_TLDS).
var nonPublicTLDs = map[string]bool{
	"localhost": true, "localdomain": true, "local": true, "internal": true, "lan": true,
	"intranet": true, "corp": true, "home": true, "arpa": true, "onion": true, "test": true,
	"invalid": true, "example": true,
}

const messageProhibited = "Buttons (data.actions) can only be sent with an ordinary Ping from an agent or an incoming webhook."

var (
	reHostLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	reHostTLD   = regexp.MustCompile(`^(?:[a-z]{2,63}|xn--[a-z0-9-]{1,59})$`)
	reAuthority = regexp.MustCompile(`^([A-Za-z0-9.-]+)(?::([0-9]{1,5}))?$`)

	// The server's two address patterns use look-behind and look-ahead, which
	// RE2 has not. Each is rewritten with the boundary characters consumed
	// (^ or the previous character; $ or the next one). Whether a match exists
	// is the same question either way.
	reIPv4 = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])\p{Nd}{1,3}(?:\.\p{Nd}{1,3}){3}(?:$|[^\p{L}\p{N}])`)
	reHost = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_-])[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?` +
		`(?:\.[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?)*` +
		`\.(?:\p{L}{2,}|xn--[a-z0-9-]+)(?:$|[^\p{L}\p{N}])`)
)

// lowerFull lowercases like JavaScript's toLowerCase and PHP's mb_strtolower
// for the characters that matter here: the simple mapping plus the one
// unconditional multi-character mapping, U+0130 (İ) to "i" and U+0307.
func lowerFull(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0x130 {
			b.WriteString("i" + string(rune(0x307)))
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// pingActionComparisonForm is the form two labels are compared in:
// compatibility-folded (NFKC), lowercased, letters, digits and combining marks
// only. "👍 Pong Back", "pong-back" and "ＰＯＮＧ ＢＡＣＫ" all compare as "pongback".
func pingActionComparisonForm(label string) string {
	var b strings.Builder
	for _, r := range lowerFull(norm.NFKC(label)) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pingActionLabelLooksLikeAddress reports whether a label holds anything
// shaped like a destination: a scheme, "www.", a dotted IPv4 address, or
// name.tld with an alphabetic or punycode TLD, after compatibility folding and
// with the ideographic full stops browsers treat as dots.
func pingActionLabelLooksLikeAddress(label string) bool {
	folded := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, label)
	folded = lowerFull(norm.NFKC(folded))
	folded = strings.NewReplacer(string(rune(0x3002)), ".", string(rune(0xFF0E)), ".", string(rune(0xFF61)), ".").Replace(folded)

	if strings.Contains(folded, "://") || strings.Contains(folded, "www.") {
		return true
	}
	return reIPv4.MatchString(folded) || reHost.MatchString(folded)
}

// cleanPingActionLabel cleans one label the way the server does: NFC; refuse
// every control, private-use and invisible formatting character except the
// zero-width (non-)joiners and the emoji tag block; collapse runs of spaces;
// trim; then refuse an empty, overlong, address-shaped or reserved label. It
// returns the cleaned label, or the refusal.
func cleanPingActionLabel(label string) (cleaned string, problem string) {
	const needsLabel = "A button needs a label."
	if !utf8.ValidString(label) {
		return "", needsLabel
	}
	cleaned = norm.NFC(label)
	for _, r := range cleaned {
		if unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp, unicode.Co) ||
			unicode.Is(unicode.Cf, r) && r != 0x200C && r != 0x200D && !(r >= 0xE0020 && r <= 0xE007F) {
			return "", "A button label may not contain line breaks, control characters or invisible formatting characters."
		}
	}
	cleaned = collapseSpaces(cleaned)
	if cleaned == "" {
		return "", needsLabel
	}
	if characterLength(cleaned) > MaxPingActionLabelLength {
		return "", fmt.Sprintf("A button label is at most %d characters.", MaxPingActionLabelLength)
	}
	if pingActionLabelLooksLikeAddress(cleaned) {
		return "", "A button label may not contain a web address, domain name or IP address. The app shows where the button goes."
	}
	if reservedPingActionLabels[pingActionComparisonForm(cleaned)] {
		return "", "That label is one of PingRoom's own buttons. Choose another."
	}
	return cleaned, ""
}

// collapseSpaces replaces each run of Zs characters with one space and trims
// the spaces at both ends.
func collapseSpaces(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if unicode.Is(unicode.Zs, r) {
			if !inSpace {
				b.WriteByte(' ')
			}
			inSpace = true
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), " ")
}

// isPublicPingActionHostname reports whether host is a lowercase ASCII
// hostname of at least two labels whose last label is alphabetic (or
// punycode) and not a special-use name.
func isPublicPingActionHostname(host string) bool {
	if host == "" || len(host) > 253 || strings.HasSuffix(host, ".") {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !reHostLabel.MatchString(label) {
			return false
		}
	}
	tld := labels[len(labels)-1]
	return reHostTLD.MatchString(tld) && !nonPublicTLDs[tld]
}

// pingActionURLVerdict applies the URL rules for both button types and
// returns the host the server derives, or the refusal: https://, printable
// ASCII only, a bare hostname as the authority (and a port for a link only), a
// public hostname. An internationalized domain must arrive as punycode. The
// server checks a webhook target again when it delivers (DNS, private
// addresses), which this cannot.
func pingActionURLVerdict(rawURL string, actionType string) (host string, problem string) {
	if rawURL == "" {
		return "", "A button needs a url."
	}
	if len(rawURL) > MaxPingActionURLLength {
		return "", fmt.Sprintf("A button url is at most %d characters.", MaxPingActionURLLength)
	}
	if !strings.HasPrefix(rawURL, "https://") {
		return "", "A button url must start with https://."
	}
	for i := 0; i < len(rawURL); i++ {
		if rawURL[i] < 0x21 || rawURL[i] > 0x7E {
			return "", "A button url may contain only printable ASCII characters: percent-encode the rest, and give an internationalized domain in its punycode (xn--) form."
		}
	}
	if strings.Contains(rawURL, `\`) {
		return "", "A button url may contain only printable ASCII characters: percent-encode the rest, and give an internationalized domain in its punycode (xn--) form."
	}

	rest := rawURL[len("https://"):]
	authority := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority = rest[:end]
	}
	m := reAuthority.FindStringSubmatch(authority)
	if m == nil {
		return "", "A button url needs a plain hostname: no user name or password, no IP address in brackets."
	}
	host = strings.ToLower(m[1])
	if m[2] != "" {
		if actionType == string(ActionWebhook) {
			return "", "A webhook button url cannot name a port: deliveries go to the standard HTTPS port."
		}
		if port, _ := strconv.Atoi(m[2]); port < 1 || port > 65535 {
			return "", "A button url has an invalid port."
		}
	}
	if !isPublicPingActionHostname(host) {
		return "", "A button url needs a public hostname such as example.com: no IP address, localhost or internal name."
	}
	return host, ""
}

// pingActionBodyProblem checks a webhook button's body: a JSON object of at
// most 10 top-level keys and 1024 bytes as PHP's escaped json_encode measures
// it. An object whose keys are exactly "0", "1", ... is a list to the server.
func pingActionBodyProblem(body any) string {
	obj, ok := body.(map[string]any)
	if !ok || isPHPList(obj) {
		return "A webhook button body must be a JSON object."
	}
	if len(obj) > MaxPingActionBodyKeys {
		return fmt.Sprintf("A webhook button body takes at most %d keys.", MaxPingActionBodyKeys)
	}
	encoded, err := marshalJSON(obj)
	if err != nil {
		return "A webhook button body must be valid UTF-8 JSON."
	}
	if serverJSONByteLength(encoded) > MaxPingActionBodyBytes {
		return fmt.Sprintf("A webhook button body must not exceed %d bytes.", MaxPingActionBodyBytes)
	}
	return ""
}

// isPHPList reports whether PHP would decode the object as a list: its keys
// are exactly "0", "1", ... (in any order, since PHP and JavaScript both
// order integer keys ascending).
func isPHPList(obj map[string]any) bool {
	if len(obj) == 0 {
		return false
	}
	for i := 0; i < len(obj); i++ {
		if _, ok := obj[strconv.Itoa(i)]; !ok {
			return false
		}
	}
	return true
}

// buttonProblems collects field refusals in the order they were found.
type buttonProblems struct {
	fields   []string
	messages map[string]string
}

func (p *buttonProblems) add(field, message string) {
	if p.messages == nil {
		p.messages = map[string]string{}
	}
	if _, seen := p.messages[field]; !seen {
		p.fields = append(p.fields, field)
	}
	p.messages[field] = message
}

func (p *buttonProblems) len() int { return len(p.fields) }

func (p *buttonProblems) String() string {
	parts := make([]string, len(p.fields))
	for i, f := range p.fields {
		parts[i] = f + ": " + p.messages[f]
	}
	return strings.Join(parts, " ")
}

// normalizedAction is a button as the server stores it: the id defaulted to
// a1..a3, the cleaned label, the host derived from the URL.
type normalizedAction struct {
	id, label, actionType, style, url, host string
}

// normalizePingActions validates a data.actions value (as decoded from JSON)
// the way the server's PingActionRules::normalize does.
func normalizePingActions(actions any) ([]normalizedAction, *buttonProblems) {
	problems := &buttonProblems{}
	list, ok := actions.([]any)
	if !ok {
		problems.add("data.actions", "Buttons (data.actions) must be a list.")
		return nil, problems
	}
	if len(list) == 0 || len(list) > MaxPingActions {
		problems.add("data.actions", fmt.Sprintf("A Ping takes 1 to %d buttons.", MaxPingActions))
		return nil, problems
	}

	var normalized []normalizedAction
	seen := map[string]bool{}
	for index, item := range list {
		field := fmt.Sprintf("data.actions.%d", index)
		before := problems.len()

		action, isObject := item.(map[string]any)
		if !isObject || (len(action) > 0 && isPHPList(action)) {
			problems.add(field, "Each button must be an object.")
			continue
		}
		var unknown []string
		for key := range action {
			if !actionKeys[key] {
				unknown = append(unknown, key)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			problems.add(field, "Unknown button field: "+strings.Join(unknown, ", ")+".")
			continue
		}

		id := fmt.Sprintf("a%d", index+1)
		if v, present := action["id"]; present && v != nil {
			s, isString := v.(string)
			switch {
			case !isString || !PingActionIDPattern.MatchString(s):
				problems.add(field+".id", `A button id is 1 to 24 characters: lowercase letters, digits, "-" and "_".`)
			case seen[s]:
				problems.add(field+".id", "Each button on a Ping needs its own id.")
			default:
				seen[s] = true
				id = s
			}
		} else if seen[id] {
			problems.add(field+".id", "Each button on a Ping needs its own id.")
		} else {
			seen[id] = true
		}

		actionType, _ := action["type"].(string)
		if actionType != string(ActionOpenURL) && actionType != string(ActionWebhook) {
			problems.add(field+".type", "A button type is open_url or webhook.")
			actionType = ""
		}

		style := string(StyleDefault)
		if v, present := action["style"]; present && v != nil {
			s, isString := v.(string)
			if !isString || (s != "default" && s != "primary" && s != "danger") {
				problems.add(field+".style", "A button style is default, primary or danger.")
			} else {
				style = s
			}
		}

		rawLabel, isString := action["label"].(string)
		label, labelProblem := "", "A button needs a label."
		if isString {
			label, labelProblem = cleanPingActionLabel(rawLabel)
		}
		if labelProblem != "" {
			problems.add(field+".label", labelProblem)
		}

		urlType := actionType
		if urlType == "" {
			urlType = string(ActionOpenURL)
		}
		rawURL, _ := action["url"].(string)
		host, urlProblem := pingActionURLVerdict(rawURL, urlType)
		if urlProblem != "" {
			problems.add(field+".url", urlProblem)
		}

		if body, present := action["body"]; present && body != nil {
			problem := "Only a webhook button takes a body."
			if actionType == string(ActionWebhook) {
				problem = pingActionBodyProblem(body)
			}
			if problem != "" {
				problems.add(field+".body", problem)
			}
		}

		if problems.len() != before {
			continue
		}
		normalized = append(normalized, normalizedAction{
			id: id, label: label, actionType: actionType, style: style, url: rawURL, host: host,
		})
	}
	if problems.len() > 0 {
		return nil, problems
	}
	return normalized, problems
}

// assertPingActionsData refuses a data object whose buttons the server would
// refuse, naming every field. It does nothing without data.actions.
func assertPingActionsData(obj map[string]any) error {
	actions, present := obj["actions"]
	if !present || actions == nil {
		return nil
	}
	if _, problems := normalizePingActions(actions); problems.len() > 0 {
		return invalidData("Invalid buttons: %s", problems.String())
	}
	return nil
}

// refusePingActionsData refuses data.actions on a route that never carries
// buttons (a Question, a handoff, an approval, a live-progress stream, a
// replacement). The server answers 422 there; this says so before the request.
func refusePingActionsData(obj map[string]any, where string) error {
	if actions, present := obj["actions"]; !present || actions == nil {
		return nil
	}
	return invalidData("%s cannot carry buttons. %s", where, messageProhibited)
}

// assertDataWithoutActions validates data and refuses buttons in it.
func assertDataWithoutActions(data any, where string) error {
	obj, err := assertStructuredData(data)
	if err != nil {
		return err
	}
	return refusePingActionsData(obj, where)
}

// PingActionInput is one button as you send it, in data.actions (at most
// three). Build it with OpenURLAction or WebhookAction, which check it the way
// the server does.
type PingActionInput struct {
	// ID is [a-z0-9_-]{1,24}, unique on the Ping. It defaults to a1, a2, a3 by position.
	ID string `json:"id,omitempty"`
	// Label is 1 to 26 characters after cleaning: no line breaks, control or
	// invisible formatting characters, nothing shaped like a web address,
	// domain or IP address, and not one of PingRoom's own buttons (Pong back,
	// Mute room, Confirm, the claim buttons) in any language.
	Label string         `json:"label"`
	Type  PingActionType `json:"type"`
	// URL is https only, printable ASCII, a public hostname (punycode for an
	// internationalized one), no user name or password, at most 2048
	// characters. A webhook URL takes no port.
	URL   string          `json:"url"`
	Style PingActionStyle `json:"style,omitempty"`
	// Body is for a webhook button only: a JSON object (at most 10 keys and
	// 1024 bytes) echoed to your URL as "body" on every tap. Never shown to
	// recipients.
	Body map[string]any `json:"body,omitempty"`
}

// PingActionOption customizes a button built by OpenURLAction or WebhookAction.
type PingActionOption func(*PingActionInput)

// WithActionID sets the button's id (default a1, a2, a3 by position).
func WithActionID(id string) PingActionOption { return func(a *PingActionInput) { a.ID = id } }

// WithActionStyle sets the button's style (StyleDefault, StylePrimary, StyleDanger).
func WithActionStyle(style PingActionStyle) PingActionOption {
	return func(a *PingActionInput) { a.Style = style }
}

// WithActionBody sets a webhook button's body.
func WithActionBody(body map[string]any) PingActionOption {
	return func(a *PingActionInput) { a.Body = body }
}

// OpenURLAction builds a button that opens an https link. The app shows the
// link's host under the label and opens it in its browser; the URL never
// rides the push.
//
// Buttons go in the reserved "actions" key of PingInput.Data (or of an
// incoming webhook's Data), at most three, as []PingActionInput:
//
//	open, _ := pingroom.OpenURLAction("Open dashboard", "https://grafana.example.com/d/disk")
//	ping := pingroom.PingInput{Message: "Disk 91% on db-2", Data: map[string]any{"actions": []pingroom.PingActionInput{open}}}
//
// Not in public or personal rooms, not with RequiresAck, never on a question,
// handoff, approval, live stream, replacement or quick-action press, and a
// Ping with buttons cannot be replaced. The returned error is an *Error with
// CodeInvalidData when the server would refuse the button.
func OpenURLAction(label, url string, opts ...PingActionOption) (PingActionInput, error) {
	a := PingActionInput{Label: label, Type: ActionOpenURL, URL: url}
	for _, o := range opts {
		o(&a)
	}
	if a.Body != nil {
		return PingActionInput{}, invalidData("pingroom.OpenURLAction: only a webhook button takes a body.")
	}
	return buildAction(a)
}

// WebhookAction builds a button whose tap PingRoom delivers to your https URL
// as a signed notification.action event (once per person, for 24 hours). The
// phone never calls your URL, and the URL and body are never shown to anyone.
// The URL takes no port, and the room owner must be on Pro. Keep the Ping's
// ActionSigningSecret from the send result to verify each delivery with
// VerifyWebhookSignature.
func WebhookAction(label, url string, opts ...PingActionOption) (PingActionInput, error) {
	a := PingActionInput{Label: label, Type: ActionWebhook, URL: url}
	for _, o := range opts {
		o(&a)
	}
	return buildAction(a)
}

func buildAction(a PingActionInput) (PingActionInput, error) {
	encoded, err := marshalJSON(a)
	if err != nil {
		return PingActionInput{}, invalidData("pingroom: the button is not JSON-serializable.")
	}
	var generic any
	if err := decodeUseNumber(encoded, &generic); err != nil {
		return PingActionInput{}, invalidData("pingroom: the button is not JSON-serializable.")
	}
	actions, problems := normalizePingActions([]any{generic})
	if problems.len() > 0 || len(actions) != 1 {
		parts := make([]string, 0, problems.len())
		for _, f := range problems.fields {
			name := strings.TrimPrefix(strings.TrimPrefix(f, "data.actions.0"), ".")
			if name == "" {
				name = "button"
			}
			parts = append(parts, name+": "+problems.messages[f])
		}
		return PingActionInput{}, invalidData("pingroom: %s", strings.Join(parts, " "))
	}
	// The cleaned label is what every recipient sees.
	a.Label = actions[0].label
	return a, nil
}

func decodeUseNumber(raw []byte, dst any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	return dec.Decode(dst)
}
