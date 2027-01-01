package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Routes for the project card, references, time clues, scratch references
// and crystallization (electron/server.ts, electron/projectCard*.ts,
// electron/references/*, electron/crystal/*).

// pjSlow is a client for routes that may wait on a model (draft, consult).
func (c *Client) pjSlow(d time.Duration) *Client {
	return &Client{Base: c.Base, HTTP: &http.Client{Timeout: d}}
}

// PjCodeError is a non-2xx response that also carries {"code": "..."}.
type PjCodeError struct {
	Status  int
	Message string
	Code    string
}

func (e *PjCodeError) Error() string { return e.Message }

// pjDoCode is do() keeping the response's code field (crystal slots_full).
func (c *Client) pjDoCode(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		return &PjCodeError{Status: resp.StatusCode, Message: e.Error, Code: e.Code}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// ---- Project card ----

type PjResume struct {
	URI   string `json:"uri"`
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
}

type PjProposal struct {
	Brief      string     `json:"brief,omitempty"`
	Focus      string     `json:"focus,omitempty"`
	Resume     []PjResume `json:"resume,omitempty"`
	Reason     string     `json:"reason"`
	ProposedAt string     `json:"proposedAt"`
	Source     string     `json:"source,omitempty"`
}

type PjCard struct {
	Brief       string      `json:"brief"`
	Focus       string      `json:"focus"`
	Resume      []PjResume  `json:"resume"`
	UpdatedAt   string      `json:"updatedAt,omitempty"`
	ConfirmedAt string      `json:"confirmedAt,omitempty"`
	Proposal    *PjProposal `json:"proposal,omitempty"`
}

type PjTemplate struct {
	Name      string `json:"name"`
	Condition string `json:"condition"`
}

type PjRestricted struct {
	Tools      []string `json:"tools,omitempty"`
	MCPServers []string `json:"mcpServers,omitempty"`
	Models     []string `json:"models,omitempty"`
	Agents     []string `json:"agents,omitempty"`
	Skills     []string `json:"skills,omitempty"`
}

type PjConfig struct {
	PreferredAgents        []string      `json:"preferredAgents,omitempty"`
	PreferredSkills        []string      `json:"preferredSkills,omitempty"`
	DefaultModel           string        `json:"defaultModel,omitempty"`
	DefaultReasoningEffort string        `json:"defaultReasoningEffort,omitempty"`
	DefaultFastMode        bool          `json:"defaultFastMode,omitempty"`
	Restricted             *PjRestricted `json:"restricted,omitempty"`
	CompletionTemplates    []PjTemplate  `json:"completionTemplates,omitempty"`
	UpdatedAt              string        `json:"updatedAt,omitempty"`
}

type PjCardResult struct {
	Card   *PjCard   `json:"card"`
	Config *PjConfig `json:"config"`
}

func pjWS(id string) string { return "/api/workspaces/" + url.PathEscape(id) }

func (c *Client) PjProjectCard(ctx context.Context, wsID string) (PjCardResult, error) {
	var out PjCardResult
	err := c.do(ctx, http.MethodGet, pjWS(wsID)+"/project-card", nil, &out)
	return out, err
}

func (c *Client) PjSaveProjectCard(ctx context.Context, wsID, brief, focus string, resume []PjResume) error {
	if resume == nil {
		resume = []PjResume{}
	}
	return c.do(ctx, http.MethodPut, pjWS(wsID)+"/project-card", map[string]any{"brief": brief, "focus": focus, "resume": resume}, nil)
}

func (c *Client) PjDraftProjectCard(ctx context.Context, wsID, hint string, fromConsult bool) error {
	return c.pjSlow(150*time.Second).do(ctx, http.MethodPost, pjWS(wsID)+"/project-card/draft", map[string]any{"hint": hint, "fromConsult": fromConsult}, nil)
}

func (c *Client) PjResolveProposal(ctx context.Context, wsID string, accept bool) error {
	return c.do(ctx, http.MethodPost, pjWS(wsID)+"/project-card/resolve-proposal", map[string]any{"accept": accept}, nil)
}

func (c *Client) PjSaveProjectConfig(ctx context.Context, wsID string, cfg PjConfig) error {
	return c.do(ctx, http.MethodPut, pjWS(wsID)+"/project-config", cfg, nil)
}

type PjConsultMessage struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	Content string `json:"content"`
	At      string `json:"at"`
	Model   string `json:"model,omitempty"`
}

type PjConsultSummary struct {
	Text      string `json:"text"`
	ThroughID string `json:"throughId"`
	Count     int    `json:"count"`
	At        string `json:"at"`
}

type PjTranscript struct {
	Version  int                `json:"version"`
	Messages []PjConsultMessage `json:"messages"`
	Summary  *PjConsultSummary  `json:"summary,omitempty"`
}

type PjOption struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
	Hint  string `json:"hint,omitempty"`
}

func (c *Client) PjConsult(ctx context.Context, wsID string) (PjTranscript, string, error) {
	var out struct {
		Transcript PjTranscript `json:"transcript"`
		File       string       `json:"file"`
	}
	err := c.do(ctx, http.MethodGet, pjWS(wsID)+"/project-card/consult", nil, &out)
	return out.Transcript, out.File, err
}

// PjAskConsult posts a ProjectConsultAsk ({question, model, draft, options}).
func (c *Client) PjAskConsult(ctx context.Context, wsID string, ask map[string]any) (PjTranscript, error) {
	var out struct {
		Transcript PjTranscript `json:"transcript"`
	}
	err := c.pjSlow(150*time.Second).do(ctx, http.MethodPost, pjWS(wsID)+"/project-card/consult", ask, &out)
	return out.Transcript, err
}

func (c *Client) PjClearConsult(ctx context.Context, wsID string) (PjTranscript, error) {
	var out struct {
		Transcript PjTranscript `json:"transcript"`
	}
	err := c.do(ctx, http.MethodDelete, pjWS(wsID)+"/project-card/consult", nil, &out)
	return out.Transcript, err
}

type PjTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// PjToolCatalog is GET /api/tools/list.
func (c *Client) PjToolCatalog(ctx context.Context) ([]PjTool, error) {
	var out struct {
		Tools []PjTool `json:"tools"`
	}
	err := c.do(ctx, http.MethodGet, "/api/tools/list", nil, &out)
	return out.Tools, err
}

type PjInstalledApp struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (c *Client) PjInstalledApps(ctx context.Context) (bool, []PjInstalledApp, error) {
	var out struct {
		Supported bool             `json:"supported"`
		Apps      []PjInstalledApp `json:"apps"`
	}
	err := c.pjSlow(30*time.Second).do(ctx, http.MethodGet, "/api/system/installed-apps", nil, &out)
	return out.Supported, out.Apps, err
}

// PjAppIconURL is the 64px PNG of an installed app.
func (c *Client) PjAppIconURL(path string) string {
	return c.Base + "/api/system/installed-apps/icon?path=" + url.QueryEscape(path)
}

// PjFetchBytes GETs an absolute URL (an app icon) and returns its body.
func (c *Client) PjFetchBytes(ctx context.Context, u string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Own(u), nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", &Error{Status: resp.StatusCode, Message: resp.Status}
	}
	b, err := io.ReadAll(resp.Body)
	return b, resp.Header.Get("Content-Type"), err
}

func (c *Client) PjSiteIcon(ctx context.Context, site string) (string, error) {
	var out struct {
		DataURL string `json:"dataUrl"`
	}
	err := c.pjSlow(30*time.Second).do(ctx, http.MethodGet, "/api/system/site-icon?url="+url.QueryEscape(site), nil, &out)
	return out.DataURL, err
}

// ---- Time clues ----

type PjClueTeam struct {
	ThreadID     string `json:"threadId"`
	SlotID       string `json:"slotId"`
	ChannelTitle string `json:"channelTitle"`
	Author       string `json:"author"`
}

type PjClue struct {
	ID             string      `json:"id"`
	ThreadID       string      `json:"threadId"`
	ThreadTitle    string      `json:"threadTitle"`
	SourceURI      string      `json:"sourceUri"`
	ThreadURI      string      `json:"threadUri"`
	OriginalSentAt string      `json:"originalSentAt"`
	Seen           bool        `json:"seen"`
	Team           *PjClueTeam `json:"team,omitempty"`
	Expression     string      `json:"expression"`
	Quote          string      `json:"quote"`
	Offset         int         `json:"offset"`
	Date           *string     `json:"date"`
	EndDate        *string     `json:"endDate"`
	Time           *string     `json:"time"`
}

type PjScheduled struct {
	ID          string  `json:"id"`
	JobID       string  `json:"jobId"`
	URI         string  `json:"uri"`
	Name        string  `json:"name"`
	DueAt       string  `json:"dueAt"`
	Date        string  `json:"date"`
	Time        string  `json:"time"`
	Fired       bool    `json:"fired"`
	ThreadID    *string `json:"threadId"`
	ThreadTitle *string `json:"threadTitle"`
	ThreadURI   *string `json:"threadUri"`
}

type PjClueResult struct {
	Clues      []PjClue      `json:"clues"`
	Scheduled  []PjScheduled `json:"scheduled"`
	Unread     int           `json:"unread"`
	HasMore    bool          `json:"hasMore"`
	NextOffset *int          `json:"nextOffset"`
	Coverage   string        `json:"coverage"`
}

func (c *Client) PjTimeClues(ctx context.Context, rangeID, threadID string, offset int) (PjClueResult, error) {
	q := url.Values{"rangeId": {rangeID}, "offset": {strconv.Itoa(offset)}}
	if threadID != "" {
		q.Set("threadId", threadID)
	}
	var out PjClueResult
	err := c.do(ctx, http.MethodGet, "/api/refs/time-clues?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) PjTimeClueDays(ctx context.Context, rangeID string) (clue, cron []string, err error) {
	var out struct {
		ClueDays []string `json:"clueDays"`
		CronDays []string `json:"cronDays"`
	}
	err = c.do(ctx, http.MethodGet, "/api/refs/time-clues/days?"+url.Values{"rangeId": {rangeID}}.Encode(), nil, &out)
	return out.ClueDays, out.CronDays, err
}

func (c *Client) PjMarkCluesSeen(ctx context.Context, rangeID string, ids []string) error {
	return c.do(ctx, http.MethodPost, "/api/refs/time-clues/seen", map[string]any{"rangeId": rangeID, "ids": ids}, nil)
}

func (c *Client) PjIgnoreClue(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/api/refs/time-clues/ignore", map[string]any{"id": id}, nil)
}

// ---- Backlinks, relations, links ----

type PjBacklink struct {
	FromURI     string `json:"fromUri"`
	ThreadID    string `json:"threadId"`
	ThreadTitle string `json:"threadTitle"`
	MessageID   string `json:"messageId"`
	SlotID      string `json:"slotId"`
	Role        string `json:"role"`
	Excerpt     string `json:"excerpt"`
	CreatedAt   string `json:"createdAt"`
}

type PjRelated struct {
	URI       string  `json:"uri"`
	Kind      string  `json:"kind"`
	Title     string  `json:"title"`
	Exists    bool    `json:"exists"`
	Source    string  `json:"source"`
	Direction string  `json:"direction"`
	Label     *string `json:"label"`
}

func (c *Client) PjBacklinks(ctx context.Context, uri string, limit int) ([]PjBacklink, error) {
	var out struct {
		Backlinks []PjBacklink `json:"backlinks"`
	}
	err := c.do(ctx, http.MethodGet, "/api/refs/backlinks?uri="+url.QueryEscape(uri)+"&limit="+strconv.Itoa(limit), nil, &out)
	return out.Backlinks, err
}

func (c *Client) PjRelatedRefs(ctx context.Context, uri string) ([]PjRelated, error) {
	var out struct {
		Related []PjRelated `json:"related"`
	}
	err := c.do(ctx, http.MethodGet, "/api/refs/related?uri="+url.QueryEscape(uri), nil, &out)
	return out.Related, err
}

func (c *Client) PjLinkRefs(ctx context.Context, fromURI, toURI string) error {
	return c.do(ctx, http.MethodPost, "/api/refs/link", map[string]any{"fromUri": fromURI, "toUri": toURI, "label": nil}, nil)
}

// PjOpenRef asks the server to open a reference (POST /api/refs/open).
func (c *Client) PjOpenRef(ctx context.Context, uri, threadID string) error {
	var t any
	if threadID != "" {
		t = threadID
	}
	return c.do(ctx, http.MethodPost, "/api/refs/open", map[string]any{"uri": uri, "threadId": t}, nil)
}

// ---- Snippets ----

type PjSnippet struct {
	URI             string `json:"uri"`
	ID              string `json:"id"`
	Title           string `json:"title"`
	SummaryIncluded bool   `json:"summaryIncluded"`
	TurnCount       int    `json:"turnCount"`
}

func (c *Client) PjSnippetFromTurns(ctx context.Context, threadID string, anchors []string, title string, aiSummary bool) (PjSnippet, error) {
	var t any
	if title != "" {
		t = title
	}
	var out PjSnippet
	err := c.pjSlow(2*time.Minute).do(ctx, http.MethodPost, "/api/refs/snippets/from-turns", map[string]any{
		"threadId": threadID, "anchorMessageIds": anchors, "title": t, "aiTitle": title == "", "aiSummary": aiSummary,
	}, &out)
	return out, err
}

// ---- Scratch references ----

type PjScratchPayload struct {
	Text      string `json:"text,omitempty"`
	URL       string `json:"url,omitempty"`
	Title     string `json:"title,omitempty"`
	FileURI   string `json:"fileUri,omitempty"`
	Path      string `json:"path,omitempty"`
	Filename  string `json:"filename,omitempty"`
	MediaType string `json:"mediaType,omitempty"`
}

type PjScratch struct {
	ID          string           `json:"id"`
	URI         string           `json:"uri"`
	Kind        string           `json:"kind"`
	Label       string           `json:"label"`
	Payload     PjScratchPayload `json:"payload"`
	ThreadID    *string          `json:"threadId"`
	WorkspaceID *string          `json:"workspaceId"`
	CreatedAt   string           `json:"createdAt"`
	ExpiresAt   *string          `json:"expiresAt"`
	ExpiredAt   *string          `json:"expiredAt"`
	PromotedURI *string          `json:"promotedUri"`
	CitedAt     *string          `json:"citedAt"`
}

func (c *Client) PjListScratch(ctx context.Context) ([]PjScratch, error) {
	var out struct {
		Items []PjScratch `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/api/refs/scratch", nil, &out)
	return out.Items, err
}

func (c *Client) PjCreateScratch(ctx context.Context, kind, label string, payload PjScratchPayload, threadID, workspaceID string) (PjScratch, error) {
	body := map[string]any{"kind": kind, "payload": payload}
	if label != "" {
		body["label"] = label
	}
	if threadID != "" {
		body["threadId"] = threadID
	}
	if workspaceID != "" {
		body["workspaceId"] = workspaceID
	}
	var out PjScratch
	err := c.do(ctx, http.MethodPost, "/api/refs/scratch", body, &out)
	return out, err
}

func (c *Client) PjDeleteScratch(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/refs/scratch/"+url.PathEscape(id), nil, nil)
}

func (c *Client) PjPromoteScratch(ctx context.Context, id, threadID string) (uri, label string, err error) {
	var t any
	if threadID != "" {
		t = threadID
	}
	var out struct {
		URI   string `json:"uri"`
		Label string `json:"label"`
	}
	err = c.do(ctx, http.MethodPost, "/api/refs/scratch/"+url.PathEscape(id)+"/promote", map[string]any{"threadId": t}, &out)
	return out.URI, out.Label, err
}

// ---- Crystallization ----

type PjCrystal struct {
	ID        string  `json:"id"`
	Origin    string  `json:"origin"`
	Stage     string  `json:"stage"`
	Name      string  `json:"name"`
	Type      *string `json:"type"`
	Dormant   int     `json:"dormant"`
	Slot      *int    `json:"slot"`
	Notified  int     `json:"notified"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
	FormalAt  *string `json:"formal_at"`
}

type PjCrystalOverview struct {
	ContourCount int         `json:"contourCount"`
	Slots        []PjCrystal `json:"slots"`
	SlotCapacity int         `json:"slotCapacity"`
	Backpack     []PjCrystal `json:"backpack"`
	Formal       []PjCrystal `json:"formal"`
	Dismissed    []PjCrystal `json:"dismissed"`
	Types        []string    `json:"types"`
}

type PjChecklistEntry struct {
	Value    string   `json:"value"`
	Sources  []string `json:"sources"`
	Conflict bool     `json:"conflict,omitempty"`
}

type PjCrystalRelation struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Stage  string `json:"stage"`
	Origin string `json:"origin"`
	Shared int    `json:"shared"`
}

type PjCrystalMaterial struct {
	ID        int            `json:"id"`
	Kind      string         `json:"kind"`
	Ref       map[string]any `json:"ref"`
	Source    string         `json:"source"`
	CreatedAt string         `json:"created_at"`
	Preview   string         `json:"preview,omitempty"` // a turn's message text
}

type PjCrystalDetail struct {
	PjCrystal
	Related       []PjCrystalRelation         `json:"related"`
	Checklist     map[string]PjChecklistEntry `json:"checklist"`
	ChecklistSpec []string                    `json:"checklistSpec"`
	Materials     []PjCrystalMaterial         `json:"materials"`
	Validation    *struct {
		Ready      bool     `json:"ready"`
		Missing    []string `json:"missing"`
		Conflicted []string `json:"conflicted"`
	} `json:"validation"`
	TermStats *struct {
		Count   int `json:"count"`
		Turns   int `json:"turns"`
		Threads int `json:"threads"`
		Days    int `json:"days"`
	} `json:"termStats"`
}

func pjCr(id string) string { return "/api/crystal/" + url.PathEscape(id) }

func (c *Client) PjCrystalOverview(ctx context.Context) (PjCrystalOverview, error) {
	var out PjCrystalOverview
	err := c.do(ctx, http.MethodGet, "/api/crystal/overview", nil, &out)
	return out, err
}

func (c *Client) PjCrystal(ctx context.Context, id string) (PjCrystalDetail, error) {
	var out PjCrystalDetail
	err := c.do(ctx, http.MethodGet, pjCr(id), nil, &out)
	return out, err
}

func (c *Client) PjCreateBundle(ctx context.Context, threadID string, anchors []string, name string) (string, error) {
	body := map[string]any{"threadId": threadID, "anchorIds": anchors}
	if name != "" {
		body["name"] = name
	}
	var out struct {
		ID string `json:"id"`
	}
	err := c.pjDoCode(ctx, http.MethodPost, "/api/crystal/bundles", body, &out)
	return out.ID, err
}

func (c *Client) PjCreateSeed(ctx context.Context, name, threadID string, bundleIDs []string) error {
	return c.pjDoCode(ctx, http.MethodPost, "/api/crystal/seeds", map[string]any{"name": name, "threadId": threadID, "bundleIds": bundleIDs}, nil)
}

// PjSetSlot moves a crystal into slot (nil = back to the backpack).
func (c *Client) PjSetSlot(ctx context.Context, id string, slot *int) error {
	return c.pjDoCode(ctx, http.MethodPost, pjCr(id)+"/slot", map[string]any{"slot": slot}, nil)
}

func (c *Client) PjSetCrystalType(ctx context.Context, id, typ string) error {
	return c.do(ctx, http.MethodPost, pjCr(id)+"/type", map[string]any{"type": typ}, nil)
}

func (c *Client) PjEditChecklist(ctx context.Context, id, field string, e PjChecklistEntry) error {
	return c.do(ctx, http.MethodPut, pjCr(id)+"/checklist", map[string]any{"field": field, "value": e.Value, "sources": e.Sources, "conflict": e.Conflict}, nil)
}

// PjPrefillCrystal returns the fields the clerk filled.
func (c *Client) PjPrefillCrystal(ctx context.Context, id string) ([]string, error) {
	var out struct {
		Filled []string `json:"filled"`
	}
	err := c.pjSlow(2*time.Minute).do(ctx, http.MethodPost, pjCr(id)+"/prefill", nil, &out)
	return out.Filled, err
}

func (c *Client) PjRemoveMaterial(ctx context.Context, id string, mid int) error {
	return c.do(ctx, http.MethodDelete, pjCr(id)+"/material/"+strconv.Itoa(mid), nil, nil)
}

func (c *Client) PjConfirmCrystal(ctx context.Context, id, name string) error {
	return c.do(ctx, http.MethodPost, pjCr(id)+"/confirm", map[string]any{"name": name}, nil)
}

func (c *Client) PjCancelCrystal(ctx context.Context, id string, keepObserving bool) error {
	return c.do(ctx, http.MethodPost, pjCr(id)+"/cancel", map[string]any{"keepObserving": keepObserving}, nil)
}

func (c *Client) PjDismissCrystal(ctx context.Context, id string, dismissed bool) error {
	return c.do(ctx, http.MethodPost, pjCr(id)+"/dismiss", map[string]any{"dismissed": dismissed}, nil)
}
