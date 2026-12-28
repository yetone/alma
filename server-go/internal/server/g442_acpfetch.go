package server

import (
	"context"
	"os"

	"github.com/yetone/alma/server-go/internal/acphost"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
)

// G442: POST /api/providers/:id/models/fetch for an ACP provider, the
// agent's session run by the Go ACP host as the provider test's is.

// acpDiscoverGo is providers' ACPDiscover hook: false while Node owns the
// ACP agents or where the provider is not one Go reads the same way, or where
// a background fetch would not run the user's Claude Code.
func (s *Server) acpDiscoverGo(ctx context.Context, row, linked *jsonx.Object,
	cli acpsession.ClaudeCliProbe) (func() ([]byte, error), string, bool) {
	host := s.ACP
	if host == nil {
		return nil, "", false
	}
	prep := acpPrepHost()
	prep.NoProbeStore = cli.Version != ""
	l, ok := acpDiscoverLaunch(ctx, row, linked, prep)
	if !ok {
		return nil, "", false
	}
	l.Background = cli.Version != ""
	if !l.Background {
		if row.Val("acpCommand") == "claude-code-acp" {
			cli = prep.UserClaudeVersion(ctx, l.Command, l.Args, l.APIEnv)
		}
		ctx = context.WithoutCancel(ctx)
	}
	if env, ok := prep.WithUserClaude(l.Command, l.Args, l.APIEnv, cli); ok {
		l.APIEnv = env
	} else if l.Background {
		return nil, "", false
	} else {
		cli.Version = ""
	}
	return func() ([]byte, error) { return host.DiscoverSession(ctx, l) }, cli.Version, true
}

// acpDiscoverLaunch is a discovery's launch; linked is row's API provider.
func acpDiscoverLaunch(ctx context.Context, row, linked *jsonx.Object, prep acpsession.Host) (acphost.ProbeLaunch, bool) {
	byID := func(context.Context, string) (*jsonx.Object, error) { return linked, nil }
	return acpLaunch(ctx, row, byID, prep, os.Getwd, true)
}

// acpClaudeVersionGo is providers' ACPClaudeVersion hook. It remembers no
// command it resolves: a check must not fix the next launch's.
func (s *Server) acpClaudeVersionGo(ctx context.Context, row, linked *jsonx.Object) (
	cli acpsession.ClaudeCliProbe) {
	if row.Val("acpCommand") != "claude-code-acp" {
		return cli
	}
	prep := acpPrepHost()
	prep.NoProbeStore = true
	l, ok := acpDiscoverLaunch(ctx, row, linked, prep)
	if !ok {
		return cli
	}
	return prep.UserClaudeVersion(ctx, l.Command, l.Args, l.APIEnv)
}

// codexCatalogFile is codexCatalogPath() as Node's process sees it.
func (s *Server) codexCatalogFile() string {
	return providers.CodexCatalogPath(s.nodeGetenv("CODEX_HOME"), s.nodeHome())
}
