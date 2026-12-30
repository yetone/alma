#!/bin/zsh
# Run the full-screen Computer page's UI tests on a simulator of its own
# (created and deleted here). TESTS overrides the classes run.
set -uo pipefail
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd ${0:a:h}/..
xcodegen -q >/dev/null
rt=$(xcrun simctl list runtimes available | grep -oE 'com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9-]+$' | tail -1)
udid=$(xcrun simctl create screenfull-ui-$$ "${DEVICE:-iPhone 17 Pro}" $rt)
trap 'xcrun simctl shutdown $udid 2>/dev/null; xcrun simctl delete $udid 2>/dev/null' EXIT
only=()
for t in ${=TESTS:-ScreenTopBandUITests ScreenLandscapeKeyboardUITests ScreenCanvasFitUITests ScreenTurnButtonUITests ScreenControlFingerUITests ScreenFullStaysUITests ScreenZoomUITests ScreenPadCloseUITests ScreenGesturesHintUITests ScreenWidePageUITests ScreenFoldFitUITests ScreenPadSliverUITests ScreenTouchAlignUITests}; do
  only+=(-only-testing:AlmaUITests/$t)
done
scripts/xcodebuild-debug.sh test -project Alma.xcodeproj -scheme AlmaUITests -destination "id=$udid" \
  -parallel-testing-enabled NO \
  -skipPackagePluginValidation -skipMacroValidation $only 2>&1 \
  | grep -E "Test Case .*(passed|failed)|error: .*XCT|: error:|\*\* TEST|Executed" | grep -v "failed with exit code 0"
