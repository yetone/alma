package mcpclient

import (
	"context"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/userquestion"
)

// probeModern tries server/discover under 2026-07-28; on a valid DiscoverResult
// it leaves conn in modern mode and returns the server's capabilities.
func probeModern(ctx context.Context, conn *rpc, timeout time.Duration) (*jsonx.Object, bool) {
	conn.setModern(modernProtocolVersion)
	conn.t.setProtocolVersion(modernProtocolVersion)
	res, err := conn.requestOnce(ctx, "server/discover", nil, timeout)
	if err == nil {
		if o, ok := jsonx.AsObject(res); ok && (o.Has("supportedVersions") || o.Val("resultType") == "complete") {
			caps, _ := jsonx.AsObject(o.Val("capabilities"))
			if caps == nil {
				caps = jsonx.NewObject()
			}
			return caps, true
		}
	}
	conn.setModern("")
	conn.t.setProtocolVersion("")
	return nil, false
}

type formField struct {
	key        string
	wireValues map[string]string
}

func parseFormElicitation(params *jsonx.Object) ([]any, []formField) {
	if params == nil || params.Val("mode") != "form" {
		return nil, nil
	}
	schema, ok := jsonx.AsObject(params.Val("requestedSchema"))
	if !ok {
		return nil, nil
	}
	props, ok := jsonx.AsObject(schema.Val("properties"))
	if !ok {
		return nil, nil
	}
	message, _ := params.Val("message").(string)
	var questions []any
	var fields []formField
	for _, k := range props.Keys() {
		prop, ok := jsonx.AsObject(props.Val(k))
		if !ok {
			continue
		}
		opts, wireValues := parseFieldOptions(prop)
		if len(opts) == 0 {
			continue
		}
		header, _ := prop.Val("title").(string)
		desc, _ := prop.Val("description").(string)
		qText := firstNonEmpty(message, desc, header)
		if props.Len() > 1 {
			qText = firstNonEmpty(desc, message, header)
		}
		q := jsonx.NewObject()
		q.Set("header", header)
		q.Set("question", qText)
		q.Set("multiSelect", prop.Val("type") == "array")
		q.Set("allowCustomAnswer", false)
		q.Set("options", opts)
		questions = append(questions, q)
		fields = append(fields, formField{key: k, wireValues: wireValues})
	}
	return questions, fields
}

func parseFieldOptions(prop *jsonx.Object) ([]any, map[string]string) {
	wireValues := map[string]string{}
	var opts []any
	if enumArr, ok := prop.Val("enum").([]any); ok {
		names, _ := prop.Val("enumNames").([]any)
		for i, raw := range enumArr {
			val, ok := raw.(string)
			if !ok {
				continue
			}
			label := val
			if i < len(names) {
				if n, ok := names[i].(string); ok && n != "" {
					label = n
					wireValues[label] = val
				}
			}
			o := jsonx.NewObject()
			o.Set("label", label)
			opts = append(opts, o)
		}
		return opts, wireValues
	}
	if oneOf, ok := prop.Val("oneOf").([]any); ok {
		for _, raw := range oneOf {
			entry, ok := jsonx.AsObject(raw)
			if !ok {
				continue
			}
			val, ok := entry.Val("const").(string)
			if !ok {
				continue
			}
			label := val
			if title, ok := entry.Val("title").(string); ok && title != "" {
				label = title
				wireValues[label] = val
			}
			o := jsonx.NewObject()
			o.Set("label", label)
			opts = append(opts, o)
		}
	}
	return opts, wireValues
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (m *Manager) handleInputRequired(ctx context.Context, _ string, _ *jsonx.Object, reqs *jsonx.Object) (*jsonx.Object, error) {
	responses := jsonx.NewObject()
	for _, k := range reqs.Keys() {
		entry, ok := jsonx.AsObject(reqs.Val(k))
		if !ok || entry.Val("method") != "elicitation/create" || m.Questions == nil {
			responses.Set(k, elicitAction("decline"))
			continue
		}
		eparams, _ := jsonx.AsObject(entry.Val("params"))
		questions, fields := parseFormElicitation(eparams)
		if len(questions) == 0 {
			responses.Set(k, elicitAction("decline"))
			continue
		}
		res := m.Questions.Request(ctx, userquestion.Input{
			Source:    "claude",
			Questions: questions,
			ThreadID:  sessionOf(ctx),
		})
		if res.Action != "accept" {
			action := "decline"
			if res.Action == "cancel" {
				action = "cancel"
			}
			responses.Set(k, elicitAction(action))
			continue
		}
		content := jsonx.NewObject()
		for i, f := range fields {
			if i >= len(res.Answers) {
				continue
			}
			ans, ok := jsonx.AsObject(res.Answers[i])
			if !ok {
				continue
			}
			if sel, ok := ans.Val("selected").([]any); ok && len(sel) > 0 {
				if label, ok := sel[0].(string); ok && label != "" {
					if w, ok := f.wireValues[label]; ok {
						content.Set(f.key, w)
					} else {
						content.Set(f.key, label)
					}
				}
			}
		}
		resp := jsonx.NewObject()
		resp.Set("action", "accept")
		resp.Set("content", content)
		responses.Set(k, resp)
	}
	return responses, nil
}
