package pingroom

// Live-status streams: the wire contract for driving a Live Activity.
//
// A stream is keyed by CorrelationID: the first Ping starts a live card on
// every room member's lock screen (one alert), further "running" Pings move it
// silently, and the first "done" or "failed" sends one completion alert and
// ends it. See https://pingroom.io/liveactivities.md.
//
// Two producers speak this contract through this SDK: a room's incoming
// webhook (Pro) with SendIncomingWebhook, and an agent credential with
// LiveService (needs pingroom:live:write).
//
// A "claim" request ("Who's on it?") is a stream one member takes on. It
// starts like any stream, but it then moves only through LiveService.Claim
// (claim, release, done, cancel), not through further LiveStatus legs.

// LiveTemplates returns every live_status.template the server accepts, in the
// frozen wire order (pinned to docs/contracts/live-templates.json). An app that
// does not know one shows the "status" layout (title and message), so a
// template added later never leaves a card blank.
func LiveTemplates() []string {
	return []string{"status", "steps", "progress", "metrics", "countdown", "question", "matchup", "claim", "timer", "value", "stats"}
}

// The live_status templates.
const (
	TemplateStatus    = "status"
	TemplateSteps     = "steps"
	TemplateProgress  = "progress"
	TemplateMetrics   = "metrics"
	TemplateCountdown = "countdown"
	TemplateQuestion  = "question"
	TemplateMatchup   = "matchup"
	TemplateClaim     = "claim"
	TemplateTimer     = "timer"
	TemplateValue     = "value"
	TemplateStats     = "stats"
)

// The server's limits on the fields the timer, value, stats and segmented
// progress layouts added. The SDK does not enforce them (the server answers
// 422 with the rule it broke); they are here for a caller that wants to check
// before sending, and are pinned to the server by the contract tests. Lengths
// are in characters, as Laravel counts them.
const (
	// LiveValueMaxLength is the cap on a "value" card's Value.
	LiveValueMaxLength = 24
	// LiveValueLabelMaxLength is the cap on its ValueLabel.
	LiveValueLabelMaxLength = 24
	// LiveDeltaMaxLength is the cap on its Delta.
	LiveDeltaMaxLength = 12
	// LiveStatsMin and LiveStatsMax are the fewest and most {label, value} pairs of a "stats" card.
	LiveStatsMin = 4
	LiveStatsMax = 8
	// LiveStatLabelMaxLength and LiveStatValueMaxLength cap each pair's label and value.
	LiveStatLabelMaxLength = 24
	LiveStatValueMaxLength = 24
	// LiveSegmentsMin and LiveSegmentsMax bound a "progress" card's Segments;
	// CurrentSegment is 0 to Segments.
	LiveSegmentsMin = 2
	LiveSegmentsMax = 20
)

// The states of a live_status leg.
const (
	LiveRunning = "running"
	LiveDone    = "done"
	LiveFailed  = "failed"
)

// The directions a "value" card's Delta can have. Neutral: "up" is not good or bad.
const (
	TrendUp   = "up"
	TrendDown = "down"
	TrendFlat = "flat"
)

// LiveStatusMetric is one labelled counter.
type LiveStatusMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// LiveStatusOption is one choice of a "question" card.
type LiveStatusOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// LiveStatusSide is one side of a "matchup" card.
type LiveStatusSide struct {
	Label   string `json:"label"`
	Value   string `json:"value"`
	IconSVG string `json:"iconSvg,omitempty"`
}

// LiveStatus is the live_status object. Only State is required; every other
// field is read by the template you selected. Fields left at their zero value
// are not sent; those where zero is a real value are pointers (use Int,
// Int64, Float64).
//
// Template and Steps are fixed at stream creation: a later Ping cannot
// re-template a running card, and a running Ping whose Steps list differs from
// the stored one is rejected with 422 steps_immutable (an identical list, or
// none, is fine; a "done" or "failed" Ping ignores it and still ends).
// Segments (progress) and StartedAt (timer) are fixed the same way
// (segments_immutable, started_at_immutable). Content set at creation is
// sticky, so a sparse update carrying just Progress keeps rendering the full
// template. The terminal leg is sticky too: a bare {State: "done"} keeps the
// scoreboard, metrics grid, deadline and accent on the final frame.
type LiveStatus struct {
	// State is "running", "done" or "failed".
	State string `json:"state"`
	// Template is set by the constructors (StatusPing, StepsPing, ...).
	Template string `json:"template,omitempty"`
	// Category is the legacy rendering category: "status", "steps" or "alert".
	// Prefer Template; "alert" selects urgent styling (AlertPing).
	Category string `json:"category,omitempty"`
	Message  string `json:"message,omitempty"`
	// Progress is 0 to 1: the progress bar and Dynamic Island gauge.
	Progress *float64 `json:"progress,omitempty"`
	// Steps are 2 to 8 labels. Required on the first Ping of a "steps" stream; immutable after.
	Steps []string `json:"steps,omitempty"`
	// CurrentStep is the index into Steps; the only mutable steps field.
	CurrentStep *int `json:"current_step,omitempty"`
	// Metrics are up to 3 counters, for the "metrics" template.
	Metrics []LiveStatusMetric `json:"metrics,omitempty"`
	// DeadlineAt is the epoch seconds the "countdown" template counts down to.
	// A later Ping may move it: send the new absolute value, and the stored
	// duration moves by the same amount (a retried Ping moves nothing twice).
	DeadlineAt *int64 `json:"deadline_at,omitempty"`
	// DurationSeconds is, for "countdown", the timer's length. Read from the
	// first Ping only (the server derives deadline_at - now when omitted).
	DurationSeconds *int64 `json:"duration_seconds,omitempty"`
	// Segments draws a "progress" bar in this many equal segments (2 to 20). Immutable once set.
	Segments *int `json:"segments,omitempty"`
	// CurrentSegment is how many segments are complete, 0 to Segments. When
	// you omit Progress, the server derives it as CurrentSegment / Segments.
	CurrentSegment *int `json:"current_segment,omitempty"`
	// StartedAt is, for "timer", the epoch seconds the card counts up from.
	// Defaults to the first Ping's time; immutable after. Send an update at
	// least every 15 minutes or the stream is ended as stale.
	StartedAt *int64 `json:"started_at,omitempty"`
	// Value is, for "value", the one prominent value (required on the first Ping, at most 24 characters).
	Value string `json:"value,omitempty"`
	// ValueLabel says what the value is (at most 24 characters).
	ValueLabel string `json:"value_label,omitempty"`
	// Delta is the change, such as "+3.2%" (at most 12 characters).
	Delta string `json:"delta,omitempty"`
	// Trend is which way Delta moved: TrendUp, TrendDown or TrendFlat.
	Trend string `json:"trend,omitempty"`
	// Stats are, for "stats", 4 to 8 labelled values (required on the first
	// Ping). Labels, values and the count may change between pings.
	Stats []LiveStatusMetric `json:"stats,omitempty"`
	// EtaAt is the epoch seconds that renders a live ETA on "status" and "progress".
	EtaAt *int64 `json:"eta_at,omitempty"`
	// Prompt is the ask, for the "question" template.
	Prompt string `json:"prompt,omitempty"`
	// Options are up to 4 choices, for the "question" template.
	Options []LiveStatusOption `json:"options,omitempty"`
	Left    *LiveStatusSide    `json:"left,omitempty"`
	Right   *LiveStatusSide    `json:"right,omitempty"`
	Center  string             `json:"center,omitempty"`
	// AccentOverride is a hex "#rrggbb": a semantic accent for one frame (such as deadline red).
	AccentOverride string `json:"accent_override,omitempty"`
	AgentID        string `json:"agent_id,omitempty"`
}

// LiveStatusPing is the full body of a live-status Ping. Build one with the
// constructors (StatusPing, ProgressPing, DonePing, ...), then set Title,
// Tags and the other fields on the returned value.
type LiveStatusPing struct {
	CorrelationID string     `json:"correlation_id"`
	LiveStatus    LiveStatus `json:"live_status"`
	// Title is the card's title. For a claim request it is the request text (1 to 120 characters).
	Title string `json:"title,omitempty"`
	// Action is a quick-action slot (1 to 16) supplying the icon and sound.
	Action *int `json:"action,omitempty"`
	// Data is structured data (see PingInput.Data); it cannot carry buttons.
	Data any `json:"data,omitempty"`
	// Tags are up to 10 labels (see PingInput.Tags), set when the first Ping
	// creates the stream. A later Ping may repeat or omit them and never changes them.
	Tags              []string `json:"tags,omitempty"`
	RequiresAck       *bool    `json:"requires_ack,omitempty"`
	AckTimeoutSeconds *int     `json:"ack_timeout_seconds,omitempty"`
}

func livePing(correlationID, template string, live LiveStatus) LiveStatusPing {
	live.Template = template
	return LiveStatusPing{CorrelationID: correlationID, LiveStatus: live}
}

// StatusPing is the default template: a title line plus a status dot, with optional progress.
func StatusPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateStatus, live)
}

// StepsPing is a segmented step tracker. Steps is required on the first Ping.
func StepsPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateSteps, live)
}

// ProgressPing is a determinate progress bar with an optional live ETA. Set
// Segments (2 to 20) and CurrentSegment to draw it in equal segments; Progress
// is then derived as CurrentSegment / Segments when you omit it.
func ProgressPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateProgress, live)
}

// MetricsPing shows up to 3 labelled counters.
func MetricsPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateMetrics, live)
}

// CountdownPing is a large live timer counting down to DeadlineAt.
func CountdownPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateCountdown, live)
}

// QuestionPing is a prompt with up to 4 options shown on the lock screen.
func QuestionPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateQuestion, live)
}

// MatchupPing is two sides plus a center score or clock.
func MatchupPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateMatchup, live)
}

// ClaimPing is "Who's on it?": a request one room member takes on. Private
// standard rooms only (422 claim_private_rooms_only elsewhere).
//
// Set the request text as Title on the returned value (1 to 120 characters;
// live.Message is used when there is no title). Send State "running" on the
// first Ping. live.DeadlineAt is optional, in the future and at most 8 hours
// away. Anything else in live is ignored, including a claim block.
//
// After creation the request moves with LiveService.Claim. A producer without
// a member identity (an incoming webhook) ends its own request with DonePing
// (done) or FailedPing (cancelled).
func ClaimPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateClaim, live)
}

// TimerPing is a timer counting UP from StartedAt, kept by the device so it
// needs no per-second pushes. StartedAt defaults to the first Ping's time. A
// finished timer freezes at its final elapsed time. As with every stream, send
// an update at least every 15 minutes or it is ended as stale.
func TimerPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateTimer, live)
}

// ValuePing shows one prominent value. Value is required on the first Ping;
// ValueLabel, Delta and Trend are optional. When you send no Message the
// server writes one ("Label Value (delta)") so an older app, which shows the
// status layout, still reads well.
func ValuePing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateValue, live)
}

// StatsPing shows four to eight labelled values (Stats), required on the
// first Ping. Use MetricsPing for up to 3. When you send no Message the
// server writes one ("Label Value · Label Value ...") for older apps.
func StatsPing(correlationID string, live LiveStatus) LiveStatusPing {
	return livePing(correlationID, TemplateStats, live)
}

// AlertPing is an urgent stream, delivered time-sensitive from the start so it
// breaks through Focus.
//
// This is a Category, not a Template: "alert" has no template equivalent, and
// it is the only way to start a STREAM time-sensitive. Fixed at creation, like
// the template. (RequiresAck is unrelated: it demands somebody tap, and no
// longer raises the interruption level. For a one-shot Ping the
// delivery-priority flag is PingInput.IsUrgent.)
func AlertPing(correlationID string, live LiveStatus) LiveStatusPing {
	live.Category = "alert"
	return LiveStatusPing{CorrelationID: correlationID, LiveStatus: live}
}

// DonePing finishes a stream. The one alert your stream earns. The message is
// optional; the leg stays sparse so the final frame keeps its content.
func DonePing(correlationID, message string) LiveStatusPing {
	return LiveStatusPing{CorrelationID: correlationID, LiveStatus: LiveStatus{State: LiveDone, Message: message}}
}

// FailedPing finishes a stream unsuccessfully.
func FailedPing(correlationID, message string) LiveStatusPing {
	return LiveStatusPing{CorrelationID: correlationID, LiveStatus: LiveStatus{State: LiveFailed, Message: message}}
}

// IncomingWebhookPayload returns the body to send to a room's incoming webhook
// for this stream: the correlation id, the live_status object and the
// stream-level fields a webhook accepts.
func (p LiveStatusPing) IncomingWebhookPayload() IncomingWebhookPayload {
	live := p.LiveStatus
	out := IncomingWebhookPayload{
		Title:         p.Title,
		Data:          p.Data,
		CorrelationID: p.CorrelationID,
		Tags:          p.Tags,
		LiveStatus:    &live,
		RequiresAck:   p.RequiresAck,
	}
	if p.Action != nil {
		out.Action = Some(*p.Action)
	}
	if p.AckTimeoutSeconds != nil {
		out.AckTimeoutSeconds = Some(*p.AckTimeoutSeconds)
	}
	return out
}
