package server

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver"
)

func TestAutoReviewPromptAndVaultMetadata(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT)`,
		`CREATE TABLE secrets (name TEXT PRIMARY KEY, encrypted_value TEXT, note TEXT, env INTEGER)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	srv := &Server{db: db}
	ctx := context.Background()

	defBlock := srv.autoReviewPromptBlock(ctx)
	if !strings.Contains(defBlock, "AUTO-REVIEW PERSONAL RULES") || !strings.Contains(defBlock, "发送外部邮件或 IM 消息") {
		t.Fatalf("expected default auto-review rules, got %q", defBlock)
	}

	_, err = db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', ?)`,
		`{"ui":{"autoReview":{"enabled":true,"rules":[{"id":"r1","text":"生产发布前先询问","action":"ask"},{"id":"r2","text":"本地构建与单测","action":"allow"}]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	customBlock := srv.autoReviewPromptBlock(ctx)
	if !strings.Contains(customBlock, "生产发布前先询问") || !strings.Contains(customBlock, "本地构建与单测") || !strings.Contains(customBlock, "ASK FIRST always wins") {
		t.Fatalf("unexpected custom auto-review block: %q", customBlock)
	}

	_, _ = db.Exec(`UPDATE app_settings SET settings_data = ? WHERE id = 'default'`,
		`{"ui":{"autoReview":{"enabled":false,"rules":[{"id":"r1","text":"ignored","action":"ask"}]}}}`)
	if got := srv.autoReviewPromptBlock(ctx); got != "" {
		t.Fatalf("expected empty prompt block when disabled, got %q", got)
	}

	_, err = db.Exec(`INSERT INTO secrets (name, encrypted_value, note, env) VALUES
		('GH_TOKEN', 'SUPER_SECRET_NEVER_PRINT', 'GitHub API token', 1),
		('VAULT_LOGIN_EXAMPLE', 'TOP_SECRET_PASSWORD', 'vault:login|example.com|alice@example.com', 0),
		('VAULT_CONTACT_HOME', 'SECRET_PHONE', 'vault:contact|家庭地址', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	vBlock := srv.vaultMetadataPromptBlock(ctx)
	for _, bad := range []string{"SUPER_SECRET_NEVER_PRINT", "TOP_SECRET_PASSWORD", "SECRET_PHONE"} {
		if strings.Contains(vBlock, bad) {
			t.Fatalf("vault prompt leaked secret value %q", bad)
		}
	}
	for _, want := range []string{"GH_TOKEN", "env $GH_TOKEN", "[Login] example.com (alice@example.com)", "[Contact] 家庭地址"} {
		if !strings.Contains(vBlock, want) {
			t.Fatalf("expected %q in vault prompt block: %q", want, vBlock)
		}
	}

	if pg := pixPagesPromptBlock("/tmp/bot-mem"); !strings.Contains(pg, "/tmp/bot-mem/pages") {
		t.Fatalf("expected pages dir in prompt block, got %q", pg)
	}
}
