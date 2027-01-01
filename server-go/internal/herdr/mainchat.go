package herdr

// Which chat a chat is listed under, for a computer that views this one
// through hc. The agents a lead or a swarm's coordinator started sit under
// its row in every client. hc knows that for a terminal started with a
// parent; for the others only this Alma's own files (swarms/, leads.json)
// do, and those are asked of the computer a client has picked. A computer
// viewing this one through hc has its terminals among its own, with no Alma
// to ask: the same agents were rows of their own there, beside the chat that
// started them. So the relation goes on the terminal, as a label, and every
// Alma reads it off: the snapshot's parent_pane_id says it to every client.

import (
	"log"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	// LeadLabel is the terminal label naming the terminal its chat is
	// listed under, by its address on the computer both are on.
	LeadLabel = "alma.lead"

	// mainChatKey is, on a terminal of one Snapshot, the whole address of
	// the running terminal its chat is listed under. parentIn takes it
	// before hc's parent, which is an address on the terminal's own
	// computer.
	mainChatKey = "alma_main_chat"

	// mainChatsMS is how long an answer of MainChats is good.
	mainChatsMS = 2_000
	// mainChatsWait is how long a snapshot waits for one: the services
	// asked may be at work under their locks.
	mainChatsWait = 200 * time.Millisecond
	// leadLabelRetryMS is when a label hc didn't take is written again.
	leadLabelRetryMS = 60_000
)

// mainChats keeps what CoreSource.MainChats last answered, and the labels
// written from it.
type mainChats struct {
	mu      sync.Mutex
	by      map[string]string
	at      float64
	asked   bool
	running bool
	wrote   map[string]leadWrote // by terminal
}

type leadWrote struct {
	lead string
	at   float64
}

// mainChatsNow is MainChats' answer, at most mainChatsMS old unless it takes
// longer than mainChatsWait to give.
func (s *CoreSource) mainChatsNow() map[string]string {
	ask := s.MainChats
	if ask == nil {
		return nil
	}
	m := &s.mains
	now := s.now()
	m.mu.Lock()
	if m.running || m.asked && now-m.at < mainChatsMS && now >= m.at {
		defer m.mu.Unlock()
		return m.by
	}
	m.asked, m.running, m.at = true, true, now
	m.mu.Unlock()
	done := make(chan struct{})
	s.async(func() {
		defer close(done)
		var by map[string]string
		defer func() {
			m.mu.Lock()
			m.by, m.running = by, false
			m.mu.Unlock()
		}()
		by = ask()
	})
	late := time.NewTimer(mainChatsWait)
	defer late.Stop()
	select {
	case <-done:
	case <-late.C:
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.by
}

// noteMainChats notes on each terminal (a clone of the snapshot's) the one
// its chat is listed under: by MainChats, else by its label, which another
// computer's Alma put there. A lead that isn't running leaves what hc says.
func (s *CoreSource) noteMainChats(terminals []*jsonx.Object) {
	mains := s.mainChatsNow()
	live := make(map[string]bool, len(terminals))
	for _, t := range terminals {
		if isLiveTerminal(t) {
			live[addressOf(t)] = true
		}
	}
	missing := map[string]string{}
	for _, t := range terminals {
		address := addressOf(t)
		if !live[address] {
			continue
		}
		machine := ""
		if i := strings.LastIndexByte(address, '/'); i > 0 {
			machine = address[:i+1]
		}
		had, _ := labelOf(t, LeadLabel)
		if lead := mains[coreID(address)]; isCoreID(lead) {
			lead = fromCoreID(lead)
			if !live[lead] || lead == address {
				continue
			}
			if machine == "" && !strings.Contains(lead, "/") && had != lead && t.Val("parent") != lead {
				missing[address] = lead
			}
			t.Set(mainChatKey, lead)
			continue
		}
		if had != "" && !strings.Contains(had, "/") && machine+had != address && live[machine+had] {
			t.Set(mainChatKey, machine+had)
		}
	}
	s.labelLeads(missing)
}

// labelLeads writes the leads (by terminal) on their terminals, each once
// unless hc still has none a minute later. A label is never taken off: a
// second Alma on this computer, with other files, would undo the first's.
func (s *CoreSource) labelLeads(leads map[string]string) {
	m := &s.mains
	now := s.now()
	m.mu.Lock()
	maps.DeleteFunc(m.wrote, func(address string, _ leadWrote) bool { return leads[address] == "" })
	for address, lead := range leads {
		if w, ok := m.wrote[address]; ok && w.lead == lead && now-w.at < leadLabelRetryMS {
			delete(leads, address)
			continue
		}
		if m.wrote == nil {
			m.wrote = map[string]leadWrote{}
		}
		m.wrote[address] = leadWrote{lead, now}
	}
	m.mu.Unlock()
	if len(leads) == 0 {
		return
	}
	s.async(func() {
		for address, lead := range leads {
			if _, err := s.client.Call("terminal.label", obj("terminal", address, "labels", obj(LeadLabel, lead)), 3*time.Second); err != nil {
				log.Printf("[herdr-core] label %s with its lead %s: %v", address, lead, err)
			}
		}
	})
}
