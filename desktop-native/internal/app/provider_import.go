package app

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Provider import links: a vendor or relay hands its users a ready-made
// provider as a link, the way Magpie (magpie://import?…) and CC Switch
// (ccswitch://v1/import?resource=provider&…) do. Alma accepts both
// spellings so a relay that already builds one of those links only has
// to swap the scheme:
//
//	alma://import?name=Acme%20Relay&chat=https://api.acme.example/v1&anthropic=https://api.acme.example&key=sk-…
//	alma://v1/import?resource=provider&name=Acme%20Relay&endpoint=https://api.acme.example&apiKey=sk-…&apiFormat=anthropic
//	alma://import?preset=deepseek&key=sk-…
//
// Opening one lands on Settings → Providers with a confirmation dialog:
// the name, the host the key would go to, the models. Nothing is saved
// until the person presses Add — any web page can open an alma:// link,
// so a link must never write a provider (or replace a key) by itself.
// The full parameter list is in website/docs-src/guide/import-links.md.

// provImportEndpoint is one base URL a link offers, in one API format.
// Alma stores one base URL and format per provider, so a link offering
// several (Magpie's chat + anthropic + …) asks which one to import.
type provImportEndpoint struct {
	format  string // openai-chat | openai-responses | anthropic | google
	baseURL string
}

// provImport is a parsed import link.
type provImport struct {
	id        string // requested id; derived from the name when empty
	name      string
	typ       string // provider type to create ("custom", or a preset's)
	preset    string // predefined provider id, when preset= named one
	key       string
	homepage  string
	icon      string
	endpoints []provImportEndpoint
	models    []string
	enabled   bool
}

// provImportDlg is the confirmation dialog's state.
type provImportDlg struct {
	open        bool
	pres        presence
	imp         *provImport
	name        string
	key         string
	format      string // the chosen endpoint's format
	enabled     bool
	fetchModels bool // fetch the model list after saving and enable it
	updateDup   bool // update the duplicate record instead of adding
	busy        bool
}

// parseProvImportLink parses an alma://import or alma://v1/import link.
// It reports a user-facing reason when the link cannot be imported.
func parseProvImportLink(raw string) (*provImport, error) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "alma") {
		return nil, fmt.Errorf("not an Alma link")
	}
	route := strings.TrimRight(u.Host+u.Path, "/")
	if route != "import" && route != "v1/import" {
		return nil, fmt.Errorf("not an import link")
	}
	q := u.Query()
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(q.Get(k)); v != "" {
				return v
			}
		}
		return ""
	}
	if r := get("resource"); r != "" && r != "provider" {
		return nil, fmt.Errorf("Alma imports providers only, not %q", r)
	}
	imp := &provImport{
		id:       get("id"),
		name:     get("name"),
		typ:      "custom",
		preset:   get("preset"),
		key:      get("key", "apiKey", "api_key"),
		homepage: get("homepage", "website"),
		icon:     get("icon"),
		enabled:  true,
	}
	if v := get("enabled"); v != "" {
		switch strings.ToLower(v) {
		case "true", "1", "yes":
			imp.enabled = true
		case "false", "0", "no":
			imp.enabled = false
		default:
			return nil, fmt.Errorf("enabled must be true or false")
		}
	}
	if len(imp.name) > 100 {
		return nil, fmt.Errorf("the provider name is too long")
	}
	if len(imp.key) > 4096 {
		return nil, fmt.Errorf("the API key is too long")
	}
	if imp.id != "" && !provImportIDOK(imp.id) {
		return nil, fmt.Errorf("the provider id %q is not usable", imp.id)
	}
	if imp.icon != "" && !provImportIDOK(imp.icon) {
		imp.icon = "" // a CC Switch icon name, or nothing; never a URL to fetch
	}
	if imp.homepage != "" {
		h, err := provImportURL(imp.homepage)
		if err != nil || !strings.HasPrefix(h, "https://") {
			return nil, fmt.Errorf("the homepage must be an https URL")
		}
		imp.homepage = h
	}

	// Magpie's per-format endpoints, then CC Switch's single endpoint.
	for _, e := range []struct{ param, format string }{
		{"chat", "openai-chat"},
		{"responses", "openai-responses"},
		{"anthropic", "anthropic"},
		{"gemini", "google"},
	} {
		if v := get(e.param); v != "" {
			base, err := provImportURL(v)
			if err != nil {
				return nil, err
			}
			imp.endpoints = append(imp.endpoints, provImportEndpoint{e.format, base})
		}
	}
	if v := get("endpoint", "baseURL", "base_url"); v != "" {
		format, err := provImportFormat(get("apiFormat", "api_format"), get("app"))
		if err != nil {
			return nil, err
		}
		// endpoint may list several URLs (CC Switch); Alma takes the first.
		first := strings.TrimSpace(strings.Split(v, ",")[0])
		base, err := provImportURL(first)
		if err != nil {
			return nil, err
		}
		found := false
		for _, e := range imp.endpoints {
			if e.format == format {
				found = true
			}
		}
		if !found {
			imp.endpoints = append(imp.endpoints, provImportEndpoint{format, base})
		}
	}

	if imp.preset != "" {
		d := provPredefByID(imp.preset)
		if d == nil || d.isACP || d.isOAuth {
			return nil, fmt.Errorf("unknown provider preset %q", imp.preset)
		}
		imp.typ = d.typ
		if imp.name == "" {
			imp.name = d.name
		}
		if imp.id == "" {
			imp.id = d.id
		}
		if len(imp.endpoints) == 0 && d.baseURL != "" {
			imp.endpoints = append(imp.endpoints, provImportEndpoint{provImportPresetFormat(d), d.baseURL})
		}
	}
	if imp.name == "" {
		return nil, fmt.Errorf("the import link has no provider name")
	}
	if len(imp.endpoints) == 0 {
		return nil, fmt.Errorf("the import link has no API endpoint")
	}
	// A lone Gemini endpoint is a Google provider; beside others it is
	// one more format to choose from, imported as a custom provider
	// only when the person picks it (see provImportBody).
	if len(imp.endpoints) == 1 && imp.endpoints[0].format == "google" && imp.preset == "" {
		imp.typ = "google"
	}

	seen := map[string]bool{}
	addModel := func(m string) {
		m = strings.TrimSpace(m)
		if m == "" || len(m) > 200 || seen[m] || len(imp.models) >= 200 {
			return
		}
		seen[m] = true
		imp.models = append(imp.models, m)
	}
	for _, m := range strings.Split(get("models"), ",") {
		addModel(m)
	}
	for _, k := range []string{"model", "haikuModel", "sonnetModel", "opusModel", "fableModel"} {
		addModel(get(k))
	}
	return imp, nil
}

// provImportFormat maps CC Switch's apiFormat (and its app, when no
// format is given) to Alma's.
func provImportFormat(apiFormat, app string) (string, error) {
	switch strings.ToLower(strings.ReplaceAll(apiFormat, "_", "-")) {
	case "":
	case "openai-chat", "chat":
		return "openai-chat", nil
	case "openai-responses", "responses":
		return "openai-responses", nil
	case "anthropic":
		return "anthropic", nil
	case "gemini-native", "google", "gemini":
		return "google", nil
	default:
		return "", fmt.Errorf("unsupported apiFormat %q", apiFormat)
	}
	switch strings.ToLower(app) {
	case "claude", "claude-desktop":
		return "anthropic", nil
	case "codex":
		return "openai-responses", nil
	case "gemini":
		return "google", nil
	}
	return "openai-chat", nil
}

// provImportPresetFormat is the format a predefined provider's own base
// URL speaks.
func provImportPresetFormat(d *provDef) string {
	switch d.typ {
	case "anthropic":
		return "anthropic"
	case "google":
		return "google"
	}
	return "openai-chat"
}

// provImportURL validates a base URL a link asks Alma to send a key to:
// https, or plain http only to this machine or the local network (the
// rule Magpie's import links use). No credentials in the URL, no query.
func provImportURL(raw string) (string, error) {
	if len(raw) > 2048 {
		return "", fmt.Errorf("an endpoint URL is too long")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a valid endpoint URL", raw)
	}
	if u.User != nil {
		return "", fmt.Errorf("an endpoint URL must not carry credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("an endpoint URL must not carry a query or fragment")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !provImportLocalHost(u.Hostname()) {
			return "", fmt.Errorf("%s is plain http; endpoints must be https (http only to this machine or the local network)", u.Host)
		}
	default:
		return "", fmt.Errorf("an endpoint URL must be https")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// provImportLocalHost says host is this machine or a private-network
// address, where plain http does not send the key over the internet.
func provImportLocalHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".local") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

// provImportIDOK is the shape of a provider id (and of a brand icon id):
// lowercase letters, digits and . _ -, starting with a letter or digit.
func provImportIDOK(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '_' || r == '-'):
		default:
			return false
		}
	}
	return true
}

// provImportSlug derives an id from a name, falling back to the
// endpoint's host (a Chinese name slugs to nothing).
func provImportSlug(imp *provImport) string {
	slug := func(s string) string {
		var b strings.Builder
		lastDash := true
		for _, r := range strings.ToLower(s) {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
				b.WriteRune(r)
				lastDash = false
			case !lastDash:
				b.WriteByte('-')
				lastDash = true
			}
			if b.Len() >= 64 {
				break
			}
		}
		return strings.Trim(b.String(), "-")
	}
	if s := slug(imp.name); s != "" {
		return s
	}
	if len(imp.endpoints) > 0 {
		if u, err := url.Parse(imp.endpoints[0].baseURL); err == nil {
			if s := slug(u.Hostname()); s != "" {
				return s
			}
		}
	}
	return "imported-provider"
}

// provImportUniqueID keeps an imported provider beside the ones already
// there: an import never overwrites a record by taking its id.
func provImportUniqueID(base string, taken func(string) bool) string {
	if !taken(base) {
		return base
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s-%d", base, i)
		if !taken(id) {
			return id
		}
	}
}

// provImportEndpointOf is the endpoint the dialog has chosen.
func (d *provImportDlg) endpoint() provImportEndpoint {
	for _, e := range d.imp.endpoints {
		if e.format == d.format {
			return e
		}
	}
	return d.imp.endpoints[0]
}

// provImportDuplicate is the existing record this import would repeat:
// the preset's own record, the requested id, or a provider already
// pointing at the same endpoint in the same format.
func (st *provState) provImportDuplicate(d *provImportDlg) *api.ProvConfig {
	ep := d.endpoint()
	for i := range st.list {
		p := &st.list[i]
		if d.imp.preset != "" && p.ID == d.imp.preset {
			return p
		}
		if d.imp.id != "" && p.ID == d.imp.id {
			return p
		}
		if strings.TrimRight(p.BaseURL, "/") == ep.baseURL && provImportRecordFormat(p) == ep.format {
			return p
		}
	}
	return nil
}

// provImportRecordFormat is the format an existing record speaks.
func provImportRecordFormat(p *api.ProvConfig) string {
	if p.Type == "custom" {
		if p.APIFormat != "" {
			return p.APIFormat
		}
		if p.IsResponseAPI {
			return "openai-responses"
		}
		return "openai-chat"
	}
	switch p.Type {
	case "anthropic":
		return "anthropic"
	case "google":
		return "google"
	}
	return "openai-chat"
}

// provImportMaskedKey shows just enough of a key to recognise it.
func provImportMaskedKey(key string) string {
	if len(key) <= 10 {
		return "••••"
	}
	return key[:3] + "…" + key[len(key)-4:]
}

// provImportOpen is an alma://import link arriving from the OS: parse
// it, land on Settings → Providers, and ask. A bad link says why and
// changes nothing.
func (a *App) provImportOpen(raw string) {
	imp, err := parseProvImportLink(raw)
	if err != nil {
		a.showError(i18n.T("settings.providersUi.importLinkInvalid", "This import link can't be used: {{reason}}", "reason", err.Error()))
		return
	}
	st := a.provState()
	st.imp = provImportDlg{
		open: true, pres: st.imp.pres, imp: imp,
		name: imp.name, key: imp.key, format: imp.endpoints[0].format,
		enabled: imp.enabled, fetchModels: true,
	}
	a.openSettingsTab("providers", "")
	a.provLoad(st)
}

// provImportDialog is the confirmation an import link asks for.
func (a *App) provImportDialog(c *ui.Context, p *theme.Palette, st *provState) {
	d := &st.imp
	if d.imp == nil {
		return
	}
	ep := d.endpoint()
	dup := st.provImportDuplicate(d)
	field := func(key, label string, fn func()) {
		ui.Column(c.Key(key)).Children(func() {
			provLabel(c, p, label)
			fn()
		})
	}
	hint := func(s string) {
		ui.Text(c, s).Margin(sgTight, 0, 0, 0).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Wrap()
	}
	a.provDialog(c, p, "prov-import-dialog", &d.pres, &d.open, 420, func() {
		provDialogTitle(c, p, nil, provT("settings.providersUi.importProviderTitle"))
		provDialogDesc(c, p, provT("settings.providersUi.importProviderDesc"))
	}, func() {
		ui.Column(c.Key("body")).Padding(0, sgDialogPad, sgDialogPad, sgDialogPad).Gap(sgStackY).Children(func() {
			field("name", provT("settings.providersUi.providerName"), func() {
				provInput(c.Key("imp-name"), p, &d.name, "").Radius(radiusMd)
			})
			field("endpoint", provT("settings.providersUi.baseUrl"), func() {
				if len(d.imp.endpoints) > 1 {
					opts := make([]selOpt, 0, len(d.imp.endpoints))
					for _, e := range d.imp.endpoints {
						opts = append(opts, selOpt{e.format, provImportFormatLabel(e.format) + " — " + e.baseURL})
					}
					if v, ok := a.provFitSelect(c, p, "prov-imp-format", d.format, opts); ok {
						d.format = v
					}
					hint(provT("settings.providersUi.importFormatHint"))
				} else {
					ui.Text(c, ep.baseURL).Font(theme.FontMono).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).Wrap().Selectable()
					hint(provImportFormatLabel(ep.format))
				}
				if strings.HasPrefix(ep.baseURL, "http://") {
					provNote(c, p, provT("settings.providersUi.importHttpNote"))
				}
			})
			field("key", provT("settings.providersUi.apiKey"), func() {
				provInput(c.Key("imp-key"), p, &d.key, "your-api-key").Radius(radiusMd).Password()
				if d.imp.key != "" {
					hint(provT("settings.providersUi.importKeyHint", "key", provImportMaskedKey(d.imp.key)))
				}
			})
			if len(d.imp.models) > 0 {
				field("models", provT("settings.providersUi.importModels"), func() {
					ui.Text(c, strings.Join(d.imp.models, ", ")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Wrap()
				})
			}
			if d.imp.homepage != "" {
				hint(d.imp.homepage)
			}
			if dup != nil {
				provNote(c, p, provT("settings.providersUi.importDuplicateNote", "name", dup.Name))
				if provSwitchRow(c.Key("imp-update"), p, provT("settings.providersUi.importUpdateExisting"), provT("settings.providersUi.importUpdateExistingHint"), d.updateDup, true) {
					d.updateDup = !d.updateDup
				}
			}
			if provSwitchRow(c.Key("imp-enabled"), p, provT("settings.providersUi.importEnabled"), "", d.enabled, false) {
				d.enabled = !d.enabled
			}
			if provSwitchRow(c.Key("imp-fetch"), p, provT("settings.providersUi.importFetchModels"), provT("settings.providersUi.importFetchModelsHint"), d.fetchModels, false) {
				d.fetchModels = !d.fetchModels
			}
		})
	}, func() {
		if sButton(c.Key("imp-cancel"), p, btnOutline, provT("settings.providersUi.cancel"), d.busy).Clicked() && !d.busy {
			d.open = false
		}
		ok := strings.TrimSpace(d.name) != "" && strings.TrimSpace(d.key) != "" && a.client != nil
		label := provT("settings.providersUi.importAdd")
		if dup != nil && d.updateDup {
			label = provT("settings.providersUi.importUpdate")
		}
		if sButton(c.Key("imp-add"), p, btnPrimary, label, !ok || d.busy).Clicked() && ok && !d.busy {
			a.provImportApply(st, dup)
		}
	})
}

// provImportFormatLabel names a format the way the custom-provider
// dialog's select does.
func provImportFormatLabel(format string) string {
	for _, o := range provAPIFormats {
		if o.value == format {
			return o.label
		}
	}
	if format == "google" {
		return "Google Gemini (/v1beta)"
	}
	return format
}

// provImportBody is the POST /api/providers body for the dialog's
// choices. A Google endpoint beside others imports as a google
// provider; the rest as custom (or the preset's own type).
func (d *provImportDlg) body(id string) map[string]any {
	ep := d.endpoint()
	typ := d.imp.typ
	if ep.format == "google" && d.imp.preset == "" {
		typ = "google"
	}
	models := d.imp.models
	if models == nil {
		models = []string{}
	}
	body := map[string]any{
		"id": id, "name": strings.TrimSpace(d.name), "type": typ,
		"apiKey": strings.TrimSpace(d.key), "baseURL": ep.baseURL,
		"models": models, "enabled": d.enabled,
	}
	if typ == "custom" {
		body["apiFormat"] = ep.format
	}
	if d.imp.icon != "" && provBrand(d.imp.icon) != nil {
		body["icon"] = d.imp.icon
	}
	return body
}

// provImportApply saves the confirmed import: a new provider beside
// the existing ones, or the duplicate record updated when the person
// asked for that. Then the model list is fetched and enabled, so the
// provider is usable without a second trip through Settings.
func (a *App) provImportApply(st *provState, dup *api.ProvConfig) {
	d := &st.imp
	if a.client == nil || d.imp == nil {
		return
	}
	d.busy = true
	client := a.client
	imp, fetch, name := d.imp, d.fetchModels, strings.TrimSpace(d.name)
	// The body and the id are settled here, on the UI goroutine: the
	// dialog's fields are the frame's to change while the save runs.
	updateID := ""
	var body map[string]any
	if dup != nil && d.updateDup {
		updateID = dup.ID
		body = d.body(dup.ID)
		delete(body, "id")
		delete(body, "type")
		if len(imp.models) == 0 {
			delete(body, "models") // keep the models already enabled
		}
	} else {
		base := imp.id
		if base == "" {
			base = provImportSlug(imp)
		}
		body = d.body(provImportUniqueID(base, func(x string) bool { return st.byID(x) != nil }))
	}
	go func() {
		var saved *api.ProvConfig
		var err error
		if updateID != "" {
			saved, err = client.ProvUpdate(a.ctx, updateID, body)
		} else {
			saved, err = client.ProvCreate(a.ctx, body)
		}
		if err == nil && saved != nil && fetch {
			err = a.provImportFetchModels(client, saved.ID, imp.models)
			if err != nil {
				// The provider is saved; only its model list is missing.
				a.update(func() {
					a.showError(i18n.T("settings.providersUi.importModelsFailed", "Provider saved, but fetching its models failed: {{reason}}", "reason", err.Error()))
				})
				err = nil
			}
		}
		a.update(func() {
			d.busy = false
			if err != nil {
				a.showError(err.Error())
				return
			}
			*d = provImportDlg{pres: d.pres}
			if saved != nil {
				st.active = saved.ID
			}
			a.provLoad(st)
			a.provModelsChanged()
			a.showToast(i18n.T("settings.providersUi.importDone", "Imported {{name}}", "name", name))
		})
	}()
}

// provImportFetchModels fetches the provider's models and enables the
// ones the link named, or all of them when it named none.
func (a *App) provImportFetchModels(client *api.Client, id string, want []string) error {
	r, err := client.ProvFetchModels(a.ctx, id)
	if err != nil {
		return err
	}
	var fetched []string
	seen := map[string]bool{}
	add := func(mid string) {
		if mid != "" && !seen[mid] {
			seen[mid] = true
			fetched = append(fetched, mid)
		}
	}
	for _, m := range r.Models {
		add(provMID(provModel(m)))
	}
	for _, item := range r.Data {
		mid, _ := a2ModelIDName(item)
		add(mid)
	}
	enable := fetched
	if len(want) > 0 {
		enable = nil
		for _, m := range want {
			if seen[m] {
				enable = append(enable, m)
			}
		}
		if len(enable) == 0 {
			enable = want // the link's models, even if discovery missed them
		}
	}
	if len(enable) == 0 {
		return nil
	}
	_, err = client.ProvUpdateModels(a.ctx, id, enable, nil)
	return err
}
