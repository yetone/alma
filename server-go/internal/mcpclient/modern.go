package mcpclient

import (
	"encoding/base64"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The 2026-07-28 revision of MCP: there is no initialize handshake and no
// session. Every request declares its protocol version, client identity and
// capabilities in params._meta (and mirrors them into HTTP headers), and a
// server that needs the user's answer returns an input_required result
// instead of sending a request of its own (multi round-trip requests, MRTR).

const modernProtocolVersion = "2026-07-28"

// maxInputRounds caps the input requests one call may take.
const maxInputRounds = 5

// modernMeta is the per-request _meta a 2026-07-28 request carries.
func modernMeta(version string) *jsonx.Object {
	m := jsonx.NewObject()
	m.Set("io.modelcontextprotocol/protocolVersion", version)
	info := jsonx.NewObject()
	info.Set("name", "alma")
	info.Set("version", "1.0.0")
	m.Set("io.modelcontextprotocol/clientInfo", info)
	// Alma answers a server's form elicitation with an AskUserQuestion card.
	form := jsonx.NewObject()
	form.Set("form", jsonx.NewObject())
	caps := jsonx.NewObject()
	caps.Set("elicitation", form)
	m.Set("io.modelcontextprotocol/clientCapabilities", caps)
	return m
}

// withMeta is params with the request metadata 2026-07-28 requires; _meta
// keys the caller set (a progressToken, say) are kept.
func withMeta(params *jsonx.Object, version string) *jsonx.Object {
	p := jsonx.NewObject()
	if params != nil {
		p = params.Clone()
	}
	meta := modernMeta(version)
	if old, ok := jsonx.AsObject(p.Val("_meta")); ok {
		for _, k := range old.Keys() {
			if !meta.Has(k) {
				meta.Set(k, old.Val(k))
			}
		}
	}
	p.Set("_meta", meta)
	return p
}

// requestVersion is the protocol version a request's params._meta declares
// ("" for a legacy request).
func requestVersion(msg *jsonx.Object) string {
	p, ok := jsonx.AsObject(msg.Val("params"))
	if !ok {
		return ""
	}
	m, ok := jsonx.AsObject(p.Val("_meta"))
	if !ok {
		return ""
	}
	v, _ := m.Val("io.modelcontextprotocol/protocolVersion").(string)
	return v
}

// requestName is the Mcp-Name header value: params.name for tools/call and
// prompts/get, params.uri for resources/read.
func requestName(method string, msg *jsonx.Object) string {
	p, ok := jsonx.AsObject(msg.Val("params"))
	if !ok {
		return ""
	}
	switch method {
	case "tools/call", "prompts/get":
		s, _ := p.Val("name").(string)
		return s
	case "resources/read":
		s, _ := p.Val("uri").(string)
		return s
	}
	return ""
}

// headerValue is the transport's value encoding: plain when the value is
// visible ASCII with no space around it, else "=?base64?<base64>?=".
func headerValue(s string) string {
	if s != "" && s == strings.TrimSpace(s) && headerSafe(s) && !strings.HasPrefix(s, "=?base64?") {
		return s
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}

func headerSafe(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != 0x20 && c != 0x09 && (c < 0x21 || c > 0x7e) {
			return false
		}
	}
	return true
}

// inputRequests is a result's inputRequests when the result asks for input
// (InputRequiredResult: resultType "input_required", 2026-07-28).
func inputRequests(res any) (*jsonx.Object, bool) {
	o, ok := jsonx.AsObject(res)
	if !ok || o.Val("resultType") != "input_required" {
		return nil, false
	}
	reqs, ok := jsonx.AsObject(o.Val("inputRequests"))
	if !ok || reqs.Len() == 0 {
		return nil, false
	}
	return reqs, true
}

// retryParams is the retried request's params: the originals plus
// inputResponses and the result's requestState, echoed verbatim (MRTR).
func retryParams(params *jsonx.Object, res any, responses *jsonx.Object) *jsonx.Object {
	p := jsonx.NewObject()
	if params != nil {
		p = params.Clone()
	}
	p.Set("inputResponses", responses)
	if o, ok := jsonx.AsObject(res); ok {
		if st, has := o.Get("requestState"); has && st != nil {
			p.Set("requestState", st)
		}
	}
	return p
}

func listsVersion(v any, want string) bool {
	list, ok := v.([]any)
	if !ok {
		return false
	}
	for _, e := range list {
		if e == want {
			return true
		}
	}
	return false
}

func elicitAction(action string) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("action", action)
	return o
}
