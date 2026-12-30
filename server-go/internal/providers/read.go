package providers

import (
	"context"
	"net/http"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/modelcaps"
	"github.com/yetone/alma/server-go/internal/router"
)

// caps runs capability ops; every result must be an object.
func (s *Service) caps(ctx context.Context, warm bool, ops []modelcaps.Op) ([]*jsonx.Object, error) {
	if s.Caps == nil {
		return nil, httpx.DeferBecause("no capabilities service")
	}
	if len(ops) == 0 && !warm {
		return nil, nil
	}
	res, err := s.Caps.Run(ctx, warm, ops)
	if err != nil {
		return nil, httpx.DeferBecause("capabilities")
	}
	return asObjects(res)
}

// asObjects is a capabilities answer, every result an object.
func asObjects(res []any) ([]*jsonx.Object, error) {
	out := make([]*jsonx.Object, len(res))
	for i, v := range res {
		o, ok := jsonx.AsObject(v)
		if !ok {
			return nil, httpx.DeferBecause("capabilities shape")
		}
		out[i] = o
	}
	return out, nil
}

// overrideOptions is the options object of getModelCapabilitiesWithOverrides
// calls: { userCapabilities: m?.capabilityOverrides, forApiResponse: true,
// autoCapabilities }, the undefined ones left out.
func overrideOptions(m *jsonx.Object, auto any, hasAuto bool) *jsonx.Object {
	o := jsonx.NewObject()
	copyIfPresent(o, m, "capabilityOverrides")
	if o.Has("capabilityOverrides") {
		v := o.Val("capabilityOverrides")
		o.Delete("capabilityOverrides")
		o.Set("userCapabilities", v)
	}
	o.Set("forApiResponse", true)
	if hasAuto {
		o.Set("autoCapabilities", auto)
	}
	return o
}

// forProvider sets withOverrides' gatewayTakesTools for a Magpie provider
// row (model-capabilities.ts GetCapabilitiesOptions.gatewayTakesTools): a
// model whose tool support nothing stated takes Magpie's native tools.
func forProvider(o, row *jsonx.Object) *jsonx.Object {
	if IsMagpieProviderRow(row) {
		o.Set("gatewayTakesTools", true)
	}
	return o
}

// listOrEmpty is `(v || [])` for a value an array method runs on: ok=false
// when that would throw (a truthy non-array).
func listOrEmpty(v any) ([]any, bool) {
	if !jsonx.Truthy(v) {
		return nil, true
	}
	arr, ok := v.([]any)
	return arr, ok
}

// List is GET /api/providers.
func (s *Service) List(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	ctx := r.Context()
	rows, err := allProviders(ctx, db)
	if err != nil {
		return errDefer
	}
	type ref struct{ row, model int }
	var ops []modelcaps.Op
	var refs []ref
	models := make([][]*jsonx.Object, len(rows))
	for i, row := range rows {
		typ, ok := row.Val("type").(string)
		if !ok {
			return errDefer
		}
		list, ok := listOrEmpty(row.Val("availableModels"))
		if !ok {
			return errDefer
		}
		for j, e := range list {
			m, ok := jsonx.AsObject(e)
			if !ok {
				return errDefer // null throws; a primitive spreads oddly
			}
			id, ok := m.Val("id").(string)
			if !ok {
				return errDefer
			}
			stored := m.Val("capabilities")
			ops = append(ops, modelcaps.Op{Fn: "withOverridesSync", ModelID: id, ProviderType: typ, Options: forProvider(overrideOptions(m, stored, hasStoredCaps(stored)), row)})
			refs = append(refs, ref{i, j})
			models[i] = append(models[i], m)
		}
	}
	if s.Bridge == nil {
		return errDefer
	}
	res, err := s.caps(ctx, true, ops)
	if err != nil {
		return err
	}
	plugins, err := s.Bridge.PluginProviders(ctx)
	if err != nil {
		return errDefer
	}
	out := make([]any, 0, len(rows)+len(plugins))
	processed := make([][]any, len(rows))
	for i := range rows {
		processed[i] = []any{}
	}
	for k, rf := range refs {
		m := models[rf.row][rf.model].Clone()
		m.Set("capabilities", res[k])
		processed[rf.row] = append(processed[rf.row], m)
	}
	for i, row := range rows {
		p := row.Clone()
		p.Set("availableModels", processed[i])
		out = append(out, p)
	}
	out = append(out, plugins...)
	httpx.JSON(w, r, 200, out)
	return nil
}

// Models is GET /api/models.
func (s *Service) Models(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	db, err := s.db()
	if err != nil {
		return err
	}
	if s.Bridge == nil {
		return errDefer
	}
	ctx := r.Context()
	rows, err := allProviders(ctx, db)
	if err != nil {
		return errDefer
	}
	type entry struct {
		row     *jsonx.Object
		typ     string
		modelID string
		data    *jsonx.Object // modelDataMap.get(modelId), nil when none
	}
	var entries []entry
	var ops []modelcaps.Op
	for _, row := range rows {
		if !jsonx.Truthy(row.Val("enabled")) {
			continue
		}
		typ, ok := row.Val("type").(string)
		if !ok {
			return errDefer
		}
		dataMap := map[string]*jsonx.Object{}
		switch av := row.Val("availableModels").(type) {
		case nil, string: // `for of` a string: its characters have no id
		case bool, float64:
			if jsonx.Truthy(av) {
				return errDefer // not iterable
			}
		case []any:
			for _, e := range av {
				if e == nil {
					return errDefer
				}
				if m, ok := jsonx.AsObject(e); ok {
					if id, ok := m.Val("id").(string); ok {
						dataMap[id] = m
					}
				}
			}
		default:
			return errDefer
		}
		enabled, ok := listOrEmpty(row.Val("models"))
		if !ok {
			return errDefer
		}
		for _, e := range enabled {
			id, _ := e.(string)
			if _, isStr := e.(string); !isStr {
				id, _ = propOf(e, "id").(string)
			}
			if id == "" {
				continue
			}
			md := dataMap[id]
			stored := propOf(md, "capabilities")
			ops = append(ops, modelcaps.Op{Fn: "withOverridesSync", ModelID: id, ProviderType: typ, Options: forProvider(overrideOptions(md, stored, hasStoredCaps(stored)), row)})
			entries = append(entries, entry{row, typ, id, md})
		}
	}
	res, err := s.caps(ctx, false, ops)
	if err != nil {
		return err
	}
	plugins, err := s.Bridge.PluginModels(ctx)
	if err != nil {
		return errDefer
	}
	// Magpie syncs its image-generation drawer into the magpie provider with
	// imageOutput: true solely for Settings → Image Generation
	// (GET /api/image/models); exclude auto-detected image models from the
	// chat model list (Discord: 南京最清纯), while keeping chat models where
	// the user explicitly enabled capabilityOverrides.imageOutput (GitHub: #1384).
	exclude := make([]bool, len(entries))
	var autoOps []modelcaps.Op
	var autoAt []int
	for k, e := range entries {
		if !IsMagpieProviderRow(e.row) || res[k].Val("imageOutput") != true {
			continue
		}
		if propOf(propOf(e.data, "capabilityOverrides"), "imageOutput") != true {
			exclude[k] = true
			continue
		}
		stored := propOf(e.data, "capabilities")
		if propOf(stored, "imageOutput") == true || isImageModelForPicker(e.modelID, nil) {
			exclude[k] = true
			continue
		}
		autoOps = append(autoOps, modelcaps.Op{Fn: "withOverridesSync", ModelID: e.modelID, ProviderType: e.typ, Options: forProvider(overrideOptions(nil, stored, hasStoredCaps(stored)), e.row)})
		autoAt = append(autoAt, k)
	}
	if len(autoOps) > 0 {
		autoRes, err := s.caps(ctx, false, autoOps)
		if err != nil {
			return err
		}
		for i, k := range autoAt {
			if autoRes[i].Val("imageOutput") == true {
				exclude[k] = true
			}
		}
	}
	list := make([]any, 0, len(entries)+len(plugins))
	for k, e := range entries {
		if exclude[k] {
			continue
		}
		merged := res[k]
		o := jsonx.NewObject()
		o.Set("providerId", e.row.Val("id"))
		o.Set("providerName", e.row.Val("name"))
		o.Set("providerType", e.typ)
		o.Set("providerIcon", IconOf(e.row))
		o.Set("id", e.modelID)
		// a blank or source-only name (" · routing group") shows the id
		o.Set("name", modelDisplayName(propOf(e.data, "name"), e.modelID))
		if d := propOf(e.data, "description"); jsonx.Truthy(d) {
			o.Set("description", d)
		}
		c := merged.Clone()
		reasoning := jsonx.Truthy(merged.Val("reasoning"))
		if e.typ == "deepseek" {
			if reasoning && !jsonx.Truthy(propOf(propOf(e.data, "capabilityOverrides"), "reasoningLevels")) {
				c.Set("reasoningLevels", deepseekLevels())
			}
		} else if reasoning && !jsonx.Truthy(merged.Val("reasoningLevels")) {
			if lv := inferReasoningLevels(e.modelID); lv != nil {
				c.Set("reasoningLevels", lv)
			}
		}
		o.Set("capabilities", c)
		list = append(list, o)
	}
	list = append(list, plugins...)
	out := jsonx.NewObject()
	out.Set("data", list)
	httpx.JSON(w, r, 200, out)
	return nil
}

// capabilityType is the provider type a model's capabilities are looked
// up under (opencode-go splits by the model's API format).
func capabilityType(typ string, m *jsonx.Object) string {
	if typ != "opencode-go" {
		return typ
	}
	if propOf(m, "apiFormat") == "anthropic" {
		return "anthropic"
	}
	return "custom"
}

// ProviderModels is GET /api/providers/:id/models.
func (s *Service) ProviderModels(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	id := router.Param(r, "id")
	if isPluginProvider(id) {
		return errDefer // the plugin runtime's catalog
	}
	db, err := s.db()
	if err != nil {
		return err
	}
	ctx := r.Context()
	row, err := providerByID(ctx, db, id)
	if err != nil {
		return errDefer
	}
	if row == nil {
		httpx.Error(w, r, 404, "Provider not found")
		return nil
	}
	typ, ok := row.Val("type").(string)
	if !ok {
		return errDefer
	}
	list, ok := listOrEmpty(row.Val("availableModels"))
	if !ok {
		return errDefer
	}
	var valid []*jsonx.Object
	for _, e := range list {
		m, ok := jsonx.AsObject(e)
		if !ok {
			continue
		}
		if mid, _ := m.Val("id").(string); mid != "" {
			valid = append(valid, m)
		}
	}
	// Pass 1: the auto-detected capabilities (stored, else the lookup).
	autos := make([]*jsonx.Object, len(valid))
	var ops []modelcaps.Op
	var at []int
	for i, m := range valid {
		stored := m.Val("capabilities")
		if hasStoredCaps(stored) {
			o, ok := jsonx.AsObject(stored)
			if !ok {
				return errDefer // a spread of a string or an array
			}
			autos[i] = o
			continue
		}
		ops = append(ops, modelcaps.Op{Fn: "forApiSync", ModelID: m.Val("id").(string), ProviderType: capabilityType(typ, m)})
		at = append(at, i)
	}
	res, err := s.caps(ctx, false, ops)
	if err != nil {
		return err
	}
	for k, i := range at {
		autos[i] = res[k]
	}
	// Pass 2: merged with the user's overrides.
	ops = ops[:0]
	for i, m := range valid {
		ops = append(ops, modelcaps.Op{Fn: "withOverridesSync", ModelID: m.Val("id").(string), ProviderType: capabilityType(typ, m), Options: forProvider(overrideOptions(m, autos[i], true), row)})
	}
	merged, err := s.caps(ctx, false, ops)
	if err != nil {
		return err
	}
	ids := make([]any, 0, len(valid))
	out := make([]any, 0, len(valid))
	for i, m := range valid {
		mid := m.Val("id").(string)
		auto := autos[i]
		var autoLevels any
		if typ == "deepseek" {
			autoLevels = deepseekLevels()
		} else if v := auto.Val("reasoningLevels"); v != nil {
			autoLevels = v
		} else if lv := inferReasoningLevels(mid); lv != nil {
			autoLevels = lv
		}
		userLevels := propOf(m.Val("capabilityOverrides"), "reasoningLevels")
		levels := userLevels
		if levels == nil {
			levels = autoLevels
		}
		c := merged[i].Clone()
		if jsonx.Truthy(merged[i].Val("reasoning")) && jsonx.Truthy(levels) {
			c.Set("reasoningLevels", levels)
		}
		autoOut := auto
		if jsonx.Truthy(autoLevels) {
			autoOut = auto.Clone()
			autoOut.Set("reasoningLevels", autoLevels)
		}
		o := jsonx.NewObject()
		o.Set("id", mid)
		copyIfPresent(o, m, "name")
		o.Set("capabilities", c)
		o.Set("autoDetectedCapabilities", autoOut)
		copyIfPresent(o, m, "isManual")
		copyIfPresent(o, m, "apiFormat")
		ids = append(ids, mid)
		out = append(out, o)
	}
	resp := jsonx.NewObject()
	resp.Set("data", ids)
	resp.Set("models", out)
	httpx.JSON(w, r, 200, resp)
	return nil
}
