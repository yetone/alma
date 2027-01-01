package personal

import (
	"context"
	"log"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The main conversation starting over by itself when the topic changes
// (X: @T_t__biu): the model says so while it answers, with
// `alma personal new-topic`, and the change is made when that answer is
// over, so nothing running is moved. What the person asked and the answer go
// along; the conversation before them goes to Past conversations.

// newTopicLine is what the main conversation is told while
// Settings.NewTopics is on.
const newTopicLine = "- This conversation starts over when the topic does. When the user's newest message opens a clearly different topic, and nothing from the earlier one is still needed, unanswered or under way here, run `alma personal new-topic` once while you answer it, then answer as usual. When your answer ends, that message and your answer go on alone in a new conversation, and everything before them goes to Past conversations. You stay who you are, your memory and background work are untouched, so don't announce it. Not for an aside, a follow-up, thanks, small talk, or whenever you are unsure."

// topicHost is what the host needs for it; a host without it never starts
// over by itself.
type topicHost interface {
	// LastUserMessage is the newest thing the person said in the thread: its
	// row id, "" for none.
	LastUserMessage(ctx context.Context, threadID string) string
	// StartTopic puts a new conversation in threadID's place as the main
	// one, starting with the messages from fromMessageID on. "" with no
	// error: the thread is busy again, and stays.
	StartTopic(ctx context.Context, threadID, fromMessageID string) (string, error)
}

// topicMark is a new topic asked for in a turn that is still running.
type topicMark struct{ threadID, messageID string }

// NewTopic notes that the main conversation's running turn opened a new
// topic.
func (a *Agent) NewTopic(ctx context.Context, threadID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	host, err := a.need()
	if err != nil {
		return err
	}
	s := a.settingsLocked()
	if !s.NewTopics {
		return perr(409, "Starting a new topic by yourself is off (Settings → Personal agent). Go on here.")
	}
	if s.ThreadID == "" || threadID != s.ThreadID {
		return perr(400, "Only the main conversation starts over by itself. Go on here.")
	}
	th, ok := host.(topicHost)
	if !ok {
		return perr(409, "Not available here. Go on in this conversation.")
	}
	if !host.IsGenerating(ctx, threadID) {
		return perr(409, "No answer is being written in the main conversation.")
	}
	if why := a.topicHeldLocked(threadID); why != "" {
		return perr(409, why)
	}
	from := th.LastUserMessage(ctx, threadID)
	if from == "" {
		return perr(409, "There is no message to start the new topic with.")
	}
	a.turns.topic = topicMark{threadID, from}
	return nil
}

// topicHeldLocked is why the conversation can't be left now: something in it
// still waits for the person, or comes back to it.
func (a *Agent) topicHeldLocked(threadID string) string {
	if len(a.pendingLocked()) > 0 {
		return "An approval is waiting for the user in this conversation. Go on here."
	}
	if h, ok := a.host.(interface{ BackgroundTasks(threadID string) int }); ok && h.BackgroundTasks(threadID) > 0 {
		return "A task you started in this conversation is still running. Go on here."
	}
	return ""
}

// takeTopicLocked is the new topic asked for in threadID's turn, taken.
func (a *Agent) takeTopicLocked(threadID string) topicMark {
	m := a.turns.topic
	if m.threadID != threadID {
		return topicMark{}
	}
	a.turns.topic = topicMark{}
	return m
}

// startTopic makes the change once the turn that asked for it is over.
func (a *Agent) startTopic(ctx context.Context, m topicMark) {
	if m.threadID == "" {
		return
	}
	a.mu.Lock()
	th, ok := a.host.(topicHost)
	s := a.settingsLocked()
	held := !ok || !s.NewTopics || s.ThreadID != m.threadID || a.topicHeldLocked(m.threadID) != "" || a.host.IsGenerating(ctx, m.threadID)
	host := a.host
	a.mu.Unlock()
	if held {
		log.Printf("[Personal] new topic: the main conversation is in use; it stays")
		return
	}
	id, err := th.StartTopic(ctx, m.threadID, m.messageID)
	if err != nil {
		log.Printf("[Personal] new topic: %v", err)
		return
	}
	if id == "" {
		log.Printf("[Personal] new topic: the main conversation is in use; it stays")
		return
	}
	a.mu.Lock()
	a.retargetLocked(m.threadID, id)
	a.mu.Unlock()
	// Whoever is looking at the one before goes on in this one.
	o := jsonx.NewObject()
	o.Set("fromThreadId", m.threadID)
	o.Set("threadId", id)
	host.Broadcast("personal_topic_started", o)
}

// retargetLocked points the runs that report to the conversation from to the one
// in its place.
func (a *Agent) retargetLocked(from, to string) {
	hit := false
	for _, r := range a.st.runs {
		if sv(r, "reportThreadId") == from {
			r.Set("reportThreadId", to)
			hit = true
		}
	}
	if hit {
		a.save()
	}
}

// mainContextText is MainThreadContextText with what the settings add.
func mainContextText(s Settings, pending []PendingLine, herdr bool) string {
	t := MainThreadContextText(pending, herdr)
	if s.NewTopics && len(pending) == 0 {
		t += "\n" + newTopicLine
	}
	return t
}

// LastUserMessage is topicHost.
func (h *NodeHost) LastUserMessage(ctx context.Context, threadID string) string {
	if h.LastSaid == nil {
		return ""
	}
	return h.LastSaid(ctx, threadID)
}

// StartTopic is topicHost.
func (h *NodeHost) StartTopic(ctx context.Context, threadID, fromMessageID string) (string, error) {
	if h.NewTopicChat == nil {
		return "", nil
	}
	return h.NewTopicChat(ctx, threadID, fromMessageID)
}
