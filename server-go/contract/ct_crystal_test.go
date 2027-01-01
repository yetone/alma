//go:build contract

package contract

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// Crystals (结晶) have no DELETE route: tests create seeds with unique
// names and, when they end, take every seed they made out of its slot
// (POST /:id/slot {slot:null} sends it to the backpack), because only
// three seeds may hold a slot at a time.

var crystalRowShape = obj{
	"id": "string", "origin": "string", "stage": "string", "name": "string", "type": "string|null",
	"dormant": "number", "slot": "number|null", "term_id": "string|null", "checklist": "string",
	"notified": "number", "created_at": "string", "updated_at": "string", "formal_at": "string|null",
}

var conceptFields = []string{"definition", "includes", "excludes", "examples", "source"}

// ctCrystalSeed creates a seed and frees its slot when the test ends.
func ctCrystalSeed(t *testing.T, c *ctClient, body map[string]any) map[string]any {
	t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	if _, ok := body["name"]; !ok {
		body["name"] = uniq("ct seed")
	}
	seed := c.post("/api/crystal/seeds", body).Want(200).Obj()
	id := str(seed["id"])
	t.Cleanup(func() { c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": nil}) })
	return seed
}

// ctCrystalActive returns the seeds holding a slot.
func ctCrystalActive(t *testing.T, c *ctClient) []any {
	t.Helper()
	ov := c.get("/api/crystal/overview").Want(200).Obj()
	a, _ := ov["slots"].([]any)
	return a
}

func TestCtCrystalOverviewAndConfig(t *testing.T) {
	c := newClient(t)
	// route: GET /api/crystal/overview
	ov := c.get("/api/crystal/overview").Want(200).Obj()
	assertShape(t, "overview", ov, obj{
		"contourCount": "number", "slots": arr{crystalRowShape}, "slotCapacity": 3.0,
		"backpack": arr{crystalRowShape}, "formal": arr{crystalRowShape}, "dismissed": arr{crystalRowShape}, "types": arr{"string"},
	})
	types := ov["types"].([]any)
	want := []string{"entity", "concept", "claim", "process", "rule", "project"}
	if len(types) != len(want) {
		t.Fatalf("types = %v, want %v", types, want)
	}
	for i, w := range want {
		if types[i] != w {
			t.Fatalf("types = %v, want %v", types, want)
		}
	}

	gateShape := obj{"count": "number", "turns": "number", "spread": "number"}
	cfgShape := obj{"passiveEnabled": "bool", "semanticScanEnabled": "bool", "contour": gateShape, "nucleus": gateShape, "dormantDays": "number"}
	// route: GET /api/crystal/config
	cfg := c.get("/api/crystal/config").Want(200).Obj()
	assertShape(t, "config", cfg, obj{"config": cfgShape, "defaults": cfgShape, "seedSlots": 3.0})
	assertShape(t, "defaults", cfg["defaults"], obj{
		"passiveEnabled": true, "semanticScanEnabled": true, "dormantDays": 14.0,
		"contour": obj{"count": 4.0, "turns": 3.0, "spread": 2.0},
		"nucleus": obj{"count": 8.0, "turns": 5.0, "spread": 2.0},
	})
	orig := cfg["config"]
	t.Cleanup(func() { c.put("/api/crystal/config", orig) })

	ws := wsDial(t, "/ws/threads")
	mark := ws.mark()
	// Values are clamped, and a nucleus is never easier than a contour.
	// route: PUT /api/crystal/config
	got := c.put("/api/crystal/config", map[string]any{
		"passiveEnabled": false,
		"contour":        map[string]any{"count": 1, "turns": 9, "spread": 0},
		"nucleus":        map[string]any{"count": 3, "turns": 300, "spread": "x"},
		"dormantDays":    99999,
	}).Want(200).Obj()
	wantCfg := obj{
		"passiveEnabled": false, "semanticScanEnabled": true, "dormantDays": 3650.0,
		"contour": obj{"count": 2.0, "turns": 9.0, "spread": 1.0},
		"nucleus": obj{"count": 3.0, "turns": 200.0, "spread": 2.0},
	}
	assertShape(t, "PUT config", got, obj{"config": wantCfg})
	ev := ws.waitFor(mark, 5*time.Second, "crystal_config_changed", isType("crystal_config_changed"))
	assertShape(t, "crystal_config_changed", ev["data"], wantCfg)
	assertShape(t, "GET after PUT", c.get("/api/crystal/config").Want(200).Obj(), obj{"config": wantCfg})

	// An empty body resets to the defaults.
	reset := c.put("/api/crystal/config", map[string]any{}).Want(200).Obj()
	if a, b := ctJSON(reset["config"]), ctJSON(cfg["defaults"]); a != b {
		t.Fatalf("PUT {}: config %s, want the defaults %s", a, b)
	}
}

func TestCtCrystalBundles(t *testing.T) {
	c := newClient(t)
	thread := uniq("ct-thread")
	// route: POST /api/crystal/bundles
	for _, bad := range []any{
		map[string]any{},
		map[string]any{"threadId": thread},
		map[string]any{"threadId": thread, "anchorIds": []string{}},
		map[string]any{"threadId": 7, "anchorIds": []string{"a"}},
	} {
		r := c.post("/api/crystal/bundles", bad).Want(400).Obj()
		if r["error"] != "threadId and anchorIds are required" {
			t.Fatalf("bundles %v: %v", bad, r)
		}
	}
	b1 := c.post("/api/crystal/bundles", map[string]any{"threadId": thread, "anchorIds": []any{"a1", 2}, "name": "  named  "}).Want(200).Obj()
	assertShape(t, "bundle", b1, obj{"id": "string"})
	if !strings.HasPrefix(str(b1["id"]), "bun_") {
		t.Fatalf("bundle id %q lacks bun_ prefix", b1["id"])
	}
	b2 := c.post("/api/crystal/bundles", map[string]any{"threadId": thread, "anchorIds": []string{"a3"}}).Want(200).Obj()

	// route: GET /api/crystal/bundles
	list := c.get("/api/crystal/bundles?threadId=" + esc(thread)).Want(200).Arr()
	assertShape(t, "bundles", list, arr{obj{"id": "string", "name": "string|null", "thread_id": thread, "anchor_ids": "string", "created_at": "string"}})
	if len(list) != 2 {
		t.Fatalf("bundles for %s: %d, want 2", thread, len(list))
	}
	byID := map[string]map[string]any{}
	for _, x := range list {
		m := x.(map[string]any)
		byID[str(m["id"])] = m
	}
	if m := byID[str(b1["id"])]; m == nil || m["name"] != "named" || m["anchor_ids"] != `["a1","2"]` {
		t.Fatalf("bundle 1 stored as %v", m)
	}
	if m := byID[str(b2["id"])]; m == nil || m["name"] != nil {
		t.Fatalf("bundle 2 stored as %v", m)
	}
	all := c.get("/api/crystal/bundles").Want(200).Arr()
	found := false
	for _, x := range all {
		if dig(x, "id") == b1["id"] {
			found = true
		}
	}
	if !found {
		t.Fatalf("GET /api/crystal/bundles (all) lacks %v", b1["id"])
	}
	if n := len(c.get("/api/crystal/bundles?threadId=" + esc(uniq("none"))).Want(200).Arr()); n != 0 {
		t.Fatalf("bundles of an unknown thread: %d", n)
	}
}

func TestCtCrystalSeedLifecycle(t *testing.T) {
	c := newClient(t)
	ws := wsDial(t, "/ws/threads")
	// Keep at least one slot free for this test.
	for _, s := range ctCrystalActive(t, c) {
		if len(ctCrystalActive(t, c)) < 3 {
			break
		}
		c.post("/api/crystal/"+esc(str(dig(s, "id")))+"/slot", map[string]any{"slot": nil}).Want(200)
	}

	// route: POST /api/crystal/seeds
	for _, bad := range []any{map[string]any{}, map[string]any{"name": "   "}, map[string]any{"name": 3}} {
		r := c.post("/api/crystal/seeds", bad).Want(400).Obj()
		if r["error"] != "name is required" {
			t.Fatalf("seeds %v: %v", bad, r)
		}
	}
	thread := uniq("ct-thread")
	bundle := c.post("/api/crystal/bundles", map[string]any{"threadId": thread, "anchorIds": []string{"x"}}).Want(200).Obj()
	name := uniq("ct seed")
	mark := ws.mark()
	seed := ctCrystalSeed(t, c, map[string]any{"name": "  " + name + "  ", "threadId": thread, "bundleIds": []any{bundle["id"]}, "anchorIds": []string{"anc-1"}})
	assertShape(t, "seed", seed, crystalRowShape)
	assertShape(t, "seed", seed, obj{"origin": "seed", "stage": "candidate", "name": name, "type": nil, "dormant": 0.0, "checklist": "{}", "notified": 0.0, "term_id": nil, "formal_at": nil})
	id := str(seed["id"])
	if !strings.HasPrefix(id, "cry_") {
		t.Fatalf("seed id %q lacks cry_ prefix", id)
	}
	slot, _ := seed["slot"].(float64)
	if slot < 1 || slot > 3 {
		t.Fatalf("seed slot %v", seed["slot"])
	}
	ev := ws.waitFor(mark, 5*time.Second, "crystal_seed_created", func(m map[string]any) bool {
		return m["type"] == "crystal_seed_created" && dig(m, "data", "id") == id
	})
	assertShape(t, "crystal_seed_created", ev["data"], obj{"id": id, "name": name, "slot": slot})

	// route: GET /api/crystal/:id
	got := c.get("/api/crystal/" + esc(id)).Want(200).Obj()
	assertShape(t, "crystal", got, obj{
		"id": id, "origin": "seed", "checklist": obj{}, "checklistSpec": nil, "termStats": nil,
		"validation": obj{"ready": false, "missing": arr{"string"}, "conflicted": arr{}},
		"related":    "array",
		"materials":  arr{obj{"id": "number", "crystal_id": id, "kind": "string", "ref": "object", "source": "user", "created_at": "string"}},
	})
	if m := dig(got, "validation", "missing"); len(m.([]any)) != 1 || dig(m, 0) != "type" {
		t.Fatalf("validation.missing of an untyped crystal = %v", m)
	}
	mats := got["materials"].([]any)
	bm, tm := ctMaterialOf(mats, "bundle"), ctMaterialOf(mats, "turn")
	if len(mats) != 2 || dig(bm, "ref", "bundleId") != bundle["id"] ||
		dig(tm, "ref", "anchorId") != "anc-1" || dig(tm, "ref", "threadId") != thread {
		t.Fatalf("materials = %v", mats)
	}
	c.get("/api/crystal/" + esc(uniq("cry"))).Want(404)

	// It is in a slot: overview lists it there, not in the backpack.
	inList := func(list any) bool {
		for _, x := range list.([]any) {
			if dig(x, "id") == id {
				return true
			}
		}
		return false
	}
	ov := c.get("/api/crystal/overview").Want(200).Obj()
	if !inList(ov["slots"]) || inList(ov["backpack"]) {
		t.Fatalf("slotted seed: in slots %v, in backpack %v", inList(ov["slots"]), inList(ov["backpack"]))
	}

	// route: POST /api/crystal/:id/slot
	out := c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": nil}).Want(200).Obj()
	assertShape(t, "slot null", out, obj{"id": id, "slot": nil, "dormant": 1.0})
	ov = c.get("/api/crystal/overview").Want(200).Obj()
	if inList(ov["slots"]) || !inList(ov["backpack"]) {
		t.Fatalf("unslotted seed: in slots %v, in backpack %v", inList(ov["slots"]), inList(ov["backpack"]))
	}
	// A missing slot also means "out of its slot".
	assertShape(t, "slot missing", c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{}).Want(200).Obj(), obj{"slot": nil, "dormant": 1.0})
	// Back into the slot it had: wakes it.
	assertShape(t, "slot back", c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": slot}).Want(200).Obj(), obj{"slot": slot, "dormant": 0.0})
	// Client mistakes: an unknown id is 404, a bad slot 400.
	r := c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": 9}).Want(400).Obj()
	assertShape(t, "bad slot", r, obj{"error": "invalid slot"})
	r = c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": 1.5}).Want(400).Obj()
	assertShape(t, "fractional slot", r, obj{"error": "invalid slot"})
	r = c.post("/api/crystal/"+esc(uniq("cry"))+"/slot", map[string]any{"slot": 1}).Want(404).Obj()
	assertShape(t, "unknown slot", r, obj{"error": "crystal not found"})

	// route: POST /api/crystal/:id/dormant
	assertShape(t, "dormant", c.post("/api/crystal/"+esc(id)+"/dormant", map[string]any{"dormant": true}).Want(200).Obj(), obj{"dormant": 1.0, "slot": nil})
	assertShape(t, "awake", c.post("/api/crystal/"+esc(id)+"/dormant", map[string]any{}).Want(200).Obj(), obj{"dormant": 0.0, "slot": nil})
	assertShape(t, "dormant unknown", c.post("/api/crystal/"+esc(uniq("cry"))+"/dormant", map[string]any{"dormant": true}).Want(404).Obj(), obj{"error": "crystal not found"})
	c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": slot}).Want(200)

	// route: POST /api/crystal/:id/cancel
	can := c.post("/api/crystal/"+esc(id)+"/cancel", map[string]any{}).Want(200).Obj()
	assertShape(t, "cancel keep observing", can, obj{"id": id, "notified": 1.0, "dormant": 0.0, "slot": slot})
	can = c.post("/api/crystal/"+esc(id)+"/cancel", map[string]any{"keepObserving": false}).Want(200).Obj()
	assertShape(t, "cancel to backpack", can, obj{"notified": 1.0, "dormant": 1.0, "slot": nil})
	assertShape(t, "cancel unknown", c.post("/api/crystal/"+esc(uniq("cry"))+"/cancel", nil).Want(404).Obj(), obj{"error": "crystal not found"})
}

func TestCtCrystalSlotsFull(t *testing.T) {
	c := newClient(t)
	for len(ctCrystalActive(t, c)) < 3 {
		ctCrystalSeed(t, c, nil)
	}
	// route: POST /api/crystal/seeds
	r := c.post("/api/crystal/seeds", map[string]any{"name": uniq("ct seed")}).Want(409).Obj()
	assertShape(t, "slots full", r, obj{"error": "slots_full", "code": "slots_full"})

	// A seed in the backpack can't take a slot another seed holds.
	back := ctCrystalSeedAfterFree(t, c)
	heldSlot := dig(ctCrystalActive(t, c), 0, "slot")
	// route: POST /api/crystal/:id/slot
	r = c.post("/api/crystal/"+esc(back)+"/slot", map[string]any{"slot": heldSlot}).Want(409).Obj()
	assertShape(t, "slot clash", r, obj{"code": "slots_full"})
}

// ctCrystalSeedAfterFree makes a seed, then sends it to the backpack, and
// returns its id. Needs a free slot: frees the first active one if none.
func ctCrystalSeedAfterFree(t *testing.T, c *ctClient) string {
	t.Helper()
	act := ctCrystalActive(t, c)
	if len(act) >= 3 {
		first := str(dig(act, 0, "id"))
		firstSlot := dig(act, 0, "slot")
		c.post("/api/crystal/"+esc(first)+"/slot", map[string]any{"slot": nil}).Want(200)
		s := ctCrystalSeed(t, c, nil)
		id := str(s["id"])
		c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": nil}).Want(200)
		c.post("/api/crystal/"+esc(first)+"/slot", map[string]any{"slot": firstSlot}).Want(200)
		return id
	}
	s := ctCrystalSeed(t, c, nil)
	id := str(s["id"])
	c.post("/api/crystal/"+esc(id)+"/slot", map[string]any{"slot": nil}).Want(200)
	return id
}

func TestCtCrystalChecklistAndConfirm(t *testing.T) {
	c := newClient(t)
	ws := wsDial(t, "/ws/threads")
	// A backpack seed works as well as a slotted one and needs no free slot.
	id := ctCrystalSeedAfterFree(t, c)
	base := "/api/crystal/" + esc(id)

	// route: GET /api/crystal/:id/validate
	assertShape(t, "validate untyped", c.get(base+"/validate").Want(200).Obj(), obj{"ready": false, "missing": arr{"type"}, "conflicted": arr{}})
	assertShape(t, "validate unknown", c.get("/api/crystal/"+esc(uniq("cry"))+"/validate").Want(404).Obj(), obj{"error": "crystal not found"})

	// route: PUT /api/crystal/:id/checklist
	assertShape(t, "checklist no field", c.put(base+"/checklist", map[string]any{"value": "x"}).Want(400).Obj(), obj{"error": "field is required"})
	assertShape(t, "checklist untyped", c.put(base+"/checklist", map[string]any{"field": "definition", "value": "x"}).Want(400).Obj(), obj{"error": "field not in this type checklist"})

	// route: POST /api/crystal/:id/type
	assertShape(t, "bad type", c.post(base+"/type", map[string]any{"type": "bogus"}).Want(400).Obj(), obj{"error": "unknown crystal type"})
	assertShape(t, "type unknown id", c.post("/api/crystal/"+esc(uniq("cry"))+"/type", map[string]any{"type": "concept"}).Want(404).Obj(), obj{"error": "crystal not found"})
	ty := c.post(base+"/type", map[string]any{"type": "concept"}).Want(200).Obj()
	assertShape(t, "type", ty, obj{"id": id, "type": "concept", "checklist": "{}", "notified": 0.0})

	full := c.get(base).Want(200).Obj()
	spec := full["checklistSpec"].([]any)
	if len(spec) != len(conceptFields) {
		t.Fatalf("concept checklistSpec = %v", spec)
	}
	for i, f := range conceptFields {
		if spec[i] != f {
			t.Fatalf("concept checklistSpec = %v", spec)
		}
	}
	assertShape(t, "validate typed", c.get(base+"/validate").Want(200).Obj(), obj{"ready": false, "conflicted": arr{}})
	if m := c.get(base + "/validate").Obj()["missing"].([]any); len(m) != 5 {
		t.Fatalf("missing of an empty concept = %v", m)
	}
	assertShape(t, "field not in type", c.put(base+"/checklist", map[string]any{"field": "goal", "value": "x"}).Want(400).Obj(), obj{"error": "field not in this type checklist"})

	// route: POST /api/crystal/:id/confirm
	r := c.post(base+"/confirm", map[string]any{}).Want(409).Obj()
	assertShape(t, "confirm not ready", r, obj{"error": "checklist incomplete", "code": "not_ready", "validation": obj{"ready": false, "missing": "array", "conflicted": "array"}})

	// Fill every field but the last; the last gets a value without a source.
	for _, f := range conceptFields[:4] {
		out := c.put(base+"/checklist", map[string]any{"field": f, "value": f + " v", "sources": []any{"alma://x", 1}}).Want(200).Obj()
		assertShape(t, "checklist "+f, out, obj{"id": id, "checklist": obj{f: obj{"value": f + " v", "sources": arr{"string"}}}})
		if dig(out, "checklist", f, "sources", 1) != "1" {
			t.Fatalf("sources are kept as strings: %v", dig(out, "checklist", f))
		}
	}
	c.put(base+"/checklist", map[string]any{"field": "source", "value": "src"}).Want(200)
	v := c.get(base + "/validate").Want(200).Obj()
	assertShape(t, "one missing", v, obj{"ready": false, "missing": arr{"source"}, "conflicted": arr{}})

	// Adding the source makes it ready: crystal_ready goes out once.
	mark := ws.mark()
	out := c.put(base+"/checklist", map[string]any{"field": "source", "sources": []string{"note:1"}}).Want(200).Obj()
	if dig(out, "checklist", "source", "value") != "src" {
		t.Fatalf("a sources-only edit dropped the value: %v", dig(out, "checklist", "source"))
	}
	ready := ws.waitFor(mark, 5*time.Second, "crystal_ready", func(m map[string]any) bool {
		return m["type"] == "crystal_ready" && dig(m, "data", "id") == id
	})
	assertShape(t, "crystal_ready", ready["data"], obj{"id": id, "name": "string", "type": "concept"})
	ready2 := c.get(base + "/validate").Want(200).Obj()
	assertShape(t, "ready", ready2, obj{"ready": true})
	ctEmpty(t, "ready missing", ready2["missing"])
	ctEmpty(t, "ready conflicted", ready2["conflicted"])
	assertShape(t, "notified", c.get(base).Want(200).Obj(), obj{"notified": 1.0})

	// A conflict flag blocks it.
	c.put(base+"/checklist", map[string]any{"field": "examples", "conflict": true}).Want(200)
	cv := c.get(base + "/validate").Want(200).Obj()
	assertShape(t, "conflicted", cv, obj{"ready": false, "conflicted": arr{"examples"}})
	ctEmpty(t, "conflicted missing", cv["missing"])
	assertShape(t, "confirm conflicted", c.post(base+"/confirm", nil).Want(409).Obj(), obj{"code": "not_ready", "validation": obj{"conflicted": arr{"examples"}}})
	c.put(base+"/checklist", map[string]any{"field": "examples", "conflict": false}).Want(200)

	// Re-typing keeps the fields both types share ("source"), drops the rest.
	retyped := c.post(base+"/type", map[string]any{"type": "entity"}).Want(200).Obj()
	var cl map[string]any
	json.Unmarshal([]byte(str(retyped["checklist"])), &cl)
	if len(cl) != 1 || dig(cl, "source", "value") != "src" {
		t.Fatalf("re-typed checklist = %v", cl)
	}
	c.post(base+"/type", map[string]any{"type": "concept"}).Want(200)

	// Confirm with the checklist in the request: it replaces the stored one.
	checklist := map[string]any{}
	for _, f := range conceptFields {
		checklist[f] = map[string]any{"value": "final " + f, "sources": []string{"alma://src"}}
	}
	newName := uniq("ct formal")
	mark = ws.mark()
	formal := c.post(base+"/confirm", map[string]any{"name": "  " + newName + " ", "checklist": checklist}).Want(200).Obj()
	assertShape(t, "formal", formal, crystalRowShape)
	assertShape(t, "formal", formal, obj{"id": id, "stage": "formal", "name": newName, "formal_at": "string", "slot": nil, "dormant": 0.0})
	ev := ws.waitFor(mark, 5*time.Second, "crystal_formalized", func(m map[string]any) bool {
		return m["type"] == "crystal_formalized" && dig(m, "data", "id") == id
	})
	assertShape(t, "crystal_formalized", ev["data"], obj{"id": id, "name": newName, "type": "concept"})
	got := c.get(base).Want(200).Obj()
	if dig(got, "checklist", "definition", "value") != "final definition" || got["stage"] != "formal" {
		t.Fatalf("after confirm: %v", got)
	}
	ov := c.get("/api/crystal/overview").Want(200).Obj()
	inFormal := false
	for _, x := range ov["formal"].([]any) {
		if dig(x, "id") == id {
			inFormal = true
		}
	}
	if !inFormal {
		t.Fatalf("overview.formal lacks %s", id)
	}
	// Confirming a formal crystal again changes nothing.
	again := c.post(base+"/confirm", map[string]any{"name": "other"}).Want(200).Obj()
	if again["name"] != newName || again["formal_at"] != formal["formal_at"] {
		t.Fatalf("second confirm changed it: %v", again)
	}
	assertShape(t, "dismiss formal", c.post(base+"/dismiss", map[string]any{}).Want(400).Obj(), obj{"error": "cannot dismiss formal crystal"})
	assertShape(t, "confirm unknown", c.post("/api/crystal/"+esc(uniq("cry"))+"/confirm", nil).Want(404).Obj(), obj{"error": "crystal not found"})
}

func TestCtCrystalDismiss(t *testing.T) {
	c := newClient(t)
	ws := wsDial(t, "/ws/threads")
	for _, s := range ctCrystalActive(t, c) {
		if len(ctCrystalActive(t, c)) < 3 {
			break
		}
		c.post("/api/crystal/"+esc(str(dig(s, "id")))+"/slot", map[string]any{"slot": nil}).Want(200)
	}

	seed := ctCrystalSeed(t, c, nil)
	id := str(seed["id"])
	name := str(seed["name"])
	base := "/api/crystal/" + esc(id)
	inList := func(list any) bool {
		for _, x := range list.([]any) {
			if dig(x, "id") == id {
				return true
			}
		}
		return false
	}

	// route: POST /api/crystal/:id/dismiss
	assertShape(t, "dismiss unknown", c.post("/api/crystal/"+esc(uniq("cry"))+"/dismiss", map[string]any{}).Want(404).Obj(), obj{"error": "crystal not found"})

	mark := ws.mark()
	dis := c.post(base+"/dismiss", map[string]any{}).Want(200).Obj()
	assertShape(t, "dismiss", dis, crystalRowShape)
	assertShape(t, "dismiss fields", dis, obj{"id": id, "stage": "dismissed", "dormant": 1.0, "slot": nil, "notified": 1.0})
	ev := ws.waitFor(mark, 5*time.Second, "crystal_dismissed", func(m map[string]any) bool {
		return m["type"] == "crystal_dismissed" && dig(m, "data", "id") == id
	})
	assertShape(t, "crystal_dismissed", ev["data"], obj{"id": id, "name": name})

	ov := c.get("/api/crystal/overview").Want(200).Obj()
	if inList(ov["slots"]) || inList(ov["backpack"]) || !inList(ov["dismissed"]) {
		t.Fatalf("dismissed seed: in slots %v, backpack %v, dismissed %v", inList(ov["slots"]), inList(ov["backpack"]), inList(ov["dismissed"]))
	}

	// Dismissed crystals cannot occupy a slot or be confirmed.
	assertShape(t, "slot dismissed", c.post(base+"/slot", map[string]any{"slot": 1}).Want(400).Obj(), obj{"error": "crystal is dismissed"})
	assertShape(t, "confirm dismissed", c.post(base+"/confirm", map[string]any{}).Want(400).Obj(), obj{"error": "crystal is dismissed"})

	// Restore returns it to the backpack as a dormant candidate.
	mark = ws.mark()
	res := c.post(base+"/dismiss", map[string]any{"dismissed": false}).Want(200).Obj()
	assertShape(t, "restore", res, crystalRowShape)
	assertShape(t, "restore fields", res, obj{"id": id, "stage": "candidate", "dormant": 1.0, "slot": nil, "notified": 1.0})
	ev = ws.waitFor(mark, 5*time.Second, "crystal_restored", func(m map[string]any) bool {
		return m["type"] == "crystal_restored" && dig(m, "data", "id") == id
	})
	assertShape(t, "crystal_restored", ev["data"], obj{"id": id, "name": name})

	ov = c.get("/api/crystal/overview").Want(200).Obj()
	if inList(ov["slots"]) || !inList(ov["backpack"]) || inList(ov["dismissed"]) {
		t.Fatalf("restored seed: in slots %v, backpack %v, dismissed %v", inList(ov["slots"]), inList(ov["backpack"]), inList(ov["dismissed"]))
	}
}

func TestCtCrystalMaterialAndPrefill(t *testing.T) {
	c := newClient(t)
	id := ctCrystalSeedAfterFree(t, c)
	base := "/api/crystal/" + esc(id)

	// route: POST /api/crystal/:id/material
	for _, bad := range []any{
		map[string]any{},
		map[string]any{"kind": "file", "ref": map[string]any{}},
		map[string]any{"kind": "note"},
		map[string]any{"kind": "note", "ref": "text"},
	} {
		assertShape(t, "material bad", c.post(base+"/material", bad).Want(400).Obj(), obj{"error": "kind (turn|bundle|note) and ref are required"})
	}
	c.post("/api/crystal/"+esc(uniq("cry"))+"/material", map[string]any{"kind": "note", "ref": map[string]any{"text": "x"}}).Want(404)

	// route: POST /api/crystal/:id/prefill
	c.post("/api/crystal/"+esc(uniq("cry"))+"/prefill", nil).Want(404)
	assertShape(t, "prefill untyped", c.post(base+"/prefill", nil).Want(409).Obj(), obj{"error": "set a type first"})
	c.post(base+"/type", map[string]any{"type": "claim"}).Want(200)
	assertShape(t, "prefill no materials", c.post(base+"/prefill", nil).Want(409).Obj(), obj{"error": "no materials to draw from"})
	// A bundle (or a turn whose message doesn't exist) has no text to read.
	assertShape(t, "add bundle", c.post(base+"/material", map[string]any{"kind": "bundle", "ref": map[string]any{"bundleId": "bun_x"}}).Want(200).Obj(), obj{"added": true})
	c.post(base+"/material", map[string]any{"kind": "turn", "ref": map[string]any{"threadId": "t", "anchorId": uniq("msg")}}).Want(200)
	assertShape(t, "prefill unreadable", c.post(base+"/prefill", nil).Want(409).Obj(), obj{"error": "materials have no readable text"})

	note := map[string]any{"kind": "note", "ref": map[string]any{"text": "The sky is blue on clear days."}}
	assertShape(t, "add note", c.post(base+"/material", note).Want(200).Obj(), obj{"added": true})
	// The same material twice is stored once.
	assertShape(t, "add note again", c.post(base+"/material", note).Want(200).Obj(), obj{"added": false})
	got := c.get(base).Want(200).Obj()
	mats := got["materials"].([]any)
	if len(mats) != 3 {
		t.Fatalf("materials = %v", mats)
	}
	nm := ctMaterialOf(mats, "note")
	noteID, _ := dig(nm, "id").(float64)
	if nm == nil || dig(nm, "source") != "user" || dig(nm, "ref", "text") != "The sky is blue on clear days." {
		t.Fatalf("note material = %v", mats)
	}

	// route: DELETE /api/crystal/:id/material/:mid — an unrelated material
	// goes; a second delete finds nothing.
	bm := ctMaterialOf(mats, "bundle")
	bid, _ := dig(bm, "id").(float64)
	assertShape(t, "remove bundle", c.del(base+"/material/"+jsonNum(bid)).Want(200).Obj(), obj{"removed": true})
	assertShape(t, "remove bundle again", c.del(base+"/material/"+jsonNum(bid)).Want(200).Obj(), obj{"removed": false})
	assertShape(t, "remove bad id", c.del(base+"/material/x").Want(400).Obj(), obj{"error": "bad material id"})
	c.del("/api/crystal/" + esc(uniq("cry")) + "/material/1").Want(404)
	if n := len(c.get(base).Want(200).Obj()["materials"].([]any)); n != 2 {
		t.Fatalf("materials after remove = %d, want 2", n)
	}

	// No model: 503.
	ctPatchSettings(t, c, map[string]any{"toolModel": map[string]any{"model": "ct-none:none"}})
	assertShape(t, "prefill no model", c.post(base+"/prefill", nil).Want(503).Obj(), obj{"error": "no model available for prefill"})

	// With a model: only fields with a valid source are filled, never a
	// field that already has a value.
	c.put(base+"/checklist", map[string]any{"field": "status", "value": "kept", "sources": []string{"x"}}).Want(200)
	llm := ctLLM(t)
	_, model := ctProvider(t, c, llm, "custom")
	ctPatchSettings(t, c, map[string]any{"toolModel": map[string]any{"model": model}})
	tag := "note:" + jsonNum(noteID)
	answer, _ := json.Marshal(map[string]any{
		"statement":  map[string]any{"value": "The sky is blue", "sources": []string{tag}},
		"scope":      map[string]any{"value": "made up", "sources": []string{"note:999999"}},
		"supporting": nil,
		"opposing":   map[string]any{"value": "   ", "sources": []string{tag}},
		"status":     map[string]any{"value": "overwritten?", "sources": []string{tag}},
	})
	llm.Once(func(r *mockllm.Request) bool {
		return strings.Contains(string(r.Body), "The sky is blue on clear days.")
	},
		mockllm.Reply{Text: "好的，预填如下：\n```json\n" + string(answer) + "\n```"}) // prose around the JSON still reads
	pf := c.post(base+"/prefill", nil).Want(200).Obj()
	assertShape(t, "prefill", pf, obj{"checklist": "object", "filled": arr{"statement"}})
	if len(pf["filled"].([]any)) != 1 {
		t.Fatalf("prefill filled = %v, want [statement]", pf["filled"])
	}
	if dig(pf, "checklist", "statement", "value") != "The sky is blue" || dig(pf, "checklist", "statement", "sources", 0) != tag {
		t.Fatalf("prefilled statement = %v", dig(pf, "checklist", "statement"))
	}
	if dig(pf, "checklist", "status", "value") != "kept" || dig(pf, "checklist", "scope") != nil {
		t.Fatalf("prefill touched what it must not: %v", pf["checklist"])
	}
	if dig(c.get(base).Obj(), "checklist", "statement", "value") != "The sky is blue" {
		t.Fatalf("prefill was not saved")
	}

	// A reply that is not a JSON object: 502, the model gave no usable answer.
	llm.Once(func(r *mockllm.Request) bool {
		return strings.Contains(string(r.Body), "The sky is blue on clear days.")
	},
		mockllm.Reply{Text: "not json at all"})
	r := c.post(base+"/prefill", nil)
	if r.Status != 502 {
		t.Fatalf("prefill with a non-JSON reply: %d %s", r.Status, r.Body)
	}
	assertShape(t, "prefill bad json", r.Obj(), obj{"error": "model gave no usable answer"})

	// Every field filled: nothing to ask the model.
	for _, f := range []string{"scope", "supporting", "opposing"} {
		c.put(base+"/checklist", map[string]any{"field": f, "value": "v", "sources": []string{"s"}}).Want(200)
	}
	before := len(llm.Requests())
	full := c.post(base+"/prefill", nil).Want(200).Obj()
	assertShape(t, "prefill full", full, obj{"checklist": "object"})
	ctEmpty(t, "prefill full filled", full["filled"])
	if len(llm.Requests()) != before {
		t.Fatalf("prefill of a full checklist called the model")
	}
}

// ctMaterialOf returns the first material of a kind, or nil.
func ctMaterialOf(mats []any, kind string) any {
	for _, m := range mats {
		if dig(m, "kind") == kind {
			return m
		}
	}
	return nil
}

// ctJSON is v as JSON text, for comparing whole values.
func ctJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ctEmpty fails unless v is an empty JSON array.
func ctEmpty(t *testing.T, what string, v any) {
	t.Helper()
	if a, ok := v.([]any); !ok || len(a) != 0 {
		t.Fatalf("%s: got %v, want []", what, v)
	}
}

// jsonNum formats an integral JSON number without a decimal point.
func jsonNum(f float64) string {
	b, _ := json.Marshal(int64(f))
	return string(b)
}
