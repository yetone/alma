package personal

import (
	"context"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// SmallTextOptions selects a model for one call. The zero value uses the tool model.
type SmallTextOptions struct {
	Model      string
	QuickReply bool
}

// Host is PersonalHost: what the agent needs of the rest of the server —
// the chat database, turns, the phone, the models and the cron service.
// Every call is one narrow op (node.go: the Node process answers them);
// none of them calls back into the agent and waits for it, so quick ones
// may be made with the agent's lock held. StartTurn, SmallText and Cron
// never are.
type Host interface {
	ThreadExists(ctx context.Context, id string) bool
	// ThreadMetadata is the thread's metadata with its title; nil when
	// there is no such thread.
	ThreadMetadata(ctx context.Context, id string) *jsonx.Object
	IsGenerating(ctx context.Context, id string) bool
	ThreadModel(ctx context.Context, id string) string
	DefaultModel(ctx context.Context) string
	// StartTurn starts a turn (or steers the running one) and returns when
	// it is over.
	StartTurn(ctx context.Context, threadID, model, text, source string, meta *jsonx.Object, reasoningEffort string) error
	// StopGeneration aborts the thread's running turn, as the Stop button
	// does (server.ts stopGeneration); it returns at once.
	StopGeneration(ctx context.Context, threadID string)
	// PostNotice appends an assistant notice; "" when the thread is
	// mid-turn (try later), with an error when the host did not answer.
	// noticeID is the queued notice's key, the same on every retry: a
	// notice already posted under it answers its message id again instead
	// of posting a second copy (a timed-out call may still have landed).
	PostNotice(ctx context.Context, threadID, text, noticeID string, meta *jsonx.Object, replyTo any) (string, error)
	UpdateNoticeMeta(ctx context.Context, messageID string, meta *jsonx.Object)
	CreateThread(ctx context.Context, title, model string, meta *jsonx.Object) (string, error)
	MessageText(ctx context.Context, messageID string) string
	PushPhone(ctx context.Context, threadID, title, body string)
	CostOf(ctx context.Context, model string, usage any) float64
	// SmallText returns a short completion, or "" for none.
	SmallText(ctx context.Context, system, prompt string, opts SmallTextOptions) string
	RecentThreads(ctx context.Context) []TriageCandidate
	// RelatedMemories is what memory holds about query (Settings → Memory);
	// nil when memory is off or finds nothing.
	RelatedMemories(ctx context.Context, query string) []string
	Broadcast(typ string, data any)
	// StateChanged is changed(): personal_state_changed, carrying the
	// snapshot Node answers its synchronous reads from.
	StateChanged(snapshot *jsonx.Object)
	RecentUserText(ctx context.Context, threadID string) string
	// ReplyTarget is replyTarget.ts pickReplyTarget; nil for none.
	ReplyTarget(ctx context.Context, threadID string, opts *jsonx.Object) any
	SetReplyTo(ctx context.Context, messageID string, replyTo any)
	// VoiceReply hands a main-conversation reply to the voice-capsule
	// reader (server.ts maybeVoiceReply), which decides from the settings;
	// it returns at once.
	VoiceReply(ctx context.Context, threadID, messageID string)
	RepeatOf(ctx context.Context, threadID, messageID string) string
	HideRepeat(ctx context.Context, messageID, ofID string)
	// ConversationFile exports a conversation to <snapshots>/<name>.md; "".
	ConversationFile(ctx context.Context, threadID, name string) string
	HerdrAvailable(ctx context.Context) bool
	AckMessage(ctx context.Context, messageID, emoji string) bool
	// HerdrChats is followedHerdrChats(): the herdr chats it follows.
	HerdrChats(ctx context.Context) ([]any, error)
	// Cron runs one check-in step (listJobs, addJob, updateJob, removeJob)
	// on the cron service.
	Cron(ctx context.Context, step *jsonx.Object) (any, error)
	// AttachTask is the dispatch route's appendAttachmentPaths over the
	// files sent with the dispatching turn.
	AttachTask(ctx context.Context, task, threadID, messageID string) string
	// PollNotifications is notificationWatcher.poll(); the watcher's
	// status and apps after it, or nil without a watcher.
	PollNotifications(ctx context.Context) *jsonx.Object
	// OpenAccess opens System Settings → Full Disk Access.
	OpenAccess(ctx context.Context) error
}

// nopHost answers every op as an empty server would; tests embed it.
type nopHost struct{}

func (nopHost) ThreadExists(context.Context, string) bool                          { return false }
func (nopHost) ThreadMetadata(context.Context, string) *jsonx.Object               { return nil }
func (nopHost) IsGenerating(context.Context, string) bool                          { return false }
func (nopHost) ThreadModel(context.Context, string) string                         { return "" }
func (nopHost) DefaultModel(context.Context) string                                { return "" }
func (nopHost) UpdateNoticeMeta(context.Context, string, *jsonx.Object)            {}
func (nopHost) MessageText(context.Context, string) string                         { return "" }
func (nopHost) PushPhone(context.Context, string, string, string)                  {}
func (nopHost) CostOf(context.Context, string, any) float64                        { return 0 }
func (nopHost) SmallText(context.Context, string, string, SmallTextOptions) string { return "" }
func (nopHost) RecentThreads(context.Context) []TriageCandidate                    { return nil }
func (nopHost) RelatedMemories(context.Context, string) []string                   { return nil }
func (nopHost) Broadcast(string, any)                                              {}
func (nopHost) StateChanged(*jsonx.Object)                                         {}
func (nopHost) RecentUserText(context.Context, string) string                      { return "" }
func (nopHost) ReplyTarget(context.Context, string, *jsonx.Object) any             { return nil }
func (nopHost) SetReplyTo(context.Context, string, any)                            {}
func (nopHost) VoiceReply(context.Context, string, string)                         {}
func (nopHost) RepeatOf(context.Context, string, string) string                    { return "" }
func (nopHost) HideRepeat(context.Context, string, string)                         {}
func (nopHost) ConversationFile(context.Context, string, string) string            { return "" }
func (nopHost) HerdrAvailable(context.Context) bool                                { return true }
func (nopHost) AckMessage(context.Context, string, string) bool                    { return false }
func (nopHost) HerdrChats(context.Context) ([]any, error)                          { return nil, nil }
func (nopHost) Cron(context.Context, *jsonx.Object) (any, error)                   { return []any{}, nil }
func (nopHost) AttachTask(_ context.Context, task, _, _ string) string             { return task }
func (nopHost) PollNotifications(context.Context) *jsonx.Object                    { return nil }
func (nopHost) OpenAccess(context.Context) error                                   { return nil }
func (nopHost) StopGeneration(context.Context, string)                             {}
func (nopHost) PostNotice(context.Context, string, string, string, *jsonx.Object, any) (string, error) {
	return "", nil
}
func (nopHost) StartTurn(context.Context, string, string, string, string, *jsonx.Object, string) error {
	return nil
}
func (nopHost) CreateThread(context.Context, string, string, *jsonx.Object) (string, error) {
	return "", nil
}
