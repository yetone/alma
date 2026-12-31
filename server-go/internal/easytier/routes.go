package easytier

import (
	"net/http"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

func (s *Supervisor) Register(r *router.Registry) {
	r.Handle(http.MethodGet, "/api/easytier/status", Group, false, s.handleStatus)
	r.Handle(http.MethodGet, "/api/easytier/config", Group, false, s.handleConfig)
	r.Handle(http.MethodPost, "/api/easytier/restart", Group, false, s.handleRestart)
}

func (s *Supervisor) handleStatus(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	httpx.JSON(w, r, http.StatusOK, s.Status(r.Context()))
	return nil
}

func (s *Supervisor) handleConfig(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	if !s.Enabled() {
		httpx.JSON(w, r, http.StatusNotFound, map[string]any{"error": "easytier is not enabled"})
		return nil
	}
	cfg, err := s.RedactedConfig()
	if err != nil {
		httpx.JSON(w, r, http.StatusInternalServerError, map[string]any{"error": RedactSecrets(err.Error())})
		return nil
	}
	httpx.JSON(w, r, http.StatusOK, cfg)
	return nil
}

func (s *Supervisor) handleRestart(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	if !s.Enabled() {
		httpx.JSON(w, r, http.StatusBadRequest, map[string]any{"error": "easytier is not enabled"})
		return nil
	}
	if err := s.Restart(); err != nil {
		httpx.JSON(w, r, http.StatusInternalServerError, map[string]any{"error": RedactSecrets(err.Error())})
		return nil
	}
	httpx.JSON(w, r, http.StatusOK, map[string]any{"ok": true})
	return nil
}
