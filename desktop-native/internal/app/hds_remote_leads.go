package app

// The leads of another computer. leadHub.all is GET /api/lead/all of this
// computer's Alma: the leads started here, those on another computer (with
// --computer) included. A lead started on that computer itself — `alma lead
// spawn` in one of its own herdr chats — is only in its own leads.json, so
// a Mac viewing a Mac mini listed the lead and its threads as rows side by
// side, where the Mac mini nests them (bot@telestargate). As with swarms
// (hds_swarms.go), the selected computer is asked for its own: every 20
// seconds, and two seconds after its tabs change (a spawn opens a tab).
// It goes by the tunnel's whole-API prefix (bdRemoteBase, as the boards
// do): the herdr prefix forwards herdr's own routes only, and refuses
// /api/lead/all.
//
// A machine of the selected list's mesh (`hc machine add`) is asked the same
// way, through its own Alma (hd_far.go): its chats are rows of that list.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdsLeadHost is what is known of one other computer's leads.
type hdsLeadHost struct {
	all  map[string]api.LeadSummary // by ref, as that computer has it
	at   time.Time                  // last asked
	tabs string                     // its tabs when last asked
	busy bool
	off  bool // its Alma has no leads
	be   *herdr.Backend
	// seen/seenKey: hdsSwarmHost.tabsOf's memo.
	tabMemo hdsSwarmHost
	// Of a list's computer: the machines of its mesh with chats in it, each
	// with its tabs, as of the tabs farTabs.
	far     []hdsLeadMachine
	farTabs string
	// Of a machine: its leads as teams of the list's panes, and that it
	// didn't answer, so that it isn't asked for a while.
	teams []hdsSwarmTeam
	none  bool
}

type hdsLeadMachine struct{ name, id, tabs string }

const hdsLeadEvery = 20 * time.Second

func (a *App) hdsLeadHostOf(id string) *hdsLeadHost {
	s := &a.hds
	if s.leadHosts == nil {
		s.leadHosts = map[string]*hdsLeadHost{}
	}
	h := s.leadHosts[id]
	if h == nil {
		h = &hdsLeadHost{}
		s.leadHosts[id] = h
	}
	return h
}

// hdsPollLeads asks the selected computer, when it is not this one, and the
// machines with chats in its list for their leads. Called each frame.
func (a *App) hdsPollLeads(sel hdsSel) {
	if sel.Host == nil || !sel.State.Connected || !sel.State.HerdrOnline {
		return
	}
	h := a.hdsLeadHostOf(sel.Host.ID)
	tabs := h.tabMemo.tabsOf(sel.State.Snapshot)
	if sel.Host.ID != herdr.LocalHostID {
		a.hdsAskLeads(h, tabs, "", func() *herdr.Backend {
			base := bdRemoteBase(sel.Host.ID)
			if base == "" {
				return nil
			}
			return &herdr.Backend{HostID: sel.Host.ID, Base: base, HTTP: &http.Client{Timeout: 30 * time.Second}}
		})
	}
	if h.farTabs != tabs {
		h.farTabs, h.far = tabs, hdsLeadMachines(sel.State.Snapshot, sel.Host.ID)
	}
	if sel.Store == nil || sel.Store.Backend == nil {
		return
	}
	for _, m := range h.far {
		a.hdsAskLeads(a.hdsLeadHostOf(m.id), m.tabs, m.name, func() *herdr.Backend {
			return a.hdg().hdFarBackend(sel.Store.Backend, m.name)
		})
	}
}

// hdsLeadMachines are the machines with tabs in hostID's list snap.
func hdsLeadMachines(snap herdr.Snapshot, hostID string) []hdsLeadMachine {
	on := map[string]string{}
	for _, w := range snap.Workspaces {
		if w.Machine != "" {
			on[w.ID] = w.Machine
		}
	}
	if len(on) == 0 {
		return nil
	}
	of := map[string]*herdr.Snapshot{}
	var names []string
	for _, t := range snap.Tabs {
		name := on[t.WorkspaceID]
		if name == "" {
			continue
		}
		if of[name] == nil {
			of[name] = &herdr.Snapshot{}
			names = append(names, name)
		}
		of[name].Tabs = append(of[name].Tabs, t)
	}
	out := make([]hdsLeadMachine, len(names))
	for i, name := range names {
		out[i] = hdsLeadMachine{name: name, id: hostID + "/" + name, tabs: hdsSwarmTabs(*of[name])}
	}
	return out
}

// hdsAskLeads asks one computer whose tabs are tabs for its leads, when it
// is time: the one h is of, reached by the backend reach gives, a machine
// of a mesh when machine names it.
func (a *App) hdsAskLeads(h *hdsLeadHost, tabs, machine string, reach func() *herdr.Backend) {
	if h.busy || h.off || h.none && time.Since(h.at) < hdFarNoneKeep {
		return
	}
	wait := hdsLeadEvery
	if tabs != h.tabs {
		wait = 0
		if !h.at.IsZero() {
			wait = hdsSwarmSoon
		}
	}
	if time.Since(h.at) < wait {
		return
	}
	if h.be == nil || machine != "" { // hdFarBackend keeps its own
		if h.be = reach(); h.be == nil {
			return
		}
	}
	h.busy, h.tabs = true, tabs
	be, parent := h.be, a.ctx
	if parent == nil {
		parent = context.Background()
	}
	soon := wait == hdsSwarmSoon
	go func() {
		if soon {
			time.Sleep(hdsSwarmSoon)
		}
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		r, err := be.Get(ctx, "/api/lead/all")
		a.update(func() {
			h.busy, h.at = false, time.Now()
			if machine != "" {
				h.none = err != nil || !r.OK
			}
			switch {
			case err != nil:
			case r.Status == 404 && machine == "":
				h.off = true // an Alma without leads
			case r.OK:
				if all, ok := hdsParseLeadAll(r.Raw); ok {
					h.all = all
					if machine != "" {
						h.teams = hdsFarLeadTeams(all, machine)
					}
				}
			}
		})
		time.AfterFunc(hdsLeadEvery+time.Second, func() { a.update(func() {}) })
	}()
}

// hdsParseLeadAll reads GET /api/lead/all: {leads: [LeadSummary]}, by ref.
func hdsParseLeadAll(raw []byte) (map[string]api.LeadSummary, bool) {
	var out struct {
		Leads []api.LeadSummary `json:"leads"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false
	}
	all := make(map[string]api.LeadSummary, len(out.Leads))
	for _, l := range out.Leads {
		if l.Ref != "" {
			all[l.Ref] = l
		}
	}
	return all, true
}

// hdsRemoteLeadTeams is hostID's own leads (from that computer's GET
// /api/lead/all) as teams of panes there. Its refs name its own chats
// herdr:<pane>, which here are hostID's; a ref naming another computer
// (herdr:<id>/<pane>) is not a chat of hostID's and is left out.
func hdsRemoteLeadTeams(all map[string]api.LeadSummary, hostID string) []hdsSwarmTeam {
	if len(all) == 0 || hostID == "" || hostID == herdr.LocalHostID {
		return nil
	}
	return hdsLeadTeams(all, herdr.LocalHostID)
}

// hdsFarLeadTeams is machine's own leads as teams of the panes of the list it
// is in: hc:t3 there is hc:<machine>/t3 here. A chat of another machine, or
// one Herdr Core hasn't got, isn't in the list by that name.
func hdsFarLeadTeams(all map[string]api.LeadSummary, machine string) []hdsSwarmTeam {
	here := func(pane string) string {
		id, ok := strings.CutPrefix(pane, "hc:")
		if !ok || id == "" || strings.Contains(id, "/") {
			return ""
		}
		return "hc:" + machine + "/" + id
	}
	var out []hdsSwarmTeam
	for _, t := range hdsLeadTeams(all, herdr.LocalHostID) {
		f := hdsSwarmTeam{Lead: here(t.Lead)}
		for _, p := range t.Panes {
			if p = here(p); p != "" {
				f.Panes = append(f.Panes, p)
			}
		}
		if f.Lead != "" && len(f.Panes) > 0 {
			out = append(out, f)
		}
	}
	return out
}

// hdsRemoteLeadTeamsOf is the teams of the selected computer's own leads,
// when it is another computer, and of the machines' in its list, as far as
// they have been read.
func (a *App) hdsRemoteLeadTeamsOf(sel hdsSel) []hdsSwarmTeam {
	if sel.Host == nil || a.hds.leadHosts == nil {
		return nil
	}
	h := a.hds.leadHosts[sel.Host.ID]
	if h == nil {
		return nil
	}
	teams := hdsRemoteLeadTeams(h.all, sel.Host.ID)
	for _, m := range h.far {
		if f := a.hds.leadHosts[m.id]; f != nil {
			teams = append(teams, f.teams...)
		}
	}
	return teams
}
