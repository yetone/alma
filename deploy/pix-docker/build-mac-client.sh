#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
if [ -d "$SCRIPT_DIR/src/alma/desktop-native" ]; then
  NATIVE_DIR="$SCRIPT_DIR/src/alma/desktop-native"
else
  NATIVE_DIR="$(cd "$SCRIPT_DIR/../../desktop-native" && pwd)"
fi

GO_BIN="${PIX_GO_BIN:-}"
if [ -z "$GO_BIN" ]; then
  if [ -x "$SCRIPT_DIR/toolchain/go/bin/go" ]; then
    GO_BIN="$SCRIPT_DIR/toolchain/go/bin"
  elif [ -x "$HOME/alma-docker/toolchain/go/bin/go" ]; then
    GO_BIN="$HOME/alma-docker/toolchain/go/bin"
  elif command -v go >/dev/null 2>&1; then
    GO_BIN="$(dirname "$(command -v go)")"
  fi
fi

ET_DIR="${PIX_EASYTIER_DIR:-}"
if [ -z "$ET_DIR" ]; then
  if [ -d "$SCRIPT_DIR/toolchain/easytier-macos-aarch64" ]; then
    ET_DIR="$SCRIPT_DIR/toolchain/easytier-macos-aarch64"
  elif [ -d "$HOME/alma-docker/toolchain/easytier-macos-aarch64" ]; then
    ET_DIR="$HOME/alma-docker/toolchain/easytier-macos-aarch64"
  fi
fi

PROJ_DIR="$NATIVE_DIR/build/.easytier-pack/darwin-arm64"
OUT_DIR="${PIX_OUT_DIR:-$SCRIPT_DIR/dist}"
IDENTITY="${ALMA_MAC_SIGN_IDENTITY:-Apple Development: 8617625907445 (8BXLKKC8N6)}"
BUNDLE_CFG="${ALMA_BUNDLE_CLIENT_CONFIG:-1}"
SRC_CLIENT_CFG="${ALMA_CLIENT_CONFIG_SRC:-$HOME/.config/alma-easytier/client.json}"
PIX_VERSION="${PIX_VERSION:-0.4.3204}"
PIX_UPDATE_URL="${PIX_UPDATE_URL:-auto}"
PIX_PUBLISH_UPDATE="${PIX_PUBLISH_UPDATE:-1}"
UPDATES_DIR="${PIX_UPDATES_DIR:-$SCRIPT_DIR/updates}"
PIX_RELEASE_NOTES="${PIX_RELEASE_NOTES:-}"

if [ -z "$GO_BIN" ] || [ ! -x "$GO_BIN/go" ]; then
  echo "Missing Go toolchain (set PIX_GO_BIN or install go)" >&2
  exit 1
fi
if [ -z "$ET_DIR" ] || [ ! -x "$ET_DIR/easytier-core" ] || [ ! -x "$ET_DIR/easytier-cli" ]; then
  echo "Missing EasyTier macOS arm64 binaries (set PIX_EASYTIER_DIR)" >&2
  exit 1
fi

export PATH="$GO_BIN:$PATH"

python3 - "$PROJ_DIR" "$OUT_DIR" "$NATIVE_DIR" "$ET_DIR" "$BUNDLE_CFG" "$SRC_CLIENT_CFG" "$PIX_VERSION" "$PIX_UPDATE_URL" <<'PY'
import json, os, shutil, sys

proj_dir, out_dir, native_dir, et_dir, bundle_cfg, src_client_cfg, pix_version, pix_update_url = sys.argv[1:9]
if os.path.exists(proj_dir):
    shutil.rmtree(proj_dir)
os.makedirs(os.path.join(proj_dir, "resources", "easytier"), exist_ok=True)
os.makedirs(out_dir, exist_ok=True)

update_yml = os.path.join(proj_dir, "resources", "app-update.yml")
with open(update_yml, "w", encoding="utf-8") as f:
    f.write(
        "# Written by build-mac-client.sh: Pix native client update feed.\n"
        "provider: generic\n"
        f"url: {json.dumps(pix_update_url)}\n"
        "channel: pix\n"
        "product: pix-native\n"
    )

for name in ("easytier-core", "easytier-cli"):
    src = os.path.join(et_dir, name)
    dst = os.path.join(proj_dir, "resources", "easytier", name)
    shutil.copy2(src, dst)
    os.chmod(dst, 0o755)

if bundle_cfg == "1":
    if not os.path.exists(src_client_cfg):
        raise SystemExit(f"Missing client config for private bundle: {src_client_cfg}")
    with open(src_client_cfg, "r", encoding="utf-8") as f:
        client_data = json.load(f)
    client_data["hostname"] = ""
    dst_cfg = os.path.join(proj_dir, "resources", "easytier", "client.json")
    with open(dst_cfg, "w", encoding="utf-8") as f:
        json.dump(client_data, f, indent=2)
        f.write("\n")
    os.chmod(dst_cfg, 0o600)
    print("Bundled auto-bootstrap client.json (hostname cleared for per-Mac generation)")

cfg = {
    "name": "Pix",
    "slug": "pix",
    "identifier": "com.yetone.alma.easytier",
    "version": pix_version,
    "main": "github.com/yetone/alma/desktop-native",
    "icon": os.path.join(native_dir, "resources", "pix-icon.png"),
    "out": out_dir,
    "macos": {
        "minimumSystemVersion": "12.0",
        "entitlements": os.path.join(native_dir, "packaging", "entitlements.mac.plist"),
        "infoPlist": {
            "NSMicrophoneUsageDescription": "Pix needs access to the microphone for speech-to-text transcription.",
            "NSLocalNetworkUsageDescription": "Pix uses the local network to connect directly to your Pix server over EasyTier LAN P2P for faster sync and updates.",
        },
    },
}
with open(os.path.join(proj_dir, "mygo.json"), "w", encoding="utf-8") as f:
    json.dump(cfg, f, indent=2)
    f.write("\n")
PY

echo "Building Pix.app (sign identity: $IDENTITY)..."
cd "$NATIVE_DIR"
if [ "$IDENTITY" = "-" ]; then
  go tool mygo build -platform darwin/arm64 -skip-notarize -sign "-" -o "$OUT_DIR" "$PROJ_DIR"
elif ! go tool mygo build -platform darwin/arm64 -skip-notarize -sign "$IDENTITY" -o "$OUT_DIR" "$PROJ_DIR"; then
  echo "Signing with '$IDENTITY' failed; retrying ad-hoc (-sign -)..." >&2
  go tool mygo build -platform darwin/arm64 -skip-notarize -sign "-" -o "$OUT_DIR" "$PROJ_DIR"
fi

BUILT_APP="$OUT_DIR/darwin-arm64/Pix.app"
APP_PATH="$OUT_DIR/Pix.app"
BUILT_DMG="$OUT_DIR/darwin-arm64/pix-${PIX_VERSION}-arm64.dmg"
DMG_PATH="$OUT_DIR/Pix-macOS-arm64.dmg"
if [ ! -d "$BUILT_APP" ]; then
  echo "Expected built app not found at $BUILT_APP" >&2
  exit 1
fi
if [ ! -f "$BUILT_DMG" ]; then
  echo "Expected built dmg not found at $BUILT_DMG" >&2
  exit 1
fi
python3 - "$BUILT_APP" "$APP_PATH" <<'PY'
import os, shutil, sys
src, dst = sys.argv[1:3]
if os.path.exists(dst):
    shutil.rmtree(dst)
shutil.copytree(src, dst, symlinks=True)
PY
cp "$BUILT_DMG" "$DMG_PATH"
echo "Built: $APP_PATH"
echo "Built: $DMG_PATH"
file "$APP_PATH/Contents/MacOS/Pix" "$APP_PATH/Contents/Resources/easytier/easytier-core"
codesign --verify --deep --strict "$APP_PATH"
echo "Signature verification: OK"
hdiutil verify "$DMG_PATH"
echo "DMG verification: OK"

if [ "$PIX_PUBLISH_UPDATE" = "1" ]; then
  mkdir -p "$UPDATES_DIR"
  ZIP_NAME="pix-${PIX_VERSION}-mac-arm64.zip"
  ZIP_TMP="$UPDATES_DIR/.${ZIP_NAME}.tmp"
  ZIP_PATH="$UPDATES_DIR/${ZIP_NAME}"
  python3 - "$ZIP_TMP" <<'PY'
import os, sys
p = sys.argv[1]
if os.path.exists(p):
    os.remove(p)
PY
  /usr/bin/ditto -c -k --sequesterRsrc --keepParent "$APP_PATH" "$ZIP_TMP"
  mv "$ZIP_TMP" "$ZIP_PATH"
  (cd "$NATIVE_DIR" && go run ./cmd/pix-blockmap "$ZIP_PATH" "${ZIP_PATH}.blockmap")
  chmod 644 "${ZIP_PATH}.blockmap"
  python3 - "$UPDATES_DIR" "$ZIP_NAME" "$PIX_VERSION" "$PIX_RELEASE_NOTES" <<'PY'
import base64, datetime, hashlib, json, os, sys
updates_dir, zip_name, version, notes = sys.argv[1:5]
zip_path = os.path.join(updates_dir, zip_name)
h = hashlib.sha512()
size = 0
with open(zip_path, "rb") as f:
    for chunk in iter(lambda: f.read(1024 * 1024), b""):
        h.update(chunk)
        size += len(chunk)
sha512_b64 = base64.b64encode(h.digest()).decode("ascii")
release_date = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.000Z")
lines = [
    f"version: {version}",
    "product: pix-native",
    "files:",
    f"  - url: {zip_name}",
    f"    sha512: {sha512_b64}",
    f"    size: {size}",
    f"releaseDate: {json.dumps(release_date)}",
]
if notes.strip():
    lines.append(f"releaseNotes: {json.dumps(notes, ensure_ascii=False)}")
tmp_yml = os.path.join(updates_dir, ".pix-mac.yml.tmp")
dst_yml = os.path.join(updates_dir, "pix-mac.yml")
with open(tmp_yml, "w", encoding="utf-8") as f:
    f.write("\n".join(lines) + "\n")
os.chmod(tmp_yml, 0o644)
os.chmod(zip_path, 0o644)
os.replace(tmp_yml, dst_yml)
print(f"Published OTA feed: {dst_yml} -> {zip_name} ({size} bytes)")
PY
fi
