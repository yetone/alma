import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The browser extension's connection to Alma (electron/chrome-extension/
// background.js), with Chrome and the socket stood in for. What it does in a
// real browser is scripts/e2e-browser-extension.mjs.

const BACKGROUND = pathToFileURL(path.resolve(process.cwd(), 'electron/chrome-extension/background.js')).href;

class MockWebSocket {
    static all: MockWebSocket[] = [];
    readyState = 0;
    sent: Record<string, unknown>[] = [];
    closed = false;
    onopen: (() => void) | null = null;
    onmessage: ((ev: { data: string }) => void) | null = null;
    onclose: (() => void) | null = null;
    onerror: (() => void) | null = null;

    constructor(public url: string) {
        MockWebSocket.all.push(this);
    }
    open() {
        this.readyState = 1;
        this.onopen?.();
    }
    receive(m: unknown) {
        this.onmessage?.({ data: JSON.stringify(m) });
    }
    send(raw: string) {
        this.sent.push(JSON.parse(raw));
    }
    // Chrome tells of a close later: gone().
    close() {
        this.closed = true;
        this.readyState = 2;
    }
    gone() {
        this.readyState = 3;
        this.onclose?.();
    }
    status() {
        return this.sent.filter(m => m.type === 'status').at(-1)?.attachedTabs;
    }
}

const event = () => {
    const fns: ((...a: unknown[]) => void)[] = [];
    return {
        fns,
        addListener: (fn: (...a: unknown[]) => void) => fns.push(fn),
        removeListener: () => {},
        fire: (...a: unknown[]) => fns.forEach(fn => fn(...a)),
    };
};

type Tab = { id: number; url: string; title: string; windowId: number; groupId: number; active: boolean };

function fakeChrome(tabs: Tab[], brands: string[]) {
    const on = {
        alarm: event(),
        removed: event(),
        cdp: event(),
        detached: event(),
        message: event(),
    };
    const reload = vi.fn();
    const status: unknown[] = [];
    const get = async (id: number) => {
        const t = tabs.find(x => x.id === id);
        if (!t) throw new Error(`No tab with id: ${id}.`);
        return { ...t };
    };
    const chrome = {
        runtime: {
            getManifest: () => ({ version: '2.1.0' }),
            getURL: (p: string) => `chrome-extension://x/${p}`,
            onStartup: event(),
            onInstalled: event(),
            onMessage: on.message,
            reload,
        },
        storage: {
            local: { get: async () => ({ instance: ME }), set: async () => {} },
            session: { get: async () => ({}), set: async (o: { status?: unknown }) => void (o.status && status.push(o.status)) },
        },
        action: { setBadgeText: async () => {}, setBadgeBackgroundColor: async () => {} },
        alarms: { create: () => {}, onAlarm: on.alarm },
        windows: { getLastFocused: async () => ({ id: 1, focused: true }), update: async () => {}, onFocusChanged: event(), onRemoved: event() },
        tabGroups: { get: async () => ({ title: '', windowId: 1 }), query: async () => [], update: async () => {} },
        tabs: {
            onRemoved: on.removed,
            onCreated: event(),
            onActivated: event(),
            query: async () => tabs.map(t => ({ ...t })),
            get,
            create: async ({ url }: { url: string }) => {
                const t = { id: 900 + tabs.length, url, title: '', windowId: 1, groupId: -1, active: false };
                tabs.push(t);
                return { ...t };
            },
            update: async (id: number, o: { url?: string; muted?: boolean }) => Object.assign(tabs.find(t => t.id === id)!, o),
            group: async () => 7,
            remove: async (id: number) => {
                await get(id);
                tabs.splice(
                    tabs.findIndex(t => t.id === id),
                    1
                );
                on.removed.fire(id);
            },
        },
        debugger: {
            attach: async () => {},
            detach: async () => {},
            sendCommand: async () => ({}),
            onEvent: on.cdp,
            onDetach: on.detached,
        },
    };
    vi.stubGlobal('chrome', chrome);
    vi.stubGlobal('navigator', { userAgent: 'Chrome/140', userAgentData: { brands: ['Not?A_Brand', 'Chromium', ...brands].map(brand => ({ brand })) } });
    return { on, reload, tabs, status };
}

// This copy of the extension, as it named itself the first time.
const ME = 'copy-1';

const mine = (id: number): Tab => ({ id, url: 'https://example.com/', title: 'Example', windowId: 1, groupId: -1, active: true });

// load runs the extension anew; config is how Alma's server answers it.
async function load(tabs: Tab[] = [], { config, brands = ['Google Chrome'], says = {} }: { config?: Promise<unknown>; brands?: string[]; says?: object } = {}) {
    const h = fakeChrome(tabs, brands);
    vi.stubGlobal('fetch', async (url: string) => {
        if (url.startsWith('chrome-extension:')) return { ok: true, json: async () => ({ port: 23456, token: 'old' }) };
        await config;
        expect(url).toBe(`http://127.0.0.1:23456/api/browser-relay/config?instance=${ME}`);
        return { ok: true, json: async () => ({ port: 23456, token: 'tok-test', ...says }) };
    });
    await import(/* @vite-ignore */ BACKGROUND);
    return h;
}

const soon = () => vi.advanceTimersByTimeAsync(5);
const sockets = MockWebSocket.all;

async function connected(...args: Parameters<typeof load>) {
    const h = await load(...args);
    await soon();
    sockets[0].open();
    return { ...h, ws: sockets[0] };
}

const ask = async (ws: MockWebSocket, method: string, params: Record<string, unknown> = {}) => {
    const id = `req_${method}`;
    ws.receive({ id, method, params });
    await vi.advanceTimersByTimeAsync(300);
    return ws.sent.findLast(m => m.id === id);
};

describe('chrome-extension/background.js', () => {
    beforeEach(() => {
        vi.resetModules();
        vi.useFakeTimers();
        vi.stubGlobal('WebSocket', MockWebSocket);
        sockets.length = 0;
    });
    afterEach(() => {
        vi.useRealTimers();
        vi.unstubAllGlobals();
    });

    it('listens before anything is awaited, and connects with a token only', async () => {
        let answer!: () => void;
        const { on } = await load([], { config: new Promise<void>(r => (answer = r)) });
        for (const e of [on.alarm, on.removed, on.detached, on.message]) expect(e.fns).toHaveLength(1);
        expect(on.cdp.fns.length).toBeGreaterThan(0);
        // An alarm while the port and token are still being looked up.
        on.alarm.fire({ name: 'alma-reconnect' });
        await soon();
        expect(sockets).toHaveLength(0);
        answer();
        await soon();
        expect(sockets.map(s => s.url)).toEqual([`ws://127.0.0.1:23456/ws/browser-relay?token=tok-test&instance=${ME}`]);
    });

    it('waits while Alma works in another browser, until the user picks this one', async () => {
        const says = { busy: true, browser: 'Microsoft Edge' };
        const { on, status } = await load([], { says });
        await vi.advanceTimersByTimeAsync(40_000);
        expect(sockets).toHaveLength(0);
        expect(status.at(-1)).toMatchObject({ connected: false, busy: true, browser: 'Microsoft Edge' });
        on.message.fire({ type: 'reconnect', take: true }, {}, () => {});
        await soon();
        expect(sockets.map(s => s.url)).toEqual([`ws://127.0.0.1:23456/ws/browser-relay?token=tok-test&instance=${ME}&take=1`]);
        sockets[0].open();
        expect(status.at(-1)).toMatchObject({ connected: true });
        // Taken back over there: it waits again, and takes nothing by itself.
        sockets[0].gone();
        await vi.advanceTimersByTimeAsync(40_000);
        expect(sockets).toHaveLength(1);
    });

    it('comes in by itself once the other is gone', async () => {
        const says: { busy?: boolean } = { busy: true };
        await load([], { says });
        await vi.advanceTimersByTimeAsync(20_000);
        delete says.busy;
        await vi.advanceTimersByTimeAsync(16_000);
        expect(sockets).toHaveLength(1);
        expect(sockets[0].url).not.toContain('take');
    });

    it('says its version first', async () => {
        const { ws } = await connected();
        expect(ws.sent[0]).toEqual({ type: 'hello', version: '2.1.0', agent: 'Chrome/140' });
    });

    it('a closed tab is not in the status it sends', async () => {
        const { ws } = await connected([mine(5), mine(6)]);
        await ask(ws, 'cdp.send', { tabId: 5, method: 'Page.enable' });
        expect(ws.status()).toEqual([5]);
        expect(await ask(ws, 'tabs.close', { tabId: 5 })).toMatchObject({ result: { success: true, tabId: 5 } });
        expect(ws.status()).toEqual([]);
    });

    it('nor is one that was gone before it could be closed', async () => {
        const { ws, tabs } = await connected([mine(5)]);
        await ask(ws, 'debugger.attach', { tabId: 5 });
        expect(ws.status()).toEqual([5]);
        tabs.length = 0; // and Chrome's onRemoved never came
        expect(await ask(ws, 'tabs.close', { tabId: 5 })).toMatchObject({ error: { message: 'No tab with id: 5.' } });
        expect(ws.status()).toEqual([]);
    });

    it('a replaced socket that closes late changes nothing', async () => {
        const { ws: first } = await connected([mine(5)]);
        first.close();
        first.gone();
        await vi.advanceTimersByTimeAsync(1100);
        expect(sockets).toHaveLength(2);
        const second = sockets[1];
        second.open();
        first.gone();
        await vi.advanceTimersByTimeAsync(3000);
        expect(sockets).toHaveLength(2);
        expect(await ask(second, 'tabs.list')).toMatchObject({ result: [{ id: 5 }] });
    });

    it('answers a ping, and leaves a server that went silent for a new socket', async () => {
        const { ws } = await connected();
        ws.receive({ type: 'ping' });
        expect(ws.sent.at(-1)).toEqual({ type: 'pong' });
        await vi.advanceTimersByTimeAsync(41_000);
        expect(ws.sent.at(-1)).toEqual({ type: 'ping' });
        expect(ws.closed).toBe(false);
        await vi.advanceTimersByTimeAsync(40_000);
        expect(ws.closed).toBe(true);
        ws.gone();
        await vi.advanceTimersByTimeAsync(1100);
        expect(sockets).toHaveLength(2);
    });

    it('an agent acts in no tab of the user’s', async () => {
        const { ws, tabs } = await connected([mine(5)]);
        expect(await ask(ws, 'cdp.send', { tabId: 5, method: 'Page.reload', session: 'a' })).toMatchObject({
            error: { message: expect.stringContaining("the user's own") },
        });
        expect(await ask(ws, 'tabs.close', { tabId: 5, session: 'a' })).toMatchObject({ error: { code: 'UNACTIONABLE' } });
        const r = await ask(ws, 'tabs.navigate', { tabId: 5, url: 'https://b.example/', session: 'a' });
        expect(r).toMatchObject({ result: { url: 'https://b.example/' } });
        expect((r!.result as Tab).id).not.toBe(5);
        expect(tabs[0]).toEqual(mine(5));
    });

    it.each([
        ['Google Chrome', true],
        ['Microsoft Edge', true],
        ['Brave', true],
        // Loaded by a flag, maybe: a reload would turn it off.
        ['Chromium', false],
        ['Google Chrome for Testing', false],
    ])('told to reload in %s: %s', async (brand, does) => {
        const { ws, reload } = await connected([], { brands: [brand] });
        expect(await ask(ws, 'ext.reload')).toMatchObject({ result: { version: '2.1.0' } });
        expect(reload).toHaveBeenCalledTimes(does ? 1 : 0);
    });
});
