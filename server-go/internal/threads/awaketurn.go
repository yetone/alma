package threads

// G236: a plain send while Node is awake runs as a Node-less turn too.
// Before it the idle driver (idleturn.go) took a send only while Go's hub
// served /ws/threads alone; once Node had come up for anything (a plugin
// read, a team read, a tool of an earlier turn) every later send went to
// Node's prepare, and each turn's Bash, tool results and MCP cleanups ran
// through Node for the rest of the session. Now a bridged client's plain
// send that Go's entry takes (no plugin touches the turn, Node holds no
// stop of the thread, the provider is not ACP: entryFallback) is built by
// the same builder and run by the runner with no Node frame; what the
// builder gives back goes to Node as forward would have sent it, with the
// claim, the plugin gate's answer and the row Go wrote. The Node it runs
// beside hears of the generation through the registry mirror (MarkLocal:
// its syncs never wipe it), and the turn's broadcasts go out on the bridge
// socket (Broadcast), as for a Node-less turn Node woke during (G27).
//
// While the send is prepared, the client's later frames wait in its queue
// (intercept, drain), as a served control's do; a stop of the thread being
// prepared is served at once (stopPrep), as the idle driver serves it.
// Kill switch: ALMA_NODE_AWAKE_TURN=1.
//
// G326: an edit, a retry and a regenerate too. Until then only a plain
// send ran Node-less with Node up; a retry or a regenerate went to Node's
// handler whole, and an edit Go entered (G217) to Node's prepare, so the
// turn and its Bash, tools and MCP cleanups ran through Node. Each is
// entered as the idle driver enters it (entryClaimAs with branches: a
// retry or a regenerate saves no user row, an edit's row takes its
// target's slot) and built by the same builder, which reads the retried
// row and the thread from the database whether Node is up or not. One the
// builder gives back reaches Node with the claim, and with the row only
// when Go wrote one (the idle driver's toNode). Kill switch:
// ALMA_NODE_AWAKE_BRANCH=1 (only a plain send, as G236 left it).
//
// G327: a plain send with a source the idle driver prepares (idleSources:
// a cron run's above all) too. CronService sends its run over its own
// /ws/threads socket, which is a bridged client while Node is up, and a
// source kept the send Node's: a job every half hour ran its turn through
// Node's prepare, and the use kept Node from ever parking. Go's entry
// already writes such a send's row with Node up (G213), and the builder
// prepares it as it does with Node idle (G27); a cron run's stop is served
// against the Node-less turn (cronowner.go, genctl cronstop). A channel's
// send stays Node's (G220). Kill switch: ALMA_NODE_AWAKE_SOURCED=1.
//
// G329: a channel's plain send too (Telegram, Discord, WeChat, Feishu,
// Lark, Raft: channelIdleSources). Their bridges are Go's and send over
// /ws/threads, a bridged client while Node is up, so once Node had woken
// for anything every message a bot took ran its turn through Node's
// prepare. The idle driver already builds such a send (G220, G224, G284:
// the channel's effort, its string ephemeral context), and a sourced
// plain send is now entered as the idle driver enters it (branches: a
// string ephemeral context, a thread send's note too, is Go's). Kill
// switch: ALMA_NODE_AWAKE_CHANNEL=1.

import (
	"encoding/json"
	"log"
	"os"
	"time"

	"github.com/yetone/alma/server-go/internal/genreg"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// awakeTurnInGo: G236 is on (ALMA_NODE_AWAKE_TURN=1: a send while Node is
// up goes to Node's prepare, as before).
func awakeTurnInGo() bool { return os.Getenv("ALMA_NODE_AWAKE_TURN") != "1" }

// awakeBranchesInGo: G326 is on.
func awakeBranchesInGo() bool { return os.Getenv("ALMA_NODE_AWAKE_BRANCH") != "1" }

// awakeSourcedInGo: G327 is on.
func awakeSourcedInGo() bool { return os.Getenv("ALMA_NODE_AWAKE_SOURCED") != "1" }

// awakeChannelInGo: G329 is on.
func awakeChannelInGo() bool { return os.Getenv("ALMA_NODE_AWAKE_CHANNEL") != "1" }

// awakeSourced reports whether a send's source still lets the driver try
// it with Node up: none, or (G327) one of idleSources on a plain send, or
// (G329) a channel's plain send.
func awakeSourced(f clientFrame) bool {
	if !truthy(f.Data.Source) {
		return true
	}
	if awakeBranch(f) != "plain" {
		return false
	}
	if awakeSourcedInGo() && idleSource(f.Data.Source) != "" {
		return true
	}
	return awakeChannelInGo() && idleChannel(f.Data.Source) != ""
}

// awakeBranch is the branch of a send the driver tries with Node up
// (sendBranch): a plain send, and (G326) an edit, a retry or a
// regenerate; "" for any other.
func awakeBranch(f clientFrame) string {
	switch b := sendBranch(f.Data.UserMessage, f.Data.RetryOfMessageID, f.Data.ReplaceMessageID, f.Data.Regenerate); b {
	case "plain":
		return b
	case "edit", "retry", "regenerate":
		if awakeBranchesInGo() {
			return b
		}
	}
	return ""
}

// awakeSend reports whether a claimed send of a bridged client is one the
// driver tries while Node is up: a plain new message (G326: or an edit, a
// retry or a regenerate), with no source (G327: or an idle driver's source
// on a plain one), on an idle thread (the claim decided a turn), with Go's
// generation minted.
func (s *Service) awakeSend(msg []byte, cl claimRef) bool {
	if !awakeTurnInGo() || s.IdleBuild == nil || s.ctl == nil || s.UserSave == nil || !genCreateInGo() || !EntryClaimEnabled() || !entryRowInGo() {
		return false
	}
	if cl.ID == "" || cl.ThreadID == "" || cl.Decision != genreg.DecisionTurn || cl.Gid == 0 || cl.Repeat || s.local() {
		return false
	}
	var f clientFrame
	if json.Unmarshal(msg, &f) != nil || f.Type != "generate_response" || f.Data.ThreadID != cl.ThreadID || !awakeSourced(f) {
		return false
	}
	return awakeBranch(f) != ""
}

// awakeTurn is forward for a send awakeSend took: entered as forward
// enters it, then run Node-less, or forwarded with what was done.
func (s *Service) awakeTurn(st *clientState, id string, msg []byte, cl claimRef) {
	if s.ctl.Gen.Writing(cl.ThreadID) {
		if waited, done := s.ctl.Gen.WaitWrites(cl.ThreadID, writeWait); done {
			log.Printf("[genctl] send %s on thread %s: waited %v for a Go write", cl.ID, cl.ThreadID, waited.Round(time.Millisecond))
		}
	}
	msg = s.withModel(msg) // G330
	plugins := s.pluginGate(msg, cl)
	var f clientFrame
	// G329: a sourced plain send is entered as the idle driver enters it.
	branches := json.Unmarshal(msg, &f) == nil && (awakeBranch(f) != "plain" || awakeChannelInGo() && truthy(f.Data.Source))
	row := s.entryClaimAs(msg, cl, plugins, branches)
	if row == nil {
		s.forwardWith(st.c, id, msg, cl, plugins, nil, nil) // entry stays in Node: forward's send
		return
	}
	if s.OnEntry != nil {
		s.OnEntry(cl.ThreadID, msg, true)
	}
	ok := s.idleRun(msg, cl, row, func(why string) {
		log.Printf("[GoAwake] send %s on thread %s: Node prepares it (%s)", cl.ID, cl.ThreadID, why)
		fwd := row
		if fwd.ID == "" {
			fwd = nil // a retry or a regenerate: no row for Node to take
		}
		s.forwardWith(st.c, id, msg, cl, plugins, fwd, func() {
			s.rollbackIdleGenerating(cl.ThreadID)
		})
	})
	if ok {
		log.Printf("[GoAwake] send %s on thread %s: run Node-less with Node up", cl.ID, cl.ThreadID)
	}
}

// awakeStarted reports whether a send Go started itself (SendClaimed: a
// goal's, a loop's, a scheduled send's) is one the driver tries while Node
// is up (G236): a plain message. A steering follow-up stays Node's then:
// the steers it picks up may sit in Node's queue.
func awakeStarted(frame []byte) bool {
	if !awakeTurnInGo() {
		return false
	}
	var f clientFrame
	if json.Unmarshal(frame, &f) != nil || f.Type != "generate_response" {
		return false
	}
	b := sendBranch(f.Data.UserMessage, f.Data.RetryOfMessageID, f.Data.ReplaceMessageID, f.Data.Regenerate)
	if b == "plain" {
		return true
	}
	if b == "followup" {
		src := idleSource(f.Data.Source)
		return src == "bot-room" || src == "team-bot"
	}
	return false
}

// prepStopOf is the thread of a stop for a send the driver prepares
// (idleprep.go); "" for any other frame.
func (s *Service) prepStopOf(msg []byte) string {
	if !prepStopInGo() {
		return ""
	}
	var f localFrame
	if err := json.Unmarshal(msg, &f); err != nil || f.Type != "stop_generation" || f.Data == nil || jsonx.Truthy(f.Data.ExpectedCronGeneration) {
		return ""
	}
	tid, ok := f.Data.ThreadID.(string)
	if !ok || !s.preparing(tid) {
		return ""
	}
	return tid
}
