package crystal

import (
	"context"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/routetest"
	"testing"
)

type modelBridge struct {
	*fakeBridge
	model string
	calls []string
}

func (b *modelBridge) CrystalEmbedResident(_ context.Context, texts []string, required string) ([][]float64, bool, string, error) {
	if required != "" && required != b.model {
		return [][]float64{nil}, true, required, nil
	}
	for _, text := range texts {
		b.calls = append(b.calls, b.model+":"+text)
	}
	return [][]float64{{1, 0}}, true, b.model, nil
}

func TestSemanticScanRecomputesSeedVectorsForAnotherModel(t *testing.T) {
	s, fb, _, reg := newExtractor(t, `{"passiveEnabled":false,"semanticScanEnabled":true}`)
	routetest.Want(t, reg, "POST", "/api/crystal/seeds", `{"name":"倒后镜"}`, 200)
	b := &modelBridge{fakeBridge: fb, model: "Xenova/multilingual-e5-small"}
	s.Bridge = b

	run := func(id string) {
		fb.turns["t"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn(id, "the mirror behind the car", "2026-11-01")}}
		if err := s.extractForThread(context.Background(), "t"); err != nil {
			t.Fatal(err)
		}
	}
	run("a")
	run("b")
	b.model = "Xenova/all-MiniLM-L6-v2"
	run("c")

	seeds := map[string]int{}
	for _, c := range b.calls {
		seeds[c]++
	}
	if seeds["Xenova/multilingual-e5-small:倒后镜"] != 1 || seeds["Xenova/all-MiniLM-L6-v2:倒后镜"] != 1 {
		t.Fatalf("seed embeddings across models: %q", b.calls)
	}
}
