package acpsession

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
	"github.com/yetone/alma/server-go/ai/jsjson"
)

func TestManagerReplacesDisconnectedAgent(t *testing.T) {
	r := newRig(t)
	var proc *acp.AgentProcess
	r.m.d.Spawn = ModelSpawn(ModelSpawnOptions{Spawn: func(cmd string, args []string, cwd string, env []string, stderr io.Writer) (*acp.AgentProcess, error) {
		a := &pipeAgent{ready: make(chan struct{}), params: make(map[string]*jsjson.Object)}
		p, err := a.spawn(cmd, args, cwd, env, stderr)
		proc = p
		return p, err
	}})
	first := r.session("t1")
	if r.session("t1") != first {
		t.Fatal("replaced an agent before first use")
	}
	model := r.m.Wire(first, UpdateHooks{})
	defer model.ForceCleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := model.EnsureConnected(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if r.session("t1") != first {
		t.Fatal("replaced a live agent")
	}
	proc.Kill()
	select {
	case <-model.Connection().Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	next := r.session("t1")
	if next == first {
		t.Fatal("reused a disconnected agent")
	}
	fresh := r.m.Wire(next, UpdateHooks{})
	defer fresh.ForceCleanup()
	if err := fresh.EnsureConnected(ctx, nil); err != nil {
		t.Fatal(err)
	}
}

func TestManagerStopBeforeNextPrompt(t *testing.T) {
	for _, via := range []string{"context", "cancel", "steer"} {
		t.Run(via, func(t *testing.T) {
			r := newRig(t)
			r.m.d.CancelGrace = -1 // invoke the late callback explicitly below
			old := r.session("t1")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				r.m.Prompt(ctx, old, "old", func() (any, error) {
					close(started)
					<-finish
					return nil, nil
				})
			}()
			<-started
			switch via {
			case "context":
				cancel()
			case "cancel":
				old.Guard.Cancel()
			case "steer":
				old.Guard.SoftCancel()
			}
			next := r.session("t1")
			if via == "steer" || old == next {
				close(finish)
				<-done
				if via != "steer" || old != next {
					t.Fatalf("unexpected session reuse after %s", via)
				}
				return
			}
			r.ctxTurn = [2]string{"t1", "new-message"}
			r.m.Prompt(context.Background(), next, "new", func() (any, error) {
				// The old reply and a late grace callback must leave the new turn alone.
				close(finish)
				<-done
				r.m.hooks(old).OnCancelIgnored()
				writes := r.writes[next.TurnFile]
				if writes[len(writes)-1].MessageID != "new-message" || !r.m.Has("t1", "p") || len(r.disposedKeys()) != 1 {
					t.Errorf("old prompt disturbed the new turn: %v, %v", writes, r.disposedKeys())
				}
				return nil, nil
			})
		})
	}
}
