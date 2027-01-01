package herdr

// The archived list's past sessions (index.ts pastChats, archivedCount,
// archiveChanged, notePastReopened): the sessions on disk for the
// workspaces' folders that no tab holds and that aren't on the list.

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

type pastCache struct {
	at    float64
	chats []*jsonx.Object
}

// NotePastReopened keeps a past session just opened again off the list
// until its tab's snapshot holds it.
func (r *Runtime) NotePastReopened(chat *jsonx.Object) {
	r.pastMu.Lock()
	defer r.pastMu.Unlock()
	if r.reopenedPast == nil {
		r.reopenedPast = map[string]float64{}
	}
	r.reopenedPast[archiveKey(chat.Val("agent"), chat.Val("session"))] = r.o.Now()
	r.past = nil
}

func (r *Runtime) codexHomes() []string {
	if r.o.CodexHomes != nil {
		return r.o.CodexHomes()
	}
	osHome, _ := os.UserHomeDir()
	return herdrtranscript.CodexHomes(r.o.Home, osHome, r.o.Getenv("CODEX_HOME"), herdrtranscript.SeenCodexHomes())
}

// pastSkipLocked are the sessions that are no past chats: those on the list
// or hidden from it, those a tab holds, and those just opened again.
func (r *Runtime) pastSkipLocked(snap any, now float64) map[string]bool {
	skip := r.Archive.KnownSessions()
	for key, at := range r.reopenedPast {
		if now-at > 120_000 {
			delete(r.reopenedPast, key)
		} else {
			skip[key] = true
		}
	}
	for _, p := range objsIn(ccGet(snap, "panes")) {
		session, _ := routeField(p, "agent_session", "value").(string)
		if agent := resumableAgentOf(p); agent != "" && session != "" {
			skip[agent+"\n"+session] = true
		}
	}
	return skip
}

// PastChats is pastChats(): the past sessions as archived-list rows,
// cached for half a minute. Only this computer's folders: a remote
// workspace's sessions are on its host (farpast.go).
func (r *Runtime) PastChats() []*jsonx.Object {
	now := r.o.Now()
	r.pastMu.Lock()
	defer r.pastMu.Unlock()
	if r.past != nil && now-r.past.at < 30_000 {
		return r.past.chats
	}
	chats := []*jsonx.Object{}
	func() {
		defer func() {
			if e := recover(); e != nil {
				log.Printf("[herdr] past sessions: %v", e)
			}
		}()
		snapV := r.snapshot()
		skip := r.pastSkipLocked(snapV, now)
		snap, ok := parseSnap(snapV)
		if !ok {
			panic(fmt.Errorf("the snapshot is not one"))
		}
		var workspaces []PastFolder
		for _, w := range listWorkspaces(snap) {
			if w.folder == "" || !filepath.IsAbs(w.folder) {
				continue
			}
			if _, err := os.Stat(w.folder); err != nil {
				continue
			}
			workspaces = append(workspaces, PastFolder{WorkspaceID: w.id, Workspace: w.label, Folder: w.folder})
		}
		dirs := r.o.ClaudeDirs()
		chats = PastChats(workspaces, PastFinders{
			Claude: func(f string) []PastSession { return ClaudePastSessions(dirs, f, now, PastPerFolder) },
			Codex: func(fs []string) map[string][]PastSession {
				return CodexPastSessions(r.codexHomes(), fs, now, PastPerFolder)
			},
			Agy: func(fs []string) map[string][]PastSession {
				return AgyPastSessions(herdrtranscript.AgyDataDirs(r.o.Home, r.o.Getenv), fs, now, PastPerFolder)
			},
		}, skip)
	}()
	r.past = &pastCache{at: now, chats: chats}
	return chats
}

// ArchivedCount is archivedCount(): what the archived list holds, the
// archived chats, the past sessions, and the other computers' (farmerge.go).
func (r *Runtime) ArchivedCount() int {
	return r.Archive.Count() + len(r.PastChats()) + r.farMerges().archived() + len(r.farPastChats(context.Background(), false))
}

// ArchiveChanged tells every client how many chats are archived, and the other
// computers' Almas that this one's archive is another one.
func (r *Runtime) ArchiveChanged() {
	r.pastMu.Lock()
	r.past = nil
	r.pastMu.Unlock()
	r.archiveTurn(1)
	r.archivesCounted()
}

// archiveTurn is a number that grows by more each time this computer's own
// archive changed; it starts at the time, not where it was before a restart.
func (r *Runtime) archiveTurn(more int64) string {
	r.archiveTurns.CompareAndSwap(0, time.Now().UnixMilli())
	return strconv.FormatInt(r.archiveTurns.Add(more), 10)
}

// archivesCounted tells every client how many chats are archived, on this
// computer and the others.
func (r *Runtime) archivesCounted() {
	r.Hub.Notify(obj("type", "archived", "count", float64(r.ArchivedCount())))
}
