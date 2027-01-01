package api

import "encoding/json"

// LegionGraphRun is an operation's own formation. A later change to the
// squad must not change the dependencies, assignments or results shown here.
type LegionGraphRun struct {
	Nodes []LegionGraphRunNode `json:"nodes"`
	Edges []LegionGraphEdge    `json:"edges"`
}

type LegionGraphRunNode struct {
	LegionGraphNode
	Callsign   string          `json:"callsign"`
	Model      string          `json:"model,omitempty"`
	Ref        string          `json:"ref,omitempty"`
	State      string          `json:"state"` // blocked, ready, starting, running, review, approved, failed
	Attempt    int             `json:"attempt"`
	Result     json.RawMessage `json:"result,omitempty"` // text or a structured handoff
	LastResult json.RawMessage `json:"lastResult,omitempty"`
	Why        string          `json:"why,omitempty"`
}
