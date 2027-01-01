package api

// The inbox (docs/inbox.md): every chat that waits for the user's answer or
// has something to read, one row a chat.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Inbox is GET /api/inbox, and what every write answers with.
type Inbox struct {
	Rev    float64     `json:"rev"`
	Decide int         `json:"decide"`
	Review int         `json:"review"`
	Later  int         `json:"later"`
	Items  []InboxItem `json:"items"`
	// Read are the rows that were dealt with in the last week, the newest
	// first. A server from before it sends none.
	Read []InboxItem `json:"read"`
	// Core is the computer's name in the rows of others (InboxOpen.Mesh),
	// empty while its coding agents aren't running.
	Core string `json:"core"`
	// Adopt asks for the chats this client keeps as unread, once.
	Adopt bool   `json:"adopt"`
	Error string `json:"error"`
}

// InboxItem is one chat's row.
type InboxItem struct {
	Key    string `json:"key"`
	Group  string `json:"group"`  // decide | review | read
	Source string `json:"source"` // alma | bot | herdr | board
	// Kind is question, approval, screen, expired, legion or run; reply,
	// failed, card or pr.
	Kind    string     `json:"kind"`
	Title   string     `json:"title"`
	Project string     `json:"project"`
	Agent   string     `json:"agent"`
	Preview string     `json:"preview"`
	At      float64    `json:"at"`
	Later   float64    `json:"later"` // hidden until then, Unix ms
	Lead    bool       `json:"lead"`
	Asks    []InboxAsk `json:"asks"`
	Open    InboxOpen  `json:"open"`
	// Card and PR are work that waits for the user, whatever else the row is
	// there for. Seen is such work once looked at: it stays, quietly.
	Card *InboxCard `json:"card"`
	PR   *InboxPR   `json:"pr"`
	Seen bool       `json:"seen"`
	// ReadAt is when a row of Read was dealt with; Back is whether it can be
	// put back.
	ReadAt float64 `json:"readAt"`
	Back   bool    `json:"back"`

	// Host is the remembered computer the row is from, "" for this one, and
	// starts its Key then: two computers may both have a "herdr:t1". Twin is
	// a row that is not shown, of a chat shown from the computer it runs on.
	// Both are the app's own.
	Host string `json:"-"`
	Twin bool   `json:"-"`
}

// Raw is the row's key on its own computer.
func (it *InboxItem) Raw() string {
	if it.Host == "" {
		return it.Key
	}
	return strings.TrimPrefix(it.Key, it.Host+"|")
}

// InboxCard is a board's card an agent has finished.
type InboxCard struct {
	ID      string `json:"id"`
	BoardID string `json:"boardId"`
	Board   string `json:"board"`
	Title   string `json:"title"`
}

// InboxPR is an open pull request and what it needs: fail (its checks
// failed), conflict, changes, review or merge.
type InboxPR struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Need   string `json:"need"`
}

// InboxAsk is one thing a row's chat, or a thread of its lead's, waits for.
type InboxAsk struct {
	ID       string   `json:"id"`
	Ref      string   `json:"ref"`
	From     []string `json:"from"` // the lead's thread it comes from
	At       float64  `json:"at"`
	Expired  bool     `json:"expired"`  // its turn is over: the answer goes as a message
	ReadOnly bool     `json:"readOnly"` // can only be looked at
	Ask      *LeadAsk `json:"ask"`      // nil for a screen that could not be read
	Host     string   `json:"-"`        // its row's
}

// InboxOpen is where a row's chat is.
type InboxOpen struct {
	ThreadID  string `json:"threadId"`
	Pane      string `json:"pane"`
	Tab       string `json:"tab"`
	Workspace string `json:"workspace"`
	// Mesh is the same for one agent chat in the inbox of every computer that
	// shows it: the Core of the one it runs on, "|" and its name there.
	Mesh    string `json:"mesh"`
	BoardID string `json:"boardId"` // a card with no chat of its own
	CardID  string `json:"cardId"`
}

// InboxDetail is what a row's chat was asked and last said.
type InboxDetail struct {
	Key  string  `json:"key"`
	Ref  string  `json:"ref"`
	You  string  `json:"you"`
	Says string  `json:"says"`
	PR   *LeadPR `json:"pr"`
}

// Inbox fetches the inbox.
func (c *Client) Inbox(ctx context.Context) (*Inbox, error) {
	var out Inbox
	if err := c.do(ctx, http.MethodGet, "/api/inbox", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// InboxItem fetches a row's chat, or with ref a thread of its lead's.
func (c *Client) InboxItem(ctx context.Context, key, ref string) (*InboxDetail, error) {
	q := url.Values{"key": {key}}
	if ref != "" {
		q.Set("ref", ref)
	}
	var out InboxDetail
	if err := c.do(ctx, http.MethodGet, "/api/inbox/item?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// InboxAnswer answers what a chat asks; 409 when it asks something else now.
func (c *Client) InboxAnswer(ctx context.Context, ref, ask string, answers []LeadAnswer) (*Inbox, error) {
	return c.inboxPost(ctx, "answer", map[string]any{"ref": ref, "ask": ask, "answers": answers})
}

// InboxDismiss leaves a question without an answer.
func (c *Client) InboxDismiss(ctx context.Context, ref, ask string) (*Inbox, error) {
	return c.inboxPost(ctx, "dismiss", map[string]any{"ref": ref, "ask": ask})
}

// InboxLater puts chats off until a moment (Unix ms), or brings them back
// with 0.
func (c *Client) InboxLater(ctx context.Context, keys []string, until int64) (*Inbox, error) {
	body := map[string]any{"keys": keys, "until": nil}
	if until > 0 {
		body["until"] = until
	}
	return c.inboxPost(ctx, "later", body)
}

// InboxRead marks chats as read up to at (Unix ms, 0 for now), or as unread.
func (c *Client) InboxRead(ctx context.Context, keys []string, unread bool, at int64) (*Inbox, error) {
	body := map[string]any{"keys": keys}
	if unread {
		body["unread"] = true
	}
	if at > 0 {
		body["at"] = at
	}
	return c.inboxPost(ctx, "read", body)
}

// InboxSeen marks chats as looked at: their replies are read, their cards and
// pull requests stay.
func (c *Client) InboxSeen(ctx context.Context, keys []string, at int64) (*Inbox, error) {
	return c.inboxPost(ctx, "read", map[string]any{"keys": keys, "seen": true, "at": at})
}

// InboxCard accepts a board's card (do "done"), or sends it back to its agent
// with what is missing (do "send").
func (c *Client) InboxCard(ctx context.Context, id, do, text string) (*Inbox, error) {
	body := map[string]any{"id": id, "do": do}
	if text != "" {
		body["text"] = text
	}
	return c.inboxPost(ctx, "card", body)
}

// InboxAdopt hands over the chats a client kept as unread before there was
// an inbox.
func (c *Client) InboxAdopt(ctx context.Context, keys []string) (*Inbox, error) {
	return c.inboxPost(ctx, "adopt", map[string]any{"keys": keys})
}

// inboxPost is a write. A refused one answers with the inbox too, so both the
// list and the error come back.
func (c *Client) inboxPost(ctx context.Context, what string, body any) (*Inbox, error) {
	var out Inbox
	raw, status, err := c.inboxDo(ctx, "/api/inbox/"+what, body)
	if err != nil {
		return nil, err
	}
	bad := json.Unmarshal(raw, &out)
	if status/100 == 2 {
		if bad != nil {
			return nil, bad
		}
		return &out, nil
	}
	msg, code := parseAPIError(raw)
	e := &Error{Status: status, Message: msg, Code: code}
	if bad != nil || out.Items == nil {
		return nil, e
	}
	return &out, e
}

func (c *Client) inboxDo(ctx context.Context, path string, body any) ([]byte, int, error) {
	if c == nil {
		return nil, 0, &Error{Message: "not connected"}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+path, strings.NewReader(string(b)))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return raw, resp.StatusCode, err
}
