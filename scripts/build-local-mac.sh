#!/bin/bash
# Build the desktop and both backends for this checkout, without installing or publishing.
set -euo pipefail
cd "$(dirname "$0")/.."
root="$PWD"
out="$root/desktop-native/build/local"
server="$out/alma-server"
version="$(node -p 'require("./package.json").version')"
node="$(node -p 'process.execPath')"
"$node" -e 'new (require("better-sqlite3"))(":memory:").close();require("node-pty")' || {
    echo 'Run pnpm rebuild:node with the same Node version, then rebuild.' >&2
    exit 1
}
pnpm build:server
mkdir -p "$server/runtime" "$server/go" "$server/resources"
ln -sfn "$node" "$server/runtime/node"
ln -sfn "$root/bin" "$server/lib"
ln -sfn "$root/desktop-native/build/web" "$server/resources/web"
# Reuse installed helper tools and skills, never the stock Go/Node backends.
support="/Applications/Alma.app/Contents/Resources/alma-server/resources"
if [[ -d "$support" ]]; then
    for src in "$support"/*; do
        [[ "${src##*/}" != web ]] || continue
        dest="$server/resources/${src##*/}"
        [[ -e "$dest" ]] || cp -cR "$src" "$dest"
    done
fi
(cd server-go && go build -ldflags "-X main.buildVersion=$version" -o "$server/go/alma-server" ./cmd/alma-server)
# Keep the single-instance identity and credential service shared with Alma.
mygo=github.com/egoist/mygo
(cd desktop-native && go build -ldflags "-X $mygo.packageIdentifier=com.yetone.alma -X $mygo.packageName=Alma -X $mygo.packageVersion=$version" -o "$out/Alma" .)
"$server/runtime/node" -e 'new (require("module").createRequire(process.argv[1])("better-sqlite3"))(":memory:").close()' "$server/lib/server.mjs"
# Mark the build current only after both binaries and the Node bundle succeed.
printf 'alma-server %s\n' "$version" > "$server/VERSION"
echo "Built Alma $version in $out"
