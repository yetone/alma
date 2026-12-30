#!/bin/zsh
# Films DuoHerdrSwitchUITests (the folded Duo's chats ⇄ herdr switch) and
# judges each tap frame by frame (duo-switch-judge.swift). Run from
# ios-native/. DD=<derived data> reuses a build; SIM=<udid> picks the phone.
set -u
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
OUT=${OUT:-$PWD/.duo-switch}
DD=${DD:-$PWD/DerivedData}
mkdir -p "$OUT"
NAME=duo-switch-17pro
SIM=${SIM:-$(xcrun simctl list devices available | awk -v n="$NAME" '$0 ~ "    "n" \\(" {gsub(/[()]/,"",$2); print $2; exit}')}
if [ -z "$SIM" ]; then
  RT=$(xcrun simctl list runtimes | awk '/iOS 27/ {print $NF}' | tail -1)
  SIM=$(xcrun simctl create "$NAME" "iPhone 17 Pro" "$RT")
fi
xcrun simctl boot "$SIM" 2>/dev/null; xcrun simctl bootstatus "$SIM" -b >/dev/null
common=(-project Alma.xcodeproj -scheme AlmaUITests -destination "id=$SIM" -derivedDataPath "$DD")
if [ -z "${NOBUILD:-}" ]; then
  xcodegen generate >/dev/null || exit 2
  "${0:a:h}/xcodebuild-debug.sh" build-for-testing "${common[@]}" -skipPackagePluginValidation -skipMacroValidation >"$OUT/build.log" 2>&1 \
    || { grep -E "error:" "$OUT/build.log" | head -20; echo "build failed ($OUT/build.log)"; exit 2; }
fi
swiftc -O scripts/duo-switch-judge.swift -o "$OUT/judge" || exit 2
marks="$OUT/marks.txt"; : >"$marks"
xcrun simctl io "$SIM" recordVideo --codec h264 --force "$OUT/video.mp4" >"$OUT/record.log" 2>&1 &
rec=$!
start=
for _ in $(seq 1 100); do
  if grep -q "Recording started" "$OUT/record.log"; then start=$(/usr/bin/perl -MTime::HiRes=time -e 'printf "%.3f", time'); break; fi
  sleep 0.1
done
[ -n "$start" ] || { cat "$OUT/record.log"; kill -INT $rec; echo "recording didn't start"; exit 2; }
TEST_RUNNER_SWITCH_MARKS="$marks" TEST_RUNNER_DESIGN_SHOTS_DIR="$OUT/shots" "${0:a:h}/xcodebuild-debug.sh" test-without-building "${common[@]}" \
  -only-testing:AlmaUITests/DuoHerdrSwitchUITests >"$OUT/test.log" 2>&1
xs=$?
sleep 1
kill -INT $rec; wait $rec
grep -E "error:|Test Case .*(passed|failed)" "$OUT/test.log"
[ -s "$marks" ] || grep -o "SWMARK .*" "$OUT/test.log" >"$marks"
"$OUT/judge" "$OUT/video.mp4" "$marks" "$start"
exit $xs
