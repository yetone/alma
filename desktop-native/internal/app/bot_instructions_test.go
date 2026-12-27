package app

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestBotInstructionsSettings(t *testing.T) {
	delete(sAdvOpen, "bot-instructions")
	t.Cleanup(func() { delete(sAdvOpen, "bot-instructions") })
	bots := &slowBots{bots: []map[string]any{
		{"id": "writer", "slug": "writer", "name": "Writer", "enabled": true},
		{"id": "reviewer", "slug": "reviewer", "name": "Reviewer", "enabled": true},
	}}
	var mu sync.Mutex
	lib := api.InstructionLibrary{
		Items: []api.Instruction{{ID: "a", Name: "One", Content: "body one"}, {ID: "b", Name: "Two", Content: "  body two\n"}},
		Bindings: map[string][]api.InstructionRef{
			"writer": {{ID: "a", Enabled: true}}, "reviewer": {{ID: "a"}},
		},
	}
	sh := newSettingsHarnessWith(t, "bots", 3200, func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/bot-instructions":
		case "POST /api/bot-instructions":
			var item api.Instruction
			if err := json.NewDecoder(r.Body).Decode(&item); err != nil || item.Name != "Shared" || item.Content != "new body" {
				t.Errorf("bad create: %+v %v", item, err)
			}
			item.ID = "c"
			lib.Items = append(lib.Items, item)
		case "PUT /api/bots/writer/instructions":
			var in struct{ Bindings []api.InstructionRef }
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Bindings == nil {
				t.Errorf("bad bindings: %v", err)
			}
			lib.Bindings["writer"] = in.Bindings
		default:
			return bots.serve(w, r)
		}
		_ = json.NewEncoder(w).Encode(lib)
		return true
	})
	st := pageState[botsSettingsState](&sh.a.sw, "bots")
	state := &st.instructions
	sh.until(t, "bot loaded", func() bool { return st.loadedBotID == "writer" && !st.soulLoading })
	sh.click(t, "Instructions")
	sh.until(t, "library", func() bool { return len(state.lib.Items) == 2 })
	if names := sh.a.instructionUsers(state.lib, "a"); len(names) != 2 || !strings.Contains(names[0], "Reviewer") || !strings.Contains(names[1], "Writer") {
		t.Fatalf("missing linked bots: %v", names)
	}
	one, two := api.InstructionRef{ID: "a", Enabled: true}, api.InstructionRef{ID: "b", Enabled: true}
	click := func(label string, want ...api.InstructionRef) {
		t.Helper()
		sh.frames(3)
		sh.click(t, label)
		sh.until(t, label, func() bool { return !state.busy && slices.Equal(state.lib.Bindings["writer"], want) })
	}
	click("Add", one, two)
	click("↓", two, one)
	two.Enabled = false
	click("Disable", two, one)
	sh.click(t, "Preview instructions")
	sh.until(t, "preview", func() bool { return state.preview })
	items := map[string]api.Instruction{"a": state.lib.Items[0], "b": state.lib.Items[1]}
	if got := instructionPreview(items, state.lib.Bindings["writer"]); got != "<alma-bot-instructions>\nbody one\n</alma-bot-instructions>" {
		t.Fatal(got)
	}
	two.Enabled = true
	click("Enable", two, one)
	if got := instructionPreview(items, state.lib.Bindings["writer"]); !strings.Contains(got, "  body two\n\n\nbody one") {
		t.Fatal(got)
	}
	click("Unbind", one)
	click("Unbind")
	if got := state.lib.Bindings["reviewer"]; len(got) != 1 || got[0].Enabled || instructionPreview(items, got) != "" {
		t.Fatalf("other bot changed: %v", got)
	}
	sh.click(t, "Create")
	sh.until(t, "new instruction", func() bool { return state.draft != nil })
	state.draft.Name, state.draft.Content = "Shared", "new body"
	sh.frames(3)
	sh.click(t, "Save")
	sh.until(t, "created", func() bool { return state.draft == nil && len(state.lib.Items) == 3 })
	if state.lib.Items[2].ID != "c" || len(state.lib.Bindings["writer"]) != 0 {
		t.Fatal("creating a library item should not attach it")
	}
}
