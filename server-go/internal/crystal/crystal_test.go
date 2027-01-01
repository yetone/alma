package crystal

import (
	"context"
	"database/sql"
	"strconv"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

const schema = `
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);
CREATE TABLE crystal_bundles (id TEXT PRIMARY KEY, name TEXT, thread_id TEXT NOT NULL, anchor_ids TEXT NOT NULL, created_at TEXT NOT NULL);
`

const defaults = `{"passiveEnabled":true,"semanticScanEnabled":true,"contour":{"count":4,"turns":3,"spread":2},"nucleus":{"count":8,"turns":5,"spread":2},"dormantDays":14}`

func TestConfigAndBundles(t *testing.T) {
	db := routetest.DB(t, schema)
	reg := router.New("")
	(&Service{DB: func() *sql.DB { return db }}).Register(reg)

	if got := string(jsonx.Marshal(routetest.Obj(t, reg, "GET", "/api/crystal/config", "", 200))); got != `{"config":`+defaults+`,"defaults":`+defaults+`,"seedSlots":3}` {
		t.Fatalf("config = %s", got)
	}
	if _, err := db.Exec(`INSERT INTO app_settings VALUES ('default', '{"crystal":{"passiveEnabled":false,"contour":{"count":20,"turns":1.5},"nucleus":{"count":9},"dormantDays":99999}}')`); err != nil {
		t.Fatal(err)
	}
	c := routetest.Obj(t, reg, "GET", "/api/crystal/config", "", 200).Val("config")
	want := `{"passiveEnabled":false,"semanticScanEnabled":true,"contour":{"count":20,"turns":2,"spread":2},"nucleus":{"count":20,"turns":5,"spread":2},"dormantDays":3650}`
	if got := string(jsonx.Marshal(c)); got != want {
		t.Fatalf("config = %s", got)
	}

	for _, q := range []string{
		`INSERT INTO crystal_bundles VALUES ('b1', NULL, 't1', '["a"]', '2026-01-01')`,
		`INSERT INTO crystal_bundles VALUES ('b2', 'n', 't1', '[]', '2026-01-02')`,
		`INSERT INTO crystal_bundles VALUES ('b3', 'm', 't2', '[]', '2026-01-03')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got := string(jsonx.Marshal(routetest.Want(t, reg, "GET", "/api/crystal/bundles?threadId=t1", "", 200)))
	if got != `[{"id":"b2","name":"n","thread_id":"t1","anchor_ids":"[]","created_at":"2026-01-02"},{"id":"b1","name":null,"thread_id":"t1","anchor_ids":"[\"a\"]","created_at":"2026-01-01"}]` {
		t.Fatalf("bundles = %s", got)
	}
	for _, q := range []string{"", "?threadId=", "?threadId=t1&threadId=t2"} {
		if l := routetest.Want(t, reg, "GET", "/api/crystal/bundles"+q, "", 200).([]any); len(l) != 3 {
			t.Fatalf("%q: %d bundles", q, len(l))
		}
	}
}

func overviewIDs(t *testing.T, reg *router.Registry, key string) []string {
	t.Helper()
	ov := routetest.Obj(t, reg, "GET", "/api/crystal/overview", "", 200)
	arr, ok := ov.Val(key).([]any)
	if !ok {
		t.Fatalf("overview.%s is not an array: %#v", key, ov.Val(key))
	}
	var out []string
	for _, x := range arr {
		o, _ := jsonx.AsObject(x)
		if o != nil {
			if id, ok := o.Val("id").(string); ok {
				out = append(out, id)
			}
		}
	}
	return out
}

func containsID(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func TestDismissSeedAndGuards(t *testing.T) {
	_, fb, _, reg := newExtractor(t, "")

	// Unknown crystal -> 404.
	if errObj := routetest.Obj(t, reg, "POST", "/api/crystal/cry_missing/dismiss", `{}`, 404); errObj.Val("error") != "crystal not found" {
		t.Fatalf("unknown dismiss = %s", jsonx.MarshalString(errObj))
	}

	// Create a seed (slotted).
	seed := routetest.Obj(t, reg, "POST", "/api/crystal/seeds", `{"name":"噪点晶种"}`, 200)
	id := seed.Val("id").(string)
	if !containsID(overviewIDs(t, reg, "slots"), id) || containsID(overviewIDs(t, reg, "dismissed"), id) {
		t.Fatalf("initial seed not in slots")
	}

	// Dismiss frees slot and moves crystal to overview.dismissed.
	dis := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/dismiss", `{}`, 200)
	if dis.Val("stage") != "dismissed" || dis.Val("dormant") != float64(1) || dis.Val("slot") != nil || dis.Val("notified") != float64(1) {
		t.Fatalf("dismissed row = %s", jsonx.MarshalString(dis))
	}
	if len(fb.seen("crystal_dismissed ")) != 1 {
		t.Fatalf("expected crystal_dismissed broadcast, got %v", fb.events)
	}
	if containsID(overviewIDs(t, reg, "slots"), id) || containsID(overviewIDs(t, reg, "backpack"), id) || !containsID(overviewIDs(t, reg, "dismissed"), id) {
		t.Fatalf("overview after dismiss: slots=%v backpack=%v dismissed=%v",
			overviewIDs(t, reg, "slots"), overviewIDs(t, reg, "backpack"), overviewIDs(t, reg, "dismissed"))
	}

	// Dismissed crystal cannot occupy a slot or be confirmed.
	if errObj := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/slot", `{"slot":1}`, 400); errObj.Val("error") != "crystal is dismissed" {
		t.Fatalf("slot dismissed = %s", jsonx.MarshalString(errObj))
	}
	if errObj := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/confirm", `{}`, 400); errObj.Val("error") != "crystal is dismissed" {
		t.Fatalf("confirm dismissed = %s", jsonx.MarshalString(errObj))
	}

	// Restore brings it back to backpack as dormant candidate.
	res := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/dismiss", `{"dismissed":false}`, 200)
	if res.Val("stage") != "candidate" || res.Val("dormant") != float64(1) || res.Val("slot") != nil || res.Val("notified") != float64(1) {
		t.Fatalf("restored row = %s", jsonx.MarshalString(res))
	}
	if len(fb.seen("crystal_restored ")) != 1 {
		t.Fatalf("expected crystal_restored broadcast, got %v", fb.events)
	}
	if containsID(overviewIDs(t, reg, "dismissed"), id) || !containsID(overviewIDs(t, reg, "backpack"), id) {
		t.Fatalf("overview after restore: backpack=%v dismissed=%v", overviewIDs(t, reg, "backpack"), overviewIDs(t, reg, "dismissed"))
	}

	// Restored seed can be slotted again.
	slotted := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/slot", `{"slot":1}`, 200)
	if slotted.Val("slot") != float64(1) || slotted.Val("dormant") != float64(0) {
		t.Fatalf("re-slotted row = %s", jsonx.MarshalString(slotted))
	}

	// Formal crystal cannot be dismissed.
	routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/type", `{"type":"concept"}`, 200)
	confirmBody := `{"checklist":{` +
		`"definition":{"value":"d","sources":["note:1"]},` +
		`"includes":{"value":"i","sources":["note:1"]},` +
		`"excludes":{"value":"e","sources":["note:1"]},` +
		`"examples":{"value":"x","sources":["note:1"]},` +
		`"source":{"value":"s","sources":["note:1"]}}}`
	formal := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/confirm", confirmBody, 200)
	if formal.Val("stage") != "formal" {
		t.Fatalf("expected formal, got %s", jsonx.MarshalString(formal))
	}
	if errObj := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/dismiss", `{}`, 400); errObj.Val("error") != "cannot dismiss formal crystal" {
		t.Fatalf("dismiss formal = %s", jsonx.MarshalString(errObj))
	}
}

func TestDismissNucleusNeverResurrects(t *testing.T) {
	cfgJSON := `{"contour":{"count":2,"turns":2,"spread":1},"nucleus":{"count":2,"turns":2,"spread":1}}`
	_, fb, db, reg := newExtractor(t, cfgJSON)
	ctx := context.Background()
	cfg, err := storedConfig(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	bc := func(typ string, data any) {
		events = append(events, typ)
	}

	// Nucleate a term across two turns.
	if err := recordTermOccurrences(ctx, db, []string{"噪音术语"}, occurrence{"th1", "a1", "2026-12-30"}, cfg, bc); err != nil {
		t.Fatal(err)
	}
	if err := recordTermOccurrences(ctx, db, []string{"噪音术语"}, occurrence{"th1", "a2", "2026-12-30"}, cfg, bc); err != nil {
		t.Fatal(err)
	}
	backpack := overviewIDs(t, reg, "backpack")
	if len(backpack) != 1 {
		t.Fatalf("expected 1 nucleus in backpack, got %v", backpack)
	}
	nid := backpack[0]
	matsBefore, err := listMaterials(ctx, db, nid)
	if err != nil {
		t.Fatal(err)
	}
	if len(matsBefore) != 2 {
		t.Fatalf("expected 2 initial materials, got %d", len(matsBefore))
	}

	// Dismiss the nucleus.
	dis := routetest.Obj(t, reg, "POST", "/api/crystal/"+nid+"/dismiss", `{}`, 200)
	if dis.Val("stage") != "dismissed" || dis.Val("dormant") != float64(1) {
		t.Fatalf("dismissed nucleus = %s", jsonx.MarshalString(dis))
	}
	if containsID(overviewIDs(t, reg, "backpack"), nid) || !containsID(overviewIDs(t, reg, "dismissed"), nid) {
		t.Fatalf("dismissed nucleus not moved out of backpack")
	}

	// Re-encountering the term must NOT add material, wake it, or nucleate a new crystal.
	events = nil
	if err := recordTermOccurrences(ctx, db, []string{"噪音术语"}, occurrence{"th2", "a3", "2026-12-31"}, cfg, bc); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("expected no events for dismissed nucleus, got %v", events)
	}
	matsAfter, err := listMaterials(ctx, db, nid)
	if err != nil {
		t.Fatal(err)
	}
	if len(matsAfter) != 2 {
		t.Fatalf("dismissed nucleus gained material: %d", len(matsAfter))
	}
	c, err := getCrystal(ctx, db, nid)
	if err != nil || c == nil {
		t.Fatalf("getCrystal(%s) = %v, %v", nid, c, err)
	}
	if c.Stage != "dismissed" || c.Dormant != 1 || c.Notified != 1 {
		t.Fatalf("dismissed nucleus state mutated: %+v", c)
	}
	all, err := listCrystals(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("expected 1 crystal total (no re-nucleation), got %d", len(all))
	}
	tr, err := getTerm(ctx, db, termID("噪音术语"))
	if err != nil || tr == nil || tr.Status != "nucleus" || tr.CrystalID == nil || *tr.CrystalID != nid {
		t.Fatalf("crystal_terms row unexpected: %+v, err=%v", tr, err)
	}

	// Restoring returns it to backpack; a subsequent occurrence wakes it again.
	routetest.Obj(t, reg, "POST", "/api/crystal/"+nid+"/dismiss", `{"dismissed":false}`, 200)
	if len(fb.seen("crystal_restored ")) != 1 {
		t.Fatalf("expected crystal_restored broadcast, got %v", fb.events)
	}
	if err := recordTermOccurrences(ctx, db, []string{"噪音术语"}, occurrence{"th2", "a4", "2026-12-31"}, cfg, bc); err != nil {
		t.Fatal(err)
	}
	matsWoken, err := listMaterials(ctx, db, nid)
	if err != nil {
		t.Fatal(err)
	}
	if len(matsWoken) != 3 {
		t.Fatalf("restored nucleus did not accumulate material: %d", len(matsWoken))
	}
	c, _ = getCrystal(ctx, db, nid)
	if c.Dormant != 0 || len(events) != 1 || events[0] != "crystal_woken" {
		t.Fatalf("restored nucleus did not wake: dormant=%d events=%v", c.Dormant, events)
	}
}

func TestRelatedCrystalsExcludesDismissed(t *testing.T) {
	_, _, db, reg := newExtractor(t, "")
	ctx := context.Background()

	a := routetest.Obj(t, reg, "POST", "/api/crystal/seeds", `{"name":"晶种A"}`, 200).Val("id").(string)
	b := routetest.Obj(t, reg, "POST", "/api/crystal/seeds", `{"name":"晶种B"}`, 200).Val("id").(string)
	sharedRef := `{"text":"共享材料"}`
	if _, err := addMaterial(ctx, db, a, "note", sharedRef, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := addMaterial(ctx, db, b, "note", sharedRef, "user"); err != nil {
		t.Fatal(err)
	}

	rel, err := relatedCrystals(ctx, db, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel) != 1 {
		t.Fatalf("expected 1 related crystal before dismiss, got %d", len(rel))
	}

	// Dismiss B -> excluded from A's related crystals.
	routetest.Obj(t, reg, "POST", "/api/crystal/"+b+"/dismiss", `{}`, 200)
	rel, err = relatedCrystals(ctx, db, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel) != 0 {
		t.Fatalf("expected 0 related crystals after dismiss, got %d", len(rel))
	}

	// Restore B -> included again.
	routetest.Obj(t, reg, "POST", "/api/crystal/"+b+"/dismiss", `{"dismissed":false}`, 200)
	rel, err = relatedCrystals(ctx, db, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel) != 1 {
		t.Fatalf("expected 1 related crystal after restore, got %d", len(rel))
	}
}

func TestDismissedReadOnlyGuards(t *testing.T) {
	_, _, db, reg := newExtractor(t, "")
	ctx := context.Background()

	seed := routetest.Obj(t, reg, "POST", "/api/crystal/seeds", `{"name":"只读防护测试"}`, 200)
	id := seed.Val("id").(string)
	routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/type", `{"type":"concept"}`, 200)
	routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/material", `{"kind":"note","ref":{"text":"初始材料"}}`, 200)
	mats, err := listMaterials(ctx, db, id)
	if err != nil || len(mats) != 1 {
		t.Fatalf("listMaterials = %v, %v", mats, err)
	}
	mid := strconv.FormatInt(mats[0].ID, 10)

	routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/dismiss", `{}`, 200)

	cases := []struct {
		name, method, path, body string
	}{
		{"slot", "POST", "/api/crystal/" + id + "/slot", `{"slot":1}`},
		{"dormant", "POST", "/api/crystal/" + id + "/dormant", `{"dormant":false}`},
		{"type", "POST", "/api/crystal/" + id + "/type", `{"type":"entity"}`},
		{"checklist", "PUT", "/api/crystal/" + id + "/checklist", `{"field":"definition","value":"x","sources":["note:` + mid + `"]}`},
		{"postMaterial", "POST", "/api/crystal/" + id + "/material", `{"kind":"note","ref":{"text":"新增材料"}}`},
		{"deleteMaterial", "DELETE", "/api/crystal/" + id + "/material/" + mid, ``},
		{"prefill", "POST", "/api/crystal/" + id + "/prefill", `{}`},
		{"confirm", "POST", "/api/crystal/" + id + "/confirm", `{}`},
		{"cancel", "POST", "/api/crystal/" + id + "/cancel", `{}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errObj := routetest.Obj(t, reg, tc.method, tc.path, tc.body, 400)
			if errObj.Val("error") != "crystal is dismissed" {
				t.Fatalf("%s: got %s, want crystal is dismissed", tc.name, jsonx.MarshalString(errObj))
			}
		})
	}

	c, err := getCrystal(ctx, db, id)
	if err != nil || c == nil || c.Stage != "dismissed" || c.Dormant != 1 || c.Slot != nil {
		t.Fatalf("dismissed crystal mutated: %+v, err=%v", c, err)
	}
	matsAfter, err := listMaterials(ctx, db, id)
	if err != nil || len(matsAfter) != 1 {
		t.Fatalf("materials mutated: %d, err=%v", len(matsAfter), err)
	}
}

func TestPrefillRaceConditions(t *testing.T) {
	setup := func(t *testing.T) (*fakeBridge, *sql.DB, *router.Registry, string, string) {
		t.Helper()
		_, fb, db, reg := newExtractor(t, "")
		seed := routetest.Obj(t, reg, "POST", "/api/crystal/seeds", `{"name":"预填竞态测试"}`, 200)
		id := seed.Val("id").(string)
		routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/type", `{"type":"concept"}`, 200)
		routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/material", `{"kind":"note","ref":{"text":"这是一段可供预填的材料。"}}`, 200)
		mats, err := listMaterials(context.Background(), db, id)
		if err != nil || len(mats) != 1 {
			t.Fatalf("listMaterials = %v, %v", mats, err)
		}
		return fb, db, reg, id, "note:" + strconv.FormatInt(mats[0].ID, 10)
	}

	t.Run("dismissed_during_llm_call", func(t *testing.T) {
		fb, db, reg, id, tag := setup(t)
		fb.small = func(_, _ string) (string, bool, error) {
			routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/dismiss", `{}`, 200)
			return `{"definition":{"value":"模型草稿","sources":["` + tag + `"]}}`, true, nil
		}
		errObj := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/prefill", `{}`, 400)
		if errObj.Val("error") != "crystal is dismissed" {
			t.Fatalf("got %s, want crystal is dismissed", jsonx.MarshalString(errObj))
		}
		c, err := getCrystal(context.Background(), db, id)
		if err != nil || c == nil || c.Stage != "dismissed" || c.Checklist != "{}" {
			t.Fatalf("crystal overwritten after dismiss race: %+v, err=%v", c, err)
		}
	})

	t.Run("type_changed_during_llm_call", func(t *testing.T) {
		fb, db, reg, id, tag := setup(t)
		fb.small = func(_, _ string) (string, bool, error) {
			routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/type", `{"type":"entity"}`, 200)
			return `{"definition":{"value":"模型草稿","sources":["` + tag + `"]}}`, true, nil
		}
		routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/prefill", `{}`, 409)
		c, err := getCrystal(context.Background(), db, id)
		if err != nil || c == nil || c.Type == nil || *c.Type != "entity" || c.Checklist != "{}" {
			t.Fatalf("crystal overwritten after type-change race: %+v, err=%v", c, err)
		}
	})

	t.Run("concurrent_checklist_edit_preserved", func(t *testing.T) {
		fb, db, reg, id, tag := setup(t)
		fb.small = func(_, _ string) (string, bool, error) {
			routetest.Obj(t, reg, "PUT", "/api/crystal/"+id+"/checklist",
				`{"field":"definition","value":"用户手写","sources":["`+tag+`"]}`, 200)
			return `{"definition":{"value":"模型旧草稿","sources":["` + tag + `"]},"includes":{"value":"模型补充","sources":["` + tag + `"]}}`, true, nil
		}
		res := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/prefill", `{}`, 200)
		cl, _ := jsonx.AsObject(res.Val("checklist"))
		def, _ := jsonx.AsObject(cl.Val("definition"))
		inc, _ := jsonx.AsObject(cl.Val("includes"))
		if def == nil || def.Val("value") != "用户手写" {
			t.Fatalf("user edit overwritten: checklist=%s", jsonx.MarshalString(cl))
		}
		if inc == nil || inc.Val("value") != "模型补充" {
			t.Fatalf("empty field not merged: checklist=%s", jsonx.MarshalString(cl))
		}
		c, _ := getCrystal(context.Background(), db, id)
		stored, _ := jsonx.Parse([]byte(c.Checklist))
		so, _ := jsonx.AsObject(stored)
		sdef, _ := jsonx.AsObject(so.Val("definition"))
		if sdef == nil || sdef.Val("value") != "用户手写" {
			t.Fatalf("stored checklist lost user edit: %s", c.Checklist)
		}
	})

	t.Run("concurrent_conflict_flag_preserved", func(t *testing.T) {
		fb, db, reg, id, tag := setup(t)
		fb.small = func(_, _ string) (string, bool, error) {
			routetest.Obj(t, reg, "PUT", "/api/crystal/"+id+"/checklist",
				`{"field":"definition","conflict":true}`, 200)
			return `{"definition":{"value":"模型覆盖尝试","sources":["` + tag + `"]},"includes":{"value":"模型补充","sources":["` + tag + `"]}}`, true, nil
		}
		res := routetest.Obj(t, reg, "POST", "/api/crystal/"+id+"/prefill", `{}`, 200)
		cl, _ := jsonx.AsObject(res.Val("checklist"))
		def, _ := jsonx.AsObject(cl.Val("definition"))
		inc, _ := jsonx.AsObject(cl.Val("includes"))
		if def == nil || def.Val("conflict") != true || def.Val("value") != "" {
			t.Fatalf("conflict-marked field overwritten: checklist=%s", jsonx.MarshalString(cl))
		}
		if inc == nil || inc.Val("value") != "模型补充" {
			t.Fatalf("empty field not merged: checklist=%s", jsonx.MarshalString(cl))
		}
		c, _ := getCrystal(context.Background(), db, id)
		stored, _ := jsonx.Parse([]byte(c.Checklist))
		so, _ := jsonx.AsObject(stored)
		sdef, _ := jsonx.AsObject(so.Val("definition"))
		if sdef == nil || sdef.Val("conflict") != true || sdef.Val("value") != "" {
			t.Fatalf("stored checklist lost conflict flag: %s", c.Checklist)
		}
	})
}
