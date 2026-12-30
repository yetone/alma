#!/bin/bash
# Slim boot of ONE shut-down iPhone simulator, to save memory while debugging chat.
# It boots the device, then unloads the jobs below with `launchctl bootout`. That
# lasts for this boot only and writes nothing to the device or the runtime.
# Not `simctl boot --disabledJob`: iOS 27.3 (24C64) accepts it and starts the jobs anyway.
#
#   cd ios-native
#   ./scripts/boot-slim.sh <udid>      # udid from: xcrun simctl list devices available
#   ./scripts/boot-slim.sh --self-test # checks the refusals, touches no simulator
#
# Back to full: xcrun simctl shutdown <udid> && xcrun simctl boot <udid>
#
# Off in a slim boot: widgets, Live Activities, wallpaper, Siri and speech, Apple
# Intelligence, Spotlight search, Health, Home, Mail, Calendar, Reminders, contacts,
# iCloud, stores, Wallet, Screen Time, Find My, Watch. Use a normal boot to test those.
# The home screen can still show widgets and wallpaper: they are old pictures.
set -u

# Verified on these builds only. A new Xcode or runtime can rename jobs: measure again first.
XCODE=27C47
RUNTIME=24C64

# Each one ran on a normal boot of this runtime. Chat, keyboard, photos, files, paste,
# notifications, audio and accessibility (XCUITest) jobs stay.
JOBS=(
    # widgets, Live Activities, wallpaper
    chronod liveactivitiesd PosterBoard
    # Siri and speech
    assistantd assistant_cdmd siriactionsd siriinferenced siriknowledged sirittsd
    siri.context.service corespeechd voicebankingd
    # Apple Intelligence, analysis, search
    intelligenceflowd intelligencecontextd intelligenceplatformd intelligencetasksd
    generativeexperiencesd modelcatalogd modelmanagerd suggestd textunderstandingd
    mediaanalysisd photoanalysisd translationd searchd spotlightknowledged.updater
    hybridsearchd parsecd parsec-fbf
    # Health, fitness, Home
    healthd healthappd healthcontentd finhealthd sleepd activitysharingd activityawardsd
    fitnesscoachingd fitnessintelligenced fitcore homed homeeventsd
    # Mail, calendar, messages, phone, contacts
    email.maild icloudmailagent dataaccess.dataaccessd remindd calaccessd
    telephonyutilities.callservicesd contactsd peopled sociallayerd
    # iCloud
    cloudd syncdefaultsd cmfsyncagent cdpd bird
    # stores, media, Wallet, ads
    appstored itunesstored itunescloudd storekitd amsaccountsd amsengagementd
    amsondevicestoraged passd financed videosubscriptionsd weatherd gamed
    ap.adprivacyd ap.promotedcontentd jetpackassetd triald geoanalyticsd
    # Screen Time and family
    ScreenTimeAgent ScreenTimeSettingsAgent FamilyControlsAgent ManagedSettingsAgent
    UsageTrackingAgent familycircled
    # Safari data, devices nearby, Watch, the rest
    SafariBookmarksSyncAgent WebBookmarks.webbookmarksd Safari.passwordbreachd
    avatarsd stickersd findmy.findmylocated routined navd biomed rapportd wcd
    nanoregistryd nanoregistrylaunchd nanoprefsyncd.2 nanotimekitcompaniond
    mobiletimerd tvremoted carkitd
)

die() { echo "boot-slim: $*" >&2; exit 1; }

# Refuses everything but a full UDID of a shut-down iPhone on the verified builds.
check() {
    [[ $1 =~ ^[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$ ]] ||
        die "give one full simulator UDID, not '$1' (no name, no 'booted')"
    local build
    build=$(xcodebuild -version | awk '/^Build version/ {print $3}')
    [ "$build" = "$XCODE" ] || die "Xcode build '$build' is not verified (only $XCODE); boot normally"
    xcrun simctl list -j devices runtimes | /usr/bin/python3 -I -c '
import json, sys
udid, runtime = sys.argv[1], sys.argv[2]
def die(why): sys.exit("boot-slim: " + why)
d = json.load(sys.stdin)
builds = {r["identifier"]: r["buildversion"] for r in d["runtimes"]}
hits = [(rt, x) for rt, devs in d["devices"].items() for x in devs
        if x["udid"].upper() == udid.upper() and x.get("isAvailable")]
if len(hits) != 1: die("no available simulator has the UDID " + udid)
rt, x = hits[0]
if ".SimDeviceType.iPhone-" not in x["deviceTypeIdentifier"]: die(x["name"] + " is not an iPhone")
if builds.get(rt) != runtime: die("runtime build %s is not verified (only %s); boot normally" % (builds.get(rt), runtime))
if x["state"] != "Shutdown":
    die("%s is %s. If nobody uses it: xcrun simctl shutdown %s" % (x["name"], x["state"], x["udid"]))
' "$1" "$RUNTIME" || exit 1
}

boot_slim() {
    check "$1"
    # No retry, shutdown or normal boot on failure: another task may own the device by then.
    xcrun simctl boot "$1" ||
        die "simctl did not boot $1 (if it says Booted, another task started it first: leave it)"
    # perl's alarm bounds the wait; bootstatus without -b never boots anything itself.
    perl -e 'alarm shift; exec @ARGV' 300 xcrun simctl bootstatus "$1" ||
        die "$1 was not ready in 300 s and is left as it is; no job was unloaded"
    # A job that is not loaded makes bootout fail, so judge by what still runs.
    printf 'user/501/com.apple.%s\n' "${JOBS[@]}" |
        xargs -P 8 -n 1 xcrun simctl spawn "$1" launchctl bootout >/dev/null 2>&1
    local list left try
    for try in 1 2 3 4 5 6 7 8 9 10; do # a stopping job takes a few seconds to leave
        list=$(xcrun simctl spawn "$1" launchctl list) || die "could not list the jobs on $1; it is left booted"
        # Column 1 is the PID, "-" for a job that is not running.
        left=$(awk '$1 != "-" {print $3}' <<<"$list" | grep -Fx -f <(printf 'com.apple.%s\n' "${JOBS[@]}"))
        [ -z "$left" ] && break
        sleep 1
    done
    [ -z "$left" ] || die "$1 is left booted, but these jobs still run after $try tries: ${left//$'\n'/ }"
    cat <<EOF
Slim boot ready: ${#JOBS[@]} jobs are off until $1 shuts down.
Everyone else who uses this device gets the slim one too. When you are done:
  xcrun simctl shutdown $1
and boot it normally (xcrun simctl boot $1) before you test widgets, Live Activities or system UI.
EOF
}

self_test() {
    local u=11111111-2222-3333-4444-555555555555 fail=0
    # Stand-ins for Xcode: one device whose type, runtime and state each case sets.
    xcodebuild() { echo "Build version $FAKE_XCODE"; }
    xcrun() {
        case "$2" in
        spawn) [ "$5" = list ] && printf '1\t0\t%s\n' "$FAKE_LOADED" ;;
        list) echo '{"runtimes":[{"identifier":"r","buildversion":"'"$FAKE_RUNTIME"'"}],"devices":{"r":[{"udid":"'"$u"'","name":"fake","isAvailable":true,"deviceTypeIdentifier":"x.SimDeviceType.'"$FAKE_TYPE"'","state":"'"$FAKE_STATE"'"}]}}' ;;
        boot) echo BOOTED; return "$FAKE_BOOT" ;;
        esac
    }
    perl() { return "$FAKE_READY"; }
    xargs() { :; }
    expect() { # expect <text in the output> <argument>
        local out
        out=$(boot_slim "$2" 2>&1)
        case "$out" in *"$1"*) echo "ok: $1" ;; *) echo "FAIL: wanted '$1', got: $out"; fail=1 ;; esac
    }
    FAKE_XCODE=$XCODE FAKE_RUNTIME=$RUNTIME FAKE_TYPE=iPhone-17 FAKE_STATE=Shutdown FAKE_BOOT=0 FAKE_READY=0 FAKE_LOADED=com.apple.SpringBoard
    expect "Slim boot ready" $u
    expect "full simulator UDID" ""
    expect "full simulator UDID" booted
    expect "full simulator UDID" "iPhone 17"
    expect "no available simulator" 99999999-2222-3333-4444-555555555555
    FAKE_STATE=Booted expect "is Booted" $u
    FAKE_TYPE=iPad-A16 expect "not an iPhone" $u
    FAKE_RUNTIME=1A1 expect "runtime build 1A1" $u
    FAKE_XCODE=1A1 expect "Xcode build '1A1'" $u
    FAKE_BOOT=149 expect "did not boot" $u
    FAKE_READY=142 expect "not ready in 300 s" $u
    sleep() { :; }
    FAKE_LOADED=com.apple.chronod expect "still run after 10 tries: com.apple.chronod" $u
    return $fail
}

case "${1-}" in
--self-test) self_test ;;
-h | --help) sed -n '2,/^set -u/p' "$0" | sed '$d' ;;
*)
    [ $# -eq 1 ] || die "usage: ./scripts/boot-slim.sh <udid>"
    boot_slim "$1"
    ;;
esac
