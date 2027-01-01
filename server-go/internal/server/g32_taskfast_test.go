package server

import (
	"context"
	"database/sql"
	"testing"

	"github.com/yetone/alma/server-go/internal/settings"
)

// The Fast pins of Settings → Agents reach the sub-agents' template.
func TestTaskTemplateEnvFastPins(t *testing.T) {
	db := g23DB(t)
	if _, err := db.Exec(`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	s := &Server{Settings: &settings.Service{DB: func() *sql.DB { return db }}}
	env, err := s.taskTemplateEnv(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if env.FastPin == "on" || env.FastPin == "off" || len(env.ProfileFast) != 0 {
		t.Errorf("defaults: pin %q, profiles %v", env.FastPin, env.ProfileFast)
	}
	if _, err := db.Exec(`INSERT INTO app_settings VALUES ('default', '{"agents":{"subagentFastMode":"on","profiles":[{"id":"developer","fastMode":"off"},{"id":"researcher","fastMode":"inherit"}]}}')`); err != nil {
		t.Fatal(err)
	}
	if env, err = s.taskTemplateEnv(context.Background()); err != nil {
		t.Fatal(err)
	}
	if env.FastPin != "on" || env.ProfileFast["developer"] != "off" || env.ProfileFast["researcher"] != "" {
		t.Errorf("pin %q, profiles %v", env.FastPin, env.ProfileFast)
	}
}
