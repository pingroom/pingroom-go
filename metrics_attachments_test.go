package pingroom

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"strings"
	"testing"
)

func storedMetric(overrides map[string]any) map[string]any {
	m := map[string]any{"key": "mrr", "label": "MRR", "format": "currency", "unit": "USD", "value": 12400, "value_updated_at": "2026-11-11T08:12:30.000000Z"}
	for k, v := range overrides {
		m[k] = v
	}
	return m
}

func TestMetricLimitsMirrorTheServer(t *testing.T) {
	if MaxMetricsPerRoom != 8 || MaxMetricKeyLength != 40 || MaxMetricLabelLength != 24 || MaxMetricUnitLength != 8 || MaxMetricTextValueLength != 24 || MaxMetricAbsoluteValue != 1e15 {
		t.Fatal("a metric limit drifted")
	}
	if got := MetricFormats(); len(got) != 5 || got[0] != "number" || got[1] != "currency" || got[2] != "percent" || got[3] != "unit" || got[4] != "text" {
		t.Fatalf("formats = %v", got)
	}
	if strings.Join(MetricErrorCodes(), ",") != "metrics_limit_reached,metric_not_found,metric_exists" {
		t.Fatalf("codes = %v", MetricErrorCodes())
	}
}

func TestMetricsListReturnsTheMetricsAndTheLimit(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{
		"metrics": []any{storedMetric(nil), storedMetric(map[string]any{"key": "status", "format": "text", "unit": nil, "value": "All clear"})}, "limit": 8,
	}}))
	res, err := c.Metrics.List(context.Background(), "ab12")
	if err != nil {
		t.Fatal(err)
	}
	if res.Limit != 8 || len(res.Metrics) != 2 || res.Metrics[0].Key != "mrr" || res.Metrics[1].Unit != nil {
		t.Fatalf("result = %+v", res)
	}
	if n, ok := res.Metrics[0].Number(); !ok || n != 12400 {
		t.Fatalf("number = %v, %v", n, ok)
	}
	if s, ok := res.Metrics[1].Text(); !ok || s != "All clear" {
		t.Fatalf("text = %v, %v", s, ok)
	}
	if _, ok := res.Metrics[1].Number(); ok {
		t.Fatal("a text metric is not a number")
	}
	if r := ft.only(t); r.Method != "GET" || r.URI != "/api/agent/rooms/ab12/metrics" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
}

func TestMetricsSetPutsTheLowercasedKeyWithOnlyTheFieldsGiven(t *testing.T) {
	c, ft := newTestClient(t, func(r *rec) reply {
		return reply{Status: 201, JSON: storedMetric(r.jsonBody(t))}
	})
	ctx := context.Background()
	created, err := c.Metrics.Set(ctx, "ab12", " MRR ", SetMetricInput{Value: 12400, Label: "MRR", Format: MetricCurrency, Unit: "usd"})
	if err != nil || created.Key != "mrr" {
		t.Fatalf("%+v, %v", created, err)
	}
	if _, err := c.Metrics.Set(ctx, "ab12", "mrr", SetMetricInput{Value: 12650}); err != nil {
		t.Fatal(err)
	}
	calls := ft.all()
	if calls[0].Method != "PUT" || calls[0].URI != "/api/agent/rooms/ab12/metrics/mrr" {
		t.Fatalf("request = %s %s", calls[0].Method, calls[0].URI)
	}
	sameJSON(t, calls[0].Body, `{"value":12400,"label":"MRR","format":"currency","unit":"usd"}`)
	sameJSON(t, calls[1].Body, `{"value":12650}`)
}

func TestMetricsSetAcceptsEveryValueTheServerAccepts(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: storedMetric(nil)}))
	cases := []struct {
		in   SetMetricInput
		want string
	}{
		{SetMetricInput{Value: 0}, `0`},
		{SetMetricInput{Value: -3.5}, `-3.5`},
		{SetMetricInput{Value: 1e15}, `1000000000000000`},
		{SetMetricInput{Value: -1e15}, `-1000000000000000`},
		{SetMetricInput{Value: int64(42)}, `42`},
		{SetMetricInput{Value: uint8(7)}, `7`},
		{SetMetricInput{Value: float32(2.5)}, `2.5`},
		{SetMetricInput{Value: json.Number("12.50")}, `12.50`},
		{SetMetricInput{Value: "12.50"}, `"12.50"`},
		{SetMetricInput{Value: "-0.5", Format: MetricPercent}, `"-0.5"`},
		{SetMetricInput{Value: "All clear"}, `"All clear"`},
		{SetMetricInput{Value: strings.Repeat("é", 24), Format: MetricText}, `"` + strings.Repeat("é", 24) + `"`},
		{SetMetricInput{Value: "42", Format: MetricText}, `"42"`},
		{SetMetricInput{Value: "NaN", Format: MetricText}, `"NaN"`},
		{SetMetricInput{Value: 240, Format: MetricUnit, Unit: "abcdefgh"}, `240`},
		{SetMetricInput{Value: 1, Format: MetricCurrency, Unit: "zzz"}, `1`}, // the server owns the ISO 4217 list
		{SetMetricInput{Value: 1, Label: strings.Repeat("😀", 24)}, `1`},
		{SetMetricInput{Value: strings.Repeat("😀", 24), Format: MetricText}, `"` + strings.Repeat("😀", 24) + `"`},
	}
	for i, tc := range cases {
		if _, err := c.Metrics.Set(context.Background(), "ab12", "k", tc.in); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		var body struct {
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(ft.all()[i].Body, &body); err != nil || string(body.Value) != tc.want {
			t.Fatalf("case %d: value on the wire = %s, want %s", i, body.Value, tc.want)
		}
	}
}

func TestMetricsSetCountsATextValueAfterTheServersTrimAndSendsItAsGiven(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: storedMetric(nil)}))
	ctx := context.Background()
	// Laravel's TrimStrings strips Unicode whitespace and invisible characters
	// before the 24-character cap is checked.
	padded := " \u00a0" + strings.Repeat("x", 24) + "\u200b\u3000"
	for i, format := range []MetricFormat{"", MetricText} {
		if _, err := c.Metrics.Set(ctx, "ab12", "k", SetMetricInput{Value: padded, Format: format}); err != nil {
			t.Fatalf("format %q: %v", format, err)
		}
		var body struct{ Value string }
		if err := json.Unmarshal(ft.all()[i].Body, &body); err != nil || body.Value != padded {
			t.Fatalf("format %q: value on the wire = %q (%v), want it as given", format, body.Value, err)
		}
	}
	_, err := c.Metrics.Set(ctx, "ab12", "k", SetMetricInput{Value: " " + strings.Repeat("x", 25) + " ", Format: MetricText})
	e := wantCode(t, err, CodeInvalidRequest, 0)
	if !strings.Contains(e.Message, "1–24 characters") {
		t.Fatalf("message = %q", e.Message)
	}
	if len(ft.all()) != 2 {
		t.Fatalf("requests = %d, want 2", len(ft.all()))
	}
}

func TestMetricsSetRefusesAWriteTheServerWouldRefuseBeforeAnyRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{}))
	cases := []struct {
		key     string
		in      SetMetricInput
		pattern string
	}{
		{"", SetMetricInput{Value: 1}, "`Key` must be 1–40"},
		{"bad key", SetMetricInput{Value: 1}, "`Key` must be 1–40"},
		{"a.b", SetMetricInput{Value: 1}, "`Key` must be 1–40"},
		{"-a", SetMetricInput{Value: 1}, "`Key` must be 1–40"},
		{strings.Repeat("a", 41), SetMetricInput{Value: 1}, "`Key` must be 1–40"},
		{"É", SetMetricInput{Value: 1}, "`Key` must be 1–40"},
		{"k", SetMetricInput{}, "`Value` is required"},
		{"k", SetMetricInput{Value: true}, "`Value` must be a number or a string"},
		{"k", SetMetricInput{Value: []int{1}}, "`Value` must be a number or a string"},
		{"k", SetMetricInput{Value: map[string]any{}}, "`Value` must be a number or a string"},
		{"k", SetMetricInput{Value: math.NaN()}, "finite number"},
		{"k", SetMetricInput{Value: math.Inf(1)}, "finite number"},
		{"k", SetMetricInput{Value: math.Inf(-1), Format: MetricNumber}, "finite number"},
		{"k", SetMetricInput{Value: 1e15 + 1e6}, "absolute value of at most 1000000000000000"},
		{"k", SetMetricInput{Value: "abc", Format: MetricNumber}, "`Value` must be a number for the number format"},
		{"k", SetMetricInput{Value: "1e5", Format: MetricNumber}, "must be a number"},
		{"k", SetMetricInput{Value: "NaN", Format: MetricPercent}, "must be a number"},
		{"k", SetMetricInput{Value: "0x10", Format: MetricUnit, Unit: "ms"}, "must be a number"},
		{"k", SetMetricInput{Value: "1" + strings.Repeat("0", 400), Format: MetricNumber}, "finite number"},
		{"k", SetMetricInput{Value: strings.Repeat("x", 25)}, "1–24 characters"},
		{"k", SetMetricInput{Value: "a\nb"}, "control characters"},
		{"k", SetMetricInput{Value: 5, Format: MetricText}, "must be a string for the text format"},
		{"k", SetMetricInput{Value: strings.Repeat("x", 25), Format: MetricText}, "1–24 characters for the text format"},
		{"k", SetMetricInput{Value: " ", Format: MetricText}, "1–24 characters for the text format"},
		{"k", SetMetricInput{Value: 1, Format: "money"}, "`Format` must be one of: number, currency, percent, unit, text"},
		{"k", SetMetricInput{Value: 1, Label: strings.Repeat("x", 25)}, "`Label` must be 1–24"},
		{"k", SetMetricInput{Value: 1, Label: "a\tb"}, "`Label` must not contain control characters"},
		{"k", SetMetricInput{Value: 1, Label: "   "}, "`Label` must be 1–24"},
		{"k", SetMetricInput{Value: 1, Format: MetricNumber, Unit: "ms"}, "only allowed with the currency and unit formats"},
		{"k", SetMetricInput{Value: "a", Format: MetricText, Unit: "ms"}, "only allowed with the currency and unit formats"},
		{"k", SetMetricInput{Value: 1, Format: MetricPercent, Unit: "%"}, "only allowed with the currency and unit formats"},
		{"k", SetMetricInput{Value: 1, Format: MetricCurrency, Unit: "US"}, "ISO 4217 code"},
		{"k", SetMetricInput{Value: 1, Format: MetricCurrency, Unit: "USDX"}, "`Unit` must be 1–8|ISO 4217"},
		{"k", SetMetricInput{Value: 1, Format: MetricCurrency, Unit: "123"}, "ISO 4217 code"},
		{"k", SetMetricInput{Value: 1, Format: MetricUnit, Unit: "abcdefghi"}, "`Unit` must be 1–8"},
	}
	for _, tc := range cases {
		_, err := c.Metrics.Set(context.Background(), "ab12", tc.key, tc.in)
		e := wantCode(t, err, CodeInvalidRequest, 0)
		if !regexpMatch(tc.pattern, e.Message) {
			t.Errorf("%q %+v: message %q does not match %q", tc.key, tc.in, e.Message, tc.pattern)
		}
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused write made a request")
	}
}

func TestMetricsDeleteSendsDELETEForTheLowercasedKey(t *testing.T) {
	c, ft := newTestClient(t, func(r *rec) reply {
		if strings.HasSuffix(r.Path, "/gone") {
			return reply{Status: 404, JSON: map[string]any{"message": "Metric not found", "code": "metric_not_found"}}
		}
		return reply{JSON: map[string]any{"message": "Metric deleted successfully"}}
	})
	ctx := context.Background()
	if err := c.Metrics.Delete(ctx, "ab12", "MRR"); err != nil {
		t.Fatal(err)
	}
	if r := ft.only(t); r.Method != "DELETE" || r.URI != "/api/agent/rooms/ab12/metrics/mrr" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	wantCode(t, c.Metrics.Delete(ctx, "ab12", "gone"), CodeMetricNotFound, 404)
	wantCode(t, c.Metrics.Delete(ctx, "ab12", ".."), CodeInvalidRequest, 0)
	wantCode(t, c.Metrics.Delete(ctx, "ab12", "bad key"), CodeInvalidRequest, 0)
	if len(ft.all()) != 2 {
		t.Fatalf("requests = %d", len(ft.all()))
	}
}

func TestAMetricRefusalCarriesItsCodeStatusAndTheServerMessage(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   map[string]any
		code   string
	}{
		{422, map[string]any{"message": "Maximum of 8 metrics per room reached.", "code": "metrics_limit_reached"}, "metrics_limit_reached"},
		{403, map[string]any{"message": "Room metrics are turned off.", "code": "feature_disabled", "feature": "rooms.metrics"}, "feature_disabled"},
		{403, map[string]any{"code": "insufficient_scope", "message": "This credential lacks pingroom:metrics:write"}, "insufficient_scope"},
	} {
		c, _ := newTestClient(t, always(reply{Status: tc.status, JSON: tc.body}))
		_, err := c.Metrics.Set(context.Background(), "ab12", "full", SetMetricInput{Value: 1})
		e := wantCode(t, err, tc.code, tc.status)
		if e.Message != tc.body["message"] {
			t.Fatalf("message = %q", e.Message)
		}
	}
}

func TestNormalizeMetricKeyTrimsLowercasesASCIIOnlyAndChecksTheStoredShape(t *testing.T) {
	if got, err := normalizeMetricKey("  Open-Tickets_2 ", "Key"); err != nil || got != "open-tickets_2" {
		t.Fatalf("%q, %v", got, err)
	}
	for _, bad := range []string{"É", "İ", "", "  "} {
		if _, err := normalizeMetricKey(bad, "Key"); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// --- attachments -----------------------------------------------------------------------------

func TestAttachmentsUploadPostsMultipartWithTheFilePart(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"attachment": map[string]any{
		"id": "att_1", "filename": "brief.pdf", "mime_type": "application/pdf", "size_bytes": 5, "created_at": "2026-08-10T08:00:00Z",
	}}}))
	att, err := c.Attachments.Upload(context.Background(), UploadAttachmentInput{Filename: "brief.pdf", Content: []byte("%PDF-"), ContentType: "application/pdf"})
	if err != nil {
		t.Fatal(err)
	}
	if att.ID != "att_1" || att.SizeBytes != 5 || att.MimeType != "application/pdf" {
		t.Fatalf("attachment = %+v", att)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.URI != "/api/agent/attachments" || r.Header.Get("Authorization") != "Bearer "+testToken {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		t.Fatalf("Content-Type = %q", r.Header.Get("Content-Type"))
	}
	part, err := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"]).NextPart()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(part)
	if part.FormName() != "file" || part.FileName() != "brief.pdf" || part.Header.Get("Content-Type") != "application/pdf" || string(body) != "%PDF-" {
		t.Fatalf("part = %q %q %q %q", part.FormName(), part.FileName(), part.Header.Get("Content-Type"), body)
	}
}

func TestAttachmentsUploadDefaultsTheTypeAndEscapesTheFilename(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"attachment": map[string]any{"id": "a"}}}))
	if _, err := c.Attachments.Upload(context.Background(), UploadAttachmentInput{Filename: `we"ird\name.txt`, Content: []byte("notes")}); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	part, err := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"]).NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if part.FileName() != `we"ird\name.txt` || part.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("filename = %q, type = %q", part.FileName(), part.Header.Get("Content-Type"))
	}
}

func TestAttachmentsUploadRefusesAFileOver5MiBBeforeAnyBytesTravel(t *testing.T) {
	c, ft := newTestClient(t, always(reply{}))
	_, err := c.Attachments.Upload(context.Background(), UploadAttachmentInput{Filename: "big.zip", Content: make([]byte, MaxAttachmentBytes+1)})
	wantCode(t, err, CodeAttachmentTooLarge, 413)
	if len(ft.all()) != 0 {
		t.Fatal("an oversized upload made a request")
	}
	if _, err := c.Attachments.Upload(context.Background(), UploadAttachmentInput{Filename: "ok.txt", Content: make([]byte, MaxAttachmentBytes)}); err == nil {
		// The fake answers 200 with an empty body, which is not an attachment.
		t.Fatal("expected an invalid response from the empty fake")
	}
	if len(ft.all()) != 1 {
		t.Fatal("a file of exactly 5 MiB must be sent")
	}
	_, err = c.Attachments.Upload(context.Background(), UploadAttachmentInput{Filename: " ", Content: []byte("x")})
	wantCode(t, err, CodeInvalidRequest, 0)
}

func TestAttachmentsManifestReturnsAZipListingAndNilForANonArchive(t *testing.T) {
	c, ft := newTestClient(t, func(r *rec) reply {
		if strings.Contains(r.Path, "att_zip") {
			return reply{JSON: map[string]any{"manifest": map[string]any{
				"entries": []any{
					map[string]any{"name": "src", "size_bytes": nil, "is_directory": true},
					map[string]any{"name": "src/index.js", "size_bytes": 300, "is_directory": false},
				},
				"total_entries": 2, "truncated": false, "total_uncompressed_bytes": 300,
			}}}
		}
		return reply{JSON: map[string]any{"manifest": nil}}
	})
	manifest, err := c.Attachments.Manifest(context.Background(), "att_zip")
	if err != nil || manifest.TotalEntries != 2 || manifest.Entries[1].Name != "src/index.js" || manifest.Entries[0].SizeBytes != nil || *manifest.Entries[1].SizeBytes != 300 || manifest.TotalUncompressedBytes != 300 {
		t.Fatalf("%+v, %v", manifest, err)
	}
	if none, err := c.Attachments.Manifest(context.Background(), "att_pdf"); err != nil || none != nil {
		t.Fatalf("%+v, %v", none, err)
	}
	if ft.all()[0].URI != "/api/agent/attachments/att_zip/manifest" {
		t.Fatalf("URI = %q", ft.all()[0].URI)
	}
}

func TestAttachmentsContentReturnsRawBytesButStillFailsOnARefusal(t *testing.T) {
	c, ft := newTestClient(t, func(r *rec) reply {
		if strings.Contains(r.Path, "att_gone") {
			return reply{Status: 404, JSON: map[string]any{"message": "Not found"}}
		}
		return reply{Text: "%PDF-1.4", Header: map[string]string{"Content-Type": "application/pdf"}}
	})
	content, err := c.Attachments.Content(context.Background(), "att_1")
	if err != nil {
		t.Fatal(err)
	}
	defer content.Body.Close()
	b, _ := io.ReadAll(content.Body)
	if string(b) != "%PDF-1.4" || content.ContentType != "application/pdf" {
		t.Fatalf("content = %q (%s)", b, content.ContentType)
	}
	if r := ft.all()[0]; r.Header.Get("Accept") != "*/*" || r.URI != "/api/agent/attachments/att_1/content" {
		t.Fatalf("request = %v %s", r.Header, r.URI)
	}
	_, err = c.Attachments.Content(context.Background(), "att_gone")
	wantCode(t, err, "", 404)
}

func TestAnUploadWithoutProSurfacesThe402Gate(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 402, JSON: map[string]any{"error": "pro_required", "code": "pro_required", "message": "Ping attachments are a Pro feature."}}))
	_, err := c.Attachments.Upload(context.Background(), UploadAttachmentInput{Filename: "notes.txt", Content: []byte("notes")})
	wantCode(t, err, CodeProRequired, 402)
}

func TestAttachmentsDeleteSendsDELETE(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 204}))
	if err := c.Attachments.Delete(context.Background(), "att_1"); err != nil {
		t.Fatal(err)
	}
	if r := ft.only(t); r.Method != "DELETE" || r.URI != "/api/agent/attachments/att_1" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
}

func TestUpToFourAttachmentIDsRideThePingBodyWhileTheBytesDoNot(t *testing.T) {
	c, ft := newPingClient(t)
	if _, err := c.Broadcast(context.Background(), "AB12", PingInput{Message: "report attached", AttachmentIDs: []string{"att_1", "att_2", "att_3", "att_4"}}); err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	sameJSON(t, r.Body, `{"message":"report attached","attachment_ids":["att_1","att_2","att_3","att_4"]}`)
	if r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q", r.Header.Get("Content-Type"))
	}
}
