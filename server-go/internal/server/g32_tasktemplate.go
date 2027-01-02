package server

// G32b: what the Task setup template built in Go (turns/task_template.go)
// reads from the server's state: the run_script switch, Settings → Agents'
// step budget and Fast pins, and the skills' offer gates.

import (
	"context"
	"errors"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/turns"
	"github.com/yetone/alma/server-go/internal/turntools"
)

func (s *Server) taskTemplateEnv(ctx context.Context) (*turns.TaskTemplateEnv, error) {
	if s.Settings == nil {
		return nil, errors.New("no settings")
	}
	env := &turns.TaskTemplateEnv{PTC: true, MaxSteps: settings.DefaultSubagentMaxSteps}
	st, err := s.Settings.Stored(ctx)
	if err != nil {
		return nil, err
	}
	// isPtcEnabled: advanced.programmaticToolCalling !== false.
	if st != nil {
		if adv, ok := jsonx.AsObject(st.Val("advanced")); ok && adv.Val("programmaticToolCalling") == false {
			env.PTC = false
		}
	}
	if turntools.RunScriptUnsupported() {
		env.PTC = false
	}
	agents, err := s.Settings.ManagedAgents(ctx)
	if err != nil {
		return nil, err
	}
	if n, ok := settings.NormalizeSubagentMaxSteps(agents.Val("subagentMaxSteps")); ok {
		env.MaxSteps = n
	}
	env.FastPin, _ = agents.Val("subagentFastMode").(string)
	if list, ok := agents.Val("profiles").([]any); ok {
		for _, v := range list {
			p, ok := jsonx.AsObject(v)
			if !ok {
				continue
			}
			id, _ := p.Val("id").(string)
			if pin, _ := p.Val("fastMode").(string); id != "" && pin != "" {
				if env.ProfileFast == nil {
					env.ProfileFast = map[string]string{}
				}
				env.ProfileFast[id] = pin
			}
		}
	}
	db := s.DB()
	env.Offered = func(name string) (bool, bool) {
		if !offerGated[strings.ToLower(name)] {
			return true, false
		}
		ok, _ := skillOfferGate(ctx, db, name)()
		return ok, true
	}
	return env, nil
}
