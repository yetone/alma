package activity

import (
	"context"
	"errors"
	"math"
	"net/http"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// SemanticRun is the recorder's embedding model in Go (G266).
type SemanticRun struct {
	// Embed is the query's vector.
	Embed func(ctx context.Context, text string) ([]float32, error)
	// Drain is ActivityEmbedder.drain(): passes until one embeds nothing.
	// ErrEmbedModel: the model did not load.
	Drain func(ctx context.Context) error
}

// semantic is GET search/semantic: the frames nearest the trimmed query,
// best first, over the newest 5000 embedded ones, after the frames still
// waiting for a vector are embedded. A query Go cannot run (the model is
// Node's, did not load, or a row this port does not reproduce) is Node's.
func (s *Service) semantic(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, err := parseQuery(r)
	if err != nil {
		return err
	}
	text, _ := q.get("q")
	text = jsonx.TrimJS(text)
	var run *SemanticRun
	if text != "" {
		if s.SemanticGo == nil {
			return errDefer
		}
		if run = s.SemanticGo(); run == nil || run.Embed == nil || run.Drain == nil {
			return errDefer
		}
	}
	if _, err := s.state(r, true); err != nil {
		return err
	}
	results := []any{}
	if text != "" {
		limit, ok := q.intArg("limit", "20")
		if !ok && !math.IsNaN(limit) {
			return errDefer
		}
		db, err := s.db()
		if err != nil {
			return err
		}
		if err := run.Drain(r.Context()); err != nil {
			return errDefer
		}
		matches, err := relSearch(r.Context(), db, text, limit, math.Inf(-1), run.Embed, nil)
		if errors.Is(err, errArrayLen) {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		if err != nil {
			return errDefer
		}
		for _, m := range matches {
			o, ok := semanticRow(m)
			if !ok {
				return errDefer
			}
			results = append(results, o)
		}
	}
	o := jsonx.NewObject()
	o.Set("results", results)
	httpx.JSON(w, r, http.StatusOK, o)
	return nil
}

// semanticRow is the route's map of one match: text ?? "" as rowToOcrFrame
// reads it, snapshot_id as stored.
func semanticRow(m relMatch) (*jsonx.Object, bool) {
	var text string
	switch t := m.text.(type) {
	case nil:
	case string:
		text = t
	default:
		return nil, false
	}
	if !utf8.ValidString(text) || !utf8.ValidString(m.id) || !utf8.ValidString(m.sessionID) {
		return nil, false
	}
	switch v := m.snapshotID.(type) {
	case nil:
	case string:
		if !utf8.ValidString(v) {
			return nil, false
		}
	default:
		return nil, false
	}
	o := jsonx.NewObject()
	o.Set("id", m.id)
	o.Set("sessionId", m.sessionID)
	o.Set("snapshotId", m.snapshotID)
	o.Set("text", text)
	o.Set("score", m.score)
	o.Set("createdAt", m.createdAt)
	return o, true
}
