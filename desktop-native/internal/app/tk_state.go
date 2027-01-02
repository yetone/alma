package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// tkState is the state of the Task tool and composer gaps (tk_*.go):
// token chips, live task polls and resumes, ACP and plugin slash
// commands, the composer's remote folder picker and the file quote.
type tkState struct {
	// chips (tk_chips.go)
	chipText, chipKey string
	chipTok, chipRef  int
	chipPal           *theme.Palette
	chipBoxes         []ui.TextBox
	tokPal, refPal    *theme.Palette // the palette the token ranges were styled with

	// Task cards (tk_task.go)
	live      map[string]*tkLive    // by task id
	subRuns   map[string]*tkSubRun  // a background ACP subagent's transcript, by Task call id
	asyncLive map[string]time.Time  // Task call ids recently seen streaming while asyncAgentLaunched
	resuming  map[string]bool       // by task id
	tsSnap    map[string]bool       // cards closing instantly from a pinned header (ts_task.go)

	// slash commands (tk_slash.go)
	acpOpen  string                // thread and provider of the open slash picker
	acp      map[string]*tkACPList // by thread id + "\x00" + provider id
	plugins  []api.TkPluginCommand
	plugAt   time.Time
	plugGet  bool
	slashGen int // bumps as an ACP or plugin list loads

	// the composer's remote folder picker (tk_remote.go)
	ws    wsState
	wsKey string

	// file quote (tk_quote.go)
	quote      *tkQuote
	quoteFocus bool
	qLines     map[uint64]int // a code line's RichText id → its 1-based line, this frame
	qLinesNext map[uint64]int
	qArea      ui.Rect           // the preview's text area, window DIPs
	qMdScope   uint64            // the rendered markdown's Selectable scope
	qDiff      map[uint64]dqLine // a git diff row's texts → its line (dq_diffquote.go)
	qPop       tkQuotePopup
}

// tkLive is a live task-status poll (useSWR on getAgentTaskDetail).
type tkLive struct {
	task    *api.TkTask
	stopped bool // an error stopped it (onError)
	polling bool
	seen    time.Time // the card last drew
}

// tkSubRun polls a background Claude Code subagent's transcript: its
// stream ends with the turn, while the subagent goes on (Discord: Kotori0629).
type tkSubRun struct {
	run     *api.TkSubagentRun
	polling bool
	stopped bool
	seen    time.Time // the card last drew
}

type tkACPList struct {
	cmds    []api.TkACPCommand
	loading bool
}
