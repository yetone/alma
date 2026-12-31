package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/nodechild"
	"github.com/yetone/alma/server-go/internal/router"
)

// G156: GET /api/lead/links for a chat no lead touches, while Node is idle.
func TestG156LeadLinksIdle(t *testing.T) {
	user := t.TempDir()
	t.Setenv("ALMA_USER_DATA_DIR", user)
	t.Setenv("ALMA_NODE_GEN_LAZY_LEADS", "")
	s := &Server{Child: nodechild.New(nodechild.Config{Lazy: true})}
	reg := router.New("")
	s.registerLeadLinksIdle(reg)
	get := func(q string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/lead/links?"+q, nil)
		rt := reg.Lookup(req)
		if rt == nil {
			t.Fatal("no route")
		}
		w := httptest.NewRecorder()
		if err := rt.Handler(w, req, nil, false); errors.Is(err, httpx.ErrDefer) {
			return "defer"
		} else if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}
	// The etags are Node's: sha1 of JSON.stringify(body), 16 hex digits.
	const pane = `{"etag":"a9542956dc474d58","ref":"herdr:hc:t2m","lead":null,"children":[],"ledBy":null,"handoffFrom":null,"handoffTo":[]}`
	const chat = `{"etag":"9f0ea85f5f40057a","ref":"alma:t1","lead":null,"children":[],"ledBy":null,"handoffFrom":null,"handoffTo":[]}`
	if got := get("ref=herdr:hc:t2m"); got != pane {
		t.Fatal("no store:", got)
	}
	if got := get("ref=" + url.QueryEscape(" alma:t1\n") + "&etag=x"); got != chat {
		t.Fatal("trimmed:", got)
	}
	if got := get("ref=alma:t1&etag=9f0ea85f5f40057a"); got != `{"unchanged":true}` {
		t.Fatal(got)
	}
	file := filepath.Join(user, "leads", "leads.json")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte(`{"version":2,"leads":{
		"herdr:hc:t4g":{"ref":"herdr:hc:t4g","active":false,"children":[{"ref":"alma:t9","n":1,"archived":true},{"ref":"alma:t8","n":2}]}},
		"handoffs":[{"from":"alma:t5","to":"herdr:hc:t6","at":1}]}`), 0o644)
	for q, want := range map[string]string{
		"ref=herdr:hc:t2m":            pane,
		"ref=alma:t9":                 `{"etag":`, // archived: led no more
		"ref=herdr:hc:t4g":            "defer",    // a lead with children
		"ref=alma:t8":                 "defer",    // led
		"ref=alma:t5":                 "defer",    // handed off
		"ref=herdr:hc:t6":             "defer",    // handed to
		"ref=alma:t1&ref=alma:t1":     "defer",    // no string: a 400
		"":                            "defer",
		"ref=alma:":                   "defer",
		"ref=alma:a%20b":              "defer",
		"ref=x:t1":                    "defer",
		"ref=herdr:0123456789abcdef/": "defer",    // a host and no pane
		"ref=herdr:abc/":              `{"etag":`, // no host id: a pane
		"ref=alma://thread/t1":        `{"etag":`,
		"ref=herdr:%E2%80%A8":         "defer", // \s
	} {
		if got := get(q); !strings.HasPrefix(got, want) {
			t.Errorf("?%s: %s, want %s", q, got, want)
		}
	}
	// A lead from a pane here with no children: info(l) from the store.
	os.WriteFile(file, []byte(`{"leads":{"herdr:hc:t4g":{"ref":"herdr:hc:t4g","title":"Fix the build","goal":"","active":true,"createdAt":1765000000123,"updatedAt":2,"children":[]}}}`), 0o644)
	const v1lead = `{"etag":"8e54c68200f715be","ref":"herdr:hc:t4g","lead":{"ref":"herdr:hc:t4g","title":"Fix the build","goal":"","active":false,"createdAt":1765000000123,"open":{"pane":"hc:t4g"}},"children":[],"ledBy":null,"handoffFrom":null,"handoffTo":[]}`
	if got := get("ref=herdr:hc:t4g"); got != v1lead {
		t.Fatal("v1 lead:", got)
	}
	if got := get("ref=herdr:hc:t4g&etag=8e54c68200f715be"); got != `{"unchanged":true}` {
		t.Fatal(got)
	}
	os.WriteFile(file, []byte(`{"version":2,"leads":{"herdr:hc:t4g":{"ref":"herdr:hc:t4g","title":"T","goal":"g","createdAt":1.5e21,"children":[]}}}`), 0o644)
	if got := get("ref=herdr:hc:t4g"); got != `{"etag":"d063ac0af020526d","ref":"herdr:hc:t4g","lead":{"ref":"herdr:hc:t4g","title":"T","goal":"g","createdAt":1.5e+21,"open":{"pane":"hc:t4g"}},"children":[],"ledBy":null,"handoffFrom":null,"handoffTo":[]}` {
		t.Fatal("v2 lead:", got)
	}
	for name, body := range map[string]string{
		"an Alma chat's title": `{"version":2,"leads":{"alma:t1":{"ref":"alma:t1","title":"T","children":[]}}}`,
		"another computer":     `{"version":2,"leads":{"herdr:0123456789abcdef/p1":{"ref":"herdr:0123456789abcdef/p1","children":[]}}}`,
		"ref and key differ":   `{"version":2,"leads":{"herdr:p1":{"ref":"herdr:p2","children":[]}}}`,
		"led itself":           `{"version":2,"leads":{"herdr:p1":{"ref":"herdr:p1","children":[]},"alma:t0":{"ref":"alma:t0","children":[{"ref":"herdr:p1"}]}}}`,
		"a surrogate escape":   `{"version":2,"leads":{"herdr:p1":{"ref":"herdr:p1","title":"\ud83d","children":[]}}}`,
		"invalid UTF-8":        "{\"version\":2,\"leads\":{\"herdr:p1\":{\"ref\":\"herdr:p1\",\"title\":\"\xff\",\"children\":[]}}}",
	} {
		os.WriteFile(file, []byte(body), 0o644)
		ref := "herdr:p1"
		if strings.Contains(body, `"alma:t1"`) {
			ref = "alma:t1"
		} else if strings.Contains(body, "abcdef/") {
			ref = "herdr:0123456789abcdef/p1"
		}
		if got := get("ref=" + url.QueryEscape(ref)); got != "defer" {
			t.Errorf("%s: %s", name, got)
		}
	}
	for _, body := range []string{
		`{"version":2,"leads":{"herdr:a":{"active":false}}}`,
		`{"version":2,"leads":{},"handoffs":[null]}`,
		`{"version":2,"leads":[{"ref":"herdr:a"}]}`,
	} {
		os.WriteFile(file, []byte(body), 0o644)
		if got := get("ref=alma:t1"); got != "defer" {
			t.Errorf("%s: %s", body, got)
		}
	}
	// No leads object: load() keeps none, its handoffs too.
	os.WriteFile(file, []byte(`{"leads":null,"handoffs":[{"from":"alma:t1","to":"alma:t2"}]}`), 0o644)
	if got := get("ref=alma:t1"); got != chat {
		t.Fatal(got)
	}
	os.WriteFile(file, []byte(`{"leads":[],"handoffs":[{"from":"alma:t1","to":"alma:t2"}]}`), 0o644)
	if got := get("ref=alma:t1"); got != "defer" {
		t.Fatal("handoffs of a store with []:", got)
	}
	if r := s.Child.WakeReason(); r != "" {
		t.Fatal("Node woken:", r)
	}
	t.Setenv("ALMA_NODE_GEN_LAZY_LEADS", "1")
	if got := get("ref=alma:t1"); got != "defer" {
		t.Fatal("kill switch:", got)
	}
}

// lead.ts links() and core.ts parseRef() as ported.
func TestG156LeadLinksNodeSource(t *testing.T) {
	read := func(f string) string {
		src, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", "lead", f))
		if err != nil {
			t.Skip(err)
		}
		return string(src)
	}
	lead, core, routes := read("lead.ts"), read("core.ts"), read("routes.ts")
	for _, want := range []string{
		"        const { ref } = this.ref(q.ref);\n        const l = this.leadOf(ref);\n        const ledBy = Object.values(this.store.leads).find(x => x.children.some(c => c.ref === ref && !c.archived));\n        const from = [...this.store.handoffs].reverse().find(h => h.to === ref);\n        const to = this.store.handoffs.filter(h => h.from === ref);",
		"            ref,\n            lead: l ? this.info(l) : null,\n            children: l ? l.children.map(c => this.view(c)) : [],\n            ledBy: ledBy ? this.info(ledBy) : null,",
		"            handoffTo: to.map(h => this.linkOf(h.to, h.agent, h.computer, h.title, h.at)),\n        };",
		"        const etag = createHash('sha1').update(JSON.stringify(body)).digest('hex').slice(0, 16);\n        if (typeof q.etag === 'string' && q.etag === etag) return { unchanged: true };",
		"        return { etag, ...body };",
		"        return { ref: (v as string).trim(), p };",
		"        return this.store.leads[ref];",
		"        const title = p?.kind === 'alma' ? this.host.thread(p.threadId)?.title || l.title : l.title;\n        return {\n            ref: l.ref,\n            title,\n            goal: l.goal,\n            active: l.active,\n            createdAt: l.createdAt,\n            open: openOf(l.ref, p?.kind === 'herdr' && p.computerId ? this.computerLabel(p.computerId) : null),\n            ...(l.reportFailure ? { reportFailure: l.reportFailure } : {}),\n        };",
		"if ((raw.version as number) !== 2) for (const l of Object.values(store.leads)) if (l.ref.startsWith('herdr:')) l.active = false;",
		"const store: Store = { version: 2, leads: raw.leads, handoffs: Array.isArray(raw.handoffs) ? raw.handoffs : [] };",
	} {
		if !strings.Contains(lead, want) {
			t.Errorf("lead.ts lost %q", want)
		}
	}
	for _, want := range []string{
		"const HOST_ID = /^[a-f0-9]{16}$/;",
		"    return { pane: p.pane, ...(p.computerId ? { computer: computer ?? { id: p.computerId, label: p.computerId } } : {}) };",
		"        const id = r.slice(5).replace(/^\\/\\/thread\\//, '');\n        return id && !/\\s/.test(id) ? { kind: 'alma', threadId: id } : null;",
		"        if (slash > 0 && HOST_ID.test(rest.slice(0, slash))) {\n            const pane = rest.slice(slash + 1);\n            return pane && !/\\s/.test(pane) ? { kind: 'herdr', pane, computerId: rest.slice(0, slash) } : null;\n        }\n        return rest && !/\\s/.test(rest) ? { kind: 'herdr', pane: rest, computerId: null } : null;",
	} {
		if !strings.Contains(core, want) {
			t.Errorf("core.ts lost %q", want)
		}
	}
	if !strings.Contains(routes, "route('get', '/api/lead/links', req => leads.links(query(req)));") {
		t.Error("routes.ts lost /api/lead/links")
	}
}
