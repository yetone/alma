package herdr

// accounts_routes.go: /api/herdr/accounts, the further logins of Claude Code
// and Codex on this computer (accounts.go).

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

type agyLoginCacheEntry struct {
	at       time.Time
	signedIn bool
	email    string
}

var agyLoginCache struct {
	mu      sync.Mutex
	entries map[string]agyLoginCacheEntry
}

func invalidateAgentLoginCache(agent, dir string) {
	agyLoginCache.mu.Lock()
	defer agyLoginCache.mu.Unlock()
	delete(agyLoginCache.entries, agent+":"+filepath.Clean(dir))
}

// accountsJSON is what a menu that starts an agent needs of them.
func accountsJSON(list []AgentAccount) []any {
	out := make([]any, 0, len(list))
	for _, x := range list {
		out = append(out, obj("id", x.ID, "name", x.Name, "agent", x.Agent))
	}
	return out
}

func (s *Service) accountJSON(ctx context.Context, x AgentAccount) *jsonx.Object {
	in, email := accountLogin(x)
	if s != nil && s.AgentLoginStatus != nil && x.Dir != "" && (x.Agent == "agy" || !in) {
		cacheKey := x.Agent + ":" + filepath.Clean(x.Dir)
		agyLoginCache.mu.Lock()
		ent, ok := agyLoginCache.entries[cacheKey]
		agyLoginCache.mu.Unlock()
		if ok && time.Since(ent.at) < 30*time.Second {
			if x.Agent == "agy" || ent.signedIn {
				in, email = ent.signedIn, ent.email
			}
		} else {
			cin, cemail := s.AgentLoginStatus(ctx, x.Agent, x.Dir)
			agyLoginCache.mu.Lock()
			if agyLoginCache.entries == nil {
				agyLoginCache.entries = map[string]agyLoginCacheEntry{}
			}
			agyLoginCache.entries[cacheKey] = agyLoginCacheEntry{at: time.Now(), signedIn: cin, email: cemail}
			agyLoginCache.mu.Unlock()
			if x.Agent == "agy" || cin {
				in, email = cin, cemail
			}
		}
	}
	o := obj("id", x.ID, "name", x.Name, "agent", x.Agent, "dir", x.Dir, "signed_in", in)
	if email != "" {
		o.Set("email", email)
	}
	return o
}

func accountJSON(x AgentAccount) *jsonx.Object {
	return (*Service)(nil).accountJSON(context.Background(), x)
}

func (s *Service) accountsStore() *AgentAccounts {
	if s.Accounts != nil {
		return s.Accounts
	}
	if s.Runtime != nil {
		return s.Runtime.Accounts
	}
	return nil
}

// accountsList is GET /api/herdr/accounts: {accounts, found, off?}. found is
// the folders in the home folder that already hold another login; off is
// that nothing here can start on one (neither Herdr Core nor ACP accounts).
func (s *Service) accountsList(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	store := s.accountsStore()
	accounts, found := []any{}, []any{}
	if store != nil {
		for _, x := range store.List() {
			accounts = append(accounts, s.accountJSON(r.Context(), x))
		}
		for _, x := range store.Found() {
			o := s.accountJSON(r.Context(), x)
			o.Delete("id")
			found = append(found, o)
		}
	}
	out := obj("accounts", accounts, "found", found)
	if s.ACPAccounts && store != nil {
		defaults := jsonx.NewObject()
		for _, agent := range []string{"claude", "codex", "agy"} {
			in, email := s.defaultLoginJSON(r.Context(), store, agent)
			d := obj("signed_in", in)
			if email != "" {
				d.Set("email", email)
			}
			defaults.Set(agent, d)
		}
		out.Set("defaults", defaults)
	}
	if (s.Runtime == nil || s.Runtime.CoreSource == nil) && !s.ACPAccounts {
		out.Set("off", true)
	}
	httpx.JSON(w, r, http.StatusOK, out)
	return nil
}

func (s *Service) defaultLoginJSON(ctx context.Context, store *AgentAccounts, agent string) (signedIn bool, email string) {
	in, email := store.DefaultLogin(agent)
	if s != nil && s.AgentLoginStatus != nil && (agent == "agy" || !in) {
		cacheKey := agent + ":__default__:" + filepath.Clean(store.home)
		agyLoginCache.mu.Lock()
		ent, ok := agyLoginCache.entries[cacheKey]
		agyLoginCache.mu.Unlock()
		if ok && time.Since(ent.at) < 30*time.Second {
			if agent == "agy" || ent.signedIn {
				return ent.signedIn, ent.email
			}
		} else {
			cin, cemail := s.AgentLoginStatus(ctx, agent, "")
			agyLoginCache.mu.Lock()
			if agyLoginCache.entries == nil {
				agyLoginCache.entries = map[string]agyLoginCacheEntry{}
			}
			agyLoginCache.entries[cacheKey] = agyLoginCacheEntry{at: time.Now(), signedIn: cin, email: cemail}
			agyLoginCache.mu.Unlock()
			if agent == "agy" || cin {
				return cin, cemail
			}
		}
	}
	return in, email
}

// accountAdd is POST /api/herdr/accounts {agent, name, dir?}.
func (s *Service) accountAdd(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	b, ok := b88Body(r, body, over)
	if !ok {
		rpcError(w, r, 400, "bad_request", "expected a JSON object")
		return nil
	}
	store := s.accountsStore()
	if store == nil {
		rpcError(w, r, 503, "unavailable", "accounts store unavailable")
		return nil
	}
	x, err := store.Add(trimmedStr(b.Val("agent")), trimmedStr(b.Val("name")), trimmedStr(b.Val("dir")))
	return s.accountAnswer(w, r, x, err)
}

// accountRename is PUT /api/herdr/accounts/:id {name}.
func (s *Service) accountRename(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	b, ok := b88Body(r, body, over)
	if !ok {
		rpcError(w, r, 400, "bad_request", "expected a JSON object")
		return nil
	}
	store := s.accountsStore()
	if store == nil {
		rpcError(w, r, 503, "unavailable", "accounts store unavailable")
		return nil
	}
	x, err := store.Rename(router.Param(r, "id"), trimmedStr(b.Val("name")))
	return s.accountAnswer(w, r, x, err)
}

// accountRemove is DELETE /api/herdr/accounts/:id. The folder stays on disk.
func (s *Service) accountRemove(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	store := s.accountsStore()
	if store == nil {
		rpcError(w, r, 503, "unavailable", "accounts store unavailable")
		return nil
	}
	return s.accountAnswer(w, r, AgentAccount{}, store.Remove(router.Param(r, "id")))
}

// accountLoginRoute is POST /api/herdr/accounts/:id/login: launches the
// agent's isolated browser OAuth sign-in (`claude auth login`, `codex login`,
// or `agy login`).
func (s *Service) accountLoginRoute(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	store := s.accountsStore()
	if store == nil {
		rpcError(w, r, 503, "unavailable", "accounts store unavailable")
		return nil
	}
	x, ok := store.Get(router.Param(r, "id"))
	if !ok {
		rpcError(w, r, 400, "bad_request", "no such account")
		return nil
	}
	if s.AgentLogin == nil || accountVar(x.Agent) == "" {
		rpcError(w, r, 400, "unsupported", "interactive browser login is not available for this agent")
		return nil
	}
	if err := s.AgentLogin(r.Context(), x.Agent, x.Dir); err != nil {
		rpcError(w, r, 500, "login_failed", err.Error())
		return nil
	}
	invalidateAgentLoginCache(x.Agent, x.Dir)
	return s.accountAnswer(w, r, x, nil)
}

func (s *Service) accountAnswer(w http.ResponseWriter, r *http.Request, x AgentAccount, err error) error {
	var bad badAccount
	if errors.As(err, &bad) {
		rpcError(w, r, 400, bad.Code, bad.Msg)
		return nil
	}
	if err != nil {
		return err
	}
	// Every menu that starts an agent lists them, and the chats show them.
	if s.Runtime != nil && s.Runtime.Hub != nil {
		s.Runtime.Hub.Notify(obj("type", "accounts"))
		s.Runtime.Hub.Redecorate()
	}
	if x.ID == "" {
		httpx.JSON(w, r, http.StatusOK, obj("ok", true))
		return nil
	}
	httpx.JSON(w, r, http.StatusOK, obj("account", s.accountJSON(r.Context(), x)))
	return nil
}
