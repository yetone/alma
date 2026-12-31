/**
 * [INPUT]: 使用内存中的 HTTP 响应和隔离目录。
 * [OUTPUT]: 验证校验失败、重试、共享文件生命周期和语言映射。
 * [POS]: 测试资源安装，不联网或加载真实模型。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package tinyasr

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVerifiedInstall(t *testing.T) {
	dir := t.TempDir()
	const good = "model data"
	asset := Asset{"test.tzf.gz", fmt.Sprintf("%x", sha256.Sum256([]byte(good))), int64(len(good))}
	count := 0
	body := ""
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != source+"models/"+asset.Name || r.Header.Get("Accept-Encoding") != "identity" {
			t.Fatal(r.URL, r.Header)
		}
		count++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	run := func() error { return asset.install(context.Background(), client, dir, func(int64) {}) }
	for _, bad := range []string{"short", "wrong data", good + "x"} {
		body = bad
		if err := run(); err == nil {
			t.Fatal("accepted", bad)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
	body = good
	for range 2 {
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	if count != 4 || !asset.present(dir) {
		t.Fatal(count)
	}
	if err := os.WriteFile(filepath.Join(dir, asset.Name), []byte("wrong data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil || count != 5 {
		t.Fatalf("repair: %v (%d requests)", err, count)
	}
}

func TestSharedAssets(t *testing.T) {
	if _, ok := ForLanguage("../../bad"); ok {
		t.Fatal("unknown language accepted")
	}
	dir := t.TempDir()
	zh, _ := ForLanguage("zh-Hans")
	traditional, _ := ForLanguage("zh-Hant")
	en, _ := ForLanguage("en")
	for _, a := range append(zh.Files(), en.Model) {
		file, err := os.Create(filepath.Join(dir, a.Name))
		if err != nil {
			t.Fatal(err)
		}
		if err = file.Truncate(a.Size); err != nil {
			t.Fatal(err)
		}
		file.Close()
	}
	if !traditional.Installed(dir) {
		t.Fatal("traditional Chinese should share the Mandarin pack")
	}
	if err := zh.Remove(dir); err != nil || !en.Installed(dir) || traditional.Installed(dir) {
		t.Fatal(err)
	}
	if err := en.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
