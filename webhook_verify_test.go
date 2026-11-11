package pingroom

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	whSecret     = "whsec_test_123"
	whDeliveryID = "delivery-test-1"
)

var (
	whBody = []byte(`{"event":"ping","notification_id":"n1","message":"hi"}`)
	// A fixed clock keeps the replay window deterministic.
	whNow       = time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	whTimestamp = strconv.FormatInt(whNow.Unix(), 10)
)

func whNowFunc() time.Time { return whNow }

func hexHMAC(secret string, parts ...[]byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	for _, p := range parts {
		mac.Write(p)
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func v1Sig(ts string, body []byte) string { return hexHMAC(whSecret, []byte(ts+"."), body) }
func v2Sig(ts, delivery string, body []byte) string {
	return hexHMAC(whSecret, []byte("v2\n"+ts+"\n"+delivery+"\n"), body)
}

func verify(o VerifyOptions) bool {
	if o.Secret == "" {
		o.Secret = whSecret
	}
	if o.Timestamp == "" {
		o.Timestamp = whTimestamp
	}
	o.now = func() time.Time { return whNow }
	return VerifyWebhookSignature(o)
}

func TestVerifyFallsBackToAValidLegacySignatureWithOrWithoutThePrefix(t *testing.T) {
	sig := v1Sig(whTimestamp, whBody)
	for _, s := range []string{"sha256=" + sig, sig, "  sha256=" + sig + "  ", strings.ToUpper(sig), "sha256=" + strings.ToUpper(sig)} {
		if !verify(VerifyOptions{Payload: whBody, Signature: s}) {
			t.Errorf("legacy signature %q was refused", s)
		}
	}
}

func TestVerifyAcceptsADeliveryBoundV2Signature(t *testing.T) {
	if !verify(VerifyOptions{Payload: whBody, SignatureV2: v2Sig(whTimestamp, whDeliveryID, whBody), DeliveryID: whDeliveryID}) {
		t.Fatal("a valid v2 signature was refused")
	}
	if !verify(VerifyOptions{Payload: whBody, SignatureV2: "sha256=" + v2Sig(whTimestamp, whDeliveryID, whBody), DeliveryID: whDeliveryID, RequireV2: true}) {
		t.Fatal("a valid prefixed v2 signature was refused")
	}
}

func TestVerifyNeverDowngradesToV1WhenAV2SignatureFails(t *testing.T) {
	if verify(VerifyOptions{Payload: whBody, Signature: v1Sig(whTimestamp, whBody), SignatureV2: strings.Repeat("0", 64), DeliveryID: whDeliveryID}) {
		t.Fatal("a failing v2 signature must not fall back to a valid v1")
	}
}

func TestChangingOnlyTheDeliveryIDInvalidatesV2ButNotLegacyV1(t *testing.T) {
	v1, v2 := v1Sig(whTimestamp, whBody), v2Sig(whTimestamp, whDeliveryID, whBody)
	if !verify(VerifyOptions{Payload: whBody, Signature: v1, DeliveryID: "delivery-tampered"}) {
		t.Fatal("v1 does not sign the delivery id")
	}
	if verify(VerifyOptions{Payload: whBody, Signature: v1, SignatureV2: v2, DeliveryID: "delivery-tampered"}) {
		t.Fatal("v2 binds the delivery id")
	}
}

func TestVerifyRequiresASafeDeliveryIDWheneverV2IsSupplied(t *testing.T) {
	v1, v2 := v1Sig(whTimestamp, whBody), v2Sig(whTimestamp, whDeliveryID, whBody)
	for _, id := range []string{"", "delivery\ninjected", "has space", "ключ", strings.Repeat("d", 256)} {
		if verify(VerifyOptions{Payload: whBody, Signature: v1, SignatureV2: v2, DeliveryID: id}) {
			t.Errorf("delivery id %q was accepted", id)
		}
	}
}

func TestVerifyReadsTheBodyAsBytesNotText(t *testing.T) {
	bytes := []byte{0xff, 0xfe, 0x00, 0x61}
	if !verify(VerifyOptions{Payload: bytes, Signature: hexHMAC(whSecret, []byte(whTimestamp+"."), bytes)}) {
		t.Fatal("a non-UTF-8 body must verify over its exact bytes")
	}
	if !verify(VerifyOptions{Payload: bytes, SignatureV2: v2Sig(whTimestamp, whDeliveryID, bytes), DeliveryID: whDeliveryID}) {
		t.Fatal("a non-UTF-8 body must verify under v2")
	}
}

func TestVerifyRejectsATamperedBodyTimestampOrSecret(t *testing.T) {
	sig := v1Sig(whTimestamp, whBody)
	if verify(VerifyOptions{Payload: append(append([]byte(nil), whBody...), ' '), Signature: sig}) {
		t.Fatal("a tampered body verified")
	}
	if verify(VerifyOptions{Payload: whBody, Signature: sig, Timestamp: strconv.FormatInt(whNow.Unix()-1, 10)}) {
		t.Fatal("a tampered timestamp verified")
	}
	if verify(VerifyOptions{Payload: whBody, Signature: sig, Secret: "nope"}) {
		t.Fatal("the wrong secret verified")
	}
	// An empty secret never verifies, even against a signature made with one.
	empty := hexHMAC("", []byte(whTimestamp+"."), whBody)
	o := VerifyOptions{Payload: whBody, Signature: empty, Timestamp: whTimestamp, Secret: "", now: func() time.Time { return whNow }}
	if VerifyWebhookSignature(o) {
		t.Fatal("an empty secret verified")
	}
}

func TestVerifyRejectsMissingOrMalformedSignaturesAndTimestamps(t *testing.T) {
	sig := v1Sig(whTimestamp, whBody)
	bad := []VerifyOptions{
		{Payload: whBody},
		{Payload: whBody, Signature: ""},
		{Payload: whBody, Signature: "sha256=zzzz"},
		{Payload: whBody, Signature: sig[:63]},
		{Payload: whBody, Signature: sig + "0"},
		{Payload: whBody, Signature: strings.Repeat("g", 64)},
		{Payload: whBody, Signature: sig, SignatureV2: "sha256=zzzz", DeliveryID: whDeliveryID},
		{Payload: whBody, Signature: sig, Timestamp: "abc"},
		{Payload: whBody, Signature: sig, Timestamp: "12.5"},
		{Payload: whBody, Signature: sig, Timestamp: "-5"},
		{Payload: whBody, Signature: sig, Timestamp: "0x10"},
		{Payload: whBody, Signature: sig, Timestamp: "1e9"},
		{Payload: whBody, Signature: sig, Timestamp: "99999999999999999999999"},
		{Payload: whBody, Signature: sig, Timestamp: "9007199254740993"},
	}
	for i, o := range bad {
		o.Secret = whSecret
		if o.Timestamp == "" {
			o.Timestamp = whTimestamp
		}
		o.now = func() time.Time { return whNow }
		if VerifyWebhookSignature(o) {
			t.Errorf("case %d verified", i)
		}
	}
	// A missing timestamp.
	o := VerifyOptions{Payload: whBody, Signature: sig, Secret: whSecret, now: func() time.Time { return whNow }}
	if VerifyWebhookSignature(o) {
		t.Error("a missing timestamp verified")
	}
	// Whitespace around the timestamp header is tolerated and the digits are signed as given.
	if !verify(VerifyOptions{Payload: whBody, Signature: sig, Timestamp: " " + whTimestamp + " "}) {
		t.Error("a padded timestamp header was refused")
	}
}

func TestVerifyEnforcesTheDefaultAndCustomReplayWindows(t *testing.T) {
	old := strconv.FormatInt(whNow.Unix()-301, 10)
	sig := v1Sig(old, whBody)
	if verify(VerifyOptions{Payload: whBody, Signature: sig, Timestamp: old}) {
		t.Fatal("a 301 s old delivery verified by default")
	}
	if !verify(VerifyOptions{Payload: whBody, Signature: sig, Timestamp: old, MaxAge: 600 * time.Second}) {
		t.Fatal("a 301 s old delivery must verify with a 10 minute window")
	}
	edge := strconv.FormatInt(whNow.Unix()-300, 10)
	if !verify(VerifyOptions{Payload: whBody, Signature: v1Sig(edge, whBody), Timestamp: edge}) {
		t.Fatal("a delivery exactly 300 s old verifies")
	}
	// The window works in both directions: a timestamp from the future is skew too.
	future := strconv.FormatInt(whNow.Unix()+301, 10)
	if verify(VerifyOptions{Payload: whBody, Signature: v1Sig(future, whBody), Timestamp: future}) {
		t.Fatal("a delivery from 301 s in the future verified")
	}
	if verify(VerifyOptions{Payload: whBody, Signature: sig, Timestamp: old, MaxAge: -time.Second}) {
		t.Fatal("a negative window fails every check")
	}
}

func TestRequireV2RefusesADeliveryThatCarriesOnlyTheLegacySignature(t *testing.T) {
	// The replay the option closes: a captured body re-sent without its v2
	// header and under a new delivery id still passes v1.
	replay := VerifyOptions{Payload: whBody, Signature: v1Sig(whTimestamp, whBody), DeliveryID: "delivery-replayed"}
	if !verify(replay) {
		t.Fatal("v1 alone verifies without RequireV2")
	}
	replay.RequireV2 = true
	if verify(replay) {
		t.Fatal("RequireV2 must refuse a v1-only delivery")
	}
	delivery := VerifyOptions{Payload: whBody, Signature: v1Sig(whTimestamp, whBody), SignatureV2: v2Sig(whTimestamp, whDeliveryID, whBody), DeliveryID: whDeliveryID, RequireV2: true}
	if !verify(delivery) {
		t.Fatal("a valid v2 delivery must verify with RequireV2")
	}
	bad := delivery
	bad.DeliveryID = "delivery-tampered"
	if verify(bad) {
		t.Fatal("a tampered delivery id verified")
	}
	bad = delivery
	bad.SignatureV2 = strings.Repeat("0", 64)
	if verify(bad) {
		t.Fatal("a bad v2 signature verified")
	}
}

func TestVerifyWithHeadersReadsTheDeliveryHeaders(t *testing.T) {
	h := http.Header{}
	h.Set(WebhookSignatureV2Header, v2Sig(whTimestamp, whDeliveryID, whBody))
	h.Set(WebhookSignatureHeader, v1Sig(whTimestamp, whBody))
	h.Set(WebhookTimestampHeader, whTimestamp)
	h.Set(WebhookDeliveryHeader, whDeliveryID)
	h.Set(WebhookEventHeader, "notification.action")
	o := VerifyOptions{Payload: whBody, Secret: whSecret, RequireV2: true}.WithHeaders(h)
	o.now = func() time.Time { return whNow }
	if !VerifyWebhookSignature(o) {
		t.Fatal("a delivery read from its headers must verify")
	}
	if WebhookSignatureHeader != "X-PingRoom-Signature" || WebhookSignatureV2Header != "X-PingRoom-Signature-V2" ||
		WebhookTimestampHeader != "X-PingRoom-Timestamp" || WebhookDeliveryHeader != "X-PingRoom-Delivery" || WebhookEventHeader != "X-PingRoom-Event" {
		t.Fatal("a header name drifted")
	}
}

func TestVerifyWithTheRealClockAcceptsAFreshDelivery(t *testing.T) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	if !VerifyWebhookSignature(VerifyOptions{Payload: whBody, SignatureV2: v2Sig(ts, whDeliveryID, whBody), DeliveryID: whDeliveryID, Timestamp: ts, Secret: whSecret, RequireV2: true}) {
		t.Fatal("a fresh delivery must verify against the real clock")
	}
}

func TestAButtonDeliveryVerifiesWithThePingsSecret(t *testing.T) {
	// The bytes and headers PingRoom's Worker sends a webhook button's URL.
	secret := "81a29861609a0f98edae7253d871a336aa20ef1df78d1dac0da521d983b54623"
	payload := []byte(`{"event":"notification.action","notification_id":"9b2f5c1e-0000-4000-8000-000000000001","action_id":"clean","room":{"code":"AB12CD","name":"Ops"},"actor":{"id":"0123456789abcdef0123456789abcdef","display_name":"Sam"},"correlation_id":null,"body":{"host":"db-2"},"timestamp":"2026-11-11T10:00:00+00:00"}`)
	deliveryID := "6c5b1a2e-0000-4000-8000-00000000000a"
	sig := hexHMAC(secret, []byte("v2\n"+whTimestamp+"\n"+deliveryID+"\n"), payload)
	base := VerifyOptions{Payload: payload, SignatureV2: sig, Timestamp: whTimestamp, DeliveryID: deliveryID, Secret: secret, RequireV2: true, now: func() time.Time { return whNow }}
	if !VerifyWebhookSignature(base) {
		t.Fatal("a button delivery must verify")
	}
	for name, mutate := range map[string]func(*VerifyOptions){
		"wrong secret": func(o *VerifyOptions) { o.Secret = strings.Repeat("ff", 32) },
		"tampered body": func(o *VerifyOptions) {
			o.Payload = []byte(strings.Replace(string(payload), "db-2", "db-3", 1))
		},
		"stale": func(o *VerifyOptions) { o.Timestamp = strconv.FormatInt(whNow.Unix()-3600, 10) },
	} {
		o := base
		mutate(&o)
		if VerifyWebhookSignature(o) {
			t.Errorf("%s verified", name)
		}
	}
}

func TestVerifyNeverPanicsOnHostileInput(t *testing.T) {
	for _, o := range []VerifyOptions{{}, {Payload: nil, Secret: "s", Signature: "x"}, {Secret: "s", SignatureV2: "sha256=", Timestamp: "1", DeliveryID: "d"}} {
		if VerifyWebhookSignature(o) {
			t.Fatal("hostile input verified")
		}
	}
}
