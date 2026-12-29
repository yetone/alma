#!/bin/bash
# 启动本地编译版，和官方版共用聊天记录与配置。
set -euo pipefail
cd "$(dirname "$0")"
out="$PWD/desktop-native/build/local"
server="$out/alma-server"
# Avoid silently attaching to a stock service or starting a second poller.
check_not_running() {
    if /usr/bin/pgrep -f '^/Applications/Alma[.]app/Contents/MacOS/Alma( |$)' >/dev/null; then
        echo '请先用 ⌘Q 退出官方版 Alma，再打开本地版。'
        exit 1
    fi
    if /usr/bin/nc -z -G 1 127.0.0.1 23001 2>/dev/null; then
        echo '23001 端口仍在使用。请先退出已运行的 Alma 服务再启动。'
        exit 1
    fi
}
check_not_running
unset ALMA_SERVER_CMD ALMA_NODE_BIN ALMA_NODE_SERVER

# The Node bundle is symlinked into the local build. Rebuilding it alone
# can leave the cached Go server and desktop on an earlier release.
version="$(node -p 'require("./package.json").version')"
local_build_current() {
    [[ -x "$out/Alma" && -x "$server/go/alma-server" && -x "$server/runtime/node" &&
       -f "$server/lib/server.mjs" && -f "$server/VERSION" ]] || return 1
    [[ "$(<"$server/VERSION")" == "alma-server $version" &&
       "$("$server/go/alma-server" --build-version)" == "$version" &&
       "$("$server/runtime/node" "$server/lib/server.mjs" --version)" == "$version" ]]
}
if ! local_build_current; then
    bash scripts/build-local-mac.sh
    local_build_current
    check_not_running
fi
export ALMA_LOCAL_REQUIRE_KEYCHAIN=1 ALMA_GO_SERVER=1 ALMA_PORT=23001 ALMA_FA6_NO_CLI=1
# Use the application's private rotating log instead of printing server output.
exec "$out/Alma" >/dev/null 2>&1
