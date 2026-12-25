package app

import (
	"slices"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Memory source → MCP server lists only servers with a memory search
// (Discord: xinmm).
func TestMemMCPServers(t *testing.T) {
	got := memMCPServers([]api.CmpMCPTool{
		{ServerName: "web", Name: "web_search"},
		{ServerName: "magpie", Name: "memory_search"},
		{ServerName: "magpie", Name: "memory_save"},
		{ServerName: "notes", Name: "search_memories"},
		{ServerName: "other", Name: "memory_save"},
	})
	if want := []string{"magpie", "notes"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMemoryPowerContextBindings(t *testing.T) {
	var s settingsWindow
	s.begin(map[string]any{"memory": map[string]any{"source": "powercontext", "powerContext": map[string]any{"scopes": map[string]any{"default": "personal", "a.1": "first"}}}})
	if s.on("memory.powerContext.autoCapture") {
		t.Fatal("automatic capture must be opt-in")
	}
	s.setPCScope("b", " second ")
	s.setPCScope("a.1", "")
	if !s.dirty() || s.pcScope("b") != "second" || s.pcScope("default") != "personal" || s.pcScope("a.1") != "" {
		t.Fatalf("unexpected bindings: %v", s.raw(pcScopePath))
	}
	if scopes := s.raw(pcScopePath).(map[string]any); scopes["a.1"] != "" {
		t.Fatal("unbinding must survive a deep merge")
	}
}
