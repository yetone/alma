package personal

import (
	"context"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// FollowerHost is the part of the personal-agent host a follower decision
// needs: reading thread state directly, without the retired Node op channel.
type FollowerHost interface {
	ThreadExists(ctx context.Context, id string) bool
	// ThreadMetadata is the thread's metadata with its title; nil when
	// there is no such thread.
	ThreadMetadata(ctx context.Context, id string) *jsonx.Object
}

// FollowerFor is herdr/follower.ts followerFor: which conversation follows a
// herdr chat handed out by `thread`. main is the personal agent's main
// conversation ("" when there is none). With followFromAnyThread off it is
// the old herdrFollowerOf (g141), branch for branch: main follows, the work
// it dispatched follows for main, nobody else does. With it on, every
// conversation follows the chats it handed out itself, its dispatched work
// included; follow-up, cron and unknown threads never follow, so a follow
// cannot nest a follow.
func FollowerFor(ctx context.Context, host FollowerHost, main, thread string, followFromAnyThread bool) (string, bool) {
	if main == "" {
		return "", false
	}
	if thread == main {
		return main, true
	}
	var m *jsonx.Object
	if host != nil {
		m = host.ThreadMetadata(ctx, thread)
	}
	if m == nil {
		return "", false
	}
	run := m.Val("personalRun")
	runObj, _ := jsonx.AsObject(run)
	var parentField any
	if runObj != nil {
		parentField = runObj.Val("parentThreadId")
	}
	parentMissing := parentField == nil
	parent := ""
	if p, ok := parentField.(string); ok {
		parent = p
	}
	hidden := threadHiddenFromFollow(m)
	if jsonx.Truthy(run) {
		if parentMissing {
			parent = main
		}
		// The main conversation's dispatched work keeps reporting to main,
		// whatever the setting says. An explicit empty or non-string parent is
		// not main: off world nobody follows it (the base said so); on world
		// its chain is empty and reports fall back to main.
		if parent == main {
			if !followFromAnyThread || !hidden {
				return main, true
			}
			return "", false
		}
		if !followFromAnyThread {
			return "", false
		}
		if hidden {
			return "", false
		}
		// A work thread hands its own chats out for the conversation its
		// parent chain ends at, the way the main conversation's work does for
		// main — otherwise its reports sink into a run thread hidden from the
		// chat lists.
		owner := parent
		for depth := 0; depth < 10 && owner != ""; depth++ {
			t2 := host.ThreadMetadata(ctx, owner)
			if t2 == nil {
				return main, true // the conversation chain is gone: reports fall back to main, as run reports do
			}
			if !jsonx.Truthy(t2.Val("personalRun")) {
				return owner, true // a real conversation: it follows, it reads
			}
			if threadHiddenFromFollow(t2) {
				return "", false // a hidden run thread chain: nobody reads it there
			}
			r2, _ := jsonx.AsObject(t2.Val("personalRun"))
			owner = ""
			if r2 != nil {
				if p, ok := r2.Val("parentThreadId").(string); ok {
					owner = p
				}
			}
		}
		return main, true // a pathological parent chain: the universal inbox
	}
	if !followFromAnyThread {
		return "", false
	}
	if hidden {
		return "", false
	}
	return thread, true
}

// threadHiddenFromFollow: cron threads and herdr follow-up threads (flagged,
// or the legacy `herdr` / `herdr · …` titles — with or without run
// metadata) handing tasks out would nest a follow in a follow.
func threadHiddenFromFollow(m *jsonx.Object) bool {
	if m == nil {
		return true
	}
	if jsonx.Truthy(m.Val("isCron")) {
		return true
	}
	title := jsonx.ToString(m.Val("title"))
	if strings.HasPrefix(title, "⏰ Cron:") {
		return true
	}
	if title == "herdr" || strings.HasPrefix(title, "herdr · ") {
		return true
	}
	if runObj, _ := jsonx.AsObject(m.Val("personalRun")); runObj != nil {
		return jsonx.Truthy(runObj.Val("herdrFollowUp"))
	}
	return false
}
