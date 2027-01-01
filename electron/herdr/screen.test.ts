import { afterEach, describe, expect, it, vi } from 'vitest';
import { HerdrRpcError, type HerdrClient } from './client';
import { HerdrScreenStream, screenDisplayRequest, screenReleaseRequest, screenSizeRequest, type HerdrScreenEnd, type HerdrScreenMessage } from './screen';

/** A herdr that shows `screens` in turn (the last one repeats) in a 120×40 pane. */
function fakeClient(screens: (string | Error)[], size = { width: 120, height: 40 }): Pick<HerdrClient, 'call'> & { calls: string[] } {
    let i = 0;
    const calls: string[] = [];
    return {
        calls,
        call: vi.fn(async (method: string) => {
            calls.push(method);
            if (method === 'pane.layout') return { layout: { panes: [{ pane_id: 'w1:p1', focused: true, rect: { x: 0, y: 0, ...size } }] } };
            const next = screens[Math.min(i++, screens.length - 1)];
            if (next instanceof Error) throw next;
            return { type: 'pane_read', read: { pane_id: 'w1:p1', text: next, revision: i, format: 'ansi', source: 'visible' } };
        }),
    };
}

afterEach(() => vi.useRealTimers());

describe('HerdrScreenStream', () => {
    it('pushes a screen only when it changed, numbered from 1, with the pane size', async () => {
        const got: HerdrScreenMessage[] = [];
        const stream = new HerdrScreenStream(
            fakeClient(['a', 'a', 'b', 'b', 'a']),
            'w1:p1',
            m => void got.push(m),
            () => {}
        );
        for (let k = 0; k < 6; k++) await stream.poll();
        expect(got.map(m => (m.read as { text: string }).text)).toEqual(['a', 'b', 'a']);
        expect(got.map(m => m.seq)).toEqual([1, 2, 3]);
        expect(got[0]).toMatchObject({ type: 'screen', cols: 120, rows: 40, read: { pane_id: 'w1:p1', format: 'ansi' } });
    });

    it('sends a dropped frame again on the next tick', async () => {
        const got: HerdrScreenMessage[] = [];
        let accept = false;
        const stream = new HerdrScreenStream(
            fakeClient(['a']),
            'w1:p1',
            m => {
                if (!accept) return false;
                got.push(m);
                return true;
            },
            () => {}
        );
        await stream.poll();
        accept = true;
        await stream.poll();
        await stream.poll();
        expect(got.map(m => m.seq)).toEqual([1]);
    });

    it('ends when the pane is gone and keeps going through other errors', async () => {
        const ends: HerdrScreenEnd[] = [];
        const got: HerdrScreenMessage[] = [];
        const client = fakeClient(['a', new HerdrRpcError('herdr_unavailable', 'restarting'), 'b', new HerdrRpcError('pane_not_found', 'gone')]);
        const stream = new HerdrScreenStream(
            client,
            'w1:p1',
            m => void got.push(m),
            e => void ends.push(e)
        );
        for (let k = 0; k < 6; k++) await stream.poll();
        expect(got.map(m => (m.read as { text: string }).text)).toEqual(['a', 'b']);
        expect(ends).toEqual([{ type: 'closed', reason: 'pane_not_found' }]);
    });

    it('polls on a timer without overlapping reads and stops cleanly', async () => {
        vi.useFakeTimers();
        const client = fakeClient(['a']);
        const stream = new HerdrScreenStream(
            client,
            'w1:p1',
            () => {},
            () => {},
            100
        );
        stream.start();
        await vi.advanceTimersByTimeAsync(1_000);
        stream.stop();
        const reads = client.calls.filter(c => c === 'pane.read').length;
        await vi.advanceTimersByTimeAsync(1_000);
        expect(client.calls.filter(c => c === 'pane.read').length).toBe(reads);
        expect(reads).toBeGreaterThanOrEqual(10);
        // The size is read once at the start and then every eighth tick.
        expect(client.calls.filter(c => c === 'pane.layout').length).toBeLessThan(reads / 4);
    });

    it('pushes when only the cursor moved, and passes it on', async () => {
        const got: HerdrScreenMessage[] = [];
        const cursors = [
            { row: 0, col: 2 },
            { row: 0, col: 2 },
            { row: 0, col: 3 },
        ];
        let k = 0;
        const client: Pick<HerdrClient, 'call'> = {
            call: vi.fn(async (method: string, params?: Record<string, unknown>) => {
                if (method === 'pane.layout') return { layout: { panes: [] } };
                expect(params?.cursor).toBe(true);
                return { read: { text: '$ ', cursor: { ...cursors[Math.min(k++, cursors.length - 1)], visible: true } } };
            }),
        };
        const stream = new HerdrScreenStream(
            client,
            'w1:p1',
            m => void got.push(m),
            () => {}
        );
        for (let n = 0; n < 3; n++) await stream.poll();
        expect(got.map(m => m.cursor)).toEqual([
            { row: 0, col: 2, visible: true },
            { row: 0, col: 3, visible: true },
        ]);
    });

    it('reads again soon after a nudge, and once more when a read was out', async () => {
        vi.useFakeTimers();
        const client = fakeClient(['a', 'b', 'c', 'd']);
        const got: HerdrScreenMessage[] = [];
        const stream = new HerdrScreenStream(
            client,
            'w1:p1',
            m => void got.push(m),
            () => {},
            60_000
        );
        stream.nudge([10]);
        await vi.advanceTimersByTimeAsync(10);
        expect(got.map(m => (m.read as { text: string }).text)).toEqual(['a']);
        // A nudge while a read is out reads again right after it.
        const first = stream.poll();
        stream.nudge([0]);
        await vi.advanceTimersByTimeAsync(0);
        await first;
        expect(got.map(m => (m.read as { text: string }).text)).toEqual(['a', 'b', 'c']);
        stream.stop();
        stream.nudge([5]);
        await vi.advanceTimersByTimeAsync(5);
        expect(got).toHaveLength(3);
    });
});

describe('screen size requests', () => {
    it('accepts a full palette with the grid or separately, without treating a theme change as a resize', () => {
        const display = { fg: '#1c1c21', bg: '#FFFFFF' };
        const size = JSON.stringify({ type: 'size', cols: 80, rows: 24, display });
        const change = JSON.stringify({ type: 'display', display });
        expect(screenSizeRequest(size)).toEqual({ cols: 80, rows: 24, display });
        expect(screenSizeRequest(change)).toBeNull();
        expect(screenDisplayRequest(change)).toEqual(display);
        expect(screenDisplayRequest(JSON.stringify({ type: 'release', display }))).toBeUndefined();
        expect(screenDisplayRequest(JSON.stringify({ type: 'display', display: { fg: '#1c1c21' } }))).toBeUndefined();
    });

    it("reads a view's grid from its size message, and nothing else", () => {
        expect(screenSizeRequest('{"type":"size","cols":132,"rows":41}')).toEqual({ cols: 132, rows: 41 });
        for (const m of ['', 'size', '{"type":"size","cols":132}', '{"type":"size","cols":1.5,"rows":40}', '{"type":"size","cols":0,"rows":40}', '{"type":"size","cols":80,"rows":5000}', '{"type":"keys","cols":80,"rows":24}', 'null'])
            expect(screenSizeRequest(m)).toBeNull();
    });

    it("reads a typing phone's size, and its letting go", () => {
        expect(screenSizeRequest('{"type":"size","cols":132,"rows":18,"typing":true}')).toEqual({ cols: 132, rows: 18, typing: true });
        expect(screenSizeRequest('{"type":"size","cols":132,"rows":18,"typing":"yes"}')).toEqual({ cols: 132, rows: 18 });
        expect(screenReleaseRequest('{"type":"release"}')).toBe(true);
        for (const m of ['', 'release', '{"type":"size","cols":80,"rows":24}', 'null']) expect(screenReleaseRequest(m)).toBe(false);
    });

    it('reads the size again with the next read after a resize, not eight ticks later', async () => {
        vi.useFakeTimers();
        const size = { width: 200, height: 120 };
        const client = fakeClient(['a'], size);
        const got: HerdrScreenMessage[] = [];
        const stream = new HerdrScreenStream(client, 'w1:p1', m => void got.push(m), () => {});
        await stream.poll();
        size.width = 132;
        size.height = 41;
        stream.resized();
        // The first read the resize asks for.
        await vi.advanceTimersByTimeAsync(50);
        stream.stop();
        expect(got.map(m => [m.cols, m.rows])).toEqual([
            [200, 120],
            [132, 41],
        ]);
    });
});
