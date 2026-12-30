#!/bin/zsh
# Films a reply that thinks and calls tools while it streams (the design
# chat with ALMA_DEV_DESIGN_THINK=1: thinking in uneven bursts of a few
# characters, as DeepSeek sends it) on a simulator of its own, and leaves
# the movie at $OUT/think.mov. Run from ios-native/. SECS sets the length
# (20 by default); OPT=1 builds optimized.
set -u
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
OUT=${OUT:-$PWD/.think-film}
NAME=think-stream
SECS=${SECS:-20}
DD=${DD:-$PWD/DerivedData${OPT:+/opt}}
mkdir -p "$OUT/tmp" "$OUT/sims"
# The simulator (in a device set of its own) and the compiler's scratch
# files (its own TMPDIR) stay under $OUT; the build goes to $DD.
export TMPDIR="$OUT/tmp"
SET=(--set "$OUT/sims")
SIM=$(xcrun simctl $SET list devices available | awk -v n="$NAME" '$0 ~ "    "n" \\(" {gsub(/[()]/,"",$2); print $2; exit}')
if [ -z "$SIM" ]; then
  RT=$(xcrun simctl $SET list runtimes | awk '/^iOS 27/ && $NF !~ /iPhone/ {print $NF}' | tail -1)
  SIM=$(xcrun simctl $SET create "$NAME" "iPhone 17 Pro" "$RT")
fi
xcrun simctl $SET boot "$SIM" 2>/dev/null; xcrun simctl $SET bootstatus "$SIM" -b >/dev/null
xcodegen generate >/dev/null || exit 1
"${0:a:h}/xcodebuild-debug.sh" build -project Alma.xcodeproj -scheme Alma -destination 'generic/platform=iOS Simulator' \
  -derivedDataPath "$DD" -skipPackagePluginValidation -skipMacroValidation \
  ${OPT:+SWIFT_OPTIMIZATION_LEVEL=-O} > "$OUT/build.log" 2>&1 || { echo BUILD_FAILED; grep -E "error:" "$OUT/build.log" | head -20; exit 1; }
APP=$(ls -d "$DD"/Build/Products/Debug-iphonesimulator/Alma.app | head -1)
BID=$(/usr/libexec/PlistBuddy -c 'Print CFBundleIdentifier' "$APP/Info.plist")
xcrun simctl $SET terminate "$SIM" "$BID" 2>/dev/null
xcrun simctl $SET install "$SIM" "$APP" || exit 1
xcrun simctl $SET ui "$SIM" appearance dark
rm -f "$OUT/think.mov"
SIMCTL_CHILD_ALMA_DEV_SCREEN=design SIMCTL_CHILD_ALMA_DEV_DESIGN_THINK=1 \
  xcrun simctl $SET launch --stdout="$OUT/app.out" --stderr="$OUT/app.err" "$SIM" "$BID" > "$OUT/launch.log" 2>&1
sleep 1
xcrun simctl $SET io "$SIM" recordVideo --codec h264 --force "$OUT/think.mov" > "$OUT/rec.log" 2>&1 &
REC=$!
sleep "$SECS"
kill -INT $REC; wait $REC 2>/dev/null
xcrun simctl $SET terminate "$SIM" "$BID" 2>/dev/null
ls -la "$OUT/think.mov"
