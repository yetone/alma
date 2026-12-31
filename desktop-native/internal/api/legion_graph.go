package api

import (
	"context"
	"net/http"
	"net/url"
)

// LegionGraph belongs to a squad. Node IDs stay stable as their titles,
// members and positions change. The operation takes its own copy at deploy.
type LegionGraph struct {
	Nodes []LegionGraphNode `json:"nodes"`
	Edges []LegionGraphEdge `json:"edges"`
}

type LegionGraphNode struct {
	ID          string  `json:"id"`
	UnitID      string  `json:"unitId"`
	Title       string  `json:"title"`
	Task        string  `json:"task,omitempty"`
	Deliverable string  `json:"deliverable,omitempty"`
	Agent       string  `json:"agent,omitempty"`
	Swarm       bool    `json:"swarm,omitempty"`
	X           float32 `json:"x"`
	Y           float32 `json:"y"`
}

type LegionGraphEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type LegionGraphView struct {
	Squad     string       `json:"squad"`
	Formation string       `json:"formation"`
	Graph     *LegionGraph `json:"graph"`
	UpdatedAt int64        `json:"updatedAt"`
}

func (c *Client) LegionGraph(ctx context.Context, squad string) (*LegionGraphView, error) {
	var out LegionGraphView
	path := "/api/legion/graph?" + url.Values{"squad": {squad}}.Encode()
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LegionSetGraph checks the version the editor opened, so another client's
// newer formation is never silently overwritten.
func (c *Client) LegionSetGraph(ctx context.Context, squad string, graph LegionGraph, updatedAt int64) (*LegionGraphView, error) {
	body := map[string]any{"squad": squad, "graph": graph}
	if updatedAt > 0 {
		body["updatedAt"] = updatedAt
	}
	var out LegionGraphView
	if err := c.do(ctx, http.MethodPost, "/api/legion/graph/set", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
