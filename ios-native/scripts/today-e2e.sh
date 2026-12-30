#!/bin/zsh
# Today page against a real server: builds the headless Node server from
# this tree, seeds a main conversation (150 messages, the report 130 back)
# and a day of runs, checks GET /api/personal/today, then opens the page in
# the simulator and taps the routine's row, which must page the
# conversation back to its message. Run on macOS after today-shots.sh built
# the app: zsh ios-native/scripts/today-e2e.sh
set -euo pipefail
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
cd ${0:a:h}/../..
ln -sfn ~/alma-srv-origin/node_modules node_modules
npx tsx scripts/build-server.ts >/dev/null
H=~/runs/today-e2e-home; S=~/runs/today-shots; PORT=23071
rm -rf $H; mkdir -p $H/data $S
start() {
  HOME=$H ALMA_PORT=$PORT ALMA_DATA_DIR=$H/data ALMA_USER_DATA_DIR=$H/data node bin/server.mjs >>$H/server.log 2>&1 &
  echo $! >$H/pid
  for i in {1..90}; do curl -sf localhost:$PORT/api/health >/dev/null && return; sleep 1; done
  tail -40 $H/server.log; exit 1
}
stop() { kill $(cat $H/pid) 2>/dev/null; sleep 2 }
trap stop EXIT
start
T=$(curl -sf -XPOST localhost:$PORT/api/threads -H 'content-type: application/json' -d '{"title":"Alma"}' | node -pe 'JSON.parse(require("fs").readFileSync(0)).id')
curl -sf -XPUT localhost:$PORT/api/personal/main -H 'content-type: application/json' -d "{\"threadId\":\"$T\"}" >/dev/null
stop
DB=$(find $H -name '*.db' -size +10k | head -1)
STATE=$(find $H -name state.json | head -1)
echo "db=$DB state=$STATE thread=$T"
T=$T DB=$DB STATE=$STATE node --input-type=module <<'EOF'
import { createRequire } from 'module';
import fs from 'fs';
const require = createRequire(process.cwd() + '/');
const Database = require('better-sqlite3');
const { T, DB, STATE } = process.env;
const db = new Database(DB);
const now = Date.now();
const iso = ms => new Date(ms).toISOString();
const ins = db.prepare(`INSERT INTO chat_messages (id, thread_id, parent_id, slot_id, depth, message, timestamp, metadata, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`);
let parent = null, target = null, targetAt = null;
for (let i = 0; i < 150; i++) {
  const at = iso(now - (150 - i) * 60_000);
  const id = i === 20 ? 'm-target' : i === 21 ? 'm-files' : `m${i}`;
  const role = i === 21 ? 'assistant' : i % 2 ? 'assistant' : 'user';
  const text = i === 20 ? 'TARGET: Morning brief — three PRs wait for review' : `${role} line ${i}`;
  const parts = i === 21 ? [] : [{ type: 'text', text }];
  const meta = i === 21 ? { endResources: [{ type: 'file', path: '/tmp/brief.pdf', title: 'brief.pdf' }] } : {};
  ins.run(id, T, parent, id, i, JSON.stringify({ id, role: i === 20 ? 'assistant' : role, parts }), at, JSON.stringify(meta), at, at);
  if (i === 20) targetAt = at;
  parent = id;
}
db.prepare(`UPDATE chat_threads SET metadata='{}' WHERE id=?`).run(T);
const st = JSON.parse(fs.readFileSync(STATE, 'utf8'));
const run = (o) => ({ source: 'test', costUsd: 0, ...o });
st.runs = [
  run({ id: 'r-brief', kind: 'routine', title: 'Morning brief', status: 'done', threadId: 'other', startedAt: iso(Date.parse(targetAt) - 60_000), completedAt: targetAt, summary: '## Morning brief\nThree PRs wait for review', reportMessageId: 'm-target' }),
  run({ id: 'r-fail', kind: 'dispatch', title: 'Deploy alma.now', status: 'failed', threadId: 'other2', startedAt: iso(now - 30 * 60_000), completedAt: iso(now - 20 * 60_000), error: 'wrangler: 401 Unauthorized\nstack' }),
  run({ id: 'r-hb', kind: 'routine', title: 'Inbox check', status: 'done', startedAt: iso(now - 10 * 60_000), completedAt: iso(now - 9 * 60_000), summary: 'HEARTBEAT_OK' }),
];
st.approvals = [{ id: 'a1', category: 'spend', action: 'pay', summary: 'Pay ¥48,200 to Hotel Kanra', status: 'pending', createdAt: iso(now - 5 * 60_000) }];
fs.writeFileSync(STATE, JSON.stringify(st));
EOF
start
tz=$(( $(date +%z | sed -E 's/^([+-])0?([0-9]+)([0-9]{2})$/\1(\2*60+\3)/') ))
curl -sf "localhost:$PORT/api/personal/today?tz=$tz" | tee $H/today.json | node -e '
const d = JSON.parse(require("fs").readFileSync(0));
const ids = k => d[k].map(r => r.id).join(",");
console.log("attention:", ids("attention"), "| items:", ids("items"), "| quiet:", ids("quiet"));
const b = d.items.find(r => r.id === "r-brief");
console.log("brief:", JSON.stringify(b));
if (!b || b.messageId !== "m-target" || !b.files || b.files[0].path !== "/tmp/brief.pdf" || b.summary !== "Three PRs wait for review") process.exit(2);
if (ids("attention") !== "approval:a1,r-fail" || ids("quiet") !== "r-hb") process.exit(3);
console.log("API OK");'

APP=${DD:-$PWD/ios-native/DerivedData}/Build/Products/Debug-iphonesimulator/Alma.app
udid=$(xcrun simctl list devices available | grep 'today-17pm (' | head -1 | sed -E 's/.*\(([0-9A-F-]{36})\).*/\1/')
xcrun simctl boot $udid 2>/dev/null || true
xcrun simctl bootstatus $udid -b >/dev/null
xcrun simctl ui $udid appearance light
xcrun simctl install $udid $APP
bid=$(/usr/libexec/PlistBuddy -c 'Print CFBundleIdentifier' $APP/Info.plist)
launch() {
  xcrun simctl terminate $udid $bid 2>/dev/null || true
  env SIMCTL_CHILD_ALMA_DEV_PAIR="alma://connect?u=http://127.0.0.1:$PORT" SIMCTL_CHILD_ALMA_DEV_SCREEN=today SIMCTL_CHILD_ALMA_DEV_NO_SAFE_MODE=1 "$@" xcrun simctl launch $udid $bid >/dev/null
}
launch
sleep 8; xcrun simctl io $udid screenshot $S/e2e-today.png >/dev/null
launch SIMCTL_CHILD_ALMA_DEV_TODAY_OPEN=r-brief
sleep 6; xcrun simctl io $udid screenshot $S/e2e-open-1.png >/dev/null
sleep 6; xcrun simctl io $udid screenshot $S/e2e-open-2.png >/dev/null
[[ -n ${KEEP:-} ]] || xcrun simctl shutdown $udid
ls $S/e2e-*
