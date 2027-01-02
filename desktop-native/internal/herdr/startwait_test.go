package herdr

import (
	"net/http"
	"testing"
	"time"
)

// A new chat's agent may take the server's whole wait to come up
// (postmortem/883): the API's usual minute would call it failed meanwhile.
func TestAgentStartOutlastsTheServersWait(t *testing.T) {
	via := http.DefaultTransport
	s := NewStore(BackendFor(LocalHostID, "http://127.0.0.1:1", "token"))
	s.Backend.HTTP = &http.Client{Timeout: time.Minute, Transport: via}
	b := s.patient(agentStartTimeout)
	if b.HTTP.Timeout < 120*time.Second || b.HTTP.Transport != via {
		t.Errorf("agent.start waits %v through %v", b.HTTP.Timeout, b.HTTP.Transport)
	}
	if s.Backend.HTTP.Timeout != time.Minute {
		t.Errorf("every other call waits %v now", s.Backend.HTTP.Timeout)
	}
}
