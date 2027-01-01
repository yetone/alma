/**
 * `alma inbox` tells an agent what waits for the user. It only reads: every
 * request it makes is a GET, so no agent answers for the user with it.
 */
import { execFile } from 'node:child_process';
import { createServer, type Server } from 'node:http';
import path from 'node:path';
import { promisify } from 'node:util';
import { afterEach, describe, expect, it } from 'vitest';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve(process.cwd(), 'bin/alma');

let server: Server | null = null;
afterEach(async () => {
    await new Promise<void>(resolve => (server ? server.close(() => resolve()) : resolve()));
    server = null;
});

const min = (n: number) => Date.now() - n * 60_000;
const push = {
    key: 'herdr:w1:p7',
    group: 'decide',
    kind: 'approval',
    title: 'Fix the login test',
    project: 'alma',
    agent: 'codex',
    preview: 'Run git push\norigin main',
    at: min(12),
    asks: [{ id: 'a1', ref: 'herdr:w1:p7', from: ['Backend', 'Tests'], at: min(12), ask: { title: 'Allow Bash?', detail: '', code: 'git push', questions: [{ question: '', multi: false, options: [{ label: 'Yes', description: '' }, { label: 'No', description: 'Tell it why' }] }] } }],
};
const reply = { key: 'alma:t1', group: 'review', kind: 'reply', title: 'Sort the backlog', project: '', agent: '', preview: 'Sorted.', at: min(180), asks: [], pr: { number: 41, url: 'https://github.com/acme/app/pull/41', title: 'x', need: 'fail' } };
const looked = { ...reply, key: 'card:c2', kind: 'card', title: 'Move the queue', pr: undefined, seen: true, card: { id: 'c2', boardId: 'b1', board: 'Release', title: 'Move the queue' } };
const later = { ...reply, key: 'alma:t9', title: 'Read the survey', pr: undefined, later: Date.now() + 3_600_000 };

async function run(items: unknown[] | null, ...args: string[]) {
    const seen: string[] = [];
    server = createServer((req, res) => {
        const u = new URL(req.url ?? '/', 'http://x');
        seen.push(`${req.method} ${u.pathname}${u.search}`);
        res.setHeader('Content-Type', 'application/json');
        if (items && u.pathname === '/api/inbox') return res.end(JSON.stringify({ rev: 3, decide: 1, review: 1, later: 0, items }));
        if (items && u.pathname === '/api/inbox/item') return res.end(JSON.stringify({ key: u.searchParams.get('key'), ref: '', you: 'Push it when green', says: 'All green.\nShall I?' }));
        res.statusCode = 404;
        res.end('{}');
    });
    await new Promise<void>(resolve => server!.listen(0, '127.0.0.1', resolve));
    const a = server.address();
    if (!a || typeof a === 'string') throw new Error('no port');
    const env = { ...process.env, ALMA_API_URL: `http://127.0.0.1:${a.port}` };
    try {
        const { stdout } = await execFileAsync(process.execPath, [cliPath, 'inbox', ...args], { env });
        return { code: 0, out: stdout, err: '', seen };
    } catch (e) {
        const f = e as { code: number; stdout: string; stderr: string };
        return { code: f.code, out: f.stdout, err: f.stderr, seen };
    }
}

describe('alma inbox', () => {
    it('lists what to decide, then what to read, with their keys', async () => {
        const r = await run([push, reply, looked, later]);
        expect(r.code).toBe(0);
        expect(r.out).toContain('To decide (1)\n- [herdr:w1:p7] Fix the login test (alma, codex): wants permission, 12m\n    Run git push origin main\n');
        expect(r.out).toContain('To read (1)\n- [alma:t1] Sort the backlog: replied, 3h\n    Sorted.\n    Pull request #41: its checks failed  https://github.com/acme/app/pull/41\n');
        expect(r.out).toContain('Read, still open (1)\n- [card:c2] Move the queue: a card to accept');
        expect(r.out).toMatch(/Put off \(1\)\n- \[alma:t9\] Read the survey: replied, 3h, until \d{4}-\d\d-\d\d \d\d:\d\d/);
        expect(r.out.indexOf('To decide')).toBeLessThan(r.out.indexOf('To read'));
        expect(r.seen).toEqual(['GET /api/inbox']);
    });

    it('says when nothing waits', async () => {
        expect((await run([])).out).toBe('The inbox is empty: nothing waits for the user.\n');
    });

    it('shows one in full, by its key or the id in it', async () => {
        for (const key of ['herdr:w1:p7', 'w1:p7']) {
            const r = await run([push, reply], 'show', key);
            expect(r.code).toBe(0);
            expect(r.out).toContain('Backend › Tests asks, 12m:\n  Allow Bash?\n  git push\n    1. Yes\n    2. No: Tell it why\n');
            expect(r.out).toContain('The user said:\n  Push it when green\n');
            expect(r.out).toContain('The reply:\n  All green.\n  Shall I?\n');
            expect(r.seen).toEqual(['GET /api/inbox', 'GET /api/inbox/item?key=herdr%3Aw1%3Ap7']);
        }
    });

    it('prints data with --json', async () => {
        expect(JSON.parse((await run([push], '--json')).out).items[0].key).toBe('herdr:w1:p7');
        const one = JSON.parse((await run([push], 'show', 'herdr:w1:p7', '--json')).out);
        expect([one.title, one.says]).toEqual(['Fix the login test', 'All green.\nShall I?']);
    });

    it('refuses what it cannot do, without asking the server to', async () => {
        for (const args of [['answer', 'herdr:w1:p7', '1'], ['show'], ['read', 'alma:t1'], ['--all']]) {
            const r = await run([push], ...args);
            expect(r.code).toBe(1);
            expect(r.err).toContain('It only reads.');
            expect(r.seen).toEqual([]);
        }
        const gone = await run([push], 'show', 'alma:nope');
        expect([gone.code, gone.err]).toEqual([1, 'Error: nothing in the inbox is "alma:nope". alma inbox lists what is, with its key.\n']);
    });

    it('says that an older Alma has none', async () => {
        const r = await run(null);
        expect([r.code, r.err.includes('update it')]).toEqual([1, true]);
    });
});
