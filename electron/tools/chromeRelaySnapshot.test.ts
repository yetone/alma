import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest';

const SNAPSHOT = pathToFileURL(path.resolve(process.cwd(), 'electron/chrome-extension/snapshot.js')).href;
const CDP = pathToFileURL(path.resolve(process.cwd(), 'electron/chrome-extension/cdp.js')).href;

type AXNode = {
    nodeId: string;
    parentId?: string;
    role: { value: string };
    name?: { value: string };
    backendDOMNodeId?: number;
    childIds?: string[];
};

const ax = (nodeId: string, role: string, name?: string, backendDOMNodeId?: number, childIds?: string[], parentId?: string): AXNode => ({
    nodeId,
    ...(parentId ? { parentId } : {}),
    role: { value: role },
    ...(name !== undefined ? { name: { value: name } } : {}),
    ...(backendDOMNodeId !== undefined ? { backendDOMNodeId } : {}),
    ...(childIds ? { childIds } : {}),
});

describe('chrome-extension snapshot scoped refs', () => {
    const prevChrome = (globalThis as { chrome?: unknown }).chrome;
    const usedTabs = new Set<number>();
    let currentUrl = 'https://example.com/a';
    let mainNodes: AXNode[] = [];
    let frameNodes: Record<string, AXNode[]> = {};
    let sessionNodes: Record<string, AXNode[]> = {};
    let unreadableFrames = new Set<string>();
    let childFrames: { frame: { id: string } }[] = [];
    let frameOwners: Record<string, number> = {};

    beforeAll(() => {
        const noopEvent = () => ({ addListener: () => {}, removeListener: () => {} });
        (globalThis as { chrome?: unknown }).chrome = {
            debugger: {
                onEvent: noopEvent(),
                onDetach: noopEvent(),
                sendCommand: async (to: { tabId: number; sessionId?: string }, method: string, params: Record<string, unknown> = {}) => {
                    if (method === 'Accessibility.getFullAXTree') {
                        if (to.sessionId) {
                            if (unreadableFrames.has(to.sessionId)) throw new Error('blocked');
                            return { nodes: sessionNodes[to.sessionId] || [] };
                        }
                        const fid = params.frameId as string | undefined;
                        if (fid) {
                            if (unreadableFrames.has(fid)) throw new Error('blocked');
                            return { nodes: frameNodes[fid] || [] };
                        }
                        return { nodes: mainNodes };
                    }
                    if (method === 'Page.getFrameTree') {
                        return { frameTree: { frame: { id: to.sessionId || 'MAIN' }, childFrames: to.sessionId ? [] : childFrames } };
                    }
                    if (method === 'DOM.getFrameOwner') {
                        const fid = params.frameId as string;
                        if (!(fid in frameOwners)) throw new Error('no frame');
                        return { backendNodeId: frameOwners[fid] };
                    }
                    if (method === 'Page.createIsolatedWorld') {
                        return { executionContextId: 1 };
                    }
                    if (method === 'DOM.resolveNode') {
                        return { object: { objectId: `obj:${params.backendNodeId}` } };
                    }
                    if (method === 'Runtime.callFunctionOn') {
                        return { result: { value: true } };
                    }
                    if (method === 'Runtime.evaluate') {
                        const expr = String(params.expression || '');
                        if (expr.includes('location.href')) return { result: { value: [currentUrl, 'Test'] } };
                        return { result: {} };
                    }
                    return {};
                },
            },
        };
    });

    afterEach(async () => {
        const { forget } = await import(CDP);
        for (const id of usedTabs) forget(id);
        usedTabs.clear();
    });

    afterAll(() => {
        if (prevChrome === undefined) delete (globalThis as { chrome?: unknown }).chrome;
        else (globalThis as { chrome?: unknown }).chrome = prevChrome;
    });

    async function tab(id: number) {
        const { state, forget } = await import(CDP);
        forget(id);
        usedTabs.add(id);
        return state(id);
    }

    function resetPage(url: string, nodes: AXNode[], frames: { id: string; owner: number; nodes?: AXNode[]; sid?: string; unreadable?: boolean }[] = []) {
        currentUrl = url;
        mainNodes = nodes;
        childFrames = frames.filter(f => !f.sid).map(f => ({ frame: { id: f.id } }));
        frameOwners = Object.fromEntries(frames.map(f => [f.id, f.owner]));
        frameNodes = Object.fromEntries(frames.filter(f => !f.sid && f.nodes).map(f => [f.id, f.nodes!]));
        sessionNodes = Object.fromEntries(frames.filter(f => f.sid && f.nodes).map(f => [f.sid!, f.nodes!]));
        unreadableFrames = new Set(frames.filter(f => f.unreadable).map(f => f.sid || f.id));
    }

    it('keeps outer refs intact, preserves scoped refs, and retains new scoped refs on later full snapshots', async () => {
        const { take, find } = await import(SNAPSHOT);
        const t = await tab(41);

        resetPage('https://example.com/app#one', [
            ax('1', 'RootWebArea', 'App', undefined, ['2', '3', '4']),
            ax('2', 'listbox', 'Dialog', 100, [], '1'),
            ax('3', 'button', 'Save', 101, [], '1'),
            ax('4', 'listbox', 'Dialog', 200, ['5'], '1'),
            ax('5', 'button', 'Save', 202, [], '4'),
        ]);

        const full = await take(t);
        expect(full.text).toContain('- listbox "Dialog" [ref=e1]');
        expect(full.text).toContain('- button "Save" [ref=e2]');
        expect(full.text).toContain('- listbox "Dialog" [ref=e3]');
        expect(full.text).toContain('- button "Save" [ref=e4]');

        // Hash-only change stays on the same document; scoped snapshot of e3 must keep e3 and e4
        // and leave outer e1/e2 untouched.
        currentUrl = 'https://example.com/app#two';
        const scoped = await take(t, { ref: 'e3' });
        expect(scoped.text).toContain('- listbox "Dialog" [ref=e3]');
        expect(scoped.text).toContain('- button "Save" [ref=e4]');
        expect(scoped.text).not.toContain('[ref=e1]');
        expect(scoped.text).not.toContain('[ref=e2]');
        expect(t.refs.get('e1')?.backend).toBe(100);
        expect(t.refs.get('e2')?.backend).toBe(101);
        expect(t.refs.get('e4')?.backend).toBe(202);

        // A newly added duplicate-label button inside e3 gets e5 without colliding with outer e2,
        // stays e5 across another scoped snapshot AND a subsequent full snapshot, and resolves via find().
        resetPage('https://example.com/app#two', [
            ax('1', 'RootWebArea', 'App', undefined, ['2', '3', '4']),
            ax('2', 'listbox', 'Dialog', 100, [], '1'),
            ax('3', 'button', 'Save', 101, [], '1'),
            ax('4', 'listbox', 'Dialog', 200, ['5', '6'], '1'),
            ax('5', 'button', 'Save', 202, [], '4'),
            ax('6', 'button', 'Save', 203, [], '4'),
        ]);

        const scoped2 = await take(t, { ref: 'e3' });
        expect(scoped2.text).toContain('- button "Save" [ref=e4]');
        expect(scoped2.text).toContain('- button "Save" [ref=e5]');
        expect(t.refs.get('e2')?.backend).toBe(101);

        const scoped3 = await take(t, { ref: 'e3' });
        expect(scoped3.text).toContain('- button "Save" [ref=e5]');

        const full2 = await take(t);
        expect(full2.text).toContain('- button "Save" [ref=e5]');
        expect(t.refs.get('e5')?.backend).toBe(203);
        const found = await find(t, 'e5');
        expect(found).toMatchObject({ ref: 'e5', backend: 203 });
    });

    it('does not leak refs when two interactive AX nodes share one backendDOMNodeId', async () => {
        const { take } = await import(SNAPSHOT);
        const t = await tab(42);

        resetPage('https://example.com/combo', [
            ax('1', 'RootWebArea', 'Combo', undefined, ['2']),
            ax('2', 'listbox', 'Form', 100, ['3'], '1'),
            ax('3', 'combobox', 'Country', 200, ['4'], '2'),
            ax('4', 'PopUpButton', 'Country', 200, [], '3'),
        ]);

        const full = await take(t);
        expect(full.text).toContain('- combobox "Country" [ref=e2]');
        expect(full.text).toContain('- PopUpButton "Country" [ref=e3]');
        const nextAfterFull = t.next;

        const scoped1 = await take(t, { ref: 'e1' });
        const scoped2 = await take(t, { ref: 'e1' });
        expect(scoped1.text).toContain('- combobox "Country" [ref=e2]');
        expect(scoped1.text).toContain('- PopUpButton "Country" [ref=e3]');
        expect(scoped2.text).toBe(scoped1.text);
        expect(t.next).toBe(nextAfterFull);
    });

    it('isolates OOPIF refs and throws STALE_REF when a frame disappears or becomes unreadable', async () => {
        const { take } = await import(SNAPSHOT);
        const t = await tab(43);

        t.children.set('F_OOPIF', 'S1');
        t.frameOf.set('S1', { frame: 'F_OOPIF', parent: undefined });
        resetPage(
            'https://example.com/frames',
            [
                ax('1', 'RootWebArea', 'Host', undefined, ['2', '3']),
                ax('2', 'button', 'Delete account', 50, [], '1'),
                ax('3', 'listbox', 'Container', 90, ['4'], '1'),
                ax('4', 'iframe', 'Child', 10, [], '3'),
            ],
            [
                {
                    id: 'F_OOPIF',
                    sid: 'S1',
                    owner: 10,
                    nodes: [ax('f1', 'RootWebArea', 'Inner', undefined, ['f2']), ax('f2', 'button', 'Inside frame', 50, [], 'f1')],
                },
            ]
        );

        const full = await take(t);
        expect(full.text).toContain('- button "Delete account" [ref=e1]');
        expect(full.text).toContain('- listbox "Container" [ref=e2]');
        expect(full.text).toContain('- button "Inside frame" [ref=e3]');
        expect(t.refs.get('e3')).toMatchObject({ sid: 'S1', frame: 'F_OOPIF', backend: 50 });

        // Scoped snapshot crossing into the OOPIF preserves e3 and keeps main-document e1 intact.
        const scopedContainer = await take(t, { ref: 'e2' });
        expect(scopedContainer.text).toContain('- button "Inside frame" [ref=e3]');
        expect(t.refs.get('e1')).toMatchObject({ backend: 50, name: 'Delete account' });
        expect(t.refs.get('e1')?.sid).toBeUndefined();

        // Scoped snapshot directly targeting the OOPIF ref resolves only inside S1.
        const scopedFrame = await take(t, { ref: 'e3' });
        expect(scopedFrame.text).toBe('- button "Inside frame" [ref=e3]');

        // If the iframe becomes unreadable (inner stores null), reject with STALE_REF.
        resetPage(
            'https://example.com/frames',
            [
                ax('1', 'RootWebArea', 'Host', undefined, ['2', '3']),
                ax('2', 'button', 'Delete account', 50, [], '1'),
                ax('3', 'listbox', 'Container', 90, ['4'], '1'),
                ax('4', 'iframe', 'Child', 10, [], '3'),
            ],
            [{ id: 'F_OOPIF', sid: 'S1', owner: 10, unreadable: true }]
        );
        await expect(take(t, { ref: 'e3' })).rejects.toMatchObject({ code: 'STALE_REF' });

        // If the iframe disappears completely, reject with STALE_REF instead of matching main backend 50.
        t.children.clear();
        t.frameOf.clear();
        resetPage('https://example.com/frames', [ax('1', 'RootWebArea', 'Host', undefined, ['2']), ax('2', 'button', 'Delete account', 50, [], '1')]);
        await expect(take(t, { ref: 'e3' })).rejects.toMatchObject({ code: 'STALE_REF' });
    });

    it('clears old refs on document navigation so scoped snapshots cannot match stale refs on the new page', async () => {
        const { take } = await import(SNAPSHOT);
        const t = await tab(44);

        resetPage('https://example.com/page-a', [ax('1', 'RootWebArea', 'A', undefined, ['2']), ax('2', 'button', 'Old', 101, [], '1')]);
        await take(t);
        expect(t.refs.get('e1')?.backend).toBe(101);

        // Navigate to a different document that happens to reuse backendDOMNodeId 101.
        resetPage('https://example.com/page-b', [ax('1', 'RootWebArea', 'B', undefined, ['2']), ax('2', 'button', 'New', 101, [], '1')]);

        await expect(take(t, { ref: 'e1' })).rejects.toMatchObject({ code: 'STALE_REF' });
    });

    it('normalizes ref= and uppercase ref forms, treats whitespace ref as full snapshot, and rejects unknown refs', async () => {
        const { take } = await import(SNAPSHOT);
        const t = await tab(45);

        resetPage('https://example.com/norm', [
            ax('1', 'RootWebArea', 'Norm', undefined, ['2', '3']),
            ax('2', 'button', 'Outside', 100, [], '1'),
            ax('3', 'listbox', 'Menu', 200, ['4'], '1'),
            ax('4', 'button', 'Close', 201, [], '3'),
        ]);
        await take(t);

        const scoped = await take(t, { ref: ' ref=E2 ' });
        expect(scoped.text).toContain('- listbox "Menu" [ref=e2]');
        expect(scoped.text).toContain('- button "Close" [ref=e3]');
        expect(scoped.text).not.toContain('Outside');

        const full = await take(t, { ref: '   ' });
        expect(full.text).toContain('- button "Outside" [ref=e1]');

        await expect(take(t, { ref: 'e999' })).rejects.toMatchObject({ code: 'STALE_REF' });
    });
});
