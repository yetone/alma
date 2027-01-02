// After pnpm build:web, run node desktop-native/scripts/web-widget.mjs.
// Replay a saved thread in the packaged Web client, without an Alma server or model.
import { createServer } from 'node:http';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readdirSync, createReadStream } from 'node:fs';
import { fileURLToPath } from 'node:url';

const { chromium } = createRequire(import.meta.url)('playwright');
const web = fileURLToPath(new URL('../build/web/', import.meta.url));
const assets = new Set(readdirSync(web));
let html = `<style>#spacer { height:900px } output { display:block; height:100px }</style>
<div id="spacer"></div>
<select id="period"><option>Day</option><option>Week</option></select>
<output>10</output><details><summary>Breakdown</summary>Seven days</details>
<script>document.querySelector('select').onchange = function() {
    document.querySelector('output').textContent = this.value === 'Week' ? 70 : 10;
}</script>`;
const now = new Date().toISOString();
const thread = {
    id: 'saved', title: 'Saved chart', model: 'test:model', createdAt: now, updatedAt: now,
    metadata: { activePath: ['question', 'answer'] },
};
const messages = [
    { id: 'question', role: 'user', parts: [{ type: 'text', text: 'Plot sales' }] },
    { id: 'answer', role: 'assistant', parts: [
        { type: 'tool-widgetRenderer', toolCallId: 'chart', state: 'output-available',
          input: { title: 'Sales', description: 'Choose a period', html }, output: { success: true } },
    ] },
].map(message => ({ id: message.id, threadId: thread.id, timestamp: now, createdAt: now, message }));

const server = createServer((req, res) => {
    const file = req.url.slice(1) + '.gz';
    if (!assets.has(file)) return res.writeHead(404).end();
    res.writeHead(200, { 'Content-Type': 'application/wasm', 'Content-Encoding': 'gzip' });
    createReadStream(web + file).pipe(res);
});
let probeHits = 0;
let navHits = 0;
let fontSize = 13;
const probe = '/api/widget-probe';
const browser = await chromium.launch();
try {
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    const origin = `http://127.0.0.1:${server.address().port}`;
    const page = await browser.newPage({ viewport: { width: 1280, height: 820 } });
    await page.routeWebSocket('**/*', () => {});
    await page.route('**/*', route => {
        const url = new URL(route.request().url());
        if (url.origin === 'https://example.com' && url.pathname === '/navprobe') {
            navHits++;
            return route.fulfill({ contentType: 'text/html', body: '<h1 id="nav">NAVIGATED</h1>' });
        }
        if (url.origin !== origin) return route.abort();
        const path = url.pathname;
        if (path.endsWith('.wasm')) return route.continue();
        const file = path === '/' ? 'index.html' : path.slice(1);
        if (assets.has(file)) return route.fulfill({ path: web + file });
        if (path === probe) { probeHits++; return route.fulfill({ json: [] }); }
        if (path === '/api/models') return route.fulfill({ json: { data: [] } });
        if (path === '/api/bots' || path === '/api/rooms') return route.fulfill({ json: {} });
        if (path === '/api/settings') return route.fulfill({ json: {
            onboarding: { dismissed: true, permissionsDismissed: true },
            chat: { defaultModel: thread.model },
            ui: { fontSize },
        } });
        if (path === '/api/providers') return route.fulfill({ json: [
            { id: 'test', name: 'Test', type: 'custom', enabled: true, models: ['model'] },
        ] });
        if (path === '/api/threads') return route.fulfill({ json: [thread] });
        if (path === '/api/threads/saved') return route.fulfill({ json: { ...thread, messages } });
        return route.fulfill({ json: [] });
    });
    for (let pass = 0; pass < 3; pass++) {
        if (pass === 2) fontSize = 21;
        const list = page.waitForResponse(r => new URL(r.url()).pathname === '/api/threads');
        if (pass) await page.reload();
        else await page.goto(origin);
        await list;
        // MyGo draws the sidebar on a canvas. Click the first chat once the
        // list has painted and verify that the client fetched its messages.
        const opened = page.waitForResponse(r => new URL(r.url()).pathname === '/api/threads/saved');
        const zoom = pass === 2 ? fontSize / 13 : 1;
        await page.evaluate(() => new Promise(resolve => {
            requestAnimationFrame(() => requestAnimationFrame(resolve));
        }));
        await page.mouse.click(80 * zoom, 130 * zoom);
        await opened;
        const frame = page.locator('iframe');
        await frame.waitFor({ state: 'visible', timeout: 8000 });
        await frame.scrollIntoViewIfNeeded();
        assert.equal(await frame.getAttribute('sandbox'), 'allow-scripts');
        const widget = frame.contentFrame();
        assert.equal(await widget.locator('output').textContent(), '10');
        assert.equal(await widget.locator('body').evaluate(() => self.origin), 'null');
        const measured = await widget.locator('#content').evaluate(el => el.offsetHeight + 8);
        await page.waitForFunction(h => document.querySelector('iframe').offsetHeight === h, measured);
        if (pass === 2) {
            const z = fontSize / 13;
            await page.waitForFunction(z => {
                const f = document.querySelector('iframe');
                const tf = f && getComputedStyle(f).transform;
                return tf && tf.startsWith('matrix(') && Math.abs(parseFloat(tf.slice(7)) - z) < 0.01;
            }, z);
            const box = await frame.boundingBox();
            const layout = await frame.evaluate(el => ({ w: el.offsetWidth, h: el.offsetHeight }));
            assert.ok(Math.abs(box.width - layout.w * z) < 2, `zoomed width ${box.width} vs ${layout.w * z}`);
            assert.ok(Math.abs(box.height - layout.h * z) < 2, `zoomed height ${box.height} vs ${layout.h * z}`);
        }
        await widget.locator('select').selectOption('Week');
        assert.equal(await widget.locator('output').textContent(), '70');
        await widget.locator('summary').click();
        assert.ok(await widget.locator('details').evaluate(el => el.open));
        await page.waitForFunction(h => document.querySelector('iframe').offsetHeight > h, measured);
        // CSP blocks the server API from the opaque-origin widget.
        assert.equal(await widget.locator('body').evaluate(async u => {
            try { await fetch(u, { mode: 'no-cors' }); return 'allowed'; } catch { return 'blocked'; }
        }, `${origin}${probe}`), 'blocked');
        assert.equal(probeHits, 0);
        // A spoofed resize from the parent is ignored.
        const before = await frame.boundingBox();
        await page.evaluate(() => window.postMessage({ type: 'widget-resize', height: 3999 }, '*'));
        await page.waitForTimeout(300);
        assert.equal((await frame.boundingBox()).height, before.height);
        // Theme changes update the page in place, keeping widget state.
        await widget.locator('body').evaluate(() => { window.__almaState = 'kept'; });
        await page.emulateMedia({ colorScheme: 'dark' });
        await widget.locator('html[data-theme="dark"]').waitFor();
        assert.equal(await widget.locator('select').inputValue(), 'Week');
        assert.equal(await widget.locator('body').evaluate(() => window.__almaState), 'kept');
        await page.emulateMedia({ colorScheme: 'light' });
        await widget.locator('html[data-theme="light"]').waitFor();
        const hit = { x: before.x + before.width / 2, y: Math.min(600, before.y + before.height - 140) };
        assert.equal(await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.tagName, hit), 'IFRAME');
        // An overlay above the tall widget hides the frame and restores it after.
        await page.locator('textarea').first().focus();
        await page.keyboard.press('Control+K');
        await frame.waitFor({ state: 'hidden', timeout: 5000 });
        assert.notEqual(await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.tagName, hit), 'IFRAME');
        await page.keyboard.press('Escape');
        await frame.waitFor({ state: 'visible', timeout: 5000 });
        assert.equal(await widget.locator('output').textContent(), '70');
        // A content-layer Find bar over a tall widget also hides the frame.
        await page.locator('textarea').first().focus();
        await page.keyboard.press('Control+F');
        await frame.waitFor({ state: 'hidden', timeout: 5000 });
        assert.notEqual(await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.tagName, { x: 1000, y: 70 * zoom }), 'IFRAME');
        await page.mouse.click(1280 - 67 * zoom, 68 * zoom); // Find bar's close button
        await frame.waitFor({ state: 'visible', timeout: 5000 });
        assert.equal(await widget.locator('output').textContent(), '70');
        // A secondary window over the main window hides the frame too.
        await page.locator('textarea').first().focus();
        await page.keyboard.press('Control+,');
        await frame.waitFor({ state: 'hidden', timeout: 5000 });
        assert.equal(await page.locator('.mygo-window').count(), 2);
        await page.keyboard.press('Escape');
        await frame.waitFor({ state: 'visible', timeout: 5000 });
        assert.equal(await page.locator('.mygo-window').count(), 1);
        await page.setViewportSize({ width: 1050, height: 820 });
        await page.waitForFunction(w => document.querySelector('iframe').offsetWidth < w, before.width);
        assert.equal(await widget.locator('output').textContent(), '70');
        await page.setViewportSize({ width: 1280, height: 820 });
        if (pass < 2) {
            await page.mouse.click(237, 22); // New chat
            await frame.waitFor({ state: 'hidden' });
        }
        // Self-navigation removes the frame instead of loading the page outside CSP.
        await widget.locator('body').evaluate(() => { location.href = 'https://example.com/navprobe'; }).catch(() => {});
        await page.waitForFunction(() => !document.querySelector('iframe'), null, { timeout: 5000 });
        assert.ok(!page.frames().some(f => f.url().includes('navprobe')));
    }
    // A widget navigating before its first load is blocked too.
    fontSize = 13;
    messages[1].message.parts.find(p => p.type === 'tool-widgetRenderer').input.html =
        `<div id="nav">x</div><script>location.href='https://example.com/navprobe'</script>`;
    const list2 = page.waitForResponse(r => new URL(r.url()).pathname === '/api/threads');
    await page.reload();
    await list2;
    const opened2 = page.waitForResponse(r => new URL(r.url()).pathname === '/api/threads/saved');
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await page.mouse.click(80, 130);
    await opened2;
    const navBefore = navHits;
    await page.waitForTimeout(1200);
    assert.equal(await page.locator('iframe').count(), 0);
    assert.ok(navHits > navBefore, 'immediate navigation was not attempted');
    assert.ok(!page.frames().some(f => f.url().includes('navprobe')));
} finally {
    server.close();
    await browser.close();
}
