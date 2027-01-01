package crystal

import (
	"context"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The lifecycle of electron/crystal/service.ts and checklists.ts, function
// for function. Callers hold Service.mu: Node runs each of these
// synchronously, so no two interleave there either.

// thresholds is THRESHOLDS (maxOccurrences; seedSlots is seedSlots).
const maxOccurrences = 500

// semanticThreshold is SEMANTIC_THRESHOLD.
const semanticThreshold = 0.62

// crystalTypes is CRYSTAL_TYPES, and checklistSpecs CHECKLIST_SPECS.
var crystalTypes = []string{"entity", "concept", "claim", "process", "rule", "project"}

var checklistSpecs = map[string][]string{
	"entity":  {"identity", "time", "participants", "source", "status"},
	"concept": {"definition", "includes", "excludes", "examples", "source"},
	"claim":   {"statement", "scope", "supporting", "opposing", "status"},
	"process": {"trigger", "inputs", "steps", "outputs", "failure_handling", "permissions"},
	"rule":    {"subjects", "conditions", "forbidden_allowed", "exceptions", "stop_conditions"},
	"project": {"goal", "scope", "deliverables", "version", "source", "rights_status"},
}

// protoKeys are the names CHECKLIST_SPECS[k] finds on Object.prototype.
var protoKeys = map[string]bool{
	"constructor": true, "__defineGetter__": true, "__defineSetter__": true, "hasOwnProperty": true,
	"__lookupGetter__": true, "__lookupSetter__": true, "isPrototypeOf": true, "propertyIsEnumerable": true,
	"toString": true, "valueOf": true, "__proto__": true, "toLocaleString": true,
}

func strList(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// newID is newId(prefix): Date.now() in base 36 and six base-36 digits of
// Math.random().
func newID(prefix string) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 6)
	for i := range b {
		b[i] = digits[rand.IntN(36)]
	}
	return prefix + "_" + strconv.FormatInt(time.Now().UnixMilli(), 36) + string(b)
}

// termID is termId: djb2 over UTF-16 code units, with JS's int32 xor.
func termID(normalized string) string {
	h := int32(5381)
	for _, c := range utf16.Encode([]rune(normalized)) {
		h = int32(int64(h)*33) ^ int32(c)
	}
	return "t" + strconv.FormatUint(uint64(uint32(h)), 36)
}

// len16 is a JS string's .length.
func len16(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// slice16 is s.slice(0, n) in UTF-16 units. A cut through a surrogate pair
// leaves JS a lone high surrogate, which a Go string cannot hold; the pair
// is dropped whole instead (PLAN.md B21 deviations).
func slice16(s string, n int) string {
	u := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if u+w > n {
			return s[:i]
		}
		u += w
	}
	return s
}

// jsLower is toLowerCase: Go maps U+0130 to "i", JS to "i̇".
func jsLower(s string) string {
	if strings.ContainsRune(s, 0x130) {
		s = strings.ReplaceAll(s, "İ", "i̇")
	}
	return strings.ToLower(s)
}

var genericTerms = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`这个 那个 这些 那些 东西 问题 事情 功能 需求 方案 项目 代码 文件 错误 用户 大佬 你好
		this that thing things issue problem feature project code file error user stuff it`) {
		genericTerms[t] = true
	}
}

const quoteLead = "\"'“”‘’`《〈【[("
const quoteTrail = "\"'“”‘’`》〉】])("

// normalizeTerm is normalizeTerm; ok false is null.
func normalizeTerm(raw string) (string, bool) {
	t := []rune(jsonx.TrimJS(raw))
	// .replace(/^[lead]+|[trail]+$/g, ''): the leading run, then the
	// trailing run that starts at or after it.
	lead := 0
	for lead < len(t) && strings.ContainsRune(quoteLead, t[lead]) {
		lead++
	}
	end := len(t)
	for end > lead && strings.ContainsRune(quoteTrail, t[end-1]) {
		end--
	}
	t = t[lead:end]
	// .replace(/\s+/g, ' ')
	var b strings.Builder
	for i := 0; i < len(t); i++ {
		if jsonx.IsJSSpace(t[i]) {
			for i+1 < len(t) && jsonx.IsJSSpace(t[i+1]) {
				i++
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(t[i])
	}
	s := b.String()
	ascii := s != ""
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == ' ' || c == '.' || c == '_' || c == '-') {
			ascii = false
			break
		}
	}
	if ascii {
		s = strings.ToLower(s)
	}
	if n := len16(s); n < 2 || n > 24 {
		return "", false
	}
	digits := true
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			digits = false
			break
		}
	}
	if digits || genericTerms[s] {
		return "", false
	}
	return s, true
}

// gateOf reads a normalized config gate back.
func gateOf(cfg *jsonx.Object, k string) gate {
	o, _ := jsonx.AsObject(cfg.Val(k))
	n := func(f string) float64 { x, _ := o.Val(f).(float64); return x }
	return gate{n("count"), n("turns"), n("spread")}
}

func meets(turns, threads, days int, count int64, g gate) bool {
	return float64(count) >= g.count && float64(turns) >= g.turns && float64(max(threads, days)) >= g.spread
}

// occurrence is TermOccurrence.
type occurrence struct{ threadID, anchorID, day string }

func (o occurrence) object() *jsonx.Object {
	x := jsonx.NewObject()
	x.Set("threadId", o.threadID)
	x.Set("anchorId", o.anchorID)
	x.Set("day", o.day)
	return x
}

func (o occurrence) ref() string {
	x := jsonx.NewObject()
	x.Set("threadId", o.threadID)
	x.Set("anchorId", o.anchorID)
	return jsonx.MarshalString(x)
}

type broadcastFn func(typ string, data any)

func event(kv ...any) *jsonx.Object {
	o := jsonx.NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func parseArray(s string) ([]any, bool) {
	v, err := jsonx.Parse([]byte(s))
	if err != nil {
		return nil, false
	}
	a, ok := v.([]any)
	return a, ok
}

func containsStr(a []any, s string) bool {
	return slices.ContainsFunc(a, func(v any) bool { return v == s })
}

// recordTermOccurrences is recordTermOccurrences. A stored term whose sets
// are not JSON arrays is skipped (Node would run string methods on them).
func recordTermOccurrences(ctx context.Context, q querier, terms []string, occ occurrence, cfg *jsonx.Object, broadcast broadcastFn) error {
	contour, nucleus := gateOf(cfg, "contour"), gateOf(cfg, "nucleus")
	var unique []string
	seen := map[string]bool{}
	for _, raw := range terms {
		if t, ok := normalizeTerm(raw); ok && !seen[t] {
			seen[t] = true
			unique = append(unique, t)
		}
	}
	for _, term := range unique {
		id := termID(term)
		row, err := getTerm(ctx, q, id)
		if err == errOdd {
			continue
		}
		if err != nil {
			return err
		}
		if row == nil {
			ts := now()
			row = &termRow{ID: id, Term: term, Status: "latent", TurnIDs: "[]", ThreadIDs: "[]", Days: "[]", Occurrences: "[]", CreatedAt: ts, UpdatedAt: now()}
		}
		turns, ok1 := parseArray(row.TurnIDs)
		threads, ok2 := parseArray(row.ThreadIDs)
		days, ok3 := parseArray(row.Days)
		occs, ok4 := parseArray(row.Occurrences)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			continue
		}
		if containsStr(turns, occ.anchorID) {
			continue
		}
		turns = append(turns, occ.anchorID)
		if !containsStr(threads, occ.threadID) {
			threads = append(threads, occ.threadID)
		}
		if !containsStr(days, occ.day) {
			days = append(days, occ.day)
		}
		if len(occs) < maxOccurrences {
			occs = append(occs, occ.object())
		}
		row.Count++
		row.TurnIDs = jsonx.MarshalString(turns)
		row.ThreadIDs = jsonx.MarshalString(threads)
		row.Days = jsonx.MarshalString(days)
		row.Occurrences = jsonx.MarshalString(occs)
		row.UpdatedAt = now()

		if row.Status == "nucleus" && row.CrystalID != nil && *row.CrystalID != "" {
			c, err := getCrystal(ctx, q, *row.CrystalID)
			if err != nil && err != errOdd {
				return err
			}
			if c != nil && c.Stage != "dismissed" {
				added, err := addMaterial(ctx, q, c.ID, "turn", occ.ref(), "auto")
				if err != nil {
					return err
				}
				if added {
					c.Notified = 0
				}
				if c.Dormant != 0 {
					c.Dormant = 0
					broadcast("crystal_woken", event("id", c.ID, "name", c.Name))
				}
				c.UpdatedAt = now()
				if err := putCrystal(ctx, q, c); err != nil {
					return err
				}
			}
		} else if row.Status == "latent" && meets(len(turns), len(threads), len(days), row.Count, contour) {
			row.Status = "contour"
			n, err := countContours(ctx, q)
			if err != nil {
				return err
			}
			broadcast("crystal_contour_changed", event("contourCount", float64(n+1)))
		}

		if row.Status == "contour" && meets(len(turns), len(threads), len(days), row.Count, nucleus) {
			row.Status = "nucleus"
			c, err := nucleate(ctx, q, row, occs)
			if err != nil {
				return err
			}
			row.CrystalID = &c.ID
			broadcast("crystal_nucleus_formed", event("id", c.ID, "name", c.Name))
		}
		if err := putTerm(ctx, q, row); err != nil {
			return err
		}
	}
	return nil
}

// nucleate is nucleate: the candidate row, then every kept occurrence as
// an 'auto' turn material.
func nucleate(ctx context.Context, q querier, row *termRow, occs []any) (*crystalRow, error) {
	tid := row.ID
	c := &crystalRow{ID: newID("cry"), Origin: "nucleus", Stage: "candidate", Name: row.Term, TermID: &tid, Checklist: "{}", CreatedAt: now(), UpdatedAt: now()}
	if err := putCrystal(ctx, q, c); err != nil {
		return nil, err
	}
	for _, o := range occs {
		ref := jsonx.NewObject()
		ob, _ := jsonx.AsObject(o)
		var th, an any
		if ob != nil {
			th, an = ob.Val("threadId"), ob.Val("anchorId")
		}
		// JSON.stringify drops an undefined value: a stored occurrence
		// without the key leaves it out.
		if ob != nil && ob.Has("threadId") {
			ref.Set("threadId", th)
		}
		if ob != nil && ob.Has("anchorId") {
			ref.Set("anchorId", an)
		}
		if _, err := addMaterial(ctx, q, c.ID, "turn", jsonx.MarshalString(ref), "auto"); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// activeSeeds is activeSeeds.
func activeSeeds(all []*crystalRow) []*crystalRow {
	var out []*crystalRow
	for _, c := range all {
		if c.Origin == "seed" && c.Stage == "candidate" && c.Dormant == 0 && c.Slot != nil {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b *crystalRow) int { return int(*a.Slot - *b.Slot) })
	return out
}

func loadActiveSeeds(ctx context.Context, q querier) ([]*crystalRow, error) {
	all, err := listCrystals(ctx, q)
	if err != nil {
		return nil, err
	}
	return activeSeeds(all), nil
}

// attachSeedMaterial is attachSeedMaterial.
func attachSeedMaterial(ctx context.Context, q querier, seed *crystalRow, occ occurrence, source string, broadcast broadcastFn) (bool, error) {
	fresh, err := getCrystal(ctx, q, seed.ID)
	if err != nil {
		return false, err
	}
	if fresh == nil || fresh.Stage != "candidate" || fresh.Origin != "seed" || fresh.Dormant != 0 || fresh.Slot == nil {
		return false, nil
	}
	added, err := addMaterial(ctx, q, fresh.ID, "turn", occ.ref(), source)
	if err != nil || !added {
		return false, err
	}
	fresh.Notified = 0
	fresh.UpdatedAt = now()
	if err := putCrystal(ctx, q, fresh); err != nil {
		return false, err
	}
	broadcast("crystal_material_added", event("id", fresh.ID, "source", source))
	return true, nil
}

// scanSeedsForTurn is scanSeedsForTurn; it returns the unmatched seeds.
func scanSeedsForTurn(ctx context.Context, q querier, rawText string, occ occurrence, broadcast broadcastFn) ([]*crystalRow, error) {
	lower := jsLower(rawText)
	seeds, err := loadActiveSeeds(ctx, q)
	if err != nil {
		return nil, err
	}
	var unmatched []*crystalRow
	for _, seed := range seeds {
		name := jsLower(seed.Name)
		if name != "" && strings.Contains(lower, name) {
			if _, err := attachSeedMaterial(ctx, q, seed, occ, "auto", broadcast); err != nil {
				return nil, err
			}
			continue
		}
		unmatched = append(unmatched, seed)
	}
	return unmatched, nil
}

// seedKey is scanSeedsSemantically's seed-side text: the name and each
// checklist value (v?.value, the truthy ones), ' | '-joined, 400 units.
// ok false: Node's JSON.parse or Object.values throws there, which ends
// the whole extraction run.
func seedKey(seed *crystalRow) (string, bool) {
	cs := seed.Checklist
	if cs == "" {
		cs = "{}"
	}
	v, err := jsonx.Parse([]byte(cs))
	if err != nil || v == nil {
		return "", false
	}
	var values []any
	switch x := v.(type) {
	case *jsonx.Object:
		for _, k := range x.Keys() {
			values = append(values, x.Val(k))
		}
	case []any:
		values = x
	} // Object.values of a string's characters: none has .value
	parts := []string{}
	if seed.Name != "" {
		parts = append(parts, seed.Name)
	}
	for _, e := range values {
		if eo, ok := jsonx.AsObject(e); ok {
			if val := eo.Val("value"); jsonx.Truthy(val) {
				parts = append(parts, jsonx.ToString(val))
			}
		}
	}
	return slice16(strings.Join(parts, " | "), 400), true
}

// cosine is cosine: the products rounded one by one, as JS does (the
// conversion keeps arm64 from fusing them into an FMA).
func cosine(a, b []float64) float64 {
	dot := 0.0
	for i := 0; i < len(a) && i < len(b); i++ {
		dot += float64(a[i] * b[i])
	}
	return dot
}

// checklistOf is JSON.parse(crystal.checklist || '{}'); ok false when it
// throws.
func checklistOf(c *crystalRow) (any, bool) {
	s := c.Checklist
	if s == "" {
		s = "{}"
	}
	v, err := jsonx.Parse([]byte(s))
	return v, err == nil
}

// specOf is CHECKLIST_SPECS[type]: known reports one of the six; proto a
// name Object.prototype answers (a function Go does not model).
// fieldHints is what each field asks for, in the clerk's prompt: a bare
// key such as excludes or source left the model unsure and it answered
// null (Discord: tangcuyu). FIELD_HINTS in electron/crystal/checklists.ts.
var fieldHints = map[string]string{
	"identity":          "身份——它是谁或是什么：名称与识别特征",
	"time":              "时间——发生或存在的时间、时间段；材料没写明时，用材料前面括号里的记录时间",
	"participants":      "参与者——涉及的人、组织或角色",
	"source":            "来源——这些信息出自哪里（哪段对话、笔记、文档或哪个人）",
	"status":            "状态——当前状态或进展（进行中、已完成、待验证等）",
	"definition":        "定义——一句话说明它是什么",
	"includes":          "包含范围——属于它的情况、组成部分或典型范围",
	"excludes":          "排除边界——不属于它的情况、容易混淆但不算它的东西",
	"examples":          "实例——材料里出现的具体例子",
	"statement":         "主张——要表达的核心论点",
	"scope":             "范围——适用或涵盖的范围",
	"supporting":        "支持材料——支持它的证据或理由",
	"opposing":          "反向材料——反对、质疑或限制它的证据",
	"trigger":           "触发——什么时候、什么条件下开始",
	"inputs":            "输入——需要的信息、材料或资源",
	"steps":             "步骤——按顺序的操作步骤",
	"outputs":           "输出——产出的结果",
	"failure_handling":  "失败处理——出错或失败时怎么办",
	"permissions":       "权限——需要的权限，谁可以执行",
	"subjects":          "适用对象——约束的人、事或场景",
	"conditions":        "生效条件——什么时候生效",
	"forbidden_allowed": "禁止与允许——禁止什么、允许什么",
	"exceptions":        "例外——不适用的情况",
	"stop_conditions":   "停止条件——何时失效或停止",
	"goal":              "目标——想达成什么",
	"deliverables":      "交付物——产出的具体成果",
	"version":           "版本——版本号或阶段",
	"rights_status":     "权利状态——版权、授权或归属情况",
}

func specOf(t string) (fields []string, known, proto bool) {
	f, ok := checklistSpecs[t]
	return f, ok, !ok && protoKeys[t]
}

// entryOf is checklist[field] on a parsed checklist (undefined: nil, false).
func entryOf(checklist any, field string) (any, bool) {
	if o, ok := jsonx.AsObject(checklist); ok && o.Has(field) {
		return o.Val(field), true
	}
	return nil, false
}

// entryValue is entry.value?.trim() for a truthy entry: str is the value
// when it is a string; ok false when .trim would throw.
func entryValue(entry any) (str string, isStr, ok bool) {
	o, isObj := jsonx.AsObject(entry)
	if !isObj {
		return "", false, true // a primitive's or an array's .value is undefined
	}
	switch x := o.Val("value").(type) {
	case nil:
		return "", false, true
	case string:
		return x, true, true
	}
	return "", false, false
}

// validateChecklist is validateChecklist(type, checklist); ok false when
// Node's would throw (a null checklist, an entry whose value is not a
// string) or the type is a prototype name.
func validateChecklist(typ *string, checklist any) (*jsonx.Object, bool) {
	out := jsonx.NewObject()
	t := ""
	if typ != nil {
		t = *typ
	}
	spec, known, proto := specOf(t)
	if proto {
		return nil, false
	}
	if !known {
		out.Set("ready", false)
		out.Set("missing", []any{"type"})
		out.Set("conflicted", []any{})
		return out, true
	}
	if checklist == nil {
		return nil, false
	}
	missing, conflicted := []any{}, []any{}
	for _, f := range spec {
		entry, _ := entryOf(checklist, f)
		if !jsonx.Truthy(entry) {
			missing = append(missing, f)
			continue
		}
		v, isStr, ok := entryValue(entry)
		if !ok {
			return nil, false
		}
		eo, _ := jsonx.AsObject(entry)
		var sources any
		if eo != nil {
			sources = eo.Val("sources")
		}
		arr, isArr := sources.([]any)
		if !isStr || jsonx.TrimJS(v) == "" || !isArr || len(arr) == 0 {
			missing = append(missing, f)
		} else if jsonx.Truthy(eo.Val("conflict")) {
			conflicted = append(conflicted, f)
		}
	}
	out.Set("ready", len(missing) == 0 && len(conflicted) == 0)
	out.Set("missing", missing)
	out.Set("conflicted", conflicted)
	return out, true
}

// validateRow is validateCrystal on a loaded row.
func validateRow(c *crystalRow) (*jsonx.Object, bool) {
	cl, ok := checklistOf(c)
	if !ok {
		return nil, false
	}
	return validateChecklist(c.Type, cl)
}

// maybeNotifyReady is maybeNotifyReady. ok false: validation would throw
// (the caller checked it would not before writing anything).
func maybeNotifyReady(ctx context.Context, q querier, id string, broadcast broadcastFn) error {
	c, err := getCrystal(ctx, q, id)
	if err != nil || c == nil || c.Stage != "candidate" || c.Notified != 0 {
		return err
	}
	v, ok := validateRow(c)
	if !ok || v.Val("ready") != true {
		return nil
	}
	c.Notified = 1
	c.UpdatedAt = now()
	if err := putCrystal(ctx, q, c); err != nil {
		return err
	}
	broadcast("crystal_ready", event("id", c.ID, "name", c.Name, "type", strOrNull(c.Type)))
	return nil
}

// relatedCrystals is relatedCrystals(id, 8).
func relatedCrystals(ctx context.Context, q querier, id string) ([]any, error) {
	mineRows, err := listMaterials(ctx, q, id)
	if err != nil {
		return nil, err
	}
	out := []any{}
	if len(mineRows) == 0 {
		return out, nil
	}
	mine := map[string]bool{}
	for _, m := range mineRows {
		mine[m.Kind+":"+m.Ref] = true
	}
	all, err := listCrystals(ctx, q)
	if err != nil {
		return nil, err
	}
	type rel struct {
		o      *jsonx.Object
		shared int
	}
	var rels []rel
	for _, other := range all {
		if other.ID == id || other.Stage == "dismissed" {
			continue
		}
		ms, err := listMaterials(ctx, q, other.ID)
		if err != nil {
			return nil, err
		}
		shared := 0
		for _, m := range ms {
			if mine[m.Kind+":"+m.Ref] {
				shared++
			}
		}
		if shared > 0 {
			rels = append(rels, rel{event("id", other.ID, "name", other.Name, "stage", other.Stage, "origin", other.Origin, "shared", float64(shared)), shared})
		}
	}
	slices.SortStableFunc(rels, func(a, b rel) int { return b.shared - a.shared })
	for i, r := range rels {
		if i == 8 {
			break
		}
		out = append(out, r.o)
	}
	return out, nil
}

// sweepIdleNuclei is sweepIdleNuclei.
func sweepIdleNuclei(ctx context.Context, q querier, dormantDays float64) error {
	cutoff := float64(time.Now().UnixMilli()) - dormantDays*24*3600_000
	all, err := listCrystals(ctx, q)
	if err != nil {
		return err
	}
	for _, c := range all {
		if c.Origin != "nucleus" || c.Stage != "candidate" || c.Dormant != 0 {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, c.UpdatedAt)
		if err != nil || float64(t.UnixMilli()) >= cutoff {
			continue // Date.parse NaN < cutoff is false
		}
		c.Dormant = 1
		if err := putCrystal(ctx, q, c); err != nil {
			return err
		}
	}
	return nil
}

// stripFence removes /^```(?:json)?\s*|\s*```$/g, then trims.
func stripFence(raw string) string {
	s := raw
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s[3:], "json")
		s = strings.TrimLeftFunc(s, jsonx.IsJSSpace)
	}
	if strings.HasSuffix(s, "```") {
		s = strings.TrimRightFunc(s[:len(s)-3], jsonx.IsJSSpace)
	}
	return jsonx.TrimJS(s)
}
