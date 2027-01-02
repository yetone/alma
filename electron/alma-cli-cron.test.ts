import { execFile } from 'node:child_process';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import path from 'node:path';
import { promisify } from 'node:util';
import { describe, expect, it } from 'vitest';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve(process.cwd(), 'bin/alma');

type Call = { method: string; url: string; body: unknown };

async function mockCronServer(initialJobs: Array<Record<string, unknown>> = []) {
    const calls: Call[] = [];
    const jobs = initialJobs.map(j => ({ ...j }));
    const server = createServer((req: IncomingMessage, res: ServerResponse) => {
        let raw = '';
        req.on('data', c => (raw += c));
        req.on('end', () => {
            const body = raw ? JSON.parse(raw) : undefined;
            calls.push({ method: req.method!, url: req.url!, body });
            const json = (status: number, v: unknown) => {
                res.writeHead(status, { 'Content-Type': 'application/json' });
                res.end(JSON.stringify(v));
            };
            if (req.method === 'GET' && req.url === '/api/cron/jobs') return json(200, jobs);
            if (req.method === 'POST' && req.url === '/api/cron/jobs') {
                const created = { id: 'job-12345678', enabled: true, ...body, runCount: 0, lastRunAt: null };
                jobs.push(created);
                return json(200, created);
            }
            if (req.method === 'POST' && req.url?.endsWith('/toggle')) return json(200, { ...jobs[0], ...body });
            if (req.method === 'PUT' && req.url?.startsWith('/api/cron/jobs/')) {
                const id = req.url.slice('/api/cron/jobs/'.length);
                const existing = jobs.find(j => j.id === id);
                if (!existing) return json(404, { error: 'Job not found' });
                const payload = { ...((existing.payload as Record<string, unknown>) || {}), ...(body.payload || {}) };
                if (payload.reasoningEffort === null || payload.reasoningEffort === '') delete payload.reasoningEffort;
                const updated = { ...existing, ...body, payload };
                return json(200, updated);
            }
            json(404, { error: 'unexpected' });
        });
    });
    await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
    const addr = server.address();
    if (!addr || typeof addr === 'string') throw new Error('no port');
    return { calls, url: `http://127.0.0.1:${addr.port}`, close: () => new Promise<void>(r => server.close(() => r())) };
}

describe('alma cron --reasoning-effort', () => {
    it('passes --reasoning-effort and --effort on add, shows effort in list, and updates/resets it', async () => {
        const srv = await mockCronServer();
        try {
            const addRes = await execFileAsync(
                process.execPath,
                [cliPath, 'cron', 'add', 'daily-digest', 'cron', '0 9 * * *', '--model', 'openai:gpt-5', '--reasoning-effort', 'HIGH', '--prompt', 'Summarize'],
                { env: { ...process.env, ALMA_API_URL: srv.url } }
            );
            expect(addRes.stdout).toContain('Job created: job-12345678 "daily-digest" [cron:0 9 * * *]');
            expect(addRes.stdout).toContain('effort:high');
            expect(srv.calls[0].body).toMatchObject({
                name: 'daily-digest',
                payload: { agentTurn: 'Summarize', model: 'openai:gpt-5', reasoningEffort: 'high' },
            });

            const listRes = await execFileAsync(process.execPath, [cliPath, 'cron', 'list'], {
                env: { ...process.env, ALMA_API_URL: srv.url },
            });
            expect(listRes.stdout).toContain('model:openai:gpt-5');
            expect(listRes.stdout).toContain('effort:high');

            const updRes = await execFileAsync(process.execPath, [cliPath, 'cron', 'update', 'job-1234', '--effort', 'xhigh'], {
                env: { ...process.env, ALMA_API_URL: srv.url },
            });
            expect(updRes.stdout).toContain('effort:xhigh');
            expect(srv.calls.at(-1)?.body).toEqual({ payload: { reasoningEffort: 'xhigh' } });

            const resetRes = await execFileAsync(process.execPath, [cliPath, 'cron', 'update', 'job-1234', '--reasoning-effort=auto'], {
                env: { ...process.env, ALMA_API_URL: srv.url },
            });
            expect(resetRes.stdout).toContain('effort:auto');
            expect(srv.calls.at(-1)?.body).toEqual({ payload: { reasoningEffort: null } });
        } finally {
            await srv.close();
        }
    });

    it('passes --mcp on add and clears it with --mcp none on update (Discord: dcca233)', async () => {
        const srv = await mockCronServer();
        try {
            await execFileAsync(
                process.execPath,
                [cliPath, 'cron', 'add', 'inbox', 'every', '1h', '--mcp', 'magpie, computer-use,magpie', '--prompt', 'Check'],
                {
                    env: { ...process.env, ALMA_API_URL: srv.url },
                }
            );
            expect(srv.calls[0].body).toMatchObject({ payload: { agentTurn: 'Check', mcpServerIds: ['magpie', 'computer-use'] } });
            await execFileAsync(process.execPath, [cliPath, 'cron', 'update', 'job-1234', '--mcp', 'none'], {
                env: { ...process.env, ALMA_API_URL: srv.url },
            });
            expect(srv.calls.at(-1)?.body).toEqual({ payload: { mcpServerIds: [] } });
        } finally {
            await srv.close();
        }
    });

    it('pauses and resumes a job, creates one paused, and the list says which are paused (GitHub: #1751)', async () => {
        const srv = await mockCronServer([
            {
                id: 'job-aaaa1111',
                name: 'night-backup',
                scheduleType: 'every',
                schedule: '1h',
                enabled: false,
                runCount: 0,
                lastRunAt: null,
                executionMode: 'isolated',
            },
            {
                id: 'job-bbbb2222',
                name: 'digest',
                scheduleType: 'every',
                schedule: '1h',
                enabled: true,
                runCount: 0,
                lastRunAt: null,
                executionMode: 'isolated',
            },
        ]);
        const env = { ...process.env, ALMA_API_URL: srv.url };
        const cron = (...a: string[]) => execFileAsync(process.execPath, [cliPath, 'cron', ...a], { env });
        try {
            const lines = (await cron('list')).stdout.split('\n');
            expect(lines.find(l => l.includes('night-backup'))).toContain('paused');
            expect(lines.find(l => l.includes('digest'))).not.toContain('paused');

            for (const [word, enabled] of [
                ['pause', false],
                ['disable', false],
                ['resume', true],
                ['enable', true],
            ] as const) {
                const out = (await cron(word, 'job-b')).stdout;
                expect(out).toContain(enabled ? 'Resumed: digest' : 'Paused: digest');
                expect(srv.calls.at(-1)).toEqual({ method: 'POST', url: '/api/cron/jobs/job-bbbb2222/toggle', body: { enabled } });
            }

            const added = (await cron('add', 'standby', 'every', '1h', '--paused', '--prompt', 'Check')).stdout;
            expect(added).toContain('paused');
            expect(srv.calls.at(-1)?.body).toMatchObject({ name: 'standby', enabled: false, payload: { agentTurn: 'Check' } });
        } finally {
            await srv.close();
        }
    });

    it('rejects an invalid --reasoning-effort level before hitting the server', async () => {
        const srv = await mockCronServer();
        try {
            let failed = false;
            try {
                await execFileAsync(process.execPath, [cliPath, 'cron', 'add', 'bad', 'every', '1h', '--reasoning-effort', 'turbo', '--prompt', 'Hi'], {
                    env: { ...process.env, ALMA_API_URL: srv.url },
                });
            } catch (err: unknown) {
                failed = true;
                expect(String((err as { stderr?: string }).stderr)).toContain('--reasoning-effort must be one of');
            }
            expect(failed).toBe(true);
            expect(srv.calls).toHaveLength(0);
        } finally {
            await srv.close();
        }
    });
});
