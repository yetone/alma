package app

// A new chat on a machine the server reaches over ssh: its models, logins
// and agents are those the Alma there has, as they are once the app is
// switched to that computer (hds_launch.go, hds_accounts.go).

import (
	"context"
	"net/http"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdsFarNewAgain is how long after a machine didn't answer it is asked again.
var hdsFarNewAgain = 5 * time.Second

// hdsFarNew is the Alma of the machine cr's workspace is on, nil without one
// to ask or before it has said it is there. Its logins are read on the way.
func (a *App) hdsFarNew(cr *hdsCreating) *herdr.Backend {
	if cr.ps == nil || cr.ps.sel == nil || cr.store == nil || cr.store.Backend == nil {
		return nil
	}
	if !a.hdFarHas(a.artSFor(true), cr.ps.sel) {
		return nil
	}
	b := a.hdg().hdFarBackend(cr.store.Backend, cr.ws.Machine)
	a.hdsFarLogins(cr, b)
	return b
}

// hdsFarLogins reads the logins on the machine b is, once a new chat; what
// the last one read shows until then.
func (a *App) hdsFarLogins(cr *hdsCreating, b *herdr.Backend) {
	if cr.farAsked || a.ctx == nil {
		return
	}
	cr.farAsked = true
	if cr.farAccounts == nil {
		cr.farAccounts = a.hds.farLogins[b.HostID]
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		r, err := b.Get(ctx, "/api/herdr/agents")
		a.update(func() {
			switch {
			case err != nil || r.Status >= http.StatusInternalServerError:
				time.AfterFunc(hdsFarNewAgain, func() { a.update(func() { cr.farAsked = false }) })
			case r.OK:
				cr.farAccounts = herdr.AccountsIn(r.JSON)
				if a.hds.farLogins == nil {
					a.hds.farLogins = map[string][]herdr.AgentAccount{}
				}
				a.hds.farLogins[b.HostID] = cr.farAccounts
			}
		})
	}()
}

// hdsInstalledFor is the agents on the computer ws is on, nil when that isn't
// known: a machine's as hdsAskMachineAgents last read them.
func (a *App) hdsInstalledFor(sel hdsSel, ws herdr.Workspace) []herdr.AgentKind {
	if ws.Machine == "" {
		return sel.State.Installed
	}
	return a.hds.ssh.kinds[hdsMachineKey(sel.Store, ws.Machine)]
}
