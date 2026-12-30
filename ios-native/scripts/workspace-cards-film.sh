#!/bin/zsh
# Film the Agents home's workspace cards while "N More" opens and closes
# (ALMA_DEV_HERDR_CARDS_TOGGLE taps it every 2.5s), over a Mac with many
# workspaces. The cards already shown must hold still. Writes
# ~/runs/wscards-film/<name>.mp4 (NAME=before|after, default "film").
# Uses a simulator of its own, created and deleted here.
set -euo pipefail
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd ${0:a:h}/..
xcodegen -q >/dev/null
DD=${DD:-$PWD/DerivedData}
scripts/xcodebuild-debug.sh -project Alma.xcodeproj -scheme Alma -configuration Debug \
  -destination 'generic/platform=iOS Simulator' -derivedDataPath $DD -skipPackagePluginValidation -skipMacroValidation CODE_SIGNING_ALLOWED=NO build -quiet 2>&1 | awk '/error/ && n++ < 40'
APP=$(ls -d $DD/Build/Products/Debug-iphonesimulator/Alma.app)
S=~/runs/wscards-film; mkdir -p $S
rt=$(xcrun simctl list runtimes available | grep -oE 'com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9-]+$' | tail -1)
udid=$(xcrun simctl create wscards-film-$$ "iPhone 17 Pro" $rt)
trap 'kill $rec 2>/dev/null; xcrun simctl shutdown $udid 2>/dev/null; xcrun simctl delete $udid 2>/dev/null' EXIT
xcrun simctl boot $udid
xcrun simctl bootstatus $udid -b >/dev/null
xcrun simctl install $udid $APP
bid=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' $APP/Info.plist)
xcrun simctl ui $udid appearance ${MODE:-light}
out=$S/${NAME:-film}.mp4; rm -f $out
env SIMCTL_CHILD_ALMA_DEV_SCREEN=herdr SIMCTL_CHILD_ALMA_DEV_NO_SAFE_MODE=1 SIMCTL_CHILD_ALMA_DEV_HERDR_SPACES=1 \
  SIMCTL_CHILD_ALMA_DEV_HERDR_CARDS_TOGGLE=1 \
  xcrun simctl launch $udid $bid -agents.workspaceStyle cards >/dev/null
sleep ${WAIT:-6}
xcrun simctl io $udid recordVideo --codec=h264 --force $out &
rec=$!
sleep ${SECS:-11}
kill -INT $rec; wait $rec 2>/dev/null || true
xcrun simctl io $udid screenshot $S/${NAME:-film}.png >/dev/null 2>&1
ls -la $S
