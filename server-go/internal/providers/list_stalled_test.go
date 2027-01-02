package providers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/modelcaps"
)

// The list answers soon where models.dev never does and no catalog is stored
// (postmortem 895): it waited 10 seconds, and a program that asks with a
// shorter limit took Alma for not running.
func TestListWithModelsDevOutOfReach(t *testing.T) {
	r := newRig(t)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	r.svc.Caps = &modelcaps.Catalog{Fetch: func(context.Context, string, [][2]string) (any, error) {
		<-stop
		return nil, errors.New("down")
	}}
	r.insert(t, map[string]any{"id": "p1", "type": "openai", "availableModels": `[{"id":"gpt-4o","name":"GPT-4o"}]`})
	from := time.Now()
	for i := range 3 {
		w, err := r.do(t, "GET", "/api/providers", "")
		if err != nil || w.Code != 200 {
			t.Fatalf("list %d: %v, %d %s", i, err, w.Code, w.Body)
		}
	}
	if d := time.Since(from); d > 4*time.Second {
		t.Errorf("three lists took %v", d)
	}
}
