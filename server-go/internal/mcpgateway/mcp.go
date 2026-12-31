package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (s *Service) serveMCP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache, no-transform")
			w.Header().Set("X-Accel-Buffering", "no")
			w.Header().Set("Connection", "keep-alive")
			if sid := strings.TrimSpace(r.Header.Get("Mcp-Session-Id")); sid != "" {
				w.Header().Set("Mcp-Session-Id", sid)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, ": alma-mcp-gateway stream ready\n\n")
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			// Keep the SSE stream warm on real network listeners (15s heartbeats avoid
			// proxy buffering and Cloudflare 100s 524 idle drops). Synthetic
			// httptest requests carry no LocalAddrContextKey and return immediately.
			if r.Context().Value(http.LocalAddrContextKey) != nil {
				if fl, ok := w.(http.Flusher); ok {
					ticker := time.NewTicker(15 * time.Second)
					defer ticker.Stop()
					for {
						select {
						case <-r.Context().Done():
							return
						case <-ticker.C:
							_, _ = io.WriteString(w, ": keepalive\n\n")
							fl.Flush()
						}
					}
				}
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"name":      "alma-mcp-gateway",
			"version":   s.serviceVersion(),
			"transport": "streamable-http",
			"toolCount": len(ToolCatalog()),
		})
	case http.MethodDelete:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case http.MethodPost:
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, rpcError(nil, -32700, "Failed to read request body"))
			return
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			writeJSON(w, http.StatusBadRequest, rpcError(nil, -32700, "Empty JSON-RPC body"))
			return
		}
		sessID := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
		if sessID == "" {
			if hx, err := randomHex(12); err == nil {
				sessID = "alma-mcp-" + hx
			}
		}
		if sessID != "" {
			w.Header().Set("Mcp-Session-Id", sessID)
		}

		if trimmed[0] == '[' {
			var batch []rpcRequest
			if err := json.Unmarshal(trimmed, &batch); err != nil || len(batch) == 0 {
				writeJSON(w, http.StatusBadRequest, rpcError(nil, -32700, "Invalid JSON-RPC batch"))
				return
			}
			resps := make([]map[string]any, 0, len(batch))
			for _, item := range batch {
				if resp := s.handleRPC(r.Context(), item); resp != nil {
					resps = append(resps, resp)
				}
			}
			if len(resps) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			writeJSON(w, http.StatusOK, resps)
			return
		}

		var single rpcRequest
		if err := json.Unmarshal(trimmed, &single); err != nil {
			writeJSON(w, http.StatusBadRequest, rpcError(nil, -32700, "Parse error"))
			return
		}
		resp := s.handleRPC(r.Context(), single)
		if resp == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
	}
}

func rpcResult(id json.RawMessage, res any) map[string]any {
	var parsedID any
	_ = json.Unmarshal(id, &parsedID)
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      parsedID,
		"result":  res,
	}
}

func rpcError(id json.RawMessage, code int, msg string) map[string]any {
	var parsedID any
	if len(id) > 0 {
		_ = json.Unmarshal(id, &parsedID)
	}
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      parsedID,
		"error":   map[string]any{"code": code, "message": msg},
	}
}

func (s *Service) serviceVersion() string {
	if strings.TrimSpace(s.Version) != "" {
		return s.Version
	}
	return "0.4.3170"
}

func (s *Service) gatewayInstructions() string {
	cfg := s.Config()
	name := cfg.ConnectorName
	if name == "" {
		name = DefaultConnectorName
	}
	return fmt.Sprintf("Alma MCP Gateway (@%s): inspect and drive both local and paired remote Herdr CLI computers (use herdr_computers to list paired computers and pass their 16-hex ID or label via the computer parameter on herdr_workspaces, herdr_chats, herdr_read, herdr_dispatch, and herdr_send; omit computer or use local for this computer), read terminal transcripts, dispatch tasks, and read or manage Alma chat threads and task boards.", name)
}

func (s *Service) handleRPC(ctx context.Context, req rpcRequest) map[string]any {
	isNotification := len(bytes.TrimSpace(req.ID)) == 0
	if strings.HasPrefix(req.Method, "notifications/") || isNotification {
		return nil
	}
	switch req.Method {
	case "initialize":
		proto := "2025-06-18"
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) == nil {
			switch p.ProtocolVersion {
			case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28":
				proto = p.ProtocolVersion
			}
		}
		return rpcResult(req.ID, map[string]any{
			"protocolVersion": proto,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "alma-mcp-gateway",
				"version": s.serviceVersion(),
			},
			"instructions": s.gatewayInstructions(),
		})
	case "server/discover":
		return rpcResult(req.ID, map[string]any{
			"supportedVersions": []string{"2026-07-28", "2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"},
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "alma-mcp-gateway",
				"version": s.serviceVersion(),
			},
			"instructions": s.gatewayInstructions(),
		})
	case "ping":
		s.recordEvent("mcp.rpc", "allow", req.Method)
		return rpcResult(req.ID, map[string]any{})
	case "tools/list":
		s.recordEvent("mcp.rpc", "allow", req.Method)
		return rpcResult(req.ID, map[string]any{
			"tools": ToolCatalog(),
		})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || strings.TrimSpace(p.Name) == "" {
			return rpcError(req.ID, -32602, "Invalid params: tool name is required")
		}
		toolName := strings.TrimSpace(p.Name)
		text, isErr := s.callTool(ctx, toolName, p.Arguments)
		if isErr {
			s.recordEvent("mcp.rpc", "deny", "tools/call:"+toolName)
		} else {
			s.recordEvent("mcp.rpc", "allow", "tools/call:"+toolName)
		}
		return rpcResult(req.ID, map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": text},
			},
			"isError": isErr,
			"_meta":   exactMeta(),
		})
	default:
		return rpcError(req.ID, -32601, "Method not found: "+req.Method)
	}
}
