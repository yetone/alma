package api

import (
	"context"
	"net/url"
	"strconv"
)

// The personal agent (src/services/personalApiClient.ts, routes in
// electron/personal/routes.ts): the main conversation, what background runs
// may do, the daily budget, every background run and the requests waiting
// for the user's OK.

// D6PermissionMode is allow / ask / never.
type D6PermissionMode = string

// D6Categories are the ActionCategory values, in the order the UI lists them.
var D6Categories = []string{"web", "browser", "files", "send", "spend"}

// D6Routing is PersonalSettings.routing.
type D6Routing struct {
	Email      bool `json:"email"`
	AutoHandle bool `json:"autoHandle"`
	// n2 (3c5d82f4): Telegram and Mac notification routing, and the muted apps.
	Telegram      bool     `json:"telegram"`
	Notifications bool     `json:"notifications"`
	MutedApps     []string `json:"mutedApps"`
	// Groups or people (part of a name) kept out of triage, and, when
	// OnlyFrom has entries, the only ones let in (Discord: tangcuyu).
	IgnoreFrom []string `json:"ignoreFrom"`
	OnlyFrom   []string `json:"onlyFrom"`
	// MutedChats are chats switched off under their app: "<app id>:<name>",
	// lower case (Discord: tangcuyu).
	MutedChats []string `json:"mutedChats"`
}

// D6PersonalSettings is PersonalSettings.
type D6PersonalSettings struct {
	ThreadID       *string                     `json:"threadId"`
	ReportResults  bool                        `json:"reportResults"`
	Permissions    map[string]D6PermissionMode `json:"permissions"`
	DailyBudgetUsd *float64                    `json:"dailyBudgetUsd"`
	Routing        D6Routing                   `json:"routing"`
	// NewTopics: she starts a new main conversation when the topic changed.
	NewTopics bool `json:"newTopics"`
}

// D6Today is PersonalOverview.today.
type D6Today struct {
	SpentUsd  float64  `json:"spentUsd"`
	BudgetUsd *float64 `json:"budgetUsd"`
	Over      bool     `json:"over"`
}

// D6PersonalOverview is PersonalOverview.
type D6PersonalOverview struct {
	ThreadID         *string            `json:"threadId"`
	Settings         D6PersonalSettings `json:"settings"`
	Today            D6Today            `json:"today"`
	Running          int                `json:"running"`
	PendingApprovals int                `json:"pendingApprovals"`
	// n2 (3c5d82f4): Mac notification routing status and the apps seen.
	Notifications *N2NotificationInfo `json:"notifications,omitempty"`
}

// D6Inbound is BackgroundRun.inbound.
type D6Inbound struct {
	Source    string `json:"source"`
	From      string `json:"from,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Action    string `json:"action"`
	Interrupt bool   `json:"interrupt"`
	Reason    string `json:"reason"`
}

// D6BackgroundRun is BackgroundRun.
type D6BackgroundRun struct {
	ID               string     `json:"id"`
	Kind             string     `json:"kind"`   // routine | dispatch | inbound
	Title            string     `json:"title"`  //
	Status           string     `json:"status"` // running | waiting | done | failed | skipped
	Stopped          bool       `json:"stopped,omitempty"`
	ReportSkipReason string     `json:"reportSkipReason,omitempty"`
	ThreadID         string     `json:"threadId,omitempty"`
	StartedAt        string     `json:"startedAt"`
	CompletedAt      string     `json:"completedAt,omitempty"`
	Summary          string     `json:"summary,omitempty"`
	Error            string     `json:"error,omitempty"`
	CostUsd          float64    `json:"costUsd"`
	Inbound          *D6Inbound `json:"inbound,omitempty"`
}

// IsStopped reports whether the run ended because the user stopped it
// (including pre-fix generation_stopped records lacking stopped: true).
func (r *D6BackgroundRun) IsStopped() bool {
	return r.Stopped || (r.Status == "failed" && r.Error == "Stopped" && r.ReportSkipReason == "suppressed")
}

// D6Approval is PersonalApproval.
type D6Approval struct {
	ID        string `json:"id"`
	RunID     string `json:"runId,omitempty"`
	ThreadID  string `json:"threadId"`
	Category  string `json:"category"`
	Action    string `json:"action"`
	Status    string `json:"status"` // pending | approved | denied | expired
	CreatedAt string `json:"createdAt"`
}

// D6Runs is GET /api/personal/runs.
type D6Runs struct {
	Runs      []D6BackgroundRun `json:"runs"`
	Approvals []D6Approval      `json:"approvals"`
}

// D6NoticeMeta is PersonalNoticeMeta: metadata.personal on a notice the
// personal agent posted into the main conversation.
type D6NoticeMeta struct {
	Type       string `json:"type"` // report | approval | inbound | progress | message | routine
	RunID      string `json:"runId,omitempty"`
	Kind       string `json:"kind,omitempty"`
	JobID      string `json:"jobId,omitempty"` // a routine's report (a type message notice)
	Status     string `json:"status,omitempty"`
	ThreadID   string `json:"threadId,omitempty"`
	Title      string `json:"title,omitempty"`
	ApprovalID string `json:"approvalId,omitempty"`
	Category   string `json:"category,omitempty"`
	Action     string `json:"action,omitempty"` // an approval's whole held call (y2, origin 6e14bf08)
	// The herdr chat a report is about (a followed chat's follow-up): its card
	// goes under the report (n3a_herdrcards.go), as the phone's session chip opens it.
	HerdrPaneID      string `json:"herdrPaneId,omitempty"`
	HerdrWorkspaceID string `json:"herdrWorkspaceId,omitempty"`
}

// PersonalOverview is overview().
func (c *Client) PersonalOverview(ctx context.Context) (*D6PersonalOverview, error) {
	var out D6PersonalOverview
	if err := c.do(ctx, "GET", "/api/personal", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdatePersonalSettings is updateSettings(patch): a partial
// PersonalSettings; the answer is the new overview.
func (c *Client) UpdatePersonalSettings(ctx context.Context, patch map[string]any) (*D6PersonalOverview, error) {
	var out D6PersonalOverview
	if err := c.do(ctx, "PUT", "/api/personal/settings", patch, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetPersonalMainThread is setMainThread(threadId).
func (c *Client) SetPersonalMainThread(ctx context.Context, threadID string) (*D6PersonalOverview, error) {
	var out D6PersonalOverview
	if err := c.do(ctx, "PUT", "/api/personal/main", map[string]any{"threadId": threadID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PersonalRuns is runs(limit): the newest background runs and the pending
// approvals.
func (c *Client) PersonalRuns(ctx context.Context, limit int) (*D6Runs, error) {
	if limit <= 0 {
		limit = 50
	}
	var out D6Runs
	if err := c.do(ctx, "GET", "/api/personal/runs?limit="+strconv.Itoa(limit), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PersonalDecide is decide(id, decision): decision is "approve" or "deny".
func (c *Client) PersonalDecide(ctx context.Context, id, decision string) (*D6Approval, error) {
	var out D6Approval
	if err := c.do(ctx, "POST", "/api/personal/approvals/"+url.PathEscape(id), map[string]any{"decision": decision}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// D6PastThread is PastMainThread: a conversation that was the main one
// until Until.
type D6PastThread struct {
	ThreadID string `json:"threadId"`
	Until    string `json:"until"`
	Title    string `json:"title"`
}

// PersonalPast is GET /api/personal/past: the conversations that were the
// main one before, newest first. A server older than the list answers 404:
// none.
func (c *Client) PersonalPast(ctx context.Context) ([]D6PastThread, error) {
	var out struct {
		Threads []D6PastThread `json:"threads"`
	}
	if err := c.do(ctx, "GET", "/api/personal/past", nil, &out); err != nil {
		return nil, err
	}
	return out.Threads, nil
}

// SoulGrowthTarget is how a companion's last look at itself went.
type SoulGrowthTarget struct {
	ID        string `json:"id"` // "alma", or a bot's id
	Name      string `json:"name"`
	LastRunAt string `json:"lastRunAt"`
	Outcome   string `json:"outcome"` // added | nothing | failed
	Trait     string `json:"trait"`   // the last line it wrote
	TraitAt   string `json:"traitAt"` // its day
	Error     string `json:"error"`
}

// SoulGrowth is GET /api/soul-growth/status (server-go/internal/soulgrow).
type SoulGrowth struct {
	Enabled   bool               `json:"enabled"`
	EveryDays int                `json:"everyDays"`
	Targets   []SoulGrowthTarget `json:"targets"`
}

// SoulGrowth is GET /api/soul-growth/status.
func (c *Client) SoulGrowth(ctx context.Context) (*SoulGrowth, error) {
	var out SoulGrowth
	if err := c.do(ctx, "GET", "/api/soul-growth/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
