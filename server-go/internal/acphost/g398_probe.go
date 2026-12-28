package acphost

import (
	"context"
	"errors"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// ProbeLaunch is testProvider's ACP launch: the configured command (the
// name a start failure gives), the resolved spawn, Node's cwd, the auth
// method and the API env.
type ProbeLaunch struct {
	AcpCommand   string
	Command      string
	Args         []string
	Cwd          string
	AuthMethodID string
	APIEnv       map[string]*string
	// Launcher, Timeout and Purge are the model discovery's (G442): how
	// the command runs (npx gets a second try), each try's limit (0:
	// acpInitTimeoutMs), and the npx cache purge before that try.
	Launcher string
	Timeout  time.Duration
	Purge    func()
	// Background is a discovery nobody asked for: one try, the agent's
	// stderr kept off Alma's, its tree killed at once.
	Background bool
}

// ProbeSession is testProvider's ACP branch (G398): a throwaway agent, one
// session (no MCP servers), the models it offers counted, the agent ended.
// The error is the text the test shows: what the agent said when it would
// not start, a JSON-RPC error with its detail, else the error.
func (h *Host) ProbeSession(ctx context.Context, l ProbeLaunch) (int, error) {
	p := acp.NewProvider(acp.Settings{
		Command: l.Command, Args: l.Args, Env: h.mgr.LaunchEnv(l.Command, l.Args, l.APIEnv),
		Session:      jsjson.Obj("cwd", l.Cwd, "mcpServers", []any{}),
		AuthMethodID: l.AuthMethodID,
		Stderr:       h.d.Stderr,
		Spawn:        h.d.Spawn,
	})
	defer h.mgr.DisposeLoose(&acpsession.ModelAgent{Provider: p}, false)
	resp, err := p.InitSession(ctx, nil)
	if err != nil {
		if said := agentStartFailure(nodebridge.TurnACPConfig{Command: l.AcpCommand}, err); said != nil {
			return 0, said
		}
		var re *acp.RequestError
		if errors.As(err, &re) {
			return 0, errors.New(re.Detail())
		}
		return 0, err
	}
	return probeModelCount(resp), nil
}

// probeModelCount is the test's model count: the "model" config option's
// choices (modern ACP), else models.availableModels.
func probeModelCount(resp *jsjson.Object) int {
	if resp == nil {
		return 0
	}
	n := 0
	if v, _ := resp.Get("configOptions"); v != nil {
		if opts, ok := v.([]any); ok {
			var modelOpt *jsjson.Object
			for _, x := range opts {
				o, _ := x.(*jsjson.Object)
				if o == nil {
					continue
				}
				if c, _ := o.Get("category"); c == "model" {
					modelOpt = o
					break
				}
				if id, _ := o.Get("id"); modelOpt == nil && id == "model" {
					modelOpt = o
				}
			}
			if modelOpt != nil {
				if a, ok := getArray(modelOpt, "options"); ok {
					n = countSelectOptions(a)
				}
			}
		}
	}
	if n > 0 {
		return n
	}
	if v, _ := resp.Get("models"); v != nil {
		if o, _ := v.(*jsjson.Object); o != nil {
			if a, ok := getArray(o, "availableModels"); ok {
				return len(a)
			}
		}
	}
	return 0
}

func getArray(o *jsjson.Object, key string) ([]any, bool) {
	v, _ := o.Get(key)
	a, ok := v.([]any)
	return a, ok
}

// countSelectOptions counts flat choices and leaf choices inside
// SessionConfigSelectGroup objects ({group, options: [...]}) (X: @CNSA0422).
func countSelectOptions(opts []any) int {
	n := 0
	for _, x := range opts {
		if o, ok := x.(*jsjson.Object); ok {
			if g, ok := getArray(o, "options"); ok {
				n += len(g)
				continue
			}
		}
		n++
	}
	return n
}
