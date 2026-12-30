#!/bin/zsh
# Films the finger's wake (TouchRipple) on an iOS simulator of its own:
# builds, runs TouchRippleUITests while `simctl io recordVideo` rolls, and
# leaves the movie at $OUT/ripple.mov. Run from ios-native/.
set -u
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
OUT=${OUT:-$PWD/.ripple-film}
NAME=touch-ripple
DD=${DD:-$PWD/DerivedData}
mkdir -p "$OUT"
SIM=$(xcrun simctl list devices available | awk -v n="$NAME" '$0 ~ "    "n" \\(" {gsub(/[()]/,"",$2); print $2; exit}')
if [ -z "$SIM" ]; then
  RT=$(xcrun simctl list runtimes | awk '/iOS 27/ {print $NF}' | tail -1)
  SIM=$(xcrun simctl create "$NAME" "iPhone 17 Pro" "$RT")
fi
xcrun simctl boot "$SIM" 2>/dev/null; xcrun simctl bootstatus "$SIM" -b >/dev/null
xcodegen generate >/dev/null || exit 1
"${0:a:h}/xcodebuild-debug.sh" build-for-testing -project Alma.xcodeproj -scheme AlmaUITests -destination "id=$SIM" \
  -derivedDataPath "$DD" -skipPackagePluginValidation -skipMacroValidation > "$OUT/build.log" 2>&1 || { echo BUILD_FAILED; grep -E "error:" "$OUT/build.log" | head -20; exit 1; }
rm -f "$OUT/ripple.mov"
xcrun simctl io "$SIM" recordVideo --codec h264 --force "$OUT/ripple.mov" > "$OUT/rec.log" 2>&1 &
REC=$!
xcrun simctl spawn "$SIM" log stream --style compact --predicate 'eventMessage CONTAINS "TouchRipple:"' > "$OUT/app.log" 2>&1 &
LOG=$!
sleep 2
"${0:a:h}/xcodebuild-debug.sh" test-without-building -project Alma.xcodeproj -scheme AlmaUITests -destination "id=$SIM" \
  -derivedDataPath "$DD" -only-testing:AlmaUITests/TouchRippleUITests${ONLY:+/$ONLY} > "$OUT/test.log" 2>&1
TEST=$?
kill -INT $REC; wait $REC 2>/dev/null
kill $LOG 2>/dev/null
grep "TouchRipple:" "$OUT/app.log" | sort | uniq -c | sort -rn | head -5
grep -E "Test Case|error|passed|failed" "$OUT/test.log" | tail -8
echo TEST_EXIT=$TEST
ls -la "$OUT/ripple.mov"
