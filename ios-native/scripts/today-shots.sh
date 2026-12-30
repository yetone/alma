#!/bin/zsh
# Build the app for the simulator and shoot the Personal Today page:
# three states (output / empty / needs) × light/dark × two phones.
set -euo pipefail
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd ${0:a:h}/..
xcodegen -q >/dev/null
DD=${DD:-$PWD/DerivedData}
scripts/xcodebuild-debug.sh -project Alma.xcodeproj -scheme Alma -configuration Debug \
  -destination 'id=7982C8ED-3916-48DC-91CF-72AED3BF03A9' -derivedDataPath $DD -skipPackagePluginValidation -skipMacroValidation CODE_SIGNING_ALLOWED=NO build -quiet 2>&1 | awk '/error|warning: .*TodayView/ && n++ < 40'
APP=$(ls -d $DD/Build/Products/Debug-iphonesimulator/Alma.app)
S=~/runs/today-shots; mkdir -p $S
for dev in ${=DEVICES:-today-17pm today-17e}; do
  udid=$(xcrun simctl list devices available | grep -F "    $dev (" | head -1 | sed -E 's/.*\(([0-9A-F-]{36})\).*/\1/')
  xcrun simctl boot $udid 2>/dev/null || true
  xcrun simctl bootstatus $udid -b >/dev/null
  xcrun simctl install $udid $APP
  bid=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' $APP/Info.plist)
  xcrun simctl spawn $udid defaults write $bid AppleLanguages -array zh-Hans
  for mode in ${=MODES:-light dark}; do
    xcrun simctl ui $udid appearance $mode
    for st in ${=STATES:-output empty needs}; do
      xcrun simctl terminate $udid $bid 2>/dev/null || true
      env SIMCTL_CHILD_ALMA_DEV_PAIR="alma://connect?u=http://127.0.0.1:9" SIMCTL_CHILD_ALMA_DEV_SCREEN=today SIMCTL_CHILD_ALMA_DEV_NO_SAFE_MODE=1 SIMCTL_CHILD_ALMA_DEV_TODAY=$st ${=EXTRA_ENV:-} xcrun simctl launch $udid $bid >/dev/null
      sleep ${WAIT:-5}
      xcrun simctl io $udid screenshot "$S/today-${st}-${mode}-${dev// /_}.png" >/dev/null 2>&1
    done
  done
  xcrun simctl terminate $udid $bid 2>/dev/null || true
  [[ -n ${KEEP:-} ]] || xcrun simctl shutdown $udid || true
done
ls $S
