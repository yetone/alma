import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// What an agent's page opens goes behind, and its tabs are silent
// (electron/chrome-extension/behind.js, cdp.js), with Chrome stood in for.
// The order of its events is the one measured in Chrome: the page asks
// (Page.windowOpen), the tab is there, it is up, its window is in front.
// What it does in a real browser is scripts/e2e-browser-extension.mjs.

const at = (f: string) => pathToFileURL(path.resolve(process.cwd(), 'electron/chrome-extension', f)).href;

const event = () => {
    const fns: ((...a: unknown[]) => void)[] = [];
    return { addListener: (fn: (...a: unknown[]) => void) => fns.push(fn), removeListener: () => {}, fire: (...a: unknown[]) => fns.forEach(fn => fn(...a)) };
};

type Muted = { muted: boolean; reason?: string; extensionId?: string };
type Tab = {
    id: number;
    windowId: number;
    active: boolean;
    openerTabId?: number;
    pendingUrl?: string;
    url: string;
    groupId: number;
    audible: boolean;
    mutedInfo: Muted;
};

// USER is the tab the user has up, WORK an agent's behind it, in window 1;
// OTHER is the one they have up in window 2
const USER = 1;
const WORK = 2;
const OTHER = 3;

function browser(front = 1) {
    const tab = (id: number, o: Partial<Tab> = {}): Tab => ({
        id,
        windowId: 1,
        active: false,
        url: 'https://example.com/',
        groupId: -1,
        audible: false,
        mutedInfo: { muted: false },
        ...o,
    });
    const tabs = [tab(USER, { active: true }), tab(WORK), tab(OTHER, { windowId: 2, active: true })];
    const on = { created: event(), activated: event(), removed: event(), focus: event(), closed: event(), cdp: event(), detached: event() };
    const sent: { tabId: number; method: string; sessionId?: string }[] = [];
    const attached = new Set<number>();
    const b = { front, tabs, on, sent, attached, folds: true, took: 0 };
    const find = (id: number) => {
        const t = tabs.find(x => x.id === id);
        if (!t) throw new Error(`No tab with id: ${id}.`);
        return t;
    };
    const show = (t: Tab) => {
        for (const x of tabs) if (x.windowId === t.windowId) x.active = x === t;
        on.activated.fire({ tabId: t.id, windowId: t.windowId });
    };
    const focus = (id: number) => {
        if (b.front === id) return;
        b.front = id;
        // on a Mac nothing is told when another app comes in front
        if (id !== -1) on.focus.fire(id);
    };
    const put = (ids: number[], windowId: number) => {
        for (const id of ids) Object.assign(find(id), find(id).windowId === windowId ? {} : { windowId, active: false });
    };
    vi.stubGlobal('chrome', {
        runtime: { id: 'alma' },
        storage: { session: { get: async () => ({}), set: async () => {} } },
        windows: {
            getLastFocused: async () => ({ id: b.front === -1 ? 1 : b.front, focused: b.front !== -1 }),
            update: async (id: number) => focus(id),
            onFocusChanged: on.focus,
            onRemoved: on.closed,
        },
        tabGroups: { get: async () => ({ id: 7, title: 'Alma', windowId: 1 }), query: async () => [], update: async () => {} },
        tabs: {
            onCreated: on.created,
            onActivated: on.activated,
            onRemoved: on.removed,
            query: async (q: { active?: boolean }) => tabs.filter(t => !q.active || t.active).map(t => ({ ...t })),
            get: async (id: number) => ({ ...find(id) }),
            update: async (id: number, o: { active?: boolean; muted?: boolean }) => {
                const t = find(id);
                if (o.muted !== undefined) t.mutedInfo = { muted: o.muted, reason: 'extension', extensionId: 'alma' };
                if (o.active && !t.active) show(t);
            },
            move: async (id: number, o: { windowId: number }) => put([id], o.windowId),
            group: async (o: { tabIds: number[]; createProperties?: { windowId: number } }) => {
                if (!b.folds) throw new Error('Tabs can only be moved to and from normal windows.');
                put(o.tabIds, o.createProperties?.windowId ?? 1);
                for (const id of o.tabIds) find(id).groupId = 7;
                return 7;
            },
        },
        debugger: {
            attach: async ({ tabId }: { tabId: number }) => void attached.add(tabId),
            detach: async ({ tabId }: { tabId: number }) => void attached.delete(tabId),
            sendCommand: async (to: { tabId: number; sessionId?: string }, method: string) => {
                sent.push({ ...to, method });
                return {};
            },
            onEvent: on.cdp,
            onDetach: on.detached,
        },
    });
    let next = 10;
    return Object.assign(b, {
        find,
        focus,
        look: (id: number) => show(find(id)),
        asks: (tabId: number, url: string, userGesture = true) =>
            on.cdp.fire({ tabId }, 'Page.windowOpen', { url, windowName: '', windowFeatures: [], userGesture }),
        // a tab comes up in a window, or with one of its own, as Chrome does it
        opens: (o: Partial<Tab> & { takesFront?: boolean } = {}) => {
            const { takesFront, ...rest } = o;
            const t = tab(next++, { url: '', active: true, ...rest });
            tabs.push(t);
            on.created.fire({ ...t });
            // whatever was done to it meanwhile, Chrome tells of its first moment
            if (o.active !== false) show(t);
            if (takesFront) focus(t.windowId);
            return t.id;
        },
        closes: (id: number) => {
            tabs.splice(tabs.indexOf(find(id)), 1);
            on.removed.fire(id);
        },
        shown: (windowId: number) => tabs.find(t => t.windowId === windowId && t.active)?.id,
    });
}

type Cdp = {
    attach: (id: number) => Promise<Record<string, unknown>>;
    release: (id: number) => void;
    detach: (id: number) => Promise<void>;
    finish: (session: string) => void;
    state: (id: number) => { by: string; acting: number; kept: boolean; lastInput: number; opened: { id: number; put: Promise<void> }[]; attached: boolean };
};
type Behind = {
    onTook: (fn: () => void) => void;
    hush: (id: number) => Promise<void>;
    seeFront: () => Promise<void>;
    gone: (id: number) => number | undefined;
};

async function start(front = 1) {
    const b = browser(front);
    const cdp = (await import(/* @vite-ignore */ at('cdp.js'))) as Cdp;
    const behind = (await import(/* @vite-ignore */ at('behind.js'))) as Behind;
    await import(/* @vite-ignore */ at('agent.js'));
    behind.onTook(() => b.took++);
    await tick();
    const t = cdp.state(WORK);
    t.by = 'chat';
    await cdp.attach(WORK);
    return { b, cdp, behind, t };
}

const tick = () => vi.advanceTimersByTimeAsync(5);

beforeEach(() => {
    vi.resetModules();
    vi.useFakeTimers({ now: new Date('2027-01-02T00:00:00Z') });
});
afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
});

describe('a tab an agent’s page opens', () => {
    it('goes behind the user’s, silent, into the agent’s group', async () => {
        const { b, t } = await start();
        b.asks(WORK, 'https://a.test/');
        const id = b.opens({ openerTabId: USER });
        await tick();
        expect(b.shown(1)).toBe(USER);
        expect(b.find(id)).toMatchObject({ groupId: 7, mutedInfo: { muted: true } });
        expect(t.opened.map(o => o.id)).toEqual([id]);
    });

    it('goes behind long after the action, and one nobody clicked for too', async () => {
        const { b } = await start();
        await vi.advanceTimersByTimeAsync(10_000);
        b.asks(WORK, 'https://a.test/');
        b.opens({ openerTabId: USER });
        await tick();
        expect(b.shown(1)).toBe(USER);
        b.asks(WORK, 'https://b.test/', false);
        b.opens({ openerTabId: USER });
        await tick();
        expect(b.shown(1)).toBe(USER);
    });

    it('goes behind by its opener once the tab was let go', async () => {
        const { b, cdp } = await start();
        await cdp.detach(WORK);
        b.opens({ openerTabId: WORK });
        await tick();
        expect(b.shown(1)).toBe(USER);
    });

    it('leaves the user’s own new tabs alone', async () => {
        const { b } = await start();
        // what the page asked for was blocked; the user opens one meanwhile
        b.asks(WORK, 'https://a.test/');
        const own = b.opens({ openerTabId: USER, pendingUrl: 'chrome://newtab/' });
        await tick();
        expect(b.shown(1)).toBe(own);
        expect(b.find(own).mutedInfo.muted).toBe(false);
        // and one later, which nothing was asked for
        b.look(USER);
        await vi.advanceTimersByTimeAsync(2000);
        const later = b.opens({ openerTabId: USER });
        await tick();
        expect(b.shown(1)).toBe(later);
    });

    it('comes up as it would when the user looks at the page', async () => {
        const { b, t } = await start();
        b.look(WORK);
        t.acting = 1;
        b.asks(WORK, 'https://a.test/');
        const id = b.opens({ openerTabId: WORK });
        await tick();
        expect(b.shown(1)).toBe(id);
        expect(b.find(id)).toMatchObject({ groupId: 7, mutedInfo: { muted: false } });
    });

    it('is the user’s when they opened it in the agent’s tab themselves', async () => {
        const { b, t } = await start();
        b.look(WORK);
        b.asks(WORK, 'https://a.test/');
        const id = b.opens({ openerTabId: WORK });
        await tick();
        expect(b.find(id).groupId).toBe(-1);
        expect(t.opened).toEqual([]);
    });

    it('is a person’s who drives the tab from their phone', async () => {
        const { b, t } = await start();
        t.kept = true;
        b.asks(WORK, 'https://a.test/');
        const id = b.opens({ openerTabId: USER });
        await tick();
        expect(b.shown(1)).toBe(id);
    });

    it('gives a closed one’s agent the tab it came from', async () => {
        const { b, behind, t } = await start();
        b.asks(WORK, 'https://a.test/');
        const one = b.opens({ openerTabId: USER });
        await tick();
        const two = b.opens({ openerTabId: one });
        await tick();
        expect(behind.gone(two)).toBe(one);
        const three = b.opens({ openerTabId: one });
        await tick();
        expect(behind.gone(one)).toBe(WORK);
        expect(behind.gone(three)).toBe(WORK);
        expect(t.opened).toEqual([]);
    });
});

describe('a window an agent’s page opens', () => {
    it('is folded into the page’s own, and the user keeps the front', async () => {
        const { b } = await start(2);
        b.asks(WORK, 'https://a.test/');
        const id = b.opens({ windowId: 5, openerTabId: WORK, takesFront: true });
        await tick();
        expect(b.front).toBe(2);
        expect(b.find(id)).toMatchObject({ windowId: 1, active: false, groupId: 7, mutedInfo: { muted: true } });
        expect(b.shown(1)).toBe(USER);
        expect(b.took).toBe(0);
    });

    it('tells Alma when it came over another app', async () => {
        const { b, behind } = await start(1);
        b.focus(-1);
        await behind.seeFront();
        b.asks(WORK, 'https://a.test/');
        b.opens({ windowId: 5, openerTabId: WORK, takesFront: true });
        await tick();
        expect(b.took).toBe(1);
        // the user coming to the browser is no page's doing
        b.focus(-1);
        await behind.seeFront();
        b.asks(WORK, 'https://a.test/');
        await vi.advanceTimersByTimeAsync(5000);
        b.focus(1);
        expect(b.took).toBe(1);
        expect(b.front).toBe(1);
    });

    it('is moved when it can’t be grouped', async () => {
        const { b } = await start();
        b.folds = false;
        b.asks(WORK, 'https://a.test/');
        const id = b.opens({ windowId: 5, openerTabId: WORK, takesFront: true });
        await tick();
        expect(b.find(id)).toMatchObject({ windowId: 1, active: false });
    });
});

describe('sound', () => {
    it('comes back when the user looks at the tab', async () => {
        const { b, behind } = await start();
        await behind.hush(WORK);
        expect(b.find(WORK).mutedInfo.muted).toBe(true);
        b.look(WORK);
        await tick();
        expect(b.find(WORK).mutedInfo.muted).toBe(false);
    });

    it('stays as the user has it', async () => {
        const { b, behind } = await start();
        b.find(WORK).mutedInfo = { muted: false, reason: 'user' };
        await behind.hush(WORK);
        expect(b.find(WORK).mutedInfo.muted).toBe(false);
        // one they let play goes on behind
        Object.assign(b.find(WORK), { mutedInfo: { muted: false }, audible: true });
        await behind.hush(WORK);
        expect(b.find(WORK).mutedInfo.muted).toBe(false);
        // one they muted stays muted
        b.find(USER).mutedInfo = { muted: true, reason: 'user' };
        b.look(WORK);
        b.look(USER);
        await tick();
        expect(b.find(USER).mutedInfo.muted).toBe(true);
    });
});

describe('letting a tab go', () => {
    it('waits 20s between two calls, and not at all once the turn is over', async () => {
        const { b, cdp, t } = await start();
        cdp.release(WORK);
        await vi.advanceTimersByTimeAsync(19_000);
        expect(b.attached.has(WORK)).toBe(true);
        await vi.advanceTimersByTimeAsync(1500);
        expect(b.attached.has(WORK)).toBe(false);

        await cdp.attach(WORK);
        cdp.release(WORK);
        cdp.finish('another chat');
        await tick();
        expect(b.attached.has(WORK)).toBe(true);
        cdp.finish('chat');
        await tick();
        expect(b.attached.has(WORK)).toBe(false);

        // a page may open a window for some seconds after a click
        await cdp.attach(WORK);
        t.lastInput = Date.now();
        cdp.release(WORK);
        cdp.finish('chat');
        await vi.advanceTimersByTimeAsync(4000);
        expect(b.attached.has(WORK)).toBe(true);
        await vi.advanceTimersByTimeAsync(1100);
        expect(b.attached.has(WORK)).toBe(false);
    });

    it('waits for the call that is running', async () => {
        const { b, cdp } = await start();
        cdp.finish('chat');
        await vi.advanceTimersByTimeAsync(10_000);
        expect(b.attached.has(WORK)).toBe(true);
        cdp.release(WORK);
        await tick();
        expect(b.attached.has(WORK)).toBe(false);
    });

    it('holds longer for an agent that came back soon, so the bar doesn’t blink', async () => {
        const { b, cdp } = await start();
        cdp.release(WORK);
        await vi.advanceTimersByTimeAsync(21_000);
        expect(b.attached.has(WORK)).toBe(false);
        await vi.advanceTimersByTimeAsync(30_000);
        await cdp.attach(WORK);
        cdp.release(WORK);
        await vi.advanceTimersByTimeAsync(50_000);
        expect(b.attached.has(WORK)).toBe(true);
        await vi.advanceTimersByTimeAsync(11_000);
        expect(b.attached.has(WORK)).toBe(false);
        // after a while without any, it is as at first
        await vi.advanceTimersByTimeAsync(130_000);
        await cdp.attach(WORK);
        cdp.release(WORK);
        await vi.advanceTimersByTimeAsync(21_000);
        expect(b.attached.has(WORK)).toBe(false);
    });

    it('lets a call that comes meanwhile attach anew', async () => {
        const { b, cdp } = await start();
        const going = cdp.detach(WORK);
        const t = await cdp.attach(WORK);
        await going;
        expect(t.attached).toBe(true);
        expect(b.attached.has(WORK)).toBe(true);
    });
});
