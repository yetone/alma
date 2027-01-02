package app

// Search through what the chats said (iOS AgentsModel.searchChats): once
// typing pauses, the palette asks each computer which chats' own words hold
// every word typed (palette_agents.go). An older computer answers 404: no
// hits, only the names.

import (
	"context"
	"net/url"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdsAskHits is GET /api/herdr/search: empty when the computer is too old
// to search the chats, or doesn't answer.
func hdsAskHits(ctx context.Context, be *herdr.Backend, q string) map[string]herdr.Said {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r, err := be.Get(ctx, "/api/herdr/search?"+url.Values{"q": {q}}.Encode())
	if err != nil || !r.OK {
		return map[string]herdr.Said{}
	}
	return herdr.ParseSaid(r.JSON, "pane")
}

// hdsWithHits is the search's rows: those found by name, each with its
// snippet when its chat said the words too, then the chats found only by
// what they said, in the list's order. snips is by row id.
func hdsWithHits(snap herdr.Snapshot, scope, byName []herdr.Conversation, hits map[string]herdr.Said) ([]herdr.Conversation, map[string]herdr.Said) {
	if len(hits) == 0 {
		return byName, nil
	}
	// A hit on a pane the list has as a row is that row's; one on another
	// pane (a shell beside the agent) is its tab's first row's.
	snips := map[string]herdr.Said{}
	rowOfPane := map[string]bool{}
	for _, cv := range scope {
		rowOfPane[cv.Pane.ID] = true
		if s, ok := hits[cv.Pane.ID]; ok {
			snips[cv.RowID()] = s
		}
	}
	tabSnip := map[string]herdr.Said{}
	for _, p := range snap.Panes { // the snapshot's order, not the map's
		if s, ok := hits[p.ID]; ok && !rowOfPane[p.ID] {
			if was, had := tabSnip[p.TabID]; !had || was.Apart && !s.Apart {
				tabSnip[p.TabID] = s
			}
		}
	}
	tabDone := map[string]bool{}
	for _, cv := range scope {
		if _, ok := snips[cv.RowID()]; ok {
			tabDone[cv.Tab.ID] = true
		}
	}
	for _, cv := range scope {
		if s, ok := tabSnip[cv.Tab.ID]; ok && !tabDone[cv.Tab.ID] {
			snips[cv.RowID()] = s
			tabDone[cv.Tab.ID] = true
		}
	}
	out := append([]herdr.Conversation(nil), byName...)
	seen := map[string]bool{}
	for _, cv := range byName {
		seen[cv.RowID()] = true
	}
	for _, cv := range scope {
		if _, ok := snips[cv.RowID()]; ok && !seen[cv.RowID()] {
			seen[cv.RowID()] = true
			out = append(out, cv)
		}
	}
	return out, snips
}
