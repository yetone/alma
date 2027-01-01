package legion

import (
	"encoding/json"
	"os"
	"slices"
)

// graphRollback checkpoints the mutable parts of a node decision or a
// debrief. The store is written before spawning workers, stopping obsolete
// turns or announcing a win. If that write fails, an unrelated later
// save must not persist an approval (or a win) the caller never got.
//
// Call under mu with no unlocked host calls between here and the write.
// In particular, restore node and member values in place: a concurrent
// launch waiting on the host may already hold their addresses.
func (s *Service) graphRollback(op *Op) func() {
	before, g := *op, *op.Graph
	nodes := slices.Clone(g.Nodes)
	restoreRounds := restoreRows(op.Rounds)
	restoreMembers := restoreRows(op.Members)
	restoreAsks := restoreRows(op.Asks)
	restoreUnits := restoreRows(s.st.Units)
	segments := make([][]Segment, len(op.Members))
	for i, m := range op.Members {
		segments[i] = slices.Clone(m.Segments)
	}
	var restoreRegions func()
	if op.Board != nil {
		restoreRegions = restoreRows(op.Board.Regions)
	}
	reworks := newObj()
	for _, k := range op.Reworks.Keys() {
		reworks.set(k, op.Reworks.Val(k))
	}
	tells, dirty := slices.Clone(s.st.Tells), s.tellsDirty
	return func() {
		*op, *op.Graph = before, g
		copy(op.Graph.Nodes, nodes)
		op.Reworks = *reworks
		restoreRounds()
		restoreMembers()
		restoreAsks()
		restoreUnits()
		for i, m := range op.Members {
			m.Segments = segments[i]
		}
		if restoreRegions != nil {
			restoreRegions()
		}
		s.st.Tells, s.tellsDirty = tells, dirty
	}
}

func restoreRows[T any](rows []*T) func() {
	before := make([]T, len(rows))
	for i, v := range rows {
		before[i] = *v
	}
	return func() {
		for i, v := range rows {
			*v = before[i]
		}
	}
}

// StoredGraphOwns is for an installation that leaves Legion to the old
// Node service while still running Lead or Swarm in Go. A saved graph
// stays dormant there. Do not create a second owner of the store.
func StoredGraphOwns(file, ref string) bool {
	if ref == "" {
		return false
	}
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	var saved struct {
		Ops []struct {
			State, Lead string
			Graph       *GraphRun
		}
	}
	if err := json.NewDecoder(f).Decode(&saved); err != nil {
		return false
	}
	for _, op := range saved.Ops {
		if op.State == "active" && op.Graph != nil && (op.Lead == ref || op.Graph.owns(ref)) {
			return true
		}
	}
	return false
}
