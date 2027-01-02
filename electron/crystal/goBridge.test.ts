import type { AddressInfo } from 'node:net';
import express from 'express';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { crystalTurnEnd, registerCrystalGoBridge, type CrystalGoBridgeDeps } from './goBridge';

const user = (id: string, text: string, timestamp?: string) => ({
    id,
    timestamp,
    message: { id, role: 'user' as const, parts: [{ type: 'text' as const, text }] },
});
const assistant = (id: string) => ({ id, message: { id, role: 'assistant' as const, parts: [{ type: 'text' as const, text: 'reply' }] } });

describe('crystalTurnEnd', () => {
    it('runs Node’s extractor when the gate is off', () => {
        const post = vi.fn();
        const local = vi.fn();
        crystalTurnEnd('', post, 't1', local);
        expect(local).toHaveBeenCalledOnce();
        expect(post).not.toHaveBeenCalled();
    });
    it('hands the turn end to Go when the gate is on, and logs a failure', async () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const post = vi.fn(async () => {
            throw new Error('down');
        });
        const local = vi.fn();
        crystalTurnEnd('http://go', post, 't1', local);
        expect(post).toHaveBeenCalledWith('http://go', '/__alma_go/crystal-node', { op: 'turn-end', threadId: 't1' });
        expect(local).not.toHaveBeenCalled();
        await new Promise(r => setTimeout(r, 0));
        expect(warn).toHaveBeenCalledWith('[Crystal] extraction failed:', 'down');
        warn.mockRestore();
    });
});

describe('POST /__alma_go/crystal', () => {
    let base = '';
    let server: import('node:http').Server;
    const processed = new Set(['u0']);
    let ready = true;
    let small: ((s: string, p: string) => Promise<string | null>) | null = null;
    const deps: CrystalGoBridgeDeps = {
        getThread: id =>
            id === 'gone'
                ? null
                : {
                      messages: [
                          user('u0', 'done'),
                          user('u1', 'one'),
                          assistant('a1'),
                          user('u2', 'two', '2026-11-01T10:00:00.000Z'),
                          user('u3', ''),
                          user('u4', 'four', '2026-11-02T00:00:00.000Z'),
                      ] as any,
                  },
        anchorProcessed: id => processed.has(id),
        smallText: () => small,
        embedder: {
            residentModelId: () => (ready ? 'Xenova/multilingual-e5-small' : null),
            generateResidentEmbedding: async text => {
                if (text === 'bad') throw new Error('x');
                return [text.length, 1];
            },
        },
    };
    beforeAll(async () => {
        const app = express();
        app.use(express.json());
        registerCrystalGoBridge(app, req => req.headers['x-alma-go-secret'] === 's3cret', deps);
        server = app.listen(0, '127.0.0.1');
        await new Promise(r => server.once('listening', r));
        base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    });
    afterAll(() => server.close());
    const call = (body: unknown, secret = 's3cret') =>
        fetch(base + '/__alma_go/crystal', { method: 'POST', headers: { 'content-type': 'application/json', 'x-alma-go-secret': secret }, body: JSON.stringify(body) });

    it('refuses a request without the secret', async () => {
        expect((await call({ op: 'turns', threadId: 't' }, 'nope')).status).toBe(403);
    });
    it('turns: the unprocessed user rows, text and day for the last three only', async () => {
        const res = await call({ op: 'turns', threadId: 't' });
        const body = await res.json();
        expect(body.found).toBe(true);
        expect(body.rows[0]).toEqual({ id: 'u1' });
        expect(body.rows[1]).toEqual({ id: 'u2', text: 'two', day: '2026-11-01' });
        expect(body.rows[2]).toMatchObject({ id: 'u3', text: '' });
        expect(body.rows[2].day).toMatch(/^\d{4}-\d{2}-\d{2}$/);
        expect(body.rows[3]).toEqual({ id: 'u4', text: 'four', day: '2026-11-02' });
        expect(await (await call({ op: 'turns', threadId: 'gone' })).json()).toEqual({ found: false, rows: [] });
        expect((await call({ op: 'turns', threadId: 1 })).status).toBe(400);
    });
    it('brief-material: role and text of every user/assistant row', async () => {
        const body = await (await call({ op: 'brief-material', threadId: 't' })).json();
        expect(body.found).toBe(true);
        expect(body.rows.map((r: { role: string }) => r.role)).toEqual(['user', 'user', 'assistant', 'user', 'user', 'user']);
        expect(body.rows[2]).toEqual({ role: 'assistant', text: 'reply' });
        expect(body.rows[0]).toEqual({ role: 'user', text: 'done' });
        expect(await (await call({ op: 'brief-material', threadId: 'gone' })).json()).toEqual({ found: false, rows: [] });
        expect((await call({ op: 'brief-material', threadId: 1 })).status).toBe(400);
    });
    it('small-text: null with no clerk, else its answer', async () => {
        expect(await (await call({ op: 'small-text', system: 's', prompt: 'p' })).json()).toEqual({ text: null });
        small = async (s, p) => `${s}|${p}`;
        expect(await (await call({ op: 'small-text', system: 's', prompt: 'p' })).json()).toEqual({ text: 's|p' });
        expect((await call({ op: 'small-text', system: 's' })).status).toBe(400);
    });
    it('embed-local: never loads a model; a throw is a null vector', async () => {
        ready = false;
        expect(await (await call({ op: 'embed-local', texts: ['abc'] })).json()).toEqual({ ready: false });
        expect(await (await call({ op: 'embed-local', texts: ['abc'], goReady: 'yes' })).json()).toEqual({ ready: false });
        // Go runs its own resident model itself; a Go flag never loads one here.
        expect(await (await call({ op: 'embed-local', texts: ['abc'], goReady: true })).json()).toEqual({ ready: false });
        ready = true;
        const embedded = await (await call({ op: 'embed-local', texts: ['abc', 'bad'] })).json();
        expect(embedded).toMatchObject({ ready: true, vectors: [[3, 1], null] });
        expect(embedded.model).toBe('Xenova/multilingual-e5-small');
        expect((await call({ op: 'embed-local', texts: [1] })).status).toBe(400);
        expect((await call({ op: 'nope' })).status).toBe(400);
    });
});
