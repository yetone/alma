package server

// An agent whose turn is over needs the browser no longer: its tabs are let
// go at once, and Chrome's debugging bar goes with them (chromerelay.Done).

import (
	"encoding/json"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// turnOver is the chat whose turn a frame ends. A reset says what is known
// of a chat, not that its turn ended.
func turnOver(frame []byte) string {
	typ := frameTypeOf(frame)
	switch typ {
	case "generation_completed", "generation_error", "thread_generating":
	default:
		return ""
	}
	var f struct {
		Data struct {
			ID           string `json:"id"`
			ThreadID     string `json:"threadId"`
			IsGenerating *bool  `json:"isGenerating"`
			Reason       string `json:"reason"`
		} `json:"data"`
	}
	if json.Unmarshal(frame, &f) != nil {
		return ""
	}
	if typ != "thread_generating" {
		return f.Data.ThreadID
	}
	if f.Data.IsGenerating == nil || *f.Data.IsGenerating || f.Data.Reason == "reset" {
		return ""
	}
	return f.Data.ID
}

func (s *Server) chromeTurnOver(frame []byte) {
	if s.Chrome == nil {
		return
	}
	if id := turnOver(frame); id != "" {
		s.Chrome.Done(id)
	}
}

// paneOver is the pane whose agent a status message of herdr's says came to
// rest. One that asks the user something goes on after the answer.
func paneOver(msg *jsonx.Object) string {
	if msg.Val("type") != "status" {
		return ""
	}
	change, ok := jsonx.AsObject(msg.Val("change"))
	if !ok {
		return ""
	}
	if to := change.Val("to"); to != "idle" && to != "done" {
		return ""
	}
	pane, _ := change.Val("pane_id").(string)
	return pane
}

func (s *Server) chromePaneOver(msg *jsonx.Object) {
	if s.Chrome == nil {
		return
	}
	if pane := paneOver(msg); pane != "" {
		s.Chrome.Done("herdr:" + pane)
	}
}
