#!/bin/bash
# Records the simulator while ThreadsSearchCollapseUITests drags the chat
# list up with its search field showing, then judges the recording with
# search-collapse-video.swift: the rows follow the finger with no lurch as
# the field goes (X: @Alex540545947).
#
#   cd ios-native && scripts/search-collapse-check.sh
#
# DEVELOPER_DIR, SIM (default "iPhone 17 Pro") and OUT (default
# ./build/search-collapse) may be set; RUNS (default 3) recordings.
set -u
cd "$(dirname "$0")/.."
SIM=${SIM:-iPhone 17 Pro}
OUT=${OUT:-$PWD/build/search-collapse}
RUNS=${RUNS:-3}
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

swiftc -O scripts/search-collapse-video.swift -o "$OUT/judge" || exit 2
[ -f Alma.xcodeproj/project.pbxproj ] || xcodegen generate >/dev/null || { echo "xcodegen generate failed"; exit 2; }

dest="platform=iOS Simulator,id=$udid"
common=(-project Alma.xcodeproj -scheme AlmaUITests -destination "$dest" -skipPackagePluginValidation -skipMacroValidation)
echo "building…"
scripts/xcodebuild-debug.sh build-for-testing "${common[@]}" >"$OUT/build.log" 2>&1 \
  || { tail -40 "$OUT/build.log"; echo "build failed ($OUT/build.log)"; exit 2; }

status=0
for i in $(seq 1 "$RUNS"); do
  d="$OUT/run$i"; mkdir -p "$d"
  marks="$d/marks.txt"; : >"$marks"
  xcrun simctl io "$udid" recordVideo --codec h264 --force "$d/video.mp4" >"$d/record.log" 2>&1 &
  rec=$!
  start=
  for _ in $(seq 1 100); do
    if grep -q "Recording started" "$d/record.log"; then
      start=$(/usr/bin/perl -MTime::HiRes=time -e 'printf "%.3f", time'); break
    fi
    sleep 0.1
  done
  [ -n "$start" ] || { cat "$d/record.log"; echo "run $i: recording didn't start"; kill -INT $rec; exit 2; }
  TEST_RUNNER_COLLAPSE_MARKS="$marks" scripts/xcodebuild-debug.sh test-without-building "${common[@]}" \
    -only-testing:"AlmaUITests/ThreadsSearchCollapseUITests/testSearchCollapsesWhileTheRowsFollowTheFinger" >"$d/test.log" 2>&1
  xs=$?
  sleep 1
  kill -INT $rec; wait $rec
  grep -E "error:|Test Case .*(passed|failed)" "$d/test.log" | sed "s/^/run $i: /"
  [ $xs -eq 0 ] || status=1
  [ -s "$marks" ] || grep -o "COLLAPSEMARK .*" "$d/test.log" >"$marks"
  echo "run $i: judging the recording (start $start)"
  "$OUT/judge" "$d/video.mp4" "$marks" "$start" | sed "s/^/run $i: /"
  [ ${PIPESTATUS[0]} -eq 0 ] || status=1
done
[ $status -eq 0 ] && echo "PASS" || echo "FAIL (logs and videos in $OUT)"
exit $status
