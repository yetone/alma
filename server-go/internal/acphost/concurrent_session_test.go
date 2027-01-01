package acphost

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func TestCommandsAndFirstTurn(t *testing.T) {
	for _, first := range []string{"commands", "turn"} {
		t.Run(first, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := &fakeAgent{commands: []any{jsjson.Obj("name", "compact")}}
				base, _ := newHost(t, a, nil)
				d := base.d
				release := make(chan struct{})
				// Pause the first opener before the session is registered.
				writes := 0
				d.Manager.WriteTurnState = func(string, acpsession.TurnState) {
					writes++
					if writes == 1 {
						<-release
					}
				}
				h := New(d)
				ctx := context.Background()
				turn := nodebridge.TurnACP{Config: cfg, Source: "cron"}
				if first == "turn" {
					turn.Config.AdditionalDirectories = []string{"/extra"}
				}
				var model provider.LanguageModel
				var err error
				var menu []acpsession.AvailableCommand
				firstCall := func() { menu = h.Commands(ctx, "th", "p", cfg, "") }
				secondCall := func() {
					model, err = h.Model(ctx, &nodebridge.TurnPrepareResponse{ThreadID: "th", ProviderID: "p", ModelID: "default", ACP: &turn}, nil)
				}
				if first == "turn" {
					firstCall, secondCall = secondCall, firstCall
				}
				var wg sync.WaitGroup
				wg.Go(firstCall)
				synctest.Wait()
				wg.Go(secondCall)
				synctest.Wait()
				// On the unfixed host a second agent may already be running.
				if s := h.mgr.Get("th", "p"); s != nil {
					defer s.Agent.Close()
				}
				close(release)
				wg.Wait()
				if err != nil || !h.mgr.Has("th", "p") {
					t.Fatalf("missing turn session: %v", err)
				}
				current := h.mgr.Get("th", "p").Agent.(*acpsession.ModelAgent).Model()
				defer current.ForceCleanup()
				if len(menu) != 1 || menu[0].Name != "compact" {
					t.Errorf("commands = %+v", menu)
				}
				if current != model || h.sources["th"] != "cron" || a.spawns != 1 {
					t.Fatalf("current=%v source=%q spawns=%d", current == model, h.sources["th"], a.spawns)
				}
			})
		})
	}
}
