#!/bin/zsh
# Build the app for the simulator and shoot the Agents list's time ×
# project scrubber, open on a time row and on a project cell, light and
# dark. Uses a simulator of its own (created and deleted here), so a phone
# someone else booted is left alone.
set -euo pipefail
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd ${0:a:h}/..
xcodegen -q >/dev/null
DD=${DD:-$HOME/runs/scrub-dd}
xcodebuild -project Alma.xcodeproj -scheme Alma -configuration Debug \
  -destination 'generic/platform=iOS Simulator' -derivedDataPath $DD -skipPackagePluginValidation -skipMacroValidation CODE_SIGNING_ALLOWED=NO build -quiet 2>&1 | grep -E "error" | head -40 || true
APP=$(ls -d $DD/Build/Products/Debug-iphonesimulator/Alma.app)
S=~/runs/scrub-shots; rm -rf $S; mkdir -p $S
rt=$(xcrun simctl list runtimes available | grep -oE 'com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9-]+$' | tail -1)
udid=$(xcrun simctl create scrub-shots-$$ "iPhone 17 Pro" $rt)
trap 'xcrun simctl shutdown $udid 2>/dev/null; xcrun simctl delete $udid 2>/dev/null' EXIT
xcrun simctl boot $udid
xcrun simctl bootstatus $udid -b >/dev/null
xcrun simctl install $udid $APP
bid=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' $APP/Info.plist)
for lang in ${=LANGS:-en zh-Hans}; do
  xcrun simctl spawn $udid defaults write $bid AppleLanguages -array $lang
  for mode in light dark; do
    xcrun simctl ui $udid appearance $mode
    for cell in 1,0 1,1; do
      xcrun simctl terminate $udid $bid 2>/dev/null || true
      env SIMCTL_CHILD_ALMA_DEV_SCREEN=herdr SIMCTL_CHILD_ALMA_DEV_NO_SAFE_MODE=1 SIMCTL_CHILD_ALMA_DEV_HERDR_MANY=1 \
        SIMCTL_CHILD_ALMA_DEV_HERDR_ICONS=mark \
        SIMCTL_CHILD_ALMA_DEV_HERDR_SCRUB=$cell xcrun simctl launch $udid $bid >/dev/null
      sleep ${WAIT:-8}
      xcrun simctl io $udid screenshot "$S/scrub-$lang-$mode-${cell/,/-}.png" >/dev/null 2>&1
    done
  done
done
ls $S
