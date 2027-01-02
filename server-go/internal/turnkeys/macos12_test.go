package turnkeys

import (
	"context"
	"slices"
	"testing"

	"github.com/yetone/alma/server-go/internal/mcpclient"
	"github.com/yetone/alma/server-go/internal/turntools"
)

func TestMacOS12OmitsRunScriptFromCatalogAndAutoSelection(t *testing.T) {
	old := turntools.RunScriptUnsupported
	t.Cleanup(func() { turntools.RunScriptUnsupported = old })
	for _, unsupported := range []bool{true, false} {
		name := "supported"
		if unsupported {
			name = "macOS 12"
		}
		t.Run(name, func(t *testing.T) {
			turntools.RunScriptUnsupported = func() bool { return unsupported }
			ctx := context.Background()
			e := newTurnEnv(t)
			e.snap = &mcpclient.Snapshot{Seq: 1}
			e.exec(t, "INSERT INTO chat_threads VALUES ('t1', 0, '{}')")
			e.exec(t, `INSERT INTO chat_messages VALUES ('m1','t1',1,'{"loadedTools":["run_script"]}')`)

			cat, err := e.svc.Catalog(ctx, CatalogRequest{ThreadID: "t1", MCPSeq: 1})
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(cat.Tools, "run_script"); got == unsupported {
				t.Fatalf("run_script in catalog = %v; catalog %v", got, cat.Tools)
			}
			if !slices.Contains(cat.Tools, "Bash") {
				t.Fatalf("Bash missing from catalog: %v", cat.Tools)
			}
			keys, err := e.svc.Keys(ctx, KeysRequest{
				ThreadID: "t1", ToolKeys: []any{}, Auto: true,
				AnalysisTools: anys("Bash"), AnalysisMcpTools: []any{}, EnabledMCPServerIDs: []any{},
				MCPSeq: 1, ToolSearchParts: []any{},
				SkillRequiredTools: anys("run_script"),
				Catalog:            cat.Tools,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(keys.InitialActiveTools, "run_script"); got == unsupported {
				t.Fatalf("run_script active = %v; active %v", got, keys.InitialActiveTools)
			}
			if unsupported && (slices.Contains(keys.EffectiveToolKeys, "run_script") || slices.Contains(keys.LaterTools, "run_script")) {
				t.Fatalf("unsupported run_script still selected: %+v", keys)
			}
			for _, want := range []string{"Bash", "Task", "TaskOutput", "ToolSearch"} {
				if !slices.Contains(keys.InitialActiveTools, want) {
					t.Errorf("%s missing from active tools: %v", want, keys.InitialActiveTools)
				}
			}
		})
	}
}
