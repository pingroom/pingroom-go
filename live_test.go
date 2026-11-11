package pingroom

import (
	"context"
	"strings"
	"testing"
)

const claimNotificationID = "0198f3c2-6f0e-7d3a-9a55-3b1c2d4e5f60"

func TestLiveGetPropagatesRoomNotGrantedInsteadOfReadingAsNoStream(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 403, JSON: map[string]any{"code": "room_not_granted", "message": "not granted"}}))
	// Get swallows a 404 stream_not_found only. A permission failure must never
	// be reported as an absent stream, or a producer would open a duplicate.
	snap, err := c.Live.Get(context.Background(), "AB12CD", "corr-1")
	wantCode(t, err, CodeRoomNotGranted, 403)
	if snap != nil {
		t.Fatal("a snapshot came back with the error")
	}
}

func TestLiveGetResolvesNilForAGenuinelyAbsentStream(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 404, JSON: map[string]any{"code": "stream_not_found", "message": "No live stream for that correlation id in the last 24 hours."}}))
	snap, err := c.Live.Get(context.Background(), "AB12CD", "corr-1")
	if err != nil || snap != nil {
		t.Fatalf("%+v, %v", snap, err)
	}
}

func TestLiveGetThrowsForA404ThatIsNotStreamNotFoundSuchAsAnUnknownRoom(t *testing.T) {
	c, _ := newTestClient(t, always(reply{Status: 404, JSON: map[string]any{"message": "Resource not found."}}))
	_, err := c.Live.Get(context.Background(), "NOPE99", "corr-1")
	wantCode(t, err, "", 404)
	// The right status with another code is not "no stream" either.
	c2, _ := newTestClient(t, always(reply{Status: 403, JSON: map[string]any{"code": "stream_not_found"}}))
	_, err = c2.Live.Get(context.Background(), "NOPE99", "corr-1")
	wantCode(t, err, CodeStreamNotFound, 403)
}

func TestLiveGetReadsEveryStoredField(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: map[string]any{
		"notification_id": "n1", "correlation_id": "corr/1", "tags": []string{"nightly"}, "state": "running", "progress": 0.4, "message": "Building",
		"category": nil, "template": "progress", "agent_id": nil, "accent_override": nil, "eta_at": 1794146700, "deadline_at": nil, "duration_seconds": nil,
		"metrics": nil, "prompt": nil, "options": nil, "left": nil, "right": nil, "center": nil, "steps": nil, "current_step": nil,
		"segments": 5, "current_segment": 2, "started_at": nil, "value": nil, "value_label": nil, "delta": nil, "trend": nil, "stats": nil,
		"action_state": nil, "updated_at": "2026-11-11T08:00:00Z", "title": "Buy milk",
		"claim": map[string]any{"status": "open", "by": nil, "at": nil, "late": false},
	}}))
	snap, err := c.Live.Get(context.Background(), "AB12CD", "corr/1")
	if err != nil {
		t.Fatal(err)
	}
	if ft.only(t).URI != "/api/agent/rooms/AB12CD/live/corr%2F1" {
		t.Fatalf("URI = %q", ft.only(t).URI)
	}
	if *snap.Template != "progress" || *snap.Progress != 0.4 || *snap.Segments != 5 || *snap.CurrentSegment != 2 || snap.Title != "Buy milk" || snap.Claim.Status != "open" || snap.Tags[0] != "nightly" || *snap.EtaAt != 1794146700 {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func claimReply(overrides func(map[string]any)) map[string]any {
	m := map[string]any{
		"notification_id": claimNotificationID, "correlation_id": "milk-1", "state": "running", "idempotent": false,
		"claim": map[string]any{"status": "claimed", "by": map[string]any{"id": "member-1", "name": "Alex", "image_url": nil}, "at": 1794146700, "late": false},
	}
	if overrides != nil {
		overrides(m)
	}
	return m
}

func claimOf(m map[string]any) map[string]any { return m["claim"].(map[string]any) }

func TestLiveClaimPostsTheActionToTheAgentTransitionRouteAndReturnsTheClaim(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: claimReply(func(m map[string]any) { claimOf(m)["extra"] = "future-field"; m["extra"] = 1 })}))
	res, err := c.Live.Claim(context.Background(), "AB12CD", claimNotificationID, ClaimTake)
	if err != nil {
		t.Fatal(err)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.URI != "/api/agent/rooms/AB12CD/live/"+claimNotificationID+"/claim" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	sameJSON(t, r.Body, `{"action":"claim"}`)
	if res.Claim.By.Name != "Alex" || res.Idempotent || *res.Claim.At != 1794146700 || !strings.Contains(string(res.Raw), "future-field") {
		t.Fatalf("result = %+v", res)
	}
}

func TestLiveClaimAcceptsEachDocumentedTransitionAndIdempotentReceipt(t *testing.T) {
	for _, tc := range []struct {
		action        LiveClaimAction
		status, state string
	}{
		{ClaimTake, "claimed", "running"}, {ClaimRelease, "open", "running"}, {ClaimDone, "done", "done"}, {ClaimCancel, "cancelled", "failed"},
		{ClaimRelease, "expired", "failed"},
	} {
		for _, idempotent := range []bool{false, true} {
			rep := claimReply(func(m map[string]any) {
				m["state"], m["idempotent"] = tc.state, idempotent
				claim := claimOf(m)
				claim["status"] = tc.status
				if tc.action == ClaimRelease || tc.action == ClaimCancel {
					claim["by"], claim["at"] = nil, nil
				}
			})
			c, ft := newTestClient(t, always(reply{JSON: rep}))
			// The receipt matches by id in either case.
			res, err := c.Live.Claim(context.Background(), "AB12CD", strings.ToUpper(claimNotificationID), tc.action)
			if err != nil || res.State != tc.state || res.Idempotent != idempotent {
				t.Fatalf("%s %s/%s: %+v, %v", tc.action, tc.status, tc.state, res, err)
			}
			if len(ft.all()) != 1 {
				t.Fatalf("requests = %d", len(ft.all()))
			}
		}
	}
}

func TestLiveClaimTakesTheExpiredReceiptOnlyForReleaseAndOnlyAsExpiredWithStateFailed(t *testing.T) {
	expired := func(state, status string) map[string]any {
		return claimReply(func(m map[string]any) {
			m["state"] = state
			m["claim"] = map[string]any{"status": status, "by": nil, "at": nil, "late": false, "realerted_at": 1794146000, "ended_by": "member-1"}
		})
	}
	cases := []struct {
		action LiveClaimAction
		body   map[string]any
	}{
		// The expired receipt is release's alone.
		{ClaimTake, expired("failed", "expired")}, {ClaimDone, expired("failed", "expired")}, {ClaimCancel, expired("failed", "expired")},
		// Release takes open/running or expired/failed, nothing in between.
		{ClaimRelease, expired("running", "expired")}, {ClaimRelease, expired("done", "expired")}, {ClaimRelease, expired("failed", "open")},
		{ClaimRelease, expired("failed", "unfinished")}, {ClaimRelease, expired("failed", "cancelled")},
		// And an expired receipt is still checked like every other one.
		{ClaimRelease, func() map[string]any {
			m := expired("failed", "expired")
			m["notification_id"] = "another-notification"
			return m
		}()},
		{ClaimRelease, func() map[string]any { m := expired("failed", "expired"); claimOf(m)["late"] = "false"; return m }()},
		{ClaimRelease, func() map[string]any { m := expired("failed", "expired"); claimOf(m)["at"] = "1794146700"; return m }()},
	}
	for i, tc := range cases {
		c, ft := newTestClient(t, always(reply{JSON: tc.body}))
		_, err := c.Live.Claim(context.Background(), "AB12CD", claimNotificationID, tc.action)
		wantCode(t, err, CodeInvalidResponse, 0)
		if len(ft.all()) != 1 {
			t.Fatalf("case %d: the transition POST was repeated", i)
		}
	}
}

func TestLiveClaimRejectsMalformedOrMisattributedSuccessReceiptsWithoutReplayingThePOST(t *testing.T) {
	mutate := func(f func(map[string]any)) map[string]any { return claimReply(f) }
	bodies := []string{"null", "[]", "{}", "true", "1", `"x"`}
	for _, b := range []map[string]any{
		mutate(func(m map[string]any) { m["notification_id"] = "another-notification" }),
		mutate(func(m map[string]any) { delete(m, "notification_id") }),
		mutate(func(m map[string]any) { m["correlation_id"] = "" }),
		mutate(func(m map[string]any) { m["idempotent"] = "true" }),
		mutate(func(m map[string]any) { delete(m, "idempotent") }),
		mutate(func(m map[string]any) { m["state"] = "done" }),
		mutate(func(m map[string]any) { m["claim"] = nil }),
		mutate(func(m map[string]any) { claimOf(m)["status"] = "open" }),
		mutate(func(m map[string]any) { claimOf(m)["status"] = "other" }),
		mutate(func(m map[string]any) { claimOf(m)["by"] = []any{} }),
		mutate(func(m map[string]any) { claimOf(m)["by"] = map[string]any{"name": "Alex"} }),
		mutate(func(m map[string]any) { claimOf(m)["by"] = map[string]any{"id": "member-1"} }),
		mutate(func(m map[string]any) { claimOf(m)["by"] = "Alex" }),
		mutate(func(m map[string]any) { delete(claimOf(m), "by") }),
		mutate(func(m map[string]any) { delete(claimOf(m), "at") }),
		mutate(func(m map[string]any) { claimOf(m)["at"] = "1794146700" }),
		mutate(func(m map[string]any) { claimOf(m)["late"] = 0 }),
	} {
		bodies = append(bodies, mustJSON(t, b))
	}
	for _, body := range bodies {
		c, ft := newTestClient(t, always(reply{Text: body}))
		_, err := c.Live.Claim(context.Background(), "AB12CD", claimNotificationID, ClaimTake)
		wantCode(t, err, CodeInvalidResponse, 0)
		if len(ft.all()) != 1 || ft.all()[0].Method != "POST" {
			t.Fatalf("%s: requests = %d", body, len(ft.all()))
		}
	}
}

func TestLiveClaimPreservesRefusalStatusCodeAndBodyWithoutReplayingThePOST(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{{409, "claim_conflict"}, {422, "claim_own_request"}, {403, "forbidden"}, {404, "claim_not_found"}} {
		body := map[string]any{"code": tc.code, "message": "Refused"}
		if tc.status == 409 || tc.status == 422 {
			body["claim"], body["state"] = claimOf(claimReply(nil)), "running"
		}
		c, ft := newTestClient(t, always(reply{Status: tc.status, JSON: body}))
		_, err := c.Live.Claim(context.Background(), "AB12CD", claimNotificationID, ClaimTake)
		e := wantCode(t, err, tc.code, tc.status)
		sameJSON(t, e.Body, mustJSON(t, body))
		if len(ft.all()) != 1 {
			t.Fatalf("requests = %d", len(ft.all()))
		}
		if tc.status == 409 {
			var refusal LiveClaimRefusal
			if err := e.DecodeBody(&refusal); err != nil || refusal.Claim.By.Name != "Alex" {
				t.Fatalf("refusal = %+v, %v", refusal, err)
			}
		}
	}
}

func TestLiveClaimRefusesBadArgumentsBeforeAnyRequest(t *testing.T) {
	c, ft := newTestClient(t, always(reply{JSON: claimReply(nil)}))
	ctx := context.Background()
	wantCode(t, func() error { _, err := c.Live.Claim(ctx, "AB12CD", "", ClaimDone); return err }(), CodeInvalidRequest, 0)
	wantCode(t, func() error { _, err := c.Live.Claim(ctx, "", claimNotificationID, ClaimDone); return err }(), CodeInvalidRequest, 0)
	for _, action := range []LiveClaimAction{"", "take", "constructor", "__proto__", "CLAIM"} {
		_, err := c.Live.Claim(ctx, "AB12CD", claimNotificationID, action)
		wantCode(t, err, CodeInvalidRequest, 0)
	}
	if len(ft.all()) != 0 {
		t.Fatal("a refused claim made a request")
	}
	if strings.Join(LiveClaimErrorCodes(), ",") != "claim_conflict,claim_own_request,claim_private_rooms_only,claim_not_found,claim_request_invalid,claim_must_start_running,claim_deadline_out_of_range" {
		t.Fatalf("codes = %v", LiveClaimErrorCodes())
	}
}

func TestLiveClaimPartyAcceptsTheDocumentedNullImageURL(t *testing.T) {
	c, _ := newTestClient(t, always(reply{JSON: claimReply(nil)}))
	res, err := c.Live.Claim(context.Background(), "AB12CD", claimNotificationID, ClaimTake)
	if err != nil || res.Claim.By.ImageURL != nil {
		t.Fatalf("%+v, %v", res, err)
	}
}

// --- Push and the builders ---------------------------------------------------------------

func TestLiveBuildersStampTheirTemplateAndPassContentThrough(t *testing.T) {
	ping := ProgressPing("deploy-1", LiveStatus{State: LiveRunning, Progress: Float64(0.4), Message: "Building"})
	sameJSON(t, mustMarshal(t, ping), `{"correlation_id":"deploy-1","live_status":{"template":"progress","state":"running","progress":0.4,"message":"Building"}}`)

	steps := StepsPing("rel-1", LiveStatus{State: LiveRunning, Steps: []string{"Build", "Ship"}, CurrentStep: Int(0)})
	sameJSON(t, mustMarshal(t, steps), `{"correlation_id":"rel-1","live_status":{"template":"steps","state":"running","steps":["Build","Ship"],"current_step":0}}`)
}

func TestAlertSetsTheCategoryNotATemplate(t *testing.T) {
	ping := AlertPing("incident-1", LiveStatus{State: LiveRunning, Message: "5xx climbing"})
	if ping.LiveStatus.Category != "alert" || ping.LiveStatus.Template != "" {
		t.Fatalf("ping = %+v", ping)
	}
}

func TestLiveTerminalBuildersStaySparse(t *testing.T) {
	// The server merges a terminal leg over the stored stream, so a bare
	// {state: done} keeps the scoreboard and metrics on the final frame.
	sameJSON(t, mustMarshal(t, DonePing("deploy-1", "Live")), `{"correlation_id":"deploy-1","live_status":{"state":"done","message":"Live"}}`)
	sameJSON(t, mustMarshal(t, FailedPing("deploy-1", "")), `{"correlation_id":"deploy-1","live_status":{"state":"failed"}}`)
	sameJSON(t, mustMarshal(t, DonePing("milk-1", "")), `{"correlation_id":"milk-1","live_status":{"state":"done"}}`)
}

func TestLiveBuildersMergeTheRestOfThePingBody(t *testing.T) {
	ping := StatusPing("c1", LiveStatus{State: LiveRunning})
	ping.Title, ping.Action, ping.RequiresAck, ping.Tags = "Deploy", Int(2), Bool(true), []string{"x"}
	sameJSON(t, mustMarshal(t, ping), `{"correlation_id":"c1","title":"Deploy","action":2,"requires_ack":true,"tags":["x"],"live_status":{"template":"status","state":"running"}}`)
}

func TestClaimPingCarriesTheRequestInTitle(t *testing.T) {
	ping := ClaimPing("milk-1", LiveStatus{State: LiveRunning, DeadlineAt: Int64(1794148500)})
	ping.Title = "Buy milk"
	sameJSON(t, mustMarshal(t, ping), `{"correlation_id":"milk-1","title":"Buy milk","live_status":{"template":"claim","state":"running","deadline_at":1794148500}}`)
}

func TestTimerValueStatsAndSegmentedProgressCarryTheirFields(t *testing.T) {
	sameJSON(t, mustMarshal(t, TimerPing("build-9", LiveStatus{State: LiveRunning, StartedAt: Int64(1794146700), Message: "Compiling"})),
		`{"correlation_id":"build-9","live_status":{"template":"timer","state":"running","started_at":1794146700,"message":"Compiling"}}`)
	// started_at is optional: the server defaults it to the first ping's time.
	if strings.Contains(mustMarshal(t, TimerPing("build-9", LiveStatus{State: LiveRunning})), "started_at") {
		t.Fatal("started_at must be omitted when unset")
	}
	sameJSON(t, mustMarshal(t, ValuePing("mrr-1", LiveStatus{State: LiveRunning, Value: "$12.4k", ValueLabel: "MRR", Delta: "+3.2%", Trend: TrendUp})),
		`{"correlation_id":"mrr-1","live_status":{"template":"value","state":"running","value":"$12.4k","value_label":"MRR","delta":"+3.2%","trend":"up"}}`)
	stats := []LiveStatusMetric{{"RPS", "1.2k"}, {"p99", "180ms"}, {"5xx", "0.1%"}, {"CPU", "45%"}}
	sameJSON(t, mustMarshal(t, StatsPing("health-2", LiveStatus{State: LiveRunning, Stats: stats})),
		`{"correlation_id":"health-2","live_status":{"template":"stats","state":"running","stats":[{"label":"RPS","value":"1.2k"},{"label":"p99","value":"180ms"},{"label":"5xx","value":"0.1%"},{"label":"CPU","value":"45%"}]}}`)
	sameJSON(t, mustMarshal(t, ProgressPing("rel-2", LiveStatus{State: LiveRunning, Segments: Int(5), CurrentSegment: Int(2)})),
		`{"correlation_id":"rel-2","live_status":{"template":"progress","state":"running","segments":5,"current_segment":2}}`)
}

func TestZeroIsSentWhereItIsARealValue(t *testing.T) {
	sameJSON(t, mustMarshal(t, ProgressPing("c", LiveStatus{State: LiveRunning, Progress: Float64(0), CurrentSegment: Int(0), CurrentStep: Int(0), DeadlineAt: Int64(0)})),
		`{"correlation_id":"c","live_status":{"template":"progress","state":"running","progress":0,"current_segment":0,"current_step":0,"deadline_at":0}}`)
}

func TestTheOtherTemplateBuildersCarryTheirFields(t *testing.T) {
	sameJSON(t, mustMarshal(t, MatchupPing("m", LiveStatus{State: LiveRunning, Left: &LiveStatusSide{Label: "A", Value: "1"}, Right: &LiveStatusSide{Label: "B", Value: "2", IconSVG: "<svg/>"}, Center: "45'"})),
		`{"correlation_id":"m","live_status":{"template":"matchup","state":"running","left":{"label":"A","value":"1"},"right":{"label":"B","value":"2","iconSvg":"<svg/>"},"center":"45'"}}`)
	sameJSON(t, mustMarshal(t, QuestionPing("q", LiveStatus{State: LiveRunning, Prompt: "Ship?", Options: []LiveStatusOption{{"y", "Yes"}, {"n", "No"}}})),
		`{"correlation_id":"q","live_status":{"template":"question","state":"running","prompt":"Ship?","options":[{"value":"y","label":"Yes"},{"value":"n","label":"No"}]}}`)
	sameJSON(t, mustMarshal(t, CountdownPing("c", LiveStatus{State: LiveRunning, DeadlineAt: Int64(1794148500), DurationSeconds: Int64(600)})),
		`{"correlation_id":"c","live_status":{"template":"countdown","state":"running","deadline_at":1794148500,"duration_seconds":600}}`)
	sameJSON(t, mustMarshal(t, MetricsPing("m", LiveStatus{State: LiveRunning, Metrics: []LiveStatusMetric{{"Err", "3"}}, EtaAt: Int64(5), AccentOverride: "#e33122", AgentID: "a1"})),
		`{"correlation_id":"m","live_status":{"template":"metrics","state":"running","metrics":[{"label":"Err","value":"3"}],"eta_at":5,"accent_override":"#e33122","agent_id":"a1"}}`)
	sameJSON(t, mustMarshal(t, StatusPing("s", LiveStatus{State: LiveRunning, Template: "ignored"})), `{"correlation_id":"s","live_status":{"template":"status","state":"running"}}`)
}

func TestTheBuildersDoNotEnforceServerLimits(t *testing.T) {
	// An over-long value goes out and the server answers 422 with the rule it broke.
	value := strings.Repeat("x", 25)
	if !strings.Contains(mustMarshal(t, ValuePing("v", LiveStatus{State: LiveRunning, Value: value})), value) {
		t.Fatal("the builder must not truncate or refuse")
	}
}

func TestLivePushPostsTheStreamBodyAndValidatesTagsAndData(t *testing.T) {
	c, ft := newTestClient(t, always(reply{Status: 201, JSON: map[string]any{"notification_id": "n1", "correlation_id": "c", "state": "started", "idempotent": false}}))
	ctx := context.Background()
	ping := TimerPing("c", LiveStatus{State: LiveRunning, StartedAt: Int64(1794146700)})
	ping.Tags = []string{"nightly", "prod"}
	res, err := c.Live.Push(ctx, "AB12CD", ping)
	if err != nil || res.State != "started" || res.NotificationID != "n1" {
		t.Fatalf("%+v, %v", res, err)
	}
	r := ft.only(t)
	if r.Method != "POST" || r.URI != "/api/agent/rooms/AB12CD/live" {
		t.Fatalf("request = %s %s", r.Method, r.URI)
	}
	sameJSON(t, r.Body, `{"correlation_id":"c","tags":["nightly","prod"],"live_status":{"template":"timer","state":"running","started_at":1794146700}}`)
	if hasHeader(r.Header, "Idempotency-Key") {
		t.Fatal("a stream push carries no key")
	}

	bad := DonePing("c1", "")
	bad.Tags = []string{"bad tag"}
	_, err = c.Live.Push(ctx, "AB12CD", bad)
	wantCode(t, err, CodeInvalidRequest, 0)
	_, err = c.Live.Push(ctx, "AB12CD", LiveStatusPing{LiveStatus: LiveStatus{State: LiveRunning}})
	wantCode(t, err, CodeInvalidRequest, 0)
	_, err = c.Live.Push(ctx, " ", ping)
	wantCode(t, err, CodeInvalidRequest, 0)
	if len(ft.all()) != 1 {
		t.Fatalf("requests = %d", len(ft.all()))
	}
}

func TestEveryLiveTemplateHasABuilder(t *testing.T) {
	builders := map[string]func(string, LiveStatus) LiveStatusPing{
		"status": StatusPing, "steps": StepsPing, "progress": ProgressPing, "metrics": MetricsPing, "countdown": CountdownPing,
		"question": QuestionPing, "matchup": MatchupPing, "claim": ClaimPing, "timer": TimerPing, "value": ValuePing, "stats": StatsPing,
	}
	templates := LiveTemplates()
	if len(templates) != len(builders) {
		t.Fatalf("templates = %v", templates)
	}
	for _, template := range templates {
		build, ok := builders[template]
		if !ok {
			t.Fatalf("no builder for %s", template)
		}
		if got := build("c", LiveStatus{State: LiveRunning}).LiveStatus.Template; got != template {
			t.Fatalf("builder for %s stamped %q", template, got)
		}
	}
}
