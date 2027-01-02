package nodebridge

import (
	"context"
	"fmt"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/llmsession"
)

// The crystal extractor's questions to Node (POST /__alma_go/crystal,
// go-bridge(crystal) in electron/server.ts, B21).

// CrystalTurn is one unprocessed user row of a thread, in thread order.
// Text and Day come only with the rows the run reads (the last three):
// Text is uiMessageText(row.message) (empty when it has none), Day
// String(row.timestamp ?? new Date().toISOString()).slice(0, 10).
type CrystalTurn struct {
	ID   string
	Read bool
	Text string
	Day  string
}

// CrystalTurns answers op 'turns'; Found is false when the thread is gone.
type CrystalTurns struct {
	Found bool
	Rows  []CrystalTurn
}

func (c *Client) crystal(ctx context.Context, timeout time.Duration, body *jsonx.Object) (*jsonx.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	v, err := c.callWith(ctx, turnHTTP, "/__alma_go/crystal", body)
	if err != nil {
		return nil, err
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return nil, fmt.Errorf("nodebridge: crystal %v: bad answer", body.Val("op"))
	}
	return o, nil
}

// CrystalTurns is op 'turns': the thread's user rows crystal_processed_anchors
// does not list yet (Node reads the thread through getThreadWithMessages).
func (c *Client) CrystalTurns(ctx context.Context, threadID string) (*CrystalTurns, error) {
	body := jsonx.NewObject()
	body.Set("op", "turns")
	body.Set("threadId", threadID)
	o, err := c.crystal(ctx, 30*time.Second, body)
	if err != nil {
		return nil, err
	}
	out := &CrystalTurns{Found: o.Val("found") == true}
	rows, _ := o.Val("rows").([]any)
	for _, r := range rows {
		ro, ok := jsonx.AsObject(r)
		if !ok {
			return nil, fmt.Errorf("nodebridge: crystal turns: bad row")
		}
		id, ok := ro.Val("id").(string)
		if !ok {
			return nil, fmt.Errorf("nodebridge: crystal turns: bad row")
		}
		t := CrystalTurn{ID: id}
		if ro.Has("text") {
			t.Read = true
			t.Text, _ = ro.Val("text").(string)
			t.Day, _ = ro.Val("day").(string)
		}
		out.Rows = append(out.Rows, t)
	}
	return out, nil
}

// CrystalSmallText is op 'small-text': crystalSmallText(system, prompt),
// the tool model's generateText with its 60 s timeout. ok is false for
// Node's null (no tool model, or the call failed).
func (c *Client) CrystalSmallText(ctx context.Context, system, prompt string) (string, bool, error) {
	body := jsonx.NewObject()
	body.Set("op", "small-text")
	body.Set("system", system)
	body.Set("prompt", prompt)
	if id := llmsession.From(ctx); id != "" {
		body.Set("threadId", id) // Node runs the call in this chat's llm-session (goCallSession)
	}
	o, err := c.crystal(ctx, 75*time.Second, body)
	if err != nil {
		return "", false, err
	}
	t, ok := o.Val("text").(string)
	return t, ok, nil
}

// CrystalEmbedLocal is op 'embed-local': when the local embedding model is
// already loaded (localEmbeddingService.isReady()), generateEmbedding for
// each text in order. ready false: not loaded, nothing was embedded. A
// nil vector is a text whose generateEmbedding threw.
func (c *Client) CrystalEmbedLocal(ctx context.Context, texts []string) ([][]float64, bool, error) {
	return c.CrystalEmbedLocalGo(ctx, texts, false)
}

// CrystalEmbedLocalGo is CrystalEmbedLocal when goReady says whether Go has
// a local model loaded (localembed.Runner.Ready): the memory's local model
// runs in Go now, where it used to keep Node's loaded, so Node counts it
// as its own for the "never force a load" check.
func (c *Client) CrystalEmbedLocalGo(ctx context.Context, texts []string, goReady bool) ([][]float64, bool, error) {
	vectors, ready, _, err := c.crystalEmbedLocal(ctx, texts, goReady, "")
	return vectors, ready, err
}

// CrystalEmbedResident embeds with Node's resident model, or with required
// when it is still resident there, and returns the model Node used.
func (c *Client) CrystalEmbedResident(ctx context.Context, texts []string, required string) ([][]float64, bool, string, error) {
	return c.crystalEmbedLocal(ctx, texts, false, required)
}

func (c *Client) crystalEmbedLocal(ctx context.Context, texts []string, goReady bool, required string) ([][]float64, bool, string, error) {
	body := jsonx.NewObject()
	body.Set("op", "embed-local")
	if required != "" {
		body.Set("model", required)
	}
	if goReady {
		body.Set("goReady", true)
	}
	list := make([]any, len(texts))
	for i, t := range texts {
		list[i] = t
	}
	body.Set("texts", list)
	o, err := c.crystal(ctx, 60*time.Second, body)
	if err != nil {
		return nil, false, "", err
	}
	if o.Val("ready") != true {
		return nil, false, "", nil
	}
	vs, _ := o.Val("vectors").([]any)
	if len(vs) != len(texts) {
		return nil, false, "", fmt.Errorf("nodebridge: crystal embed-local: %d vectors for %d texts", len(vs), len(texts))
	}
	out := make([][]float64, len(vs))
	for i, v := range vs {
		a, ok := v.([]any)
		if !ok {
			continue // generateEmbedding threw for this one
		}
		vec := make([]float64, len(a))
		for j, x := range a {
			f, ok := x.(float64)
			if !ok {
				return nil, false, "", fmt.Errorf("nodebridge: crystal embed-local: bad vector")
			}
			vec[j] = f
		}
		out[i] = vec
	}
	model, _ := o.Val("model").(string)
	return out, true, model, nil
}

// BriefRow is one user or assistant row of a thread as the brief pipeline
// reads it: its role and uiMessageText.
type BriefRow struct {
	Role, Text string
}

// BriefMaterial is op 'brief-material' (B85): the thread's user and
// assistant rows, in order, read through getThreadWithMessages. found is
// false when there is no such thread.
func (c *Client) BriefMaterial(ctx context.Context, threadID string) ([]BriefRow, bool, error) {
	body := jsonx.NewObject()
	body.Set("op", "brief-material")
	body.Set("threadId", threadID)
	o, err := c.crystal(ctx, 30*time.Second, body)
	if err != nil {
		return nil, false, err
	}
	if o.Val("found") != true {
		return nil, false, nil
	}
	rows, _ := o.Val("rows").([]any)
	out := make([]BriefRow, 0, len(rows))
	for _, r := range rows {
		ro, ok := jsonx.AsObject(r)
		if !ok {
			return nil, false, fmt.Errorf("nodebridge: brief-material: bad row")
		}
		role, ok1 := ro.Val("role").(string)
		text, ok2 := ro.Val("text").(string)
		if !ok1 || !ok2 {
			return nil, false, fmt.Errorf("nodebridge: brief-material: bad row")
		}
		out = append(out, BriefRow{Role: role, Text: text})
	}
	return out, true, nil
}
