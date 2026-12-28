package app

// Project/folder highlight colors, auto-detected project type icons, and manual
// icon overrides for sidebar workspace headers and menus.
// Stored locally in artPref so they work immediately without backend schema changes.

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	sbProjectHighlightsPref = "alma.sidebar.projectHighlights"
	sbProjectIconsPref      = "alma.sidebar.projectIcons"
)

// Curated Lucide SVGs for auto-detected and user-selected project icons.
var (
	luGamepad2   = lucide(`<line x1="6" x2="10" y1="11" y2="11"></line><line x1="8" x2="8" y1="9" y2="13"></line><line x1="15" x2="15.01" y1="12" y2="12"></line><line x1="18" x2="18.01" y1="10" y2="10"></line><path d="M17.32 5H6.68a4 4 0 0 0-3.978 3.59c-.006.052-.01.101-.017.152C2.604 9.416 2 14.456 2 16a3 3 0 0 0 3 3c1 0 1.5-.5 2-1l1.414-1.414A2 2 0 0 1 9.828 16h4.344a2 2 0 0 1 1.414.586L17 18c.5.5 1 1 2 1a3 3 0 0 0 3-3c0-1.545-.604-6.584-.685-7.258-.007-.05-.011-.1-.017-.151A4 4 0 0 0 17.32 5z"></path>`)
	luSmartphone = lucide(`<rect width="14" height="20" x="5" y="2" rx="2" ry="2"></rect><path d="M12 18h.01"></path>`)
	luBot        = lucide(`<path d="M12 8V4H8"></path><rect width="16" height="12" x="4" y="8" rx="2"></rect><path d="M2 14h2"></path><path d="M20 14h2"></path><path d="M15 13v2"></path><path d="M9 13v2"></path>`)
	luPalette    = lucide(`<circle cx="13.5" cy="6.5" r=".5" fill="currentColor"></circle><circle cx="17.5" cy="10.5" r=".5" fill="currentColor"></circle><circle cx="8.5" cy="7.5" r=".5" fill="currentColor"></circle><circle cx="6.5" cy="12.5" r=".5" fill="currentColor"></circle><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"></path>`)
	luBookOpen   = lucide(`<path d="M12 7v14"></path><path d="M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"></path>`)
	luDatabase   = lucide(`<ellipse cx="12" cy="5" rx="9" ry="3"></ellipse><path d="M3 5V19A9 3 0 0 0 21 19V5"></path><path d="M3 12A9 3 0 0 0 21 12"></path>`)
	luRocket     = lucide(`<path d="M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09z"></path><path d="m12 15-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2z"></path><path d="M9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0"></path><path d="M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5"></path>`)
)

type sbProjectIconOpt struct {
	ID    string
	Label string
	SVG   *ui.SVG
}

var sbProjectIconPalette = []sbProjectIconOpt{
	{ID: "game", Label: "Game", SVG: luGamepad2},
	{ID: "web", Label: "Web", SVG: luGlobe},
	{ID: "mobile", Label: "Mobile", SVG: luSmartphone},
	{ID: "ai", Label: "AI / Agent", SVG: luBot},
	{ID: "code", Label: "Code", SVG: luCode},
	{ID: "terminal", Label: "CLI / Tool", SVG: luTerminal},
	{ID: "design", Label: "Design / Art", SVG: luPalette},
	{ID: "music", Label: "Audio / Music", SVG: luMusic},
	{ID: "docs", Label: "Docs / Notes", SVG: luBookOpen},
	{ID: "data", Label: "Data / API", SVG: luDatabase},
	{ID: "rocket", Label: "Launch", SVG: luRocket},
	{ID: "folder", Label: "Folder", SVG: luFolder},
}

func sbProjectIconByID(id string) (*ui.SVG, string, bool) {
	for _, opt := range sbProjectIconPalette {
		if opt.ID == id {
			return opt.SVG, opt.Label, true
		}
	}
	return nil, "", false
}

// ── Project / Folder Highlight Colors ────────────────────────────────────────

func (a *App) sbProjectHighlightsMap() map[string]string {
	s := &a.sb
	if s.projectHighlights != nil {
		return s.projectHighlights
	}
	m := map[string]string{}
	_ = artPrefGet(sbProjectHighlightsPref, &m)
	s.projectHighlights = m
	return m
}

func (a *App) sbProjectHighlight(wsID string) (string, ui.Color, bool) {
	if wsID == "" {
		return "", ui.Color{}, false
	}
	id := a.sbProjectHighlightsMap()[wsID]
	if id == "" {
		return "", ui.Color{}, false
	}
	col, ok := sbColorByID(id)
	return id, col, ok
}

func (a *App) sbSetProjectHighlight(wsID, colorID string) {
	if wsID == "" {
		return
	}
	m := a.sbProjectHighlightsMap()
	if colorID == "" {
		delete(m, wsID)
	} else if _, ok := sbColorByID(colorID); ok {
		m[wsID] = colorID
	}
	artPrefSet(sbProjectHighlightsPref, m)
	a.sb.ver++
	a.sb.proj.rev++
	a.sb.gtdRev++
}

// ── Project / Folder Icon Overrides & Auto-Detection ─────────────────────────

func (a *App) sbProjectIconsMap() map[string]string {
	s := &a.sb
	if s.projectIcons != nil {
		return s.projectIcons
	}
	m := map[string]string{}
	_ = artPrefGet(sbProjectIconsPref, &m)
	s.projectIcons = m
	return m
}

func (a *App) sbProjectIconOverride(wsID string) string {
	if wsID == "" {
		return ""
	}
	id := a.sbProjectIconsMap()[wsID]
	if _, _, ok := sbProjectIconByID(id); ok {
		return id
	}
	return ""
}

func (a *App) sbSetProjectIcon(wsID, iconID string) {
	if wsID == "" {
		return
	}
	m := a.sbProjectIconsMap()
	if iconID == "" {
		delete(m, wsID)
	} else if _, _, ok := sbProjectIconByID(iconID); ok {
		m[wsID] = iconID
	}
	artPrefSet(sbProjectIconsPref, m)
	a.sb.ver++
	a.sb.proj.rev++
	a.sb.gtdRev++
}

var (
	sbDetectIconMu    sync.Mutex
	sbDetectIconCache = map[string]string{}
)

// sbDetectProjectIcon inspects a workspace's folder files and name to infer
// the best matching project icon ID ("game", "web", "mobile", "ai", etc.).
// Results are cached per (path, name) so frame rendering never hits disk twice.
func sbDetectProjectIcon(ws *api.Workspace) string {
	if ws == nil {
		return "folder"
	}
	remote := ws.RemoteHostID != nil && *ws.RemoteHostID != ""
	path := ""
	if !remote {
		path = ws.Path
	}
	name := sbWsName(ws)
	key := path + "\x00" + name

	sbDetectIconMu.Lock()
	if cached, ok := sbDetectIconCache[key]; ok {
		sbDetectIconMu.Unlock()
		return cached
	}
	sbDetectIconMu.Unlock()

	id := detectProjectIconUncached(path, name)

	sbDetectIconMu.Lock()
	sbDetectIconCache[key] = id
	sbDetectIconMu.Unlock()
	return id
}

func detectProjectIconUncached(dir, name string) string {
	lowerName := strings.ToLower(name + " " + filepath.Base(dir))

	// Check local directory entries when available.
	var entries []os.DirEntry
	if dir != "" {
		if list, err := os.ReadDir(dir); err == nil {
			entries = list
		}
	}
	hasEntry := func(names ...string) bool {
		for _, e := range entries {
			en := strings.ToLower(e.Name())
			for _, want := range names {
				if en == want {
					return true
				}
			}
		}
		return false
	}
	hasExt := func(exts ...string) bool {
		for _, e := range entries {
			en := strings.ToLower(e.Name())
			for _, ext := range exts {
				if strings.HasSuffix(en, ext) {
					return true
				}
			}
		}
		return false
	}
	hasPrefix := func(prefixes ...string) bool {
		for _, e := range entries {
			en := strings.ToLower(e.Name())
			for _, pfx := range prefixes {
				if strings.HasPrefix(en, pfx) {
					return true
				}
			}
		}
		return false
	}
	hasSubpath := func(rel string) bool {
		if dir == "" {
			return false
		}
		_, err := os.Stat(filepath.Join(dir, rel))
		return err == nil
	}
	hasWord := func(words ...string) bool {
		tokens := strings.FieldsFunc(lowerName, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
		})
		for _, tok := range tokens {
			for _, w := range words {
				if tok == w {
					return true
				}
			}
		}
		return false
	}

	// 1. Game projects (Unity, Godot, Unreal, Love2D, RPG Maker, or game name).
	if (hasEntry("assets") && hasEntry("projectsettings")) ||
		hasEntry("project.godot", "conf.lua", "game.project") ||
		hasExt(".uproject", ".unity", ".tscn", ".godot", ".rpgproject") ||
		hasWord("game", "games", "unity", "godot", "unreal", "rpg", "arcade", "pixel", "sprite", "sprites", "voxel", "shader", "bevy") {
		return "game"
	}

	// 2. Mobile apps (Xcode, Flutter, React Native / Expo, Android).
	if hasExt(".xcodeproj", ".xcworkspace") ||
		hasEntry("pubspec.yaml", "app.json") && (hasEntry("ios", "android") || hasSubpath("lib/main.dart")) ||
		hasSubpath("ios/Podfile") || hasSubpath("android/build.gradle") || hasSubpath("android/build.gradle.kts") ||
		hasWord("ios", "android", "mobile", "flutter", "swiftui", "iphone", "ipad") {
		return "mobile"
	}

	// 3. AI / Agents / Bots.
	if hasWord("ai", "agent", "agents", "llm", "bot", "bots", "alma", "claw", "openclaw", "mcp", "ml", "neural", "prompt", "prompts") {
		return "ai"
	}

	// 4. Design / Art / 3D.
	if hasExt(".fig", ".blend", ".psd", ".aseprite", ".sketch") ||
		hasWord("design", "art", "ui", "ux", "brand", "figma", "blender", "3d", "theme", "themes", "icons") {
		return "design"
	}

	// 5. Audio / Music.
	if hasExt(".als", ".flp", ".logicx", ".wav", ".mp3") ||
		hasWord("music", "audio", "sound", "sfx", "synth", "daw", "podcast", "voice") {
		return "music"
	}

	// 6. Docs / Notes / Knowledge bases.
	if hasEntry(".obsidian", "mkdocs.yml", "book.toml") ||
		hasPrefix("docusaurus.config.") ||
		hasWord("docs", "doc", "notes", "wiki", "blog", "book", "obsidian", "journal", "writing", "kb") {
		return "docs"
	}

	// 7. Data / DB / Backend / Notebooks.
	if hasSubpath("prisma/schema.prisma") ||
		hasExt(".sql", ".ipynb", ".db", ".sqlite") ||
		hasWord("data", "db", "sql", "database", "analytics", "backend", "server", "api") {
		return "data"
	}

	// 8. Web apps / Sites.
	if hasPrefix("next.config.", "vite.config.", "nuxt.config.", "svelte.config.", "astro.config.", "remix.config.", "tailwind.config.") ||
		hasEntry("angular.json", "index.html") ||
		hasWord("web", "website", "site", "frontend", "landing", "dashboard", "portal") {
		return "web"
	}

	// 9. CLI / Tools / DevOps.
	if hasEntry("dockerfile", "docker-compose.yml", "docker-compose.yaml", "justfile") ||
		hasWord("cli", "tui", "tool", "tools", "script", "scripts", "shell", "ops", "infra", "devops", "dotfiles") {
		return "terminal"
	}

	// 10. Launch / Startup / Marketing.
	if hasWord("launch", "startup", "saas", "mvp", "marketing", "growth", "product") {
		return "rocket"
	}

	// 11. General Code repositories.
	if hasEntry("go.mod", "cargo.toml", "pyproject.toml", "requirements.txt", "package.json", "cmakelists.txt", "pom.xml", "build.gradle", "gemfile", "composer.json", "makefile", ".git") {
		return "code"
	}

	return "folder"
}

// sbProjectIconSVG returns the icon SVG for a workspace, its icon ID, and
// whether the user manually chose it (override) vs auto-detected it.
func (a *App) sbProjectIconSVG(ws *api.Workspace) (*ui.SVG, string, bool) {
	if ws != nil {
		if ov := a.sbProjectIconOverride(ws.ID); ov != "" {
			if svg, _, ok := sbProjectIconByID(ov); ok {
				return svg, ov, true
			}
		}
	}
	id := sbDetectProjectIcon(ws)
	if svg, _, ok := sbProjectIconByID(id); ok {
		return svg, id, false
	}
	return luFolder, "folder", false
}

// sbProjectIconPicker renders a compact icon picker grid with an "Auto" button
// followed by curated project icons.
func (a *App) sbProjectIconPicker(c *ui.Context, p *theme.Palette, ws *api.Workspace, onPick func(string)) {
	if ws == nil {
		return
	}
	cur := a.sbProjectIconOverride(ws.ID)
	detID := sbDetectProjectIcon(ws)
	_, detLabel, _ := sbProjectIconByID(detID)
	if detLabel == "" {
		detLabel = "Folder"
	}
	_, hlCol, hasHl := a.sbProjectHighlight(ws.ID)
	accent := p.Primary
	if hasHl {
		accent = hlCol
	}

	autoTip := i18n.T("sidebar.projectIcon.auto", "Auto-detect") + " (" + detLabel + ")"

	ui.Column(c.Key("proj-icon-pick")).Gap(4).Children(func() {
		// Row 1: Auto pill + first 6 icons; Row 2: remaining 6 icons.
		ui.Row(c.Key("r1")).Gap(4).AlignItems(ui.Center).Children(func() {
			autoOn := cur == ""
			ab := ui.ButtonBase(c.Key("ic-auto")).Height(22).Padding(0, 6).Radius(radiusSm).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Label(autoTip).Tooltip(autoTip)
			afg := p.MutedForeground
			if autoOn {
				ab.Background(accent.Alpha(0.18)).Border(1, accent.Alpha(0.65))
				afg = accent
			} else if ab.Hovered() {
				ab.Background(p.Muted)
				afg = p.Foreground
			}
			ab.Children(func() {
				ui.Text(c, i18n.T("common.auto", "Auto")).FontSize(10).LineHeight(1).FontWeight(500).TextColor(afg).SingleLine()
			})
			if ab.Clicked() {
				onPick("")
			}
			for _, opt := range sbProjectIconPalette[:5] {
				opt := opt
				sbProjectIconBtn(c, p, opt, cur == opt.ID, accent, onPick)
			}
		})
		ui.Row(c.Key("r2")).Gap(4).AlignItems(ui.Center).Children(func() {
			for _, opt := range sbProjectIconPalette[5:] {
				opt := opt
				sbProjectIconBtn(c, p, opt, cur == opt.ID, accent, onPick)
			}
		})
	})
}

func sbProjectIconBtn(c *ui.Context, p *theme.Palette, opt sbProjectIconOpt, selected bool, accent ui.Color, onPick func(string)) {
	b := ui.ButtonBase(c.Key("ic-"+opt.ID)).Size(22, 22).Radius(radiusSm).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Label(opt.Label).Tooltip(opt.Label)
	fg := p.MutedForeground
	if selected {
		b.Background(accent.Alpha(0.18)).Border(1, accent.Alpha(0.65))
		fg = accent
	} else if b.Hovered() {
		b.Background(p.Muted)
		fg = p.Foreground
	}
	b.Children(func() {
		ui.Icon(c, opt.SVG).Size(13, 13).TextColor(fg)
	})
	if b.Clicked() {
		onPick(opt.ID)
	}
}
