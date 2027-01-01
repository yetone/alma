package herdr

// Dim on a chosen model. Its window takes the model when it starts, for a
// new session and for one it opens again, and keeps it from then on. Its own
// commands would not do: /models changes what every new session starts on
// too, and /effort has no word for a model's own level. So a running chat is
// switched by opening its session again on the other model.
//
// Dim doesn't start at all on a model it hasn't got, or with a level that
// model hasn't got: both are looked up in its own list first
// (herdrtranscript.DimModels).

import (
	"context"
	"errors"
	"log"
	"regexp"
	"slices"
	"strings"

	"github.com/yetone/alma/server-go/internal/herdrtranscript"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// dimModelFlags are the flags a Dim's model is chosen with.
var dimModelFlags = []string{"--model", "--provider", "--effort"}

// dimNumbered is a provider a person added to their Dim: no other Dim has it.
var dimNumbered = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// dimFreshTitle is a Dim's terminal title before the first message of a
// conversation; with it the title has the message, then the session's name.
const dimFreshTitle = "DIM"

func dimRefused(message string) error {
	return &RPCError{Code: "dim_model", Message: message}
}

// dimListed is Dim's list as the picker shows it.
func dimListed(db string) []AgentModel {
	models := []AgentModel{}
	for _, m := range herdrtranscript.DimModels(db) {
		a := AgentModel{ID: m.ID, Label: m.Label, Group: m.ProviderName, Efforts: OrderEfforts(m.Efforts), HasEfforts: true, DefaultEffort: m.DefaultEffort}
		if a.Label == "" {
			a.Label = m.Model
		}
		if a.Group == "" {
			a.Group = m.Provider
		}
		models = append(models, a)
	}
	return models
}

// dimModelsOf is the models of the Dim a folder's agents run as. Inside a
// WSL distro it is another Dim, whose list isn't read.
func dimModelsOf(roots AgentConfigRoots) []AgentModel {
	if roots.Wsl != "" {
		return []AgentModel{}
	}
	return dimListed(herdrtranscript.DimDb(roots.Env["DIMCODE_HOME"], rootsHome(roots)))
}

// dimCurrent is what a new Dim starts on.
func dimCurrent(roots AgentConfigRoots, models []AgentModel) AgentCurrent {
	if roots.Wsl != "" {
		return AgentCurrent{}
	}
	c := AgentCurrent{Model: herdrtranscript.DimStartModel(herdrtranscript.DimDb(roots.Env["DIMCODE_HOME"], rootsHome(roots)))}
	if m := findAgentModel(models, c.Model); m != nil {
		c.Effort = m.DefaultEffort
	}
	return c
}

// DimChats is what the call router switches Dim's model with.
type DimChats struct {
	// Db is where this computer's Dim keeps its models and sessions.
	Db func() string
	// Reopen opens the session of a pane again with flags added.
	Reopen func(pane, session string, flags []string) error
}

// DimChats is the service's: the real Dim, and a restart of the pane.
func (s *Service) DimChats() *DimChats {
	return &DimChats{
		Db: func() string {
			roots := s.modelRoots("")
			return herdrtranscript.DimDb(roots.Env["DIMCODE_HOME"], rootsHome(roots))
		},
		Reopen: func(pane, session string, flags []string) error {
			h := &hubSession{s: s, ctx: context.Background(), opensWith: flags}
			run, mine := s.restartOnce(h, pane, func() (string, error) {
				return h.restartAgentWithFallback(pane, "", "dim", session)
			})
			if !mine {
				return dimRefused("This chat is being opened again. Try once more when it is back")
			}
			<-run.done
			if run.err != nil && !errors.Is(run.err, errHubDefer) {
				log.Printf("[herdr] dim model of %s: %v", pane, run.err)
			}
			return run.err
		},
	}
}

// dimFind is the model an id names: as the picker lists it, with Dim's own
// id of its provider, or alone when only one provider has it.
func dimFind(models []herdrtranscript.DimModel, id string) *herdrtranscript.DimModel {
	for _, same := range []func(herdrtranscript.DimModel) bool{
		func(m herdrtranscript.DimModel) bool { return m.ID == id || m.Provider+"/"+m.Model == id },
		func(m herdrtranscript.DimModel) bool { return strings.EqualFold(m.ID, id) },
	} {
		if i := slices.IndexFunc(models, same); i >= 0 {
			return &models[i]
		}
	}
	var only *herdrtranscript.DimModel
	for i := range models {
		if strings.EqualFold(models[i].Model, id) {
			if only != nil {
				return nil
			}
			only = &models[i]
		}
	}
	return only
}

func dimNoModel(id string) error {
	return dimRefused("Dim has no model " + id + ": pick one from its list, or add it in Dim with /providers first")
}

func dimNoEffort(m *herdrtranscript.DimModel, effort string) error {
	if len(m.Efforts) == 0 {
		return dimRefused(m.ID + " has no thinking levels")
	}
	return dimRefused("The thinking levels of " + m.ID + " are " + strings.Join(OrderEfforts(m.Efforts), ", ") + ", not " + effort)
}

// dimFlags is a model and a level ("": the model's own) as Dim takes them.
func dimFlags(m *herdrtranscript.DimModel, effort string) []string {
	out := []string{"--provider", m.Provider, "--model", m.Model}
	if effort != "" {
		out = append(out, "--effort", effort)
	}
	return out
}

// dimStart is agent.start's arguments for a Dim on a chosen model or level
// (changed=false: as they came).
func (r *CallRouter) dimStart(p *jsonx.Object) (args []string, changed bool, err error) {
	if kind, _ := strAt(p, "kind"); r.Dim == nil || kind != "dim" {
		return nil, false, nil
	}
	given := stringList(p.Val("args"))
	if provider, _ := cutArg(given, "--provider"); provider != "" {
		return nil, false, nil // Dim's own words
	}
	model, rest := cutArg(given, "--model")
	effort, rest := cutArg(rest, "--effort")
	if model == "" && effort == "" {
		return nil, false, nil
	}
	db := r.Dim.Db()
	models := herdrtranscript.DimModels(db)
	paneID, _ := strAt(p, "pane_id")
	if address := r.remoteAddress(paneID); address != "" {
		return dimStartOn(MachineOf(address), models, model, effort, rest)
	}
	if model == "" {
		model = herdrtranscript.DimStartModel(db)
	}
	if len(models) == 0 || model == "" {
		return nil, false, nil // nothing known of it: Dim says what it thinks
	}
	m := dimFind(models, model)
	if m == nil {
		return nil, false, dimNoModel(model)
	}
	if effort != "" && !slices.Contains(m.Efforts, effort) {
		return nil, false, dimNoEffort(m, effort)
	}
	return append(dimFlags(m, effort), rest...), true, nil
}

// dimStartOn is dimStart on another of Herdr Core's machines: only the
// providers Dim comes with are the same ones there.
func dimStartOn(machine string, models []herdrtranscript.DimModel, model, effort string, rest []string) ([]string, bool, error) {
	if model == "" {
		return nil, false, nil
	}
	provider, name, ok := strings.Cut(model, "/")
	if m := dimFind(models, model); m != nil {
		provider, name = m.Provider, m.Model
	} else if !ok {
		return nil, false, nil
	}
	if dimNumbered.MatchString(provider) {
		return nil, false, dimRefused(model + " is a model of this computer's Dim. Choose one with /models in the chat on " + machine)
	}
	return append(dimFlags(&herdrtranscript.DimModel{Provider: provider, Model: name}, effort), rest...), true, nil
}

// dimPrompt is `/model <provider/model>` or `/effort <level>` sent to a Dim:
// its session is opened again on them (done=false: the message goes to the
// agent as typed).
func (r *CallRouter) dimPrompt(p *jsonx.Object) (done bool, err error) {
	if r.Dim == nil {
		return false, nil
	}
	text, _ := strAt(p, "text")
	word, to, _ := strings.Cut(strings.TrimSpace(text), " ")
	if to = strings.TrimSpace(to); to == "" || (word != "/model" && word != "/effort") {
		return false, nil
	}
	target, _ := strAt(p, "target")
	pane := r.paneNow(target)
	if pane == nil || (pane.Val("agent") != "dim" && pane.Val("display_agent") != "dim") {
		return false, nil
	}
	if address := r.remoteAddress(target); address != "" {
		return true, dimRefused("Dim's model can't be switched here on " + MachineOf(address) + ". Use /models in its terminal")
	}
	if status, _ := pane.Val("agent_status").(string); status == "working" || status == "blocked" {
		return true, dimRefused("Dim is at work. Switch its model when it has finished")
	}
	if dimPaneTitle(pane) == "" {
		// Its title says which session it has open.
		return true, dimRefused("Dim is starting. Switch its model in a moment")
	}
	session, _ := routeField(pane, "agent_session", "value").(string)
	if session == "" {
		return true, dimRefused("Send Dim a message first, then switch its model")
	}
	db := r.Dim.Db()
	models := herdrtranscript.DimModels(db)
	was, wasEffort := herdrtranscript.DimSessionModel(session, db)
	if word == "/effort" {
		m := dimFind(models, was)
		if m == nil {
			return true, dimRefused("Choose a model first")
		}
		effort := strings.ToLower(to)
		if effort == "default" {
			effort = ""
		} else if !slices.Contains(m.Efforts, effort) {
			return true, dimNoEffort(m, effort)
		}
		if effort == wasEffort {
			return true, nil
		}
		return true, r.Dim.Reopen(target, session, dimFlags(m, effort))
	}
	m := dimFind(models, to)
	if m == nil {
		return true, dimNoModel(to)
	}
	if m.ID == was {
		return true, nil
	}
	effort := ""
	if slices.Contains(m.Efforts, wasEffort) {
		effort = wasEffort // the level stays when the new model has it
	}
	return true, r.Dim.Reopen(target, session, dimFlags(m, effort))
}
