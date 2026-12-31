package devices

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

func Register(reg *router.Registry, h *Hub) {
	reg.Handle(http.MethodGet, "/api/devices", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		acc := h.accountIDFrom(r)
		devs, err := h.ListDevicesForAccount(acc)
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		logs, _ := h.ListLogsForAccount(acc, "", defaultLogLimit)
		httpx.JSON(w, r, http.StatusOK, map[string]any{
			"devices": devs,
			"pending": h.ListPendingForAccount(acc),
			"logs":    logs,
		})
		return nil
	})

	reg.Handle(http.MethodGet, "/api/devices/approvals", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		httpx.JSON(w, r, http.StatusOK, map[string]any{
			"pending": h.ListPendingForAccount(h.accountIDFrom(r)),
		})
		return nil
	})

	reg.Handle(http.MethodGet, "/api/devices/logs", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		limit := defaultLogLimit
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}
		logs, err := h.ListLogsForAccount(h.accountIDFrom(r), r.URL.Query().Get("deviceId"), limit)
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"logs": logs})
		return nil
	})

	execHandler := func(deviceIDOverride string) func(http.ResponseWriter, *http.Request, []byte, bool) error {
		return func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
			var req ExecRequest
			if len(body) > 0 {
				if err := json.Unmarshal(body, &req); err != nil {
					httpx.Error(w, r, http.StatusBadRequest, "无效的 JSON 请求体")
					return nil
				}
			}
			if deviceIDOverride != "" {
				req.Device = deviceIDOverride
			}
			logEntry, err := h.ExecForAccount(r.Context(), h.accountIDFrom(r), req)
			if err != nil {
				status := http.StatusBadRequest
				switch {
				case errors.Is(err, ErrNotFound):
					status = http.StatusNotFound
				case errors.Is(err, ErrOffline):
					status = http.StatusConflict
				case errors.Is(err, ErrPolicyNever):
					status = http.StatusForbidden
				}
				httpx.JSON(w, r, status, map[string]any{
					"error": err.Error(),
					"log":   logEntry,
				})
				return nil
			}
			code := http.StatusOK
			if req.Async && (logEntry.Status == "pending" || logEntry.Status == "running") {
				code = http.StatusAccepted
			}
			httpx.JSON(w, r, code, logEntry)
			return nil
		}
	}

	reg.Handle(http.MethodPost, "/api/devices/exec", Group, true, execHandler(""))

	reg.Handle(http.MethodPost, "/api/devices/approvals/:execId/decide", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			Decision          string `json:"decision"`
			DecidedByDeviceID string `json:"decidedByDeviceId"`
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				httpx.Error(w, r, http.StatusBadRequest, "无效的 JSON 请求体")
				return nil
			}
		}
		logEntry, err := h.DecideApprovalForAccount(h.accountIDFrom(r), router.Param(r, "execId"), req.Decision, req.DecidedByDeviceID)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, ErrNoPending) {
				status = http.StatusNotFound
			} else if errors.Is(err, ErrOffline) {
				status = http.StatusConflict
			}
			httpx.Error(w, r, status, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, logEntry)
		return nil
	})

	reg.Handle(http.MethodPost, "/api/devices/:id/exec", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		return execHandler(router.Param(r, "id"))(w, r, body, true)
	})

	reg.Handle(http.MethodPut, "/api/devices/:id", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			Name         *string `json:"name"`
			ExecPolicy   *string `json:"execPolicy"`
			RouteTraffic *bool   `json:"routeTraffic"`
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				httpx.Error(w, r, http.StatusBadRequest, "无效的 JSON 请求体")
				return nil
			}
		}
		dev, err := h.UpdateDeviceForAccount(h.accountIDFrom(r), router.Param(r, "id"), req.Name, req.ExecPolicy, req.RouteTraffic)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, ErrNotFound) {
				status = http.StatusNotFound
			}
			httpx.Error(w, r, status, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, dev)
		return nil
	})

	reg.Handle(http.MethodDelete, "/api/devices/:id", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		err := h.DeleteDeviceForAccount(h.accountIDFrom(r), router.Param(r, "id"))
		if err != nil {
			status := http.StatusBadRequest
			switch {
			case errors.Is(err, ErrNotFound):
				status = http.StatusNotFound
			case errors.Is(err, ErrDeviceOnline):
				status = http.StatusConflict
			}
			httpx.Error(w, r, status, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"ok": true})
		return nil
	})

	reg.Handle(http.MethodGet, "/api/computer/status", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		httpx.JSON(w, r, http.StatusOK, h.ComputerStatusForAccount(h.accountIDFrom(r)))
		return nil
	})

	reg.Handle(http.MethodPost, "/api/computer/reset-browser", Group, true, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		st, err := h.ResetBrowserForAccount(h.accountIDFrom(r))
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"ok": true, "vnc": st})
		return nil
	})

	reg.Handle(http.MethodPost, "/api/computer/restart-browser", Group, true, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		st, err := h.RestartBrowserForAccount(r.Context(), h.accountIDFrom(r))
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"ok": true, "vnc": st})
		return nil
	})
}
