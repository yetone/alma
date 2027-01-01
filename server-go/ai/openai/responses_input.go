package openai

import (
	"errors"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
)

type responsesInputOptions struct {
	systemMessageMode string // system | developer | remove
	name              string // provider options name
	fileIDPrefixes    []string
	passThrough       bool
	store             bool
	hasConversation   bool
	hasPrevResponseID bool
}

func isFileID(data string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(data, p) {
			return true
		}
	}
	return false
}

// withBreakpoint adds prompt_cache_breakpoint when bp is non-null.
func withBreakpoint(o *jsjson.Object, bp any) *jsjson.Object {
	if bp != nil && !jsjson.IsUndefined(bp) {
		o.Set("prompt_cache_breakpoint", bp)
	}
	return o
}

func itemReference(id any) *jsjson.Object { return jsjson.Obj("type", "item_reference", "id", id) }

func isNullish(v any) bool { return v == nil || jsjson.IsUndefined(v) }

// convertToResponsesInput mirrors convertToOpenAIResponsesInput with no
// provider-defined tools declared: the local_shell / shell / apply_patch /
// computer / custom-tool history forms, which TS only uses when that tool is
// declared, are not ported; tool_search, provider-executed calls, MCP
// approvals and compaction are. The itemId / namespace fallback to a part's
// providerMetadata is not ported (provider.Part has no ProviderMetadata).
func convertToResponsesInput(prompt provider.Prompt, o responsesInputOptions) ([]any, []provider.Warning, error) {
	input := []any{}
	var warnings []provider.Warning
	processedApprovals := map[string]bool{}
	name := o.name
	bpOf := func(po provider.ProviderOptions) any { return oGet(po.Get(name), "promptCacheBreakpoint") }

	for _, m := range prompt {
		switch m.Role {
		case provider.RoleSystem:
			switch o.systemMessageMode {
			case "system", "developer":
				var content any = m.System
				if bp := bpOf(m.ProviderOptions); bp != nil {
					content = []any{jsjson.Obj("type", "input_text", "text", m.System, "prompt_cache_breakpoint", bp)}
				}
				input = append(input, jsjson.Obj("role", o.systemMessageMode, "content", content))
			case "remove":
				warnings = append(warnings, provider.Warning{Type: "other", Message: "system messages are removed for this model"})
			}

		case provider.RoleUser:
			parts := make([]any, 0, len(m.Content))
			for index, p := range m.Content {
				item, err := convertUserPart(p, index, o)
				if err != nil {
					return nil, nil, err
				}
				parts = append(parts, item)
			}
			input = append(input, jsjson.Obj("role", "user", "content", parts))

		case provider.RoleAssistant:
			reasoning := map[string]*jsjson.Object{}
			for _, p := range m.Content {
				po := p.ProviderOptions.Get(name)
				switch p.Type {
				case provider.PartText:
					id := oGet(po, "itemId")
					phase := oGet(po, "phase")
					if o.hasConversation && id != nil {
						break
					}
					if o.store && id != nil {
						input = append(input, itemReference(id))
						break
					}
					// The SDK leaves "type" out, which OpenAI takes; a gateway
					// that checks the items (Command Code's DeepSeek) answers
					// 400 "invalid input" without it (Discord: jsknine).
					msg := jsjson.Obj("type", "message", "role", "assistant", "content", []any{jsjson.Obj("type", "output_text", "text", p.Text)}, "id", oVal(po, "itemId"))
					if phase != nil {
						msg.Set("phase", phase)
					}
					input = append(input, msg)

				case provider.PartToolCall:
					id := oGet(po, "itemId")
					namespace := oGet(po, "namespace")
					if o.hasConversation && id != nil {
						break
					}
					if p.ToolName == "tool_search" {
						if o.store && id != nil {
							input = append(input, itemReference(id))
							break
						}
						parsed, err := parseToolSearchInput(p.Input)
						if err != nil {
							return nil, nil, err
						}
						callID := nullIfNullish(oVal(parsed, "call_id"))
						execution := "server"
						if callID != nil {
							execution = "client"
						}
						itemID := id
						if itemID == nil {
							itemID = p.ToolCallID
						}
						input = append(input, jsjson.Obj("type", "tool_search_call", "id", itemID, "execution", execution,
							"call_id", callID, "status", "completed", "arguments", oVal(parsed, "arguments")))
						break
					}
					if provider.IsTrue(p.ProviderExecuted) {
						if o.store && id != nil {
							input = append(input, itemReference(id))
						}
						break
					}
					if o.hasPrevResponseID && o.store && id != nil {
						break
					}
					argsJSON := ""
					if raw := p.RawInput; strings.TrimSpace(raw) != "" {
						if _, err := jsjson.DecodeString(raw); err == nil {
							argsJSON = raw
						}
					}
					if argsJSON == "" {
						var args any = p.Input
						if args == nil {
							args = jsjson.NewObject()
						}
						argsJSON = jsjson.MarshalString(args)
					}
					call := jsjson.Obj("type", "function_call", "call_id", p.ToolCallID, "name", p.ToolName, "arguments", argsJSON)
					if namespace != nil {
						call.Set("namespace", namespace)
					}
					input = append(input, call)

				case provider.PartToolResult:
					if p.Output != nil {
						if p.Output.Type == "execution-denied" {
							break
						}
						if v, ok := p.Output.Value.(*jsjson.Object); ok && p.Output.Type == "json" && oGet(v, "type") == "execution-denied" {
							break
						}
					}
					if o.hasConversation {
						break
					}
					if p.ToolName == "tool_search" {
						itemID := oGet(po, "itemId")
						if itemID == nil {
							itemID = p.ToolCallID
						}
						if o.store {
							input = append(input, itemReference(itemID))
						} else if p.Output != nil && p.Output.Type == "json" {
							tools, err := parseToolSearchOutput(p.Output.Value)
							if err != nil {
								return nil, nil, err
							}
							input = append(input, jsjson.Obj("type", "tool_search_output", "id", itemID, "execution", "server",
								"call_id", nil, "status", "completed", "tools", tools))
						}
						break
					}
					if o.store {
						id := oGet(po, "itemId")
						if id == nil {
							id = p.ToolCallID
						}
						input = append(input, itemReference(id))
					} else {
						warnings = append(warnings, provider.Warning{Type: "other", Message: "Results for OpenAI tool " + p.ToolName + " are not sent to the API when store is false"})
					}

				case provider.PartReasoning:
					idv := oGet(po, "itemId")
					enc := oVal(po, "reasoningEncryptedContent")
					if po == nil {
						enc = jsjson.Undefined
					}
					if (o.hasConversation || o.hasPrevResponseID) && idv != nil {
						break
					}
					if idv != nil {
						rid, _ := idv.(string)
						existing := reasoning[rid]
						if o.store {
							if existing == nil {
								input = append(input, itemReference(rid))
								reasoning[rid] = jsjson.Obj("type", "reasoning", "id", rid, "summary", []any{})
							}
							break
						}
						summary := []any{}
						if len(p.Text) > 0 {
							summary = append(summary, jsjson.Obj("type", "summary_text", "text", p.Text))
						} else if existing != nil {
							warnings = append(warnings, provider.Warning{Type: "other", Message: "Cannot append empty reasoning part to existing reasoning sequence. Skipping reasoning part: " + jsjson.MarshalString(p) + "."})
						}
						if existing == nil {
							r := jsjson.NewObject()
							r.Set("type", "reasoning")
							r.Set("id", rid)
							r.Set("encrypted_content", enc)
							r.Set("summary", summary)
							reasoning[rid] = r
							input = append(input, r)
						} else {
							prev, _ := existing.Get("summary")
							existing.Set("summary", append(prev.([]any), summary...))
							if !isNullish(enc) {
								existing.Set("encrypted_content", enc)
							}
						}
						break
					}
					if !isNullish(enc) {
						summary := []any{}
						if len(p.Text) > 0 {
							summary = append(summary, jsjson.Obj("type", "summary_text", "text", p.Text))
						}
						input = append(input, jsjson.Obj("type", "reasoning", "encrypted_content", enc, "summary", summary))
					} else {
						warnings = append(warnings, provider.Warning{Type: "other", Message: "Non-OpenAI reasoning parts are not supported. Skipping reasoning part: " + jsjson.MarshalString(p) + "."})
					}

				case provider.PartCustom:
					if p.Kind != "openai.compaction" {
						break
					}
					id := oGet(po, "itemId")
					if o.hasConversation && id != nil {
						break
					}
					if o.store && id != nil {
						input = append(input, itemReference(id))
						break
					}
					if id != nil {
						input = append(input, jsjson.Obj("type", "compaction", "id", id, "encrypted_content", oVal(po, "encryptedContent")))
					}
				}
			}

		case provider.RoleTool:
			for _, p := range m.Content {
				if p.Type == provider.PartToolApprovalResponse {
					if processedApprovals[p.ApprovalID] {
						continue
					}
					processedApprovals[p.ApprovalID] = true
					if o.store {
						input = append(input, itemReference(p.ApprovalID))
					}
					input = append(input, jsjson.Obj("type", "mcp_approval_response", "approval_request_id", p.ApprovalID, "approve", p.Approved))
					continue
				}
				out := p.Output
				if out == nil {
					out = &provider.ToolResultOutput{}
				}
				if out.Type == "execution-denied" && truthy(oGet(out.ProviderOptions.Get("openai"), "approvalId")) {
					continue
				}
				if p.ToolName == "tool_search" && out.Type == "json" {
					tools, err := parseToolSearchOutput(out.Value)
					if err != nil {
						return nil, nil, err
					}
					input = append(input, jsjson.Obj("type", "tool_search_output", "execution", "client",
						"call_id", p.ToolCallID, "status", "completed", "tools", tools))
					continue
				}
				var value any = jsjson.Undefined
				switch out.Type {
				case "text", "error-text":
					value = out.Value
				case "execution-denied":
					if out.Reason != nil {
						value = *out.Reason
					} else {
						value = "Tool call execution denied."
					}
				case "json", "error-json":
					value = jsjson.MarshalString(out.Value)
				case "content":
					items := []any{}
					for _, it := range out.Content {
						item, w, err := convertToolContentItem(it, name)
						if err != nil {
							return nil, nil, err
						}
						if w != "" {
							warnings = append(warnings, provider.Warning{Type: "other", Message: w})
							continue
						}
						items = append(items, item)
					}
					value = items
				}
				input = append(input, jsjson.Obj("type", "function_call_output", "call_id", p.ToolCallID, "output", value))
			}
		}
	}

	if !o.store {
		missing := false
		for _, it := range input {
			if r, ok := it.(*jsjson.Object); ok && oGet(r, "type") == "reasoning" && isNullish(oVal(r, "encrypted_content")) {
				missing = true
			}
		}
		if missing {
			warnings = append(warnings, provider.Warning{Type: "other", Message: "Reasoning parts without encrypted content are not supported when store is false. Skipping reasoning parts."})
			kept := input[:0:0]
			for _, it := range input {
				if r, ok := it.(*jsjson.Object); ok && oGet(r, "type") == "reasoning" && isNullish(oVal(r, "encrypted_content")) {
					continue
				}
				kept = append(kept, it)
			}
			input = kept
		}
	}
	return input, warnings, nil
}

func convertUserPart(p provider.Part, index int, o responsesInputOptions) (any, error) {
	po := p.ProviderOptions.Get(o.name)
	bp := oGet(po, "promptCacheBreakpoint")
	switch p.Type {
	case provider.PartText:
		return withBreakpoint(jsjson.Obj("type", "input_text", "text", p.Text), bp), nil
	case provider.PartFile:
		switch p.Data.Type {
		case "reference":
			fileID, err := providerutils.ResolveProviderReference(p.Data.Reference, o.name)
			if err != nil {
				return nil, err
			}
			if providerutils.TopLevelMediaType(p.MediaType) == "image" {
				return withBreakpoint(jsjson.Obj("type", "input_image", "file_id", fileID, "detail", oVal(po, "imageDetail")), bp), nil
			}
			return withBreakpoint(jsjson.Obj("type", "input_file", "file_id", fileID), bp), nil
		case "text":
			return nil, provider.NewUnsupportedFunctionalityError("text file parts", "")
		case "url", "data":
			if providerutils.TopLevelMediaType(p.MediaType) == "image" {
				item := jsjson.Obj("type", "input_image")
				switch {
				case p.Data.Type == "url":
					item.Set("image_url", chatURLString(p.Data.URL))
				case isFileID(p.Data.Data, o.fileIDPrefixes):
					item.Set("file_id", p.Data.Data)
				default:
					mt, err := providerutils.ResolveFullMediaType(p)
					if err != nil {
						return nil, err
					}
					item.Set("image_url", "data:"+mt+";base64,"+p.Data.Data)
				}
				item.Set("detail", oVal(po, "imageDetail"))
				return withBreakpoint(item, bp), nil
			}
			if p.Data.Type == "url" {
				return withBreakpoint(jsjson.Obj("type", "input_file", "file_url", chatURLString(p.Data.URL)), bp), nil
			}
			mt, err := providerutils.ResolveFullMediaType(p)
			if err != nil {
				return nil, err
			}
			if mt != "application/pdf" && !o.passThrough {
				return nil, provider.NewUnsupportedFunctionalityError("file part media type "+mt, "")
			}
			item := jsjson.Obj("type", "input_file")
			if isFileID(p.Data.Data, o.fileIDPrefixes) {
				item.Set("file_id", p.Data.Data)
			} else {
				filename := p.Filename
				if filename == "" {
					filename = "part-" + strconv.Itoa(index)
					if mt == "application/pdf" {
						filename += ".pdf"
					}
				}
				item.Set("filename", filename)
				item.Set("file_data", "data:"+mt+";base64,"+p.Data.Data)
			}
			return withBreakpoint(item, bp), nil
		}
	}
	// TS maps unknown user parts to undefined (serialized as null).
	return nil, nil
}

// convertToolContentItem converts one {type:'content'} tool output item.
// A non-empty warning means the item is dropped.
func convertToolContentItem(it provider.ToolResultContent, name string) (any, string, error) {
	po := it.ProviderOptions.Get(name)
	bp := oGet(po, "promptCacheBreakpoint")
	switch it.Type {
	case "text":
		return withBreakpoint(jsjson.Obj("type", "input_text", "text", it.Text), bp), "", nil
	case "file":
		top := providerutils.TopLevelMediaType(it.MediaType)
		detail := oVal(po, "imageDetail")
		switch it.Data.Type {
		case "data":
			mt, err := providerutils.ResolveFullMediaType(provider.Part{Type: provider.PartFile, MediaType: it.MediaType, Data: it.Data})
			if err != nil {
				return nil, "", err
			}
			if top == "image" {
				return withBreakpoint(jsjson.Obj("type", "input_image", "image_url", "data:"+mt+";base64,"+it.Data.Data, "detail", detail), bp), "", nil
			}
			filename := it.Filename
			if filename == "" {
				filename = "data"
			}
			return withBreakpoint(jsjson.Obj("type", "input_file", "filename", filename, "file_data", "data:"+mt+";base64,"+it.Data.Data), bp), "", nil
		case "url":
			if top == "image" {
				return withBreakpoint(jsjson.Obj("type", "input_image", "image_url", chatURLString(it.Data.URL), "detail", detail), bp), "", nil
			}
			return withBreakpoint(jsjson.Obj("type", "input_file", "file_url", chatURLString(it.Data.URL)), bp), "", nil
		}
		return nil, "unsupported tool content part type: file with data type: " + it.Data.Type, nil
	}
	return nil, "unsupported tool content part type: " + it.Type, nil
}

var (
	zToolSearchInput      = zObj(zF("arguments", zAnything()), zF("call_id", zStr().nullish()))
	zToolSearchToolOutput = zObj(zF("tools", zArr(zRec(zAnything()))))
)

// parseToolSearchInput validates a tool_search tool-call input
// (toolSearchInputSchema); a string input is parsed as JSON first.
func parseToolSearchInput(in any) (*jsjson.Object, error) {
	value := in
	if s, ok := in.(string); ok {
		v, err := jsjson.DecodeString(s)
		if err != nil {
			return nil, &provider.JSONParseError{Text: s, Cause: err}
		}
		value = v
	} else if value == nil {
		value = jsjson.Undefined
	}
	v, ok := zParse(zToolSearchInput, value, !jsjson.IsUndefined(value))
	if !ok {
		return nil, &provider.TypeValidationError{Value: value, Cause: errors.New("Invalid input")}
	}
	return v.(*jsjson.Object), nil
}

// parseToolSearchOutput validates a tool_search result (toolSearchOutputSchema)
// and returns its tools.
func parseToolSearchOutput(value any) (any, error) {
	v, ok := zParse(zToolSearchToolOutput, value, true)
	if !ok {
		return nil, &provider.TypeValidationError{Value: value, Cause: errors.New("Invalid input")}
	}
	return oGet(v.(*jsjson.Object), "tools"), nil
}
