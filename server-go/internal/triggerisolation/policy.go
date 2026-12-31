// Package triggerisolation implements DSH ACP Trigger Isolation policy and
// persistent zero-loss delivery queue (Wave 2.2), in exact parity with
// electron/acp-trigger-isolation.ts and electron/acp-trigger-delivery.ts.
//
// Invariants:
//   - Zero LLM / model calls (P0-40).
//   - Trusted structured metadata only (never free-text keyword guessing).
//   - Unknown source / unknown intent defaults to PASS (P0-36).
//   - Unavailable persistent storage fails closed to PASS.
//   - Default mode is "shadow" (observe only, 100% legacy send behavior).
package triggerisolation

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/agentprofile"
)

type Mode string

const (
	ModeOff     Mode = "off"
	ModeShadow  Mode = "shadow"
	ModeEnforce Mode = "enforce"
)

type Action string

const (
	ActionPass       Action = "PASS"
	ActionWakeNow    Action = "WAKE_NOW"
	ActionDefer      Action = "DEFER"
	ActionDigest     Action = "DIGEST"
	ActionAttachNext Action = "ATTACH_NEXT"
)

const (
	DefaultDigestWindowSeconds = 120
	DefaultMaxDelaySeconds     = 600
)

type Config struct {
	Mode           Mode
	DigestWindowMs int64
	MaxDelayMs     int64
}

type TriggerInput struct {
	Profile                 string `json:"profile,omitempty"`
	ACPCommand              string `json:"acpCommand,omitempty"`
	ProfileTriggerIsolation *bool  `json:"profileTriggerIsolation,omitempty"`
	Mode                    Mode   `json:"mode,omitempty"`
	StorageAvailable        *bool  `json:"storageAvailable,omitempty"`
	Source                  string `json:"source,omitempty"`
	EventID                 string `json:"eventId,omitempty"`
	ThreadID                string `json:"threadId,omitempty"`
	Automated               bool   `json:"automated,omitempty"`
	Intent                  string `json:"intent,omitempty"`
	Priority                string `json:"priority,omitempty"`
	RequiresReply           bool   `json:"requiresReply,omitempty"`
	Blocked                 bool   `json:"blocked,omitempty"`
	ExplicitImmediate       bool   `json:"explicitImmediate,omitempty"`
	DeliveryDeadlineMs      *int64 `json:"deliveryDeadlineMs,omitempty"`
	NowMs                   *int64 `json:"nowMs,omitempty"`
	ContentKind             string `json:"contentKind,omitempty"`
}

type TriggerDecision struct {
	Action   Action `json:"action"`
	Rule     int    `json:"rule"`
	Reason   string `json:"reason"`
	Mode     Mode   `json:"mode"`
	Enforced bool   `json:"enforced"`
}

type BridgeStamp struct {
	Owner    string `json:"owner"`
	EventID  string `json:"eventId"`
	ClaimID  string `json:"claimId,omitempty"`
	Decision Action `json:"decision"`
	HMAC     string `json:"hmac"`
}

func NormalizeMode(raw string) Mode {
	switch Mode(strings.TrimSpace(strings.ToLower(raw))) {
	case ModeOff:
		return ModeOff
	case ModeShadow:
		return ModeShadow
	case ModeEnforce:
		return ModeEnforce
	default:
		return ModeShadow
	}
}

func ReadConfigFromSettings(raw []byte) Config {
	cfg := Config{
		Mode:           ModeShadow,
		DigestWindowMs: DefaultDigestWindowSeconds * 1000,
		MaxDelayMs:     DefaultMaxDelaySeconds * 1000,
	}
	if len(raw) == 0 {
		return cfg
	}
	var parsed struct {
		Chat struct {
			Mode            string   `json:"dshTriggerIsolation"`
			DigestWindowSec *float64 `json:"dshTriggerDigestWindowSeconds"`
			MaxDelaySec     *float64 `json:"dshTriggerMaxDelaySeconds"`
		} `json:"chat"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return cfg
	}
	if parsed.Chat.Mode != "" {
		cfg.Mode = NormalizeMode(parsed.Chat.Mode)
	}
	digestSec := float64(DefaultDigestWindowSeconds)
	if parsed.Chat.DigestWindowSec != nil && *parsed.Chat.DigestWindowSec > 0 {
		digestSec = *parsed.Chat.DigestWindowSec
		if digestSec > 3600 {
			digestSec = 3600
		}
	}
	maxSec := float64(DefaultMaxDelaySeconds)
	if parsed.Chat.MaxDelaySec != nil && *parsed.Chat.MaxDelaySec > 0 {
		maxSec = *parsed.Chat.MaxDelaySec
		if maxSec > 86400 {
			maxSec = 86400
		}
	}
	if maxSec < digestSec {
		maxSec = digestSec
	}
	cfg.DigestWindowMs = int64(digestSec * 1000)
	cfg.MaxDelayMs = int64(maxSec * 1000)
	return cfg
}

func isDSHIsolationTarget(in TriggerInput) bool {
	if in.ProfileTriggerIsolation != nil {
		return *in.ProfileTriggerIsolation
	}
	p := strings.ToLower(strings.TrimSpace(in.Profile))
	if p == "dsh" {
		return true
	}
	if p == "acp" || p == "legacy" || p == "direct" {
		return false
	}
	if in.ACPCommand != "" {
		return agentprofile.ForCommand(in.ACPCommand, in.ACPCommand).TriggerIsolation
	}
	return false
}

var urgentIntents = map[string]bool{
	"needs_you":          true,
	"permission_request": true,
	"blocked":            true,
	"error":              true,
}

var deferIntents = map[string]bool{
	"progress":         true,
	"duplicate_status": true,
	"heartbeat":        true,
}

var attachIntents = map[string]bool{
	"notification": true,
	"email_digest": true,
}

var nonHumanIntents = map[string]bool{
	"needs_you":          true,
	"permission_request": true,
	"blocked":            true,
	"error":              true,
	"task_command":       true,
	"recovery":           true,
	"background_resume":  true,
	"cron_task":          true,
	"progress":           true,
	"duplicate_status":   true,
	"heartbeat":          true,
	"completion":         true,
	"notification":       true,
	"email_digest":       true,
}

// DecideTrigger implements the exact 10-step deterministic decision order in
// parity with electron/acp-trigger-isolation.ts decideTrigger().
func DecideTrigger(in TriggerInput) TriggerDecision {
	mode := NormalizeMode(string(in.Mode))
	makeDec := func(action Action, rule int, reason string) TriggerDecision {
		enforced := mode == ModeEnforce && (action == ActionDefer || action == ActionDigest || action == ActionAttachNext)
		return TriggerDecision{
			Action:   action,
			Rule:     rule,
			Reason:   reason,
			Mode:     mode,
			Enforced: enforced,
		}
	}

	// Rule 1: Non-DSH, mode=off, or persistent storage unavailable -> PASS
	if !isDSHIsolationTarget(in) || mode == ModeOff {
		return makeDec(ActionPass, 1, "non_dsh_or_off")
	}
	if in.StorageAvailable != nil && !*in.StorageAvailable {
		return makeDec(ActionPass, 1, "storage_unavailable")
	}

	source := strings.ToLower(strings.TrimSpace(in.Source))
	intent := strings.ToLower(strings.TrimSpace(in.Intent))
	priority := strings.ToLower(strings.TrimSpace(in.Priority))
	contentKind := strings.ToLower(strings.TrimSpace(in.ContentKind))
	nowMs := time.Now().UnixMilli()
	if in.NowMs != nil {
		nowMs = *in.NowMs
	}

	// Rule 2: Human input or explicit immediate request -> WAKE_NOW
	if in.ExplicitImmediate ||
		intent == "user_input" ||
		(!in.Automated && (source == "user" || source == "chat" || source == "app") && !nonHumanIntents[intent]) {
		return makeDec(ActionWakeNow, 2, "human_or_immediate")
	}

	// Rule 3: needs_you / permission_request / blocked / error / urgent priority -> WAKE_NOW
	if urgentIntents[intent] || in.Blocked || priority == "urgent" {
		return makeDec(ActionWakeNow, 3, "urgent_actionable")
	}

	// Rule 4: Explicit requiresReply or reached deliveryDeadline -> WAKE_NOW
	if in.RequiresReply || (in.DeliveryDeadlineMs != nil && *in.DeliveryDeadlineMs <= nowMs) {
		return makeDec(ActionWakeNow, 4, "reply_or_deadline")
	}

	// Rule 5: Explicit cross-thread task execution command -> WAKE_NOW
	if intent == "task_command" {
		return makeDec(ActionWakeNow, 5, "cross_thread_task")
	}

	// Rule 6: Recovery / background-resume / task-type cron -> WAKE_NOW
	if intent == "recovery" ||
		intent == "background_resume" ||
		intent == "cron_task" ||
		source == "recovery" ||
		source == "background-resume" ||
		(source == "cron" && intent == "") {
		return makeDec(ActionWakeNow, 6, "recovery_or_task_cron")
	}

	// Rule 7: Ordinary progress, duplicate status, heartbeat -> DEFER
	if deferIntents[intent] {
		return makeDec(ActionDefer, 7, "progress_or_heartbeat")
	}

	// Rule 8: Normal completion with no decision needed -> DIGEST
	if intent == "completion" {
		return makeDec(ActionDigest, 8, "normal_completion")
	}

	// Rule 9: Non-urgent notification or informational email digest -> ATTACH_NEXT
	if attachIntents[intent] || (source == "email" && intent == "") || contentKind == "email" {
		return makeDec(ActionAttachNext, 9, "informational_notice")
	}

	// Rule 10: Unknown source or unknown intent -> PASS
	return makeDec(ActionPass, 10, "unknown_fallback")
}

func bridgeStampPayload(owner, eventID, claimID string, decision Action) string {
	return owner + "|" + eventID + "|" + claimID + "|" + string(decision)
}

// SignBridgeStamp signs an internal cross-bridge ownership stamp using the
// shared bridge secret (exact parity with signTriggerBridgeStamp in Node).
func SignBridgeStamp(secret, owner, eventID, claimID string, decision Action) *BridgeStamp {
	if secret == "" || eventID == "" || (owner != "node" && owner != "go") {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(bridgeStampPayload(owner, eventID, claimID, decision)))
	return &BridgeStamp{
		Owner:    owner,
		EventID:  eventID,
		ClaimID:  claimID,
		Decision: decision,
		HMAC:     hex.EncodeToString(mac.Sum(nil)),
	}
}

// VerifyBridgeStamp validates an internal cross-bridge stamp in constant time.
// Any forged/unsigned client claim is rejected (returns nil).
func VerifyBridgeStamp(secret string, s *BridgeStamp) bool {
	if secret == "" || s == nil {
		return false
	}
	if s.Owner != "node" && s.Owner != "go" {
		return false
	}
	if strings.TrimSpace(s.EventID) == "" || len(s.HMAC) != 64 {
		return false
	}
	switch s.Decision {
	case ActionPass, ActionWakeNow, ActionDefer, ActionDigest, ActionAttachNext:
	default:
		return false
	}
	provided, err := hex.DecodeString(s.HMAC)
	if err != nil || len(provided) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(bridgeStampPayload(s.Owner, strings.TrimSpace(s.EventID), strings.TrimSpace(s.ClaimID), s.Decision)))
	expected := mac.Sum(nil)
	return hmac.Equal(provided, expected)
}
