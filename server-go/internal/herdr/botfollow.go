package herdr

// What following a bot's herdr chats needs besides watch.go and
// followtask.go. The personal agent is handed each stop as it comes. A bot
// may be at work, its room paused or Alma not running, so its watch says
// what it is owed: "work", a stop yet to be seen; "stop", one it was not
// told of yet; else nothing. CatchUp hands those on again.

import "github.com/yetone/alma/server-go/internal/jsonx"

// Follower is who is told when a herdr chat stops: the conversation
// ThreadID, and when that is a bot's, the bot, and the room it is a member of
// ("": its own chat). BotID "" is the personal agent.
type Follower struct{ ThreadID, BotID, RoomID string }

// FollowerOf is who watch w is for.
func FollowerOf(w *jsonx.Object) (f Follower) {
	f.ThreadID, _ = w.Val("threadId").(string)
	f.BotID, _ = w.Val("botId").(string)
	f.RoomID, _ = w.Val("roomId").(string)
	return f
}

// owe sets what a bot's watch is owed. The caller holds mu and saves.
func (ws *TaskWatches) owe(w *jsonx.Object, what string) {
	if FollowerOf(w).BotID != "" {
		w.Set("owed", what)
	}
}

// Told notes that the bot was told of stop, unless the chat moved on since.
func (ws *TaskWatches) Told(stop *jsonx.Object) {
	ws.mu.Lock()
	defer ws.unlock()
	pane, _ := stop.Val("paneId").(string)
	w := ws.byKey[pane]
	if w == nil || !strictEq(w.Val("activeAt"), stop.Val("activeAt")) {
		return
	}
	ws.owe(w, "")
	if numOf(w, "stops") >= MaxStops {
		ws.delete(pane)
	}
	ws.save()
}

// BotStops is the stops who was not told of yet, as the chats are now.
func (f *TaskFollow) BotStops(who Follower) (out []TaskStop) {
	for _, w := range f.o.Watches.All() {
		status, _ := f.paneStatus(jsonx.ToString(w.Val("paneId")))
		if FollowerOf(w) != who || w.Val("owed") != "stop" || !IsStop("working", status) {
			continue
		}
		stop := f.stopOf(w, status)
		if jsonx.Truthy(w.Val("stalled")) {
			idle := jsRound((f.now() - lastAt(w)) / 60_000)
			stop.IdleMinutes = &idle
		}
		out = append(out, stop)
	}
	return out
}

// missedAfterMS is how long after a chat last moved a stop nobody saw is
// looked for: a new agent has begun by then.
const missedAfterMS = 60_000

// CatchUp hands on the stops bots are owed: not told yet, or not seen, since
// the chat stopped while Alma was not running.
func (f *TaskFollow) CatchUp() {
	if f.o.OnStop == nil || f.o.Online == nil || !f.o.Online() {
		return
	}
	for _, w := range f.o.Watches.All() {
		pane := jsonx.ToString(w.Val("paneId"))
		status, _ := f.paneStatus(pane)
		if !IsStop("working", status) {
			continue
		}
		switch w.Val("owed") {
		case "stop":
			f.o.OnStop(TaskStop{Watch: w, Status: status})
		case "work":
			f.mu.Lock()
			coming := f.stopTimers[pane] != nil || f.retryTimers[pane] != nil
			f.mu.Unlock()
			if coming || f.now()-lastAt(w) < missedAfterMS {
				continue
			}
			if stop, ok := f.taskStopped(pane, status); ok {
				f.o.OnStop(stop)
			}
		}
	}
}
