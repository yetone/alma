package personal

import (
	"context"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type followHost struct {
	nopHost
	meta map[string]*jsonx.Object
}

func (h followHost) ThreadExists(_ context.Context, id string) bool {
	_, ok := h.meta[id]
	return ok
}

func (h followHost) ThreadMetadata(_ context.Context, id string) *jsonx.Object {
	return h.meta[id]
}

func followThreadMeta(title string, run any) *jsonx.Object {
	m := obj("title", title)
	if run != nil {
		m.Set("personalRun", run)
	}
	return m
}

// Cron threads are hidden from follows both by the metadata flag and by the
// legacy title prefix, matching herdr/follower.ts hiddenFromFollow.
func TestFollowerForHiddenCronTitle(t *testing.T) {
	ctx := context.Background()
	h := followHost{meta: map[string]*jsonx.Object{
		"cron-meta":  obj("title", "Morning run", "isCron", true),
		"cron-title": obj("title", "⏰ Cron: Morning run"),
		"plain":      followThreadMeta("Notes", nil),
	}}
	for _, id := range []string{"cron-meta", "cron-title"} {
		if got, ok := FollowerFor(ctx, h, "main", id, true); ok || got != "" {
			t.Fatalf("%s never follows: %q %v", id, got, ok)
		}
	}
	if got, ok := FollowerFor(ctx, h, "main", "plain", true); !ok || got != "plain" {
		t.Fatalf("plain thread follows itself: %q %v", got, ok)
	}
}

func TestFollowerForSettingOff(t *testing.T) {
	ctx := context.Background()
	h := followHost{meta: map[string]*jsonx.Object{
		"bg1":  followThreadMeta("Big job", obj("runId", "r1", "kind", "dispatch", "parentThreadId", "main")),
		"bg2":  followThreadMeta("Big job", obj("runId", "r2", "kind", "dispatch", "parentThreadId", nil)),
		"bg3":  followThreadMeta("Big job", obj("runId", "r5", "kind", "dispatch", "parentThreadId", "")),
		"bg4":  followThreadMeta("Big job", obj("runId", "r6", "kind", "dispatch", "parentThreadId", 42)),
		"fu1":  followThreadMeta("herdr · alma", obj("runId", "r1", "kind", "dispatch", "parentThreadId", "main", "herdrFollowUp", true)),
		"ord":  followThreadMeta("Project A", nil),
		"cron": obj("title", "Morning run", "isCron", true),
	}}
	// Branch for branch the old herdrFollowerOf (g141).
	if got, ok := FollowerFor(ctx, h, "main", "main", false); !ok || got != "main" {
		t.Fatalf("main: %q %v", got, ok)
	}
	if got, _ := FollowerFor(ctx, h, "main", "bg1", false); got != "main" {
		t.Fatalf("dispatched work: %q", got)
	}
	if got, _ := FollowerFor(ctx, h, "main", "bg2", false); got != "main" {
		t.Fatalf("dispatched work with no parent: %q", got)
	}
	// An explicit empty or non-string parent is not main: nobody follows.
	if got, ok := FollowerFor(ctx, h, "main", "bg3", false); ok || got != "" {
		t.Fatalf("empty parent: %q %v", got, ok)
	}
	if got, ok := FollowerFor(ctx, h, "main", "bg4", false); ok || got != "" {
		t.Fatalf("non-string parent: %q %v", got, ok)
	}
	if got, ok := FollowerFor(ctx, h, "main", "fu1", false); !ok || got != "main" {
		t.Fatalf("a follow-up thread of main (old behaviour): %q %v", got, ok)
	}
	if got, ok := FollowerFor(ctx, h, "main", "ord", false); ok || got != "" {
		t.Fatalf("ordinary: %q %v", got, ok)
	}
	if got, ok := FollowerFor(ctx, h, "main", "gone", false); ok || got != "" {
		t.Fatalf("gone: %q %v", got, ok)
	}
	if _, ok := FollowerFor(ctx, h, "", "main", false); ok {
		t.Fatal("no main, nobody follows")
	}
}

func TestFollowerForSettingOn(t *testing.T) {
	ctx := context.Background()
	h := followHost{meta: map[string]*jsonx.Object{
		"t-1":   followThreadMeta("Project A", nil),
		"bg1":   followThreadMeta("Big job", obj("runId", "r1", "kind", "dispatch", "parentThreadId", "main")),
		"bg9":   followThreadMeta("Side job", obj("runId", "r9", "kind", "dispatch", "parentThreadId", "t-1")),
		"bg8":   followThreadMeta("First job", obj("runId", "r8", "kind", "dispatch", "parentThreadId", "t-1")),
		"bgc":   followThreadMeta("Nested", obj("runId", "rc", "kind", "dispatch", "parentThreadId", "bg8")),
		"vani":  followThreadMeta("Side job", obj("runId", "rv", "kind", "dispatch", "parentThreadId", "gone")),
		"bg5":   followThreadMeta("Side job", obj("runId", "r5", "kind", "dispatch", "parentThreadId", "")),
		"fu1":   followThreadMeta("herdr · alma", obj("runId", "r1", "kind", "dispatch", "parentThreadId", "main", "herdrFollowUp", true)),
		"fu2":   followThreadMeta("herdr · alma", obj("runId", "r2", "kind", "dispatch", "parentThreadId", "t-1", "herdrFollowUp", true)),
		"fu3":   followThreadMeta("herdr · alma", obj("runId", "r3", "kind", "dispatch", "parentThreadId", "main")),
		"fu4":   followThreadMeta("herdr · proj", nil),
		"cron":  obj("title", "Morning run", "isCron", true),
		"plain": followThreadMeta("Notes", nil),
	}}
	if got, _ := FollowerFor(ctx, h, "main", "main", true); got != "main" {
		t.Fatalf("main: %q", got)
	}
	if got, _ := FollowerFor(ctx, h, "main", "bg1", true); got != "main" {
		t.Fatalf("main's dispatched work: %q", got)
	}
	if got, _ := FollowerFor(ctx, h, "main", "t-1", true); got != "t-1" {
		t.Fatalf("ordinary: %q", got)
	}
	// A work thread hands its own chats out for the conversation its parent
	// chain ends at — reports would otherwise sink into a hidden run thread.
	if got, _ := FollowerFor(ctx, h, "main", "bg9", true); got != "t-1" {
		t.Fatalf("work of t-1: %q", got)
	}
	if got, _ := FollowerFor(ctx, h, "main", "bgc", true); got != "t-1" {
		t.Fatalf("work of work: %q", got)
	}
	if got, _ := FollowerFor(ctx, h, "main", "vani", true); got != "main" {
		t.Fatalf("chain gone: %q", got)
	}
	// An explicit empty parent has no chain to climb: reports fall back to main.
	if got, _ := FollowerFor(ctx, h, "main", "bg5", true); got != "main" {
		t.Fatalf("empty parent, setting on: %q", got)
	}
	for _, id := range []string{"fu1", "fu2", "fu3", "fu4", "cron"} {
		if got, ok := FollowerFor(ctx, h, "main", id, true); ok || got != "" {
			t.Fatalf("%s never follows: %q %v", id, got, ok)
		}
	}
	if got, _ := FollowerFor(ctx, h, "main", "gone", true); got != "" {
		t.Fatalf("gone: %q", got)
	}
	if got, ok := FollowerFor(ctx, h, "main", "plain", true); !ok || got != "plain" {
		t.Fatalf("plain notes thread follows itself: %q %v", got, ok)
	}
	if _, ok := FollowerFor(ctx, h, "", "t-1", true); ok {
		t.Fatal("no main, nobody follows even with the setting on")
	}
}
