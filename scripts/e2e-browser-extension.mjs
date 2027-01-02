#!/usr/bin/env node
/* global process, chrome, Buffer */
// The browser extension in a real Chromium, against a stand-in for Alma's
// server: an agent's calls stay in a tab group of its own, and the tab the
// user is looking at keeps the front, its page and its freedom from the
// debugger throughout. And one from before 2.0 brings itself up to this one.
// The Chrome Web Store's copy (build-chrome-store.mjs) does the same work.
// What the pages an agent works in open by themselves goes behind too, and
// its tabs make no sound.
//
//   NODE_PATH=…/node_modules node scripts/e2e-browser-extension.mjs [shot.jpg]
//
// Needs Playwright's Chromium. Exits non-zero on the first thing that is not
// as it should be. OLD_EXTENSION is a folder with an extension from before 2.0
// (without it, the one in git's v0.4.3018). ONLY=pages,person runs those parts,
// STORE_EXTENSION is a store copy already built, HEADED=1 shows the browsers
// (on a Mac, pages then also has another app in front).

import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { cpSync, existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import http from 'node:http';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const modules = (process.env.NODE_PATH || '').split(path.delimiter)[0];
const { chromium } = require(modules ? path.join(modules, 'playwright') : 'playwright');
const WebSocketServer = (() => {
    try {
        return require('ws').WebSocketServer;
    } catch {
        return require(path.join(modules, 'playwright-core/lib/utilsBundle')).wsServer;
    }
})();

const step = m => console.log(`- ${m}`);
const checked = (ok, what, got) => {
    if (ok) return step(what);
    console.error(`FAIL ${what}${got === undefined ? '' : `\n     got: ${typeof got === 'string' ? got : JSON.stringify(got)}`}`);
    process.exit(1);
};
const check = checked;
const sleep = ms => new Promise(r => setTimeout(r, ms));

// On a Mac a window a page opens brings Chrome over the app the user is in,
// and the server puts that app back (quiet.go): its own script, here too.
const onMac = process.platform === 'darwin' && !!process.env.HEADED;
const jxa = (...args) => execFileSync('/usr/bin/osascript', ['-l', 'JavaScript', ...args], { encoding: 'utf8' }).trim();
const giveBackFront = () => {
    const go = readFileSync(path.resolve('server-go/internal/chromerelay/quiet.go'), 'utf8');
    return jxa('-e', /const frontScript = `([^`]*)`/.exec(go)[1], 'com.google.', 'org.chromium.');
};
const inFront = () => jxa('-e', "ObjC.import('AppKit'); ObjC.unwrap($.NSWorkspace.sharedWorkspace.frontmostApplication.bundleIdentifier)");

// ---- pages --------------------------------------------------------------

const pages = {
    '/mine': `<title>The user's page</title><h1>The user's page</h1><textarea id=draft></textarea>
        <button id=own onclick="window.open('/other?own')">Mine</button>`,
    '/work': `<title>Work</title><h1>Work</h1><a href="/next" target="_blank">Open next</a>
        <form action="/sent"><label>Name <input name="q" id="q"></label><button>Send</button></form>
        <button onclick="alert('Sure?')">Ask</button><button onclick="document.title='Pressed'">Press</button>`,
    '/next': `<title>Next</title><h1>Next page</h1>`,
    '/other': `<title>Other</title><h1>Other</h1>`,
    '/opens': `<title>Opens</title><h1>Opens</h1><p id=who>nobody</p>
        <button id=now onclick="window.open('/next?now')">Now</button>
        <button id=late onclick="setTimeout(() => window.open('/next?late'), 2500)">Late</button>
        <button id=window onclick="window.open('/signin', 'signin', 'width=420,height=420')">Sign in</button>
        <script>addEventListener('message', e => (document.getElementById('who').textContent = e.data))</script>`,
    '/signin': `<title>Sign in</title><h1>Sign in</h1><button onclick="opener.postMessage('Signed in as Ann', '*'); window.close()">Continue</button>`,
    '/frames': `<title>Frames</title><h1>Frames</h1><iframe width=300 height=120></iframe>
        <script>document.querySelector('iframe').src = location.href.replace('127.0.0.1', 'localhost').replace('/frames', '/asks')</script>`,
    '/asks': `<title>Asks</title><button onclick="alert('From the frame')">Ask in the frame</button>`,
};
const site = http.createServer((req, res) => {
    const url = new URL(req.url, 'http://x');
    res.setHeader('content-type', 'text/html');
    if (url.pathname === '/sent') return res.end(`<title>Sent</title><h1>Hello ${url.searchParams.get('q')}</h1>`);
    res.end(pages[url.pathname] || '<title>?</title>');
});
await new Promise(r => site.listen(0, '127.0.0.1', r));
const at = p => `http://127.0.0.1:${site.address().port}${p}`;

const temp = name => realpathSync(mkdtempSync(path.join(tmpdir(), name)));
const NEW = path.resolve('electron/chrome-extension');
const store = () => {
    const out = temp('alma-store-');
    execFileSync(process.execPath, [path.resolve('scripts/build-chrome-store.mjs'), out], { stdio: 'ignore' });
    return path.join(out, 'extension');
};
const tabIn = text => Number(/\bt(\d+)/.exec(text)[1]);

// rig is a browser of its own with the extension of folder `from` in it, the
// user looking at a page with half a sentence typed, and a stand-in for
// Alma's server, as far as the extension sees it.
async function rig(from, name) {
    const it = { hello: undefined, events: [], sockets: 0, front: 0 };
    let sock;
    let n = 0;
    const waiting = new Map();
    it.gets = [];
    it.drop = () => sock.close();
    const server = http.createServer((req, res) => {
        it.gets.push(req.url);
        res.setHeader('content-type', 'application/json');
        const config = req.url.startsWith('/api/browser-relay/config?instance=');
        res.end(config ? JSON.stringify({ port: server.address().port, token: 'secret', ...it.says }) : '{}');
    });
    new WebSocketServer({ server }).on('connection', (s, req) => {
        it.asked = req.url;
        it.origin = req.headers.origin;
        it.sockets++;
        sock = s;
        s.on('message', raw => {
            const m = JSON.parse(raw);
            if (m.type === 'hello') it.hello = m;
            if (m.type === 'cdp_event') it.events.push(m);
            if (m.type === 'front') {
                it.front++;
                if (onMac) giveBackFront();
            }
            if (m.type === 'ping') s.send('{"type":"pong"}');
            if (m.id) waiting.get(m.id)?.(m);
        });
    });
    await new Promise(r => server.listen(0, '127.0.0.1', r));
    it.config = JSON.stringify({ port: server.address().port, token: 'secret' });
    it.request = async (method, params) => {
        const id = `req_${++n}`;
        const m = await new Promise((r, no) => {
            waiting.set(id, r);
            sock.send(JSON.stringify({ id, method, params }));
            setTimeout(() => no(new Error(`${method} never answered`)), 60000);
        });
        if (m.error) throw new Error(m.error.message);
        return m.result;
    };
    it.call = async (session, tool, args = {}) => {
        const r = await it.request('agent.call', { session, tool, args });
        return {
            ...r,
            text: r.content
                .filter(c => c.type === 'text')
                .map(c => c.text)
                .join('\n'),
        };
    };

    it.ext = temp('alma-ext-');
    cpSync(from, it.ext, { recursive: true });
    if (from === NEW) writeFileSync(path.join(it.ext, 'config.json'), it.config);
    else {
        // Neither the store's nor one from before 2.0 has a config.json: the
        // default port is all they have to go by.
        const bg = path.join(it.ext, 'background.js');
        const was = readFileSync(bg, 'utf8');
        const now = was.replace(/(port: |PORT = )23001/, `$1${server.address().port}`);
        if (now === was) throw new Error('no default port in background.js');
        writeFileSync(bg, now);
    }
    it.ctx = await chromium.launchPersistentContext(temp('alma-chrome-'), {
        channel: 'chromium',
        headless: !process.env.HEADED,
        viewport: null,
        locale: 'en-US', // the popup speaks the browser's language
        args: [`--disable-extensions-except=${it.ext}`, `--load-extension=${it.ext}`],
    });
    // Playwright closes a page's dialogs by itself unless someone listens.
    it.ctx.on('dialog', () => {});
    const mine = it.ctx.pages()[0] ?? (await it.ctx.newPage());
    await mine.goto(at('/mine'));
    await mine.fill('#draft', 'half a sentence');
    for (let i = 0; !it.sockets && i < 450; i++) await sleep(100);
    check(it.sockets, `the extension connects (${name})`, { workers: it.ctx.serviceWorkers().map(w => w.url()), asked: it.gets });

    // Whether the extension holds a tab with its debugger is asked by attaching
    // once more: Chrome refuses a second attach from the same extension.
    // (getTargets().attached is true for every page here: Playwright's own.)
    it.tabs = async () => {
        const sw = it.ctx.serviceWorkers().at(-1) ?? (await it.ctx.waitForEvent('serviceworker'));
        return sw.evaluate(async () => {
            const titles = new Map((await chrome.tabGroups.query({})).map(g => [g.id, g.title]));
            return Promise.all(
                (await chrome.tabs.query({})).map(async t => {
                    const held = await chrome.debugger.attach({ tabId: t.id }, '1.3').then(
                        () => chrome.debugger.detach({ tabId: t.id }).then(() => false),
                        e => /already attached/i.test(e.message) || `can't tell: ${e.message}`
                    );
                    return { id: t.id, url: t.url, active: t.active, windowId: t.windowId, muted: t.mutedInfo.muted, group: titles.get(t.groupId) || '', held };
                })
            );
        });
    };
    it.undisturbed = async when => {
        const t = (await it.tabs()).find(x => x.url === at('/mine') && !x.group);
        it.user ??= t?.id;
        check(
            t && t.id === it.user && t.active && !t.held && (await mine.inputValue('#draft')) === 'half a sentence',
            `the user's tab is as it was ${when}`,
            t
        );
    };
    it.mine = mine;
    return it;
}

const said = async it => {
    for (let i = 0; !it.hello && i < 300; i++) await sleep(100);
    return it.hello;
};

// ---- agents ----------------------------------------------------------------

async function agents(from, name) {
    const it = await rig(from, name);
    const check = (ok, what, got) => checked(ok, `${name}: ${what}`, got);
    const { call, request, tabs, undisturbed } = it;
    await said(it);
    check(it.hello && it.hello.version, `connects by the port Alma wrote beside it, and says its version (${it.hello?.version})`, it.hello);
    const me = /\?token=secret&instance=([0-9a-f-]{36})$/.exec(it.asked)?.[1];
    check(me && it.gets.includes(`/api/browser-relay/config?instance=${me}`), 'with the token, and which copy it is', { asked: it.asked, gets: it.gets });
    await undisturbed('before anything');
    const user = it.user;

    let r = await call('chat-a', 'tabs', { action: 'new', url: at('/work') });
    const a = tabIn(r.text);
    check(!r.isError && /Work/.test(r.text) && /\be\d+/.test(r.text), 'an agent opens a page and reads it with refs', r.text);
    check((await tabs()).find(t => t.id === a).group === 'Alma', 'in the tab group “Alma”', await tabs());
    check((await tabs()).find(t => t.id === a).held === true, 'held by the debugger while it works there', await tabs());
    await undisturbed('after a page opened');

    r = await call('chat-b', 'navigate', { url: at('/other') });
    check((await tabs()).find(t => t.url === at('/other')).group === 'Alma 2', 'a second chat gets a group of its own', await tabs());

    r = await call('chat-a', 'snapshot', { tab: `t${user}` });
    const copy = (await tabs()).find(t => t.url === at('/mine') && t.id !== user);
    check(copy && copy.group === 'Alma' && /the user's own tab/.test(r.text), 'the user’s tab, named, is opened again in a tab of the agent’s own', r.text);
    await undisturbed('after an agent named it');
    r = await call('chat-a', 'tabs', { action: 'close', tab: `t${user}` });
    check(r.isError && /UNACTIONABLE/.test(r.text), 'an agent can’t close the user’s tab', r.text);
    r = await call('chat-a', 'tabs', { action: 'close', tab: `t${copy.id}` });
    check(!r.isError && !(await tabs()).some(t => t.id === copy.id), 'and closes its own', r.text);

    r = await call('chat-a', 'tabs', { action: 'select', tab: `t${a}` });
    const ref = label => new RegExp(`${label}.*?\\b(e\\d+)|\\b(e\\d+)\\b.*${label}`).exec(r.text)?.slice(1).find(Boolean);
    const link = ref('Open next');
    check(!!link, 'a link has a ref', r.text);
    r = await call('chat-a', 'click', { ref: link });
    const next = (await tabs()).find(t => t.url === at('/next'));
    check(next && next.group === 'Alma' && !next.active, 'a link that opens a tab opens it in the group, behind', { text: r.text, tabs: await tabs() });
    await undisturbed('after a link opened a tab');

    await call('chat-a', 'tabs', { action: 'select', tab: `t${a}` });
    r = await call('chat-a', 'click', { ref: 'form + button' });
    check(/alert dialog is open/.test(r.text), 'a dialog is told of, not answered for the agent', r.text);
    r = await call('chat-a', 'dialog', { accept: true });
    check(/Accepted/.test(r.text), 'and answered when asked', r.text);
    r = await call('chat-a', 'type', { ref: '#q', text: 'Alma', submit: true });
    check(/Hello Alma/.test(r.text), 'typing by a CSS selector, then Enter', r.text);
    r = await call('chat-a', 'click', { ref: '#nowhere' });
    check(r.isError && /nothing on the page matches/.test(r.text), 'a selector that picks nothing says so', r.text);
    r = await call('chat-a', 'screenshot');
    const image = r.content.find(c => c.type === 'image');
    check(image && image.data.length > 2000, 'a picture of a tab behind the user’s', r.text);
    if (process.argv[2] && from === NEW) writeFileSync(process.argv[2], Buffer.from(image.data, 'base64'));
    await undisturbed('after all of it');

    // The older calls (selectors, HTTP routes), with a session and without.
    let t = await request('tabs.create', { url: at('/other'), session: 'chat-a' });
    check((await tabs()).find(x => x.id === t.id).group === 'Alma', 'tabs.create for an agent goes to its group', await tabs());
    t = await request('tabs.navigate', { tabId: user, url: at('/next'), session: 'chat-a' });
    check(t.id !== user, 'tabs.navigate leaves the user’s tab', t);
    t = await request('agent.tab', { tabId: user, session: 'chat-b' });
    check(t.tabId !== user && /own tab/.test(t.note), 'agent.tab gives a tab of the agent’s own', t);
    const list = await request('tabs.list', { session: 'chat-a' });
    check(list.find(x => x.id === user).agent === false && list.find(x => x.id === a).agent === true, 'tabs.list says whose each tab is', list);
    await undisturbed('after the older calls');

    // Loaded by a flag, as Alma starts a Chromium itself: a reload would turn
    // it off there, so it isn't done. (The store's never does it when told.)
    t = await request('ext.reload', {});
    await sleep(1000);
    check(t.later === true && it.sockets === 1 && (await tabs()).length > 1, 'told to reload where that would turn it off, it stays', t);

    // Alma works in another browser now: this one waits, its popup says where
    // Alma is, and the button there brings it back.
    it.says = { busy: true, browser: 'Microsoft Edge' };
    it.drop();
    const popup = await it.ctx.newPage();
    await popup.setViewportSize({ width: 280, height: 200 });
    await popup.goto(`${it.origin}/popup.html`);
    await popup.waitForFunction(() => /Microsoft Edge/.test(document.getElementById('state').textContent), null, { timeout: 15000 }).catch(() => {});
    const shown = await popup.evaluate(() => [...document.querySelectorAll('#state, #hint, #get, #take')].filter(e => e.offsetHeight).map(e => e.textContent));
    check(JSON.stringify(shown) === '["Alma is using Microsoft Edge","Use this browser"]', 'the popup says which browser Alma is using', shown);
    if (process.env.POPUP_SHOT) await popup.screenshot({ path: `${process.env.POPUP_SHOT}-${name}-busy.png` });
    await sleep(3000);
    check(it.sockets === 1, 'and it doesn’t come in by itself', it.sockets);
    await popup.click('#take');
    for (let i = 0; it.sockets < 2 && i < 100; i++) await sleep(100);
    check(it.asked.endsWith(`&instance=${me}&take=1`), 'until the user picks it, as the same copy', it.asked);
    await popup.waitForFunction(() => /Connected/.test(document.getElementById('state').textContent), null, { timeout: 5000 }).catch(() => {});
    check(/Connected/.test(await popup.textContent('#state')), 'connected again', await popup.textContent('#state'));
    await it.ctx.close();
}

// ---- what an agent's pages do by themselves ---------------------------------

async function pagesOwn() {
    const it = await rig(NEW, 'pages');
    const { call, request, tabs, undisturbed, mine } = it;
    await said(it);
    await undisturbed('before its pages open any');
    // how long a tab other than the user's was up in their window, each time
    await it.ctx
        .serviceWorkers()
        .at(-1)
        .evaluate(user => {
            self.covered = [];
            let since = 0;
            chrome.tabs.onActivated.addListener(({ tabId }) => {
                if (tabId !== user) since ||= performance.now();
                else if (since) since = void self.covered.push(Math.round(performance.now() - since)) || 0;
            });
        }, it.user);
    const find = async url => (await tabs()).find(t => t.url === at(url));
    const until = async (what, ok) => {
        for (let i = 0; i < 60; i++) {
            const got = await ok();
            if (got) return got;
            await sleep(100);
        }
        check(false, what, await tabs());
    };
    const sees = id =>
        it.ctx
            .serviceWorkers()
            .at(-1)
            .evaluate(id => chrome.tabs.update(id, { active: true }).then(() => {}), id);

    let r = await call('chat-a', 'tabs', { action: 'new' });
    const empty = (await tabs()).find(t => t.id === tabIn(r.text));
    check(empty && empty.held === false, 'a tab with no page yet isn’t held', empty);

    r = await call('chat-a', 'navigate', { url: at('/opens') });
    const a = await find('/opens');
    check(a.muted && !(await find('/mine')).muted, 'an agent’s tab makes no sound, the user’s does', await tabs());

    r = await call('chat-a', 'click', { ref: '#now' });
    let t = await find('/next?now');
    check(
        t && t.group === 'Alma' && !t.active && t.muted && r.text.includes(`t${t.id}`),
        'a tab a script opens goes behind, silent, and the agent goes on in it',
        { text: r.text, tabs: await tabs() }
    );
    await undisturbed('after a script opened a tab');

    await call('chat-a', 'tabs', { action: 'select', tab: `t${a.id}` });
    await call('chat-a', 'click', { ref: '#late' });
    t = await until('a tab that opens late comes', () => find('/next?late'));
    await until('a tab that opens 2.5s after the click goes behind too', async () => (t = await find('/next?late')).group === 'Alma' && !t.active);
    await undisturbed('after a script opened one late');
    r = await call('chat-a', 'snapshot');
    check(r.text.includes(`opened a tab of its own, t${t.id}`), 'and the agent is told of it', r.text);

    if (onMac) {
        execFileSync('/usr/bin/open', ['-b', 'com.apple.finder', tmpdir()]);
        for (let i = 0; inFront() !== 'com.apple.finder' && i < 20; i++) await sleep(200);
        check(inFront() === 'com.apple.finder', 'another app is in front', inFront());
        await sleep(500);
    }
    r = await call('chat-a', 'click', { ref: '#window' });
    t = await find('/signin');
    if (onMac) {
        for (let i = 0; inFront() !== 'com.apple.finder' && i < 10; i++) await sleep(100);
        check(it.front === 1 && inFront() === 'com.apple.finder', 'and is again after a page opened a window', { told: it.front, front: inFront() });
    }
    check(t && t.group === 'Alma' && !t.active && t.windowId === a.windowId, 'a sign-in window is folded into the group', { text: r.text, tabs: await tabs() });
    await undisturbed('after a window opened');
    r = await call('chat-a', 'click', { ref: 'button' });
    check(
        /go to t\d+ again/.test(r.text) && r.text.includes(`t${a.id}`) && !(await find('/signin')),
        'it closes itself, and the agent is back where it was',
        r.text
    );
    r = await call('chat-a', 'evaluate', { script: 'document.getElementById("who").textContent' });
    check(/Signed in as Ann/.test(r.text), 'with what it told the page that opened it', r.text);
    await undisturbed('after signing in');
    const covered = await it.ctx
        .serviceWorkers()
        .at(-1)
        .evaluate(() => self.covered);
    check(covered.length && Math.max(...covered) < 1000, `the user's tab was covered for ${covered.join(', ')} ms in all of it`, covered);

    // What the user opens is theirs, also while an agent works.
    await mine.click('#own');
    t = await until('the user’s own tab comes', () => find('/other?own'));
    await sleep(300);
    t = await find('/other?own');
    check(t.active && !t.group && !t.muted, 'a tab the user’s page opens stays in front', t);
    await mine.bringToFront();

    // And a tab of an agent's the user looks at is as any tab to them.
    await sees(a.id);
    await until('its sound is back once the user looks at it', async () => !(await find('/opens')).muted);
    step('its sound is back once the user looks at it');
    await it.ctx
        .pages()
        .find(p => p.url() === at('/opens'))
        .click('#now');
    await sleep(500);
    t = (await tabs()).filter(x => x.url === at('/next?now')).at(-1);
    check(t.active, 'and a tab they open from it comes up', await tabs());
    await sees(it.user);
    await call('chat-a', 'snapshot', { tab: `t${a.id}` });
    await until('silent again once they left it', async () => (await find('/opens')).muted);
    step('silent again once they left it');

    r = await call('chat-b', 'tabs', { action: 'new', url: at('/frames') });
    for (let i = 0; i < 30 && !/Ask in the frame/.test(r.text); i++) {
        await sleep(100);
        r = await call('chat-b', 'snapshot');
    }
    const ref = /Ask in the frame.*?\b(e\d+)|\b(e\d+)\b.*Ask in the frame/.exec(r.text)?.slice(1).find(Boolean);
    check(!!ref, 'what a frame of another site shows has refs', r.text);
    r = await call('chat-b', 'click', { ref });
    check(/alert dialog is open/.test(r.text) && /From the frame/.test(r.text), 'a dialog of that frame is told of', r.text);
    r = await call('chat-b', 'dialog', { accept: true });
    check(/Accepted/.test(r.text), 'and answered', r.text);

    // The turn is over: no tab is held, so Chrome's notice goes.
    await call('chat-a', 'snapshot');
    await request('session.done', { session: 'chat-a' });
    await until('a turn that is over lets its tabs go', async () => !(await tabs()).some(x => x.held && x.group === 'Alma'));
    step('a turn that is over lets its tabs go');
    r = await call('chat-a', 'snapshot');
    check(!r.isError && /Opens/.test(r.text), 'and the next one goes on in them', r.text);
    await it.ctx.close();
}

// ---- a person's own hand: Remote Browser on their phone ----------------------

// Two tabs, one they go on watching and one they stop, and one wait for all
// the clocks at once.
async function person() {
    const it = await rig(NEW, 'person');
    const { request, tabs, events } = it;
    const watch = async () => {
        const tab = await request('tabs.create', { url: at('/work'), active: true });
        await sleep(500);
        await request('cdp.send', { tabId: tab.id, method: 'Page.startScreencast', params: { format: 'jpeg', everyNthFrame: 1 } });
        const seen = () => events.some(e => e.method === 'Page.screencastFrame' && e.tabId === tab.id);
        for (let i = 0; !seen() && i < 50; i++) await sleep(100);
        check(
            seen(),
            'a person’s tab streams its picture to them',
            events.map(e => e.method)
        );
        return tab.id;
    };
    const left = await watch();
    await request('cdp.send', { tabId: left, method: 'Page.stopScreencast' });
    const agent = tabIn((await it.call('chat-a', 'tabs', { action: 'new', url: at('/other') })).text);
    const watched = await watch();
    const before = await tabs();
    check(before.find(x => x.id === watched).active, 'their link came to the front', before);
    check(!before.find(x => x.id === watched).group, 'in no group of an agent’s', before);
    check(before.find(x => x.id === agent).held === true, 'an agent works beside them', before);
    const e = await request('cdp.send', { tabId: watched, method: 'Page.reload', session: 'chat-a' }).catch(e => e);
    check(e instanceof Error, 'an agent can’t send the debugger’s commands to their tab', e);
    await sleep(22000);
    const after = await tabs();
    check(after.find(x => x.id === watched).held === true, 'the tab they watch stays attached', after);
    check(!after.some(x => x.held === true && x.id !== watched), 'every other tab is let go 20s after its last call', after);
    await it.ctx.close();
}

// ---- one from before 2.0 ---------------------------------------------------

function oldExtension() {
    if (process.env.OLD_EXTENSION) return process.env.OLD_EXTENSION;
    const dir = temp('alma-old-');
    try {
        const tar = execFileSync('git', ['archive', 'v0.4.3018', 'electron/chrome-extension'], { stdio: ['ignore', 'pipe', 'ignore'], maxBuffer: 1 << 26 });
        execFileSync('tar', ['-x', '-C', dir], { input: tar });
        return path.join(dir, 'electron/chrome-extension');
    } catch {
        return null;
    }
}

async function upgrade() {
    const old = oldExtension();
    if (!old) return console.log('- SKIPPED the upgrade from before 2.0: no OLD_EXTENSION, and no v0.4.3018 in git');
    const it = await rig(old, 'old');
    await sleep(500);
    check(!it.hello, 'one from before 2.0 connects and says no version', it.hello);
    // The server knows it by the id Chrome gives a folder (refresh.go, unpackedID).
    const id = [...createHash('sha256').update(it.ext).digest().subarray(0, 16)].map(b => String.fromCharCode(97 + (b >> 4), 97 + (b & 15))).join('');
    check(it.origin === `chrome-extension://${id}`, 'its id is of the folder it was loaded from', { origin: it.origin, id });
    // Whoever loaded it by hand has developer mode on.
    const page = await it.ctx.newPage();
    await page.goto('chrome://extensions');
    await page.evaluate(() => new Promise(r => chrome.developerPrivate.updateProfileConfiguration({ inDeveloperMode: true }, r)));
    await page.close();
    await it.mine.bringToFront();
    // What the server does (refresh.go, greet): the new files, then the page.
    cpSync(NEW, it.ext, { recursive: true });
    for (const f of ['options.html', 'options.js']) if (existsSync(path.join(it.ext, f))) rmSync(path.join(it.ext, f));
    writeFileSync(path.join(it.ext, 'config.json'), it.config);
    await it.request('tabs.create', { url: `${it.origin}/reload.html`, active: false }).catch(() => {});
    await said(it);
    check(
        it.hello?.version === JSON.parse(readFileSync(path.join(NEW, 'manifest.json'))).version,
        `then comes back by itself as ${it.hello?.version}`,
        it.hello
    );
    await sleep(500);
    await it.undisturbed('after the reload');
    const all = await it.tabs();
    check(!all.some(t => /reload\.html/.test(t.url)), 'and leaves no page behind', all);
    const a = tabIn((await it.call('chat-a', 'tabs', { action: 'new', url: at('/work') })).text);
    check((await it.tabs()).find(t => t.id === a).group === 'Alma', 'working in a tab group at once', await it.tabs());
    await it.undisturbed('after an agent’s first page');
    await it.ctx.close();
}

const parts = { folder: () => agents(NEW, 'folder'), store: () => agents(process.env.STORE_EXTENSION || store(), 'store'), pages: pagesOwn, person, upgrade };
const only = process.env.ONLY?.split(',') ?? Object.keys(parts);
await Promise.all(only.map(p => parts[p]()));
console.log('ok');
process.exit(0);
