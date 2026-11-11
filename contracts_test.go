package pingroom

// These tests replay the cross-repo contract fixtures in testdata/contracts/
// (copies of the PingRoom workspace's docs/contracts/, see the README there)
// through the SDK's own validators, so a disagreement with the server fails
// here instead of surfacing as a 422 in production.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func loadFixture(t testing.TB, name string, dst any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "contracts", name))
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestVendoredFixturesMatchTheWorkspaceCopiesWhenTheyAreCheckedOut(t *testing.T) {
	dir := filepath.Join("..", "docs", "contracts")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("docs/contracts is not checked out beside this module (the public repository)")
	}
	for _, name := range []string{"structured-ping-vectors.json", "text-limits.json", "ping-actions.json", "live-templates.json"} {
		want, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join("testdata", "contracts", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("testdata/contracts/%s differs from docs/contracts/%s: refresh the copy (see testdata/contracts/README.md)", name, name)
		}
	}
}

// --- structured-ping-vectors.json ------------------------------------------------------

type spvFixture struct {
	Contract string `json:"contract"`
	Version  int    `json:"version"`
	Limits   struct {
		DataMaxBytes               int `json:"dataMaxBytes"`
		DataMaxKeys                int `json:"dataMaxKeys"`
		IdempotencyKeyMaxCodePoint int `json:"idempotencyKeyMaxCodePoints"`
		ButtonLabelMaxCodePoints   int `json:"buttonLabelMaxCodePoints"`
	} `json:"limits"`
	Regenerate string `json:"regenerate"`
	Data       []struct {
		ID          string   `json:"id"`
		Data        any      `json:"data"`
		ServerBytes *int     `json:"serverBytes"`
		Accepted    bool     `json:"accepted"`
		Reasons     []string `json:"reasons"`
	} `json:"data"`
	IdempotencyKey []struct {
		ID       string  `json:"id"`
		Key      string  `json:"key"`
		Accepted bool    `json:"accepted"`
		Trimmed  *string `json:"trimmed"`
	} `json:"idempotencyKey"`
	ButtonLabel []struct {
		ID       string `json:"id"`
		Label    string `json:"label"`
		Accepted bool   `json:"accepted"`
	} `json:"buttonLabel"`
}

type sender struct {
	name string
	// send calls the method with the data (nil for none) and key ("" for none).
	send func(c *Client, data any, key string) error
	data bool
	key  bool
}

func senders() []sender {
	ctx := context.Background()
	return []sender{
		{"Broadcast", func(c *Client, data any, key string) error {
			_, err := c.Broadcast(ctx, "AB12", PingInput{Message: "hi", Data: data, IdempotencyKey: key})
			return err
		}, true, true},
		{"Handoffs.RequestAck", func(c *Client, data any, key string) error {
			_, err := c.Handoffs.RequestAck(ctx, HandoffInput{Prompt: "hi", Data: data, IdempotencyKey: key})
			return err
		}, true, true},
		{"Approvals.Request", func(c *Client, data any, key string) error {
			_, err := c.Approvals.Request(ctx, "AB12", ApprovalInput{Question: "Ship?", Data: data, IdempotencyKey: key})
			return err
		}, true, true},
		{"Questions.Ask", func(c *Client, data any, key string) error {
			_, err := c.Questions.Ask(ctx, "AB12", QuestionInput{Prompt: "Ship?", Data: data, IdempotencyKey: key})
			return err
		}, true, true},
		{"Live.Push", func(c *Client, data any, key string) error {
			_, err := c.Live.Push(ctx, "AB12", LiveStatusPing{CorrelationID: "c1", LiveStatus: LiveStatus{State: "active", Message: "x"}, Data: data})
			return err
		}, true, false},
		{"SendIncomingWebhook", func(c *Client, data any, key string) error {
			_, err := c.SendIncomingWebhook(ctx, "https://example.test/webhooks/room/secret", IncomingWebhookPayload{Message: "hi", Data: data, IdempotencyKey: key})
			return err
		}, true, true},
	}
}

func contractClient(t testing.TB) (*Client, *fakeTransport) {
	return newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"id": "x", "state": "pending", "success": true}}))
}

type outcome struct {
	sent   bool
	err    *Error
	record *rec
}

func attempt(t testing.TB, s sender, data any, key string) outcome {
	t.Helper()
	c, ft := contractClient(t)
	err := s.send(c, data, key)
	if err != nil {
		e := asError(t, err)
		if len(ft.all()) != 0 {
			t.Fatalf("%s: refused locally but a request was made anyway", s.name)
		}
		return outcome{err: e}
	}
	if len(ft.all()) != 1 {
		t.Fatalf("%s: expected exactly one request", s.name)
	}
	return outcome{sent: true, record: ft.all()[0]}
}

func dataReason(e *Error) string {
	switch {
	case e.Code != CodeInvalidData:
		return "unknown: " + e.Code + " " + e.Message
	case strings.Contains(e.Message, "at most 25 keys"):
		return "too_many_keys"
	case strings.Contains(e.Message, "too large"):
		return "too_large"
	case strings.Contains(e.Message, "JSON object"):
		return "not_object"
	}
	return "unknown: " + e.Message
}

func TestStructuredPingVectorsFixtureShape(t *testing.T) {
	var f spvFixture
	loadFixture(t, "structured-ping-vectors.json", &f)
	if f.Contract != "structured-ping-vectors" || f.Version != 1 {
		t.Fatalf("fixture = %s v%d", f.Contract, f.Version)
	}
	if f.Limits.DataMaxBytes != MaxDataBytes || f.Limits.DataMaxKeys != MaxDataKeys || f.Limits.IdempotencyKeyMaxCodePoint != MaxIdempotencyKeyLength || f.Limits.ButtonLabelMaxCodePoints != maxLinkLabelLength {
		t.Fatalf("limits = %+v", f.Limits)
	}
	if len(f.Data) < 6 || len(f.IdempotencyKey) < 6 || len(f.ButtonLabel) < 6 {
		t.Fatal("vectors are missing")
	}
}

// Where the SDK and the server disagree today, asserted exactly: a new
// disagreement fails the test, and so does a fixed one still listed here.
// The first three are the TypeScript SDK's own known drift; nothing here is
// the SDK being stricter than the server.
func TestStructuredPingVectorsMeasure(t *testing.T) {
	var f spvFixture
	loadFixture(t, "structured-ping-vectors.json", &f)
	// TrimStrings / ConvertEmptyStringsToNull run before the 8 KB rule, so ""
	// is measured as null (4 bytes) and surrounding whitespace is not measured.
	// The SDK measures what it is given, as the TypeScript SDK does.
	knownDrift := []string{
		"empty-string-becomes-null client=22 server=24",
		"empty-string-null-expansion-at-limit client=8192 server=8194",
		"padded-string-is-trimmed client=29 server=23",
	}
	var observed []string
	for _, v := range f.Data {
		if v.ServerBytes == nil {
			continue
		}
		encoded, err := marshalJSON(v.Data)
		if err != nil {
			t.Fatal(err)
		}
		if got := serverJSONByteLength(encoded); got != *v.ServerBytes {
			observed = append(observed, fmt.Sprintf("%s client=%d server=%d", v.ID, got, *v.ServerBytes))
		}
	}
	if strings.Join(observed, "\n") != strings.Join(knownDrift, "\n") {
		t.Fatalf("unexpected SDK/server disagreement on the byte count.\n got: %v\nwant: %v\n%s", observed, knownDrift, f.Regenerate)
	}
}

func TestStructuredPingVectorsEverySenderThatTakesDataAgreesWithTheServer(t *testing.T) {
	var f spvFixture
	loadFixture(t, "structured-ping-vectors.json", &f)
	// Verdicts that differ, for every sender that takes data. Both are the
	// SDK accepting what the server refuses.
	knownDrift := map[string]bool{
		// The server decodes {"0":..,"1":..} to a PHP list and refuses it as one.
		"numeric-keys-look-like-list": true,
		// The empty string becomes null before the 8 KB rule runs: 8192 bytes as sent, 8194 as measured.
		"empty-string-null-expansion-at-limit": true,
	}
	for _, s := range senders() {
		if !s.data {
			continue
		}
		for _, v := range f.Data {
			got := attempt(t, s, v.Data, "")
			if knownDrift[v.ID] {
				if !got.sent || v.Accepted {
					t.Errorf("%s %s is listed as known drift but now agrees with the server (sent=%v, server accepted=%v): remove it", s.name, v.ID, got.sent, v.Accepted)
				}
				continue
			}
			switch {
			case got.sent != v.Accepted:
				t.Errorf("%s %s: sent=%v, server accepted=%v. %s", s.name, v.ID, got.sent, v.Accepted, f.Regenerate)
			case got.sent:
				var body struct {
					Data json.RawMessage `json:"data"`
				}
				if err := json.Unmarshal(got.record.Body, &body); err != nil {
					t.Fatal(err)
				}
				want, _ := marshalJSON(v.Data)
				sameJSON(t, body.Data, string(want))
			default:
				// Both refuse: the SDK must name a reason the server also found.
				reason := dataReason(got.err)
				ok := false
				for _, r := range v.Reasons {
					ok = ok || r == reason
				}
				if !ok {
					t.Errorf("%s %s: the SDK refused as %s; the server's reasons are %v", s.name, v.ID, reason, v.Reasons)
				}
			}
		}
	}
}

func TestStructuredPingVectorsEverySenderThatTakesAKeyAgreesWithTheServer(t *testing.T) {
	var f spvFixture
	loadFixture(t, "structured-ping-vectors.json", &f)
	// The server accepts any bytes and counts code points. The SDK narrows the
	// key to printable ASCII on purpose, because it travels as an HTTP header
	// and a byte above 0x7E reaches the server as invalid UTF-8. Each of these
	// is "the server would accept it, the SDK refuses it"; none is the other way round.
	narrowed := map[string]bool{
		"form-feed-edges": true, "nbsp-edges": true, "non-ascii-persian": true, "non-ascii-latin1": true, "persian-130-chars": true,
		"emoji-255-chars": true, "inner-control-char": true, "inner-tab": true, "inner-del": true,
	}
	for _, s := range senders() {
		if !s.key {
			continue
		}
		for _, v := range f.IdempotencyKey {
			got := attempt(t, s, nil, v.Key)
			if !got.sent {
				// A key the SDK refuses must be a typed error, never a network failure.
				if got.err.Code != CodeInvalidRequest || !strings.Contains(got.err.Message, "IdempotencyKey") {
					t.Errorf("%s %s: refused as %s %q", s.name, v.ID, got.err.Code, got.err.Message)
				}
				if v.Accepted && !narrowed[v.ID] {
					t.Errorf("%s %s: the SDK refused a key the server accepts (%q)", s.name, v.ID, v.Key)
				}
				if !v.Accepted && narrowed[v.ID] {
					t.Errorf("%s %s listed as narrowed but the server refuses it", s.name, v.ID)
				}
				continue
			}
			header := got.record.Header.Get("Idempotency-Key")
			switch {
			case v.ID == "empty":
				// Go cannot tell an empty key from none, so it is sent without the
				// key where the server would have said 422. Every sender does this.
				if hasHeader(got.record.Header, "Idempotency-Key") {
					t.Errorf("%s: an empty key must send no header", s.name)
				}
			case !v.Accepted:
				t.Errorf("%s %s: the SDK sent a key the server refuses (%q)", s.name, v.ID, v.Key)
			case narrowed[v.ID]:
				t.Errorf("%s %s: listed as narrowed but the SDK sent it", s.name, v.ID)
			case v.Trimmed == nil || header != *v.Trimmed:
				t.Errorf("%s %s: header %q, server trimmed value %v", s.name, v.ID, header, v.Trimmed)
			}
		}
	}
}

func TestStructuredPingVectorsLinkButtonLabelsCountCodePointsLikeTheServer(t *testing.T) {
	var f spvFixture
	loadFixture(t, "structured-ping-vectors.json", &f)
	for _, v := range f.ButtonLabel {
		built, err := LinkPing(LinkPingInput{URL: "https://example.com/build/512", ButtonLabel: v.Label})
		if (err == nil) != v.Accepted {
			t.Errorf("%s: accepted=%v, server=%v", v.ID, err == nil, v.Accepted)
			continue
		}
		if err == nil && built["button_label"] != v.Label {
			t.Errorf("%s: the label changed", v.ID)
		}
	}
}

// --- text-limits.json ----------------------------------------------------------------------

func TestTextLimitsTheSDKEnforcesMatchTheServer(t *testing.T) {
	var f struct {
		Fields map[string]struct {
			Unit string `json:"unit"`
			Max  *int   `json:"max"`
			Min  *int   `json:"min"`
		} `json:"fields"`
	}
	loadFixture(t, "text-limits.json", &f)

	enforced := map[string]int{
		"ping.message.private": MaxPrivatePingMessageLength,
		"ping.message.public":  MaxPingMessageLength,
		"ping.title":           MaxPingTitleLength,
	}
	const outOfScope = "not enforced locally: the SDK leaves it to the server"
	notEnforced := map[string]string{
		"room.name": "room management is not in this SDK", "room.description": "room management is not in this SDK",
		"room.handle": "room management is not in this SDK", "room.password.create": "room management is not in this SDK",
		"room.password.update": "room management is not in this SDK", "personal_room.name": "personal rooms are not in this SDK",
		"personal_room.handle": "personal rooms are not in this SDK", "personal_room.pause_message": "personal rooms are not in this SDK",
		"contact_share.note": "contact shares are not in this SDK", "qr_image.size": "QR images are not in this SDK",
		"quick_ping.label": "quick-action management is not in this SDK", "preset.title": "presets are not in this SDK",
		"preset.slot_label": "presets are not in this SDK", "question.option_label": outOfScope + " (the TypeScript SDK does not check it either)",
		"agent.label": "agent registration is not in this SDK",
	}
	for id, field := range f.Fields {
		_, isEnforced := enforced[id]
		_, isListed := notEnforced[id]
		if isEnforced == isListed {
			t.Errorf("fixture field %q must be in exactly one of enforced / notEnforced (enforced=%v listed=%v)", id, isEnforced, isListed)
		}
		if isEnforced {
			if field.Unit != "code_points" || field.Max == nil || *field.Max != enforced[id] {
				t.Errorf("%s: SDK limit %d, fixture %+v", id, enforced[id], field)
			}
		}
	}
	for id := range enforced {
		if _, ok := f.Fields[id]; !ok {
			t.Errorf("%s is not in the fixture", id)
		}
	}
	for id := range notEnforced {
		if _, ok := f.Fields[id]; !ok {
			t.Errorf("%s is listed but is not in the fixture", id)
		}
	}

	// The limits hold through the real sends, counted in code points.
	c, _ := newPingClient(t)
	ctx := context.Background()
	pub := *f.Fields["ping.message.public"].Max
	title := *f.Fields["ping.title"].Max
	if _, err := c.Broadcast(ctx, "AB12", PingInput{Message: strings.Repeat("😀", pub), Title: strings.Repeat("é", title)}); err != nil {
		t.Fatalf("a message of %d and a title of %d code points must pass: %v", pub, title, err)
	}
	_, err := c.Broadcast(ctx, "AB12", PingInput{Message: strings.Repeat("😀", pub+1)})
	wantCode(t, err, CodeInvalidRequest, 0)
	_, err = c.Broadcast(ctx, "AB12", PingInput{Message: "x", Title: strings.Repeat("é", title+1)})
	wantCode(t, err, CodeInvalidRequest, 0)
}

// --- ping-actions.json -----------------------------------------------------------------------

type paFixture struct {
	Limits struct {
		MaxActions     int      `json:"max_actions"`
		IDPattern      string   `json:"id_pattern"`
		LabelMax       int      `json:"label_max"`
		URLMax         int      `json:"url_max"`
		BodyMaxBytes   int      `json:"body_max_bytes"`
		BodyMaxKeys    int      `json:"body_max_keys"`
		RunWindowHours int      `json:"run_window_hours"`
		Types          []string `json:"types"`
		Styles         []string `json:"styles"`
	} `json:"limits"`
	Signing struct {
		Info    string `json:"info"`
		Vectors []struct {
			JWTSecret      string `json:"jwt_secret"`
			NotificationID string `json:"notification_id"`
			KeyHex         string `json:"key_hex"`
			Secret         string `json:"secret"`
		} `json:"vectors"`
	} `json:"signing"`
	ReservedLabels []string `json:"reserved_labels"`
	LabelVectors   []struct {
		Label    string  `json:"label"`
		Accepted bool    `json:"accepted"`
		Cleaned  *string `json:"cleaned"`
		Reason   *string `json:"reason"`
	} `json:"label_vectors"`
	URLVectors []struct {
		Type     string  `json:"type"`
		URL      string  `json:"url"`
		Accepted bool    `json:"accepted"`
		Host     *string `json:"host"`
		Reason   *string `json:"reason"`
	} `json:"url_vectors"`
}

const regeneratePingActions = "Regenerate the fixture only from Laravel: WRITE_PING_ACTIONS_CONTRACT=1 php artisan test --compact tests/Unit/PingActionsContractTest.php"

func TestPingActionLimitsAreTheServers(t *testing.T) {
	var f paFixture
	loadFixture(t, "ping-actions.json", &f)
	l := f.Limits
	if l.MaxActions != MaxPingActions || l.IDPattern != PingActionIDPattern.String() || l.LabelMax != MaxPingActionLabelLength || l.URLMax != MaxPingActionURLLength ||
		l.BodyMaxBytes != MaxPingActionBodyBytes || l.BodyMaxKeys != MaxPingActionBodyKeys || l.RunWindowHours != PingActionRunWindowHours {
		t.Fatalf("SDK limits disagree with the fixture %+v. %s", l, regeneratePingActions)
	}
	if strings.Join(l.Types, ",") != string(ActionOpenURL)+","+string(ActionWebhook) || strings.Join(l.Styles, ",") != string(StyleDefault)+","+string(StylePrimary)+","+string(StyleDanger) {
		t.Fatalf("types %v styles %v", l.Types, l.Styles)
	}
}

func TestPingActionReservedLabelsAreExactlyTheServers(t *testing.T) {
	var f paFixture
	loadFixture(t, "ping-actions.json", &f)
	if got := ReservedPingActionLabels(); !reflect.DeepEqual(got, f.ReservedLabels) {
		t.Fatalf("the reserved list drifted. %s", regeneratePingActions)
	}
	for _, label := range f.ReservedLabels {
		if got := pingActionComparisonForm(label); got != label {
			t.Errorf("%q is not in its comparison form (%q)", label, got)
		}
	}
	if !sort.StringsAreSorted(f.ReservedLabels) {
		t.Log("the fixture list is not sorted by code point; the SDK keeps the fixture's order")
	}
}

func TestPingActionLabelVectorsGetTheServersVerdictCleanedTextAndReason(t *testing.T) {
	var f paFixture
	loadFixture(t, "ping-actions.json", &f)
	if len(f.LabelVectors) < 10 {
		t.Fatal("label vectors are missing")
	}
	for _, v := range f.LabelVectors {
		cleaned, problem := cleanPingActionLabel(v.Label)
		switch {
		case (problem == "") != v.Accepted:
			t.Errorf("%q: accepted=%v, server=%v (%s)", v.Label, problem == "", v.Accepted, problem)
		case v.Accepted && cleaned != *v.Cleaned:
			t.Errorf("%q: cleaned %q, server %q", v.Label, cleaned, *v.Cleaned)
		case !v.Accepted && problem != *v.Reason:
			t.Errorf("%q: reason %q, server %q", v.Label, problem, *v.Reason)
		}
	}
}

func TestPingActionURLVectorsGetTheServersVerdictHostAndReason(t *testing.T) {
	var f paFixture
	loadFixture(t, "ping-actions.json", &f)
	if len(f.URLVectors) < 10 {
		t.Fatal("url vectors are missing")
	}
	for _, v := range f.URLVectors {
		host, problem := pingActionURLVerdict(v.URL, v.Type)
		switch {
		case (problem == "") != v.Accepted:
			t.Errorf("%s %q: accepted=%v, server=%v (%s)", v.Type, v.URL, problem == "", v.Accepted, problem)
		case v.Accepted && host != *v.Host:
			t.Errorf("%s %q: host %q, server %q", v.Type, v.URL, host, *v.Host)
		case !v.Accepted && problem != *v.Reason:
			t.Errorf("%s %q: reason %q, server %q", v.Type, v.URL, problem, *v.Reason)
		}
	}
}

// hkdfSHA256 is RFC 5869 with an empty salt (a string of zero bytes the hash's length), as PHP's hash_hkdf does.
func hkdfSHA256(ikm, info []byte, length int) []byte {
	extract := hmac.New(sha256.New, make([]byte, sha256.Size))
	extract.Write(ikm)
	prk := extract.Sum(nil)
	var out, prev []byte
	for counter := byte(1); len(out) < length; counter++ {
		mac := hmac.New(sha256.New, prk)
		mac.Write(prev)
		mac.Write(info)
		mac.Write([]byte{counter})
		prev = mac.Sum(nil)
		out = append(out, prev...)
	}
	return out[:length]
}

func TestThePerPingSigningSecretVectorVerifiesAButtonDeliveryEndToEnd(t *testing.T) {
	var f paFixture
	loadFixture(t, "ping-actions.json", &f)
	if len(f.Signing.Vectors) == 0 {
		t.Fatal("the signing vector is missing")
	}
	for _, v := range f.Signing.Vectors {
		// The server derives the per-Ping secret from its own JWT secret; the
		// SDK never sees that. This checks the derivation the fixture documents,
		// then proves the secret it yields is the one a delivery verifies with.
		key := hkdfSHA256([]byte(v.JWTSecret), []byte(f.Signing.Info), 32)
		if hex.EncodeToString(key) != v.KeyHex {
			t.Fatalf("derived key %x, fixture %s", key, v.KeyHex)
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(v.NotificationID))
		if got := hex.EncodeToString(mac.Sum(nil)); got != v.Secret {
			t.Fatalf("derived secret %s, fixture %s", got, v.Secret)
		}

		payload := []byte(fmt.Sprintf(`{"event":"notification.action","notification_id":%q,"action_id":"clean","body":{"host":"db-2"}}`, v.NotificationID))
		deliveryID := "6c5b1a2e-0000-4000-8000-00000000000a"
		ts := strconv.FormatInt(whNow.Unix(), 10)
		sig := hexHMAC(v.Secret, []byte("v2\n"+ts+"\n"+deliveryID+"\n"), payload)
		opts := VerifyOptions{Payload: payload, SignatureV2: sig, Timestamp: ts, DeliveryID: deliveryID, Secret: v.Secret, RequireV2: true, now: whNowFunc}
		if !VerifyWebhookSignature(opts) {
			t.Fatal("a delivery signed with the fixture's per-Ping secret must verify")
		}
		opts.Secret = v.KeyHex
		if VerifyWebhookSignature(opts) {
			t.Fatal("the HKDF key is not the Ping's secret")
		}
	}
}

// --- live-templates.json -------------------------------------------------------------------------

func TestLiveTemplatesAreTheFixtureListInWireOrderWithABuilderEach(t *testing.T) {
	var f struct {
		FallbackTemplate string              `json:"fallback_template"`
		MessageMax       int                 `json:"message_max"`
		Templates        []string            `json:"templates"`
		TemplateFields   map[string][]string `json:"template_fields"`
		ImmutableFields  map[string][]string `json:"immutable_fields"`
		Fields           map[string]struct {
			Type  string   `json:"type"`
			Min   *int     `json:"min"`
			Max   *int     `json:"max"`
			OneOf []string `json:"one_of"`
			Item  *struct {
				Label *struct{ Max int } `json:"label"`
				Value *struct{ Max int } `json:"value"`
			} `json:"item"`
		} `json:"fields"`
		Regenerate string `json:"regenerate"`
	}
	loadFixture(t, "live-templates.json", &f)

	if !reflect.DeepEqual(LiveTemplates(), f.Templates) {
		t.Fatalf("LiveTemplates() = %v, fixture %v: the server's list is the truth. %s", LiveTemplates(), f.Templates, f.Regenerate)
	}
	known := map[string]bool{}
	for _, template := range LiveTemplates() {
		known[template] = true
	}
	if !known[f.FallbackTemplate] {
		t.Fatalf("the fallback template %q is not a template", f.FallbackTemplate)
	}
	builders := map[string]func(string, LiveStatus) LiveStatusPing{
		"status": StatusPing, "steps": StepsPing, "progress": ProgressPing, "metrics": MetricsPing, "countdown": CountdownPing,
		"question": QuestionPing, "matchup": MatchupPing, "claim": ClaimPing, "timer": TimerPing, "value": ValuePing, "stats": StatsPing,
	}
	for _, template := range f.Templates {
		build, ok := builders[template]
		if !ok {
			t.Errorf("the fixture names template %q and there is no builder", template)
			continue
		}
		if got := build("c", LiveStatus{State: LiveRunning}).LiveStatus.Template; got != template {
			t.Errorf("builder for %s stamps %q", template, got)
		}
	}
	if len(builders) != len(f.Templates) {
		t.Errorf("%d builders, %d templates", len(builders), len(f.Templates))
	}

	// Every field a template owns is a field LiveStatus can carry, under the fixture's own name.
	wire := map[string]bool{}
	typ := reflect.TypeOf(LiveStatus{})
	for i := 0; i < typ.NumField(); i++ {
		wire[strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]] = true
	}
	for template, fields := range f.TemplateFields {
		for _, field := range fields {
			if _, ok := f.Fields[field]; !ok {
				t.Errorf("the fixture owns %s.%s but gives it no limits", template, field)
			}
			if !wire[field] {
				t.Errorf("LiveStatus cannot carry %s.%s", template, field)
			}
		}
	}
	for field := range f.Fields {
		if !wire[field] {
			t.Errorf("LiveStatus has no field named %q", field)
		}
	}

	// The limits the SDK exports are the fixture limits.
	if LiveValueMaxLength != *f.Fields["value"].Max || LiveValueLabelMaxLength != *f.Fields["value_label"].Max || LiveDeltaMaxLength != *f.Fields["delta"].Max ||
		LiveStatsMin != *f.Fields["stats"].Min || LiveStatsMax != *f.Fields["stats"].Max ||
		LiveStatLabelMaxLength != f.Fields["stats"].Item.Label.Max || LiveStatValueMaxLength != f.Fields["stats"].Item.Value.Max ||
		LiveSegmentsMin != *f.Fields["segments"].Min || LiveSegmentsMax != *f.Fields["segments"].Max {
		t.Fatalf("the live limits disagree with the fixture. %s", f.Regenerate)
	}

	// The immutable fields are the ones the SDK documents.
	want := map[string][]string{"steps": {"steps"}, "progress": {"segments"}, "timer": {"started_at"}}
	if !reflect.DeepEqual(f.ImmutableFields, want) {
		t.Fatalf("immutable fields = %v", f.ImmutableFields)
	}
	if got := strings.Join(f.Fields["trend"].OneOf, ","); got != strings.Join([]string{TrendUp, TrendDown, TrendFlat}, ",") {
		t.Fatalf("trend values = %s", got)
	}
}
