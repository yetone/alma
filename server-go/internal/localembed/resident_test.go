package localembed

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/embedrun"
)

func TestEmbedResidentNeverLoadsAnotherModel(t *testing.T) {
	t.Setenv("ALMA_NODE_LOCAL_EMBED", "")
	cache := t.TempDir()
	c := &clock{now: time.Unix(1e9, 0)}
	r := c.runner(cache)
	ctx := context.Background()
	loads := 0
	r.Load = func(dir string) (*embedrun.Model, error) {
		loads++
		return embedrun.Load(dir)
	}

	place(t, cache, e5)
	place(t, cache, "Xenova/all-MiniLM-L6-v2")
	if _, _, handled := r.EmbedResident(ctx, []string{"hello world"}, ""); handled || loads != 0 {
		t.Fatalf("unloaded models: handled=%v loads=%d", handled, loads)
	}
	want, err := r.Embed(ctx, e5, "hello world")
	if err != nil {
		t.Fatal(err)
	}
	v, model, handled := r.EmbedResident(ctx, []string{"hello world", "x"}, "")
	if !handled || model != e5 || len(v) != 2 || len(v[0]) != len(want) || len(v[1]) == 0 {
		t.Fatalf("v=%v model=%q handled=%v", v, model, handled)
	}
	if _, _, handled := r.EmbedResident(ctx, []string{"hello"}, "Xenova/all-MiniLM-L6-v2"); handled {
		t.Fatal("used a different, unloaded model")
	}
	if loads != 1 || r.Loaded("Xenova/all-MiniLM-L6-v2") {
		t.Fatalf("loaded another model: loads=%d", loads)
	}

	if err := os.RemoveAll(filepath.Join(cache, filepath.FromSlash(e5))); err != nil {
		t.Fatal(err)
	}
	r.Release(e5)
	if _, _, handled := r.EmbedResident(ctx, []string{"hello"}, ""); handled || loads != 1 {
		t.Fatalf("after release: handled=%v loads=%d", handled, loads)
	}
	var nilRunner *Runner
	if _, _, handled := nilRunner.EmbedResident(ctx, []string{"hello"}, ""); handled {
		t.Fatal("nil runner handled a request")
	}
}
