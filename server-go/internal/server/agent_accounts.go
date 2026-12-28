package server

import (
	"github.com/yetone/alma/server-go/internal/herdr"
)

// initAgentAccounts ensures the server always has a shared AgentAccounts store
// (reusing herdrRT.Accounts when the Go herdr runtime is active, otherwise
// reading the same accounts.json directly) so ACP sessions, quotas and
// /api/herdr/accounts work even without Herdr Core.
func (s *Server) initAgentAccounts() {
	if s.herdrRT != nil && s.herdrRT.Accounts != nil {
		s.agentAccounts = s.herdrRT.Accounts
	} else {
		home := s.nodeHome()
		file := ""
		if s.nodeGetenv("ALMA_HERDR_SESSION") == "" {
			file = herdr.DefaultAccountsFile(home, s.nodeGetenv("ALMA_HERDR_SHARED_DIR"))
		}
		s.agentAccounts = herdr.NewAgentAccounts(file, home, nil)
	}
	if s.herdrSvc != nil {
		s.herdrSvc.Accounts = s.agentAccounts
		s.herdrSvc.ACPAccounts = s.ACP != nil
	}
}

// AgentAccounts returns the shared multi-account store, or nil if unset.
func (s *Server) AgentAccounts() *herdr.AgentAccounts {
	if s.agentAccounts != nil {
		return s.agentAccounts
	}
	if s.herdrRT != nil {
		return s.herdrRT.Accounts
	}
	return nil
}
