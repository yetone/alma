package turns

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

// TestStreamCompactionMatchesNode replays testdata/stream_compact_fixture.json,
// which its .gen.ts makes from electron/tools/toolResultCleaner.ts: of a command
// with a lot of output the model gets the same text, and the archive the same
// file (#1629).
func TestStreamCompactionMatchesNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the archive's path is part of the budget, and is escaped there")
	}
	raw, err := os.ReadFile("testdata/stream_compact_fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Tool   string
		Fields       json.RawMessage
		Clip, Edited bool
		Cleaned      string
		Files        []struct{ Name, Sha string }
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, strings.Repeat("d", 200-len(base)-1)) // the generator's length
			fields := decodeJS(t, string(c.Fields)).(*jsjson.Object)
			result := jsjson.NewObject()
			full := fullOutputs{}
			ctx := withFullOutputs(context.Background(), full)
			for _, k := range fields.Keys() {
				v, _ := fields.Get(k)
				text := streamRecipe(v.([]any))
				if c.Clip {
					shown, _ := clipOutputForModel(text)
					keepFullOutput(ctx, k, shown, text)
					if c.Edited && k == "stdout" {
						shown = "[seen by a plugin]\n" + shown
					}
					result.Set(k, shown)
					continue
				}
				result.Set(k, text)
			}
			if c.Clip {
				for _, k := range []string{"stdout", "stderr"} {
					v, _ := fields.Get(k)
					_, elided := clipOutputForModel(streamRecipe(v.([]any)))
					result.Set(k+"Complete", elided == 0)
				}
			}
			cl := &resultCleaner{tool: c.Tool, dir: dir, spill: true, full: full}
			got := strings.ReplaceAll(jsjson.MarshalString(cl.clean(result, "compact")), dir, "DIR")
			if cl.fallback {
				t.Fatal("handed back to Node")
			}
			if got != c.Cleaned {
				i := 0
				for i < min(len(got), len(c.Cleaned)) && got[i] == c.Cleaned[i] {
					i++
				}
				t.Errorf("%d bytes, Node %d; from %d:\n got %.400q\nwant %.400q", len(got), len(c.Cleaned), i, got[max(0, i-40):], c.Cleaned[max(0, i-40):])
			}
			files, _ := os.ReadDir(dir)
			if len(files) != len(c.Files) {
				t.Fatalf("archived %v, want %v", files, c.Files)
			}
			for i, f := range files {
				b, err := os.ReadFile(filepath.Join(dir, f.Name()))
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(b)
				if f.Name() != c.Files[i].Name || hex.EncodeToString(sum[:]) != c.Files[i].Sha {
					t.Errorf("archived %s (%d bytes), want %s", f.Name(), len(b), c.Files[i].Name)
				}
			}
		})
	}
}

// streamRecipe is the generator's make.
func streamRecipe(recipe []any) string {
	var out strings.Builder
	for i := 0; i < len(recipe); i += 2 {
		for n := range int(recipe[i+1].(float64)) {
			out.WriteString(strings.ReplaceAll(recipe[i].(string), "#", strconv.Itoa(n)))
		}
	}
	return out.String()
}
