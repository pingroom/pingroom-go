package pingroom

// Machine codes carried by Error.Code. The server's codes mirror the unions
// the TypeScript SDK exports (HANDOFF_ERROR_CODES and the others); each group
// below has a function returning the same list, in the same order.
//
// Retry on the status, not on one code: every 429 may be retried after
// Error.RetryAfter. Route throttles answer CodeRateLimited, but a public
// room's limit answers CodePublicRoomRateLimited and a quick action's cooldown
// answers CodeCooldownActive.

// Codes the SDK raises itself, with Status 0 (CodePayloadTooLarge and
// CodeAttachmentTooLarge are listed with the request limits below).
const (
	// CodeNoToken: the call needs an agent token and the client has none.
	CodeNoToken = "no_token"
	// CodeInvalidRequest: an input was refused before any request was made.
	CodeInvalidRequest = "invalid_request"
	// CodeInvalidData: a structured data object, or a button in data.actions,
	// was refused before any request was made.
	CodeInvalidData = "invalid_data"
	// CodeInvalidURL: a base URL or webhook URL could not be parsed. The value
	// is never echoed, because a webhook URL carries its secret.
	CodeInvalidURL = "invalid_url"
	// CodeInsecureURL: a plain-http URL to a non-loopback host, without WithAllowInsecure.
	CodeInsecureURL = "insecure_url"
	// CodeRedirectRefused: the server answered with a 3xx. The SDK never
	// follows one, so a token, an upload or a webhook body cannot reach
	// another origin. Status holds the 3xx status.
	CodeRedirectRefused = "redirect_refused"
	// CodeInvalidResponse: a 2xx answer that is not what the API sends (a
	// proxy's page, a wait answer for another object, a malformed receipt).
	CodeInvalidResponse = "invalid_response"
	// CodeTimeout: the SDK's own request deadline (WithTimeout, or a long
	// poll's hold time plus 10 seconds) passed.
	CodeTimeout = "timeout"
	// CodeNetworkError: DNS, connection, TLS or a broken response stream.
	CodeNetworkError = "network_error"
	// CodeUnavailable: a wait loop gave up on an API it could not reach. The
	// last failure is Unwrap()ped.
	CodeUnavailable = "unavailable"
)

// Codes any route can answer (CommonErrorCodes).
const (
	// CodeRateLimited: 429, a route throttle. Error.RetryAfter says when to retry.
	CodeRateLimited = "rate_limited"
	// CodeFeatureDisabled: 403, the operator switched the capability off for
	// every client. The body's "feature" names the switch. Retrying cannot succeed.
	CodeFeatureDisabled = "feature_disabled"
	// CodePublicRoomRateLimited: 429, a public room's own limit.
	CodePublicRoomRateLimited = "public_room_rate_limited"
	// CodeCooldownActive: 429, a quick action's cooldown.
	CodeCooldownActive = "cooldown_active"
)

// Request-size failures (RequestLimitErrorCodes).
const (
	// CodePayloadTooLarge: 413, the server refused an oversized body.
	CodePayloadTooLarge = "payload_too_large"
	// CodeAttachmentTooLarge: raised locally for an upload over 5 MiB, before any bytes travel.
	CodeAttachmentTooLarge = "attachment_too_large"
)

// Room-scoped routes (RoomScopedErrorCodes), HTTP 403.
const (
	// CodeRoomNotGranted: the room is outside the grant the human gave this agent.
	CodeRoomNotGranted = "room_not_granted"
)

// Handoffs (HandoffErrorCodes).
const (
	CodeFeatureTemporarilyUnavailable = "feature_temporarily_unavailable"
	CodeHandoffRoomUnsupported        = "handoff_room_unsupported"
	CodeInvalidTarget                 = "invalid_target"
	// CodeNoRoomConfigured: the agent has no delivery room designated; the human must pick one.
	CodeNoRoomConfigured = "no_room_configured"
	// CodeTargetNotPermitted: an agent may hand off only to the account that connected it.
	CodeTargetNotPermitted        = "target_not_permitted"
	CodeRecipientNotReady         = "recipient_not_ready"
	CodeIdempotencyConflict       = "idempotency_conflict"
	CodeInvalidIdempotencyKey     = "invalid_idempotency_key"
	CodeCapabilityCheckUnavail    = "capability_check_unavailable"
	CodeInsufficientScope         = "insufficient_scope"
	CodeFreeLimitReached          = "free_limit_reached"
	CodeActivationEvidenceGone    = "activation_evidence_unavailable"
	CodeActivationRoomMuted       = "activation_room_muted"
	CodeActivationDeliveryUnavail = "activation_delivery_unavailable"
)

// Quick actions (QuickActionErrorCodes).
const (
	CodeQuickActionInputRequired = "quick_action_input_required"
	CodeQuickActionInputType     = "quick_action_input_type"
	CodeActionNotConfigured      = "action_not_configured"
	CodeProRequired              = "pro_required"
	CodeQuickActionLayoutChanged = "quick_action_layout_changed"
	CodeQuickActionPageInUse     = "quick_action_page_in_use"
	CodeLocationTriggerOwnerOnly = "location_trigger_owner_only"
	CodeLocationTriggerInactive  = "location_trigger_inactive"
)

// "Who's on it?" (LiveClaimErrorCodes).
const (
	CodeClaimConflict           = "claim_conflict"
	CodeClaimOwnRequest         = "claim_own_request"
	CodeClaimPrivateRoomsOnly   = "claim_private_rooms_only"
	CodeClaimNotFound           = "claim_not_found"
	CodeClaimRequestInvalid     = "claim_request_invalid"
	CodeClaimMustStartRunning   = "claim_must_start_running"
	CodeClaimDeadlineOutOfRange = "claim_deadline_out_of_range"
	// CodeStreamNotFound: 404, no live stream with that correlation id in the
	// last 24 hours. LiveService.Get turns exactly this answer into (nil, nil).
	CodeStreamNotFound = "stream_not_found"
)

// Replacing and withdrawing a Ping (ReplaceErrorCodes, WithdrawErrorCodes).
const (
	CodeNotificationNotFound  = "notification_not_found"
	CodeNotPingOwner          = "not_ping_owner"
	CodeUnsupportedRoom       = "unsupported_room"
	CodeUnsupportedQuestion   = "unsupported_question"
	CodeUnsupportedHandoff    = "unsupported_handoff"
	CodeUnsupportedLiveStatus = "unsupported_live_status"
	CodeUnsupportedClaim      = "unsupported_claim"
	CodeUnsupportedAck        = "unsupported_ack"
	CodeUnsupportedChecklist  = "unsupported_checklist"
	CodeUnsupportedSource     = "unsupported_source"
	// CodeUnsupportedActions: a Ping with buttons (data.actions) cannot be replaced.
	CodeUnsupportedActions = "unsupported_actions"
	// CodeReplaceWindowClosed: the Ping is 24 hours old or older.
	CodeReplaceWindowClosed = "replace_window_closed"
	// CodeReplaceLimitReached: the Ping has already been replaced 20 times.
	CodeReplaceLimitReached = "replace_limit_reached"
	// CodePingWithdrawn: the Ping was taken back; a withdrawn Ping can no longer be replaced.
	CodePingWithdrawn = "ping_withdrawn"
	// CodeWithdrawWindowClosed: the Ping is 24 hours old or older.
	CodeWithdrawWindowClosed = "withdraw_window_closed"
)

// Room metrics (MetricErrorCodes).
const (
	CodeMetricsLimitReached = "metrics_limit_reached"
	CodeMetricNotFound      = "metric_not_found"
	CodeMetricExists        = "metric_exists"
)

// Buttons on a Ping (PingActionErrorCodes).
const (
	CodePingButtonsAgentsOnly      = "ping_buttons_agents_only"
	CodePingButtonsUnsupportedRoom = "ping_buttons_unsupported_room"
	CodePingButtonsWithAck         = "ping_buttons_with_ack"
	CodePingButtonsRequirePro      = "ping_buttons_require_pro"
)

// CommonErrorCodes returns the codes any route can answer.
func CommonErrorCodes() []string { return []string{CodeRateLimited, CodeFeatureDisabled} }

// RequestLimitErrorCodes returns the request-size codes.
func RequestLimitErrorCodes() []string {
	return []string{CodePayloadTooLarge, CodeAttachmentTooLarge}
}

// RoomScopedErrorCodes returns the codes the room gate emits on every room-scoped route.
func RoomScopedErrorCodes() []string { return []string{CodeRoomNotGranted} }

// HandoffErrorCodes returns the codes a handoff create or read can surface.
func HandoffErrorCodes() []string {
	return []string{
		CodeFeatureTemporarilyUnavailable,
		CodeHandoffRoomUnsupported,
		CodeInvalidTarget,
		CodeNoRoomConfigured,
		CodeTargetNotPermitted,
		CodeRecipientNotReady,
		CodeIdempotencyConflict,
		CodeInvalidIdempotencyKey,
		CodeCapabilityCheckUnavail,
		CodeInsufficientScope,
		CodeFreeLimitReached,
	}
}

// AgentInboxErrorCodes returns the coded failures of the Agent Inbox activation path.
func AgentInboxErrorCodes() []string {
	return []string{
		CodeActivationEvidenceGone,
		CodeNoRoomConfigured,
		CodeActivationRoomMuted,
		CodeActivationDeliveryUnavail,
		CodeFeatureTemporarilyUnavailable,
	}
}

// QuickActionErrorCodes returns the coded failures of the quick-action surface.
func QuickActionErrorCodes() []string {
	return []string{
		CodeQuickActionInputRequired,
		CodeQuickActionInputType,
		CodeActionNotConfigured,
		CodeProRequired,
		CodeQuickActionLayoutChanged,
		CodeQuickActionPageInUse,
		CodeLocationTriggerOwnerOnly,
		CodeLocationTriggerInactive,
	}
}

// LiveClaimErrorCodes returns the coded refusals of the "Who's on it?" surface.
func LiveClaimErrorCodes() []string {
	return []string{
		CodeClaimConflict,
		CodeClaimOwnRequest,
		CodeClaimPrivateRoomsOnly,
		CodeClaimNotFound,
		CodeClaimRequestInvalid,
		CodeClaimMustStartRunning,
		CodeClaimDeadlineOutOfRange,
	}
}

// ReplaceErrorCodes returns the coded refusals of NotificationsService.Replace.
// A bare 404 with no code means the server has replacing switched off.
func ReplaceErrorCodes() []string {
	return []string{
		CodeNotificationNotFound,
		CodeNotPingOwner,
		CodeUnsupportedRoom,
		CodeUnsupportedQuestion,
		CodeUnsupportedHandoff,
		CodeUnsupportedLiveStatus,
		CodeUnsupportedClaim,
		CodeUnsupportedAck,
		CodeUnsupportedChecklist,
		CodeUnsupportedSource,
		CodeUnsupportedActions,
		CodeReplaceWindowClosed,
		CodeReplaceLimitReached,
		CodePingWithdrawn,
	}
}

// WithdrawErrorCodes returns the coded refusals of NotificationsService.Withdraw.
// A bare 404 with no code means the server has withdrawing switched off.
func WithdrawErrorCodes() []string {
	return []string{
		CodeNotificationNotFound,
		CodeNotPingOwner,
		CodeUnsupportedRoom,
		CodeUnsupportedQuestion,
		CodeUnsupportedHandoff,
		CodeUnsupportedLiveStatus,
		CodeUnsupportedClaim,
		CodeUnsupportedAck,
		CodeUnsupportedChecklist,
		CodeUnsupportedSource,
		CodeWithdrawWindowClosed,
	}
}

// MetricErrorCodes returns the coded refusals of room metrics.
func MetricErrorCodes() []string {
	return []string{CodeMetricsLimitReached, CodeMetricNotFound, CodeMetricExists}
}

// PingActionErrorCodes returns the coded refusals of a send that carries buttons.
func PingActionErrorCodes() []string {
	return []string{
		CodePingButtonsAgentsOnly,
		CodePingButtonsUnsupportedRoom,
		CodePingButtonsWithAck,
		CodePingButtonsRequirePro,
	}
}
