#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${ALMA_URL:-http://127.0.0.1:23010}"
HOST_WS_ROOT="${ALMA_BOT_HOST_WORKSPACES_ROOT:-$HOME/alma-docker/workspaces}"
CONTAINER_WS_ROOT="/home/alma/bot-workspaces"

if [ $# -lt 2 ]; then
  echo "Usage: $0 <slug> \"<Bot Name>\" [\"<SOUL / role description>\"]" >&2
  exit 1
fi

SLUG="$1"
NAME="$2"
SOUL="${3:-}"

if ! [[ "$SLUG" =~ ^[a-z0-9][a-z0-9_-]*$ ]]; then
  echo "Error: slug must match ^[a-z0-9][a-z0-9_-]*$" >&2
  exit 1
fi

HOST_DIR="$HOST_WS_ROOT/$SLUG"
CONTAINER_DIR="$CONTAINER_WS_ROOT/$SLUG"

python3 - "$BASE_URL" "$SLUG" "$NAME" "$SOUL" "$CONTAINER_DIR" "$HOST_DIR" << 'PYEOF'
import base64, json, os, sys, urllib.request, urllib.error

base, slug, name, soul, cdir, hdir = sys.argv[1:7]
auth_user = os.environ.get("ALMA_AUTH_USER", "")
auth_pass = os.environ.get("ALMA_AUTH_PASS", "")

def req(method, path, payload=None):
    data = json.dumps(payload).encode() if payload is not None else None
    headers = {}
    if data is not None:
        headers["Content-Type"] = "application/json"
    if auth_user and auth_pass:
        token = base64.b64encode(f"{auth_user}:{auth_pass}".encode("utf-8")).decode("ascii")
        headers["Authorization"] = f"Basic {token}"
    r = urllib.request.Request(
        f"{base}{path}",
        data=data,
        method=method,
        headers=headers,
    )
    try:
        with urllib.request.urlopen(r, timeout=15) as resp:
            return resp.status, json.loads(resp.read().decode())
    except urllib.error.HTTPError as e:
        body = e.read().decode()
        raise RuntimeError(f"{method} {path} -> HTTP {e.code}: {body}")

# Server natively provisions isolated workspace, binds workspaceId, and creates 1:1 DM thread
bot_payload = {"name": name, "slug": slug, "description": f"Isolated bot ({cdir})"}
if soul:
    bot_payload["soul"] = soul
_, bot_resp = req("POST", "/api/bots", bot_payload)
bot = bot_resp.get("bot", bot_resp)
bot_id = bot.get("id")
ws_id = bot.get("workspaceId")
dm_thread_id = bot.get("dmThreadId")

print(json.dumps({
    "botId": bot_id,
    "slug": bot.get("slug", slug),
    "name": bot.get("name", name),
    "workspaceId": ws_id,
    "hostFolder": hdir,
    "containerFolder": cdir,
    "dmThreadId": dm_thread_id,
    "webUrl": f"{base}",
}, indent=2, ensure_ascii=False))
PYEOF
