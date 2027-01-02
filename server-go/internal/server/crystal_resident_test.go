package server

import (
	"context"
	"reflect"
	"testing"
)

func TestCrystalEmbedResidentPrefersGoResidentModel(t *testing.T) {
	var gotRequired []string
	c := &crystalReads{
		GoEmbedResident: func(_ context.Context, texts []string, required string) ([][]float64, string, bool) {
			gotRequired = append(gotRequired, required)
			return [][]float64{{0.6, 0.8}}, "Xenova/multilingual-e5-small", true
		},
	}
	// No Node client: using Go's resident model must not ask Node.
	v, ready, model, err := c.CrystalEmbedResident(context.Background(), []string{"飞机"}, "")
	if err != nil || !ready || model != "Xenova/multilingual-e5-small" || !reflect.DeepEqual(v, [][]float64{{0.6, 0.8}}) {
		t.Fatalf("v=%v ready=%v model=%q err=%v", v, ready, model, err)
	}
	v, ready, err = c.CrystalEmbedLocal(context.Background(), []string{"飞机"})
	if err != nil || !ready || len(v) != 1 || len(gotRequired) != 2 {
		t.Fatalf("v=%v ready=%v err=%v calls=%v", v, ready, err, gotRequired)
	}
}
