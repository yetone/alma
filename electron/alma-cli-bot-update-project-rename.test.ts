import { execFile } from 'node:child_process';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import path from 'node:path';
import { promisify } from 'node:util';
import { describe, expect, it } from 'vitest';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve(process.cwd(), 'bin/alma');

type Call = { method: string; url: string; body: unknown };

async function startMockServer() {
    const calls: Call[] = [];
    const server = createServer((req: IncomingMessage, res: ServerResponse) => {
        let raw = '';
        req.on('data', chunk => (raw += chunk));
        req.on('end', () => {
            const body = raw ? JSON.parse(raw) : undefined;
            calls.push({ method: req.method!, url: req.url!, body });
            const json = (status: number, v: unknown) => {
                res.writeHead(status, { 'Content-Type': 'application/json' });
                res.end(JSON.stringify(v));
            };
            if (req.method === 'PUT' && req.url === '/api/bots/writer') {
                return json(200, {
                    id: 'bot_1',
                    name: body.name ?? 'Writer',
                    slug: body.slug ?? 'writer',
                    avatar: body.avatar,
                    color: body.color,
                    description: body.description,
                });
            }
            if (req.method === 'GET' && req.url === '/api/threads/th_1') {
                return json(200, { id: 'th_1', workspaceId: 'ws_cur' });
            }
            if (req.method === 'PUT' && (req.url === '/api/workspaces/ws_1' || req.url === '/api/workspaces/ws_cur')) {
                const id = req.url.split('/').pop();
                return json(200, { id, name: body.name, path: '/tmp/proj' });
            }
            json(404, { error: 'Not found' });
        });
    });
    await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
    const addr = server.address();
    if (!addr || typeof addr === 'string') throw new Error('no port');
    return { calls, url: `http://127.0.0.1:${addr.port}`, close: () => new Promise<void>(r => server.close(() => r())) };
}

describe('alma bot update & alma project rename CLI', () => {
    it('documents --slug/--avatar/--color/--description and project rename in help output', async () => {
        const { stdout } = await execFileAsync(process.execPath, [cliPath, 'help']);
        expect(stdout).toMatch(/alma bot update <id\|slug>.*--slug.*--avatar.*--color.*--description/);
        expect(stdout).toContain('alma project rename <id|current> <new-name>');
    });

    it('sends slug, avatar, color, description, model, budget, and enabled in alma bot update', async () => {
        const srv = await startMockServer();
        try {
            const { stdout } = await execFileAsync(
                process.execPath,
                [
                    cliPath,
                    'bot',
                    'update',
                    'writer',
                    '--name',
                    'Scribe',
                    '--slug',
                    'scribe',
                    '--avatar',
                    '🦊',
                    '--color',
                    '#527966',
                    '--description',
                    'Docs specialist',
                    '--budget',
                    '2.5',
                    '--enabled',
                    'true',
                ],
                { env: { ...process.env, ALMA_API_URL: srv.url } }
            );
            expect(stdout.trim()).toBe('Updated bot Scribe (@scribe)');
            expect(srv.calls).toEqual([
                {
                    method: 'PUT',
                    url: '/api/bots/writer',
                    body: {
                        name: 'Scribe',
                        slug: 'scribe',
                        avatar: '🦊',
                        color: '#527966',
                        description: 'Docs specialist',
                        dailyBudgetUsd: 2.5,
                        enabled: true,
                    },
                },
            ]);
        } finally {
            await srv.close();
        }
    });

    it('rejects missing update fields, missing flag values, invalid budget/enabled, and unknown flags', async () => {
        const srv = await startMockServer();
        try {
            for (const badArgs of [
                ['bot', 'update', 'writer'],
                ['bot', 'update', 'writer', '--slug'],
                ['bot', 'update', 'writer', '--unknown', 'x'],
                ['bot', 'update', 'writer', '--budget', 'notanumber'],
                ['bot', 'update', 'writer', '--enabled', 'maybe'],
            ]) {
                await expect(execFileAsync(process.execPath, [cliPath, ...badArgs], { env: { ...process.env, ALMA_API_URL: srv.url } })).rejects.toThrow();
            }
            expect(srv.calls).toEqual([]);
        } finally {
            await srv.close();
        }
    });

    it('renames a project by id or current and supports multi-word names', async () => {
        const srv = await startMockServer();
        try {
            const byId = await execFileAsync(process.execPath, [cliPath, 'project', 'rename', 'ws_1', 'New', 'Project', 'Name'], {
                env: { ...process.env, ALMA_API_URL: srv.url },
            });
            expect(byId.stdout).toContain('ws_1');
            expect(byId.stdout).toContain('"New Project Name"');

            const byCurrent = await execFileAsync(process.execPath, [cliPath, 'project', 'rename', 'current', 'Active Workspace'], {
                env: { ...process.env, ALMA_API_URL: srv.url, ALMA_THREAD_ID: 'th_1' },
            });
            expect(byCurrent.stdout).toContain('ws_cur');
            expect(byCurrent.stdout).toContain('"Active Workspace"');

            expect(srv.calls).toEqual([
                { method: 'PUT', url: '/api/workspaces/ws_1', body: { name: 'New Project Name' } },
                { method: 'GET', url: '/api/threads/th_1', body: undefined },
                { method: 'PUT', url: '/api/workspaces/ws_cur', body: { name: 'Active Workspace' } },
            ]);
        } finally {
            await srv.close();
        }
    });

    it('rejects empty or missing project rename arguments without calling the API', async () => {
        const srv = await startMockServer();
        try {
            for (const badArgs of [
                ['project', 'rename'],
                ['project', 'rename', 'ws_1'],
                ['project', 'rename', 'ws_1', '   '],
            ]) {
                await expect(execFileAsync(process.execPath, [cliPath, ...badArgs], { env: { ...process.env, ALMA_API_URL: srv.url } })).rejects.toThrow();
            }
            expect(srv.calls).toEqual([]);
        } finally {
            await srv.close();
        }
    });
});
