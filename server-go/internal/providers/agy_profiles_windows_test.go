package providers

import (
	"context"
	"testing"
)

func TestAgyQuotaProfiles(t *testing.T) {
	r := newRig(t)
	const args = `["acp","--gemini-dir","C:/Work space/.gemini","--app-data-dir","antigravity-acp"]`
	const env = `{"GEMINI_HOME":"C:/work space/.gemini","AGY_CLI_FORCE_FILE_TOKEN_STORAGE":"1","OTHER":"ignored"}`
	for _, tc := range []struct {
		id, command, args, env string
		enabled                int
	}{
		{"work", "C:/Program Files/agy/agy.exe", args, env, 1},
		{"second", "agy", `["acp","--gemini-dir=C:/Second/.gemini","--app-data-dir=antigravity-cli"]`, `{"gemini_home":"C:/Second/.gemini","agy_cli_force_file_token_storage":"1"}`, 1},
		{"ambiguous", "agy", args, `{"gemini_home":"C:/Work space/.gemini","GEMINI_HOME":"C:/other","AGY_CLI_FORCE_FILE_TOKEN_STORAGE":"1"}`, 1},
		{"disabled", "agy", args, env, 0},
		{"not-agy", "other", args, env, 1},
		{"keyring", "agy", args, `{"GEMINI_HOME":"C:/Work space/.gemini"}`, 1},
		{"different", "agy", args, `{"GEMINI_HOME":"C:/other","AGY_CLI_FORCE_FILE_TOKEN_STORAGE":"1"}`, 1},
		{"unsafe", "agy", `["acp","--gemini-dir","C:/Work space/.gemini","--app-data-dir=.."]`, env, 1},
		{"bad-json", "agy", "[", env, 1},
	} {
		r.insert(t, map[string]any{"id": tc.id, "type": "acp", "enabled": tc.enabled, "acpCommand": tc.command, "acpArgs": tc.args, "acpEnv": tc.env})
	}
	profiles := r.svc.AgyQuotaProfiles(context.Background())
	got := map[string]string{}
	for _, p := range profiles {
		got[p.ID] = p.Data
	}
	if len(profiles) != 2 || got["work"] != "antigravity-acp" || got["second"] != "antigravity-cli" {
		t.Fatalf("isolated accounts: %+v", profiles)
	}
}
