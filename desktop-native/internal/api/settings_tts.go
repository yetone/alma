package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// The on-device "Read Aloud" endpoints (ttsSpeechApiClient.ts).

// TTSModelStatus is GET /api/tts/speech/model-status.
// Zh/En: a voice can read that language (the active MLX engine, or the
// sherpa model on disk); Available: an MLX engine is active or sherpa runs.
type TTSModelStatus struct {
	Zh        bool   `json:"zh"`
	En        bool   `json:"en"`
	Available bool   `json:"available"`
	Engine    string `json:"engine,omitempty"`
}

// TTSEvent is one /api/tts/speech/events SSE message.
type TTSEvent struct {
	Type        string  `json:"type"`
	Lang        string  `json:"lang"`
	FileName    string  `json:"fileName,omitempty"`
	Downloaded  float64 `json:"downloaded,omitempty"`
	Total       float64 `json:"total,omitempty"`
	BytesPerSec float64 `json:"bytesPerSec,omitempty"`
	Message     string  `json:"message,omitempty"`
	// gc1: an engine-* event (engine-progress/-ready/-error/-cancelled)
	// carries the engine id, and progress its install phase.
	Engine string `json:"engine,omitempty"`
	Phase  string `json:"phase,omitempty"`
}

func (c *Client) TTSModelStatus(ctx context.Context) (TTSModelStatus, error) {
	var s TTSModelStatus
	err := c.do(ctx, "GET", "/api/tts/speech/model-status", nil, &s)
	return s, err
}

// TTSEnsureModel force-downloads and loads a voice ("zh" or "en").
func (c *Client) TTSEnsureModel(ctx context.Context, lang string) error {
	return c.do(ctx, "POST", "/api/tts/speech/ensure-model", map[string]string{"lang": lang}, nil)
}

func (c *Client) TTSCancelModel(ctx context.Context, lang string) error {
	return c.do(ctx, "POST", "/api/tts/speech/cancel-model", map[string]string{"lang": lang}, nil)
}

func (c *Client) TTSDeleteModel(ctx context.Context, lang string) error {
	return c.do(ctx, "POST", "/api/tts/speech/delete-model", map[string]string{"lang": lang}, nil)
}

// TTSSplit cleans text and splits it into sentence-sized chunks.
func (c *Client) TTSSplit(ctx context.Context, text string) ([]string, error) {
	var out struct {
		Sentences []string `json:"sentences"`
	}
	err := c.do(ctx, "POST", "/api/tts/speech/split", map[string]string{"text": text}, &out)
	return out.Sentences, err
}

// TTSSynthesize returns one chunk as a base64-encoded WAV. context, when
// set, is the whole text the chunk is part of: a cloud voice derives its
// speaking style from it (electron/speech/style.ts).
func (c *Client) TTSSynthesize(ctx context.Context, text, context string) (string, error) {
	var out struct {
		Audio string `json:"audio"`
	}
	body := map[string]string{"text": text}
	if context != "" {
		body["context"] = context
	}
	err := c.do(ctx, "POST", "/api/tts/speech/synthesize", body, &out)
	return out.Audio, err
}

// TTSEvents streams the model download/ready/error events until ctx ends
// or the connection drops (an EventSource without the reconnect).
func (c *Client) TTSEvents(ctx context.Context, fn func(TTSEvent)) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.Base+"/api/tts/speech/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := (&http.Client{Transport: c.HTTP.Transport}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return &Error{Status: resp.StatusCode, Message: resp.Status}
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if data.Len() > 0 {
				var ev TTSEvent
				if json.Unmarshal([]byte(data.String()), &ev) == nil {
					fn(ev)
				}
				data.Reset()
			}
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	return sc.Err()
}
