/**
 * [INPUT]: 语言代码、桌面数据目录和遵循代理设置的 HTTP 客户端。
 * [OUTPUT]: 解析语言包，校验、安装和删除本地文件，嵌入 Worker。
 * [POS]: 为语音设置和听写共用的本地资源清单。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package tinyasr

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

//go:embed worker.cjs
var Worker string

const source = "https://raw.githubusercontent.com/dkaraush/tinyasr/c2e03f26442ab2e4b9e14c3919a85eede2f86d84/"

type Asset struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"-"`
}

var runtime = Asset{"tinyasr.wasm", "feaf674f85b66ff80243397f3c10f103d5eef92ffae277490601ea45af2eb0e7", 885977}
var vad = Asset{"silero_vad.onnx.gz", "4f4fd094f7d05a852d037c5c190c91fd2c0b87047f4f788da63ad7322e7fbc13", 1936861}

type Pack struct {
	Model     Asset
	Languages []string
}

var packs = []Pack{
	{Asset{"zh.tzf.gz", "5c381dab6ed388ac485c957835e3fe0d67edaebf00c98163b0666dabab478eea", 37248441}, []string{"zh-Hans", "zh-Hant"}},
	{Asset{"yue.tzf.gz", "8e7cce5aed5c546930259bb7f0eb5073b72194c2a403775b5b30e00c32fec29e", 39728127}, []string{"yue"}},
	{Asset{"en-ru-uk.tzf.gz", "5215d4e6c90b9c119f1267862d83833ba5b6ea9c28c5df4ebefe4265e26f2f53", 33400935}, []string{"en", "ru", "uk"}},
	{Asset{"ja.tzf.gz", "a45ae9ceefd835f445129186d305162ee40a2c7603b2c8bd762e4a51cbb303d7", 38764152}, []string{"ja"}},
	{Asset{"ko.tzf.gz", "90628502ceb88b0d06f7d47a0d01f2a2c5be7ff5df940050c8a58837396a24f0", 37771646}, []string{"ko"}},
	{Asset{"fr-de.tzf.gz", "bad824503ae2250abab9004e36e863746e540209e01200a2294314e185a6b226", 32274593}, []string{"fr", "de"}},
	{Asset{"en-es-it-pt.tzf.gz", "7f2dcfcf16abd076769291aff538afa48ae08697c1ec69b90c7b9896f28b2e20", 32201841}, []string{"es", "it", "pt"}},
	{Asset{"tr-az.tzf.gz", "84120b4649fa4d0d44888ef149d03cac9e4cdfd895d3dd17739f07cc63c85f67", 31313514}, []string{"tr", "az"}},
	{Asset{"vi.tzf.gz", "3181dd5e2382c447fb09e204b90dd43f5cf93d44dab32ee20bb2b162cee139bb", 36794081}, []string{"vi"}},
}

func ForLanguage(code string) (Pack, bool) {
	for _, p := range packs {
		if slices.Contains(p.Languages, code) {
			return p, true
		}
	}
	return Pack{}, false
}

func (p Pack) Files() []Asset { return []Asset{runtime, vad, p.Model} }

func (a Asset) present(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, a.Name))
	return err == nil && info.Mode().IsRegular() && info.Size() == a.Size
}

func (p Pack) Installed(dir string) bool {
	return p.Model.present(dir) && runtime.present(dir) && vad.present(dir)
}

// 共享运行时和静音检测模型由最后一个语言包一并移除。
func (p Pack) Remove(dir string) error {
	if err := os.Remove(filepath.Join(dir, p.Model.Name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, other := range packs {
		if other.Model.present(dir) {
			return nil
		}
	}
	for _, a := range []Asset{runtime, vad} {
		if err := os.Remove(filepath.Join(dir, a.Name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (p Pack) Install(ctx context.Context, client *http.Client, dir string, progress func(int)) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	total := runtime.Size + vad.Size + p.Model.Size
	var done int64
	last := -1
	for _, file := range p.Files() {
		if err := file.install(ctx, client, dir, func(n int64) {
			pct := int(100 * (done + n) / total)
			if pct != last {
				progress(pct)
				last = pct
			}
		}); err != nil {
			return fmt.Errorf("%s: %w", file.Name, err)
		}
		done += file.Size
	}
	return nil
}

func (a Asset) install(ctx context.Context, client *http.Client, dir string, progress func(int64)) error {
	dest := filepath.Join(dir, a.Name)
	if a.present(dir) {
		if data, err := os.ReadFile(dest); err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == a.SHA256 {
			progress(a.Size)
			return nil
		}
	}
	group := "models/"
	if a == runtime {
		group = "web/"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source+group+a.Name, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	f, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	var written int64
	dst := io.MultiWriter(f, sum, progressWriter(func(n int) { written += int64(n); progress(min(written, a.Size)) }))
	n, err := io.Copy(dst, io.LimitReader(res.Body, a.Size+1))
	if err != nil {
		return err
	}
	if n != a.Size || fmt.Sprintf("%x", sum.Sum(nil)) != a.SHA256 {
		return fmt.Errorf("TinyASR: checksum mismatch")
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}

type progressWriter func(int)

func (p progressWriter) Write(b []byte) (int, error) {
	p(len(b))
	return len(b), nil
}
