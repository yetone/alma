package mobilerelay

// B80: the one-click "Sign in with Google" relay flow (MobileRelayOAuthFlow
// in electron/mobile-relay-oauth.ts and the two routes in electron/server.ts).
// Alma opens the community site in the browser; after sign-in the browser is
// sent back to the loopback callback with the minted relay token. The
// callback is a bare GET any page could trigger, so each flow carries a
// single-use state issued here and not yet consumed or expired.
//
// The states live in Go: the flow begins on Go's public port, so the
// browser comes back here. Node's own flow (a request it is handed) points
// the browser at Node's private port, so the two never cross.

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// CommunityURL is ALMA_COMMUNITY_URL.
const CommunityURL = "https://community.alma.now"

const stateTTL = 10 * time.Minute

// OAuth is MobileRelayOAuthFlow plus the purpose map (relayOAuthPurpose).
type OAuth struct {
	Community string
	Port      int // the loopback port the browser comes back to

	mu     sync.Mutex
	states map[string]oauthState
	now    func() time.Time // tests
	rand   func() string    // tests
}

type oauthState struct {
	expiry time.Time
	team   bool
}

// NewOAuth is a flow that sends the browser back to port.
func NewOAuth(port int) *OAuth { return &OAuth{Community: CommunityURL, Port: port} }

func (o *OAuth) clock() time.Time {
	if o.now != nil {
		return o.now()
	}
	return time.Now()
}

func (o *OAuth) sweep(t time.Time) {
	for s, st := range o.states {
		if st.expiry.Before(t) {
			delete(o.states, s)
		}
	}
}

// Begin issues a state and the community URL to open; team marks the team
// host's sign-in (beginRelaySignIn). The answer is begin()'s {state, url}.
func (o *OAuth) Begin(team bool) *jsonx.Object {
	o.mu.Lock()
	defer o.mu.Unlock()
	t := o.clock()
	o.sweep(t)
	var state string
	if o.rand != nil {
		state = o.rand()
	} else {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		state = base64.RawURLEncoding.EncodeToString(b)
	}
	if o.states == nil {
		o.states = map[string]oauthState{}
	}
	o.states[state] = oauthState{expiry: t.Add(stateTTL), team: team}
	out := jsonx.NewObject()
	out.Set("state", state)
	out.Set("url", strings.TrimRight(o.Community, "/")+"/connect-desktop?redirect_port="+strconv.Itoa(o.Port)+"&state="+state)
	return out
}

// known reports whether state would be consumed now.
func (o *OAuth) known(state string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sweep(o.clock())
	_, ok := o.states[state]
	return ok
}

// consume validates and spends a state (single-use).
func (o *OAuth) consume(state string) (ok, team bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	t := o.clock()
	o.sweep(t)
	st, ok := o.states[state]
	if !ok {
		return false, false
	}
	delete(o.states, state)
	return !st.expiry.Before(t), st.team
}

// looksLikeRelayToken: a JWT is three dot-separated parts.
func looksLikeRelayToken(token string) bool {
	return strings.Count(token, ".") == 2 && utf16Len(token) > 20
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// POST /api/mobile-relay/connect-account
func (s *Service) connectAccount(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	flow := s.OAuth.Begin(false)
	out := jsonx.NewObject() // res.json({ url, state })
	out.Set("url", flow.Val("url"))
	out.Set("state", flow.Val("state"))
	httpx.JSON(w, r, 200, out)
	return nil
}

const (
	msgStale     = "This sign-in link is stale or wasn’t started from Alma. Start again from Alma and try once more."
	msgMalformed = "The relay token looks malformed. Start the sign-in again from Alma."
	msgTeam      = "Your team can now reach this Alma through the relay. Back in Alma, share an invite link."
	msgSignedIn  = "Remote access is signed in and running. Back in Alma, scan the code from your phone."
)

// GET /api/mobile-relay/oauth-callback
func (s *Service) oauthCallback(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, ok := query(r.URL.RawQuery)
	if !ok {
		return httpx.ErrDefer
	}
	// String(req.query.x || ''): a repeated key is an array, joined by ",".
	state := strings.Join(q["state"], ",")
	token := strings.Join(q["token"], ",")
	if !s.OAuth.known(state) {
		s.page(w, r, false, msgStale)
		return nil
	}
	if !looksLikeRelayToken(token) {
		s.OAuth.consume(state)
		s.page(w, r, false, msgMalformed)
		return nil
	}
	// What would make this port defer is checked before the state is spent:
	// Node could not finish a flow it never issued.
	if s.Settings == nil {
		return httpx.ErrDefer
	}
	stored, err := s.Settings.Stored(r.Context())
	if err != nil {
		return httpx.ErrDefer
	}
	if _, ok := readConfig(stored); !ok {
		return httpx.ErrDefer
	}
	if _, err := s.live(r, false); err != nil {
		return httpx.ErrDefer
	}
	ok, team := s.OAuth.consume(state)
	if !ok {
		s.page(w, r, false, msgStale) // spent by a request that raced this one
		return nil
	}
	next := func(c config, _ *jsonx.Object) []field {
		serverURL := c.serverURL
		if serverURL == "" {
			serverURL = defaultRelayURL
		}
		if team {
			fs := set(currentFields(c), "serverUrl", serverURL, false)
			return set(fs, "registrationKey", token, false)
		}
		code := c.connectCode
		if code == "" {
			code = s.generateConnectCode()
		}
		return []field{
			{key: "enabled", val: true},
			{key: "lanOnly", undef: true},
			{key: "serverUrl", val: serverURL},
			{key: "connectCode", val: code},
			{key: "e2eEncryption", val: c.e2e},
			{key: "registrationKey", val: token},
		}
	}
	if _, _, err := s.write(r, next, false); err != nil {
		if errors.Is(err, httpx.ErrDefer) {
			// The stored row changed under the checks above; the state is
			// spent, so say so rather than hand Node a flow it never issued.
			err = errors.New("Settings changed while signing in. Start again from Alma.")
		}
		s.page(w, r, false, err.Error())
		return nil
	}
	if team {
		s.page(w, r, true, msgTeam)
	} else {
		s.page(w, r, true, msgSignedIn)
	}
	return nil
}

func (s *Service) page(w http.ResponseWriter, r *http.Request, ok bool, message string) {
	title := "Sign-in didn’t finish"
	status := 400
	if ok {
		title, status = "Alma is connected", 200
	}
	body := RenderCallbackPage(ok, title, message, s.OAuth.Community)
	httpx.Send(w, r, status, "text/html; charset=utf-8", []byte(body))
}

// escapeHTML is the page's escapeHtml: & < > " '.
var escapeHTML = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace

// RenderCallbackPage is renderRelayCallbackPage, byte for byte.
func RenderCallbackPage(ok bool, title, message, communityURL string) string {
	base := strings.TrimRight(communityURL, "/")
	title = escapeHTML(title)
	message = escapeHTML(message)
	hint := ""
	if ok {
		hint = `<p class="hint">You can close this tab.</p>`
	}
	return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<title>` + title + ` — Alma</title><link rel="icon" href="` + base + `/alma.png">` +
		`<style>` +
		`@font-face{font-family:Classico;src:url(` + base + `/fonts/classico-regular.otf) format("opentype");font-display:swap}` +
		`@font-face{font-family:"Slabo 27px";src:url(` + base + `/fonts/Slabo27px-Regular.ttf) format("truetype");font-display:swap}` +
		`:root{--bg:#fff;--fg:#1a1a1a;--muted:#64748b;--border:#e2e8f0}` +
		`@media(prefers-color-scheme:dark){:root{--bg:#282c34;--fg:#dcdfe4;--muted:#9aa3b2;--border:#3e4451}}` +
		`html,body{height:100%}body{margin:0;display:flex;align-items:center;justify-content:center;background:var(--bg);color:var(--fg);` +
		`font:17px/1.6 "Slabo 27px",Georgia,"Times New Roman",serif;-webkit-font-smoothing:antialiased}` +
		`main{text-align:center;max-width:26rem;padding:0 1.5rem 4rem}` +
		`img{width:72px;height:72px;border-radius:18px;border:1px solid var(--border);display:block;margin:0 auto 1.75rem}` +
		`h1{margin:0 0 .5rem;font:normal 2rem/1.2 Classico,Georgia,serif;letter-spacing:.02em}` +
		`p{margin:0;color:var(--muted)}` +
		`.hint{margin-top:2rem;font-size:.9rem}` +
		`</style></head><body><main>` +
		`<img src="` + base + `/alma.png" alt="">` +
		`<h1>` + title + `</h1><p>` + message + `</p>` +
		hint +
		`</main></body></html>`
}

// query is req.query under Express 5's "simple" parser (querystring).
// Inputs where Go's parser and querystring could disagree are left to Node.
func query(raw string) (url.Values, bool) {
	if strings.Count(raw, "&") >= 999 || strings.Contains(raw, ";") {
		return nil, false
	}
	v, err := url.ParseQuery(raw)
	if err != nil {
		return nil, false
	}
	for k, vs := range v {
		if !utf8.ValidString(k) {
			return nil, false
		}
		for _, s := range vs {
			if !utf8.ValidString(s) {
				return nil, false
			}
		}
	}
	return v, true
}
