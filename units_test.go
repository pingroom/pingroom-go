package pingroom

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestServerJSONByteLengthIsPHPsEscapedJSONEncode(t *testing.T) {
	cases := []struct {
		json string
		want int
	}{
		{`{"a":1}`, 7},
		{`"/"`, 4},        // "\/" is two bytes
		{`"é"`, 8},        // é is six
		{`"😀"`, 14},       // a surrogate pair is two escapes, twelve bytes
		{`"س"`, 8},        // one UTF-16 unit
		{`"\u0001"`, 8},   // already ASCII
		{"\"\u007f\"", 3}, // DEL is written as is
		{`"` + strings.Repeat("a", 5) + `"`, 7},
	}
	for _, tc := range cases {
		if got := serverJSONByteLength([]byte(tc.json)); got != tc.want {
			t.Errorf("serverJSONByteLength(%q) = %d, want %d", tc.json, got, tc.want)
		}
	}
}

func TestAssertStructuredDataLimits(t *testing.T) {
	// Exactly 8192 bytes passes; one more does not.
	atLimit := map[string]any{"k": strings.Repeat("a", MaxDataBytes-len(`{"k":""}`))}
	if _, err := assertStructuredData(atLimit); err != nil {
		t.Fatalf("8192 bytes: %v", err)
	}
	atLimit["k"] = atLimit["k"].(string) + "a"
	_, err := assertStructuredData(atLimit)
	wantCode(t, err, CodeInvalidData, 0)
	// Slashes cost two bytes each.
	_, err = assertStructuredData(map[string]any{"k": strings.Repeat("/", 4093)})
	wantCode(t, err, CodeInvalidData, 0)
	if _, err := assertStructuredData(map[string]any{"k": strings.Repeat("/", 4092)}); err != nil {
		t.Fatal(err)
	}
	// nil and JSON null are absent.
	for _, v := range []any{nil, map[string]any(nil), json.RawMessage("null")} {
		if obj, err := assertStructuredData(v); err != nil || obj != nil {
			t.Errorf("%#v: %v, %v", v, obj, err)
		}
	}
	// A RawMessage is a value like any other.
	if obj, err := assertStructuredData(json.RawMessage(`{"a":1}`)); err != nil || len(obj) != 1 {
		t.Fatalf("%v, %v", obj, err)
	}
	if _, err := assertStructuredData(json.RawMessage(`{`)); err == nil {
		t.Fatal("invalid raw JSON must be refused")
	}
}

func TestTagNormalizationMatchesTheServer(t *testing.T) {
	for in, want := range map[string]string{
		" Deploy ": "deploy", "ABC": "abc", "É": "É", "a\u00a0": "a", "\ufeffx\u200b": "x", "İ": "İ",
	} {
		if got := normalizeTag(in); got != want {
			t.Errorf("normalizeTag(%q) = %q, want %q", in, got, want)
		}
	}
	for _, ok := range []string{"a", "0", "a-b_c", strings.Repeat("a", 32)} {
		if !validTagText(ok) {
			t.Errorf("%q must be a valid tag", ok)
		}
	}
	for _, bad := range []string{"", "-a", "_a", "a b", "a.b", "é", strings.Repeat("a", 33)} {
		if validTagText(bad) {
			t.Errorf("%q must not be a valid tag", bad)
		}
	}
}

func TestNullableStatesAndJSON(t *testing.T) {
	var absent Nullable[int]
	if absent.IsSet() || absent.IsNull() {
		t.Fatal("the zero value is absent")
	}
	if !Null[int]().IsSet() || !Null[int]().IsNull() {
		t.Fatal("Null is set and null")
	}
	if v, ok := Some(0).Get(); !ok || v != 0 || Some(0).IsNull() {
		t.Fatal("Some(0) is a value")
	}
	if b, _ := json.Marshal(Some("x")); string(b) != `"x"` {
		t.Fatalf("Some = %s", b)
	}
	if b, _ := json.Marshal(Null[string]()); string(b) != `null` {
		t.Fatalf("Null = %s", b)
	}
	var got struct{ A, B, C Nullable[int] }
	if err := json.Unmarshal([]byte(`{"A":null,"B":5}`), &got); err != nil {
		t.Fatal(err)
	}
	if !got.A.IsNull() || got.C.IsSet() {
		t.Fatalf("decoded = %+v", got)
	}
	if v, ok := got.B.Get(); !ok || v != 5 {
		t.Fatalf("B = %v", v)
	}
}

func TestLinkPingValidation(t *testing.T) {
	got, err := LinkPing(LinkPingInput{URL: "https://ci.example.com/b/512", ButtonLabel: "Open build"})
	if err != nil || got["url"] != "https://ci.example.com/b/512" || got["button_label"] != "Open build" || len(got) != 2 {
		t.Fatalf("%v, %v", got, err)
	}
	if got, _ := LinkPing(LinkPingInput{URL: "https://example.com"}); len(got) != 1 {
		t.Fatalf("button_label must be omitted when not given: %v", got)
	}
	if _, err := LinkPing(LinkPingInput{URL: "HTTP://Example.com/x"}); err != nil {
		t.Fatalf("scheme case: %v", err)
	}
	// URLs the server accepts and a strict parser would not: nothing here is stricter.
	for _, ok := range []string{"https://example.com/a b?c d", "https://example.com/100%", "https://example.com/a?b=%zz#c", "http://localhost:3000/x", "https://xn--bcher-kva.ch/"} {
		if _, err := LinkPing(LinkPingInput{URL: ok}); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for url, pattern := range map[string]string{
		"/relative": "not a valid URL", "": "not a valid URL", "example.com": "not a valid URL", "https://": "not a valid URL", "https:///x": "not a valid URL",
		"ftp://example.com/x": "absolute http\\(s\\)", "javascript:alert(1)": "absolute http\\(s\\)", "mailto:a@b.c": "absolute http\\(s\\)",
		"https://exa mple.com/":                            "not a valid URL",
		"https://example.com:bad/x":                        "not a valid URL",
		"https://example.com:99999/":                       "not a valid URL",
		"https://:8080/":                                   "not a valid URL",
		"https://[::1/":                                    "not a valid URL",
		"https://example.com/" + strings.Repeat("x", 2048): "at most 2048",
	} {
		_, err := LinkPing(LinkPingInput{URL: url})
		e := wantCode(t, err, CodeInvalidData, 0)
		if !regexpMatch(pattern, e.Message) {
			t.Errorf("%q: message %q does not match %q", url, e.Message, pattern)
		}
	}
	if _, err := LinkPing(LinkPingInput{URL: "https://example.com", ButtonLabel: strings.Repeat("x", 27)}); err == nil {
		t.Fatal("a 27 character label must be refused")
	}
	// Characters, not UTF-16 units: 14 emoji are 28 units.
	if _, err := LinkPing(LinkPingInput{URL: "https://example.com", ButtonLabel: strings.Repeat("😀", 14)}); err != nil {
		t.Fatal(err)
	}
	if _, err := LinkPing(LinkPingInput{URL: "https://example.com", ButtonLabel: strings.Repeat("😀", 27)}); err == nil {
		t.Fatal("27 emoji must be refused")
	}
	url := "https://example.com/" + strings.Repeat("é", 2028)
	if characterLength(url) != 2048 {
		t.Fatal("test setup")
	}
	if got, err := LinkPing(LinkPingInput{URL: url}); err != nil || got["url"] != url {
		t.Fatalf("a 2048 character URL must pass: %v", err)
	}
}

func TestLocationPing(t *testing.T) {
	got, err := LocationPing(LocationPingInput{Latitude: 25.2048, Longitude: 55.2708, Label: "Dubai Mall", Address: "Downtown Dubai"})
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, mustMarshal(t, got), `{"location":{"latitude":25.2048,"longitude":55.2708,"label":"Dubai Mall","address":"Downtown Dubai"}}`)
	// Inclusive boundaries, absent strings omitted, zero coordinates sent.
	for _, in := range []LocationPingInput{{Latitude: -90, Longitude: 180}, {Latitude: 90, Longitude: -180}, {}} {
		got, err := LocationPing(in)
		if err != nil {
			t.Fatal(err)
		}
		loc := got["location"].(LocationPingLocation)
		if loc.Label != "" || loc.Address != "" {
			t.Fatalf("%+v", loc)
		}
	}
	sameJSON(t, mustMarshal(t, mustLocation(t, LocationPingInput{})), `{"location":{"latitude":0,"longitude":0}}`)
	for _, in := range []LocationPingInput{
		{Latitude: math.NaN()}, {Latitude: math.Inf(1)}, {Longitude: math.NaN()}, {Longitude: math.Inf(-1)},
		{Latitude: 90.000001}, {Latitude: -90.000001}, {Longitude: 180.000001}, {Longitude: -180.000001},
		{Label: strings.Repeat("📍", 101)}, {Address: strings.Repeat("📍", 256)},
	} {
		_, err := LocationPing(in)
		wantCode(t, err, CodeInvalidData, 0)
	}
	if _, err := LocationPing(LocationPingInput{Label: strings.Repeat("📍", 100), Address: strings.Repeat("📍", 255)}); err != nil {
		t.Fatal(err)
	}
}

func mustLocation(t *testing.T, in LocationPingInput) map[string]any {
	got, err := LocationPing(in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestExtractLocationPingReturnsAValidatedCopyOrNothing(t *testing.T) {
	loc, ok := ExtractLocationPing(json.RawMessage(`{"location":{"latitude":51.5072,"longitude":-0.1276,"label":"London"},"sibling":true}`))
	if !ok || loc.Latitude != 51.5072 || loc.Longitude != -0.1276 || loc.Label != "London" || loc.Address != "" {
		t.Fatalf("%+v, %v", loc, ok)
	}
	for _, bad := range []string{
		`{}`, `null`, ``, `[]`, `"x"`, `{"location":null}`, `{"location":{"latitude":"51.5","longitude":-0.1}}`,
		`{"location":{"latitude":91,"longitude":0}}`, `{"location":{"latitude":1}}`, `{"location":[1,2]}`, `{"location":{"latitude":1,"longitude":2,"label":5}}`,
	} {
		if _, ok := ExtractLocationPing(json.RawMessage(bad)); ok {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestMergeDataLaterPartsWin(t *testing.T) {
	a := map[string]any{"commit": "abc", "k": 1}
	b := map[string]any{"k": 2}
	got := MergeData(a, nil, b)
	if got["commit"] != "abc" || got["k"] != 2 || len(got) != 2 || a["k"] != 1 {
		t.Fatalf("merged = %v, a = %v", got, a)
	}
}

func TestPingActionBuilders(t *testing.T) {
	open, err := OpenURLAction("  Open  it ", "https://example.com/")
	if err != nil || open.Label != "Open it" || open.Type != ActionOpenURL || open.ID != "" {
		t.Fatalf("%+v, %v", open, err)
	}
	sameJSON(t, mustMarshal(t, open), `{"label":"Open it","type":"open_url","url":"https://example.com/"}`)
	hook, err := WebhookAction("Clean up now", "https://ops.example.com/cleanup", WithActionID("clean"), WithActionStyle(StyleDanger), WithActionBody(map[string]any{"host": "db-2"}))
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, mustMarshal(t, hook), `{"id":"clean","label":"Clean up now","type":"webhook","url":"https://ops.example.com/cleanup","style":"danger","body":{"host":"db-2"}}`)
}

func TestPingActionBuildersRefuseWhatTheServerWouldRefuse(t *testing.T) {
	cases := []struct {
		build   func() (PingActionInput, error)
		pattern string
	}{
		{func() (PingActionInput, error) { return OpenURLAction("paypal.com", "https://evil.example.com/") }, "web address, domain name or IP"},
		{func() (PingActionInput, error) { return OpenURLAction("👍 Pong Back", "https://example.com/") }, "PingRoom's own buttons"},
		{func() (PingActionInput, error) { return OpenURLAction("Pay \u202elapyap", "https://example.com/") }, "invisible formatting"},
		{func() (PingActionInput, error) { return OpenURLAction("Go", "http://example.com/") }, "https://"},
		{func() (PingActionInput, error) { return OpenURLAction("Go", "https://paypal.com@evil.example.com/") }, "plain hostname"},
		{func() (PingActionInput, error) { return OpenURLAction("Go", "https://p\u0430ypal.com/") }, "punycode"},
		{func() (PingActionInput, error) { return OpenURLAction("Go", "https://127.0.0.1/") }, "public hostname"},
		{func() (PingActionInput, error) { return WebhookAction("Run", "https://ops.example.com:8443/") }, "cannot name a port"},
		{func() (PingActionInput, error) { return WebhookAction("Run", "https://db.internal/") }, "public hostname"},
		{func() (PingActionInput, error) {
			return WebhookAction("Run", "https://ops.example.com/", WithActionBody(map[string]any{"0": 1, "1": 2}))
		}, "JSON object"},
		{func() (PingActionInput, error) {
			return WebhookAction("Run", "https://ops.example.com/", WithActionBody(map[string]any{"x": strings.Repeat("é", 200)}))
		}, "1024 bytes"},
		{func() (PingActionInput, error) {
			body := map[string]any{}
			for i := 0; i < 11; i++ {
				body[string(rune('a'+i))] = i
			}
			return WebhookAction("Run", "https://ops.example.com/", WithActionBody(body))
		}, "at most 10 keys"},
		{func() (PingActionInput, error) {
			return OpenURLAction("Go", "https://example.com/", WithActionID("Bad Id"))
		}, "button id"},
		{func() (PingActionInput, error) {
			return OpenURLAction("Go", "https://example.com/", WithActionStyle("red"))
		}, "style"},
		{func() (PingActionInput, error) {
			return OpenURLAction("Go", "https://example.com/", WithActionBody(map[string]any{"x": 1}))
		}, "only a webhook button takes a body"},
		{func() (PingActionInput, error) { return OpenURLAction("", "https://example.com/") }, "needs a label"},
		{func() (PingActionInput, error) { return OpenURLAction("Go", "") }, "needs a url"},
	}
	for i, tc := range cases {
		_, err := tc.build()
		e := wantCode(t, err, CodeInvalidData, 0)
		if !regexpMatch(tc.pattern, e.Message) {
			t.Errorf("case %d: message %q does not match %q", i, e.Message, tc.pattern)
		}
	}
}

func TestLabelCleaningDetails(t *testing.T) {
	good := map[string]string{
		"e\u0301clair":           "éclair", // NFC composes
		"Ok\u00a0now":            "Ok now", // Zs collapses to a space
		"Go\u2003\u2003now":      "Go now",
		"\u200bx":                "", // refused below
		"👨\u200d👩\u200d👧 Family": "👨\u200d👩\u200d👧 Family",
		"فارسی\u200cنمونه":       "فارسی\u200cنمونه", // ZWNJ is allowed
		"Deploy v2.0":            "Deploy v2.0",
		"Hotfix 1.2":             "Hotfix 1.2",
	}
	for in, want := range good {
		got, problem := cleanPingActionLabel(in)
		if want == "" {
			if problem == "" {
				t.Errorf("%q must be refused", in)
			}
			continue
		}
		if problem != "" || got != want {
			t.Errorf("%q: %q, %q (want %q)", in, got, problem, want)
		}
	}
	refused := []string{
		"a\tb", "a\u0000b", "a\u2028b", "a\ue000b", "a\u00adb", "\ufeffx", "x\u200e", "a\u061cb", "\xff", "a\u202eb", "a\u2066b",
		"visit example.com", "a.co", "example.io today", "10.0.0.1", "１２７．０．０．１", "ｗｗｗ．ｘ", "x。com",
		"ＰＯＮＧ ＢＡＣＫ", "pong-back", "Mute  Room", "Confirm!", "İptal",
	}
	for _, in := range refused {
		if _, problem := cleanPingActionLabel(in); problem == "" {
			t.Errorf("%q must be refused", in)
		}
	}
	// Names that merely resemble addresses or reserved words are fine.
	for _, ok := range []string{"v2.0 release", "Build #1.5", "1.2.3", "a.b", "Pongs", "Muted", "Don't", "Hotfix 1.2"} {
		if _, problem := cleanPingActionLabel(ok); problem != "" {
			t.Errorf("%q must be accepted: %s", ok, problem)
		}
	}
	// "Node.js" has the shape of a domain name (a label, a dot, two letters), which the server refuses too.
	for _, no := range []string{"Node.js", "Pong", "Done?", "Done!"} {
		if _, problem := cleanPingActionLabel(no); problem == "" {
			t.Errorf("%q must be refused", no)
		}
	}
	// The length is checked after cleaning, in characters.
	if _, problem := cleanPingActionLabel(strings.Repeat("é", 26)); problem != "" {
		t.Errorf("26 characters: %s", problem)
	}
	if _, problem := cleanPingActionLabel(strings.Repeat("e\u0301", 26)); problem != "" {
		t.Errorf("26 decomposed characters compose to 26: %s", problem)
	}
	if _, problem := cleanPingActionLabel(strings.Repeat("é", 27)); problem == "" {
		t.Error("27 characters must be refused")
	}
}

func TestComparisonFormIsFoldedLowercaseLettersDigitsAndMarks(t *testing.T) {
	for in, want := range map[string]string{
		"👍 Pong Back": "pongback", "PONG back": "pongback", "ＰＯＮＧ ＢＡＣＫ": "pongback", "pong-back": "pongback",
		"İptal": "i\u0307ptal", "Bestätigen": "bestätigen", "✓ Confirm": "confirm", "Ⅻ": "xii", "①②": "12",
	} {
		if got := pingActionComparisonForm(in); got != want {
			t.Errorf("pingActionComparisonForm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAddressDetection(t *testing.T) {
	for _, yes := range []string{"https://x", "www.example", "paypal.com", "Log in at login.bank.co", "10.0.0.5", "Open 10.0.0.5", "ｐａｙｐａｌ．ｃｏｍ", "a.b.example.com", "xn--bcher-kva.ch", "bank.xn--p1ai", "go to a-b.io", "x。co", "Node.js rocks"} {
		if !pingActionLabelLooksLikeAddress(yes) {
			t.Errorf("%q should look like an address", yes)
		}
	}
	for _, no := range []string{"Open dashboard", "v2.0", "1.2.3", "Hello world.", "a.b", "e.g. this", "3.14", "1234.5.6.7", "1.2.3.4567", "ver 1.2.3.4a", "My_file.txt1"} {
		if pingActionLabelLooksLikeAddress(no) {
			t.Errorf("%q should not look like an address", no)
		}
	}
}

func TestHostnameAndAuthorityRules(t *testing.T) {
	for _, host := range []string{"example.com", "a.b.example.org", "xn--bcher-kva.ch", "my-host.example.io", "a.co"} {
		if !isPublicPingActionHostname(host) {
			t.Errorf("%q must be public", host)
		}
	}
	for _, host := range []string{"", "localhost", "example", "a.local", "a.internal", "a.test", "a.example", "1.2.3.4", "a.b1", "-a.com", "a-.com", "a..com", "example.com.", strings.Repeat("a", 64) + ".com", "x.c", "x." + strings.Repeat("c", 64), "my_host.com"} {
		if isPublicPingActionHostname(host) {
			t.Errorf("%q must not be public", host)
		}
	}
	for url, want := range map[string]string{
		"https://example.com:443/x": "example.com", "https://Example.COM?x=1": "example.com", "https://example.com#frag": "example.com",
	} {
		if host, problem := pingActionURLVerdict(url, "open_url"); problem != "" || host != want {
			t.Errorf("%q: %q, %q", url, host, problem)
		}
	}
	if _, problem := pingActionURLVerdict("https://example.com:0/", "open_url"); problem != "A button url has an invalid port." {
		t.Errorf("port 0: %q", problem)
	}
	if _, problem := pingActionURLVerdict("https://example.com:65536/", "open_url"); problem != "A button url has an invalid port." {
		t.Errorf("port 65536: %q", problem)
	}
	if _, problem := pingActionURLVerdict("https://example.com/"+strings.Repeat("a", 2040), "open_url"); problem == "" {
		t.Error("a URL over 2048 bytes must be refused")
	}
}

func TestQuestionOptionMarshalling(t *testing.T) {
	b, _ := json.Marshal(QuestionOptions("a", "b"))
	if string(b) != `["a","b"]` {
		t.Fatalf("%s", b)
	}
	b, _ = json.Marshal(QuestionOption{Value: "a", Label: "A"})
	if string(b) != `{"value":"a","label":"A"}` {
		t.Fatalf("%s", b)
	}
	b, _ = json.Marshal(HandoffOptions("x"))
	if string(b) != `[{"value":"x","label":"x"}]` {
		t.Fatalf("%s", b)
	}
}

func TestIncomingWebhookPayloadMarshalsOnlyWhatIsSet(t *testing.T) {
	b, err := json.Marshal(IncomingWebhookPayload{})
	if err != nil || string(b) != `{}` {
		t.Fatalf("%s, %v", b, err)
	}
	b, _ = json.Marshal(IncomingWebhookPayload{IdempotencyKey: "k"})
	if string(b) != `{}` {
		t.Fatalf("the idempotency key is never part of the body: %s", b)
	}
	b, _ = json.Marshal(ReplaceInput{Message: "m"})
	if string(b) != `{"message":"m"}` {
		t.Fatalf("%s", b)
	}
}
