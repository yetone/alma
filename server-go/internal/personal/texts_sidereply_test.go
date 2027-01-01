package personal

import (
	"context"
	"strings"
	"testing"
)

// Discord: xsw — a message asking for what the turn in progress already does is SAME.
func TestParseSideReplySame(t *testing.T) {
	r, ok := ParseSideReply("SAME\n在提了")
	if !ok || !r.Same || r.Work || r.Reply != "在提了" {
		t.Fatalf("SAME: %+v %v", r, ok)
	}
	r, ok = ParseSideReply("WORK\n我看下")
	if !ok || r.Same || !r.Work {
		t.Fatalf("WORK: %+v %v", r, ok)
	}
	if sys, _ := SideReplyPrompt("提个 issue。", ""); !strings.Contains(sys, "CHAT, WORK or SAME") {
		t.Fatal("prompt names SAME")
	}
	// Discord: Chicring — stopping or redirecting the turn goes to that turn, not a new run.
	if sys, _ := SideReplyPrompt("停一下", ""); !strings.Contains(sys, "stops what you are doing right now") || !strings.Contains(sys, "SAME only when it is about what you are already doing") {
		t.Fatal("prompt sends corrections and stops to the turn in progress")
	}
}

type sideReplyHost struct {
	*fakeHost
	off     bool
	systems []string
}

func (h *sideReplyHost) CompanionPersonaOff(context.Context) bool { return h.off }

func (h *sideReplyHost) SmallText(_ context.Context, system, _, model string) string {
	h.systems = append(h.systems, system)
	if model == "" {
		return "" // Force the main-model fallback.
	}
	return "SAME\n已暂停"
}

func TestSideReplyCompanionSetting(t *testing.T) {
	a, host, _ := newAgent(t)
	h := &sideReplyHost{fakeHost: host}
	a.host = h
	for _, off := range []bool{false, true, false} {
		h.off, h.systems = off, nil
		r, ok := a.SideReplyTo(context.Background(), "停一下", "")
		if !ok || !r.Same || r.Work || len(h.systems) != 2 {
			t.Fatalf("off=%v: reply=%+v, requests=%d", off, r, len(h.systems))
		}
		for _, system := range h.systems {
			if strings.Contains(system, "[How to talk here]") == off || !strings.Contains(system, "CHAT, WORK or SAME") {
				t.Errorf("off=%v: wrong voice or missing routing instructions", off)
			}
			if strings.Contains(system, "on the user's phone") || strings.Contains(system, "does not see your tool calls") {
				t.Errorf("off=%v: prompt assumes a particular client", off)
			}
		}
	}
}

// Discord: kars — the quick answer has no tools, but the turn in progress
// does: it never says it can't, and a push-back is work, not chat.
func TestSideReplyPromptKeepsRequestsOutOfChat(t *testing.T) {
	sys, _ := SideReplyPrompt("你自己查啊", "")
	for _, want := range []string{
		"never say you can't look something up, open or do something",
		"never ask the user to send what you could find yourself",
		"WORK, never CHAT",
		"when it could be either, it is WORK",
		"CHAT only when the user wants nothing but an answer you already have",
	} {
		if !strings.Contains(sys, want) {
			t.Errorf("the prompt lost %q", want)
		}
	}
}
