package api

import (
	"context"
	"time"
)

// MsgSnippet is the snippet reference POST /api/refs/snippets made.
type MsgSnippet struct {
	ID    string `json:"id"`
	URI   string `json:"uri"`
	Title string `json:"title"`
}

// MsgCreateSnippet saves selected message text as a snippet reference
// (createSnippetReference): title empty sends null.
func (c *Client) MsgCreateSnippet(ctx context.Context, threadID, messageID, text, title string) (MsgSnippet, error) {
	body := map[string]any{"threadId": threadID, "messageId": messageID, "text": text, "title": nil}
	if title != "" {
		body["title"] = title
	}
	if messageID == "" {
		body["messageId"] = nil // w5: messageId null, as the @ page sends it
	}
	var out MsgSnippet
	err := c.do(ctx, "POST", "/api/refs/snippets", body, &out)
	return out, err
}

// MsgTranslateSegments is translateSegments: POST /api/refs/translate
// renders each segment in the target language, a name as "Japanese", in
// one call of up to a minute.
func (c *Client) MsgTranslateSegments(ctx context.Context, segments []string, target string) ([]string, error) {
	tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var out struct {
		Translations []string `json:"translations"`
	}
	if err := c.do(tctx, "POST", "/api/refs/translate", map[string]any{"segments": segments, "target": target}, &out); err != nil {
		return nil, err
	}
	return out.Translations, nil
}

// LiveTranslation is what POST /api/translate/live answers: one entry per
// segment, nil where it could not be had; Skipped marks the segments not to
// translate (already in the target, not in the source, or only code), which
// have no translation and are not asked for again. Hits is how many came
// from the server's cache.
type LiveTranslation struct {
	Translations []*string `json:"translations"`
	Skipped      []bool    `json:"skipped"`
	Hits         int       `json:"hits"`
	Model        string    `json:"model"`
}

// LiveTranslateOpts controls an optional per-call translation request.
type LiveTranslateOpts struct {
	Source string
	Target string
	Model  string
	Fresh  bool
	Force  bool
}

// LiveTranslate translates finished blocks of an agent's reply from source
// ("auto" or a language code) into target, from the server's cache when it
// has them. Empty source or target is the server's setting.
func (c *Client) LiveTranslate(ctx context.Context, segments []string, source, target string) (LiveTranslation, error) {
	return c.LiveTranslateWithOpts(ctx, segments, LiveTranslateOpts{Source: source, Target: target})
}

// LiveTranslateWithOpts translates segments via POST /api/translate/live with
// optional per-request model override, cache bypass (fresh), and skip override (force).
func (c *Client) LiveTranslateWithOpts(ctx context.Context, segments []string, opts LiveTranslateOpts) (LiveTranslation, error) {
	var out LiveTranslation
	body := map[string]any{"segments": segments}
	if opts.Source != "" {
		body["source"] = opts.Source
	}
	if opts.Target != "" {
		body["target"] = opts.Target
	}
	if opts.Model != "" {
		body["model"] = opts.Model
	}
	if opts.Fresh {
		body["fresh"] = true
	}
	if opts.Force {
		body["force"] = true
	}
	err := c.do(ctx, "POST", "/api/translate/live", body, &out)
	return out, err
}

// LiveTranslateModel is the model live translation uses and where it comes
// from: "liveTranslation" (its own setting), "toolModel", "toolModelAuto"
// (the tool model Alma picked), or "" with none. Label is "Provider:model".
type LiveTranslateModel struct {
	Model string `json:"model"`
	From  string `json:"from"`
	Label string `json:"label"`
}

// LiveTranslateModelInfo asks which model live translation uses.
func (c *Client) LiveTranslateModelInfo(ctx context.Context) (LiveTranslateModel, error) {
	var out LiveTranslateModel
	err := c.do(ctx, "GET", "/api/translate/live/model", nil, &out)
	return out, err
}
