package server

// G141: followed tasks with herdr on Go. Node's herdr service was given
// these by server.ts (startHerdr's options): the personal agent's coding
// tasks are followed until they are over, and every stop of one is handed
// to the agent with the main conversation so far, written to a file.

import (
	"context"
	"log"
	"path/filepath"
	"time"

	"github.com/yetone/alma/server-go/internal/cronops"
	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

// herdrStopTimeout bounds one stop's hand-off to the agent.
const herdrStopTimeout = 2 * time.Minute

// herdrFollow sets onTaskStopped and onFollowedChange on the runtime's
// options, and followerOf on its hub's, keeping any they already bring.
// The personal agent is looked up when they are called: it is made, and
// started, after the runtime.
func (s *Server) herdrFollow(o *herdr.RuntimeOptions, hub *herdr.RuntimeHubOptions) {
	if o.OnTaskStopped == nil {
		o.OnTaskStopped = func(stop herdr.TaskStop) { go s.herdrTaskStopped(stop) }
	}
	if o.OnFollowedChange == nil {
		// personalAgent?.notifyChanged()
		o.OnFollowedChange = func() {
			if a := s.personalAgentNow(); a != nil {
				a.NotifyChanged()
			}
		}
	}
	hub.Follows = o.OnTaskStopped != nil
	if hub.FollowerOf == nil {
		hub.FollowerOf = s.herdrFollower
	}
}

// personalAgentNow is this.personalAgent: nil until the agent is started.
func (s *Server) personalAgentNow() *personal.Agent {
	if s.Personal == nil {
		return nil
	}
	return s.Personal.Current()
}

// herdrFollowerOf is followerOf: the main conversation follows its own
// herdr tasks and those of the work it dispatched.
func (s *Server) herdrFollowerOf(thread string) (string, bool) {
	a := s.personalAgentNow()
	if a == nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	main := a.MainThreadID(ctx)
	if main == "" {
		return "", false
	}
	if thread == main {
		return main, true
	}
	if s.Personal.Node == nil {
		return "", false
	}
	m := s.Personal.Node.ThreadMetadata(ctx, thread)
	if m == nil {
		return "", false
	}
	run := m.Val("personalRun")
	if !jsonx.Truthy(run) {
		return "", false
	}
	// (run.parentThreadId ?? main) === main
	var parent any
	if ro, ok := jsonx.AsObject(run); ok {
		parent = ro.Val("parentThreadId")
	}
	if parent == nil {
		return main, true
	}
	if p, ok := parent.(string); ok && p == main {
		return main, true
	}
	return "", false
}

// herdrTaskStopped is onTaskStopped: the conversation is written for the
// agent to read, and the stop is handed to it.
func (s *Server) herdrTaskStopped(stop herdr.TaskStop) {
	if stop.Watch != nil && herdr.FollowerOf(stop.Watch).BotID != "" {
		s.herdrBotStopped(stop.Watch)
		return
	}
	a := s.personalAgentNow()
	if a == nil || stop.Watch == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), herdrStopTimeout)
	defer cancel()
	w := stop.Watch
	str := func(k string) string {
		v, _ := w.Val(k).(string)
		return v
	}
	thread := str("threadId")
	file := s.herdrContextFile(ctx, thread)
	started, _ := w.Val("startedAt").(float64)
	a.HerdrStopped(ctx, herdr.StopBrief(stop), personal.HerdrWatch{
		ThreadID: thread, PaneID: str("paneId"), WorkspaceID: str("workspaceId"), Workspace: str("workspace"), Task: str("task"),
		StartedAt: started, ProjectID: str("projectId"),
	}, file)
}

// herdrContextFile is writeConversationFile(conversationSnapshotDir(),
// threadId, getActivePathMessages(threadId)): written here, or by Node
// where its masking is wanted (a credential in the text) or the thread is
// not read as Node would. "" is null.
func (s *Server) herdrContextFile(ctx context.Context, thread string) string {
	if file, ok := s.herdrContextFileGo(ctx, thread, ""); ok {
		return file
	}
	if s.Personal != nil && s.Personal.Node != nil {
		return s.Personal.Node.ConversationFile(ctx, thread, "")
	}
	return ""
}

// herdrContextFileGo writes it under name (conversationFile's), "" for
// <thread>-<now>; ok false leaves it to Node.
func (s *Server) herdrContextFileGo(ctx context.Context, thread, name string) (string, bool) {
	db := s.DB()
	if db == nil || s.cfg.DataDir == "" {
		return "", false
	}
	th, err := threadshttp.ReadThreadRepaired(ctx, db, thread)
	if err != nil {
		return "", false // a repair or a read only Node makes
	}
	if th == nil {
		return "", true // no messages: nothing to write
	}
	messages, _ := th.Val("messages").([]any)
	body, ok := cronops.ConversationTranscript(messages)
	if !ok {
		return "", false
	}
	if body == "" {
		return "", true
	}
	file, err := cronops.WriteConversationFileAs(filepath.Join(s.cfg.DataDir, "conversation-snapshots"), thread, name, body, time.Now())
	if err != nil {
		log.Printf("[conversationFile] write failed: %v", err)
		return "", true // context is a courtesy, never a reason to fail the run
	}
	return file, true
}
