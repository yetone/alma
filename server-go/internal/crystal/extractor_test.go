package crystal

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// fullSchema is the crystal tables of electron/database-sqlite.ts.
const fullSchema = schema + `
CREATE TABLE crystal_terms (id TEXT PRIMARY KEY, term TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'latent', count INTEGER NOT NULL DEFAULT 0,
  turn_ids TEXT NOT NULL DEFAULT '[]', thread_ids TEXT NOT NULL DEFAULT '[]', days TEXT NOT NULL DEFAULT '[]', occurrences TEXT NOT NULL DEFAULT '[]',
  crystal_id TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE crystals (id TEXT PRIMARY KEY, origin TEXT NOT NULL, stage TEXT NOT NULL DEFAULT 'candidate', name TEXT NOT NULL, type TEXT,
  dormant INTEGER NOT NULL DEFAULT 0, slot INTEGER, term_id TEXT, checklist TEXT NOT NULL DEFAULT '{}', notified INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL, formal_at TEXT);
CREATE TABLE crystal_materials (id INTEGER PRIMARY KEY AUTOINCREMENT, crystal_id TEXT NOT NULL, kind TEXT NOT NULL, ref TEXT NOT NULL,
  source TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE UNIQUE INDEX idx_crystal_materials_unique ON crystal_materials (crystal_id, kind, ref);
CREATE TABLE crystal_processed_anchors (anchor_id TEXT PRIMARY KEY, processed_at TEXT NOT NULL);
`

type fakeBridge struct {
	mu     sync.Mutex
	turns  map[string]*nodebridge.CrystalTurns
	calls  map[string]int
	small  func(system, prompt string) (string, bool, error)
	embed  func(texts []string) ([][]float64, bool, error)
	events []string
}

func (f *fakeBridge) ThreadSync(_ context.Context, typ string, data any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, typ+" "+jsonx.MarshalString(data))
	return nil
}

func (f *fakeBridge) CrystalTurns(_ context.Context, threadID string) (*nodebridge.CrystalTurns, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls["turns"]++
	if t, ok := f.turns[threadID]; ok {
		return t, nil
	}
	return &nodebridge.CrystalTurns{}, nil
}

func (f *fakeBridge) CrystalSmallText(_ context.Context, system, prompt string) (string, bool, error) {
	f.mu.Lock()
	f.calls["small"]++
	f.mu.Unlock()
	if f.small == nil {
		return "", false, nil
	}
	return f.small(system, prompt)
}

func (f *fakeBridge) CrystalEmbedLocal(_ context.Context, texts []string) ([][]float64, bool, error) {
	f.mu.Lock()
	f.calls["embed"]++
	f.mu.Unlock()
	if f.embed == nil {
		return nil, false, nil
	}
	return f.embed(texts)
}

func (f *fakeBridge) seen(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		if strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

func turn(id, text, day string) nodebridge.CrystalTurn {
	return nodebridge.CrystalTurn{ID: id, Read: true, Text: text, Day: day}
}

func newExtractor(t *testing.T, crystalCfg string) (*Service, *fakeBridge, *sql.DB, *router.Registry) {
	t.Helper()
	db := routetest.DB(t, fullSchema)
	if crystalCfg != "" {
		if _, err := db.Exec(`INSERT INTO app_settings VALUES ('default', ?)`, `{"crystal":`+crystalCfg+`}`); err != nil {
			t.Fatal(err)
		}
	}
	fb := &fakeBridge{turns: map[string]*nodebridge.CrystalTurns{}, calls: map[string]int{}}
	s := &Service{DB: func() *sql.DB { return db }, Bridge: fb, Debounce: 20 * time.Millisecond, Logf: t.Logf}
	reg := router.New("")
	s.Register(reg)
	return s, fb, db, reg
}

func processed(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT anchor_id FROM crystal_processed_anchors ORDER BY anchor_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

func TestExtractorPassivePipeline(t *testing.T) {
	s, fb, db, reg := newExtractor(t, `{"semanticScanEnabled":false,"contour":{"count":2,"turns":2,"spread":1},"nucleus":{"count":2,"turns":2,"spread":1}}`)
	routetest.Want(t, reg, "POST", "/api/crystal/seeds", `{"name":"倒后镜"}`, 200)
	var prompts []string
	fb.small = func(system, prompt string) (string, bool, error) {
		if system != extractorSystem {
			t.Errorf("system = %q", system)
		}
		fb.mu.Lock()
		prompts = append(prompts, prompt)
		fb.mu.Unlock()
		return "```json\n[\"Alma\", \"这个\", 7]\n```", true, nil
	}

	fb.turns["t1"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn("u1", "说说 Alma 的倒后镜\n```go\ncode()\n```", "2026-11-01")}}
	s.Schedule("t1")
	s.Schedule("t1") // still pending: the same run
	s.Wait()
	if fb.calls["turns"] != 1 {
		t.Fatalf("turns asked %d times", fb.calls["turns"])
	}
	if len(prompts) != 1 || strings.Contains(prompts[0], "code()") {
		t.Fatalf("prompts = %q", prompts)
	}
	if got := fb.seen("crystal_material_added"); len(got) != 1 || !strings.Contains(got[0], `"source":"auto"`) {
		t.Fatalf("material events = %q", got)
	}
	if got := fb.seen("crystal_nucleus_formed"); len(got) != 0 {
		t.Fatalf("nucleated after one turn: %q", got)
	}
	term, err := getTerm(context.Background(), db, termID("alma"))
	if err != nil || term == nil || term.Count != 1 || term.Status != "latent" {
		t.Fatalf("term = %+v, %v", term, err)
	}

	fb.turns["t1"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn("u2", "alma again", "2026-11-02")}}
	s.Schedule("t1")
	s.Wait()
	formed := fb.seen("crystal_nucleus_formed")
	if len(formed) != 1 || !strings.Contains(formed[0], `"name":"alma"`) {
		t.Fatalf("nucleus events = %q (all %q)", formed, fb.events)
	}
	if got := fb.seen("crystal_contour_changed"); len(got) != 1 || !strings.Contains(got[0], `"contourCount":1`) {
		t.Fatalf("contour events = %q", got)
	}
	all, err := listCrystals(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	var nucleus *crystalRow
	for _, c := range all {
		if c.Origin == "nucleus" {
			nucleus = c
		}
	}
	if nucleus == nil || nucleus.Name != "alma" || nucleus.TermID == nil || *nucleus.TermID != termID("alma") {
		t.Fatalf("nucleus = %+v", nucleus)
	}
	mats, err := listMaterials(context.Background(), db, nucleus.ID)
	if err != nil || len(mats) != 2 {
		t.Fatalf("materials = %+v, %v", mats, err)
	}
	if got := processed(t, db); !slices.Equal(got, []string{"u1", "u2"}) {
		t.Fatalf("processed = %q", got)
	}
}

func TestExtractorReadsOnlyTheLastThree(t *testing.T) {
	s, fb, db, _ := newExtractor(t, `{"semanticScanEnabled":false}`)
	fb.small = func(string, string) (string, bool, error) { return "[]", true, nil }
	fb.turns["t"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{
		{ID: "a"}, {ID: "b"}, turn("c", "  ", "2026-11-01"), turn("d", "hello there", "2026-11-01"), turn("e", "abc", "2026-11-01"),
	}}
	if err := s.extractForThread(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if got := processed(t, db); !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("processed = %q", got)
	}
	// c is blank, e's prose is under 4 units: only d reaches the clerk.
	if fb.calls["small"] != 1 {
		t.Fatalf("small-text asked %d times", fb.calls["small"])
	}
}

func TestExtractorPassiveOffAndBridgeErrors(t *testing.T) {
	s, fb, db, _ := newExtractor(t, `{"passiveEnabled":false,"semanticScanEnabled":false}`)
	fb.turns["t"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn("a", "talk about Alma", "2026-11-01")}}
	if err := s.extractForThread(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if fb.calls["small"] != 0 {
		t.Fatal("asked the clerk with the passive path off")
	}
	if err := s.extractForThread(context.Background(), "missing"); err != nil {
		t.Fatal(err)
	}

	s2, fb2, db2, _ := newExtractor(t, `{"semanticScanEnabled":false}`)
	fb2.small = func(string, string) (string, bool, error) { return "", false, errors.New("bridge down") }
	fb2.turns["t"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn("a", "talk about Alma", "2026-11-01")}}
	if err := s2.extractForThread(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if n, _ := countContours(context.Background(), db2); n != 0 {
		t.Fatal("a failed clerk call recorded terms")
	}
	_ = db
}

func TestExtractorSemanticScan(t *testing.T) {
	s, fb, db, reg := newExtractor(t, `{"passiveEnabled":false}`)
	routetest.Want(t, reg, "POST", "/api/crystal/seeds", `{"name":"倒后镜"}`, 200)
	if _, err := db.Exec(`UPDATE crystals SET checklist = '{"a":{"value":"rear mirror"},"b":{"value":""},"c":"x"}' WHERE origin = 'seed'`); err != nil {
		t.Fatal(err)
	}
	var keys []string
	ready := true
	fb.embed = func(texts []string) ([][]float64, bool, error) {
		fb.mu.Lock()
		keys = append(keys, texts...)
		fb.mu.Unlock()
		if !ready {
			return nil, false, nil
		}
		return [][]float64{{0.6, 0.8}}, true, nil
	}
	fb.turns["t"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn("a", "the mirror behind the car", "2026-11-01")}}
	if err := s.extractForThread(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{"the mirror behind the car", "倒后镜 | rear mirror"}) {
		t.Fatalf("embedded %q", keys)
	}
	if got := fb.seen("crystal_material_added"); len(got) != 1 || !strings.Contains(got[0], `"source":"auto-semantic"`) {
		t.Fatalf("events = %q", got)
	}

	// The seed's vector is cached by key: the next turn embeds only itself.
	keys = nil
	fb.turns["t"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn("b", "another mirror question", "2026-11-01")}}
	if err := s.extractForThread(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{"another mirror question"}) {
		t.Fatalf("embedded %q", keys)
	}

	// Not loaded: nothing attached, nothing loaded.
	ready = false
	fb.turns["t"] = &nodebridge.CrystalTurns{Found: true, Rows: []nodebridge.CrystalTurn{turn("c", "a third mirror question", "2026-11-01")}}
	if err := s.extractForThread(context.Background(), "t"); err != nil {
		t.Fatal(err)
	}
	if got := fb.seen("crystal_material_added"); len(got) != 2 {
		t.Fatalf("events = %q", got)
	}
}

func TestScheduleDebouncePerThread(t *testing.T) {
	s, fb, _, _ := newExtractor(t, "")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s.Schedule([]string{"x", "y"}[i%2])
		}(i)
	}
	wg.Wait()
	s.Wait()
	if fb.calls["turns"] != 2 {
		t.Fatalf("runs = %d, want one per thread", fb.calls["turns"])
	}
	s.Schedule("x")
	s.Wait()
	if fb.calls["turns"] != 3 {
		t.Fatalf("runs = %d after the window", fb.calls["turns"])
	}
}

func TestTermHelpers(t *testing.T) {
	for in, want := range map[string]string{"alma": "tyivm2s", "倒后镜": "t3fb65h", "a very long english term x": "t1eqsmdu", "😀ab": "tokfm2j"} {
		if got := termID(in); got != want {
			t.Errorf("termID(%q) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"  “Alma”  ": "alma", "《倒后镜》": "倒后镜", "Foo   Bar": "foo bar", "x": "", "1234": "", "这个": "", "Stuff": "",
		"((ab": "ab", "Ab_C-1.2": "ab_c-1.2", "Ünï": "Ünï", "abcdefghijklmnopqrstuvwxy": "",
	} {
		got, ok := normalizeTerm(in)
		if !ok {
			got = ""
		}
		if got != want {
			t.Errorf("normalizeTerm(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"```json\n[1]\n```": "[1]", "```": "", "````": "`", " [] ": "[]", "```json```": ""} {
		if got := stripFence(in); got != want {
			t.Errorf("stripFence(%q) = %q, want %q", in, got, want)
		}
	}
	if got := parseExtractedTerms(`["a",1,"b",null]`, true); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("parse = %q", got)
	}
	if got := parseExtractedTerms(`{"a":1}`, true); got != nil {
		t.Errorf("parse object = %q", got)
	}
	long := strings.Repeat("x", 241)
	if got := stripToUserProse("hi <system-reminder>s\n</system-reminder> there\n" + long + "\nend"); got != "hi   there\nend" {
		t.Errorf("prose = %q", got)
	}
	if got := slice16("a😀b", 2); got != "a" {
		t.Errorf("slice16 = %q", got)
	}
	if got := jsLower("İX"); got != "i̇x" {
		t.Errorf("jsLower = %q", got)
	}
	if c := cosine([]float64{0.6, 0.8}, []float64{0.6, 0.8}); c < 0.999 {
		t.Errorf("cosine = %v", c)
	}
}

func TestSemanticScanDoesNotResurrectDismissedSeed(t *testing.T) {
	s, fb, db, reg := newExtractor(t, `{"passiveEnabled":false,"semanticScanEnabled":true}`)
	ctx := context.Background()

	seed := routetest.Obj(t, reg, "POST", "/api/crystal/seeds", `{"name":"小飞机"}`, 200)
	id := seed.Val("id").(string)

	dismissedOnce := false
	fb.embed = func(texts []string) ([][]float64, bool, error) {
		if !dismissedOnce {
			dismissedOnce = true
			// Simulate user dismissing the seed while semantic embedding is in flight.
			routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/dismiss", `{}`, 200)
		}
		out := make([][]float64, len(texts))
		for i := range texts {
			out[i] = []float64{1, 0}
		}
		return out, true, nil
	}
	fb.turns["th-race"] = &nodebridge.CrystalTurns{
		Found: true,
		Rows:  []nodebridge.CrystalTurn{turn("a-race", "那个飞行器的最新进度如何", "2026-12-31")},
	}

	if err := s.extractForThread(ctx, "th-race"); err != nil {
		t.Fatalf("extractForThread: %v", err)
	}

	c, err := getCrystal(ctx, db, id)
	if err != nil || c == nil {
		t.Fatalf("getCrystal(%s) = %v, %v", id, c, err)
	}
	if c.Stage != "dismissed" || c.Dormant != 1 || c.Slot != nil || c.Notified != 1 {
		t.Fatalf("semantic scan resurrected dismissed seed: %+v", c)
	}
	mats, err := listMaterials(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(mats) != 0 {
		t.Fatalf("expected 0 materials on dismissed seed, got %d", len(mats))
	}
	if got := fb.seen("crystal_material_added "); len(got) != 0 {
		t.Fatalf("expected no crystal_material_added broadcast, got %v", got)
	}
}
