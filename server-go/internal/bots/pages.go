package bots

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

const (
	maxPageBytes      = 512 * 1024
	maxWorkspaceFiles = 30
)

var (
	pageSlugRE    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	pageRoutineRE = regexp.MustCompile(`<!--\s*routine:\s*([a-zA-Z0-9_-]+)\s*-->`)
)

type BotPageSummary struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt"`
	RoutineID string `json:"routineId,omitempty"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
}

type BotPage struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	RoutineID string `json:"routineId,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

type BotWorkspaceFile struct {
	Name      string `json:"name"`
	RelPath   string `json:"relPath"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
}

func botPageMeta(slug, content string) (title, excerpt, routineID string) {
	if m := pageRoutineRE.FindStringSubmatch(content); len(m) == 2 {
		routineID = m[1]
	}
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "<!--") {
			continue
		}
		if title == "" && strings.HasPrefix(line, "#") {
			title = strings.TrimSpace(strings.TrimLeft(line, "#"))
			continue
		}
		if excerpt == "" {
			r := []rune(line)
			if len(r) > 120 {
				excerpt = string(r[:120]) + "…"
			} else {
				excerpt = line
			}
			break
		}
	}
	if title == "" {
		title = slug
	}
	return title, excerpt, routineID
}

func (r *Registry) pagesDir(b *BotProfile) string {
	return filepath.Join(r.MemoryDir(b), "pages")
}

func (r *Registry) ListPages(b *BotProfile) []BotPageSummary {
	dir := r.pagesDir(b)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return []BotPageSummary{}
	}
	out := make([]BotPageSummary, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		slug := strings.TrimSuffix(e.Name(), ".md")
		if !pageSlugRE.MatchString(slug) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		raw, _ := os.ReadFile(full)
		title, excerpt, routineID := botPageMeta(slug, string(raw))
		out = append(out, BotPageSummary{
			Slug:      slug,
			Title:     title,
			Excerpt:   excerpt,
			RoutineID: routineID,
			Size:      info.Size(),
			UpdatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

func listBotWorkspaceFiles(root string) []BotWorkspaceFile {
	if strings.TrimSpace(root) == "" {
		return []BotWorkspaceFile{}
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return []BotWorkspaceFile{}
	}
	type entry struct {
		file BotWorkspaceFile
		mod  time.Time
	}
	var found []entry
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		found = append(found, entry{
			file: BotWorkspaceFile{
				Name:      name,
				RelPath:   filepath.ToSlash(rel),
				Size:      fi.Size(),
				UpdatedAt: fi.ModTime().UTC().Format(time.RFC3339),
			},
			mod: fi.ModTime(),
		})
		return nil
	})
	sort.Slice(found, func(i, j int) bool { return found[i].mod.After(found[j].mod) })
	if len(found) > maxWorkspaceFiles {
		found = found[:maxWorkspaceFiles]
	}
	out := make([]BotWorkspaceFile, len(found))
	for i, e := range found {
		out[i] = e.file
	}
	return out
}

func registerPageRoutes(reg *router.Registry, deps RoutesDeps) {
	bots := deps.Orchestrator.Registry
	resolveBot := func(w http.ResponseWriter, r *http.Request) *BotProfile {
		id := router.Param(r, "id")
		b, err := bots.GetBot(r.Context(), id)
		if err != nil || b == nil {
			httpx.Error(w, r, http.StatusNotFound, "Bot not found")
			return nil
		}
		return b
	}

	reg.Handle("GET", "/api/bots/:id/pages", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		b := resolveBot(w, r)
		if b == nil {
			return nil
		}
		wsDir := ""
		if deps.BotWorkspaceDir != nil {
			wsDir = deps.BotWorkspaceDir(r.Context(), b)
		}
		httpx.JSON(w, r, http.StatusOK, map[string]any{
			"pages": bots.ListPages(b),
			"files": listBotWorkspaceFiles(wsDir),
		})
		return nil
	})

	reg.Handle("GET", "/api/bots/:id/pages/:slug", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		b := resolveBot(w, r)
		if b == nil {
			return nil
		}
		slug := router.Param(r, "slug")
		if !pageSlugRE.MatchString(slug) {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid page slug")
			return nil
		}
		full := filepath.Join(bots.pagesDir(b), slug+".md")
		raw, err := os.ReadFile(full)
		if err != nil {
			httpx.Error(w, r, http.StatusNotFound, "Page not found")
			return nil
		}
		info, err := os.Stat(full)
		updated := ""
		if err == nil {
			updated = info.ModTime().UTC().Format(time.RFC3339)
		}
		title, _, routineID := botPageMeta(slug, string(raw))
		httpx.JSON(w, r, http.StatusOK, BotPage{
			Slug:      slug,
			Title:     title,
			Content:   string(raw),
			RoutineID: routineID,
			UpdatedAt: updated,
		})
		return nil
	})

	reg.Handle("PUT", "/api/bots/:id/pages/:slug", Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, _ bool) error {
		b := resolveBot(w, r)
		if b == nil {
			return nil
		}
		slug := router.Param(r, "slug")
		if !pageSlugRE.MatchString(slug) {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid page slug")
			return nil
		}
		var req struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid JSON body")
			return nil
		}
		if len(req.Content) > maxPageBytes {
			httpx.Error(w, r, http.StatusRequestEntityTooLarge, "Page exceeds 512 KiB limit")
			return nil
		}
		dir := bots.pagesDir(b)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		full := filepath.Join(dir, slug+".md")
		if err := os.WriteFile(full, []byte(req.Content), 0o644); err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		info, _ := os.Stat(full)
		size := int64(len(req.Content))
		updated := time.Now().UTC().Format(time.RFC3339)
		if info != nil {
			size = info.Size()
			updated = info.ModTime().UTC().Format(time.RFC3339)
		}
		title, excerpt, routineID := botPageMeta(slug, req.Content)
		httpx.JSON(w, r, http.StatusOK, BotPageSummary{
			Slug:      slug,
			Title:     title,
			Excerpt:   excerpt,
			RoutineID: routineID,
			Size:      size,
			UpdatedAt: updated,
		})
		return nil
	})

	reg.Handle("DELETE", "/api/bots/:id/pages/:slug", Group, false, func(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
		b := resolveBot(w, r)
		if b == nil {
			return nil
		}
		slug := router.Param(r, "slug")
		if !pageSlugRE.MatchString(slug) {
			httpx.Error(w, r, http.StatusBadRequest, "Invalid page slug")
			return nil
		}
		full := filepath.Join(bots.pagesDir(b), slug+".md")
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			httpx.Error(w, r, http.StatusInternalServerError, err.Error())
			return nil
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}
