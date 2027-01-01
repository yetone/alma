package herdrtranscript

// The models a Dim can run. No command of Dim's lists every provider's, so
// they are read where Dim keeps them, next to its sessions:
//
//	provider_models      one row per model and source: as its provider lists it
//	                     ('default'), with the limits a person gave it
//	                     ('override'), or added by hand ('user')
//	provider_model_state the models switched off
//	provider_selections  the model a new session starts on
//
// A provider's record (providers.record) holds its key in plain text. Only
// its name and whether it is on are taken out of it, by SQLite itself: the
// record is never read into Alma.

import (
	"strings"
	"unicode"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// DimModel is a model a Dim can be put on.
type DimModel struct {
	// ID is Alma's name for it, `<provider>/<model>`: the provider as people
	// know it, since Dim numbers the ones they add themselves.
	ID string
	// Provider and Model are what Dim's --provider and --model take.
	Provider, Model     string
	ProviderName, Label string
	// Efforts are the thinking levels Dim takes for it: none when it has
	// none or Dim's list doesn't say, for Dim doesn't start on a level a
	// model hasn't got.
	Efforts []string
	// DefaultEffort is the level it thinks at when none is asked for.
	DefaultEffort string
}

// dimProvider is a provider of Dim's: its handle is the part before the "/"
// in a DimModel's ID.
type dimProvider struct {
	handle, name string
	off          bool
}

// dimField is a field of a JSON column, NULL where the column isn't JSON:
// json_extract alone fails the whole statement there.
func dimField(column, path string) string {
	return "CASE WHEN json_valid(" + column + ") THEN json_extract(" + column + ", '" + path + "') END"
}

// dimProviders is Dim's providers by id, nil where there are none (a Dim
// from before it kept them here).
func dimProviders(c *ocConn) map[string]dimProvider {
	rows, err := c.all("SELECT provider_id, " + dimField("record", "$.displayName") + ", " + dimField("record", "$.enabled") + " FROM providers")
	if err != nil {
		return nil
	}
	out := make(map[string]dimProvider, len(rows))
	taken := map[string]int{}
	for _, r := range rows {
		id := ocString(r[0])
		p := dimProvider{handle: id, name: ocString(r[1])}
		if on, ok := r[2].(int64); ok && on == 0 {
			p.off = true
		}
		if reDimSession.MatchString(id) { // one a person added: Dim numbered it
			if h := dimHandle(p.name); h != "" {
				p.handle = h
			}
		}
		out[id] = p
		taken[strings.ToLower(p.handle)]++
	}
	for id, p := range out {
		if p.handle != id && taken[strings.ToLower(p.handle)] > 1 {
			p.handle = id
			out[id] = p
		}
	}
	return out
}

// dimHandle is a provider's name as one word.
func dimHandle(name string) string {
	return strings.Trim(strings.Join(strings.FieldsFunc(name, func(r rune) bool {
		return r == '/' || unicode.IsSpace(r) || unicode.IsControl(r)
	}), "-"), "-")
}

// dimHandleOf is the name a provider goes by in a model's ID.
func dimHandleOf(providers map[string]dimProvider, id string) string {
	if p, ok := providers[id]; ok {
		return p.handle
	}
	return id
}

// DimModels is every model Dim can be put on, in Dim's own order. One whose
// limits nobody declared is left out, as Dim refuses it.
func DimModels(db string) []DimModel {
	if db == "" {
		return nil
	}
	c := ocOpen(db)
	if c == nil {
		return nil
	}
	defer c.close()
	providers := dimProviders(c)
	rows, err := c.all("SELECT provider_id, model_id, " +
		dimField("entry", "$.displayName") + ", " +
		dimField("entry", "$.capabilities.contextWindow") + ", " +
		dimField("entry", "$.capabilities.maxOutputTokens") + ", " +
		dimField("entry", "$.metadata.reasoning") +
		" FROM provider_models ORDER BY provider_id, CASE source WHEN 'default' THEN 0 WHEN 'override' THEN 1 ELSE 2 END, position")
	if err != nil {
		return nil
	}
	off := map[string]bool{}
	if states, err := c.all("SELECT provider_id, value FROM provider_model_state WHERE field = 'disabledModelIds'"); err == nil {
		for _, r := range states {
			if v, err := jsonx.Parse([]byte(ocString(r[1]))); err == nil {
				off[ocString(r[0])+"\x00"+grokStr(v)] = true
			}
		}
	}
	type found struct {
		DimModel
		in, out bool
	}
	var list []*found
	at := map[string]*found{}
	for _, r := range rows {
		provider, model := ocString(r[0]), ocString(r[1])
		p, known := providers[provider]
		key := provider + "\x00" + model
		if model == "" || !known || p.off || off[key] {
			continue
		}
		m := at[key]
		if m == nil {
			m = &found{DimModel: DimModel{ID: p.handle + "/" + model, Provider: provider, Model: model, ProviderName: p.name}}
			at[key] = m
			list = append(list, m)
		}
		if name := ocString(r[2]); name != "" && name != model {
			m.Label = name
		}
		m.in = m.in || ocNum(r[3]) > 0
		m.out = m.out || ocNum(r[4]) > 0
		if v, ok := ocParse(r[5]); ok {
			m.Efforts, m.DefaultEffort = dimEfforts(grokObj(v))
		}
	}
	var out []DimModel
	for _, m := range list {
		if m.in && m.out {
			out = append(out, m.DimModel)
		}
	}
	return out
}

// dimEfforts is the levels of a model's `reasoning`, and the one it starts at.
func dimEfforts(o *jsonx.Object) (levels []string, standard string) {
	if on, ok := get(o, "supported").(bool); ok && !on {
		return nil, ""
	}
	list, _ := get(o, "effortOptions").([]any)
	for _, v := range list {
		if s := grokStr(v); s != "" {
			levels = append(levels, s)
		}
	}
	if on, _ := get(o, "defaultEnabled").(bool); on && len(levels) > 0 {
		standard = grokStr(get(o, "effort"))
	}
	return levels, standard
}

// DimStartModel is the model (as DimModel.ID) a new session starts on, ""
// when none was ever chosen.
func DimStartModel(db string) string {
	if db == "" {
		return ""
	}
	c := ocOpen(db)
	if c == nil {
		return ""
	}
	defer c.close()
	rows, err := c.all("SELECT provider_id, model_id FROM provider_selections WHERE scope = 'global'")
	if err != nil || len(rows) == 0 || ocString(rows[0][1]) == "" {
		return ""
	}
	return dimHandleOf(dimProviders(c), ocString(rows[0][0])) + "/" + ocString(rows[0][1])
}

// DimSessionModel is the model (as DimModel.ID) and the thinking level a
// session is on, "" when it isn't known.
func DimSessionModel(id, db string) (model, effort string) {
	if db == "" || !reDimSession.MatchString(id) {
		return "", ""
	}
	c := ocOpen(db)
	if c == nil {
		return "", ""
	}
	defer c.close()
	const at = "$.record.event.data.settings."
	rows, err := c.all("SELECT "+dimField("body", at+"providerId")+", "+dimField("body", at+"modelId")+", "+dimField("body", at+"config.reasoning.effort")+
		" FROM timeline_events WHERE session_id = ? AND branch_id = 'main' AND kind = 'context/configured' ORDER BY sequence DESC LIMIT 1", id)
	if err != nil || len(rows) == 0 || ocString(rows[0][1]) == "" {
		return "", ""
	}
	return dimHandleOf(dimProviders(c), ocString(rows[0][0])) + "/" + ocString(rows[0][1]), ocString(rows[0][2])
}
