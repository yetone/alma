// node inbox-fixture.mjs <port> [zh|en]: enough of an Alma for a phone's
// inbox to be looked at and tapped through, with made-up chats: the list,
// the cards and what a tap does to them, herdr's list and one bot.
//   /fx/reset         the list as it started
//   /fx/add?t=Title   one more that waits for an answer
//   /fx/drop?k=key    one dealt with somewhere else
//   /fx/quiet         a scheduled task that ended without a word
// InboxUITests runs against it (TEST_RUNNER_INBOX_BASE=http://127.0.0.1:<port>).
import http from 'node:http';
import crypto from 'node:crypto';
const port = +process.argv[2], zh = process.argv[3] !== 'en';
const T = (a, b) => (zh ? a : b);
const now = Date.now(), min = 60_000, h = 60 * min, d = 24 * h;
const q = (text, options, x = {}) => ({ header: '', question: text, multi: false, custom: true, secret: false, options: options.map(o => typeof o === 'string' ? { label: o } : o), ...x });
const ask = (id, ref, at, a, x = {}) => ({ id, ref, from: [], at, ask: a && { id, source: 'question', title: '', detail: '', code: '', danger: false, ...a }, ...x });
const item = (key, group, source, kind, title, project, agent, preview, at, asks = [], x = {}) => ({ key, group, source, kind, title, project, agent, preview, at, asks, open: key.startsWith('alma:') ? { threadId: key.slice(5) } : { pane: key.slice(6), tab: 't1', workspace: 'w1' }, ...x });
const first = () => [
  item('alma:mig', 'decide', 'alma', 'question', T('设置表迁移', 'Move the settings store'), 'alma', '', T('旧表要保留多久？', 'How long should the old table stay?'), now - 3 * h, [
    ask('q1', 'alma:mig', now - 3 * h, { questions: [q(T('旧表要保留多久？', 'How long should the old table stay?'), [
      { label: T('保留一个版本', 'One release'), description: T('出问题可以退回去，下个版本再删', 'Can be rolled back; dropped in the next one') },
      { label: T('现在就删', 'Drop it now'), description: T('少一份要同步的数据', 'One copy less to keep in step') }])] })]),
  item('herdr:w1:p2', 'decide', 'herdr', 'screen', T('修复登录跳转', 'Fix the login redirect'), 'magpie', 'claude', 'git push --force-with-lease', now - 95 * min, [
    ask('s1', 'herdr:w1:p2', now - 95 * min, { source: 'screen', title: T('要运行这条命令吗？', 'Run this command?'), code: 'git push --force-with-lease origin fix/login-redirect', questions: [q('', [T('允许一次', 'Yes'), T('这个会话都允许', "Yes, and don't ask again"), T('不允许', 'No')], { custom: false })] })]),
  item('alma:lead', 'decide', 'alma', 'question', T('官网改版', 'Website refresh'), 'website', '', T('首页用哪一版标题？', 'Which headline for the home page?'), now - 40 * min, [
    ask('l1', 'herdr:w1:p7', now - 40 * min, { questions: [q(T('首页用哪一版标题？', 'Which headline for the home page?'), [T('一个地方管好所有 Agent', 'Every agent in one place'), T('你的第二个大脑', 'Your second brain')])] }, { from: [T('官网改版', 'Website refresh'), T('文案', 'Copy')] }),
    ask('l2', 'herdr:w1:p8', now - 20 * min, { source: 'approval', title: 'Bash', code: 'npm run deploy', danger: true, questions: [q('', [{ label: T('允许', 'Allow'), kind: 'allow_once' }, { label: T('不允许', 'Deny'), kind: 'deny' }], { custom: false })] }, { from: [T('官网改版', 'Website refresh'), T('部署', 'Deploy')] })], { lead: true }),
  item('alma:bot', 'decide', 'bot', 'question', T('小七', 'Seven'), '', '', T('周五的晚餐订几个人？', 'Dinner on Friday: for how many?'), now - 12 * min, [
    ask('b1', 'alma:bot', now - 12 * min, { questions: [q(T('周五的晚餐订几个人？', 'Dinner on Friday: for how many?'), ['2', '4', '6'])] })]),
  item('herdr:w1:p3', 'review', 'herdr', 'reply', T('给列表加虚拟滚动', 'Virtual scrolling for the list'), 'alma', 'codex', T('做完了。1 万行滚动时每帧 4 ms，之前是 31 ms。', 'Done. 10,000 rows scroll at 4 ms a frame, from 31.'), now - 8 * min),
  item('alma:doc', 'review', 'alma', 'reply', T('整理发布说明', 'Release notes'), 'alma', '', T('0.4.3228 的说明写好了，一共五条。', 'The notes for 0.4.3228 are ready: five points.'), now - 50 * min),
  item('alma:fail', 'review', 'alma', 'failed', T('跑一遍端到端测试', 'Run the end-to-end tests'), 'magpie', '', T('连接断开：上游 503', 'Connection lost: upstream 503'), now - 5 * h),
  item('alma:brief', 'review', 'bot', 'reply', T('早报', 'Morning brief'), '', '', T('今天有三件事：两个 PR 等你看，一个发票明天到期。', 'Three things today: two pull requests, and an invoice due tomorrow.'), now - 7 * h),
  item('alma:old', 'review', 'alma', 'reply', T('比较几家向量数据库', 'Compare vector databases'), 'lab', '', T('结论：数据量不到一百万条，用 SQLite 就够。', 'Under a million rows, SQLite is enough.'), now - 9 * d),
];
let items = first();
let rev = 1, done = new Map();
const list = () => { const v = items.filter(i => !(i.later > Date.now())); return { rev, decide: v.filter(i => i.group === 'decide').length, review: v.filter(i => i.group === 'review').length, later: items.length - v.length, items: [...items.filter(i => i.group === 'decide').sort((a, b) => a.at - b.at), ...items.filter(i => i.group === 'review').sort((a, b) => b.at - a.at)] }; };
const says = {
  'alma:mig': T('迁移脚本写好了，在 **12 万行** 的测试库上跑了 3 次，每次都在 2 秒内完成。\n\n还有一件事要你定：旧的 `settings_v1` 表什么时候删。\n\n- 留着：升级后发现问题，用户可以退回上一个版本\n- 删掉：以后不用两张表一起维护', 'The migration is written and ran three times on **120,000 rows**, under 2 seconds each.\n\nOne thing is yours to settle: when the old `settings_v1` table goes.\n\n- Keep it: people can go back to the last version\n- Drop it: no two tables to look after'),
  'herdr:w1:p3': T('做完了。1 万行滚动时每帧 **4 ms**，之前是 31 ms。\n\n改动：\n\n1. 只画屏幕上看得到的行，上下各多留 6 行\n2. 行高先按平均值估，量到真实高度后再校正，滚动条不会跳\n3. 键盘选中的行永远在屏幕里\n\n```swift\nlet range = visible.lowerBound - 6 ..< visible.upperBound + 6\n```\n\n测试：`ListWindowTests` 14 个全过。', 'Done. 10,000 rows scroll at **4 ms** a frame, from 31.\n\n1. Only the rows on the screen are drawn, and 6 on each side\n2. Heights start as the average and are put right once measured\n\n```swift\nlet range = visible.lowerBound - 6 ..< visible.upperBound + 6\n```'),
};
const you = { 'alma:mig': T('把设置从 JSON 搬到 SQLite，旧用户升级不能丢东西', 'Move settings from JSON to SQLite; nobody may lose anything'), 'herdr:w1:p3': T('列表一多就卡，加虚拟滚动', 'The list stutters when it is long: draw only what shows') };
const threads = items.filter(i => i.key.startsWith('alma:')).map(i => ({ id: i.key.slice(5), title: i.title, createdAt: new Date(i.at).toISOString(), updatedAt: new Date(i.at).toISOString(), model: 'anthropic:claude-opus-5-6', metadata: {} }));
const socks = new Set();
const frame = o => { const b = Buffer.from(JSON.stringify(o)); const head = b.length < 126 ? Buffer.from([0x81, b.length]) : Buffer.from([0x81, 126, b.length >> 8, b.length & 255]); return Buffer.concat([head, b]); };
const changed = () => { const l = list(); return { type: 'inbox_changed', data: { rev: l.rev, decide: l.decide, review: l.review, later: l.later } }; };
const tell = () => { for (const s of socks) s.write(frame(changed())); };
const herdr = () => {
  const mine = first().filter(i => i.key.startsWith('herdr:')).map(i => ({ pane: i.key.slice(6), title: i.title, agent: i.agent, ws: i.project, state: i.group === 'decide' ? 'blocked' : 'done', at: i.at }));
  const all = [...mine, { pane: 'w1:p5', title: T('升级依赖', 'Update the dependencies'), agent: 'codex', ws: 'alma', state: 'working', at: now - 3 * min }, { pane: 'w1:p6', title: T('整理测试', 'Tidy the tests'), agent: 'claude', ws: 'magpie', state: 'idle', at: now - 2 * h }];
  const spaces = [...new Set(all.map(a => a.ws))];
  return { type: 'snapshot', seq: 1, snapshot: {
    workspaces: spaces.map((w, i) => ({ workspace_id: 'w' + (i + 1), label: w, folder: '/work/' + w, tab_count: all.filter(a => a.ws === w).length })),
    tabs: all.map((a, i) => ({ tab_id: 't' + (i + 1), workspace_id: 'w' + (spaces.indexOf(a.ws) + 1), number: i + 1, label: '', agent_status: a.state })),
    panes: all.map((a, i) => ({ pane_id: a.pane, workspace_id: 'w' + (spaces.indexOf(a.ws) + 1), tab_id: 't' + (i + 1), cwd: '/work/' + a.ws, agent: a.agent, agent_status: a.state, turn_title: a.title, last_active: a.at })),
  } };
};
const srv = http.createServer((req, res) => {
  const u = new URL(req.url, 'http://x'); let b = '';
  req.on('data', c => (b += c)); req.on('end', () => {
    const body = b ? (() => { try { return JSON.parse(b); } catch { return {}; } })() : {};
    const send = (o, s = 200) => { res.writeHead(s, { 'content-type': 'application/json' }); res.end(JSON.stringify(o)); };
    const p = u.pathname;
    if (!/^\/api\/(inbox|health)/.test(p) || req.method !== 'GET') console.log(req.method, req.url, b.slice(0, 200));
    if (p === '/api/health') return send({ status: 'ok', version: '0.4.3230' });
    if (p === '/fx/add') { items.push(item('alma:new' + rev, 'decide', 'alma', 'question', u.searchParams.get('t') || 'New', 'alma', '', 'ok?', Date.now(), [ask('n' + rev, 'alma:new' + rev, Date.now(), { questions: [q('ok?', ['A', 'B'])] })])); rev++; tell(); return send(list()); }
    if (p === '/fx/quiet') { items.push(item('alma:quiet', 'review', 'alma', 'reply', '⏰ Cron: ' + T('盘点库存', 'Check the inventory'), '', '', '', Date.now() - 60_000, [])); rev++; tell(); return send(list()); }
    if (p === '/fx/reset') { items = first(); done = new Map(); rev++; tell(); return send(list()); }
    if (p === '/fx/drop') { items = items.filter(i => i.key !== u.searchParams.get('k')); rev++; tell(); return send(list()); }
    if (p === '/api/inbox') return send(list());
    if (p === '/api/inbox/item') { const k = u.searchParams.get('key'), i = items.find(x => x.key === k); return send({ key: k, ref: u.searchParams.get('ref') || k, you: you[k] || '', says: says[k] || i?.preview || '', ...(k === 'herdr:w1:p3' ? { pr: { number: 812, title: 'Virtual scrolling', url: 'https://github.com/x/y/pull/812', state: 'OPEN', checks: 'pass' } } : {}) }); }
    if (p.startsWith('/api/inbox/')) {
      const act = p.slice(11);
      if (act === 'answer' || act === 'dismiss') { const i = items.find(x => x.asks.some(a => a.ref === body.ref && a.id === body.ask)); if (!i) return send({ ...list(), error: 'It moved on' }, 409); i.asks = i.asks.filter(a => !(a.ref === body.ref && a.id === body.ask)); if (!i.asks.length) items = items.filter(x => x !== i); }
      if (act === 'later') for (const i of items) if (body.keys.includes(i.key)) i.later = body.until || undefined;
      if (act === 'read') { if (body.unread) { for (const k of body.keys) if (done.has(k)) { items.push(done.get(k)); done.delete(k); } } else { for (const i of items) if (body.keys.includes(i.key) && i.group === 'review') done.set(i.key, i); items = items.filter(i => !(body.keys.includes(i.key) && i.group === 'review')); } }
      rev++; setTimeout(tell, 100); return send(list());
    }
    if (p === '/api/threads') return send(threads);
    const m = p.match(/^\/api\/threads\/([^/]+)$/); if (m) { const t = threads.find(x => x.id === m[1]); return t ? send({ ...t, messages: [{ id: 'u1', message: { id: 'u1', role: 'user', parts: [{ type: 'text', text: you['alma:' + t.id] || t.title }] }, timestamp: t.createdAt }, { id: 'a1', message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: says['alma:' + t.id] || t.title }] }, timestamp: t.updatedAt }] }) : send({ error: 'no' }, 404); }
    if (p === '/api/settings') return send({ general: { theme: 'system', language: zh ? 'zh' : 'en' }, chat: {} });
    if (p === '/api/herdr/info') return send({ online: true });
    if (p === '/api/bots') return send({ bots: [{ id: 'seven', slug: 'seven', name: T('小七', 'Seven'), color: '#5B8DEF', avatar: '', dmThreadId: 'bot', enabled: true }, { id: 'brief', slug: 'brief', name: T('早报', 'Morning brief'), color: '#E0913A', avatar: '', dmThreadId: 'brief', enabled: true }] });
    if (/providers|models|workspaces|projects|skills|bots|people/.test(p)) return send([]);
    send({ error: 'not here' }, 404);
  });
});
srv.on('upgrade', (req, s) => {
  const k = crypto.createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  s.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${k}\r\n\r\n`);
  if (/ws\/(inbox|threads)/.test(req.url)) { socks.add(s); s.write(frame(changed())); }
  if (/ws\/herdr(\?|$)/.test(req.url)) s.write(frame(herdr()));
  s.on('close', () => socks.delete(s)); s.on('error', () => socks.delete(s)); s.on('data', () => {});
});
srv.listen(port, '127.0.0.1', () => console.log('on', port));
