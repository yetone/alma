#!/bin/bash
# Records the simulator while HeaderCapsuleShotsUITests.testTitleCapsulePressFeel
# holds the herdr title capsule 300ms and lets go, twice, in dark and light,
# and judges the recording with capsule-press-feel.swift: the whole capsule
# answers the press about as much as the old Menu label did, and its menu
# rises.
#
#   cd ios-native && scripts/capsule-press-check.sh
#
# DEVELOPER_DIR, SIM (a name or udid of an iOS 27.2 phone, where the judge's
# numbers were measured; default "iPhone 17 Pro"), DD (a build to reuse;
# without it, builds into ./DerivedData), OUT (default
# ./build/capsule-press) and SCREEN=chat (the chat's title, recorded and read
# but not held to the herdr title's numbers) may be set. The recording, the
# frames at rest, onset, peak and lift, and the judge's readings (judge.txt)
# are saved in $OUT/<look>/.
set -u
cd "$(dirname "$0")/.."
SIM=${SIM:-iPhone 17 Pro}
OUT=${OUT:-$PWD/build/capsule-press}
rm -rf "$OUT"; mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)

udid=$(xcrun simctl list devices available -j | /usr/bin/python3 -c '
import json, sys
name = sys.argv[1]
for runtime, devs in sorted(json.load(sys.stdin)["devices"].items(), reverse=True):
    if "iOS" not in runtime: continue
    for d in devs:
        if name in (d["name"], d["udid"]): print(d["udid"]); sys.exit()
' "$SIM")
[ -n "$udid" ] || { echo "no simulator named $SIM"; exit 2; }
xcrun simctl boot "$udid" 2>/dev/null; xcrun simctl bootstatus "$udid" -b >/dev/null
echo "simulator $SIM $udid"

swiftc -O scripts/capsule-press-feel.swift -o "$OUT/judge" 2>"$OUT/swiftc.log" || { cat "$OUT/swiftc.log"; exit 2; }
[ -f Alma.xcodeproj/project.pbxproj ] || xcodegen generate >/dev/null || { echo "xcodegen generate failed"; exit 2; }

dest="platform=iOS Simulator,id=$udid"
common=(-project Alma.xcodeproj -scheme AlmaUITests -destination "$dest" -skipPackagePluginValidation -skipMacroValidation)
if [ -z "${DD:-}" ]; then
  echo "building…"
  scripts/xcodebuild-debug.sh build-for-testing "${common[@]}" >"$OUT/build.log" 2>&1 \
    || { tail -40 "$OUT/build.log"; echo "build failed ($OUT/build.log)"; exit 2; }
fi

status=0
for look in dark light; do
  d="$OUT/$look"; mkdir -p "$d"
  marks="$d/marks.txt"; : >"$marks"
  # A phone with two screens (iPhone Duo) records its primary one.
  display=$(xcrun simctl io "$udid" recordVideo --force /dev/null 2>&1 </dev/null & p=$!; sleep 2; kill -INT $p 2>/dev/null; wait $p 2>/dev/null)
  display=$(echo "$display" | grep -E "\(primary\)" | grep -oE -- "--display=[0-9]+" | head -1)
  xcrun simctl io "$udid" recordVideo --codec h264 $display --force "$d/video.mp4" >"$d/record.log" 2>&1 &
  rec=$!
  start=
  for _ in $(seq 1 100); do
    if grep -q "Recording started" "$d/record.log"; then
      start=$(/usr/bin/perl -MTime::HiRes=time -e 'printf "%.3f", time'); break
    fi
    sleep 0.1
  done
  [ -n "$start" ] || { cat "$d/record.log"; echo "$look: recording didn't start"; kill -INT $rec; exit 2; }
  TEST_RUNNER_RIM_MARKS="$marks" TEST_RUNNER_DESIGN_LOOK=$look TEST_RUNNER_FEEL_SCREEN=${SCREEN:-} \
    scripts/xcodebuild-debug.sh test-without-building "${common[@]}" \
    -only-testing:AlmaUITests/HeaderCapsuleShotsUITests/testTitleCapsulePressFeel >"$d/test.log" 2>&1
  xs=$?
  sleep 1
  kill -INT $rec; wait $rec
  grep -E "error:|Test Case .*(passed|failed)" "$d/test.log" | sed "s/^/$look: /"
  [ $xs -eq 0 ] || status=1
  [ -s "$marks" ] || grep -o "RIMMARK .*" "$d/test.log" >"$marks"
  echo "$start" >"$d/start.txt"
  "$OUT/judge" "$d/video.mp4" "$marks" "$start" "$look" "$d" | tee "$d/judge.txt" | sed "s/^/$look: /"
  [ ${PIPESTATUS[0]} -eq 0 ] || [ -n "${SCREEN:-}" ] || status=1
done
[ $status -eq 0 ] && echo "PASS" || echo "FAIL (logs, videos and frames in $OUT)"
exit $status
