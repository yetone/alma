package herdr

import (
	"slices"
	"testing"
)

// Dim is in the new-tab menu, its pane opens as a chat, and it can be started
// again on its session in another permission mode (X: @T_t__biu). Its models
// are chosen in its own terminal: no command of it lists them.
func TestDimPaneOpensAsChat(t *testing.T) {
	if !slices.ContainsFunc(AgentKinds, func(k AgentKindInfo) bool { return k.Kind == "dim" && k.Title == "Dim" }) {
		t.Fatal("dim is missing from AgentKinds")
	}
	p := Pane{Agent: "dim", SessionAgent: "dim", SessionKind: "id", SessionID: "ses_1"}
	cp := ChatPane{Agent: "dim", SessionAgent: "dim", SessionKind: "id"}
	if !PaneHasChat(p) || !cp.HasChat() {
		t.Error("a Dim pane with its session shows no chat")
	}
	if !PaneOpensAsChat(Pane{Agent: "dim"}) || !(ChatPane{Agent: "dim"}).OpensAsChat() {
		t.Error("a new Dim pane opens as its terminal")
	}
	if !PaneCanRestart(p) || !SupportsPermissionMode("dim") {
		t.Error("Dim can't be started again in another permission mode")
	}
	if a, b := PaneAgentName(Pane{Agent: "dim"}), (ChatPane{Agent: "dim"}).AgentName(); a != "Dim" || b != "Dim" {
		t.Errorf("names = %q, %q", a, b)
	}
	if _, ok := AgentModelSwitch("dim"); ok {
		t.Error("Dim offers a model switch")
	}
	if BranchableAgent("dim") {
		t.Error("Dim offers a branch")
	}
	if !genericTitle.MatchString("DIM") {
		t.Error("a bare DIM is taken for a topic")
	}
}
