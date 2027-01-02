package modelcaps

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/store"
)

// testdata/caps_golden.json is electron/model-capabilities.ts answering
// testdata/caps_cases.json (server-go/scripts/gen-modelcaps-golden.sh).

const cacheSchema = `CREATE TABLE IF NOT EXISTS model_capabilities_cache (
                id TEXT PRIMARY KEY,
                capabilities TEXT NOT NULL,
                fetched_at TEXT NOT NULL,
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );
CREATE TABLE providers (id TEXT PRIMARY KEY, type TEXT, enabled INTEGER);`

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(cacheSchema); err != nil {
		t.Fatal(err)
	}
	return db
}

func readJSON(t *testing.T, path string) *jsonx.Object {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		t.Fatal(path)
	}
	return o
}

func TestGolden(t *testing.T) {
	cases := readJSON(t, "testdata/caps_cases.json")
	golden := readJSON(t, "testdata/caps_golden.json")
	ops := cases.Val("ops").([]any)
	for _, scenario := range []string{"feed", "offline"} {
		t.Run(scenario, func(t *testing.T) {
			g, _ := jsonx.AsObject(golden.Val(scenario))
			want := g.Val("results").([]any)
			if len(want) != len(ops) {
				t.Fatal("golden is stale: run server-go/scripts/gen-modelcaps-golden.sh")
			}
			db := openDB(t)
			c := &Catalog{DB: func() *sql.DB { return db }, Fetch: func(ctx context.Context, url string, headers [][2]string) (any, error) {
				if scenario == "offline" {
					return nil, errors.New("fetch failed")
				}
				switch url {
				case modelsDevURL:
					return cases.Val("modelsDev"), nil
				case aihubmixCatalogURL:
					return cases.Val("aihubmix"), nil
				}
				t.Errorf("unexpected fetch %s", url)
				return nil, errors.New("unexpected")
			}}
			ctx := context.Background()
			c.Ensure(ctx)
			if _, err := c.lookup(ctx, false, "prewarm", "aihubmix"); err != nil {
				t.Fatal(err)
			}

			// What the refresh persisted, in rowid order.
			rows, err := db.Query(`SELECT id, capabilities FROM model_capabilities_cache ORDER BY rowid`)
			if err != nil {
				t.Fatal(err)
			}
			var got []any
			for rows.Next() {
				var id, caps string
				if err := rows.Scan(&id, &caps); err != nil {
					t.Fatal(err)
				}
				got = append(got, []any{id, caps})
			}
			rows.Close()
			if a, b := jsonx.MarshalString(got), jsonx.MarshalString(g.Val("persisted")); a != b && !(len(got) == 0 && b == "[]") {
				t.Fatalf("persisted\n got %s\nwant %s", a, b)
			}

			for _, r := range cases.Val("dbRows").([]any) {
				row := r.([]any)
				if _, err := db.Exec(`INSERT INTO model_capabilities_cache (id, capabilities, fetched_at, created_at, updated_at) VALUES (?, ?, '2020-01-01T00:00:00.000Z', '', '')
					ON CONFLICT(id) DO UPDATE SET capabilities = excluded.capabilities`, row[0], jsonx.MarshalString(row[1])); err != nil {
					t.Fatal(err)
				}
			}

			for i, e := range ops {
				o, _ := jsonx.AsObject(e)
				op := Op{Fn: o.Val("fn").(string), ModelID: o.Val("modelId").(string), ProviderType: o.Val("providerType").(string)}
				if opts, ok := jsonx.AsObject(o.Val("options")); ok {
					op.Options = opts
				}
				res, err := c.Run(ctx, false, []Op{op})
				if o.Val("goDefers") == true {
					if !errors.Is(err, ErrUnported) {
						t.Errorf("op %d %s: %v, want ErrUnported", i, jsonx.MarshalString(o), err)
					}
					continue
				}
				if err != nil {
					t.Errorf("op %d %s: %v", i, jsonx.MarshalString(o), err)
					continue
				}
				if a, b := jsonx.MarshalString(res[0]), jsonx.MarshalString(want[i]); a != b {
					t.Errorf("op %d %s\n got %s\nwant %s", i, jsonx.MarshalString(o), a, b)
				}
			}
		})
	}
}

func TestAcpCatalogModelID(t *testing.T) {
	for _, c := range [][3]string{
		{"claude-sonnet-4-5[1m]/high", "", "claude-sonnet-4-5[1m]"}, {"opus[1m]", "", "opus"},
		{" gpt-5/XHIGH ", "", "gpt-5"},
		{"default", "Opus 4.5 · Most capable", "claude-opus-4-5"},
		{"default", "sonnet\t4 for daily tasks", "claude-sonnet-4"},
		{"claude-x", "Opus 4.5", "claude-x"},
		{"sonnet[1M]", "Sonnet 4.5 with 1M context", "claude-sonnet-4-5"},
		{"m", "Haiku 4.5.1", "claude-haiku-4-5"},
	} {
		if got := AcpCatalogModelID(c[0], c[1], ""); got != c[2] {
			t.Errorf("AcpCatalogModelID(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
	// Claude Code 2.1.3xx: the version is in the name, the description a tagline.
	for _, c := range [][4]string{
		{"haiku", "Fastest for quick answers", "Haiku 5.5", "claude-haiku-5-5"},
		{"opus", "For complex work and everyday tasks", "Opus 5.5", "claude-opus-5-5"},
		{"default", "Opus 5.5 · Best for everyday, complex tasks", "Default (recommended)", "claude-opus-5-5"},
		{"claude-opus-4-7", "Best for everyday, complex tasks", "Opus 4.7", "claude-opus-4-7"},
		{"x", "", "Some agent model", "x"},
	} {
		if got := AcpCatalogModelID(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("AcpCatalogModelID(%q, %q, %q) = %q, want %q", c[0], c[1], c[2], got, c[3])
		}
	}
}

func TestImagenWord(t *testing.T) {
	for s, want := range map[string]bool{"imagen-4": true, "my-imagen": true, "imagenx": false, "ximagen": false, "x-imagen3": true, "imagi": false, "imagen": true} {
		if imagenWord(s) != want {
			t.Errorf("imagenWord(%q) != %v", s, want)
		}
	}
}

// Where models.dev never answers, a list answers within a second, a turn waits
// 10 seconds from the refresh's start (not from its own), and nobody waits for
// the refresh after a failed one.
func TestStalledRefreshHoldsNobody(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(1_800_000_000, 0)
	pass := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	stall := make(chan struct{})
	var calls atomic.Int32
	c := &Catalog{Now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }, Fetch: func(context.Context, string, [][2]string) (any, error) {
		calls.Add(1)
		<-stall
		return nil, errors.New("down")
	}}
	ctx := context.Background()
	took := func(f func(context.Context)) time.Duration {
		from := time.Now()
		f(ctx)
		return time.Since(from)
	}
	if d := took(c.WarmList); d < shortWait/2 || d > 4*time.Second {
		t.Fatalf("the first list waited %v", d)
	}
	pass(shortWait)
	if d := took(c.WarmList); d > shortWait/2 {
		t.Errorf("the second list waited %v", d)
	}
	pass(noCacheWait - shortWait)
	if d := took(c.Ensure); d > shortWait/2 {
		t.Errorf("a turn 10 seconds into the refresh waited %v", d)
	}
	c.mu.Lock()
	ch := c.inflight
	c.mu.Unlock()
	stall <- struct{}{}
	<-ch
	pass(fetchRetryBackoff + time.Second)
	if d := took(c.Ensure); d > 4*time.Second {
		t.Errorf("a turn waited %v for the refresh after a failed one", d)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("%d fetches", n)
	}
	close(stall)
}

// A failed refresh is not retried within the backoff; a cold catalog then
// answers with heuristics without waiting.
func TestRefreshBackoff(t *testing.T) {
	var calls atomic.Int32
	now := time.Unix(1_800_000_000, 0)
	c := &Catalog{Now: func() time.Time { return now }, Fetch: func(context.Context, string, [][2]string) (any, error) {
		calls.Add(1)
		return nil, errors.New("down")
	}}
	ctx := context.Background()
	c.Ensure(ctx)
	c.Ensure(ctx)
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d fetches inside the backoff", n)
	}
	now = now.Add(fetchRetryBackoff + time.Second)
	c.Ensure(ctx)
	if n := calls.Load(); n != 2 {
		t.Fatalf("%d fetches after the backoff", n)
	}
	v, err := c.forAPI(ctx, false, "gpt-4o", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonx.MarshalString(v); got != `{"streaming":true,"vision":true,"functionCalling":true}` {
		t.Fatal(got)
	}
}

// A stale cache is served while the refresh runs in the background.
func TestStaleServedWhileRefreshing(t *testing.T) {
	db := openDB(t)
	if _, err := db.Exec(`INSERT INTO model_capabilities_cache VALUES ('m', '{"reasoning":true}', '2020-01-01T00:00:00.000Z', '', '')`); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	c := &Catalog{DB: func() *sql.DB { return db }, Fetch: func(ctx context.Context, url string, _ [][2]string) (any, error) {
		<-release
		return jsonx.Parse([]byte(`{"p":{"id":"p","models":{"m":{"id":"m","tool_call":true}}}}`))
	}}
	ctx := context.Background()
	v, err := c.lookup(ctx, false, "m", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonx.MarshalString(v); got != `{"reasoning":true}` {
		t.Fatal(got)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, _ = c.lookup(ctx, true, "m", "")
		if o, _ := jsonx.AsObject(v); o != nil && o.Val("functionCalling") == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh never landed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestVisionNameFamilies(t *testing.T) {
	for _, id := range []string{"gpt-4o", "o3", "openai/o3-pro", "o4-mini", "grok-4", "llama-4-maverick", "glm-4.5v", "glm-5v-turbo", "kimi-k2.5", "qwen3.5-plus", "qwen3-omni-flash", "mimo-vl-7b", "ernie-4.5-vl-28b", "doubao-1.5-vision-pro", "doubao-seed-1-6-250615", "glm-4.6v", "gemini-flash-latest", "minimax-vl-01", "step-1v-8k", "step-1.5v-mini", "step-r1-v-mini", "minicpm-v-4", "mistral-medium-3.1", "deepseek-flash", "deepseek-v4-flash"} {
		if !visionName.MatchString(asciiLower(id)) {
			t.Errorf("%s: a vision family", id)
		}
	}
	for _, id := range []string{"o3-mini", "o1-mini", "deepseek-chat", "deepseek-v4-pro", "glm-4.6", "kimi-k2", "qwen3-coder-plus", "minimax-m2", "evolve-7b", "step-2-16k", "doubao-1.5-pro-32k"} {
		if visionName.MatchString(asciiLower(id)) {
			t.Errorf("%s: not a vision family", id)
		}
	}
}

// Saved caps without vision or functionCalling (a /models fetch while
// models.dev was down) backfill both from the name and clear the stale
// functionCallingViaXml stub; explicit saved booleans stay untouched.
func TestSavedCapsWithoutVisionInferFromName(t *testing.T) {
	c := &Catalog{Fetch: func(context.Context, string, [][2]string) (any, error) { return nil, errors.New("down") }}
	ctx := context.Background()
	c.Ensure(ctx)
	for _, tc := range []struct{ id, saved, want string }{
		{"qwen3.5-plus", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"vision":true,"functionCalling":true}`},
		{"deepseek-v4.1-flash", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"vision":true,"functionCalling":true}`},
		{"kiro/deepseek-3.2", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":true}`},
		{"volcengine-2/deepseek-v4-1-flash-260910", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":true}`},
		{"aihubmix/qwen-3.8-27b", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":true}`},
		{"qwen-2.5-72b-instruct", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":true}`},
		{"kiro/qwen3-coder-next", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":true}`},
		{"qwen4-plus", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":true}`},
		{"qwen3-coder-plus", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":true}`},
		{"qwen3-coder-plus", `{"streaming":true,"functionCalling":false,"functionCallingViaXml":true}`, `{"streaming":true,"functionCalling":false,"functionCallingViaXml":true}`},
		{"my-relay-model", `{"streaming":true}`, `{"streaming":true}`},
		{"qwen3.5-plus", `{"streaming":true,"vision":false}`, `{"streaming":true,"vision":false,"functionCalling":true}`},
		{"qwen3-tts", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCallingViaXml":true}`},
		{"deepseek-r1", `{"streaming":true,"functionCallingViaXml":true}`, `{"streaming":true,"functionCallingViaXml":true}`},
	} {
		for _, sync := range []bool{false, true} {
			saved, err := jsonx.Parse([]byte(tc.saved))
			if err != nil {
				t.Fatal(err)
			}
			opts := jsonx.NewObject()
			opts.Set("autoCapabilities", saved)
			opts.Set("forApiResponse", false)
			v, err := c.withOverrides(ctx, sync, tc.id, "openai", opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := jsonx.MarshalString(strip(v)); got != tc.want {
				t.Errorf("%s sync=%v: %s, want %s", tc.id, sync, got, tc.want)
			}
		}
	}
}

// A Magpie routing group (group/hydrogen) is unknown to models.dev and the
// name inference. With gatewayTakesTools (a Magpie provider) its unknown
// functionCalling resolves to native tools and drops the XML stub; a known
// false, an image model and the user's Tool Calling setting stay, and
// without the option nothing changes (X: @iamforu_).
func TestGatewayTakesToolsForMagpie(t *testing.T) {
	c := &Catalog{Fetch: func(context.Context, string, [][2]string) (any, error) { return nil, errors.New("down") }}
	ctx := context.Background()
	c.Ensure(ctx)
	stale := `{"streaming":true,"reasoning":true,"contextWindow":1048576,"functionCallingViaXml":true}`
	for _, tc := range []struct {
		name, id, saved, user string
		magpie, forAPI        bool
		want                  string
	}{
		{"magpie stale", "group/hydrogen", stale, "", true, true, `{"streaming":true,"reasoning":true,"contextWindow":1048576,"functionCalling":true}`},
		{"magpie stale, not for api", "group/hydrogen", stale, "", true, false, `{"streaming":true,"reasoning":true,"contextWindow":1048576,"functionCalling":true}`},
		{"magpie nothing stored", "group/hydrogen", "", "", true, true, `{"streaming":true,"functionCalling":true}`},
		{"magpie, user turned tools off", "group/hydrogen", stale, `{"functionCalling":false}`, true, true, `{"streaming":true,"reasoning":true,"contextWindow":1048576,"functionCalling":false,"functionCallingViaXml":true}`},
		{"magpie known false", "group/x", `{"streaming":true,"functionCalling":false,"vision":false,"functionCallingViaXml":true}`, "", true, true, `{"streaming":true,"functionCalling":false,"vision":false,"functionCallingViaXml":true}`},
		{"magpie image model", "aihubmix/gpt-image-2", `{"imageOutput":true,"streaming":false,"vision":true}`, "", true, true, `{"imageOutput":true,"streaming":false,"vision":true}`},
		{"magpie drawer via override", "custom/some-drawer", "", `{"imageOutput":true}`, true, true, `{"streaming":true,"functionCallingViaXml":true,"imageOutput":true}`},
		{"other provider stale", "group/hydrogen", stale, "", false, true, stale},
		{"other provider nothing stored", "group/hydrogen", "", "", false, true, `{"streaming":true,"functionCallingViaXml":true}`},
	} {
		for _, sync := range []bool{false, true} {
			opts := jsonx.NewObject()
			if tc.saved != "" {
				saved, err := jsonx.Parse([]byte(tc.saved))
				if err != nil {
					t.Fatal(err)
				}
				opts.Set("autoCapabilities", saved)
			}
			if tc.user != "" {
				user, err := jsonx.Parse([]byte(tc.user))
				if err != nil {
					t.Fatal(err)
				}
				opts.Set("userCapabilities", user)
			}
			opts.Set("forApiResponse", tc.forAPI)
			if tc.magpie {
				opts.Set("gatewayTakesTools", true)
			}
			v, err := c.withOverrides(ctx, sync, tc.id, "custom", opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := jsonx.MarshalString(strip(v)); got != tc.want {
				t.Errorf("%s sync=%v: %s, want %s", tc.name, sync, got, tc.want)
			}
		}
	}
}
