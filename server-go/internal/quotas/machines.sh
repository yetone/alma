# What is left on the agents' logins of the computer this runs on, one marked
# line each. R: the person asked just now; ASK: Codex and Antigravity may be
# asked, by their own programs. Claude is not: only what Claude Code noted
# itself is read. No login leaves this computer: only its numbers, its address
# and its account's id do.
LC_ALL=C; export LC_ALL
p() { sed "s/^/@@alma-quota $1 /"; }
within() {
  n=$1; shift
  "$@" </dev/null 2>/dev/null & w=$!
  (sleep "$n"; kill "$w") >/dev/null 2>&1 & k=$!
  wait "$w" 2>/dev/null
  kill "$k" 2>/dev/null
}
codex_own_provider() {
  awk -v want="$2" '
    function trim(s) { sub(/^[ \t\r]+/, "", s); sub(/[ \t\r]+$/, "", s); return s }
    function strip_comment(s, i, c, q, esc, out) {
      q = ""; esc = 0; out = ""
      for (i = 1; i <= length(s); i++) {
        c = substr(s, i, 1)
        if (esc) { out = out c; esc = 0; continue }
        if (q == "\"" && c == "\\") { out = out c; esc = 1; continue }
        if (q != "") { out = out c; if (c == q) q = ""; continue }
        if (c == "\"" || c == "'"'"'") { q = c; out = out c; continue }
        if (c == "#") break
        out = out c
      }
      return out
    }
    function unquote(s, q) {
      s = trim(s)
      if (length(s) >= 2) {
        q = substr(s, 1, 1)
        if ((q == "\"" || q == "'"'"'") && substr(s, length(s), 1) == q) {
          return substr(s, 2, length(s) - 2)
        }
      }
      return s
    }
    {
      line = trim(strip_comment($0))
      if (line == "") next
      if (substr(line, 1, 2) == "[[") { in_sec = 0; next }
      if (substr(line, 1, 1) == "[" && substr(line, length(line), 1) == "]") {
        sec = trim(substr(line, 2, length(line) - 2))
        in_sec = 0
        if (substr(sec, 1, 16) == "model_providers.") {
          rest = trim(substr(sec, 17))
          if (unquote(rest) == want && (substr(rest, 1, 1) == "\"" || substr(rest, 1, 1) == "'"'"'" || index(rest, ".") == 0)) {
            in_sec = 1
          }
        }
        next
      }
      if (!in_sec) next
      eq = index(line, "=")
      if (eq == 0) next
      k = trim(substr(line, 1, eq - 1))
      v = trim(substr(line, eq + 1))
      if (k == "requires_openai_auth") {
        auth = (v == "true") ? 1 : 0
      } else if (k == "env_key") {
        if (unquote(v) != "") bad = 1
      } else if (k == "base_url") {
        u = tolower(unquote(v))
        if (u != "" && u !~ /^https:\/\/(api\.openai\.com|chatgpt\.com|chat\.openai\.com)(:[0-9]+)?(\/.*)?$/) bad = 1
      }
    }
    END { exit (auth == 1 && !bad) ? 0 : 1 }
  ' "$1" 2>/dev/null
}

h=${CODEX_HOME:-$HOME/.codex}
a=$(sed -n 's/.*"account_id" *: *"\([A-Za-z0-9_-]*\)".*/\1/p' "$h/auth.json" 2>/dev/null | head -n 1)
if [ -d "$h/sessions" ]; then
  [ -z "$a" ] || echo "$a" | p codex-login
  find "$h/sessions" -type f -name 'rollout-*.jsonl' -mtime -7 -exec ls -t {} + 2>/dev/null | head -n 5 | while IFS= read -r f; do
    m=$(head -c 65536 "$f" | grep -o '"model_provider" *: *"[^"]*"' | head -n 1)
    case $m in
      ''|*'"openai"') ;;
      *)
        mp=$(printf '%s' "$m" | sed 's/.*"model_provider" *: *"\([^"]*\)".*/\1/')
        [ -f "$h/config.toml" ] && codex_own_provider "$h/config.toml" "$mp" || continue
        ;;
    esac
    tail -c 262144 "$f" | grep '"rate_limits"' | grep '"token_count"' | awk 'length($0) < 16384' | tail -n 4 | p codex
  done
fi
if [ -n "$ASK" ] && [ -n "$a" ] && command -v codex >/dev/null 2>&1; then
  used=$(find "$h/sessions" -type f -name 'rollout-*.jsonl' -mtime -7 2>/dev/null | head -n 1)
  now=$(find "$h/sessions" -type f -name 'rollout-*.jsonl' -mmin -15 2>/dev/null | head -n 1)
  if [ -n "$R" ] || { [ -n "$used" ] && [ -z "$now" ]; }; then
    if d=$(mktemp -d 2>/dev/null); then
      {
        printf '%s\n' '{"id":1,"method":"initialize","params":{"clientInfo":{"name":"alma","title":"Alma","version":"1"}}}' '{"method":"initialized"}' '{"id":2,"method":"account/rateLimits/read"}'
        i=0
        while [ $i -lt 12 ] && [ ! -e "$d/done" ]; do sleep 1; i=$((i + 1)); done
      } | codex app-server 2>/dev/null | while IFS= read -r l; do
        case $l in *'"id":2,'*|*'"id":2}'*) printf '%s\n' "$l" | p codex-now; : >"$d/done"; break ;; esac
      done
      rm -rf "$d"
    fi
  fi
fi

c=${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json
if [ -f "$c" ]; then
  awk '/^  "oauthAccount": *[{]/ { on = 1 } on && /"emailAddress"/ { print; exit } /^  [}]/ { on = 0 }' "$c" | p claude-login
  awk '/^  "cachedUsageUtilization": *[{]/ { on = 1 } on { printf "%s", $0 } on && /^  [}]/ { print ""; exit }' "$c" | p claude
fi
if [ -n "$ASK" ] && [ -d "$HOME/.gemini/antigravity-cli/conversations" ] && command -v agy >/dev/null 2>&1; then
  AGY_CLI_DISABLE_AUTO_UPDATE=true; export AGY_CLI_DISABLE_AUTO_UPDATE
  within 20 agy usage | p agy
fi
echo '@@alma-quota end'
