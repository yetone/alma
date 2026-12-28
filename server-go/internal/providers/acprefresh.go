package providers

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	acpModelsFirst = 20 * time.Second
	acpModelsEvery = 30 * time.Minute
)

// ACPModels fetches a Claude Code provider's model list again when Claude
// Code was upgraded (alma#365: one with Opus 5.6 kept showing 5.5). Listing
// starts a throwaway agent, so it goes by Claude Code's version, not by time.
type ACPModels struct {
	Service *Service
	// failed is, by provider, the version and acpState whose agent gave no
	// list, not to start it again at every check.
	failed map[string]string
}

// Run checks soon after launch, then for upgrades made while Alma runs.
func (m *ACPModels) Run(ctx context.Context, ready func(ctx context.Context) error) {
	if ready(ctx) != nil {
		return
	}
	timer := time.NewTimer(acpModelsFirst)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		m.Refresh(ctx)
		timer.Reset(acpModelsEvery)
	}
}

// Refresh fetches the lists whose Claude Code changed, one agent at a time.
func (m *ACPModels) Refresh(ctx context.Context) {
	s := m.Service
	db, err := s.db()
	if err != nil || !s.acpFetchInGo() || s.ACPClaudeVersion == nil {
		return
	}
	rows, err := allProviders(ctx, db)
	if err != nil {
		return
	}
	if m.failed == nil {
		m.failed = map[string]string{}
	}
	for _, p := range rows {
		id, _ := p.Val("id").(string)
		m.refresh(ctx, db, id)
	}
}

// refresh is FetchModels' ACP half with nobody asking: whatever goes wrong,
// the list there is stays.
func (m *ACPModels) refresh(ctx context.Context, db *sql.DB, id string) {
	s := m.Service
	p, linked, state, err := acpState(ctx, db, id) // now: the agents before this one took time
	stored, _ := p.Val("availableModels").([]any)
	if err != nil || p.Val("type") != "acp" || p.Val("enabled") == false || len(stored) == 0 {
		return // the desktop app fetches the first list
	}
	if ids, err := existingModelMap(stored); err != nil || len(ids) != len(stored) || ids[""] != nil {
		return // an ID twice, or none: a merge could drop what the user set on one
	}
	cli := s.ACPClaudeVersion(ctx, p, linked)
	version, from := cli.Version, listVersion(stored)
	if version == "" || m.failed[id] == version+state {
		return
	}
	delete(m.failed, id)
	if version == from || (from == "" && linked != nil) { // maybe linked's list
		return
	}
	if _, _, now, err := acpState(ctx, db, id); err != nil || now != state {
		return // turned off, say, while the version was read
	}
	list, er, err := s.fetchACP(ctx, db, p, linked, cli)
	if ctx.Err() != nil || httpx.DeferWhy(err) == noACPLaunch {
		return
	}
	if err != nil || er != nil || len(list) == 0 {
		m.failed[id] = version + state
		// Not what the agent said: that may quote a key.
		log.Printf("[ACP] Claude Code %s listed no models for provider %s; its list stays", version, id)
		return
	}
	cur, err := s.storeRefreshed(ctx, db, id, state, list)
	if err != nil { // tried again at the next check
		log.Printf("[ACP] Could not store the models of provider %s: %v", id, err)
		return
	}
	s.broadcast("provider_updated", cur)
	stored, _ = cur.Val("availableModels").([]any)
	log.Printf("[ACP] Claude Code is now %s: provider %s has %d models", version, id, len(stored))
}

// listVersion is the Claude Code a stored list came from: "" when no model
// has one, or they differ.
func listVersion(stored []any) string {
	version := ""
	for _, e := range stored {
		m, _ := jsonx.AsObject(e)
		if v, _ := m.Val("claudeCodeVersion").(string); version == "" {
			version = v
		} else if v != "" && v != version {
			return ""
		}
	}
	return version
}

// storeRefreshed merges list into provider id's models, unless it is no
// longer in the state its agent was started in.
func (s *Service) storeRefreshed(ctx context.Context, db *sql.DB, id, state string,
	list []fetched) (*jsonx.Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	cur, _, now, err := acpState(ctx, tx, id)
	if err == nil && now != state {
		err = errors.New("it was changed meanwhile")
	}
	if err != nil {
		return nil, err
	}
	existing, err := existingModelMap(cur.Val("availableModels"))
	if err != nil {
		return nil, err
	}
	models := keepUserModels(mergeFetched("acp", list, existing, cur), cur)
	cur.Set("availableModels", models)
	const update = `update "providers" set "available_models" = ? where "providers"."id" = ?`
	if _, err := tx.ExecContext(ctx, update, jsonx.MarshalString(models), id); err != nil {
		return nil, err
	}
	return cur, tx.Commit()
}

// keepUserModels adds to merged what only a fetch the user asked for may drop:
// a model's API format, that it was added by hand though the agent offers it
// too, and a model the user set up that the agent no longer offers.
func keepUserModels(merged []*jsonx.Object, row *jsonx.Object) []any {
	stored, _ := row.Val("availableModels").([]any)
	out := make([]any, len(merged))
	byID := make(map[string]*jsonx.Object, len(merged))
	for i, m := range merged {
		out[i], byID[m.Val("id").(string)] = m, m
	}
	for _, e := range stored {
		m, _ := jsonx.AsObject(e)
		id, _ := m.Val("id").(string)
		if got := byID[id]; got != nil {
			copyIfPresent(got, m, "apiFormat") // an agent states none
			if jsonx.Truthy(m.Val("isManual")) {
				copyIfPresent(got, m, "name")
				copyIfPresent(got, m, "isManual")
			}
		} else if hasOwnSettings(m) || jsonx.Truthy(m.Val("apiFormat")) {
			m = m.Clone()
			m.Delete("claudeCodeVersion")
			out = append(out, m)
		}
	}
	return out
}
