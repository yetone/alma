#!/bin/zsh
# Films a send's words flying into their bubble (SendFlight) on an iOS
# simulator of its own: builds, runs SendFlightUITests while
# `simctl io recordVideo` rolls, and leaves the movie at $OUT/flight.mov.
# Run from ios-native/. ONLY=testHerdrChat picks one test; TESTS="A/B C"
# runs those instead; OPT=1 builds optimized; PROFILE=1 takes a time
# profile (xctrace) of the app to $OUT/p.trace.
set -u
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
OUT=${OUT:-$PWD/.flight-film}
NAME=send-flight
DD=${DD:-$PWD/DerivedData${OPT:+/opt}}
mkdir -p "$OUT"
SIM=$(xcrun simctl list devices available | awk -v n="$NAME" '$0 ~ "    "n" \\(" {gsub(/[()]/,"",$2); print $2; exit}')
if [ -z "$SIM" ]; then
  RT=$(xcrun simctl list runtimes | awk '/^iOS 27/ && $NF !~ /iPhone/ {print $NF}' | tail -1)
  SIM=$(xcrun simctl create "$NAME" "iPhone 17 Pro" "$RT")
fi
xcrun simctl boot "$SIM" 2>/dev/null; xcrun simctl bootstatus "$SIM" -b >/dev/null
xcodegen generate >/dev/null || exit 1
"${0:a:h}/xcodebuild-debug.sh" build-for-testing -project Alma.xcodeproj -scheme AlmaUITests -destination "id=$SIM" \
  -derivedDataPath "$DD" -skipPackagePluginValidation -skipMacroValidation \
  ${OPT:+SWIFT_OPTIMIZATION_LEVEL=-O} > "$OUT/build.log" 2>&1 || { echo BUILD_FAILED; grep -E "error:" "$OUT/build.log" | head -20; exit 1; }
rm -f "$OUT/flight.mov"
xcrun simctl io "$SIM" recordVideo --codec h264 --force "$OUT/flight.mov" > "$OUT/rec.log" 2>&1 &
REC=$!
sleep 2
if [ -n "${PROFILE:-}" ]; then
  # A time profile of the app for the whole test: find it once it launches.
  rm -rf "$OUT/p.trace"
  ( for i in $(seq 1 120); do
      PID=$(pgrep -n -f "$SIM.*/Alma\.app/Alma( |$)") && break; sleep 0.25
    done
    xcrun xctrace record --template 'Time Profiler' --device "$SIM" --attach "$PID" --time-limit 25s --output "$OUT/p.trace" > "$OUT/prof.log" 2>&1 ) &
  PROF=$!
fi
"${0:a:h}/xcodebuild-debug.sh" test-without-building -project Alma.xcodeproj -scheme AlmaUITests -destination "id=$SIM" \
  -derivedDataPath "$DD" ${(@)${=${TESTS:-SendFlightUITests${ONLY:+/$ONLY}}}/#/-only-testing:AlmaUITests/} > "$OUT/test.log" 2>&1
TEST=$?
[ -n "${PROF:-}" ] && wait $PROF
kill -INT $REC; wait $REC 2>/dev/null
grep -E "Test Case|error|passed|failed" "$OUT/test.log" | tail -8
echo TEST_EXIT=$TEST
ls -la "$OUT/flight.mov"
