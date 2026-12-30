#!/bin/bash
# Records the simulator while HeaderCapsuleShotsUITests' menu tests open and
# close the herdr title capsule's menu, then judges every frame of the
# recording with capsule-rim-video.swift: the glass's rim must hold in every
# frame, at rest, pressed, while the menu opens, stands open and closes, and
# after (a cut can last well under a second, too short for XCUITest's own
# screenshots).
#
#   cd ios-native && scripts/capsule-rim-check.sh   (runs xcodegen when the
#   project is missing)
#
# DEVELOPER_DIR, SIM (default "iPhone 17 Pro") and OUT (default
# ./build/capsule-rim) may be set. Exit status 0 when both tests and the
# judge pass. Failing frames are saved as PNGs in $OUT/<test>/.
set -u
cd "$(dirname "$0")/.."
SIM=${SIM:-iPhone 17 Pro}
OUT=${OUT:-$PWD/build/capsule-rim}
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

swiftc -O scripts/capsule-rim-video.swift -o "$OUT/judge" || exit 2
# A copy of the tree may carry an empty Alma.xcodeproj: generate it then.
[ -f Alma.xcodeproj/project.pbxproj ] || xcodegen generate >/dev/null || { echo "xcodegen generate failed"; exit 2; }

dest="platform=iOS Simulator,id=$udid"
common=(-project Alma.xcodeproj -scheme AlmaUITests -destination "$dest" -skipPackagePluginValidation -skipMacroValidation)
echo "building…"
scripts/xcodebuild-debug.sh build-for-testing "${common[@]}" >"$OUT/build.log" 2>&1 \
  || { tail -40 "$OUT/build.log"; echo "build failed ($OUT/build.log)"; exit 2; }

status=0
for t in testHerdrHeaderMenuKeepsRim testHerdrHeaderRailMenuKeepsRim; do
  d="$OUT/$t"; mkdir -p "$d"
  marks="$d/marks.txt"; : >"$marks"
  xcrun simctl io "$udid" recordVideo --codec h264 --force "$d/video.mp4" >"$d/record.log" 2>&1 &
  rec=$!
  # The recording's first frame is shown when it says so.
  start=
  for _ in $(seq 1 100); do
    if grep -q "Recording started" "$d/record.log"; then
      start=$(/usr/bin/perl -MTime::HiRes=time -e 'printf "%.3f", time'); break
    fi
    sleep 0.1
  done
  [ -n "$start" ] || { cat "$d/record.log"; echo "$t: recording didn't start"; kill -INT $rec; exit 2; }
  TEST_RUNNER_RIM_MARKS="$marks" scripts/xcodebuild-debug.sh test-without-building "${common[@]}" \
    -only-testing:"AlmaUITests/HeaderCapsuleShotsUITests/$t" >"$d/test.log" 2>&1
  xs=$?
  sleep 1
  kill -INT $rec; wait $rec
  grep -E "error:|Test Case .*(passed|failed)" "$d/test.log" | sed "s/^/$t: /"
  [ $xs -eq 0 ] || status=1
  # The marks: the runner's file, else its printout in the log.
  [ -s "$marks" ] || grep -o "RIMMARK .*" "$d/test.log" >"$marks"
  echo "$t: judging the recording (start $start)"
  "$OUT/judge" "$d/video.mp4" "$marks" "$start" "$d" | sed "s/^/$t: /"
  [ ${PIPESTATUS[0]} -eq 0 ] || status=1
done
[ $status -eq 0 ] && echo "PASS" || echo "FAIL (logs, videos and failing frames in $OUT)"
exit $status
