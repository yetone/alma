#!/bin/zsh
# Films DuoHerdrSwitchUITests (the folded Duo's chats ⇄ herdr switch) and
# judges each tap frame by frame (duo-switch-judge.swift). Run from
# ios-native/. DD=<derived data> reuses a build; SIM=<udid> picks the phone.
# An iPhone Duo has two screens: SCREEN=1 films the outer one.
# RUN=<.xctestrun> films products built on another machine.
set -u
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
OUT=${OUT:-$PWD/.duo-switch}
DD=${DD:-$OUT/dd}
mkdir -p "$OUT"
NAME=duo-switch-17pro
SIM=${SIM:-$(xcrun simctl list devices available | awk -v n="$NAME" '$0 ~ "    "n" \\(" {gsub(/[()]/,"",$2); print $2; exit}')}
if [ -z "$SIM" ]; then
  RT=$(xcrun simctl list runtimes | awk '/iOS 27/ {print $NF}' | tail -1)
  SIM=$(xcrun simctl create "$NAME" "iPhone 17 Pro" "$RT")
fi
xcrun simctl boot "$SIM" 2>/dev/null; xcrun simctl bootstatus "$SIM" -b >/dev/null
common=(-project Alma.xcodeproj -scheme AlmaUITests -destination "id=$SIM" -derivedDataPath "$DD")
if [ -n "${RUN:-}" ]; then
  common=(-xctestrun "$RUN" -destination "id=$SIM" -derivedDataPath "$DD")
elif [ -z "${NOBUILD:-}" ]; then
  xcodegen generate >/dev/null || exit 2
  xcodebuild build-for-testing "${common[@]}" -skipPackagePluginValidation -skipMacroValidation >"$OUT/build.log" 2>&1 \
    || { grep -E "error:" "$OUT/build.log" | head -20; echo "build failed ($OUT/build.log)"; exit 2; }
fi
swiftc -O scripts/duo-switch-judge.swift -o "$OUT/judge" || exit 2
marks="$OUT/marks.txt"; : >"$marks"
xcrun simctl io "$SIM" recordVideo ${SCREEN:+--display=$SCREEN} --codec h264 --force "$OUT/video.mp4" >"$OUT/record.log" 2>&1 &
rec=$!
start=
for _ in $(seq 1 100); do
  if grep -q "Recording started" "$OUT/record.log"; then start=$(/usr/bin/perl -MTime::HiRes=time -e 'printf "%.3f", time'); break; fi
  sleep 0.1
done
[ -n "$start" ] || { cat "$OUT/record.log"; kill -INT $rec; echo "recording didn't start"; exit 2; }
TEST_RUNNER_SWITCH_MARKS="$marks" TEST_RUNNER_DESIGN_SHOTS_DIR="$OUT/shots" xcodebuild test-without-building "${common[@]}" \
  -collect-test-diagnostics never -only-testing:AlmaUITests/DuoHerdrSwitchUITests >"$OUT/test.log" 2>&1 &
run=$!
# XCTest ends a recording of its own in Tear Down, and on a Duo that waited
# for this one to stop: stop it first, then wait for the test.
while kill -0 $run 2>/dev/null && ! grep -q "Tear Down" "$OUT/test.log"; do sleep 0.5; done
sleep 1
kill -INT $rec; wait $rec
# On a Duo it then sits five minutes waiting for crash reports that never
# come. By Tear Down the test has said all it has to say.
for _ in $(seq 1 20); do kill -0 $run 2>/dev/null || break; sleep 0.5; done
if kill $run 2>/dev/null; then wait $run; ! grep -q "error:" "$OUT/test.log"; else wait $run; fi
xs=$?
grep -E "error:|Test Case .*(passed|failed)" "$OUT/test.log"
[ -s "$marks" ] || grep -o "SWMARK .*" "$OUT/test.log" >"$marks"
"$OUT/judge" "$OUT/video.mp4" "$marks" "$start"
exit $xs
