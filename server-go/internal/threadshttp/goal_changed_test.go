package threadshttp

import (
	"context"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The clock is read after the evaluator returns and before it persists a
// decision. Change the goal there, without racing a real model or a timer.
func TestGoalChangedDuringEvaluation(t *testing.T) {
	const original = `{"condition":"ship","setAt":1,"turnsEvaluated":2}`
	for _, tc := range []struct {
		name, live string
		accept     bool
	}{
		{"cleared", `{}`, false},
		{"paused", `{"goal":{"condition":"ship","setAt":1,"turnsEvaluated":2,"pausedAt":4}}`, false},
		{"edited", `{"goal":{"condition":"test","setAt":1,"turnsEvaluated":2}}`, false},
		{"replaced", `{"goal":{"condition":"ship","setAt":2,"turnsEvaluated":2}}`, false},
		{"advanced", `{"goal":{"condition":"ship","setAt":1,"turnsEvaluated":3}}`, false},
		{"other metadata", `{"note":"keep","goal":{"setAt":1,"condition":"ship","turnsEvaluated":2}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _, _ := setup(t)
			settled(t, db)
			exec(t, db, `UPDATE chat_threads SET metadata=json_set(metadata,'$.goal',json(?)) WHERE id='t'`, original)
			// No provider prefix: the unavailable verdict would normally save
			// one failed check, broadcast it and schedule a retry.
			exec(t, db, `INSERT INTO app_settings VALUES ('default','{"toolModel":{"model":"offline"}}')`)
			changed, events := false, 0
			g := &Goals{Now: func() time.Time {
				exec(t, db, "UPDATE chat_threads SET metadata=? WHERE id='t'", tc.live)
				changed = true
				return time.UnixMilli(5)
			}, NodeLong: func(_ context.Context, b *jsonx.Object) (*jsonx.Object, error) {
				t.Errorf("unexpected fallback: %v", b.Val("op"))
				return nil, nil
			}}
			s := &Service{Goals: g, Node: func(_ context.Context, b *jsonx.Object) (*jsonx.Object, error) {
				if b.Val("op") != "goal-busy" {
					t.Fatalf("unexpected call: %v", b.Val("op"))
				}
				return jsonx.NewObject(), nil
			}, ThreadSync: func(_ context.Context, typ string, _ any) error {
				if typ != "goal_updated" {
					t.Fatalf("unexpected broadcast: %s", typ)
				}
				events++
				return nil
			}}
			s.evaluateGoal(t.Context(), db, "t")
			retry := g.retries["t"]
			if retry != nil {
				retry.Stop()
			}
			var meta string
			if err := db.QueryRow("SELECT metadata FROM chat_threads WHERE id='t'").Scan(&meta); err != nil {
				t.Fatal(err)
			}
			if !changed {
				t.Fatal("evaluation did not reach the write")
			}
			if tc.accept {
				goal, _, _, _ := goalRead(t.Context(), db, "t")
				if events != 1 || retry == nil || goal == nil || goal.Val("evalFailures") != float64(1) ||
					meta != `{"note":"keep","goal":{"condition":"ship","setAt":1,"turnsEvaluated":2,"evalFailures":1}}` {
					t.Fatalf("fresh decision lost: %s, events=%d, retry=%v", meta, events, retry != nil)
				}
			} else if meta != tc.live || events != 0 || retry != nil {
				t.Fatalf("stale evaluation: %s, events=%d, retry=%v", meta, events, retry != nil)
			}
		})
	}
}
