package herdr

import (
	"strings"

	"github.com/yetone/alma/server-go/internal/lazyre"
)

// almaCommand is an `alma` command that asks which chat it runs in, as
// Alma's briefs and reports write it.
var almaCommand = lazyre.New("`alma (swarm|lead|board|legion|send|herdr) ")

// namePane writes the chat's pane into the `alma` commands of a message of
// Alma's own: `alma --pane hc:t7 swarm post …`. An agent's commands know
// their chat from HC_TERMINAL_ID (bin/alma, herdrChatPane), but Dim keeps
// one server for all its chats and gives a command only the variables on its
// own list, so a member's `alma swarm post` was refused and its result never
// reached the board.
func namePane(text, agent, pane string) string {
	if agent != "dim" || pane == "" {
		return text
	}
	// A chat on another computer: its own `alma` knows it without the machine.
	if i := strings.LastIndexByte(pane, '/'); i >= 0 {
		pane = "hc:" + pane[i+1:]
	}
	return almaCommand.ReplaceAllString(text, "`alma --pane "+pane+" ${1} ")
}

// words is the message as the agent gets it.
func (r taskRequest) words(text, agent, pane string) string {
	if !r.ownWords {
		return text
	}
	return namePane(text, agent, pane)
}
