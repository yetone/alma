/**
 * Dim gives the commands it runs only the variables on its own list, so
 * `alma swarm post` inside a Dim chat could not tell which chat it was in
 * (X: @T_t__biu). Alma's own messages name the pane (`alma --pane hc:t7 …`);
 * a command Dim wrote by itself is the one Dim chat at work in this folder.
 */
import { spawn } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';

const cliPath = path.resolve(process.cwd(), 'bin/alma');

type Chat = { pane_id: string; agent: string; status: string; cwd: string; title?: string };
let server: Server | null = null;
let dir = '';
let posts: { pane: string; text: string }[] = [];
let listed = 0;

beforeEach(() => {
    dir = realpathSync(mkdtempSync(path.join(os.tmpdir(), 'alma-dim-pane-')));
    mkdirSync(path.join(dir, 'repo/src'), { recursive: true });
    posts = [];
    listed = 0;
});
afterEach(async () => {
    await new Promise<void>(resolve => (server ? server.close(() => resolve()) : resolve()));
    server = null;
    rmSync(dir, { recursive: true, force: true });
});

async function fakeAlma(chats: Chat[]): Promise<string> {
    server = createServer((req, res) => {
        const chunks: Buffer[] = [];
        req.on('data', c => chunks.push(c));
        req.on('end', () => {
            res.setHeader('Content-Type', 'application/json');
            if (req.url?.startsWith('/api/herdr/workspaces')) {
                listed++;
                return res.end(JSON.stringify({ workspaces: [{ workspace_id: 'hc:s1', chats }] }));
            }
            if (req.url?.startsWith('/api/herdr/swarm/post')) {
                const body = JSON.parse(Buffer.concat(chunks).toString('utf8'));
                posts.push({ pane: body.pane, text: body.text });
                return res.end(JSON.stringify({ post: { id: 2, to: ['coordinator'] } }));
            }
            res.end('{}');
        });
    });
    await new Promise<void>(resolve => server!.listen(0, '127.0.0.1', resolve));
    const a = server.address();
    if (!a || typeof a === 'string') throw new Error('no port');
    return `http://127.0.0.1:${a.port}`;
}

/** `ps` is what this script says: nothing (Dim's sandbox refuses it), or a table. */
function run(url: string, args: string[], ps: string | null, more: Record<string, string> = {}): Promise<{ code: number | null; out: string }> {
    const bin = path.join(dir, 'bin');
    mkdirSync(bin, { recursive: true });
    writeFileSync(path.join(bin, 'ps'), ps === null ? '#!/bin/sh\nexit 126\n' : `#!/bin/sh\ncat <<'T'\n${ps}\nT\n`);
    chmodSync(path.join(bin, 'ps'), 0o755);
    const env = { HOME: dir, PATH: `${bin}:/usr/bin:/bin`, ALMA_API_URL: url, ...more } as unknown as NodeJS.ProcessEnv;
    return new Promise((resolve, reject) => {
        const p = spawn(process.execPath, [cliPath, ...args], { env, cwd: path.join(dir, 'repo/src'), stdio: ['ignore', 'pipe', 'pipe'] });
        let out = '';
        p.stdout.on('data', d => (out += d));
        p.stderr.on('data', d => (out += d));
        p.on('error', reject);
        p.on('close', code => resolve({ code, out }));
    });
}

const say = ['swarm', 'post', '@coordinator [done]'];
const dim = (pane_id: string, more: Partial<Chat> = {}): Chat => ({ pane_id, agent: 'dim', status: 'working', cwd: path.join(dir, 'repo'), title: pane_id, ...more });

describe.skipIf(process.platform === 'win32')('a command Dim runs', () => {
    it('is the chat its --pane names', async () => {
        const url = await fakeAlma([dim('hc:t1'), dim('hc:t2')]);
        const r = await run(url, ['--pane', 'hc:t2', ...say], null);
        expect(r.out).not.toContain('runs inside a herdr chat');
        expect(posts).toEqual([{ pane: 'hc:t2', text: '@coordinator [done]' }]);
        expect(listed).toBe(0);
    });

    it('is the one Dim chat at work in this folder when nothing names it', async () => {
        const url = await fakeAlma([
            dim('hc:t1', { status: 'done' }),
            dim('hc:t2'),
            dim('hc:t3', { agent: 'claude' }),
            dim('hc:t4', { cwd: path.join(dir, 'rep') }),
        ]);
        await run(url, say, null);
        await run(url, say, `${process.pid} 5 /bin/zsh\n5 1 /opt/dim/dimcode-server\n1 0 /sbin/launchd`);
        expect(posts.map(p => p.pane)).toEqual(['hc:t2', 'hc:t2']);
    });

    it('guesses none of several, and says how to name one', async () => {
        const url = await fakeAlma([dim('hc:t1'), dim('hc:t2')]);
        const r = await run(url, say, null);
        expect(r.code).toBe(1);
        expect(r.out).toContain('hc:t1');
        expect(r.out).toContain('alma --pane <id>');
        expect(posts).toEqual([]);
    });

    it('is not anybody else: a script, or another agent', async () => {
        const url = await fakeAlma([dim('hc:t2')]);
        const script = await run(url, say, `${process.pid} 1 /bin/zsh\n1 0 /sbin/launchd`);
        const claude = await run(url, say, null, { CLAUDECODE: '1' });
        expect(script.out).toContain('runs inside a herdr chat');
        expect(claude.out).toContain('runs inside a herdr chat');
        expect(listed).toBe(0);
        expect(posts).toEqual([]);
    });
});
