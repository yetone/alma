#!/usr/bin/env bash
set -euo pipefail

ALIMAIL_CFG="$HOME/.alimail/config.json"
OUT_CFG="$HOME/.config/alma-docker/smtp.json"
mkdir -p "$(dirname "$OUT_CFG")"

HOST="smtp.qiye.aliyun.com"
PORT=465
EMAIL="${PIX_SMTP_EMAIL:-}"
KC_SVC=""

if [ -f "$ALIMAIL_CFG" ]; then
  read -r HOST PORT EMAIL KC_SVC < <(python3 - "$ALIMAIL_CFG" <<'PY'
import json, os, sys
d = json.load(open(sys.argv[1], "r", encoding="utf-8"))
print(
    d.get("smtp_host", "smtp.qiye.aliyun.com"),
    d.get("smtp_port", 465),
    os.environ.get("PIX_SMTP_EMAIL") or d.get("email", ""),
    d.get("keychain_service", ""),
)
PY
)
fi

if [ -z "$EMAIL" ]; then
  read -rp "请输入 SMTP 发件邮箱地址: " EMAIL
fi

if [ -z "$EMAIL" ]; then
  echo "错误：发件邮箱为空，已取消。" >&2
  exit 1
fi

PASS=""
if [ -n "$KC_SVC" ] && command -v security >/dev/null 2>&1; then
  PASS=$(security find-generic-password -s "$KC_SVC" -a "$EMAIL" -w 2>/dev/null || security find-generic-password -s "$KC_SVC" -w 2>/dev/null || true)
fi

if [ -z "$PASS" ]; then
  echo "未能从钥匙串自动读取 $EMAIL 密码，请手动输入阿里企业邮 SMTP 客户端授权密码（输入不回显）："
  read -rs PASS
  echo ""
fi

if [ -z "$PASS" ]; then
  echo "错误：密码为空，已取消。" >&2
  exit 1
fi

PIX_SMTP_HOST="$HOST" PIX_SMTP_PORT="$PORT" PIX_SMTP_EMAIL="$EMAIL" PIX_SMTP_PASS="$PASS" python3 - "$OUT_CFG" <<'PY'
import json, os, smtplib, ssl, sys
out_path = sys.argv[1]
host = os.environ["PIX_SMTP_HOST"]
port = int(os.environ["PIX_SMTP_PORT"])
email = os.environ["PIX_SMTP_EMAIL"]
pw = os.environ["PIX_SMTP_PASS"]

print(f"正在校验 SMTP 登录：{email} -> {host}:{port} (SSL)...")
ctx = ssl.create_default_context()
with smtplib.SMTP_SSL(host, port, timeout=15, context=ctx) as s:
    s.login(email, pw)
print("SMTP 登录校验成功！")

existing = {}
if os.path.exists(out_path):
    try:
        existing = json.load(open(out_path, "r", encoding="utf-8"))
    except Exception:
        existing = {}

def parse_csv_env(name):
    raw = os.environ.get(name, "").strip()
    if not raw:
        return []
    return [item.strip() for item in raw.split(",") if item.strip()]

allowed = parse_csv_env("PIX_ALLOWED_EMAILS") or existing.get("allowedEmails") or [email]
admins = parse_csv_env("PIX_ADMIN_EMAILS") or existing.get("adminEmails") or [email]
cfg = {
    "host": host,
    "port": port,
    "tlsMode": "ssl",
    "username": email,
    "password": pw,
    "fromEmail": email,
    "fromName": existing.get("fromName") or "Pix",
    "allowedEmails": allowed,
    "adminEmails": admins,
}
fd = os.open(out_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
with os.fdopen(fd, "w", encoding="utf-8") as f:
    json.dump(cfg, f, ensure_ascii=False, indent=2)
    f.write("\n")
os.chmod(out_path, 0o600)
print(f"已写入 {out_path}（权限 600）。服务端会自动热加载，无需重启容器。")
PY
unset PASS
