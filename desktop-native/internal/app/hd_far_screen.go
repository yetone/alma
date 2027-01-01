package app

// The screen, the simulators and the browser of a machine in Herdr Core's
// mesh. They are its own Alma's, as a paired computer's are, so the same
// pages show them: a machine goes by the id hdcSel.computer gives it,
// "host/machine" (a host's id has no "/"), wherever a computer's id keys
// what is kept of its screen.

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdFarSplit is the computer whose list a computer is in, and its name when
// it is a machine of that one's mesh.
func hdFarSplit(id string) (host, machine string) {
	host, machine, _ = strings.Cut(id, "/")
	return host, machine
}

// hdsScreenOf is the computer whose screen route shows, a machine's with its
// name (hdcSel.computer); "" for any other page.
func hdsScreenOf(route string) string {
	if h, p, ok := herdr.AgentsRoute(route); ok && p == "screen" {
		return h
	}
	return ""
}

// hdFarBackend reaches machine's own Alma behind b, the computer that has it
// in its mesh: the same one while b is, as a live view starts anew with
// another.
func (g *hdGlue) hdFarBackend(b *herdr.Backend, machine string) *herdr.Backend {
	id, base := b.HostID+"/"+machine, hdFarBase(b.Base, machine)
	if m := g.far[id]; m != nil && m.Base == base {
		return m
	}
	if g.far == nil {
		g.far = map[string]*herdr.Backend{}
	}
	m := &herdr.Backend{HostID: id, Base: base, HTTP: &http.Client{Timeout: 60 * time.Second}}
	g.far[id] = m
	return m
}

// hdtDevicePaneOf is the selection for what belongs to its computer and not
// its terminal: the simulators there, its browser and its screen.
func (a *App) hdtDevicePaneOf(sel *hdcSel) *hdtPane {
	tp := a.hdtPaneOf(sel)
	if sel.Machine == "" || tp.Backend == nil {
		return tp
	}
	g := a.hdg()
	key := sel.computer() + "\x00devices"
	d := g.panes[key]
	if d == nil {
		d = &hdtPane{}
		g.panes[key] = d
	}
	d.HostID, d.HostName, d.Remote, d.Backend = sel.computer(), sel.computerName(), true, g.hdFarBackend(tp.Backend, sel.Machine)
	return d
}

// hdFarOn is whether sel's chat runs on another computer whose own Alma can
// be asked: a machine's not before it has said so (hdFarHas).
func (a *App) hdFarOn(sel *hdcSel) bool {
	return sel.far() && (sel.Machine == "" || a.hdFarHas(a.artSFor(true), sel))
}

// hdFarShows is whether that computer has a screen to show here. A machine's
// is not offered before it has said so: it would come up and be gone again.
func (a *App) hdFarShows(sel *hdcSel) bool {
	if !a.hdFarOn(sel) || a.hdsNoDisplay(sel.computer()) {
		return false
	}
	return sel.Machine == "" || a.artSFor(true).hdFarOf(sel).health
}

// hdFarDisplay keeps what a machine's /api/health says of its desktop, as
// Store.loadDisplay does a paired computer's: with none, there is no screen
// to show (hdsNoDisplay).
func (a *App) hdFarDisplay(id string, health []byte) {
	var h struct {
		Display *bool `json:"display"`
	}
	if json.Unmarshal(health, &h) != nil {
		return
	}
	if none := h.Display != nil && !*h.Display; none != a.hdsNoDisplay(id) {
		a.rcRoot().hds.noDisplay[id] = none
		artPrefSet(hdsNoDisplayPref+id, none)
	}
}

// hdFarScreens are the machines of host's mesh whose screens Remote Desktop
// lists: those whose Alma has answered, and the one shown.
func (a *App) hdFarScreens(host string) []string {
	var ids []string
	add := func(id string) {
		if h, m := hdFarSplit(id); h == host && m != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for id, k := range a.artSFor(true).hdAlmas {
		if k.has {
			add(id)
		}
	}
	add(hdsScreenOf(a.cvRoute()))
	slices.Sort(ids)
	return ids
}
