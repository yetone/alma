package server

import (
	"net/http"

	"github.com/yetone/alma/server-go/internal/mcpgateway"
	"github.com/yetone/alma/server-go/internal/router"
)

// registerMCPGateway mounts /api/mcp-gateway/* on the local registry and wires
// the built-in OAuth 2.1 + Streamable HTTP /mcp surface to internal routes.
func (s *Server) registerMCPGateway(r *router.Registry) {
	gw := &mcpgateway.Service{
		DataDir:         s.cfg.DataDir,
		PublicPort:      s.cfg.PublicPort,
		InternalHandler: http.HandlerFunc(s.serve),
		Version:         s.serverVersion(),
	}
	gw.Register(r)
	s.MCPGateway = gw
}
