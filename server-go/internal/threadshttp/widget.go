package threadshttp

// POST /api/threads/:threadId/widget — standalone widget when idle (aligned
// with /notify), and inline part splicing when the thread is generating
// (aligned with send-photo's pendingMessagePartInjections / s.InjectParts
// path so ACP agents and direct-model Bash calls can emit cards mid-turn in
// order without racing on activePath).

import (
	"net/http"
	"strings"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/dbrow"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

// GroupWidget is the thread widget route's kill-switch name.
const GroupWidget = "threads-widget"

const (
	widgetMaxTitleLength       = 200
	widgetMaxDescriptionLength = 2000
	widgetMaxHTMLBytes         = 1024 * 1024
)

func registerWidget(r *router.Registry, s *Service) {
	r.Handle(http.MethodPost, "/api/threads/:threadId/widget", GroupWidget, true, s.widget)
}

type widgetOK struct {
	OK        bool   `json:"ok"`
	MessageID string `json:"messageId"`
	Injected  bool   `json:"injected,omitempty"`
}

type widgetParsed struct {
	title       string
	description string
	html        string
	messageID   string
	toolCallID  string
}

func parseWidgetInput(in *jsonx.Object) (widgetParsed, string) {
	var out widgetParsed
	rawTitle, ok := in.Val("title").(string)
	if !ok {
		return out, "title required"
	}
	out.title = jsonx.TrimJS(rawTitle)
	if out.title == "" {
		return out, "title required"
	}
	if len(utf16.Encode([]rune(out.title))) > widgetMaxTitleLength {
		return out, "title must be at most 200 characters"
	}

	if rawDesc, exists := in.Get("description"); exists && rawDesc != nil {
		s, ok := rawDesc.(string)
		if !ok {
			return out, "description must be a string"
		}
		trimmed := jsonx.TrimJS(s)
		if len(utf16.Encode([]rune(trimmed))) > widgetMaxDescriptionLength {
			return out, "description must be at most 2000 characters"
		}
		out.description = trimmed
	}

	rawHTML, ok := in.Val("html").(string)
	if !ok {
		return out, "html required"
	}
	out.html = jsonx.TrimJS(rawHTML)
	if out.html == "" {
		return out, "html required"
	}
	if len(out.html) > widgetMaxHTMLBytes {
		return out, "html must be at most 1048576 bytes"
	}

	if rawMsgID, exists := in.Get("messageId"); exists && rawMsgID != nil {
		s, ok := rawMsgID.(string)
		if !ok {
			return out, "Invalid messageId"
		}
		trimmed := jsonx.TrimJS(s)
		if trimmed == "" {
			return out, "Invalid messageId"
		}
		out.messageID = trimmed
	}

	if rawTCID, exists := in.Get("toolCallId"); exists && rawTCID != nil {
		s, ok := rawTCID.(string)
		if !ok {
			return out, "toolCallId must be a string"
		}
		out.toolCallID = jsonx.TrimJS(s)
	}

	return out, ""
}

func buildWidgetPart(p widgetParsed) *jsonx.Object {
	input := jsonx.NewObject()
	input.Set("title", p.title)
	if p.description != "" {
		input.Set("description", p.description)
	}
	input.Set("html", p.html)
	output := jsonx.NewObject()
	output.Set("rendered", true)
	part := jsonx.NewObject()
	part.Set("type", "tool-widgetRenderer")
	part.Set("toolCallId", "widget_"+dbrow.NewID())
	part.Set("state", "output-available")
	part.Set("input", input)
	part.Set("output", output)
	return part
}

func (s *Service) injectLiveWidget(w http.ResponseWriter, r *http.Request, threadID, storage string, p widgetParsed) (bool, error) {
	if p.messageID != "" && p.messageID != storage {
		httpx.Error(w, r, http.StatusConflict, "Widget turn is no longer active")
		return true, nil
	}
	entry := jsonx.NewObject()
	if p.toolCallID != "" {
		entry.Set("afterToolCallId", p.toolCallID)
	} else {
		entry.Set("afterToolCallId", nil)
	}
	entry.Set("part", buildWidgetPart(p))
	if !s.InjectParts(threadID, storage, jsonx.Marshal([]any{entry})) {
		return false, nil
	}
	httpx.JSON(w, r, http.StatusOK, widgetOK{OK: true, MessageID: storage, Injected: true})
	return true, nil
}

func (s *Service) delegateWidget(w http.ResponseWriter, r *http.Request, threadID string, in *jsonx.Object, goBusy bool) error {
	if s.Node == nil {
		return httpx.ErrDefer
	}
	out, err := s.threadsRT(r.Context(), "widget", "threadId", threadID, "body", in, "goBusy", goBusy)
	if err != nil || !relay(w, r, out) {
		if err != nil && strings.Contains(err.Error(), "context canceled") {
			return err
		}
		httpx.Error(w, r, http.StatusInternalServerError, "Widget failed")
	}
	return nil
}

func (s *Service) handleBusyWidget(w http.ResponseWriter, r *http.Request, threadID string, in *jsonx.Object, p widgetParsed) error {
	if s.NodeLessTurn != nil && s.InjectParts != nil {
		if storage, ok := s.NodeLessTurn(threadID); ok && storage != "" {
			if handled, err := s.injectLiveWidget(w, r, threadID, storage, p); handled {
				return err
			}
			// Turn ended right between NodeLessTurn and InjectParts; fall through to Node or conflict.
		}
	}
	if s.LocalGen != nil && s.LocalGen(threadID) {
		if p.messageID != "" {
			httpx.Error(w, r, http.StatusConflict, "Widget turn is no longer active")
		} else {
			httpx.Error(w, r, http.StatusConflict, "Assistant message is not ready for delivery")
		}
		return nil
	}
	return s.delegateWidget(w, r, threadID, in, true)
}

func (s *Service) widget(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	threadID := router.Param(r, "threadId")
	in, ok := jsonBody(r, body, over)
	if !ok {
		return httpx.ErrDefer
	}
	p, errMsg := parseWidgetInput(in)
	if errMsg != "" {
		httpx.Error(w, r, http.StatusBadRequest, errMsg)
		return nil
	}
	found, err := s.threadFound(r.Context(), threadID)
	if err != nil {
		return httpx.ErrDefer
	}
	if !found {
		httpx.Error(w, r, http.StatusNotFound, "Thread not found")
		return nil
	}
	// Live Node-less Go turn: splice inline right after toolCallId (or at the tail).
	if s.NodeLessTurn != nil && s.InjectParts != nil {
		if storage, ok := s.NodeLessTurn(threadID); ok && storage != "" {
			if handled, err := s.injectLiveWidget(w, r, threadID, storage, p); handled {
				return err
			}
		}
	}
	if s.Busy != nil && s.Busy(threadID) {
		return s.handleBusyWidget(w, r, threadID, in, p)
	}
	if s.BeginWrite != nil {
		end, ok := s.BeginWrite(threadID)
		if !ok {
			return s.handleBusyWidget(w, r, threadID, in, p)
		}
		defer end()
		if id, done := s.appendRow(r.Context(), threadID, []any{buildWidgetPart(p)}, nil, "widget"); done {
			httpx.JSON(w, r, http.StatusOK, widgetOK{OK: true, MessageID: id})
			return nil
		}
	}
	return s.delegateWidget(w, r, threadID, in, false)
}
