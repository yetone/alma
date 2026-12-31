package server

import (
	"bytes"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/pixauth"
	"github.com/yetone/alma/server-go/internal/workspaces"
)

var tenantProtectedLoopbackPrefixes = []string{
	"/api/bots",
	"/api/rooms",
	"/api/threads",
	"/api/messages",
	"/api/trash",
	"/api/workspaces",
	"/api/secrets",
	"/api/memories",
	"/api/cron/jobs",
	"/api/usage",
	"/api/devices",
	"/api/computer",
	"/api/vnc",
	"/api/plugins",
	"/api/files-abs",
	"/api/files-abs-binary",
	"/api/fs",
	"/api/data",
	"/api/rearview",
	"/api/ssh",
	"/api/remote-hosts",
	"/api/simulators",
	"/api/terminal",
	"/api/auth/admin",
}

func isProtectedLoopbackPath(path string) bool {
	p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(path), "/"))
	for _, prefix := range tenantProtectedLoopbackPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

func constantTimeEq(a, b string) bool {
	if a == "" || b == "" || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) isInternalTrustedRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if s.Secret != "" && constantTimeEq(strings.TrimSpace(r.Header.Get("X-Alma-Bridge-Secret")), s.Secret) {
		return true
	}
	if adminTok := strings.TrimSpace(os.Getenv("ALMA_INTERNAL_ADMIN_TOKEN")); adminTok != "" {
		if constantTimeEq(strings.TrimSpace(r.Header.Get("X-Pix-Internal-Admin")), adminTok) {
			return true
		}
	}
	return false
}

func (s *Server) authenticateTurnToken(r *http.Request) (*pixauth.Account, bool) {
	if r == nil || s.Bots == nil {
		return nil, false
	}
	tok := strings.TrimSpace(r.Header.Get("X-Alma-Turn-Token"))
	if tok == "" {
		tok = strings.TrimSpace(r.Header.Get("X-Pix-Turn-Token"))
	}
	if tok == "" {
		return nil, false
	}
	id, ok := s.Bots.Tokens.Verify(tok)
	if !ok {
		return nil, false
	}
	acct := strings.TrimSpace(id.AccountID)
	if acct == "" && id.ThreadID != "" {
		acct = s.threadOwnerCached(id.ThreadID)
	}
	if acct == "" {
		return nil, false
	}
	// Bot turn tokens always operate as non-admin members.
	return &pixauth.Account{ID: acct, Role: "member"}, true
}

func (s *Server) shouldBlockUnauthenticatedLoopback(r *http.Request) bool {
	if s.PixAuth == nil || !s.PixAuth.RequireLoginActive() {
		return false
	}
	if pixauth.AccountFromContext(r.Context()) != nil {
		return false
	}
	if pixauth.IsPublicPath(r.URL.Path) || internalPrefix.MatchString(r.URL.Path) {
		return false
	}
	if s.isInternalTrustedRequest(r) {
		return false
	}
	return isProtectedLoopbackPath(r.URL.Path)
}

func isProtectedLoopbackWSPath(path string) bool {
	p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(path), "/"))
	return p == "/ws/vnc" || p == "/ws/devices" || p == "/ws/egress"
}

var tenantBlockedHostPrefixes = []string{
	"/api/files-abs",
	"/api/files-abs-binary",
	"/api/fs",
	"/api/data/export",
	"/api/data/import",
	"/api/data/reclaim",
	"/api/rearview",
	"/api/ssh",
	"/api/remote-hosts",
	"/api/simulators",
	"/api/terminal",
}

var tenantPluginMemberPostAllow = map[string]bool{
	"/api/plugins/execute-command":   true,
	"/api/plugins/statusbar/execute": true,
	"/api/plugins/respond":           true,
	"/api/plugins/progress/cancel":   true,
}

var tenantThreadStaticSegs = map[string]bool{
	"search":       true,
	"trash":        true,
	"batch-delete": true,
	"list-delta":   true,
	"briefs":       true,
	"labels":       true,
}

var tenantBotStaticSegs = map[string]bool{
	"templates":     true,
	"agents":        true,
	"from-template": true,
	"order":         true,
	"pictures":      true,
	"proposals":     true,
	"alma":          true,
}

var tenantWorkspaceStaticSegs = map[string]bool{
	"resolve-path": true,
	"session":      true,
}

var tenantMemoryStaticSegs = map[string]bool{
	"stats":           true,
	"search":          true,
	"clear":           true,
	"embedding-model": true,
	"sleep":           true,
	"archive":         true,
}

func splitAPIPath(p string) []string {
	trimmed := strings.Trim(strings.TrimSpace(p), "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func isPluginAdminWriteBlocked(acc *pixauth.Account, r *http.Request) bool {
	if acc == nil || acc.IsAdmin() {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	path := strings.ToLower(strings.TrimSuffix(r.URL.Path, "/"))
	if path != "/api/plugins" && !strings.HasPrefix(path, "/api/plugins/") {
		return false
	}
	if r.Method == http.MethodPost && tenantPluginMemberPostAllow[path] {
		return false
	}
	return true
}

func isHostEscapeBlocked(acc *pixauth.Account, r *http.Request) bool {
	if acc == nil {
		return false
	}
	path := strings.ToLower(strings.TrimSuffix(r.URL.Path, "/"))
	for _, prefix := range tenantBlockedHostPrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// checkTenantRequest enforces plugin admin-only writes, host-escape blocks,
// workspace root bounds, and central by-ID resource ownership for authenticated
// client requests. Returns true if it wrote a response and blocked the request.
func (s *Server) checkTenantRequest(w http.ResponseWriter, r *http.Request) bool {
	acc := pixauth.AccountFromContext(r.Context())
	if acc == nil {
		return false
	}
	if isPluginAdminWriteBlocked(acc, r) {
		httpx.JSON(w, r, http.StatusForbidden, map[string]any{
			"error": "仅管理员可安装、卸载或修改插件",
			"code":  "ADMIN_REQUIRED",
		})
		return true
	}
	if isHostEscapeBlocked(acc, r) {
		httpx.JSON(w, r, http.StatusForbidden, map[string]any{
			"error": "多租户客户端不允许访问宿主机底层接口",
			"code":  "TENANT_FORBIDDEN",
		})
		return true
	}

	pathLower := strings.ToLower(strings.TrimSuffix(r.URL.Path, "/"))
	if r.Method == http.MethodPost && (pathLower == "/api/workspaces" || pathLower == "/api/workspaces/resolve-path") {
		if s.checkWorkspaceCreatePath(w, r) {
			return true
		}
	}

	segs := splitAPIPath(r.URL.Path)
	if len(segs) < 3 || !strings.EqualFold(segs[0], "api") {
		return false
	}
	resource := strings.ToLower(segs[1])
	idSeg := segs[2]

	switch resource {
	case "threads":
		if strings.EqualFold(idSeg, "trash") && len(segs) >= 4 {
			if !s.accountOwnsThread(acc.ID, segs[3]) {
				httpx.Error(w, r, http.StatusNotFound, "Not found")
				return true
			}
			return false
		}
		if tenantThreadStaticSegs[strings.ToLower(idSeg)] {
			return false
		}
		if !s.accountOwnsThread(acc.ID, idSeg) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	case "messages":
		if strings.EqualFold(idSeg, "search") {
			return false
		}
		if !s.accountOwnsMessage(acc.ID, idSeg) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	case "workspaces":
		if tenantWorkspaceStaticSegs[strings.ToLower(idSeg)] {
			return false
		}
		if !s.accountOwnsWorkspace(acc.ID, idSeg) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	case "bots":
		if tenantBotStaticSegs[strings.ToLower(idSeg)] {
			return false
		}
		if !s.accountOwnsBot(acc.ID, idSeg) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	case "rooms":
		if !s.accountOwnsRoom(acc.ID, idSeg) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	case "memories":
		if strings.EqualFold(idSeg, "archive") && len(segs) >= 4 {
			if !s.accountOwnsArchivedMemory(acc.ID, segs[3]) {
				httpx.Error(w, r, http.StatusNotFound, "Not found")
				return true
			}
			return false
		}
		if tenantMemoryStaticSegs[strings.ToLower(idSeg)] {
			return false
		}
		if !s.accountOwnsMemory(acc.ID, idSeg) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	case "cron":
		if len(segs) >= 4 && strings.EqualFold(segs[2], "jobs") {
			if !s.accountOwnsCronJob(acc.ID, segs[3]) {
				httpx.Error(w, r, http.StatusNotFound, "Not found")
				return true
			}
		}
	}
	return false
}

func (s *Server) checkWorkspaceCreatePath(w http.ResponseWriter, r *http.Request) bool {
	root := botWorkspacesRoot()
	if root == "" || r.Body == nil {
		return false
	}
	acc := pixauth.AccountFromContext(r.Context())
	if acc == nil {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if err != nil || len(raw) == 0 {
		return false
	}
	var body struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(raw, &body) != nil || strings.TrimSpace(body.Path) == "" {
		return false
	}
	absRoot, err1 := filepath.Abs(root)
	absPath, err2 := filepath.Abs(strings.TrimSpace(body.Path))
	if err1 != nil || err2 != nil {
		httpx.Error(w, r, http.StatusForbidden, "不允许绑定此目录")
		return true
	}
	acctRoot := filepath.Join(absRoot, sanitizeBotWorkspaceSlug(acc.ID))
	rel, err := filepath.Rel(acctRoot, absPath)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		httpx.JSON(w, r, http.StatusForbidden, map[string]any{
			"error": "多租户客户端不允许挂载宿主机目录",
			"code":  "TENANT_FORBIDDEN",
		})
		return true
	}
	return false
}

func (s *Server) checkTenantWSUpgrade(w http.ResponseWriter, r *http.Request) bool {
	acc := pixauth.AccountFromContext(r.Context())
	if acc == nil {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, workspaces.WorkspaceWSPrefix) {
		wsID := strings.TrimPrefix(p, workspaces.WorkspaceWSPrefix)
		wsID, _, _ = strings.Cut(wsID, "/")
		if wsID != "" && !s.accountOwnsWorkspace(acc.ID, wsID) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	}
	if strings.HasPrefix(p, "/ws/preview/") {
		wsID := strings.TrimPrefix(p, "/ws/preview/")
		wsID, _, _ = strings.Cut(wsID, "/")
		if wsID != "" && !s.accountOwnsWorkspace(acc.ID, wsID) {
			httpx.Error(w, r, http.StatusNotFound, "Not found")
			return true
		}
	}
	return false
}

func (s *Server) accountOwnsThread(accountID, threadID string) bool {
	db := s.DB()
	if db == nil {
		return true
	}
	var owner string
	err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM chat_threads WHERE id = ?`, threadID).Scan(&owner)
	if err == sql.ErrNoRows {
		err = db.QueryRow(`SELECT COALESCE(account_id, '') FROM thread_trash WHERE thread_id = ?`, threadID).Scan(&owner)
		if err == sql.ErrNoRows {
			return true
		}
		if err != nil {
			return false
		}
		return owner == accountID
	}
	if err != nil {
		return false
	}
	return owner == accountID
}

func (s *Server) accountOwnsMessage(accountID, messageID string) bool {
	db := s.DB()
	if db == nil {
		return true
	}
	var owner string
	err := db.QueryRow(`
		SELECT COALESCE(t.account_id, '')
		FROM chat_messages m
		JOIN chat_threads t ON t.id = m.thread_id
		WHERE m.id = ?
	`, messageID).Scan(&owner)
	if err == sql.ErrNoRows {
		return true
	}
	if err != nil {
		return false
	}
	return owner == accountID
}

func (s *Server) accountOwnsWorkspace(accountID, wsID string) bool {
	db := s.DB()
	if db == nil {
		return true
	}
	var owner string
	err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM workspaces WHERE id = ?`, wsID).Scan(&owner)
	if err == sql.ErrNoRows {
		return true
	}
	if err != nil {
		return false
	}
	return owner == accountID
}

func (s *Server) accountOwnsBot(accountID, idOrSlug string) bool {
	db := s.DB()
	if db == nil {
		return true
	}
	var owner string
	err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM bots WHERE id = ? LIMIT 1`, idOrSlug).Scan(&owner)
	if err == nil {
		return owner == accountID
	}
	if err != sql.ErrNoRows {
		return false
	}
	return true
}

func (s *Server) accountOwnsRoom(accountID, threadID string) bool {
	db := s.DB()
	if db == nil {
		return true
	}
	var owner string
	err := db.QueryRow(`SELECT COALESCE(account_id, '') FROM bot_rooms WHERE thread_id = ?`, threadID).Scan(&owner)
	if err == sql.ErrNoRows {
		return s.accountOwnsThread(accountID, threadID)
	}
	if err != nil {
		return false
	}
	return owner == accountID
}

func (s *Server) accountOwnsMemory(accountID, memID string) bool {
	db := s.DB()
	if db == nil {
		return true
	}
	var owner string
	err := db.QueryRow(`SELECT COALESCE(user_id, '') FROM memories WHERE id = ?`, memID).Scan(&owner)
	if err == sql.ErrNoRows {
		return true
	}
	if err != nil {
		return false
	}
	return owner == accountID
}

func (s *Server) accountOwnsArchivedMemory(accountID, archID string) bool {
	db := s.DB()
	if db == nil {
		return true
	}
	var owner string
	err := db.QueryRow(`SELECT COALESCE(user_id, '') FROM memory_archive WHERE id = ?`, archID).Scan(&owner)
	if err == sql.ErrNoRows {
		return true
	}
	if err != nil {
		return false
	}
	return owner == accountID
}

func (s *Server) accountOwnsCronJob(accountID, jobID string) bool {
	if s.Cron == nil {
		return true
	}
	owner, found := s.Cron.JobAccountID(jobID)
	if !found {
		return true
	}
	return owner == accountID
}
