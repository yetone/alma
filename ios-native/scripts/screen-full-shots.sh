#!/bin/zsh
# Build the app for the simulator and shoot the full-screen Computer page
# over the stand-in Mac: upright and sideways, at rest (the picture edge to
# edge, the handle and the corner keyboard button), with the bar down, and
# with the keys up. Uses a simulator of its own (created and deleted here).
# DEVICE picks the simulator ("iPhone 17 Pro" by default).
set -euo pipefail
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd ${0:a:h}/..
xcodegen -q >/dev/null
DD=${DD:-$PWD/DerivedData}
scripts/xcodebuild-debug.sh -project Alma.xcodeproj -scheme Alma -configuration Debug \
  -destination 'generic/platform=iOS Simulator' -derivedDataPath $DD -skipPackagePluginValidation -skipMacroValidation CODE_SIGNING_ALLOWED=NO build -quiet 2>&1 | awk '/error/ && n++ < 40'
APP=$(ls -d $DD/Build/Products/Debug-iphonesimulator/Alma.app)
S=~/runs/screenfull-shots; rm -rf $S; mkdir -p $S
rt=$(xcrun simctl list runtimes available | grep -oE 'com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9-]+$' | tail -1)
udid=$(xcrun simctl create screenfull-shots-$$ "${DEVICE:-iPhone 17 Pro}" $rt)
trap 'xcrun simctl shutdown $udid 2>/dev/null; xcrun simctl delete $udid 2>/dev/null' EXIT
xcrun simctl boot $udid
xcrun simctl bootstatus $udid -b >/dev/null
xcrun simctl install $udid $APP
bid=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' $APP/Info.plist)
for shot in ${=SHOTS:-up:rest up:chrome up:keys side:rest side:chrome side:keys}; do
  turn=${shot%%:*} kind=${shot#*:}
  xcrun simctl terminate $udid $bid 2>/dev/null || true
  env SIMCTL_CHILD_ALMA_DEV_SCREEN_FULL=1 SIMCTL_CHILD_ALMA_DEV_SCREEN_FAKE_FRAME=1 SIMCTL_CHILD_ALMA_DEV_NO_SAFE_MODE=1 \
    SIMCTL_CHILD_ALMA_DEV_SCREEN_PHONE_DISPLAY=1 SIMCTL_CHILD_ALMA_DEV_SCREEN_MOUSE=touch \
    SIMCTL_CHILD_ALMA_DEV_ORIENTATION=$([[ $turn == side ]] && echo landscape || echo portrait) \
    SIMCTL_CHILD_ALMA_DEV_SCREEN_CHROME=$([[ $kind == chrome ]] && echo 1 || echo 0) \
    xcrun simctl launch $udid $bid -AppleLanguages '(en)' -screen.mouseMode NO -screen.fitPhone YES \
      -screen.mouseHintSeen YES -screen.touchHintSeen YES -screen.keysShown $([[ $kind == keys ]] && echo YES || echo NO) >/dev/null
  sleep ${WAIT:-10}
  xcrun simctl io $udid screenshot "$S/$turn-$kind.png" >/dev/null 2>&1
done
ls $S
