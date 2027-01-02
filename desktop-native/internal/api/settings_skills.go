package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// The Skills settings endpoints (src/services/skillsApiClient.ts).

// SKSkill is a Skill (src/types/skill.ts). The list omits content.
type SKSkill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	License     string `json:"license,omitempty"`
	Content     string `json:"content"`
	Path        string `json:"path"`
	Source      string `json:"source"`
	Enabled     bool   `json:"enabled"`
	SortOrder   int    `json:"sortOrder"`
	// Only an explicit false hides a skill from the slash menu.
	UserInvocable *bool `json:"userInvocable,omitempty"`
	// Agents: a built-in skill copied into the coding agents' skills
	// folders (Settings → Skills, Discord: royce).
	Agents bool `json:"agents,omitempty"`
	// Descriptions holds the SKILL.md's description-zh / description-ja.
	Descriptions map[string]string `json:"descriptions,omitempty"`
}

// ShowInSlashMenu leaves the chat's skill selection independent of the picker.
func (s *SKSkill) ShowInSlashMenu() bool {
	return s.Enabled && (s.UserInvocable == nil || *s.UserInvocable)
}

// localize puts the description in the UI language in Description, when the
// skill has one (Discord: xiaoyumuxi).
func (s *SKSkill) localize() {
	if d := skillDescription(s.Descriptions, i18n.Tag(), i18n.Language()); d != "" {
		s.Description = d
	}
}

// skillDescription picks the description for the language tag ("zh-TW")
// or, failing that, its base language ("zh").
func skillDescription(d map[string]string, tag, lang string) string {
	if len(d) == 0 {
		return ""
	}
	if v := d[tag]; v != "" {
		return v
	}
	if strings.EqualFold(tag, "zh-HK") || strings.EqualFold(tag, "zh-Hant") {
		if v := d["zh-TW"]; v != "" {
			return v
		}
	}
	return d[lang]
}

// SKSkills is GET /api/skills.
func (c *Client) SKSkills(ctx context.Context) ([]SKSkill, error) {
	var out struct {
		Skills []SKSkill `json:"skills"`
	}
	err := c.do(ctx, http.MethodGet, "/api/skills", nil, &out)
	for i := range out.Skills {
		out.Skills[i].localize()
	}
	return out.Skills, err
}

// SKGet is GET /api/skills/:id (with content).
func (c *Client) SKGet(ctx context.Context, id string) (SKSkill, error) {
	var out SKSkill
	err := c.do(ctx, http.MethodGet, "/api/skills/"+url.PathEscape(id), nil, &out)
	out.localize()
	return out, err
}

// SKSetEnabled is PUT /api/skills/:id {enabled}.
func (c *Client) SKSetEnabled(ctx context.Context, id string, enabled bool) (SKSkill, error) {
	var out SKSkill
	err := c.do(ctx, http.MethodPut, "/api/skills/"+url.PathEscape(id), map[string]any{"enabled": enabled}, &out)
	return out, err
}

// SKSetAgents is PUT /api/skills/:id {agents}: a built-in skill copied
// into the coding agents' skills folders, or Alma's copies taken back.
func (c *Client) SKSetAgents(ctx context.Context, id string, on bool) (SKSkill, error) {
	var out SKSkill
	err := c.do(ctx, http.MethodPut, "/api/skills/"+url.PathEscape(id), map[string]any{"agents": on}, &out)
	out.localize()
	return out, err
}

// SKDelete is DELETE /api/skills/:id.
func (c *Client) SKDelete(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/skills/"+url.PathEscape(id), nil, nil)
}

// SKRefresh is POST /api/skills/refresh.
func (c *Client) SKRefresh(ctx context.Context) ([]SKSkill, error) {
	var out struct {
		Skills []SKSkill `json:"skills"`
	}
	err := c.do(ctx, http.MethodPost, "/api/skills/refresh", map[string]any{}, &out)
	return out.Skills, err
}

// SKPath is GET /api/skills-path.
func (c *Client) SKPath(ctx context.Context) (string, error) {
	var out struct {
		PersonalPath string `json:"personalPath"`
	}
	err := c.do(ctx, http.MethodGet, "/api/skills-path", nil, &out)
	return out.PersonalPath, err
}
