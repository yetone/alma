package server

import (
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/geminiweb"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/toolgen"
	"github.com/yetone/alma/server-go/internal/turns"
)

// registerGeminiWeb mounts /api/gemini-web/* and hooks the built-in
// gemini-web provider type into the Go turn runner and provider tests.
func (s *Server) registerGeminiWeb(r *router.Registry, completionRunner *turns.Runner) {
	eng := &geminiweb.Engine{
		DataDir: s.cfg.DataDir,
		BaseURL: "http://127.0.0.1:" + strconv.Itoa(s.cfg.PublicPort),
		HubFn: func() geminiweb.ChromeHub {
			if s.Chrome == nil {
				return nil
			}
			return s.Chrome
		},
	}
	eng.OnChromeTab = func(tabID string) {
		if s.ChromeLive != nil {
			if id, err := strconv.ParseInt(strings.TrimSpace(tabID), 10, 64); err == nil && id > 0 {
				s.ChromeLive.RememberTab(id)
			}
		}
	}
	eng.Register(r)
	s.GeminiWeb = eng
	factory := func(threadID, modelID string) (provider.LanguageModel, error) {
		return &geminiweb.Provider{ID: geminiweb.ProviderID, Model: modelID, Service: eng, ThreadID: threadID}, nil
	}
	if s.turns != nil {
		s.turns.GeminiWeb = factory
	}
	if completionRunner != nil {
		completionRunner.GeminiWeb = factory
	}
}

// geminiWebAuxModel serves toolgen's background calls on gemini-web using an
// ephemeral browser conversation so titles/summaries never pollute the user's tab.
func (s *Server) geminiWebAuxModel(modelID string) (provider.LanguageModel, error) {
	if s.GeminiWeb == nil {
		return nil, toolgen.ErrNode
	}
	if strings.HasPrefix(modelID, "gemini-web-task-") {
		modelID = "gemini-web-helium"
	}
	threadID := "ephemeral-aux-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	return &geminiweb.Provider{ID: geminiweb.ProviderID, Model: modelID, Service: s.GeminiWeb, ThreadID: threadID}, nil
}
