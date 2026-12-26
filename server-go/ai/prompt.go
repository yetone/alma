package ai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
	"github.com/yetone/alma/server-go/ai/providerutils"
)

// Instructions is the instructions/system option: either a plain string or a
// list of system messages (each may carry providerOptions, e.g. cache
// control). A nil *Instructions is undefined.
type Instructions struct {
	Text     string
	Messages []ModelMessage // non-nil selects the array form
}

// InstructionsText returns string instructions.
func InstructionsText(s string) *Instructions { return &Instructions{Text: s} }

// InstructionsMessages returns array-form instructions.
func InstructionsMessages(msgs ...ModelMessage) *Instructions {
	if msgs == nil {
		msgs = []ModelMessage{}
	}
	return &Instructions{Messages: msgs}
}

// PromptOptions is the Prompt part of generateText/streamText options.
type PromptOptions struct {
	Instructions *Instructions
	System       *Instructions // deprecated alias of Instructions
	// Prompt is a plain user prompt (string form). PromptMessages is the
	// array form of `prompt`.
	Prompt         *string
	PromptMessages []ModelMessage
	Messages       []ModelMessage
	// AllowSystemInMessages permits system messages inside Messages.
	AllowSystemInMessages bool
}

// StandardizedPrompt is the result of StandardizePrompt.
type StandardizedPrompt struct {
	Instructions *Instructions
	Messages     []ModelMessage
}

// StandardizePrompt mirrors standardizePrompt.
func StandardizePrompt(p PromptOptions) (StandardizedPrompt, error) {
	instructions := p.Instructions
	if instructions == nil {
		instructions = p.System
	}
	hasPrompt := p.Prompt != nil || p.PromptMessages != nil
	if !hasPrompt && p.Messages == nil {
		return StandardizedPrompt{}, provider.InvalidPromptError("prompt or messages must be defined", nil)
	}
	if hasPrompt && p.Messages != nil {
		return StandardizedPrompt{}, provider.InvalidPromptError("prompt and messages cannot be defined at the same time", nil)
	}
	if instructions != nil && instructions.Messages != nil {
		for _, m := range instructions.Messages {
			if m.Role != "system" {
				return StandardizedPrompt{}, provider.InvalidPromptError("instructions must be a string, SystemModelMessage, or array of SystemModelMessage", nil)
			}
		}
	}
	messages := p.Messages
	if p.Prompt != nil {
		messages = []ModelMessage{UserMessage(*p.Prompt)}
	} else if p.PromptMessages != nil {
		messages = p.PromptMessages
	}
	if len(messages) == 0 {
		return StandardizedPrompt{}, provider.InvalidPromptError("messages must not be empty", nil)
	}
	if !p.AllowSystemInMessages {
		for _, m := range messages {
			if m.Role == "system" {
				return StandardizedPrompt{}, provider.InvalidPromptError("System messages are not allowed in the prompt or messages fields. Use the instructions option instead.", nil)
			}
		}
	}
	for _, m := range messages {
		switch m.Role {
		case "system", "user", "assistant":
		case "tool":
			if m.Parts == nil {
				return StandardizedPrompt{}, provider.InvalidPromptError("The messages do not match the ModelMessage[] schema.", nil)
			}
		default:
			return StandardizedPrompt{}, provider.InvalidPromptError("The messages do not match the ModelMessage[] schema.", nil)
		}
	}
	return StandardizedPrompt{Instructions: instructions, Messages: messages}, nil
}

// DownloadRequest is one planned download.
type DownloadRequest struct {
	URL                   string
	IsURLSupportedByModel bool
}

// DownloadedFile is one downloaded asset.
type DownloadedFile struct {
	Data      []byte
	MediaType string
}

// DownloadFunc mirrors DownloadFunction: one result per request, nil = keep
// the URL.
type DownloadFunc func(ctx context.Context, reqs []DownloadRequest) ([]*DownloadedFile, error)

// DefaultDownload mirrors createDefaultDownloadFunction().
func DefaultDownload(ctx context.Context, reqs []DownloadRequest) ([]*DownloadedFile, error) {
	out := make([]*DownloadedFile, len(reqs))
	for i, r := range reqs {
		if r.IsURLSupportedByModel {
			continue
		}
		f, err := Download(ctx, r.URL)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

// Download mirrors util/download: GET the URL, DownloadError unless ok.
func Download(ctx context.Context, rawURL string) (*DownloadedFile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, downloadError(rawURL, 0, "", err)
	}
	req.Header.Set("User-Agent", "ai-sdk/"+Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, downloadError(rawURL, 0, "", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, downloadError(rawURL, resp.StatusCode, resp.Status, nil)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, downloadError(rawURL, 0, "", err)
	}
	mt := resp.Header.Get("Content-Type")
	return &DownloadedFile{Data: b, MediaType: mt}, nil
}

// Version is the ai package version this port follows.
const Version = "7.0.30"

func downloadError(u string, status int, statusText string, cause error) error {
	var msg string
	if cause == nil {
		text := statusText
		if i := strings.IndexByte(text, ' '); i >= 0 {
			text = text[i+1:]
		}
		msg = fmt.Sprintf("Failed to download %s: %d %s", u, status, text)
	} else {
		msg = fmt.Sprintf("Failed to download %s: %s", u, cause.Error())
	}
	return &SDKError{ErrName: "AI_DownloadError", Message: msg, Cause: cause}
}

// fileConv is the result of convertToLanguageModelV4FilePart.
type fileConv struct {
	data      provider.FileData
	mediaType string // "" = undefined
}

var urlSchemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]*:`)

func convertURLToFileData(u string) (fileConv, error) {
	if strings.HasPrefix(strings.ToLower(u), "data:") {
		mt, b64, ok := splitDataURL(u)
		if !ok {
			return fileConv{}, InvalidDataContentError(u, "Invalid data URL format in content "+u)
		}
		return fileConv{data: provider.DataFromBase64(b64), mediaType: mt}, nil
	}
	return fileConv{data: provider.DataFromURL(u)}, nil
}

// splitDataURL mirrors splitDataUrl.
func splitDataURL(u string) (mediaType, b64 string, ok bool) {
	header, content, found := strings.Cut(u, ",")
	if !found {
		return "", "", false
	}
	if i := strings.IndexByte(content, ','); i >= 0 {
		content = content[:i]
	}
	semi := header
	if i := strings.IndexByte(semi, ';'); i >= 0 {
		semi = semi[:i]
	}
	parts := strings.Split(semi, ":")
	if len(parts) < 2 {
		return "", "", false
	}
	return parts[1], content, true
}

// convertFilePartData mirrors convertToLanguageModelV4FilePart.
func convertFilePartData(content any) (fileConv, error) {
	switch d := content.(type) {
	case provider.FileData:
		switch d.Type {
		case "data":
			if strings.HasPrefix(d.Data, "data:") {
				return fileConv{}, InvalidDataContentError(d.Data, `Data URLs are not valid inline data. Pass them as { type: "url", url } instead.`)
			}
			return fileConv{data: d}, nil
		case "url":
			return convertURLToFileData(d.URL)
		case "reference", "text":
			return fileConv{data: d}, nil
		}
		return fileConv{data: d}, nil
	case *provider.FileData:
		if d == nil {
			return fileConv{}, InvalidDataContentError(content, "")
		}
		return convertFilePartData(*d)
	case *url.URL:
		return convertURLToFileData(d.String())
	case string:
		if urlSchemeRe.MatchString(d) {
			if fc, err := convertURLToFileData(d); err == nil {
				return fc, nil
			}
		}
		return fileConv{data: provider.DataFromBase64(d)}, nil
	case map[string]string:
		return fileConv{data: provider.FileData{Type: "reference", Reference: d}}, nil
	case []byte:
		return fileConv{data: provider.DataFromBytes(d)}, nil
	}
	return fileConv{}, InvalidDataContentError(content, "")
}

type downloadedAssets map[string]*DownloadedFile

func downloadAssets(ctx context.Context, messages []ModelMessage, download DownloadFunc, supported map[string][]*regexp.Regexp) (downloadedAssets, error) {
	type planned struct {
		mediaType string
		data      any
	}
	var files []planned
	collectOutput := func(out *provider.ToolResultOutput) {
		if out == nil || out.Type != "content" {
			return
		}
		for _, c := range out.Content {
			if c.Type == "file" {
				files = append(files, planned{c.MediaType, c.Data})
			}
		}
	}
	for _, m := range messages {
		if m.Role == "user" && m.Parts != nil {
			for _, p := range m.Parts {
				switch p.Type {
				case "image":
					mt := p.MediaType
					if mt == "" {
						mt = "image"
					}
					files = append(files, planned{mt, p.Data})
				case "file":
					files = append(files, planned{p.MediaType, p.Data})
				}
			}
		}
		if m.Role == "tool" || (m.Role == "assistant" && m.Parts != nil) {
			for _, p := range m.Parts {
				if p.Type == "tool-result" {
					collectOutput(p.Output)
				}
			}
		}
	}
	var reqs []DownloadRequest
	for _, f := range files {
		fc, err := convertFilePartData(f.data)
		if err != nil {
			return nil, err
		}
		if fc.data.Type != "url" {
			continue
		}
		reqs = append(reqs, DownloadRequest{
			URL:                   fc.data.URL,
			IsURLSupportedByModel: f.mediaType != "" && providerutils.IsURLSupported(f.mediaType, fc.data.URL, supported),
		})
	}
	if download == nil {
		download = DefaultDownload
	}
	res, err := download(ctx, reqs)
	if err != nil {
		return nil, err
	}
	out := downloadedAssets{}
	for i, f := range res {
		if f != nil && i < len(reqs) {
			out[reqs[i].URL] = f
		}
	}
	return out, nil
}

func convertFileToProviderPart(data any, partMediaType, filename string, po provider.ProviderOptions, assets downloadedAssets) (provider.Part, error) {
	fc, err := convertFilePartData(data)
	if err != nil {
		return provider.Part{}, err
	}
	mediaType := fc.mediaType
	if mediaType == "" {
		mediaType = partMediaType
	}
	fd := fc.data
	if fd.Type == "url" {
		if f := assets[fd.URL]; f != nil {
			fd = provider.DataFromBytes(f.Data)
			if f.MediaType != "" && (mediaType == "" || !providerutils.IsFullMediaType(mediaType)) {
				mediaType = f.MediaType
			}
		}
	}
	if fd.Type == "data" {
		if im := providerutils.DetectMediaTypeBase64(fd.Data, "image"); im != "" {
			mediaType = im
		}
	}
	if mediaType == "" {
		return provider.Part{}, fmt.Errorf("Media type is missing for file part")
	}
	return provider.Part{Type: "file", MediaType: mediaType, Filename: filename, Data: fd, ProviderOptions: po}, nil
}

var urlExtensionToMediaType = map[string]string{
	"jpg": "image/jpeg", "jpeg": "image/jpeg", "png": "image/png", "gif": "image/gif", "webp": "image/webp",
	"svg": "image/svg+xml", "avif": "image/avif", "heic": "image/heic", "bmp": "image/bmp", "tiff": "image/tiff",
	"tif": "image/tiff", "pdf": "application/pdf", "mp4": "video/mp4", "webm": "video/webm", "mp3": "audio/mpeg",
	"wav": "audio/wav", "ogg": "audio/ogg",
}

func mediaTypeFromURL(u string) string {
	if pu, err := url.Parse(u); err == nil && pu.Scheme != "" {
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(pu.Path), "."))
		if mt, ok := urlExtensionToMediaType[ext]; ok {
			return mt
		}
	}
	return "application/octet-stream"
}

// mapToolResultOutput mirrors mapToolResultOutput (the legacy file-id /
// file-reference variants are not representable and pass through).
func mapToolResultOutput(out *provider.ToolResultOutput, assets downloadedAssets) (*provider.ToolResultOutput, error) {
	if out == nil || out.Type != "content" {
		return out, nil
	}
	res := *out
	res.Content = make([]provider.ToolResultContent, 0, len(out.Content))
	for _, item := range out.Content {
		switch item.Type {
		case "file":
			p, err := convertFileToProviderPart(item.Data, item.MediaType, item.Filename, item.ProviderOptions, assets)
			if err != nil {
				return nil, err
			}
			res.Content = append(res.Content, provider.ToolResultContent{Type: "file", Data: p.Data, MediaType: p.MediaType, Filename: p.Filename, ProviderOptions: p.ProviderOptions, Order: provider.OrderConverted})
		case "file-data", "image-data":
			fd := item.Data
			if fd.Type == "url" { // a bare string parsed as URL
				fd = provider.DataFromBase64(fd.URL)
			}
			fd.Type = "data"
			c := provider.ToolResultContent{Type: "file", Data: fd, MediaType: item.MediaType, ProviderOptions: item.ProviderOptions}
			if item.Type == "file-data" {
				c.Filename = item.Filename
				c.Order = provider.OrderFileData
			}
			res.Content = append(res.Content, c)
		case "file-url":
			mt := item.MediaType
			if mt == "" {
				mt = mediaTypeFromURL(item.URL)
			}
			res.Content = append(res.Content, provider.ToolResultContent{Type: "file", Data: provider.DataFromURL(item.URL), MediaType: mt, ProviderOptions: item.ProviderOptions})
		case "image-url":
			res.Content = append(res.Content, provider.ToolResultContent{Type: "file", Data: provider.DataFromURL(item.URL), MediaType: "image", ProviderOptions: item.ProviderOptions})
		default:
			res.Content = append(res.Content, item)
		}
	}
	return &res, nil
}

func convertMessage(m ModelMessage, assets downloadedAssets) (provider.Message, error) {
	switch m.Role {
	case "system":
		return provider.Message{Role: "system", System: m.Content, ProviderOptions: m.ProviderOptions}, nil
	case "user":
		if m.Parts == nil {
			return provider.Message{Role: "user", Content: []provider.Part{{Type: "text", Text: m.Content}}, ProviderOptions: m.ProviderOptions}, nil
		}
		content := []provider.Part{}
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				if p.Text == "" {
					continue
				}
				content = append(content, provider.Part{Type: "text", Text: p.Text, ProviderOptions: p.ProviderOptions})
			case "image", "file":
				mt := p.MediaType
				if p.Type == "image" && mt == "" {
					mt = "image"
				}
				fn := p.Filename
				if p.Type == "image" {
					fn = ""
				}
				fp, err := convertFileToProviderPart(p.Data, mt, fn, p.ProviderOptions, assets)
				if err != nil {
					return provider.Message{}, err
				}
				content = append(content, fp)
			}
		}
		return provider.Message{Role: "user", Content: content, ProviderOptions: m.ProviderOptions}, nil
	case "assistant":
		if m.Parts == nil {
			return provider.Message{Role: "assistant", Content: []provider.Part{{Type: "text", Text: m.Content}}, ProviderOptions: m.ProviderOptions}, nil
		}
		content := []provider.Part{}
		for _, p := range m.Parts {
			if p.Type == "text" && p.Text == "" && p.ProviderOptions == nil {
				continue
			}
			po := p.ProviderOptions
			switch p.Type {
			case "custom":
				content = append(content, provider.Part{Type: "custom", Kind: p.Kind, ProviderOptions: po})
			case "file", "reasoning-file":
				fc, err := convertFilePartData(p.Data)
				if err != nil {
					return provider.Message{}, err
				}
				if p.Type == "reasoning-file" && fc.data.Type != "data" && fc.data.Type != "url" {
					return provider.Message{}, fmt.Errorf("Unsupported reasoning-file data type: %s", fc.data.Type)
				}
				mt := fc.mediaType
				if mt == "" {
					mt = p.MediaType
				}
				fn := p.Filename
				if p.Type == "reasoning-file" {
					fn = ""
				}
				content = append(content, provider.Part{Type: p.Type, Data: fc.data, Filename: fn, MediaType: mt, ProviderOptions: po})
			case "reasoning", "text":
				content = append(content, provider.Part{Type: p.Type, Text: p.Text, ProviderOptions: po})
			case "tool-call":
				content = append(content, provider.Part{Type: "tool-call", ToolCallID: p.ToolCallID, ToolName: p.ToolName, Input: p.Input, RawInput: p.RawInput, ProviderExecuted: p.ProviderExecuted, ProviderOptions: po})
			case "tool-result":
				out, err := mapToolResultOutput(p.Output, assets)
				if err != nil {
					return provider.Message{}, err
				}
				content = append(content, provider.Part{Type: "tool-result", ToolCallID: p.ToolCallID, ToolName: p.ToolName, Output: out, ProviderOptions: po})
			}
		}
		return provider.Message{Role: "assistant", Content: content, ProviderOptions: m.ProviderOptions}, nil
	case "tool":
		content := []provider.Part{}
		for _, p := range m.Parts {
			switch p.Type {
			case "tool-result":
				out, err := mapToolResultOutput(p.Output, assets)
				if err != nil {
					return provider.Message{}, err
				}
				content = append(content, provider.Part{Type: "tool-result", ToolCallID: p.ToolCallID, ToolName: p.ToolName, Output: out, ProviderOptions: p.ProviderOptions})
			case "tool-approval-response":
				if !provider.IsTrue(p.ProviderExecuted) {
					continue
				}
				content = append(content, provider.Part{Type: "tool-approval-response", ApprovalID: p.ApprovalID, Approved: p.Approved, Reason: p.Reason})
			}
		}
		return provider.Message{Role: "tool", Content: content, ProviderOptions: m.ProviderOptions}, nil
	}
	return provider.Message{}, &SDKError{ErrName: "AI_InvalidMessageRoleError", Message: `Invalid message role: '` + m.Role + `'. Must be one of: "system", "user", "assistant", "tool".`}
}

// ConvertToLanguageModelPrompt mirrors convertToLanguageModelPrompt.
func ConvertToLanguageModelPrompt(ctx context.Context, prompt StandardizedPrompt, supportedURLs map[string][]*regexp.Regexp, download DownloadFunc) (provider.Prompt, error) {
	assets, err := downloadAssets(ctx, prompt.Messages, download, supportedURLs)
	if err != nil {
		return nil, err
	}
	approvalToCall := map[string]string{}
	for _, m := range prompt.Messages {
		if m.Role == "assistant" {
			for _, p := range m.Parts {
				if p.Type == "tool-approval-request" {
					approvalToCall[p.ApprovalID] = p.ToolCallID
				}
			}
		}
	}
	approved := map[string]bool{}
	var approvedOrder []string
	for _, m := range prompt.Messages {
		if m.Role == "tool" {
			for _, p := range m.Parts {
				if p.Type == "tool-approval-response" {
					if id := approvalToCall[p.ApprovalID]; id != "" && !approved[id] {
						approved[id] = true
						approvedOrder = append(approvedOrder, id)
					}
				}
			}
		}
	}
	var messages []provider.Message
	if in := prompt.Instructions; in != nil {
		if in.Messages == nil {
			messages = append(messages, provider.Message{Role: "system", System: in.Text})
		} else {
			for _, m := range in.Messages {
				messages = append(messages, provider.Message{Role: "system", System: m.Content, ProviderOptions: m.ProviderOptions})
			}
		}
	}
	for _, m := range prompt.Messages {
		cm, err := convertMessage(m, assets)
		if err != nil {
			return nil, err
		}
		messages = append(messages, cm)
	}
	var combined []provider.Message
	for _, m := range messages {
		if m.Role == "tool" && len(combined) > 0 && combined[len(combined)-1].Role == "tool" {
			last := &combined[len(combined)-1]
			last.Content = append(last.Content, m.Content...)
			continue
		}
		combined = append(combined, m)
	}
	// ordered set of pending tool call ids
	var pending []string
	del := func(id string) {
		for i, x := range pending {
			if x == id {
				pending = append(pending[:i], pending[i+1:]...)
				return
			}
		}
	}
	add := func(id string) {
		for _, x := range pending {
			if x == id {
				return
			}
		}
		pending = append(pending, id)
	}
	for _, m := range combined {
		switch m.Role {
		case "assistant":
			for _, c := range m.Content {
				if c.Type == "tool-call" && !provider.IsTrue(c.ProviderExecuted) {
					add(c.ToolCallID)
				}
			}
		case "tool":
			for _, c := range m.Content {
				if c.Type == "tool-result" {
					del(c.ToolCallID)
				}
			}
		case "user", "system":
			for _, id := range approvedOrder {
				del(id)
			}
			if len(pending) > 0 {
				return nil, &MissingToolResultsError{ToolCallIDs: pending}
			}
		}
	}
	for _, id := range approvedOrder {
		del(id)
	}
	if len(pending) > 0 {
		return nil, &MissingToolResultsError{ToolCallIDs: pending}
	}
	out := provider.Prompt{}
	for _, m := range combined {
		if m.Role == "tool" && len(m.Content) == 0 {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// mergeObjects mirrors util/merge-objects for provider options.
func mergeProviderOptions(base, overrides provider.ProviderOptions) provider.ProviderOptions {
	if base == nil && overrides == nil {
		return nil
	}
	if base == nil {
		return overrides
	}
	if overrides == nil {
		return base
	}
	out := provider.ProviderOptions{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overrides {
		if b, ok := out[k]; ok && b != nil && v != nil {
			out[k] = mergeObjects(b, v)
		} else {
			out[k] = v
		}
	}
	return out
}

// mergeObjects deep-merges two JS objects (util/merge-objects).
func mergeObjects(base, overrides *jsjson.Object) *jsjson.Object {
	if base == nil {
		return overrides
	}
	if overrides == nil {
		return base
	}
	res := base.Clone()
	for _, k := range overrides.Keys() {
		if k == "__proto__" || k == "constructor" || k == "prototype" {
			continue
		}
		ov, _ := overrides.Get(k)
		if jsjson.IsUndefined(ov) {
			continue
		}
		bv, _ := res.Get(k)
		bo, bok := bv.(*jsjson.Object)
		oo, ook := ov.(*jsjson.Object)
		if bok && ook && bo != nil && oo != nil {
			res.Set(k, mergeObjects(bo, oo))
		} else {
			res.Set(k, ov)
		}
	}
	return res
}
