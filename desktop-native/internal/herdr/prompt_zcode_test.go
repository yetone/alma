package herdr

import "testing"

func TestZCodePromptAndCapabilities(t *testing.T) {
	approval := "╭─ Approval required: Bash ─────────────────────────────╮\n" +
		"│ Run shell command                                     │\n" +
		"│ ls -la                                                │\n" +
		"│ > Allow once                                          │\n" +
		"│   Deny                                                │\n" +
		"│ Up/Down choose, Enter confirms, Esc denies            │\n" +
		"╰───────────────────────────────────────────────────────╯"
	p := ParsePrompt(approval)
	if p == nil || p.Context == nil || p.Context.Title != "Approval required: Bash" {
		t.Fatalf("approval prompt = %#v", p)
	}
	if len(p.Options) != 2 || p.Options[0].Label != "Allow once" || !p.Options[0].Selected || p.Options[1].Label != "Deny" || p.Cursor != 0 || !p.Bare {
		t.Fatalf("approval options = %#v", p.Options)
	}

	question := "╭─ Question 1/2: Model ─────────────────────────────────╮\n" +
		"│ Which model should we use?                            │\n" +
		"│ > (*) Auto - Recommended                              │\n" +
		"│   ( ) Other - Type a custom answer                    │\n" +
		"│ Enter answers, s skips, o edits Other, Esc declines   │\n" +
		"╰───────────────────────────────────────────────────────╯"
	qp := ParsePrompt(question)
	if qp == nil || qp.Header == nil || *qp.Header != "Model" || qp.Question == nil || *qp.Question != "Which model should we use?" {
		t.Fatalf("question prompt = %#v", qp)
	}
	if len(qp.Options) != 2 || qp.Options[0].Label != "Auto - Recommended" || !qp.Options[0].Selected {
		t.Fatalf("question options = %#v", qp.Options)
	}

	review := "╭─ Review answers ──────────────────────────────────────╮\n" +
		"│ Model: Auto                                           │\n" +
		"│ Enter submits, Tab edits, Esc declines                │\n" +
		"╰───────────────────────────────────────────────────────╯"
	rp := ParsePrompt(review)
	if rp == nil || rp.Context == nil || rp.Context.Title != "Review answers" || len(rp.Options) != 2 {
		t.Fatalf("review prompt = %#v", rp)
	}

	pane := Pane{Agent: "zcode", SessionAgent: "zcode", SessionKind: "id", SessionID: "sess_123"}
	if !PaneCanRestart(pane) || !(ChatPane{Agent: "zcode", SessionAgent: "zcode", SessionKind: "id"}).CanRestart() {
		t.Fatal("zcode must be restartable")
	}
	cmds := BuiltinSlashCommands("zcode")
	found := map[string]bool{}
	for _, c := range cmds {
		found[c.Name] = true
	}
	for _, want := range []string{"model", "effort", "mode", "resume", "rewind", "compact"} {
		if !found[want] {
			t.Fatalf("zcode slash commands missing %q: %#v", want, cmds)
		}
	}

	// Sidebar must skip ZCode's fixed "zcode-cli" terminal title and show TurnTitle.
	snap := Snapshot{
		Tabs:  []Tab{{ID: "t1", Number: 2}},
		Panes: []Pane{{ID: "p1", TabID: "t1", Agent: "zcode", Title: "zcode-cli", TurnTitle: "项目中 MQTT 的使用位置"}},
	}
	if got := ConversationTitle(snap, snap.Panes[0]); got != "项目中 MQTT 的使用位置" {
		t.Fatalf("ConversationTitle(zcode-cli) = %q, want latest turn title", got)
	}
	zero := 0
	if !WheelGoesToApp("zcode", &zero) {
		t.Fatal("WheelGoesToApp(zcode, 0) must be true")
	}
	if !Archivable("zcode") {
		t.Fatal("Archivable(zcode) must be true")
	}
}
