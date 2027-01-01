package app

// A card's executor is where its next task goes. Its execution points at
// the work already under way. Never use the current bot DM, room's newest
// goal or squad's latest operation in place of those ids.

import (
	"cmp"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"strings"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

type bdExecutor struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type bdExecution struct {
	bdExecutor
	Status      string `json:"status"`
	RunID       string `json:"runId,omitempty"`
	ThreadID    string `json:"threadId,omitempty"`
	GoalID      string `json:"goalId,omitempty"`
	TaskID      string `json:"taskId,omitempty"`
	OperationID string `json:"operationId,omitempty"`
	PaneID      string `json:"paneId,omitempty"`
	Result      string `json:"result,omitempty"`
	Error       string `json:"error,omitempty"`
}

func (x bdExecutor) kind() string { return cmp.Or(x.Kind, "agent") }

func (x bdExecutor) same(other bdExecutor) bool {
	return x.kind() == other.kind() && x.ID == other.ID
}

func (x bdExecutor) ready() bool {
	switch x.kind() {
	case "agent":
		return true
	case "bot", "room", "squad":
		return x.ID != ""
	}
	return false
}

func (cd *bdCard) executor() bdExecutor {
	if cd.Executor != nil {
		if cd.Executor.Kind == "" {
			// The server parks an invalid local record for repair.
			return bdExecutor{Kind: "unknown"}
		}
		return *cd.Executor
	}
	if cd.Execution != nil && cd.Execution.Kind != "" {
		return cd.Execution.bdExecutor
	}
	return bdExecutor{Kind: "agent"}
}

// A failed start without a native id can be corrected. A dependency-bound
// Room task can also be in To do, but is already linked and must stay so.
func (cd *bdCard) canLink() bool {
	if cd == nil || cd.Column != "todo" || cd.Chat != nil || cd.RunSummary != nil {
		return false
	}
	ex := cd.Execution
	return ex == nil || ex.Status == "failed" && ex.RunID == "" && ex.ThreadID == "" &&
		ex.GoalID == "" && ex.TaskID == "" && ex.OperationID == "" && ex.PaneID == ""
}

func (cd *bdCard) failure() string {
	if ex := cd.Execution; ex != nil && ex.Status == "failed" {
		return cmp.Or(ex.Error, cd.Error, i18n.T("board.executor.failed", "Failed"))
	}
	return cd.Error
}

func (cd *bdCard) result() string {
	reply := cd.LastReply
	if ex := cd.Execution; ex != nil && ex.Result != "" {
		reply = ex.Result
	}
	// A lost operation can use its debrief as the failure reason.
	// Keep the alert and show a separate result only if it adds detail.
	if reply != "" && strings.TrimSpace(reply) == strings.TrimSpace(cd.failure()) {
		return ""
	}
	return reply
}

func (cd *bdCard) canRetry() bool {
	if cd.Column == "done" {
		return false
	}
	if cd.Execution != nil {
		return cd.Execution.Status == "failed"
	}
	return cd.Error != "" && cd.canLink()
}

// An active goal and each task within it have independent identities.
// An operation on a different squad must never be opened by name alone.
func (st *bdState) linkedTarget(x bdExecutor, active string) *bdCard {
	if active == "" {
		return nil
	}
	for i := range st.cards {
		cd := &st.cards[i]
		ex := cd.Execution
		if ex == nil || !x.same(cd.executor()) {
			continue
		}
		if x.kind() == "room" && ex.GoalID == active && ex.TaskID == "" || x.kind() == "squad" && ex.OperationID == active {
			return cd
		}
	}
	return nil
}

// The host owns the set of possible targets. Load only the kind the person
// picked, and only in the board's own connection, including on remote boards.
type bdTarget struct {
	ID, Name, Note, Active, DMThreadID string
	paused                             bool
}

type bdTargetList struct {
	loading bool
	items   []bdTarget
	err     string
}

func (f *bdForm) chosenTarget() bdTarget {
	if f.executor.ID != "" && f.targets != nil {
		for _, t := range f.targets.items {
			if t.ID == f.executor.ID {
				return t
			}
		}
	}
	return bdTarget{}
}

// A refreshed list may no longer contain the previously selected owner.
func (f *bdForm) targetUnavailable() bool {
	return f.executor.kind() != "agent" && f.targets != nil && (f.targets.loading || f.targets.err != "" || f.chosenTarget().ID == "")
}

// A busy squad, busy room or paused room can still be saved for later.
func (f *bdForm) blocked() bool {
	t := f.chosenTarget()
	return t.paused || t.Active != ""
}

func (a *App) bdFetchTargets(st *bdState, kind string) ([]bdTarget, error) {
	var items []bdTarget
	switch kind {
	case "bot":
		var out api.BotsListResponse
		if err := a.bdCall(st, http.MethodGet, "/api/bots", nil, &out); err != nil {
			return nil, err
		}
		for _, b := range out.Bots {
			if b.ID == "" || !b.Enabled {
				continue
			}
			item := bdTarget{ID: b.ID, Name: cmp.Or(b.Name, b.Slug, b.ID)}
			if b.Slug != "" {
				item.Note = "@" + b.Slug
			}
			if b.DmThreadID != nil {
				item.DMThreadID = *b.DmThreadID
			}
			items = append(items, item)
		}
	case "room":
		var out struct {
			Rooms []api.BotRoom `json:"rooms"`
		}
		if err := a.bdCall(st, http.MethodGet, "/api/rooms", nil, &out); err != nil {
			return nil, err
		}
		for _, room := range out.Rooms {
			if room.ThreadID == "" {
				continue
			}
			var names []string
			for _, m := range room.Members {
				if m.Enabled {
					names = append(names, m.Name)
				}
			}
			item := bdTarget{ID: room.ThreadID, Name: cmp.Or(room.Title, room.ThreadID), Note: strings.Join(names, ", ")}
			item.paused = room.Paused || len(names) == 0
			if room.Paused {
				item.Note = i18n.T("board.executor.paused", "Room paused")
			} else if len(names) == 0 {
				item.Note = i18n.T("board.executor.noMembers", "No active members")
			}
			if g := room.Goal; g != nil && g.Status != "done" && g.Status != "cancelled" {
				item.Active = g.ID
			}
			items = append(items, item)
		}
	case "squad":
		var out struct {
			Squads []api.LegionSquad `json:"squads"`
		}
		if err := a.bdCall(st, http.MethodGet, "/api/legion/squads", nil, &out); err != nil {
			return nil, err
		}
		for _, s := range out.Squads {
			if s.ID == "" {
				continue
			}
			item := bdTarget{ID: s.ID, Name: cmp.Or(s.Name, s.ID), Note: lgFormation(s.Formation)}
			if s.Cwd != "" {
				item.Note += " · " + s.Cwd
			}
			if s.ActiveOp != nil {
				item.Active = s.ActiveOp.ID
			}
			items = append(items, item)
		}
	}
	return items, nil
}

func (a *App) bdLoadTargets(st *bdState, f *bdForm) {
	kind := f.executor.kind()
	list := &bdTargetList{loading: true}
	f.targets = list
	if a.bdBackend(st) == nil {
		list.loading, list.err = false, i18n.T("chat.notConnectedYet", "Not connected to the Alma server yet")
		return
	}
	go func() {
		items, err := a.bdFetchTargets(st, kind)
		a.update(func() {
			// A switch, a different card and a new request each have
			// their own list. A late answer changes only the old one.
			list.loading, list.items = false, items
			if err != nil {
				list.err = err.Error()
			}
		})
	}()
}

// Only new fields use the dispatch routes. An older server must reject a
// bot, room, squad, held or linked card before it can start a coding agent.
func bdCardPath(path string, m map[string]any) string {
	if m["executor"] != nil || m["hold"] != nil || m["link"] != nil {
		return path + "/dispatch"
	}
	return path
}

func (f *bdForm) taskBody() map[string]any {
	body := map[string]any{}
	if title := strings.TrimSpace(f.name); title != "" {
		body["title"] = title
	}
	if s := strings.TrimSpace(f.body); s != "" {
		body["body"] = s
	}
	if ids := f.staged(); len(ids) > 0 {
		body["attach"] = ids
	}
	return body
}

// Switching the picker keeps drafts in the form but never posts fields
// from a hidden configuration.
func (f *bdForm) cardBody(start bool) map[string]any {
	body := f.taskBody()
	if start {
		body["column"] = "doing"
	} else if f.hold || f.blocked() {
		body["hold"] = true
	}
	if f.executor.kind() != "agent" {
		body["executor"] = bdExecutor{Kind: f.executor.Kind, ID: f.executor.ID}
		return body
	}
	bdPutPlace(body, f.place)
	if f.agent != "" {
		body["agent"] = f.agent
	}
	if model := strings.TrimSpace(f.model); model != "" {
		body["model"] = model
	}
	if effort := strings.TrimSpace(f.effort); effort != "" {
		body["reasoningEffort"] = effort
	}
	if f.autopilotOn != (f.initialPolicy != nil && f.initialPolicy.Enabled) {
		body["autopilot"] = bdAutopilotPolicy{Enabled: f.autopilotOn}
	}
	return body
}

// Opening and closing a card must not materialize inherited policy or
// replace a CLI-authored one with just the subset the controls can edit.
func (f *bdForm) policyEdits(cd *bdCard, m map[string]any) {
	var before bdForm
	bdFillVerifyForm(&before, cd.Verify, f.initialPolicy, "", "")
	if v := bdFormVerifySpec(f); !reflect.DeepEqual(v, bdFormVerifySpec(&before)) {
		m["verify"] = v
	}
	if !f.autopilotOn && !before.autopilotOn {
		return
	}
	if pol := bdFormAutopilotPolicy(f); !reflect.DeepEqual(pol, bdFormAutopilotPolicy(&before)) {
		if pol == nil {
			pol = &bdAutopilotPolicy{Enabled: false}
		}
		m["autopilot"] = pol
	}
}

func (st *bdState) cardPolicy(cd *bdCard) *bdAutopilotPolicy {
	if cd != nil && cd.Autopilot != nil {
		return cd.Autopilot
	}
	if bd := st.board(); bd != nil {
		return bd.Autopilot
	}
	return nil
}

// bdSubmitLink adopts an execution in one mutation, even with auto-run on.
// In particular a draft must never briefly exist as an unlinked To do.
func (a *App) bdSubmitLink(st *bdState, cardID string, draft bool, link map[string]any, title string, done func(error)) {
	id, seq := st.boardID, st.addSeq
	path := bdPath(id, "cards", "dispatch")
	body := map[string]any{"link": link}
	if cardID != "" {
		cd := st.card(cardID)
		if !cd.canLink() || st.detail != cardID || st.acting != "" {
			done(errors.New(i18n.T("board.executor.unavailable", "This card is no longer available to link.")))
			return
		}
		path = bdPath("cards", cardID, "link")
		body = maps.Clone(link)
		for key, val := range st.cardEdits(cd) {
			if key == "title" || key == "body" {
				body[key] = val
			}
		}
	} else {
		if draft {
			if !st.adding || st.addForm.busy || st.addForm.uploading() {
				done(errors.New(i18n.T("board.executor.unavailable", "This card is no longer available to link.")))
				return
			}
			body = st.addForm.taskBody()
			body["link"] = link
		}
		if body["title"] == nil && title != "" {
			body["title"] = title
		}
	}
	a.bdMutateOf(st, http.MethodPost, path, body, func(_ *bdCard, _ string, err error) {
		if err == nil && st.boardID == id {
			if draft && st.addSeq == seq {
				st.adding = false
			}
			if cardID != "" && st.detail == cardID {
				st.detail = ""
			}
		}
		done(err)
	})
}

// bdHostApp follows the board even when the dock is showing the local
// board beside a remote conversation. A disconnected remote must not
// silently open settings or a bot on this computer instead.
func (a *App) bdHostApp(st *bdState) *App {
	if st.host == "" || st.host == herdr.LocalHostID {
		return a
	}
	if target := a.rcRoot().rcKid(st.host); target != nil && target.client != nil {
		return target
	}
	a.showToast(i18n.T("chat.notConnectedYet", "Not connected to the Alma server yet"))
	return nil
}

func (cd *bdCard) nativeRef() string {
	if ex := cd.Execution; ex != nil {
		switch {
		case ex.ThreadID != "":
			return "alma:" + ex.ThreadID
		case ex.PaneID != "":
			return "herdr:" + ex.PaneID
		}
	}
	if x := cd.executor(); x.kind() == "room" && x.ID != "" {
		return "alma:" + x.ID
	}
	if pane := bdDockChat(cd); pane != "" {
		return "herdr:" + pane
	}
	return ""
}

func (cd *bdCard) canOpen() bool {
	x := cd.executor()
	return cd.nativeRef() != "" || cd.RunSummary != nil || (x.ID != "" && (x.kind() == "squad" || x.kind() == "bot"))
}

func (a *App) bdOpenExecutor(st *bdState, cd *bdCard) {
	if !cd.canOpen() {
		return
	}
	st.detail = ""
	host := st.host
	if host == herdr.LocalHostID {
		host = ""
	}
	if ref := cd.nativeRef(); ref != "" {
		if strings.HasPrefix(ref, "alma:") && a.bdHostApp(st) == nil {
			return
		}
		a.lgOpenRefOn(host, ref)
		return
	}
	if cd.RunSummary != nil {
		if a.cvRoute() != bdRoute {
			a.bdDockOpenPage("")
		}
		a.bdOpenCardRuns(st, cd.ID)
		return
	}
	x := cd.executor()
	switch x.kind() {
	case "bot":
		if target := a.bdHostApp(st); target != nil {
			if target != a {
				a.rcRoot().rcPick(host, false)
			}
			target.openBotDM(x.ID)
		}
	case "squad":
		// A squad chosen before deploy is explicit. lgOpen would choose
		// the current project's squad, which can be a different one.
		root := a.rcRoot()
		if reg := root.hds.reg; reg != nil && reg.State().Selected != st.host {
			reg.Select(st.host)
		}
		root.lgUseHost(host)
		root.lgSelectOf(root.lgStateFor(host), x.ID)
		root.navigate(lgRoute)
		root.lgx().view = lgViewSquad
	}
}

// An explicit Autopilot start follows the edits. On an auto-run board
// park the card for that brief interval so the queue cannot claim it too.
func (a *App) bdStartEditedRun(st *bdState, cd *bdCard) {
	id := cd.ID
	m := st.cardEdits(cd)
	if len(m) == 0 {
		a.bdStartCardRun(st, id)
		return
	}
	if bd := st.board(); cd.Column == "todo" && bd != nil && bd.Parallel > 0 {
		m["hold"] = true
	}
	st.acting = "autopilot"
	a.bdMutateOf(st, http.MethodPatch, bdCardPath(bdPath("cards", id), m), m, func(_ *bdCard, startErr string, err error) {
		st.acting = ""
		if err != nil {
			a.pushToast(toastError, err.Error(), "")
			return
		}
		if startErr == "" {
			a.bdStartCardRun(st, id)
		}
	})
}
