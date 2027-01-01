package api

import (
	"context"
	"net/url"
	"strconv"
)

// GET /api/personal/today (server-go/internal/personal/today.go): a day's
// (or a few days') output of what ran for the user — one row a run.

// TodayFile is a file a run's message came with.
type TodayFile struct {
	Path        string `json:"path"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// TodayRow is one run, approval or blocked herdr chat.
type TodayRow struct {
	ID               string      `json:"id"`
	Kind             string      `json:"kind"`   // routine | dispatch | inbound | approval | herdr
	Title            string      `json:"title"`  // the source
	Status           string      `json:"status"` // done | failed | waiting | pending | skipped | blocked | running
	Summary          string      `json:"summary"`
	Failure          string      `json:"failure,omitempty"` // a failed run: quota | rateLimit | auth | network | overloaded
	Retries          int         `json:"retries,omitempty"`
	At               string      `json:"at"`
	StartedAt        string      `json:"startedAt,omitempty"`
	MessageID        string      `json:"messageId,omitempty"`
	ThreadID         string      `json:"threadId,omitempty"` // the main conversation, when MessageID is in it
	RunThreadID      string      `json:"runThreadId,omitempty"`
	RunID            string      `json:"runId,omitempty"`
	JobID            string      `json:"jobId,omitempty"`
	ApprovalID       string      `json:"approvalId,omitempty"`
	HerdrPaneID      string      `json:"herdrPaneId,omitempty"`
	HerdrWorkspaceID string      `json:"herdrWorkspaceId,omitempty"`
	Files            []TodayFile `json:"files,omitempty"`
}

// PersonalTodayResult is the answer: what needs the user, what came of
// the runs, and the quiet ones.
type PersonalTodayResult struct {
	Date     string `json:"date"`
	Days     int    `json:"days"`
	From     string `json:"from"`
	To       string `json:"to"`
	ThreadID string `json:"threadId,omitempty"`
	Running  int    `json:"running"`
	// Active are the runs still going: one row each (status "running").
	Active    []TodayRow `json:"active"`
	Attention []TodayRow `json:"attention"`
	Items     []TodayRow `json:"items"`
	Quiet     []TodayRow `json:"quiet"`
}

// PersonalToday is the days days ending with date (YYYY-MM-DD, "" for
// today), with day boundaries at tz minutes east of UTC.
func (c *Client) PersonalToday(ctx context.Context, date string, days, tz int) (*PersonalTodayResult, error) {
	q := url.Values{}
	if date != "" {
		q.Set("date", date)
	}
	q.Set("days", strconv.Itoa(max(1, days)))
	q.Set("tz", strconv.Itoa(tz))
	var out PersonalTodayResult
	if err := c.do(ctx, "GET", "/api/personal/today?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
