import { EventEmitter } from 'node:events';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('./iab-live', () => ({ resolveTypedAddress: (s: string) => (s.includes('://') ? s : `https://${s}`) }));
vi.mock('./tools/iabManager', () => ({
    keyInfo: (k: string) => (k === 'Enter' ? { key: 'Enter', code: 'Enter', vk: 13, text: '\r' } : { key: k, code: k, vk: 0 }),
}));

const { attachChromeLiveSocket, chordOf, openChromeTab } = await import('./chrome-live');

type Listener = (p: unknown, tabId?: number) => void;

/** A Chrome Relay with a few tabs; records the CDP it is sent. */
function fakeRelay() {
    const listeners = new Map<string, Set<Listener>>();
    const sent: { tab: number; method: string; params: Record<string, unknown> }[] = [];
    let nextId = 100;
    const tabs = [
        { id: 7, url: 'https://claude.ai/artifact/x', title: 'Artifact', status: 'complete' },
        { id: 8, url: 'https://mail.example', title: 'Mail', status: 'complete' },
    ];
    const relay = {
        connected: true,
        isConnected: () => relay.connected,
        sendCDP: async (tab: number, method: string, params: Record<string, unknown> = {}): Promise<Record<string, unknown>> => {
            sent.push({ tab, method, params });
            if (method === 'Page.getNavigationHistory') return { currentIndex: 1, entries: [{ id: 41 }, { id: 42 }, { id: 43 }] };
            if (method === 'Page.addScriptToEvaluateOnNewDocument') return { identifier: 'S1' };
            if (method === 'Page.captureScreenshot') return { data: 'SHOT' };
            return {};
        },
        onCDPEvent: (m: string, l: Listener) => {
            if (!listeners.has(m)) listeners.set(m, new Set());
            listeners.get(m)!.add(l);
        },
        offCDPEvent: (m: string, l: Listener) => listeners.get(m)?.delete(l),
        listTabs: async () => tabs.map(t => ({ ...t })),
        sendRequest: async (method: string, params: { url: string }) => {
            if (method !== 'tabs.create') throw new Error(method);
            const t = { id: nextId++, url: params.url, title: '', status: 'loading' };
            tabs.push(t);
            return t;
        },
        emit: (m: string, p: unknown, tab: number) => listeners.get(m)?.forEach(l => l(p, tab)),
        listenerCount: (m: string) => listeners.get(m)?.size ?? 0,
        tabs,
        sent,
    };
    return relay;
}

const open: FakeSocket[] = [];

class FakeSocket extends EventEmitter {
    constructor() {
        super();
        open.push(this);
    }
    readonly OPEN = 1;
    readyState = 1;
    bufferedAmount = 0;
    out: Record<string, unknown>[] = [];
    send(s: string) {
        this.out.push(JSON.parse(s));
    }
    of(type: string) {
        return this.out.filter(m => m.type === type);
    }
    input(msg: Record<string, unknown>) {
        this.emit('message', JSON.stringify(msg));
    }
}

const settle = () => new Promise(r => setTimeout(r, 0));

describe('attachChromeLiveSocket', () => {
    beforeEach(() => vi.useFakeTimers({ toFake: ['setInterval', 'setTimeout', 'Date'] }));
    afterEach(() => {
        // The screencasts are shared per tab across sockets: leave none behind.
        for (const ws of open.splice(0)) ws.emit('close');
        vi.useRealTimers();
    });

    const flush = async () => {
        for (let i = 0; i < 5; i++) await vi.advanceTimersByTimeAsync(0);
    };

    it('screencasts the tab and sends its frames in CSS pixels', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        expect(ws.of('status')[0]).toMatchObject({ bound: true, url: 'https://claude.ai/artifact/x', title: 'Artifact' });
        expect(relay.sent.map(s => s.method)).toEqual(expect.arrayContaining(['Page.enable', 'Page.bringToFront', 'Page.startScreencast']));
        relay.emit('Page.screencastFrame', { data: 'AAA', sessionId: 3, metadata: { deviceWidth: 1280, deviceHeight: 720 } }, 7);
        relay.emit('Page.screencastFrame', { data: 'BBB', sessionId: 4, metadata: { deviceWidth: 1280, deviceHeight: 720 } }, 8);
        await flush();
        expect(ws.of('viewport')).toEqual([{ type: 'viewport', width: 1280, height: 720 }]);
        expect(ws.of('frame')).toEqual([{ type: 'frame', data: 'AAA', width: 1280, height: 720, seq: 1, scrolled: 0 }]);
        expect(relay.sent.filter(s => s.method === 'Page.screencastFrameAck')).toEqual([
            { tab: 7, method: 'Page.screencastFrameAck', params: { sessionId: 3 } },
        ]);
        // Only the tabs opened for viewing are in the strip, not the user's mail.
        expect(ws.of('tabs')[0]).toMatchObject({ activeId: '7', tabs: [{ id: '7', title: 'Artifact' }] });
    });

    it("lays the tab out at the viewer's size as a mobile viewport, and back when it leaves", async () => {
        const relay = fakeRelay();
        const phone = new FakeSocket();
        attachChromeLiveSocket(phone as never, 7, relay);
        await flush();
        const sized = () => relay.sent.filter(s => s.method.startsWith('Emulation.')).map(s => [s.tab, s.method, s.params.width ?? null]);
        // Nothing is resized for a viewer that never says its size (the desktop's).
        expect(sized()).toEqual([]);
        phone.input({ type: 'view_size', width: 390.4, height: 700, scale: 3 });
        await flush();
        expect(relay.sent.find(s => s.method === 'Emulation.setDeviceMetricsOverride')).toMatchObject({
            tab: 7,
            params: { width: 390, height: 700, deviceScaleFactor: 3, mobile: true },
        });
        // A still page paints nothing after the resize: a picture of it goes out at the new size.
        expect(relay.sent.map(s => s.method).slice(-2)).toEqual(['Emulation.setDeviceMetricsOverride', 'Page.captureScreenshot']);
        expect(phone.of('frame').at(-1)).toMatchObject({ data: 'SHOT', width: 390, height: 700 });
        // The same size again is not sent again; nonsense is ignored.
        phone.input({ type: 'view_size', width: 390, height: 700, scale: 3 });
        phone.input({ type: 'view_size', width: 0, height: 700 });
        await flush();
        expect(sized()).toEqual([[7, 'Emulation.setDeviceMetricsOverride', 390]]);
        // Another tab: the first goes back to its window's size, the new one takes the phone's.
        phone.input({ type: 'tab', action: 'view', id: 8 });
        await flush();
        expect(sized()).toEqual([
            [7, 'Emulation.setDeviceMetricsOverride', 390],
            [7, 'Emulation.clearDeviceMetricsOverride', null],
            [8, 'Emulation.setDeviceMetricsOverride', 390],
        ]);
        phone.emit('close');
        await flush();
        expect(sized().at(-1)).toEqual([8, 'Emulation.clearDeviceMetricsOverride', null]);
    });

    it('leaves a tab at the size of the viewer that sized it last', async () => {
        const relay = fakeRelay();
        const a = new FakeSocket();
        const b = new FakeSocket();
        attachChromeLiveSocket(a as never, 7, relay);
        attachChromeLiveSocket(b as never, 7, relay);
        await flush();
        a.input({ type: 'view_size', width: 390, height: 700, scale: 2 });
        await flush();
        b.input({ type: 'view_size', width: 800, height: 1000, scale: 2 });
        await flush();
        a.emit('close');
        await flush();
        expect(relay.sent.filter(s => s.method === 'Emulation.clearDeviceMetricsOverride')).toEqual([]);
        b.emit('close');
        await flush();
        expect(relay.sent.filter(s => s.method === 'Emulation.clearDeviceMetricsOverride')).toHaveLength(1);
    });

    it('with ack=1, keeps only a few frames on their way and sends the newest when acked', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay, { ack: true });
        await flush();
        const frame = (data: string) => relay.emit('Page.screencastFrame', { data, sessionId: 1, metadata: { deviceWidth: 800, deviceHeight: 600 } }, 7);
        for (const d of ['F1', 'F2', 'F3', 'F4', 'F5', 'F6']) {
            frame(d);
            await vi.advanceTimersByTimeAsync(100);
        }
        // Three unacknowledged: the rest wait, and only the newest of them is kept.
        expect(ws.of('frame').map(f => f.data)).toEqual(['F1', 'F2', 'F3']);
        ws.input({ type: 'frame_ack', seq: 1 });
        await vi.advanceTimersByTimeAsync(100);
        expect(ws.of('frame').map(f => f.data)).toEqual(['F1', 'F2', 'F3', 'F6']);
        // A viewer that stops acknowledging still sees a frame now and then, not a flood.
        frame('F7');
        frame('F8');
        await vi.advanceTimersByTimeAsync(5_100);
        expect(ws.of('frame').map(f => f.data)).toEqual(['F1', 'F2', 'F3', 'F6', 'F8']);
        frame('F9');
        await vi.advanceTimersByTimeAsync(1_000);
        expect(ws.of('frame').map(f => f.data)).toEqual(['F1', 'F2', 'F3', 'F6', 'F8']);
    });

    it('without ack, frames are not held back by acknowledgements', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        for (const d of ['F1', 'F2', 'F3', 'F4', 'F5']) {
            relay.emit('Page.screencastFrame', { data: d, sessionId: 1, metadata: { deviceWidth: 800, deviceHeight: 600 } }, 7);
            await vi.advanceTimersByTimeAsync(100);
        }
        expect(ws.of('frame').map(f => f.data)).toEqual(['F1', 'F2', 'F3', 'F4', 'F5']);
    });

    it('shows the link a new tab is opening before Chrome has navigated it', async () => {
        const relay = fakeRelay();
        const id = await openChromeTab(relay, 'https://claude.ai/artifact/z');
        relay.tabs.find(t => t.id === id)!.url = 'about:blank';
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, id, relay);
        await flush();
        expect(ws.of('status')[0]).toMatchObject({ bound: true, url: 'https://claude.ai/artifact/z', loading: true });
    });

    it('with audio=1, sends what the tab plays, and takes the capture away when nobody listens', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay, { audio: true });
        await flush();
        const methods = () => relay.sent.filter(s => s.tab === 7).map(s => s.method);
        expect(methods()).toEqual(expect.arrayContaining(['Runtime.addBinding', 'Page.addScriptToEvaluateOnNewDocument', 'Runtime.evaluate']));
        relay.emit('Runtime.bindingCalled', { name: '__almaAudioOut', payload: 'AUD1' }, 7);
        relay.emit('Runtime.bindingCalled', { name: '__almaAudioOut', payload: 'OTHER' }, 8);
        relay.emit('Runtime.bindingCalled', { name: 'somethingElse', payload: 'X' }, 7);
        expect(ws.of('audio')).toEqual([{ type: 'audio', data: 'AUD1', rate: 24000, channels: 2, codec: 'ima-adpcm' }]);
        // Another tab: the first one's capture goes, the new one's comes.
        ws.input({ type: 'tab', action: 'view', id: 8 });
        await flush();
        expect(relay.sent).toEqual(expect.arrayContaining([{ tab: 7, method: 'Page.removeScriptToEvaluateOnNewDocument', params: { identifier: 'S1' } }]));
        relay.emit('Runtime.bindingCalled', { name: '__almaAudioOut', payload: 'AUD8' }, 8);
        expect(ws.of('audio').map(m => m.data)).toEqual(['AUD1', 'AUD8']);
        ws.emit('close');
        expect(relay.listenerCount('Runtime.bindingCalled')).toBe(0);
    });

    it('without audio, installs no capture and sends no sound', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        expect(relay.sent.map(s => s.method)).not.toContain('Runtime.addBinding');
        relay.emit('Runtime.bindingCalled', { name: '__almaAudioOut', payload: 'AUD1' }, 7);
        expect(ws.of('audio')).toEqual([]);
    });

    it('turns taps, typing, keys and history into CDP on the tab', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.sent.length = 0;
        ws.input({ type: 'tap', x: 10, y: 20 });
        ws.input({ type: 'text', text: 'hi' });
        ws.input({ type: 'key', key: 'Enter' });
        ws.input({ type: 'scroll', x: 5, y: 5, dx: 0, dy: 120 });
        ws.input({ type: 'back' });
        await flush();
        const m = relay.sent.map(s => `${s.method}:${(s.params.type as string) ?? ''}`);
        expect(m).toEqual(
            expect.arrayContaining([
                'Input.dispatchMouseEvent:mouseMoved',
                'Input.dispatchMouseEvent:mousePressed',
                'Input.dispatchMouseEvent:mouseReleased',
                'Input.insertText:',
                'Input.dispatchKeyEvent:keyDown',
                'Input.dispatchKeyEvent:keyUp',
                'Input.dispatchMouseEvent:mouseWheel',
                'Page.navigateToHistoryEntry:',
            ])
        );
        expect(relay.sent.find(s => s.params.type === 'keyDown')?.params.text).toBe('\r');
        expect(relay.sent.find(s => s.method === 'Page.navigateToHistoryEntry')?.params).toEqual({ entryId: 41 });
        expect(relay.sent.every(s => s.tab === 7)).toBe(true);
    });

    it('handles input in the order it was sent', async () => {
        const relay = fakeRelay();
        const plain = relay.sendCDP;
        // The click is slow to land; the Enter typed after it waits for it.
        relay.sendCDP = async (tab, method, params = {}) => {
            if (method === 'Input.dispatchMouseEvent') await new Promise(r => setTimeout(r, 50));
            return plain(tab, method, params);
        };
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.sent.length = 0;
        ws.input({ type: 'tap', x: 10, y: 20 });
        ws.input({ type: 'key', key: 'Enter' });
        await vi.advanceTimersByTimeAsync(500);
        const m = relay.sent.filter(s => s.method.startsWith('Input.')).map(s => s.params.type);
        expect(m).toEqual(['mouseMoved', 'mousePressed', 'mouseReleased', 'keyDown', 'keyUp']);
    });

    it('adds up the scrolls that arrive while one is on its way: one wheel event, not a backlog', async () => {
        const relay = fakeRelay();
        const plain = relay.sendCDP;
        // Each wheel event takes 40ms to come back through the extension; a
        // finger sends a scroll every 8ms.
        relay.sendCDP = async (tab, method, params = {}) => {
            if (method === 'Input.dispatchMouseEvent') await new Promise(r => setTimeout(r, 40));
            return plain(tab, method, params);
        };
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.sent.length = 0;
        for (let i = 0; i < 20; i++) {
            ws.input({ type: 'scroll', x: 50, y: 60 + i, dx: 0, dy: 5 });
            await vi.advanceTimersByTimeAsync(8);
        }
        await vi.advanceTimersByTimeAsync(200);
        const wheels = relay.sent.filter(s => s.params.type === 'mouseWheel');
        // All of it scrolled, in a few events rather than twenty.
        expect(wheels.reduce((n, w) => n + (w.params.deltaY as number), 0)).toBe(100);
        expect(wheels.length).toBeLessThanOrEqual(6);
        // The last one is at the finger's last place.
        expect(wheels.at(-1)?.params.y).toBe(79);
    });

    it('tells a viewer that numbers its scrolls which of them each frame shows', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        const frame = (data: string, sy: number) =>
            relay.emit(
                'Page.screencastFrame',
                { data, sessionId: 1, metadata: { deviceWidth: 390, deviceHeight: 700, scrollOffsetY: sy, pageScaleFactor: 1 } },
                7
            );
        frame('F0', 0);
        await vi.advanceTimersByTimeAsync(100);
        ws.input({ type: 'scroll', x: 10, y: 10, dx: 0, dy: 30, id: 1 });
        ws.input({ type: 'scroll', x: 10, y: 10, dx: 0, dy: 20, id: 2 });
        await vi.advanceTimersByTimeAsync(5);
        frame('F1', 50);
        await vi.advanceTimersByTimeAsync(100);
        const frames = ws.of('frame');
        expect(frames.map(f => [f.data, f.scrolled, f.sy])).toEqual([
            ['F0', 0, 0],
            ['F1', 2, 50],
        ]);
        // At the page's end the wheel moves nothing and nothing paints: said without a frame.
        ws.input({ type: 'scroll', x: 10, y: 10, dx: 0, dy: 40, id: 3 });
        await vi.advanceTimersByTimeAsync(200);
        expect(ws.of('scrolled').at(-1)?.id).toBe(3);
        expect(ws.of('frame')).toHaveLength(2);
    });

    it('says how far the page scrolls', async () => {
        const relay = fakeRelay();
        const plain = relay.sendCDP;
        relay.sendCDP = async (tab, method, params = {}) => {
            if (method === 'Page.getLayoutMetrics') return { cssVisualViewport: { clientHeight: 700, scale: 1, pageY: 0 }, cssContentSize: { height: 3000 } };
            return plain(tab, method, params);
        };
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        expect(ws.of('extent').at(-1)?.maxY).toBe(2300);
    });

    it('keeps the order of a scroll and the tap after it', async () => {
        const relay = fakeRelay();
        const plain = relay.sendCDP;
        relay.sendCDP = async (tab, method, params = {}) => {
            if (method === 'Input.dispatchMouseEvent') await new Promise(r => setTimeout(r, 40));
            return plain(tab, method, params);
        };
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.sent.length = 0;
        ws.input({ type: 'scroll', x: 1, y: 1, dx: 0, dy: 10 });
        ws.input({ type: 'scroll', x: 1, y: 1, dx: 0, dy: 10 });
        ws.input({ type: 'tap', x: 10, y: 20 });
        ws.input({ type: 'scroll', x: 1, y: 1, dx: 0, dy: 7 });
        await vi.advanceTimersByTimeAsync(500);
        const m = relay.sent.filter(s => s.method === 'Input.dispatchMouseEvent').map(s => `${s.params.type}${s.params.deltaY ?? ''}`);
        expect(m).toEqual(['mouseWheel20', 'mouseMoved', 'mousePressed', 'mouseReleased', 'mouseWheel7']);
    });

    it('sends a picture after input when the screencast brings none (a tab Chrome is not painting)', async () => {
        const relay = fakeRelay();
        relay.sendCDP = (orig => async (tab: number, method: string, params: Record<string, unknown> = {}) => {
            if (method === 'Page.getLayoutMetrics') {
                relay.sent.push({ tab, method, params });
                return { cssVisualViewport: { clientWidth: 390, clientHeight: 700 } };
            }
            return orig(tab, method, params);
        })(relay.sendCDP);
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.emit('Page.screencastFrame', { sessionId: 1, data: 'F1', metadata: { deviceWidth: 390, deviceHeight: 700 } }, 7);
        await vi.advanceTimersByTimeAsync(100);
        const before = ws.of('frame').length;
        ws.input({ type: 'scroll', x: 5, y: 5, dx: 0, dy: 120 });
        await vi.advanceTimersByTimeAsync(1_000);
        const frames = ws.of('frame');
        expect(frames.length).toBe(before + 1);
        expect(frames.at(-1)).toMatchObject({ data: 'SHOT', width: 390, height: 700 });
    });

    it('sends no extra picture when the screencast answered the input itself', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.emit('Page.screencastFrame', { sessionId: 1, data: 'F1', metadata: { deviceWidth: 390, deviceHeight: 700 } }, 7);
        await vi.advanceTimersByTimeAsync(100);
        relay.sent.length = 0;
        ws.input({ type: 'scroll', x: 5, y: 5, dx: 0, dy: 120 });
        await vi.advanceTimersByTimeAsync(100);
        relay.emit('Page.screencastFrame', { sessionId: 2, data: 'F2', metadata: { deviceWidth: 390, deviceHeight: 700 } }, 7);
        await vi.advanceTimersByTimeAsync(1_000);
        expect(relay.sent.map(s => s.method)).not.toContain('Page.captureScreenshot');
    });

    it('lets go of input the page never answers, so the next input still lands', async () => {
        const relay = fakeRelay();
        const plain = relay.sendCDP;
        let hang = true;
        relay.sendCDP = async (tab, method, params = {}) => {
            if (hang && method === 'Input.dispatchMouseEvent') {
                hang = false;
                relay.sent.push({ tab, method, params });
                return new Promise(() => {});
            }
            return plain(tab, method, params);
        };
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.sent.length = 0;
        ws.input({ type: 'scroll', x: 1, y: 1, dx: 0, dy: 10 });
        ws.input({ type: 'key', key: 'Enter' });
        await vi.advanceTimersByTimeAsync(3_000);
        expect(relay.sent.filter(s => s.method.startsWith('Input.')).map(s => s.params.type)).toEqual(['mouseWheel', 'keyDown', 'keyUp']);
    });

    it('opens a new tab from the strip and follows it', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        ws.input({ type: 'tab', action: 'new', url: 'localhost:3000' });
        await flush();
        const id = relay.tabs[relay.tabs.length - 1].id;
        expect(relay.tabs[relay.tabs.length - 1].url).toBe('https://localhost:3000');
        expect(ws.of('tabs').at(-1)).toMatchObject({ activeId: String(id) });
        expect(relay.sent.some(s => s.tab === id && s.method === 'Page.startScreencast')).toBe(true);
        // The first tab's screencast stopped with nobody watching it.
        expect(relay.sent.some(s => s.tab === 7 && s.method === 'Page.stopScreencast')).toBe(true);
    });

    it('says when the tab is closed, and stops everything on close', async () => {
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        relay.tabs.splice(0, 1);
        await vi.advanceTimersByTimeAsync(1_600);
        expect(ws.of('status').at(-1)).toMatchObject({ bound: false, error: 'The tab was closed' });
        ws.emit('close');
        expect(relay.listenerCount('Page.screencastFrame')).toBe(0);
        expect(relay.listenerCount('Page.frameNavigated')).toBe(0);
    });

    it('reports a disconnected relay', async () => {
        const relay = fakeRelay();
        relay.connected = false;
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        expect(ws.of('status')[0]).toMatchObject({ bound: false, error: 'Chrome Relay is not connected' });
    });

    it('shows a still when Chrome paints nothing (tab behind another window)', async () => {
        const relay = fakeRelay();
        relay.sendCDP = async (tab: number, method: string, params: Record<string, unknown> = {}) => {
            relay.sent.push({ tab, method, params });
            if (method === 'Page.getLayoutMetrics') return { cssVisualViewport: { clientWidth: 800, clientHeight: 600 } };
            if (method === 'Page.captureScreenshot') return { data: 'STILL' };
            return {};
        };
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        await flush();
        await vi.advanceTimersByTimeAsync(1_300);
        expect(ws.of('frame')[0]).toMatchObject({ data: 'STILL', width: 800, height: 600 });
        ws.emit('close');
    });
});

describe('openChromeTab', () => {
    it('opens the link in a new active tab', async () => {
        const relay = fakeRelay();
        const id = await openChromeTab(relay, 'https://claude.ai/artifact/y');
        expect(relay.tabs.find(t => t.id === id)?.url).toBe('https://claude.ai/artifact/y');
        await settle();
    });
});

describe('chordOf', () => {
    it('reads modifiers and the editing command of a shortcut', () => {
        expect(chordOf('Enter')).toEqual({ key: 'Enter', modifiers: 0, commands: [] });
        expect(chordOf('a')).toEqual({ key: 'a', modifiers: 0, commands: [] });
        expect(chordOf('cmd+a')).toEqual({ key: 'a', modifiers: 4, commands: ['selectAll'] });
        expect(chordOf('ctrl+A')).toEqual({ key: 'a', modifiers: 2, commands: ['selectAll'] });
        expect(chordOf('cmd+shift+z')).toEqual({ key: 'z', modifiers: 12, commands: ['redo'] });
        expect(chordOf('alt+ArrowLeft')).toEqual({ key: 'ArrowLeft', modifiers: 1, commands: [] });
        expect(chordOf('+')).toEqual({ key: '+', modifiers: 0, commands: [] });
    });

    it('sends a chord without typing its letter', async () => {
        vi.useFakeTimers({ toFake: ['setInterval', 'setTimeout', 'Date'] });
        const relay = fakeRelay();
        const ws = new FakeSocket();
        attachChromeLiveSocket(ws as never, 7, relay);
        for (let i = 0; i < 5; i++) await vi.advanceTimersByTimeAsync(0);
        relay.sent.length = 0;
        ws.input({ type: 'key', key: 'cmd+a' });
        for (let i = 0; i < 5; i++) await vi.advanceTimersByTimeAsync(0);
        const down = relay.sent.find(s => s.method === 'Input.dispatchKeyEvent' && s.params.type !== 'keyUp');
        expect(down?.params).toMatchObject({ type: 'rawKeyDown', key: 'a', modifiers: 4, commands: ['selectAll'] });
        expect(down?.params.text).toBeUndefined();
        for (const s of open.splice(0)) s.emit('close');
        vi.useRealTimers();
    });
});
