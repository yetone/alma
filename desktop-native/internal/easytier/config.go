package easytier

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Config struct {
	Enabled       bool     `json:"enabled"`
	Hostname      string   `json:"hostname"`
	NetworkName   string   `json:"networkName"`
	NetworkSecret string   `json:"networkSecret"`
	Peers         []string `json:"peers"`
	TargetAddr    string   `json:"targetAddr"`
	AuthUsername  string   `json:"authUsername"`
	AuthPassword  string   `json:"authPassword"`
	Listeners     []string `json:"listeners"`
	UpdateURL     string   `json:"updateUrl,omitempty"`
}

var (
	hostSanitizeRE = regexp.MustCompile(`[^a-zA-Z0-9-]+`)
	secretTOMLRE   = regexp.MustCompile(`(?im)(network_secret\s*=\s*)("[^"]*"|'[^']*'|[^\s#]+)`)
	secretKVRE     = regexp.MustCompile(`(?i)(network_secret["']?\s*[:=]\s*["']?)([^"',\s}]+)`)
	basicAuthRE    = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?Basic\s+)([A-Za-z0-9+/=]+)`)
)

func RedactSecrets(line string) string {
	out := secretTOMLRE.ReplaceAllString(line, `${1}"<REDACTED>"`)
	out = secretKVRE.ReplaceAllString(out, `${1}<REDACTED>`)
	out = basicAuthRE.ReplaceAllString(out, `${1}<REDACTED>`)
	return out
}

func DefaultHostname() string {
	raw, err := os.Hostname()
	if err != nil || strings.TrimSpace(raw) == "" {
		return "mac-pix-client"
	}
	clean := strings.Trim(strings.ToLower(hostSanitizeRE.ReplaceAllString(raw, "-")), "-")
	if clean == "" {
		return "mac-pix-client"
	}
	if len(clean) > 48 {
		clean = strings.TrimRight(clean[:48], "-")
	}
	return clean + "-pix"
}

func bundledResourcePath(rel string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "..", "Resources", "easytier", rel)
}

func hasBundledCore() bool {
	p := bundledResourcePath("easytier-core")
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func FindCoreBin() (string, error) {
	if v := strings.TrimSpace(os.Getenv("ALMA_EASYTIER_CORE_BIN")); v != "" {
		if info, err := os.Stat(v); err == nil && !info.IsDir() {
			return v, nil
		}
		return "", fmt.Errorf("ALMA_EASYTIER_CORE_BIN not found: %s", v)
	}
	if p := bundledResourcePath("easytier-core"); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	if found, err := exec.LookPath("easytier-core"); err == nil {
		return found, nil
	}
	return "", errors.New("bundled easytier-core binary not found")
}

func FindCLIBin() string {
	if v := strings.TrimSpace(os.Getenv("ALMA_EASYTIER_CLI_BIN")); v != "" {
		if info, err := os.Stat(v); err == nil && !info.IsDir() {
			return v
		}
	}
	if p := bundledResourcePath("easytier-cli"); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	if found, err := exec.LookPath("easytier-cli"); err == nil {
		return found
	}
	return ""
}

func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("cannot resolve user home directory")
	}
	return filepath.Join(home, ".config", "alma-easytier", "client.json"), nil
}

func SaveConfig(path string, cfg *Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(path) == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return err
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

func LoadActiveConfig() (*Config, string, error) {
	candidates := make([]string, 0, 3)
	explicit := false
	bundledPath := bundledResourcePath("client.json")
	defPath, _ := DefaultConfigPath()
	if envPath := strings.TrimSpace(os.Getenv("ALMA_EASYTIER_CLIENT_CONFIG")); envPath != "" {
		candidates = append(candidates, envPath)
		explicit = true
	}
	if explicit || os.Getenv("ALMA_EASYTIER_MODE") == "1" || hasBundledCore() {
		if defPath != "" {
			candidates = append(candidates, defPath)
		}
		if bundledPath != "" {
			candidates = append(candidates, bundledPath)
		}
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, path, fmt.Errorf("failed reading EasyTier config %s: %w", path, err)
		}
		var cfg Config
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, path, fmt.Errorf("invalid EasyTier config JSON in %s: %w", path, err)
		}
		if !cfg.Enabled {
			return nil, path, nil
		}
		if strings.TrimSpace(cfg.Hostname) == "" {
			cfg.Hostname = DefaultHostname()
		}
		if err := cfg.Validate(); err != nil {
			return nil, path, fmt.Errorf("invalid EasyTier config in %s: %w", path, err)
		}
		if bundledPath != "" && path == bundledPath && defPath != "" {
			_ = SaveConfig(defPath, &cfg)
			return &cfg, defPath, nil
		}
		return &cfg, path, nil
	}
	if explicit {
		return nil, candidates[0], fmt.Errorf("EasyTier config not found: %s", candidates[0])
	}
	if os.Getenv("ALMA_EASYTIER_MODE") == "1" || hasBundledCore() {
		return nil, defPath, errors.New("未找到连接配置（~/.config/alma-easytier/client.json）")
	}
	return nil, "", nil
}

func (c *Config) Validate() error {
	if c == nil {
		return errors.New("config is nil")
	}
	if strings.TrimSpace(c.NetworkName) == "" {
		return errors.New("networkName is required")
	}
	if len(c.Peers) == 0 {
		return errors.New("at least one peer URI is required")
	}
	for _, peer := range c.Peers {
		if strings.TrimSpace(peer) == "" {
			return errors.New("peer URI cannot be empty")
		}
	}
	if strings.TrimSpace(c.TargetAddr) == "" {
		return errors.New("targetAddr is required")
	}
	return nil
}

func RenderRuntimeTOML(cfg *Config, fwdPort int) string {
	hostname := strings.TrimSpace(cfg.Hostname)
	if hostname == "" {
		hostname = DefaultHostname()
	}
	var b strings.Builder
	b.WriteString("instance_name = \"alma-client\"\n")
	b.WriteString("hostname = " + strconv.Quote(hostname) + "\n")
	b.WriteString("dhcp = true\n")
	if len(cfg.Listeners) == 0 {
		b.WriteString("listeners = []\n\n")
	} else {
		b.WriteString("listeners = [\n")
		for _, listener := range cfg.Listeners {
			b.WriteString("  " + strconv.Quote(listener) + ",\n")
		}
		b.WriteString("]\n\n")
	}
	b.WriteString("[network_identity]\n")
	b.WriteString("network_name = " + strconv.Quote(cfg.NetworkName) + "\n")
	if cfg.NetworkSecret != "" {
		b.WriteString("network_secret = " + strconv.Quote(cfg.NetworkSecret) + "\n")
	}
	b.WriteString("\n")
	for _, peer := range cfg.Peers {
		b.WriteString("[[peer]]\n")
		b.WriteString("uri = " + strconv.Quote(peer) + "\n\n")
	}
	b.WriteString("[[port_forward]]\n")
	b.WriteString("proto = \"tcp\"\n")
	b.WriteString("bind_addr = " + strconv.Quote(fmt.Sprintf("127.0.0.1:%d", fwdPort)) + "\n")
	b.WriteString("dst_addr = " + strconv.Quote(cfg.TargetAddr) + "\n\n")
	b.WriteString("[flags]\n")
	b.WriteString("no_tun = true\n")
	b.WriteString("use_smoltcp = true\n")
	b.WriteString("latency_first = true\n")
	b.WriteString("enable_quic_proxy = true\n")
	b.WriteString("multi_thread = true\n")
	return b.String()
}
