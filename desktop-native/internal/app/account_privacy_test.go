package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestMaskAccountEmail(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"a@example.com", "*@example.com"},
		{"ab@example.com", "a***@example.com"},
		{"abc@example.com", "a***c@example.com"},
		{"alex.rivera@example.com", "al***a@example.com"},
		{"jordan.chen@example.com", "jo***n@example.com"},
		{"me@example.com", "m***@example.com"},
		{"张三测试@example.com", "张三***试@example.com"},
		{"short", "sh***t"},
		{"abc", "abc"},
	}
	for _, tc := range cases {
		if got := maskAccountEmail(tc.in); got != tc.want {
			t.Errorf("maskAccountEmail(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestQuotaPanelManyAccounts(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	store, path := filepath.Join(t.TempDir(), "local.json"), cvLocalPath
	cvLocalPath = func() string { return store }
	t.Cleanup(func() { localFiles.flush(); cvLocalPath = path })

	var accounts []api.QuotaAccount
	for i := 1; i <= 10; i++ {
		accounts = append(accounts, api.QuotaAccount{
			ID:       fmt.Sprintf("agy:%d", i),
			Provider: "agy",
			Label:    fmt.Sprintf("Agy-%02d", i),
			GatewayQuotaCard: api.GatewayQuotaCard{
				Name:    "Antigravity",
				Account: fmt.Sprintf("user%02d@example.com", i),
				Windows: []api.GatewayQuotaWindow{
					{Name: "Weekly", Group: "Gemini Models", Used: float64(i * 5)},
					{Name: "5 hours", Group: "Gemini Models", Used: float64(i * 3)},
				},
			},
		})
	}
	for i := 1; i <= 6; i++ {
		accounts = append(accounts, api.QuotaAccount{
			ID:       fmt.Sprintf("claude:%d", i),
			Provider: "claude",
			Label:    fmt.Sprintf("Claude-%02d", i),
			GatewayQuotaCard: api.GatewayQuotaCard{
				Name:    "Claude",
				Account: fmt.Sprintf("claude%02d@work.io", i),
				Windows: []api.GatewayQuotaWindow{{Name: "5 hours", Used: float64(i * 10)}},
			},
		})
	}
	for i := 1; i <= 4; i++ {
		accounts = append(accounts, api.QuotaAccount{
			ID:       fmt.Sprintf("codex:%d", i),
			Provider: "codex",
			Label:    fmt.Sprintf("Codex-%02d", i),
			GatewayQuotaCard: api.GatewayQuotaCard{
				Name:    "Codex",
				Account: fmt.Sprintf("codex%02d@dev.io", i),
				Windows: []api.GatewayQuotaWindow{{Name: "7 days", Used: float64(i * 12)}},
			},
		})
	}

	a := New()
	defer a.Close()
	a.sb.quota.open = true
	f := &quotaFrom{accounts: accounts, at: time.Now()}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(500).Height(620).Justify(ui.End).Padding(16).Children(func() {
			row := ui.Row(c).Width(260).Height(36)
			row.Children(func() {
				a.quotaMarks(c, a.palette(c), f, 260, 40)
			})
		})
	}, 500, 620)
	for range 12 {
		tt.Advance(25 * time.Millisecond)
		tt.Frame()
	}

	// Compact mode: 20 accounts -> count badge, vendor filter pills, masked emails, collapsed by default (no "Gemini Models" expanded yet).
	for _, want := range []string{"Quota left", "20", "All 20", "Antigravity 10", "Claude 6", "Codex 4"} {
		if !tt.HasText(want) {
			t.Errorf("20-account panel missing %q; texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("user01@example.com") || tt.HasText("claude01@work.io") {
		t.Errorf("emails must be masked by default; texts=%v", tt.Texts())
	}
	if slices.Contains(tt.Texts(), "Gemini Models") {
		t.Errorf("20-account panel should start collapsed in compact mode; texts=%v", tt.Texts())
	}

	// Click vendor filter pill "Antigravity 10" and then expand all.
	if err := tt.Click("Antigravity 10"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		tt.Frame()
	}
	if a.sb.quota.vendor != "agy" {
		t.Fatalf("vendor filter = %q, want agy", a.sb.quota.vendor)
	}
	if !tt.HasText("Agy-01 · us***1@example.com") {
		t.Errorf("expected masked Agy-01 row, got %v", tt.Texts())
	}
	if err := tt.Click("Expand all"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		tt.Frame()
	}
	if !tt.HasText("Gemini Models") {
		t.Errorf("expected Gemini Models after Expand all; texts=%v", tt.Texts())
	}
}
