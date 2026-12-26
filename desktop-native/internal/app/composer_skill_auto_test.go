package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Capture the composer's HTTP requests before handing the turn to the model.
func skillPickerClient(t *testing.T, def any) (*App, func(method, path string) map[string]json.RawMessage) {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	type request struct {
		method, path string
		body         map[string]json.RawMessage
	}
	requests := make(chan request, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests <- request{r.Method, r.URL.Path, body}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"t"}`))
	}))
	t.Cleanup(srv.Close)
	a := New()
	a.cmpInit()
	a.settingsTree = map[string]any{"chat": map[string]any{"defaultSkillSelection": def, "defaultToolSelection": "auto"}}
	a.client = api.NewClient(srv.URL)
	a.post = func(func()) {} // Stop after the thread has been created and updated.
	return a, func(method, path string) map[string]json.RawMessage {
		t.Helper()
		select {
		case req := <-requests:
			if req.method != method || req.path != path {
				t.Fatalf("got %s %s, want %s %s", req.method, req.path, method, path)
			}
			return req.body
		case <-time.After(5 * time.Second):
			t.Fatalf("missing %s %s", method, path)
			return nil
		}
	}
}

func TestNewChatSkillSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name string
		def  any
		pick *cmpSel
		want string
	}{
		{"unset", nil, nil, `"__auto_skill__"`},
		{"auto", "auto", nil, `"__auto_skill__"`},
		{"all", "all", nil, `"__auto__"`},
		{"none", "none", nil, `[]`},
		{"unknown-default", "other", nil, `"__auto__"`},
		{"auto-over-all", "all", &cmpSel{auto: true}, `"__auto_skill__"`},
		{"auto-over-none", "none", &cmpSel{auto: true}, `"__auto_skill__"`},
		{"select-all", "all", &cmpSel{ids: []string{"a", "b"}}, `["a","b"]`},
		{"clear", "auto", &cmpSel{ids: []string{}}, `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, next := skillPickerClient(t, tc.def)
			if tc.pick != nil {
				a.cmpSetSkills("", *tc.pick)
			}
			a.cmpCreateAndSend("test", nil)
			next("POST", "/api/threads")
			patch := next("PUT", "/api/threads/t")
			if got := string(patch["skillIds"]); got != tc.want {
				t.Errorf("skillIds = %s, want %s", got, tc.want)
			}
			if got := string(patch["tools"]); got != `"__auto__"` {
				t.Errorf("tools = %s", got)
			}
		})
	}
}

func TestReopenAndReselectSkillAuto(t *testing.T) {
	for _, raw := range []string{`"__auto__"`, `"__auto_skill__"`} {
		t.Run(raw, func(t *testing.T) {
			a, next := skillPickerClient(t, "none")
			a.states["t"] = &threadState{data: &api.ThreadWithMessages{Thread: api.Thread{SkillIDs: json.RawMessage(raw)}}}
			if !a.cmpSkills("t").auto {
				t.Errorf("saved %s lost to the default", raw)
			}
			a.cmpSetTools("t", cmpSel{auto: true})
			if patch := next("PUT", "/api/threads/t"); len(patch) != 1 || string(patch["tools"]) != `"__auto__"` {
				t.Fatalf("tools-only update: %v", patch)
			}
			a.cmpSetSkills("t", cmpSel{auto: true})
			if patch := next("PUT", "/api/threads/t"); string(patch["skillIds"]) != `"__auto_skill__"` {
				t.Errorf("reselecting Auto saved %s", patch["skillIds"])
			}
		})
	}
}
