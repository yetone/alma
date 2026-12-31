package app

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/easytier"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestCleanClientTabsAndRestrictions(t *testing.T) {
	fxWithLang(t, "zh")
	a := New()
	a.SetEasyTierMode(true)
	for _, allowed := range []string{"general", "computer", "secrets", "usage", "about"} {
		if !a.swTabShown(allowed) {
			t.Fatalf("expected tab %q shown in EasyTier client mode", allowed)
		}
	}
	for _, hidden := range []string{"easytier", "chat", "ui", "themeConfig", "keybindings", "whisper", "providers", "agents", "mcp", "skills", "hooks", "channels", "cron", "data", "network", "mobileRelay", "workspace", "git", "computer-use", "activity", "appshots", "chromeRelay", "websearch", "imageGen", "rtkSavings", "personal", "team", "people", "prompts", "memory", "plugins", "bots"} {
		if a.swTabShown(hidden) {
			t.Fatalf("expected server-admin tab %q hidden in EasyTier client mode", hidden)
		}
	}
	for id, want := range map[string]string{"general": "通用", "computer": "电脑", "secrets": "密码箱", "usage": "用量", "about": "更新"} {
		if got := a.settingsTabLabel(settingsTab{id: id}); got != want {
			t.Fatalf("expected tab %q label %q, got %q", id, want, got)
		}
	}
	// In-window modal settings open without creating a separate OS window
	a.showSettings("general", "")
	if !a.settingsOpen || a.sw.win != nil || a.sw.tab != "general" {
		t.Fatalf("expected in-window settings modal open on general, got open=%v win=%v tab=%q", a.settingsOpen, a.sw.win, a.sw.tab)
	}
	a.showSettings("plugins", "")
	if !a.pixUI.appsOpen || a.settingsOpen {
		t.Fatalf("expected plugins tab redirected to apps modal, got appsOpen=%v settingsOpen=%v", a.pixUI.appsOpen, a.settingsOpen)
	}
	a.pixUI.appsOpen = false

	// Auto-review starter rules + add/toggle/delete
	enabled, rules := a.pixAutoReview()
	if !enabled || len(rules) != 3 {
		t.Fatalf("expected default auto-review enabled with 3 rules, got enabled=%v len=%d", enabled, len(rules))
	}
	if !a.pixAddAutoReviewRule("修改生产配置前先询问") {
		t.Fatalf("expected pixAddAutoReviewRule to succeed")
	}
	_, rules = a.pixAutoReview()
	if len(rules) != 4 {
		t.Fatalf("expected 4 rules after add, got %d", len(rules))
	}
	lastID := rules[3].ID
	a.pixToggleAutoReviewRule(lastID)
	_, rules = a.pixAutoReview()
	if rules[3].Action != "allow" {
		t.Fatalf("expected toggled rule action allow, got %q", rules[3].Action)
	}
	a.pixDeleteAutoReviewRule(lastID)
	_, rules = a.pixAutoReview()
	if len(rules) != 3 {
		t.Fatalf("expected 3 rules after delete, got %d", len(rules))
	}

	// Accent mode & hidden bots
	if got := a.pixBotAccentMode(); got != "bot" {
		t.Fatalf("expected default bot accent mode, got %q", got)
	}
	a.pixSetBotAccentMode("black")
	if got := a.pixBotAccentMode(); got != "black" {
		t.Fatalf("expected black accent mode, got %q", got)
	}
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", IsDefault: true, Enabled: true},
		{ID: "b1", Slug: "b1", Name: "HideMe", Enabled: true},
	}
	a.pixSetBotHidden("alma", true)
	if a.pixBotHidden("alma") {
		t.Fatalf("default bot Pix must never be hidden")
	}
	a.pixSetBotHidden("b1", true)
	if !a.pixBotHidden("b1") || len(a.pixHiddenBotsListed()) != 1 {
		t.Fatalf("expected b1 hidden, hidden=%v", a.pixHiddenBotIDs())
	}
	a.pixSetBotHidden("b1", false)
	if a.pixBotHidden("b1") {
		t.Fatalf("expected b1 restored from hidden")
	}

	// Vault classification & display formatting
	loginNote := "vault:login|github.com|alice@example.com"
	contactNote := "vault:contact|公司收货地址"
	keyNote := "OpenAI API key"
	if title, sub, kind := pixVaultDisplay(api.SecretMeta{Name: "VAULT_LOGIN_GITHUB", Note: &loginNote}); kind != "login" || title != "github.com" || !strings.Contains(sub, "alice@example.com") {
		t.Fatalf("unexpected login display: title=%q sub=%q kind=%q", title, sub, kind)
	}
	if title, _, kind := pixVaultDisplay(api.SecretMeta{Name: "VAULT_CONTACT_CORP", Note: &contactNote}); kind != "contact" || title != "公司收货地址" {
		t.Fatalf("unexpected contact display: title=%q kind=%q", title, kind)
	}
	if title, _, kind := pixVaultDisplay(api.SecretMeta{Name: "OPENAI_KEY", Note: &keyNote}); kind != "apikey" || title != "OPENAI_KEY" {
		t.Fatalf("unexpected apikey display: title=%q kind=%q", title, kind)
	}
	// Routine default timezone honors ui.routineTimezone
	a.pixSetRoutineTimezone("Asia/Tokyo")
	if got := a.cronDefaultZone(); got != "Asia/Tokyo" {
		t.Fatalf("expected cronDefaultZone Asia/Tokyo, got %q", got)
	}
	// Voice dictation toggle is local UI key (not blocked whisper key)
	if a.pixVoiceDictationOn() {
		t.Fatalf("expected voice dictation off by default")
	}
	a.pixSetVoiceDictation(true)
	if !a.pixVoiceDictationOn() || !a.spEnabled() {
		t.Fatalf("expected voice dictation enabled via ui.voiceDictation")
	}
	a.pixSetVoiceDictation(false)

	// VNC takeover modal unit checks (stopped & running states + Esc close)
	a.pixOpenVNC()
	if !a.pixUI.vnc.open || !a.pixUI.vnc.docked {
		t.Fatalf("expected docked VNC panel open")
	}
	ttVNCDocked := ui.NewTester(a.View, 1280, 820)
	ttVNCDocked.Frame()
	for _, req := range []string{"Bot 的电脑", "实时浏览器预览", "放大", "未启动"} {
		if !ttVNCDocked.HasText(req) {
			t.Fatalf("expected %q in stopped docked VNC panel; texts=%q", req, ttVNCDocked.Texts())
		}
	}
	a.pixUI.vnc.docked = false
	ttVNCStopped := ui.NewTester(a.View, 1280, 820)
	ttVNCStopped.Frame()
	for _, req := range []string{"云端实时浏览器（VNC 接管）", "启动并接管浏览器", "未启动"} {
		if !ttVNCStopped.HasText(req) {
			t.Fatalf("expected %q in stopped VNC modal; texts=%q", req, ttVNCStopped.Texts())
		}
	}
	a.pixUI.vnc.status = &api.VNCStatus{Running: true, Takeover: true, CurrentURL: "https://example.com", Width: 1280, Height: 800, Available: true}
	ttVNCRun := ui.NewTester(a.View, 1280, 820)
	ttVNCRun.Frame()
	for _, req := range []string{"已接管 · 可操作", "归还给 Bot", "前往", "外部打开"} {
		if !ttVNCRun.HasText(req) {
			t.Fatalf("expected %q in running VNC modal; texts=%q", req, ttVNCRun.Texts())
		}
	}
	if !a.pixHandleEscape() || a.pixUI.vnc.open {
		t.Fatalf("expected Escape to close VNC modal")
	}
	a.current = "main_thread"
	a.sb.pers.id = "main_thread"
	if a.tdPersonal() {
		t.Fatalf("expected tdPersonal() false in EasyTier client mode")
	}
	a.bots.agents = []api.BotAgentOption{
		{ID: "researcher", Name: "Researcher", BuiltIn: true},
		{ID: "custom-ops", Name: "发布管家", BuiltIn: false},
	}
	if got := a.botAgentLabel("researcher"); got != "研究员" {
		t.Fatalf("expected built-in agent label 研究员, got %q", got)
	}
	if got := a.botAgentLabel("custom-ops"); got != "发布管家" {
		t.Fatalf("expected custom agent label 发布管家, got %q", got)
	}

	a.models = []api.Model{
		{ProviderID: "magpie", ProviderName: "magpie", ProviderType: "openai", ID: "agy-cli/gemini-helium", Name: "Gemini Helium"},
		{ProviderID: "magpie", ProviderName: "magpie", ProviderType: "openai", ID: "local/qwen-coder", Name: "Qwen Coder"},
		{ProviderID: "codex-acp", ProviderName: "Codex CLI", ProviderType: "acp", ID: "agy-cli/gemini-helium", Name: "Gemini Helium"},
		{ProviderID: "codex-acp", ProviderName: "Codex CLI", ProviderType: "acp", ID: "local/qwen-coder", Name: "Qwen Coder"},
		{ProviderID: "claude-code-acp", ProviderName: "Claude Code", ProviderType: "acp", ID: "agy-cli/gemini-helium", Name: "Gemini Helium"},
		{ProviderID: "pi-acp", ProviderName: "Pi", ProviderType: "acp", ID: "magpie/agy-cli/gemini-helium", Name: "magpie/Gemini Helium"},
	}
	harnesses := a.etBotHarnessOptions()
	if len(harnesses) != 4 || harnesses[0].value != etHarnessAlma || harnesses[0].label != "Pix（内置）" || harnesses[1].label != "Codex CLI" || harnesses[2].label != "Claude Code" || harnesses[3].label != "Pi" {
		t.Fatalf("unexpected harness options: %+v", harnesses)
	}
	if got := a.brandName(); got != "Pix" {
		t.Fatalf("expected brandName Pix, got %q", got)
	}
	if got := a.persDisplayName(); got != "Pix" {
		t.Fatalf("expected persDisplayName Pix, got %q", got)
	}
	if got := a.ux22WindowTitle(); got != "Pix" {
		t.Fatalf("expected ux22WindowTitle Pix, got %q", got)
	}
	if a.brandIcon() == nil || pixAvatar() == nil {
		t.Fatalf("expected custom Pix brandIcon and pixAvatar loaded")
	}
	if len(loadBotPortraits()) != 9 || botPortraitLabel(9) != "Pix 主猫" {
		t.Fatalf("expected 9 cat portraits with p:9 = Pix 主猫, got len=%d label=%q", len(loadBotPortraits()), botPortraitLabel(9))
	}
	// Startup onboarding video & permissions gate must be skipped in Pix mode
	a.settingsTree = map[string]any{"onboarding": map[string]any{"dismissed": false, "permissionsDismissed": false}}
	a.cvOnboardingGate()
	if a.cvApp().onb.visible {
		t.Fatalf("expected startup onboarding video hidden in Pix mode")
	}
	if a.c3OnbPermFollows() {
		t.Fatalf("expected permissions onboarding gate skipped in Pix mode")
	}
	// Bot categories must have ZERO fixed presets when user has none saved
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", IsDefault: true, Enabled: true},
		{ID: "b3", Slug: "b3", Name: "PlainBot", Enabled: true},
	}
	if got := a.botAllCategories(); len(got) != 0 {
		t.Fatalf("expected no fixed category presets, got %v", got)
	}

	// Custom category CRUD: add, assign, reorder, rename, delete
	if !a.botAddCategory("工作") || !a.botAddCategory("学习") || a.botAddCategory("工作") || a.botAddCategory(botUncategorizedLabel) {
		t.Fatalf("unexpected botAddCategory behavior, saved=%v", a.botSavedCategories())
	}
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "Pix", IsDefault: true, Enabled: true},
		{ID: "b1", Slug: "b1", Name: "WorkBot", Category: "工作", Enabled: true},
		{ID: "b2", Slug: "b2", Name: "CustomBot", Category: "运营", Enabled: true},
		{ID: "b3", Slug: "b3", Name: "PlainBot", Enabled: true},
	}
	allCats := a.botAllCategories()
	if len(allCats) != 3 || allCats[0] != "工作" || allCats[1] != "学习" || allCats[2] != "运营" {
		t.Fatalf("expected [工作 学习 运营] in botAllCategories(), got %v", allCats)
	}
	groups, categorized := a.groupBotsByCategory(a.bots.bots[1:])
	if !categorized || len(groups) != 3 || groups[0].name != "工作" || groups[1].name != "运营" || groups[2].name != botUncategorizedLabel {
		t.Fatalf("unexpected category groups: categorized=%v groups=%+v", categorized, groups)
	}
	if !a.botRenameCategory("工作", "项目") {
		t.Fatalf("expected botRenameCategory to succeed")
	}
	if a.bots.bots[1].Category != "项目" {
		t.Fatalf("expected WorkBot category renamed to 项目, got %q", a.bots.bots[1].Category)
	}
	if got := a.botSavedCategories(); len(got) != 2 || got[0] != "项目" || got[1] != "学习" {
		t.Fatalf("expected saved categories [项目 学习], got %v", got)
	}
	if !a.botDeleteCategory("项目") {
		t.Fatalf("expected botDeleteCategory to succeed")
	}
	if a.bots.bots[1].Category != "" {
		t.Fatalf("expected WorkBot category cleared after delete, got %q", a.bots.bots[1].Category)
	}
	if got := a.botSavedCategories(); len(got) != 1 || got[0] != "学习" {
		t.Fatalf("expected saved categories [学习], got %v", got)
	}
	magpieModel := "magpie:agy-cli/gemini-helium"
	if got := a.botRosterSubText(&api.BotProfile{Model: &magpieModel}); !strings.HasPrefix(got, "Pix · ") {
		t.Fatalf("expected botRosterSubText to start with 'Pix · ', got %q", got)
	}
	if got := a.etBotHarnessOfModel("pi-acp:magpie/agy-cli/gemini-helium"); got != "pi-acp" {
		t.Fatalf("expected pi-acp harness, got %q", got)
	}
	piOpts := a.etBotModelOptsForHarness("pi-acp")
	if len(piOpts) != 1 || piOpts[0].label != "Gemini Helium" {
		t.Fatalf("expected clean pi model label without magpie/, got %+v", piOpts)
	}
	if switched := a.etBotSwitchHarnessModel("codex-acp:agy-cli/gemini-helium", "pi-acp"); switched != "pi-acp:magpie/agy-cli/gemini-helium" {
		t.Fatalf("expected switched pi model key, got %q", switched)
	}
	if switched := a.etBotSwitchHarnessModel("pi-acp:magpie/agy-cli/gemini-helium", "codex-acp"); switched != "codex-acp:agy-cli/gemini-helium" {
		t.Fatalf("expected switched codex model key, got %q", switched)
	}
	if switched := a.etBotSwitchHarnessModel("pi-acp:magpie/agy-cli/gemini-helium", etHarnessAlma); switched != "magpie:agy-cli/gemini-helium" {
		t.Fatalf("expected switched alma model key, got %q", switched)
	}
	a.threads = []api.Thread{
		{ID: "orphan-room", Title: "产品研发群", Metadata: json.RawMessage(`{"botRoom":true}`)},
		{ID: "plain-chat", Title: "普通对话"},
	}
	vis := a.sbVisible()
	if len(vis) != 1 || a.threads[vis[0]].ID != "plain-chat" {
		t.Fatalf("expected orphan botRoom thread excluded from sbVisible in Pix mode; got %v", vis)
	}
	_ = i18n.Language()
}

func TestCleanClientOfflineErrorAndSettings(t *testing.T) {
	fxWithLang(t, "zh")
	a := New()
	a.SetEasyTierMode(true)
	a.backendErr = "未找到连接配置（~/.config/alma-easytier/client.json）"
	a.sw.tab, a.settingsTab = "general", "general"

	ttErr := ui.NewTester(func(c *ui.Context) {
		a.bkPanel(c, theme.Light())
	}, 960, 640)
	ttErr.Frame()
	for _, txt := range ttErr.Texts() {
		if strings.Contains(txt, "Alma") {
			t.Fatalf("expected no Alma text in offline bkPanel; found %q in %q", txt, ttErr.Texts())
		}
	}
	for _, req := range []string{"无法连接到 Pix 服务端", "重试", "网络配置", "打开日志"} {
		if !ttErr.HasText(req) {
			t.Fatalf("expected %q in offline bkPanel; texts=%q", req, ttErr.Texts())
		}
	}

	ttGen := ui.NewTester(a.SettingsView, 980, 760)
	ttGen.Frame()
	for _, req := range []string{"账号", "外观", "自动审核", "通用", "电脑", "密码箱", "用量", "更新"} {
		if !ttGen.HasText(req) {
			t.Fatalf("expected %q in offline general settings; texts=%q", req, ttGen.Texts())
		}
	}
	a.sw.tab, a.settingsTab = "computer", "computer"
	ttComp := ui.NewTester(a.SettingsView, 980, 760)
	ttComp.Frame()
	for _, req := range []string{"你的电脑", "Bot 的电脑", "网络连接与节点配置（EasyTier）"} {
		if !ttComp.HasText(req) {
			t.Fatalf("expected %q in offline computer settings; texts=%q", req, ttComp.Texts())
		}
	}
}

func TestCleanClientLiveScreenshots(t *testing.T) {
	outDir := os.Getenv("ALMA_CLEAN_CLIENT_SHOT_DIR")
	if outDir == "" {
		t.Skip("set ALMA_CLEAN_CLIENT_SHOT_DIR to render ultra-minimal Grok-Bot client screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, cfgPath, err := easytier.LoadActiveConfig()
	if err != nil || cfg == nil {
		t.Fatalf("LoadActiveConfig failed: cfg=%v err=%v", cfg, err)
	}
	tunnel, err := easytier.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("easytier.Start failed: %v", err)
	}
	defer tunnel.Stop()
	if err := tunnel.WaitReady(context.Background(), 40*time.Second); err != nil {
		t.Fatalf("tunnel.WaitReady failed: %v", err)
	}

	fxWithLang(t, "zh")
	t.Setenv("PIX_DISABLE_DEVICE_AGENT", "1")
	t.Setenv("PIX_ACCOUNTS_PATH", filepath.Join(t.TempDir(), "accounts.json"))
	a := New()
	posted := make(chan func(), 256)
	drain := func() {
		for {
			select {
			case fn := <-posted:
				fn()
			default:
				return
			}
		}
	}
	a.post = func(fn func()) {
		select {
		case posted <- fn:
		default:
		}
	}
	a.SetEasyTierMode(true)
	a.SetEasyTierController(&EasyTierController{
		Tunnel:     func() *easytier.Tunnel { return tunnel },
		ConfigPath: cfgPath,
		Config:     func() *easytier.Config { return cfg },
	})
	a.ConnectRemote(tunnel.LocalBaseURL())
	defer a.Close()

	waitCond := func(tt *ui.Tester, timeout time.Duration, fn func() bool) {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			drain()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			if fn == nil || fn() {
				break
			}
			time.Sleep(80 * time.Millisecond)
		}
		for i := 0; i < 35; i++ {
			drain()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	waitReady := func(tt *ui.Tester) {
		waitCond(tt, 15*time.Second, func() bool {
			return a.connected && a.modelsLoaded && a.threadsReady && len(a.models) >= 20 && a.bots.loaded
		})
	}
	savePNG := func(name string, tt *ui.Tester) {
		dest := filepath.Join(outDir, name)
		f, err := os.Create(dest)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		t.Logf("saved %s", dest)
	}

	// Create two temporary demo bots (one pinned) and restore clean live DB afterwards.
	ttMain := ui.NewTester(a.View, 1280, 820)
	ttMain.SetScale(2)
	waitReady(ttMain)
	if a.client == nil {
		t.Fatalf("a.client is nil after waitReady")
	}
	prevUI, _ := deepCopy(a.settingsTree["ui"]).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	stamp := time.Now().Format("150405")
	bot1, err := a.client.CreateBot(ctx, map[string]any{
		"name":     "调研助手",
		"slug":     "shot-research-" + stamp,
		"avatar":   "p:1",
		"category": "调研",
		"agentId":  "researcher",
		"model":    "claude-code-acp:agy-cli/gemini-helium",
		"soul":     "# 调研助手\n\n专注于搜集一手证据、对比方案优缺点，并输出简洁可执行的结论。\n\n- 优先引用来源\n- 保持中文表达清晰直接",
	})
	if err != nil {
		t.Fatalf("CreateBot demo 1 failed: %v", err)
	}
	bot2, err := a.client.CreateBot(ctx, map[string]any{
		"name":     "代码搭子",
		"slug":     "shot-coder-" + stamp,
		"avatar":   "p:2",
		"category": "开发",
		"agentId":  "developer",
		"model":    "codex-acp:local/qwen-coder",
		"soul":     "# 代码搭子\n\n负责实现功能、修复 Bug 并执行测试验证。",
	})
	if err != nil {
		_ = a.client.DeleteBot(ctx, bot1.ID)
		t.Fatalf("CreateBot demo 2 failed: %v", err)
	}
	bot3, err := a.client.CreateBot(ctx, map[string]any{
		"name":     "Pi 极客",
		"slug":     "shot-pi-" + stamp,
		"avatar":   "p:5",
		"category": "开发",
		"agentId":  "operator",
		"model":    "pi-acp:magpie/agy-cli/gemini-4-neon",
		"soul":     "# Pi 极客\n\n使用 Pi 极简编程引擎处理脚本、自动化与系统维护任务。",
	})
	if err != nil {
		_ = a.client.DeleteBot(ctx, bot1.ID)
		_ = a.client.DeleteBot(ctx, bot2.ID)
		t.Fatalf("CreateBot demo 3 failed: %v", err)
	}
	demoRoom, roomErr := a.client.CreateRoom(ctx, map[string]any{
		"title":        "产品研发群",
		"memberBotIds": []string{"alma", bot1.ID, bot2.ID},
	})
	if roomErr != nil {
		_ = a.client.DeleteBot(ctx, bot1.ID)
		_ = a.client.DeleteBot(ctx, bot2.ID)
		_ = a.client.DeleteBot(ctx, bot3.ID)
		t.Fatalf("CreateRoom demo failed: %v", roomErr)
	}
	origPinned := []string{}
	if raw, ok := prevUI["pinnedBots"].([]any); ok {
		for _, item := range raw {
			if s, ok := item.(string); ok {
				origPinned = append(origPinned, s)
			}
		}
	}
	origCats := []string{}
	if raw, ok := prevUI["botCategories"].([]any); ok {
		for _, item := range raw {
			if s, ok := item.(string); ok {
				origCats = append(origCats, s)
			}
		}
	}
	putUI := func(pinned, cats []string) {
		body, _ := json.Marshal(map[string]any{"ui": map[string]any{"pinnedBots": pinned, "botCategories": cats}})
		req, _ := http.NewRequest(http.MethodPut, tunnel.LocalBaseURL()+"/api/settings", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}
	defer func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanCancel()
		putUI(origPinned, origCats)
		if demoRoom != nil && demoRoom.ThreadID != "" {
			_ = a.client.DeleteRoom(cleanCtx, demoRoom.ThreadID, true)
		}
		_ = a.client.DeleteBot(cleanCtx, bot1.ID)
		_ = a.client.DeleteBot(cleanCtx, bot2.ID)
		_ = a.client.DeleteBot(cleanCtx, bot3.ID)
	}()
	putUI([]string{bot1.ID}, []string{"调研", "开发"})
	a.sbSaveLocalUI(map[string]any{"pinnedBots": []any{bot1.ID}, "botCategories": []any{"调研", "开发"}})
	a.botsRefresh()

	// 1. Ultra-minimal Grok-Bot Main window
	waitCond(ttMain, 10*time.Second, func() bool {
		return a.threadsReady && a.botByID(bot1.ID) != nil && a.botByID(bot2.ID) != nil && a.botByID(bot3.ID) != nil && len(a.bots.rooms) >= 1 && len(a.etBotHarnessOptions()) >= 4
	})
	if !a.threadsReady || len(a.models) < 20 || len(a.etBotHarnessOptions()) < 4 {
		t.Fatalf("app not fully loaded before main screenshot: threadsReady=%v models=%d harnesses=%d", a.threadsReady, len(a.models), len(a.etBotHarnessOptions()))
	}
	if ttMain.HasText("EasyTier") {
		t.Fatalf("expected EasyTier pill hidden in connected main window; texts=%q", ttMain.Texts())
	}
	if !ttMain.HasText("Pix") {
		t.Fatalf("expected Pix shown in main window; texts=%q", ttMain.Texts())
	}
	if !ttMain.HasText("连接应用") {
		t.Fatalf("expected 连接应用 shown in main window footer; texts=%q", ttMain.Texts())
	}
	hasSubtitle := false
	for _, txt := range ttMain.Texts() {
		if strings.Contains(txt, "Alma") || strings.Contains(strings.ToLower(txt), "xiaopi") {
			t.Fatalf("expected no Alma/xiaopi text in main window; found %q in %q", txt, ttMain.Texts())
		}
		if strings.Contains(txt, "Pix") && strings.Contains(txt, "剩下交给") {
			hasSubtitle = true
		}
	}
	if !hasSubtitle {
		t.Fatalf("expected hero subtitle referencing Pix in main window; texts=%q", ttMain.Texts())
	}
	for _, required := range []string{"开发", "群聊", "产品研发群"} {
		if !ttMain.HasText(required) {
			t.Fatalf("expected %q shown in categorized/rooms main window; texts=%q", required, ttMain.Texts())
		}
	}
	roomTitleCount := 0
	for _, txt := range ttMain.Texts() {
		if txt == "产品研发群" {
			roomTitleCount++
		}
	}
	if roomTitleCount != 2 {
		t.Fatalf("expected 产品研发群 rendered as a single row (button label + text = 2), got %d; texts=%q", roomTitleCount, ttMain.Texts())
	}
	savePNG("29-pix-grok-main.png", ttMain)

	// 2. In-window floating Settings modal -> 通用
	a.pixUI.auth.cfgLoaded = true
	a.pixUI.auth.cfg = api.PixAuthConfig{Enabled: true, RequireLogin: true, SMTPConfigured: true, FromEmail: "member@example.com", AllowlistCount: 3}
	a.pixUI.auth.account = &api.PixAccount{ID: "acc_demo", Email: "member@example.com", DisplayName: "Alice", Role: "member"}
	a.pixUI.auth.activeEmail = "member@example.com"
	a.pixUI.auth.saved = []pixSavedAccount{
		{Email: "member@example.com", DisplayName: "Alice", Token: "pix_demo_1"},
		{Email: "admin@example.com", DisplayName: "Admin", Token: "pix_demo_2"},
	}
	a.showSettings("general", "")
	waitCond(ttMain, 6*time.Second, func() bool { return a.settingsOpen })
	for _, required := range []string{"通用", "电脑", "密码箱", "用量", "更新", "账号", "桌面端支持多账号", "当前使用", "退出登录", "切换", "移除", "添加账号", "外观", "强调色", "自动审核", "Bot 与导入", "开始导入", "添加规则"} {
		if !ttMain.HasText(required) {
			t.Fatalf("expected %q in Grok-Bot settings general modal; texts=%q", required, ttMain.Texts())
		}
	}
	savePNG("30-pix-grok-settings-general.png", ttMain)

	// 2b. Clean Email OTP Login screen screenshot
	a.closeSettings()
	a.pixUI.auth.loginRequired = true
	a.pixUI.auth.step = "email"
	a.pixUI.auth.emailDraft = "member@example.com"
	waitCond(ttMain, 2*time.Second, nil)
	savePNG("39-pix-grok-login.png", ttMain)
	a.pixUI.auth.loginRequired = false

	// 3. In-window Settings modal -> 电脑
	a.pixUI.devices.localID = "dev_work"
	a.pixUI.devices.localName = "Work Mac"
	a.pixUI.devices.wsConnected = true
	a.pixUI.devices.loaded = true
	a.pixUI.devices.computerLoaded = true
	a.pixUI.devices.computer = api.PixComputerStatus{
		Hostname:       "alma-server",
		OS:             "linux",
		Arch:           "arm64",
		UptimeSec:      14820,
		DiskFreeBytes:  286 * 1024 * 1024 * 1024,
		DiskTotalBytes: 512 * 1024 * 1024 * 1024,
		BwrapEnabled:   true,
		VNCAvailable:   true,
		OnlineDevices:  2,
		TotalDevices:   3,
		RoutingDeviceID:    "dev_work",
		RoutingDeviceName:  "Work Mac",
		EgressBlockedCount: 3,
	}
	a.pixUI.devices.list = []api.PixDevice{
		{ID: "dev_work", Name: "Work Mac", Platform: "darwin", Arch: "arm64", AppVersion: "0.4.3201", ExecPolicy: "ask", RouteTraffic: true, EgressConnected: true, Online: true, LastSeenAt: time.Now().UnixMilli()},
		{ID: "dev_studio", Name: "Studio Mac", Platform: "darwin", Arch: "arm64", AppVersion: "0.4.3201", ExecPolicy: "always", Online: true, LastSeenAt: time.Now().UnixMilli()},
		{ID: "dev_laptop", Name: "MacBook Air", Platform: "darwin", Arch: "arm64", AppVersion: "0.4.3200", ExecPolicy: "never", Online: false, LastSeenAt: time.Now().Add(-2 * time.Hour).UnixMilli()},
	}
	a.showSettings("computer", "")
	waitCond(ttMain, 6*time.Second, func() bool { return a.sw.tab == "computer" })
	for _, required := range []string{"你的电脑", "Bot 的电脑", "在此电脑上运行命令", "管理设备（3）", "Studio Mac", "重置浏览器环境"} {
		if !ttMain.HasText(required) {
			t.Fatalf("expected %q in Grok-Bot settings computer modal; texts=%q", required, ttMain.Texts())
		}
	}
	savePNG("31-pix-grok-settings-computer.png", ttMain)
	a.closeSettings()

	// 3b. Cross-device approval banner overlay screenshot
	a.pixUI.devices.pending = []api.PixDeviceApproval{
		{ExecID: "exec_demo", DeviceID: "dev_studio", DeviceName: "Studio Mac", Command: "ls -la ~/Projects && git status -s", Cwd: "~/Projects", RequestedBy: "Pix", ExpiresAt: time.Now().Add(105 * time.Second).UnixMilli()},
	}
	waitCond(ttMain, 2*time.Second, nil)
	savePNG("37-pix-grok-device-approval.png", ttMain)

	// 3c. Docked right-hand Bot Computer preview + inline approval card above composer
	a.pixOpenVNC()
	waitCond(ttMain, 6*time.Second, func() bool { return a.pixUI.vnc.open && a.pixUI.vnc.docked && a.pixUI.vnc.status != nil })
	savePNG("38-pix-grok-docked-preview-and-approval.png", ttMain)
	a.pixCloseVNC()
	a.pixUI.devices.pending = nil

	// 4. In-window Bot Details modal on 调研助手
	a.pixOpenBotDetails(bot1.ID)
	st := pageState[botsSettingsState](&a.sw, "bots")
	st.editPickerOpen = true
	waitCond(ttMain, 6*time.Second, func() bool { return a.pixUI.botDetailsID == bot1.ID })
	for _, required := range []string{"调研助手", "基础与灵魂", "定时任务", "记忆", "成果与页面"} {
		if !ttMain.HasText(required) {
			t.Fatalf("expected %q in Grok-Bot details modal; texts=%q", required, ttMain.Texts())
		}
	}
	savePNG("32-pix-grok-bot-details.png", ttMain)

	// 4b. Persistent Pages tab (live PUT -> render -> DELETE cleanup)
	pageSlug := "weekly-report"
	if _, err := a.client.PutBotPage(ctx, bot1.ID, pageSlug, "# 每周调研摘要\n\n本周重点已完成一手资料汇总与竞品对比。\n"); err != nil {
		t.Fatalf("PutBotPage failed: %v", err)
	}
	defer func() {
		cCtx, cCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cCancel()
		_ = a.client.DeleteBotPage(cCtx, bot1.ID, pageSlug)
	}()
	a.pixUI.botDetailsTab = "pages"
	pgSt := a.pixBotPages(bot1.ID)
	a.pixLoadBotPages(pgSt)
	waitCond(ttMain, 8*time.Second, func() bool { return len(pgSt.pages) >= 1 && !pgSt.loading })
	a.pixOpenBotPage(pgSt, pageSlug)
	waitCond(ttMain, 6*time.Second, func() bool { return pgSt.openSlug == pageSlug })
	for _, required := range []string{"持久页面（Pages）", "每周调研摘要", "工作区成果文件"} {
		if !ttMain.HasText(required) {
			t.Fatalf("expected %q in bot pages tab; texts=%q", required, ttMain.Texts())
		}
	}
	savePNG("34-pix-grok-bot-pages.png", ttMain)
	a.pixUI.botDetailsID = ""

	// 5. In-window 连接应用 modal (plugin marketplace)
	a.pixOpenApps()
	plSt := pageState[plState](&a.sw, "plugins")
	plSt.tab = "marketplace"
	waitCond(ttMain, 15*time.Second, func() bool {
		return plSt.loaded && plSt.mkAsked && !plSt.mkLoading && (len(plSt.market) > 0 || plSt.mkErr != "")
	})
	if len(plSt.market) == 0 {
		t.Fatalf("expected marketplace plugins loaded; err=%q", plSt.mkErr)
	}
	if !ttMain.HasText("连接应用") {
		t.Fatalf("expected 连接应用 modal title; texts=%q", ttMain.Texts())
	}
	savePNG("33-pix-grok-apps.png", ttMain)
	a.pixUI.appsOpen = false

	// 6. Enhanced Vault tab (密码箱)
	a.showSettings("secrets", "")
	waitCond(ttMain, 6*time.Second, func() bool { return a.settingsOpen && a.sw.tab == "secrets" })
	for _, required := range []string{"全部", "网站登录", "API 密钥", "联系信息", "加密凭据库（只写不回显）"} {
		if !ttMain.HasText(required) {
			t.Fatalf("expected %q in Vault tab; texts=%q", required, ttMain.Texts())
		}
	}
	savePNG("35-pix-grok-vault.png", ttMain)
	a.closeSettings()

	// 7. Cloud VNC Browser Takeover modal
	a.pixOpenVNC()
	a.pixUI.vnc.docked = false
	waitCond(ttMain, 6*time.Second, func() bool { return a.pixUI.vnc.open && a.pixUI.vnc.status != nil })
	for _, required := range []string{"云端实时浏览器（VNC 接管）", "启动并接管浏览器"} {
		if !ttMain.HasText(required) {
			t.Fatalf("expected %q in live VNC modal; texts=%q", required, ttMain.Texts())
		}
	}
	savePNG("36-pix-grok-vnc.png", ttMain)
	a.pixCloseVNC()
}
