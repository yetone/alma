#!/bin/zsh
# Usage: tf.sh  — archive origin/main's ios-native (freshly fetched; never a worktree's HEAD,
# so the newest TestFlight build always has everything pushed), build the MARKETING_VERSION in its project.yml, upload, add to Alma Public, submit for beta review.
#
# Run it as ~/.local/share/alma-tf/tf.sh: that launcher fetches origin/main
# and runs this file from there. The signing profiles and entitlements
# (./sign, profiles expire 2027-05-23), the App Store Connect key and the
# helper scripts (train-floor.mjs, asc-submit.mjs) stay in
# ~/.local/share/alma-tf, outside the repo.
#
# Built with the iOS 27 SDK (Xcode 27.2 on the build Mac, TF_HOST):
# with the iOS 26 SDK the app is letterboxed in a phone-sized window on iPhone
# Duo's inner display. Xcode 27 refuses ad hoc signing, so the build host
# archives unsigned and this Mac signs: frameworks, then the widget and the
# app with the App Store profiles and entitlements, then exports and uploads.
#
# One run at a time, and the newest wins. A run takes the lock and cancels
# the run that held it: that run's archive on the build host, its export,
# upload and submit. Nothing queues, like a release tag that supersedes the
# release run before it. Each run has its own directories here and on the
# build host, with its own DerivedData, so a cancelled run cannot break the
# next one's archive. Both runs' logs say which run cancelled which, and at
# what stage.
set -e
P=$HOME/.local/share/alma-tf
# Machine settings live outside the repo, in $P/tf.env, e.g.
#   : ${TF_HOST:=buildmac}              # ssh alias of the Xcode 27 Mac (TF_HOST=... tf.sh overrides)
#   : ${TF_REMOTE_XDEV:=/Volumes/ssd/dev}  # roomy disk on it, when mounted
#   ALMA_REPO=$HOME/src/alma            # this Mac's clone
# "$TF_HOST-run" must be a runner that copies the cwd to the host and runs a command there.
[ -f $P/tf.env ] && . $P/tf.env
G=${ALMA_REPO:-$HOME/workspace/projects/alma}
W=${TMPDIR:-/tmp}/alma-tf; mkdir -p $W
[[ $0 == $W/tf.sh.<-> ]] && rm -f $0   # the launcher's copy of origin/main's script
[ -n "$1" ] && echo "note: ignoring $1 — always building origin/main; push your commits first"
H=${TF_HOST:?set TF_HOST (the build Mac) in $P/tf.env}
LOCK=$P/.tf.lock     # "<pid> <run dir>" of the newest run

# Run dirs of runs that are gone (a failed run keeps its dir for a look).
for d in $W/run-*(N/); do kill -0 ${d##*-} 2>/dev/null || rm -rf $d; done
D=$W/run-$(date +%Y%m%d-%H%M%S)-$$; mkdir -p $D
info() { print -r -- "$1=$2" >> $D/info; }   # the last line of a key wins
get() { sed -nE "s/^$2=//p" $1/info 2>/dev/null | tail -1; }
STAGE=start; B=; C=; R=
stage() { STAGE=$1; info stage $1; }
# Before each stage: stop if a newer run has taken the lock.
mine() {
  local h=$(cut -d' ' -f1 $LOCK 2>/dev/null)
  if [[ -n $h && $h != $$ ]] && kill -0 $h 2>/dev/null; then
    echo "tf.sh: cancelled before $1 — a newer tf.sh (pid $h) took over; build ${B:-not yet numbered} (origin/main ${C:-?}) was not uploaded"
    exit 143
  fi
  stage $1
}
# The build host's copy of the source and this run's archive and DerivedData.
# The pattern ends in [/] and the commands below never write the dir with a
# slash after it, so pkill never matches the shell running them.
remote_cleanup() { # host remote-dir
  ssh -o ConnectTimeout=10 -o LogLevel=ERROR $1 "pkill -TERM -f '$2[/]'; for i in \$(seq 1 30); do pgrep -f '$2[/]' >/dev/null || break; sleep 1; done; pkill -KILL -f '$2[/]'; s=\$(cat '$2'/src 2>/dev/null); rm -rf '$2'; case \$s in */runs/*) rm -rf \"\$s\";; esac; true" || true
}
finish() {
  local rc=$?
  [ -n "$R" ] && remote_cleanup $H $R
  (( rc == 0 )) && rm -rf $D
  return $rc
}
trap finish EXIT
on_term() {
  local h=$(cut -d' ' -f1 $LOCK 2>/dev/null) by="killed (SIGTERM)"
  [[ -n $h && $h != $$ ]] && by="cancelled — a newer tf.sh (pid $h) took over"
  echo "tf.sh: $by at stage $STAGE; this run (pid $$, build ${B:-not yet numbered}, origin/main ${C:-?}) stops here"
  case $STAGE in upload|submit) echo "  build $B may already be on App Store Connect; it stays unsubmitted";; esac
  exit 143
}
trap on_term TERM
trap 'exit 130' INT

# Take the lock, then cancel the run that held it.
prev=$(cat $LOCK 2>/dev/null) || true
print -r -- "$$ $D" >| $LOCK.$$ && mv -f $LOCK.$$ $LOCK
info host $H; info since "$(date '+%Y-%m-%d %H:%M:%S')"; stage start
op=${prev%% *}; od=${prev#* }
tree() { local c; for c in $(pgrep -P $1); do tree $c; done; print $1; }
if [[ -n $op && $op != $$ ]] && kill -0 $op 2>/dev/null && ps -o command= -p $op | grep -q 'tf\.sh'; then
  ob=$(get $od build); os=$(get $od stage); oh=$(get $od host); orr=$(get $od remote)
  echo "cancelling the earlier tf.sh: pid $op, started $(get $od since), build ${ob:-not yet numbered}, origin/main $(get $od commit), at stage $os on ${oh:-?} — the newest run wins"
  case $os in upload|submit) echo "  its build $ob may already be on App Store Connect; it stays unsubmitted, superseded by this run";; esac
  pids=($(tree $op))
  # The script first, so its TERM trap is waiting when its children die.
  kill -TERM $op ${pids:#$op} 2>/dev/null || true
  [ -n "$orr" ] && remote_cleanup $oh $orr
  for i in {1..30}; do kill -0 $op 2>/dev/null || break; sleep 1; done
  if kill -0 $op 2>/dev/null; then kill -KILL $op ${pids:#$op} 2>/dev/null || true; fi
  echo "  pid $op is gone"
fi

mine version
git -C $G fetch -q origin main
# The version is origin/main's project.yml (bumped there, in a commit), not a value forced here.
# One train only: a TF_VERSION that differs from project.yml split testers
# across 1.68 and 1.69 (2026-11-05), so it is refused.
V=${TF_VERSION:-$(git -C $G show origin/main:ios-native/project.yml | sed -nE 's/.*MARKETING_VERSION: "([0-9.]+)".*/\1/p' | head -1)}
[ -n "$V" ] || { echo "no MARKETING_VERSION in origin/main project.yml"; exit 1; }
PV=$(git -C $G show origin/main:ios-native/project.yml | sed -nE 's/.*MARKETING_VERSION: "([0-9.]+)".*/\1/p' | head -1)
[ "$V" = "$PV" ] || { echo "refusing TF_VERSION=$V: origin/main ships $PV — one TestFlight train only"; exit 1; }
# A commit can also move project.yml back (6e4d62c9 set 1.68 on 2026-11-05 and
# shipped 202611052149 as a second train). Never build below the live train.
FLOOR=$(cd $P && node train-floor.mjs) || { echo "cannot read the live TestFlight version; not building"; exit 1; }
[ "$(printf '%s\n%s\n' "$FLOOR" "$V" | sort -t. -k1,1n -k2,2n -k3,3n | head -1)" = "$FLOOR" ] || { echo "refusing $V: TestFlight's live train is $FLOOR — a lower version splits testers. Fix MARKETING_VERSION on origin/main"; exit 1; }
echo "train $V (live train $FLOOR)"
C=$(git -C $G rev-parse --short origin/main); info commit $C
echo "source origin/main $C: $(git -C $G log -1 --format=%s $C)"
mkdir -p $D/src
git -C $G archive $C ios-native | tar -x -C $D/src
cd $D/src/ios-native
if [ -n "$TF_VERSION" ]; then sed -i '' -E 's/MARKETING_VERSION: "[0-9.]+"/MARKETING_VERSION: "'$V'"/' project.yml; fi
grep -m1 -n MARKETING_VERSION project.yml

mine archive
# Build numbers only go up: a cancelled run may already have uploaded this minute's.
B=$(date +%Y%m%d%H%M); LB=$(cat $P/.tf.lastbuild 2>/dev/null || echo 0)
[[ $B -gt $LB ]] || echo "build $LB is taken; waiting for the next minute"
while [[ $B -le $LB ]]; do sleep 5; B=$(date +%Y%m%d%H%M); done
print $B >| $P/.tf.lastbuild; info build $B
echo "build $V $B (iOS 27 SDK on $H)"
XD=${TF_REMOTE_XDEV:-/nonexistent}
RB=$(ssh -o ConnectTimeout=10 $H "if [ -d '$XD' ]; then echo '$XD'/alma-tf27; else echo \$HOME/alma-tf27; fi") || true
[ -n "$RB" ] || { echo "$H does not answer"; exit 1; }
R=$RB/$B-$$; info remote $R
# Swift packages are fetched once per host into $RB/SourcePackages; only the
# run holding the lock uses it.
cat >| .tf-archive.sh <<EOF
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
set -e
rm -rf $R; mkdir -p $R $RB/SourcePackages; echo \$PWD >| $R/src
PATH=\$PATH:\$HOME/sdk/xcodegen/bin xcodegen generate -q
xcodebuild archive -project Alma.xcodeproj -scheme Alma -configuration Release -destination 'generic/platform=iOS' -archivePath $R/Alma.xcarchive -derivedDataPath $R/DerivedData -clonedSourcePackagesDirPath $RB/SourcePackages CURRENT_PROJECT_VERSION=$B CODE_SIGNING_ALLOWED=NO -skipPackagePluginValidation -skipMacroValidation > $R/archive.log 2>&1 || { grep -m8 'error:' $R/archive.log; exit 1; }
cd $R && rm -rf DerivedData && tar -czf a.tgz Alma.xcarchive
EOF
# $R/ on the command line lets a cancelling run's pkill find this script too.
$H-run zsh .tf-archive.sh $R/
scp -q $H:$R/a.tgz $D/ && (cd $D && tar -xzf a.tgz)
remote_cleanup $H $R; R=

mine sign
A=$D/Alma.xcarchive/Products/Applications/Alma.app
plutil -p $A/Info.plist | grep -q '"DTSDKName" => "iphoneos27' || { echo "not built with the iOS 27 SDK"; exit 1; }
ID=$(security find-identity -v -p codesigning | awk '/Apple Distribution: .*LY7MVTUDZG/{print $2; exit}')
for f in $A/Frameworks/*.framework(N) $A/Frameworks/*.dylib(N); do codesign -f -s $ID --timestamp=none $f; done
# 离线签名使用独立的权限文件。只改本次构建的副本，不替换主应用默认的钥匙串组。
for k in app widget; do
  cp $P/sign/$k.ent $D/$k.ent
  groups=keychain-access-groups
  group=LY7MVTUDZG.me.yetone.alma.widgets
  if ! plutil -extract $groups xml1 -o - $D/$k.ent >/dev/null 2>&1; then
    plutil -insert $groups -json '[]' $D/$k.ent
    plutil -insert $groups -string "$(plutil -extract application-identifier raw $D/$k.ent)" -append $D/$k.ent
  fi
  if ! plutil -extract $groups xml1 -o - $D/$k.ent | grep -Fq "<string>$group</string>"; then
    plutil -insert $groups -string $group -append $D/$k.ent
  fi
done
for x in $A/PlugIns/*.appex(N); do
  k=widget; ent=$D/widget.ent
  if [[ ${x:t} == AlmaShare.appex ]]; then k=share; ent=$P/sign/share.ent; fi
  cp $P/sign/$k.mobileprovision $x/embedded.mobileprovision
  codesign -f -s $ID --entitlements $ent --timestamp=none $x
done
cp $P/sign/app.mobileprovision $A/embedded.mobileprovision
codesign -f -s $ID --entitlements $D/app.ent --timestamp=none $A
codesign --verify --deep --strict $A
xcodebuild -exportArchive -archivePath $D/Alma.xcarchive -exportPath $D/export -exportOptionsPlist $P/ExportOptions.plist -allowProvisioningUpdates >| $D/export.log 2>&1 || { tail -5 $D/export.log; exit 1; }

mine upload
xcrun altool --upload-app -f $D/export/Alma.ipa -t ios --apiKey "$ASC_KEY_ID" --apiIssuer "$ASC_ISSUER_ID" 2>&1 | tail -2

mine submit
cd $P && node asc-submit.mjs $B
