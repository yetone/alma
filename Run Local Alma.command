#!/bin/bash
# 启动本地编译版，和官方版共用聊天记录与配置。
set -euo pipefail
cd "$(dirname "$0")"
out="$PWD/desktop-native/build/local"
server="$out/alma-server"
if /usr/bin/pgrep -f '^/Applications/Alma[.]app/Contents/MacOS/Alma( |$)' >/dev/null; then
    echo '请先用 ⌘Q 退出官方版 Alma，再打开本地版。'
    exit 1
fi
if [[ ! -x "$out/Alma" || ! -x "$server/go/alma-server" || ! -x "$server/runtime/node" || ! -f "$server/lib/server.mjs" ]]; then
    bash scripts/build-local-mac.sh
fi
# Avoid silently attaching to a stock service or starting a second poller.
if /usr/bin/nc -z -G 1 127.0.0.1 23001 2>/dev/null; then
    echo '23001 端口仍在使用。请先退出已运行的 Alma 服务再启动。'
    exit 1
fi
unset ALMA_SERVER_CMD
export ALMA_LOCAL_REQUIRE_KEYCHAIN=1 ALMA_GO_SERVER=1 ALMA_PORT=23001 ALMA_FA6_NO_CLI=1
# Use the application's private rotating log instead of printing server output.
exec "$out/Alma" >/dev/null 2>&1
