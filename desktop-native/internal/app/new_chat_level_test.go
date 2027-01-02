package app

import (
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// A project's + starts at the thinking level picked last, unless Settings or
// the project names one (GitHub: #1662).
func TestNewChatInProjectKeepsThinkingLevel(t *testing.T) {
	for _, c := range []struct {
		name, last, project string
		want                any
	}{
		{"picked last", "high", `{"config":{}}`, "high"},
		{"the project's own", "high", `{"config":{"defaultReasoningEffort":"low"}}`, nil},
		{"medium is the server's", "medium", `{"config":{}}`, nil},
		{"the project can't be asked", "high", "", nil},
	} {
		var bodies []map[string]any
		a := New()
		posted := make(chan func(), 64)
		a.post = func(fn func()) { posted <- fn }
		a.client = api.NewClient(newChatServer(t, &bodies, c.project).URL)
		a.cmp.lastEffort = c.last
		a.sbNewThreadIn("p1")
		drain(posted, 5*time.Second, func() bool { return a.current == "made" })
		if len(bodies) != 1 || bodies[0]["reasoningEffort"] != c.want || bodies[0]["workspaceId"] != "p1" {
			t.Errorf("%s: sent %v, want the level %v", c.name, bodies, c.want)
		}
		a.Close()
	}
}
