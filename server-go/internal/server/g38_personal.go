package server

// G38a: a personal agent's state.json no longer starts Node at boot. Node's
// initializePersonalAgent posts the start op at once whatever the state
// holds, so every launch of someone who ever opened the personal agent ran
// Node. Now Go attaches the agent itself (personal.Service.AttachIdle: runs
// mid-flight when the app quit are failed, the stale sweep starts, a queued
// notice is flushed) and Node stays down until something needs it: a host
// op only Node answers wakes it through its bridge call, which waits for
// Node's start op (awaitHandovers) so Node holds the agent before it hears
// anything else; that start finds the agent Go attached and answers its
// snapshot.
//
// What still starts Node at boot (personalBootNeed): the Mac notification
// watcher (darwin, routing.notifications on and a main conversation), and
// a check-in routine to sync while Go's scheduler cannot start itself. A
// settings write while Node is down that turns either on wakes it
// (personalStateChanged); one that needs the check-in routine with a
// scheduler Go can start attaches the agent to it here.
//
// While Node is down, a Go-run turn's end reaches the agent from Go's hub
// (personalLocalEvent), and a reply notification is Go's (G218: the main
// conversation's too, its repeatOf checked in Go) unless it is a background
// run's (the run's report owns it). New mail needs Node to parse it, so Node is up by the
// time inbox_item_new is broadcast and routes it as before.
//
// Kill switch: ALMA_NODE_GEN_LAZY_PERSONALBOOT=1 (a state starts Node).

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/yetone/alma/server-go/internal/cronops"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
)

// personalGOOS is runtime.GOOS for the notification watcher (tests).
var personalGOOS = runtime.GOOS

// personalStartWait bounds a bridge call's wait for Node's personal start.
const personalStartWait = 15 * time.Second

// personalGoBoot: Go may attach the agent at a lazy boot.
func (s *Server) personalGoBoot() bool {
	return s.Personal != nil && s.Personal.Node != nil && s.Registry != nil && s.Registry.Enabled(personal.Group) &&
		lazyIdleOn("PERSONALBOOT")
}

func personalStateFile() string { return filepath.Join(userConfigDir("personal"), "state.json") }

// personalBootNeed replaces the state.json boot reason ("" none).
func (s *Server) personalBootNeed(ctx context.Context, db *sql.DB) string {
	if _, err := os.Stat(personalStateFile()); err != nil {
		return ""
	}
	if !s.personalGoBoot() {
		return "personal agent state"
	}
	a := personal.New(userConfigDir("personal"), nil)
	return s.personalNeedOf(ctx, db, a.Settings(), a.CheckInJobID())
}

// personalNeedOf names what these settings need Node for ("" nothing).
func (s *Server) personalNeedOf(ctx context.Context, db *sql.DB, st personal.Settings, checkInJob string) string {
	main := st.ThreadID != "" && threadRowExists(ctx, db, st.ThreadID)
	// startNotificationWatcher: enabled() is routing.notifications && main.
	// G38b: Go's own watcher needs no Node.
	if personalGOOS == "darwin" && st.Routing.Notifications && main && !macNotifyGoOn(s.Registry) {
		return "personal notifications"
	}
	if personalWantsCron(st, main, checkInJob) && !s.cronCanSelfStart(ctx, db) {
		return "personal check-in"
	}
	return ""
}

// personalWantsCron: syncCheckIn has a job to add or remove.
func personalWantsCron(st personal.Settings, main bool, checkInJob string) bool {
	return st.Proactive && main || checkInJob != ""
}

func threadRowExists(ctx context.Context, db *sql.DB, id string) bool {
	var one int
	err := db.QueryRowContext(ctx, `SELECT 1 FROM chat_threads WHERE id = ?`, id).Scan(&one)
	return err == nil || !errors.Is(err, sql.ErrNoRows) // unreadable: as if there
}

// cronCanSelfStart is cronSelfStartIdle's test without the start, plus the
// personal step Go answers once its scheduler runs. The parker's check
// (G275) asks it of the Node it would park: idle after the park, so the
// CRUD gate is the kill switch alone (a woken Node otherwise held itself
// up for good with a proactive check-in on).
func (s *Server) cronCanSelfStart(ctx context.Context, db *sql.DB) bool {
	idle := s.idleFor("CRONCRUD") || ctx.Value(parkQuiet{}) != nil && s.lazy() && lazyIdleOn("CRONCRUD")
	if s.Cron == nil || s.Cron.GoOps == nil || !idle || !lazyIdleOn("CRONBOOT") ||
		s.Personal.Node.CronStep == nil || !personal.HostReadsInGo() {
		return false
	}
	if s.Cron.Started() {
		return true
	}
	if r := cronJobsNeed(db); r != "" && r != "cron jobs" {
		return false
	}
	_, ok := s.hostTimeZone()
	return ok
}

// personalAttachIdle attaches the agent of a state.json at a lazy boot
// that left Node down.
func (s *Server) personalAttachIdle(ctx context.Context) {
	if !s.personalGoBoot() {
		return
	}
	if _, err := os.Stat(personalStateFile()); err != nil {
		return
	}
	a := s.Personal.AttachIdle(ctx, userConfigDir("personal"))
	if a == nil {
		return
	}
	log.Printf("[GoLazy] personal agent attached in Go (Node idle)")
	s.macNotifyAttach(a)
	s.personalCronAttach(ctx, a)
}

// personalCronAttach is initializeGoCron's attachCron while Node is down.
func (s *Server) personalCronAttach(ctx context.Context, a *personal.Agent) {
	if a.CronAttached() || s.Cron == nil {
		return
	}
	db := s.DB()
	if db == nil {
		return
	}
	if personalWantsCron(a.Settings(), a.MainThreadID(ctx) != "", a.CheckInJobID()) {
		if !s.cronSelfStartIdle() {
			s.need("personal check-in")
			return
		}
	} else if !s.Cron.Started() {
		return // Node's initializeGoCron attaches it when it starts
	}
	a.AttachCron(ctx)
}

// personalStateChanged is the pending host's StateChanged: a setting that
// needs Node wakes it; the check-in routine is synced in Go when it can be.
func (s *Server) personalStateChanged(_ *jsonx.Object) {
	a := s.Personal.Current()
	db := s.DB()
	if a == nil || db == nil || !s.Personal.Pending() || !s.nodeIdle() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if r := s.personalNeedOf(ctx, db, a.Settings(), a.CheckInJobID()); r != "" {
		s.need(r)
		return
	}
	s.personalCronAttach(ctx, a)
}

// awaitPersonal is awaitHandovers' wait for Node's start op after a wake
// with the agent Go attached; past personalStartWait Go stops waiting (the
// ops go to Node as they are).
func (s *Server) awaitPersonal(ctx context.Context) {
	if s.Personal == nil || !s.Personal.Pending() {
		return
	}
	wctx, cancel := context.WithTimeout(ctx, personalStartWait)
	defer cancel()
	if !s.Personal.WaitNode(wctx) && ctx.Err() == nil {
		log.Printf("[GoLazy] Node's personal start did not come in %s; not waiting for it", personalStartWait)
		s.Personal.GiveUp()
	}
}

// personalLocalEvent feeds a broadcast of Go's hub (Node idle, so Node's
// hook never sees it) to the agent Go attached: onThreadEvent.
func (s *Server) personalLocalEvent(frame []byte) {
	if s.Personal == nil || !s.Personal.Pending() {
		return
	}
	a := s.Personal.Current()
	if a == nil {
		return
	}
	v, err := jsonx.Parse(frame)
	if err != nil {
		return
	}
	o, _ := jsonx.AsObject(v)
	typ, _ := o.Val("type").(string)
	switch typ {
	case "generation_completed", "generation_error", "generation_stopped", "thread_deleted":
	default:
		return
	}
	data, _ := jsonx.AsObject(o.Val("data"))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		a.ThreadEvent(ctx, typ, data)
	}()
}

// personalReplyNotify is fireBackgroundReplyNotification's personal checks
// for the agent Go attached: main for the main conversation (its repeatOf is
// checked once the preview is known, personalRepeatOf), skip for a
// background run's thread.
func (s *Server) personalReplyNotify(ctx context.Context, threadID string) (skip, main bool, err error) {
	if s.personalIdle() != nil {
		return false, false, nil // no state: the empty agent
	}
	if s.Personal == nil {
		return false, false, errReplyNotifyNode
	}
	a := s.Personal.Current()
	if a == nil || !s.Personal.Pending() {
		return false, false, errReplyNotifyNode
	}
	if m := a.MainThreadID(ctx); m != "" && m == threadID {
		return false, true, nil
	}
	return a.OwnsNotification(ctx, threadID), false, nil
}

// personalRepeatOf is the agent's repeatOf for a main-conversation reply
// (G218): G168's cronops.RepeatedReply over the active path, so the reply
// notification no longer wakes Node. errReplyNotifyNode when the path
// cannot be read as Node reads it, or with ALMA_NODE_PERSONAL_NOTICES=1 or
// ALMA_NODE_PERSONAL_REPLY_NOTIFY=1.
func (s *Server) personalRepeatOf(ctx context.Context, threadID, messageID string) (string, error) {
	if os.Getenv(personalNoticesNodeKey) == "1" || os.Getenv("ALMA_NODE_PERSONAL_REPLY_NOTIFY") == "1" {
		return "", errReplyNotifyNode
	}
	path, ok := s.personalActivePath(ctx, threadID)
	if !ok {
		return "", errReplyNotifyNode
	}
	of, ok := cronops.RepeatedReply(path, messageID)
	if !ok {
		return "", errReplyNotifyNode
	}
	return of, nil
}
