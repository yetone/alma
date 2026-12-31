package pixauth

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

func Register(reg *router.Registry, svc *Service) {
	reg.Handle(http.MethodGet, "/api/auth/config", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		httpx.JSON(w, r, http.StatusOK, svc.PublicConfig())
		return nil
	})

	reg.Handle(http.MethodPost, "/api/auth/send-code", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			Email string `json:"email"`
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				httpx.Error(w, r, http.StatusBadRequest, "无效的 JSON 请求体")
				return nil
			}
		}
		cooldown, expiresIn, err := svc.SendCode(r.Context(), req.Email)
		if err != nil {
			code := http.StatusInternalServerError
			switch {
			case errors.Is(err, ErrInvalidEmail):
				code = http.StatusBadRequest
			case errors.Is(err, ErrNotAllowed):
				code = http.StatusForbidden
			case errors.Is(err, ErrSMTPUnready):
				code = http.StatusServiceUnavailable
			case errors.Is(err, ErrCooldown), errors.Is(err, ErrRateLimited):
				code = http.StatusTooManyRequests
			}
			httpx.JSON(w, r, code, map[string]any{
				"error":       err.Error(),
				"cooldownSec": cooldown,
			})
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{
			"ok":           true,
			"cooldownSec":  cooldown,
			"expiresInSec": expiresIn,
		})
		return nil
	})

	reg.Handle(http.MethodPost, "/api/auth/verify-code", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		var req struct {
			Email      string `json:"email"`
			Code       string `json:"code"`
			DeviceName string `json:"deviceName"`
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				httpx.Error(w, r, http.StatusBadRequest, "无效的 JSON 请求体")
				return nil
			}
		}
		token, acc, err := svc.VerifyCode(r.Context(), req.Email, req.Code, req.DeviceName)
		if err != nil {
			code := http.StatusUnauthorized
			switch {
			case errors.Is(err, ErrInvalidEmail):
				code = http.StatusBadRequest
			case errors.Is(err, ErrNotAllowed):
				code = http.StatusForbidden
			case errors.Is(err, ErrTooManyRetries):
				code = http.StatusTooManyRequests
			}
			httpx.Error(w, r, code, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{
			"token":   token,
			"account": acc,
		})
		return nil
	})

	reg.Handle(http.MethodGet, "/api/auth/me", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		acc := AccountFromContext(r.Context())
		if acc == nil {
			var ok bool
			acc, _, ok = svc.AuthenticateRequest(r)
			if !ok || acc == nil {
				httpx.JSON(w, r, http.StatusUnauthorized, map[string]any{"error": ErrUnauthorized.Error(), "code": "AUTH_REQUIRED"})
				return nil
			}
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"account": acc})
		return nil
	})

	reg.Handle(http.MethodPut, "/api/auth/me", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		acc := AccountFromContext(r.Context())
		if acc == nil {
			var ok bool
			acc, _, ok = svc.AuthenticateRequest(r)
			if !ok || acc == nil {
				httpx.JSON(w, r, http.StatusUnauthorized, map[string]any{"error": ErrUnauthorized.Error(), "code": "AUTH_REQUIRED"})
				return nil
			}
		}
		var req struct {
			DisplayName string `json:"displayName"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "无效的 JSON 请求体")
			return nil
		}
		updated, err := svc.UpdateDisplayName(acc.ID, req.DisplayName)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"account": updated})
		return nil
	})

	reg.Handle(http.MethodPost, "/api/auth/logout", Group, true, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		tok := ExtractSessionToken(r)
		if tok != "" {
			_ = svc.LogoutToken(tok)
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"ok": true})
		return nil
	})

	requireAdmin := func(w http.ResponseWriter, r *http.Request) *Account {
		acc := AccountFromContext(r.Context())
		if acc == nil {
			var ok bool
			acc, _, ok = svc.AuthenticateRequest(r)
			if !ok || acc == nil {
				httpx.JSON(w, r, http.StatusUnauthorized, map[string]any{"error": ErrUnauthorized.Error(), "code": "AUTH_REQUIRED"})
				return nil
			}
		}
		if !acc.IsAdmin() {
			httpx.JSON(w, r, http.StatusForbidden, map[string]any{"error": "仅管理员可管理账号与白名单", "code": "ADMIN_REQUIRED"})
			return nil
		}
		return acc
	}

	reg.Handle(http.MethodGet, "/api/auth/admin/accounts", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		if requireAdmin(w, r) == nil {
			return nil
		}
		accounts, err := svc.ListAdminAccounts()
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		allowed, admins := svc.ConfigLists()
		httpx.JSON(w, r, http.StatusOK, map[string]any{
			"accounts":      accounts,
			"allowedEmails": allowed,
			"adminEmails":   admins,
		})
		return nil
	})

	reg.Handle(http.MethodPost, "/api/auth/admin/revoke", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		if requireAdmin(w, r) == nil {
			return nil
		}
		var req struct {
			Email string `json:"email"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "无效的 JSON 请求体")
			return nil
		}
		revoked, err := svc.RevokeSessionsByEmail(req.Email)
		if err != nil {
			httpx.Error(w, r, http.StatusBadRequest, err.Error())
			return nil
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{"ok": true, "revokedSessions": revoked})
		return nil
	})
}
