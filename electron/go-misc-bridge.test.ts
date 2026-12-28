import type { AddressInfo } from 'node:net';
import express from 'express';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { goDailySummary, registerMiscGoBridge } from './go-misc-bridge';

describe('POST /__alma_go/activity/state', () => {
    let base = '';
    let server: import('node:http').Server;
    let store = false;
    let failEnsure = false;
    let status: Record<string, unknown> | null = null;
    let failStart = false;
    const calls: unknown[][] = [];
    const relevantArgs: unknown[][] = [];
    const ensure = vi.fn(() => {
        if (failEnsure) throw new Error('Database not initialized');
        store = true;
    });
    beforeAll(async () => {
        const app = express();
        app.use(express.json());
        registerMiscGoBridge(app, req => req.headers['x-alma-go-secret'] === 's3cret', {
            ensure,
            hasStore: () => store,
            recorderStatus: () => (status ? { ...status } : null),
            updateConfig: cfg => {
                calls.push(['update-config', cfg]);
            },
            start: () => {
                if (failStart) throw new Error('screen capture unavailable');
                calls.push(['start']);
            },
            stop: () => calls.push(['stop']),
            permissions: async () => ({ screen: 'denied', accessibility: false }),
            relevant: async (input, goAnswer) => {
                relevantArgs.push([input, goAnswer]);
                return input === 'fix the build' ? '## Relevant past activity' : null;
            },
        });
        server = await new Promise(resolve => {
            const s = app.listen(0, '127.0.0.1', () => resolve(s));
        });
        base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    });
    afterAll(() => server.close());

    const post = (body: unknown, secret = 's3cret', path = 'state') =>
        fetch(`${base}/__alma_go/activity/${path}`, {
            method: 'POST',
            headers: { 'content-type': 'application/json', 'x-alma-go-secret': secret },
            body: JSON.stringify(body),
        });

    it('refuses a caller without the secret', async () => {
        const res = await post({ ensure: true }, 'nope');
        expect(res.status).toBe(403);
        expect(ensure).not.toHaveBeenCalled();
    });

    it('answers the state without initializing unless asked', async () => {
        const res = await post({});
        expect(res.status).toBe(200);
        expect(await res.json()).toEqual({ ensureError: null, store: false, recorder: null });
        expect(ensure).not.toHaveBeenCalled();
    });

    it('reports an init failure instead of failing', async () => {
        failEnsure = true;
        expect(await (await post({ ensure: true })).json()).toEqual({ ensureError: 'Database not initialized', store: false, recorder: null });
        failEnsure = false;
    });

    it('initializes on ensure and leaves the database counts to Go', async () => {
        status = { running: true, config: { outputDir: '/o' }, totalBytes: 9, sessionCount: 2 };
        expect(await (await post({ ensure: true })).json()).toEqual({
            ensureError: null,
            store: true,
            recorder: { running: true, config: { outputDir: '/o' } },
        });
    });

    describe('control', () => {
        const control = (body: unknown, secret = 's3cret') => post(body, secret, 'control');

        it('refuses a caller without the secret', async () => {
            expect((await control({ op: 'stop' }, 'nope')).status).toBe(403);
            expect(calls).toEqual([]);
        });

        it('installs a config Go normalized, initializing first', async () => {
            ensure.mockClear();
            expect(await (await control({ op: 'update-config', config: { jpegQuality: 70 } })).json()).toEqual({ ok: true });
            expect(ensure).toHaveBeenCalledTimes(1);
            expect(calls.pop()).toEqual(['update-config', { jpegQuality: 70 }]);
        });

        it('hands the route back when init fails, before running anything', async () => {
            failEnsure = true;
            expect(await (await control({ op: 'start' })).json()).toEqual({ ensureError: 'Database not initialized' });
            failEnsure = false;
            expect(calls).toEqual([]);
        });

        it('reports a throwing op as its error', async () => {
            failStart = true;
            expect(await (await control({ op: 'start' })).json()).toEqual({ error: 'screen capture unavailable' });
            failStart = false;
            expect(await (await control({ op: 'start' })).json()).toEqual({ ok: true });
            expect(await (await control({ op: 'stop' })).json()).toEqual({ ok: true });
            expect(calls.splice(0)).toEqual([['start'], ['stop']]);
        });

        it('answers the permission state', async () => {
            expect(await (await control({ op: 'permissions' })).json()).toEqual({ screen: 'denied', accessibility: false });
        });

        it('answers the relevance search of a Go-built turn without initializing', async () => {
            ensure.mockClear();
            expect(await (await control({ op: 'relevant', userInput: 'fix the build' })).json()).toEqual({ relevant: '## Relevant past activity' });
            expect(await (await control({ op: 'relevant', userInput: 'other' })).json()).toEqual({ relevant: null });
            expect(ensure).not.toHaveBeenCalled();
            expect((await control({ op: 'relevant', userInput: 7 })).status).toBe(400);
            expect((await control({ op: 'relevant', userInput: 'x', answer: 7 })).status).toBe(400);
        });

        it('passes Go\'s own answer on (G264)', async () => {
            relevantArgs.length = 0;
            expect(await (await control({ op: 'relevant', userInput: 'fix the build', answer: null })).json()).toEqual({ relevant: '## Relevant past activity' });
            await control({ op: 'relevant', userInput: 'q', answer: '## Go' });
            expect(relevantArgs).toEqual([['fix the build', null], ['q', '## Go']]);
        });

        it('rejects an unknown op', async () => {
            const res = await control({ op: 'nope' });
            expect(res.status).toBe(400);
            expect(await res.json()).toEqual({ error: 'unknown op nope' });
        });
    });
});

describe('goDailySummary', () => {
    it('is true only when Go generated the summary', async () => {
        const post = vi.fn(async (_b: string, _p: string, body: unknown) => ((body as { dateKey: string }).dateKey === 'ok' ? { ok: true } : { defer: true }));
        expect(await goDailySummary('http://go', post, 'ok')).toBe(true);
        expect(post).toHaveBeenCalledWith('http://go', '/__alma_go/activity-node', { op: 'daily-summary', dateKey: 'ok' });
        expect(await goDailySummary('http://go', post, 'later')).toBe(false);
    });
});

describe('POST /__alma_go/activity/memory-push', () => {
    let base = '';
    let server: import('node:http').Server;
    const pushMemory = vi.fn(async () => {});
    beforeAll(async () => {
        const app = express();
        app.use(express.json());
        registerMiscGoBridge(app, req => req.headers['x-alma-go-secret'] === 's3cret', {
            ensure: () => {},
            hasStore: () => true,
            recorderStatus: () => null,
            pushMemory,
            updateConfig: () => {},
            start: () => {},
            stop: () => {},
            permissions: async () => ({ screen: 'granted', accessibility: true }),
        });
        server = await new Promise(resolve => {
            const s = app.listen(0, '127.0.0.1', () => resolve(s));
        });
        base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    });
    afterAll(() => server.close());

    const post = (body: unknown, secret = 's3cret') =>
        fetch(`${base}/__alma_go/activity/memory-push`, {
            method: 'POST',
            headers: { 'content-type': 'application/json', 'x-alma-go-secret': secret },
            body: JSON.stringify(body),
        });
    const push = {
        sessionId: 'as_1',
        project: 'alma',
        model: 'p1:m1',
        candidates: [
            { type: 'project', content: 'Alma ports its server to Go', why: 'long-running' },
            { type: 'user', content: 'Prefers Go' },
        ],
    };

    it('refuses a caller without the secret', async () => {
        expect((await post(push, 'nope')).status).toBe(403);
        expect(pushMemory).not.toHaveBeenCalled();
    });

    it('rejects a malformed push', async () => {
        expect((await post({ ...push, project: 3 })).status).toBe(400);
        expect((await post({ ...push, candidates: [{ type: 'other', content: 'x' }] })).status).toBe(400);
        expect(pushMemory).not.toHaveBeenCalled();
    });

    it('answers at once and hands the push over', async () => {
        const res = await post(push);
        expect(res.status).toBe(200);
        expect(await res.json()).toEqual({ ok: true });
        await vi.waitFor(() => expect(pushMemory).toHaveBeenCalledWith(push));
    });
});
