package providers

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/yetone/alma/server-go/internal/acproutes"
)

// AgyQuotaProfiles returns enabled, isolated Windows logins. A bare second
// 'agy acp' uses the same keyring and must not duplicate the default card.
func (s *Service) AgyQuotaProfiles(ctx context.Context) []acproutes.AgyProfile {
	db, err := s.db()
	if err != nil {
		return nil
	}
	rows, err := db.QueryContext(ctx, `select id, name, acp_command, acp_args, acp_env from providers
		where type='acp' and enabled=1 and acp_env is not null order by created_at, id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var profiles []acproutes.AgyProfile
	for rows.Next() {
		var p acproutes.AgyProfile
		var cmd, args, env string
		if rows.Scan(&p.ID, &p.Name, &cmd, &args, &env) != nil {
			continue
		}
		if dir, data, ok := agyDirectories(cmd, args, env); ok {
			p.Dir, p.Data = dir, data
			if p.Valid() {
				profiles = append(profiles, p)
			}
		}
	}
	if rows.Err() != nil {
		return nil
	}
	return profiles
}

func agyDirectories(cmd, args, env string) (string, string, bool) {
	var argv []string
	var vars map[string]string
	base := strings.ToLower(filepath.Base(cmd))
	if (base != "agy" && base != "agy.exe") || json.Unmarshal([]byte(args), &argv) != nil ||
		len(argv) == 0 || argv[0] != "acp" || json.Unmarshal([]byte(env), &vars) != nil {
		return "", "", false
	}
	var home string
	var fileStore bool
	for k, v := range vars {
		switch strings.ToUpper(k) {
		case "GEMINI_HOME":
			if home != "" || v == "" {
				return "", "", false
			}
			home = v
		case "AGY_CLI_FORCE_FILE_TOKEN_STORAGE":
			if v != "1" {
				return "", "", false
			}
			fileStore = true
		}
	}
	if !fileStore || home == "" {
		return "", "", false
	}
	dir, data := "", "antigravity-cli"
	for i := 1; i < len(argv); i++ {
		flag, value, eq := strings.Cut(argv[i], "=")
		if flag != "--gemini-dir" && flag != "--app-data-dir" {
			continue
		}
		if !eq {
			i++
			if i == len(argv) {
				return "", "", false
			}
			value = argv[i]
		}
		if flag == "--gemini-dir" {
			dir = filepath.Clean(value)
		} else {
			data = value
		}
	}
	return dir, data, strings.EqualFold(dir, filepath.Clean(home))
}
