import { execFile } from 'node:child_process';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import path from 'node:path';
import { promisify } from 'node:util';
import { describe, expect, it } from 'vitest';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve(process.cwd(), 'bin/alma');

type Call = { method: string; url: string; body: unknown };

async function mockCronServer(initialJobs: Array<Record<string, unknown>> = [], rejectUpdate?: { status: number; error: string }) {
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
            if (req.method === 'GET' && req.url === '/api/bots?all=1') {
                return json(200, {
                    bots: [
                        { id: 'alma', slug: 'alma', enabled: true, isDefault: true },
                        { id: 'bot_r', slug: 'researcher', enabled: true },
                        { id: 'bot_d', slug: 'designer', enabled: true },
                        { id: 'bot_off', slug: 'offline', enabled: false },
                        { id: 'bot_x', slug: 'writer', enabled: true },
                        { id: 'bot_y', slug: 'bot_x', enabled: true },
                    ],
                });
            }
            if (req.method === 'POST' && req.url === '/api/cron/jobs') {
                const created = { id: 'job-12345678', ...body, enabled: true, runCount: 0, lastRunAt: null };
                if (body.payload?.botId === 'designer') created.payload = { ...body.payload, botId: 'bot_d' };
                jobs.push(created);
                return json(200, created);
            }
            if (req.method === 'PUT' && req.url?.startsWith('/api/cron/jobs/')) {
                const id = req.url.slice('/api/cron/jobs/'.length);
                const existing = jobs.find(j => j.id === id);
                if (!existing) return json(404, { error: 'Job not found' });
                if (rejectUpdate) return json(rejectUpdate.status, { error: rejectUpdate.error });
                const payload = { ...((existing.payload as Record<string, unknown>) || {}), ...(body.payload || {}) };
                if (body.payload?.botId !== undefined && !body.payload.deliveryPlatform) delete payload.deliveryPlatform;
                if (payload.threadId === null) delete payload.threadId;
                if (payload.reasoningEffort === null || payload.reasoningEffort === '') delete payload.reasoningEffort;
                const updated = { ...existing, ...body, payload };
                Object.assign(existing, updated);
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

describe('alma cron --bot', () => {
    const job = {
        id: 'job-12345678',
        name: 'Review',
        executionMode: 'main',
        payload: { botId: 'bot_r', agentTurn: 'Check', model: 'custom:model', threadId: 'private', deliveryPlatform: 'discord', deliverTo: '654' },
    };
    const run = (url: string, ...args: string[]) =>
        execFileAsync(process.execPath, [cliPath, 'cron', ...args], {
            env: { ...process.env, ALMA_API_URL: url, ALMA_BOT_ID: 'caller', ALMA_THREAD_ID: 'caller-thread' },
        });

    it('resolves a slug to the bot id, resets old delivery and can return to an isolated Alma chat', async () => {
        const srv = await mockCronServer([job]);
        try {
            const moved = await run(srv.url, 'update', 'job-1234', '--prompt', 'Review designs', '--bot', '@Designer');
            expect(moved.stdout).toContain('bot:bot_d mode:main');
            expect(srv.calls.at(-1)).toEqual({
                method: 'PUT',
                url: '/api/cron/jobs/job-12345678',
                body: {
                    executionMode: 'main',
                    payload: { botId: 'bot_d', agentTurn: 'Review designs', threadId: null, deliverTo: '' },
                },
            });
            expect((await run(srv.url, 'list')).stdout).toContain('bot:bot_d');
            await run(srv.url, 'edit', job.id, '--bot=alma', '--schedule', '2h');
            expect(srv.calls.at(-1)?.body).toEqual({
                schedule: '2h',
                executionMode: 'isolated',
                payload: { botId: '', threadId: null, deliverTo: '' },
            });
            const [saved] = JSON.parse((await run(srv.url, 'list', '--json')).stdout);
            expect(saved.payload.model).toBe('custom:model');
            expect(saved.payload.threadId).toBeUndefined();
            expect(saved.payload.deliveryPlatform).toBeUndefined();
            expect(saved.payload.agentTurn).toBe('Review designs');
        } finally {
            await srv.close();
        }
    });

    it('keeps a new explicit channel and never validates the previous one as the new destination', async () => {
        const srv = await mockCronServer([job]);
        try {
            await run(srv.url, 'update', job.id, '--bot', 'bot_d', '--delivery-platform', 'feishu', '--deliver-to', 'oc_new');
            expect(srv.calls.at(-1)?.body).toEqual({
                executionMode: 'isolated',
                payload: { botId: 'bot_d', threadId: null, deliveryPlatform: 'feishu', deliverTo: 'oc_new' },
            });
            expect(srv.calls.map(c => c.url)).toContain('/api/threads/oc_new');
            expect(srv.calls.map(c => c.url)).not.toContain('/api/threads/654');
            await run(srv.url, 'edit', job.id, '--bot', 'alma', '--deliver-to', '-123');
            expect(srv.calls.at(-1)?.body).toEqual({
                executionMode: 'isolated',
                payload: { botId: '', threadId: null, deliveryPlatform: 'telegram', deliverTo: '-123' },
            });
        } finally {
            await srv.close();
        }
    });

    it('preserves the owner and delivery on ordinary edits or a repeated selection, even inside another bot', async () => {
        const srv = await mockCronServer([job]);
        try {
            await run(srv.url, 'edit', job.id, '--prompt', 'Updated');
            expect(srv.calls.at(-1)?.body).toEqual({ payload: { agentTurn: 'Updated' } });
            expect(srv.calls.map(c => c.url)).not.toContain('/api/bots?all=1');
            await run(srv.url, 'update', job.id, '--bot', 'researcher', '--name', 'New name');
            expect(srv.calls.at(-1)?.body).toEqual({ name: 'New name' });
            await run(srv.url, 'edit', job.id, '--bot', 'bot_r');
            expect(srv.calls.filter(c => c.method === 'PUT')).toHaveLength(2);
        } finally {
            await srv.close();
        }
    });

    it('keeps the existing owner inference on add and respects an explicit Alma owner', async () => {
        const srv = await mockCronServer();
        try {
            await run(srv.url, 'add', 'Check', 'every', '1h', '--mode', 'main');
            expect(srv.calls.at(-1)?.body).toMatchObject({ payload: { botId: 'caller', threadId: 'caller-thread' } });
            await run(srv.url, 'add', 'Check', 'every', '1h', '--mode', 'main', '--bot', '@designer');
            expect(srv.calls.at(-1)?.body).toMatchObject({ payload: { botId: 'designer' } });
            expect(srv.calls.at(-1)?.body).not.toHaveProperty('payload.threadId');
            await run(srv.url, 'add', 'Check', 'every', '1h', '--bot', 'alma');
            expect(srv.calls.at(-1)?.body).toMatchObject({ payload: { botId: 'alma' }, executionMode: 'isolated' });
        } finally {
            await srv.close();
        }
    });

    it('returns the full saved job with --json on add, edit, update and an unchanged owner', async () => {
        const srv = await mockCronServer();
        try {
            const created = JSON.parse((await run(srv.url, 'add', 'Check', 'every', '1h', '--bot', 'designer', '--json')).stdout);
            expect(created).toMatchObject({ id: job.id, runCount: 0, enabled: true, lastRunAt: null, payload: { botId: 'bot_d' } });
            const moved = JSON.parse((await run(srv.url, 'edit', job.id, '--bot', 'researcher', '--json')).stdout);
            expect(moved).toMatchObject({ name: 'Check', id: job.id, executionMode: 'main', payload: { botId: 'bot_r' } });
            const same = await run(srv.url, 'update', 'job-1234', '--json', '--bot=researcher');
            expect(JSON.parse(same.stdout)).toEqual(moved);
            expect(srv.calls.filter(c => c.method === 'PUT')).toHaveLength(1);
            const personal = await run(srv.url, 'update', job.id, '--bot', 'alma', '--json', '--schedule', '2h');
            const [saved] = JSON.parse((await run(srv.url, 'list', '--json')).stdout);
            expect(saved).toMatchObject({ executionMode: 'isolated', schedule: '2h' });
            expect(JSON.parse(personal.stdout)).toEqual(saved);
        } finally {
            await srv.close();
        }
    });

    it('keeps --json separate from prompt text and works without a bot selector', async () => {
        const srv = await mockCronServer();
        try {
            const created = await run(srv.url, 'add', 'Check', 'every', '1h', '--json', '--prompt', 'Read --json output');
            expect(JSON.parse(created.stdout).payload).toMatchObject({ agentTurn: 'Read --json output', botId: 'caller' });
            const edit = await run(srv.url, 'edit', job.id, '--prompt', 'Explain --json');
            expect(edit.stdout).toContain('Job updated');
            const current = await run(srv.url, 'update', job.id, '--json');
            expect(JSON.parse(current.stdout).payload.agentTurn).toBe('Explain --json');
            expect(srv.calls.filter(c => c.method === 'PUT')).toHaveLength(1);
        } finally {
            await srv.close();
        }
    });

    it('rejects missing values next to --json before sending any request', async () => {
        const srv = await mockCronServer([job]);
        try {
            for (const args of [
                ['add', 'Check', 'every', '1h', '--bot', '--json'],
                ['add', 'Check', 'every', '1h', '--json', '--bot'],
                ['add', 'Check', 'every', '1h', '--prompt', '--json'],
                ['add', 'Check', 'every', '1h', '--json', 'false'],
                ['edit', job.id, '--prompt', 'New', '--bot', '--json'],
                ['update', job.id, '--bot', 'designer', '--name', '--json'],
                ['update', job.id, '--schedule', '--json'],
            ]) {
                await expect(run(srv.url, ...args)).rejects.toMatchObject({ code: 1, stdout: '' });
            }
            expect(srv.calls).toHaveLength(0);
        } finally {
            await srv.close();
        }
    });

    it('rejects incomplete, duplicate and conflicting bot options without writing the new prompt', async () => {
        const srv = await mockCronServer([job]);
        try {
            for (const args of [
                ['--bot'],
                ['--bot', '--name', 'New'],
                ['--bot='],
                ['--bot', '@'],
                ['--bot', 'null'],
                ['--bot', 'designer', '--bot', 'alma'],
                ['--name', '--bot', 'designer'],
                ['--bot', 'designer', '--name', '--schedule'],
                ['--bot', 'unknown'],
                ['--bot', 'bot_x'],
                ['--bot', 'offline'],
                ['--bot', 'designer', '--via-agent'],
                ['--bot', 'alma', '--via-agent'],
                ['--bot', 'designer', '--delivery-platform', 'discord'],
            ]) {
                await expect(run(srv.url, 'update', job.id, '--prompt', 'New', ...args)).rejects.toMatchObject({ code: 1 });
            }
            await expect(run(srv.url, 'add', 'Check', 'every', '1h', '--bot')).rejects.toMatchObject({ code: 1 });
            expect(srv.calls.every(c => c.method === 'GET')).toBe(true);
        } finally {
            await srv.close();
        }
    });

    it.each(['botCheckIn', 'personalCheckIn', 'viaAgent'])('keeps the owner fixed on %s jobs', async flag => {
        const srv = await mockCronServer([{ ...job, payload: { [flag]: true, botId: flag === 'botCheckIn' ? 'bot_r' : '' } }]);
        try {
            await expect(run(srv.url, 'edit', job.id, '--bot', 'designer', '--prompt', 'New')).rejects.toMatchObject({ code: 1 });
            expect(srv.calls.every(c => c.method === 'GET')).toBe(true);
        } finally {
            await srv.close();
        }
    });

    it.each([409, 503])('surfaces HTTP %i without retrying or dropping the owner', async status => {
        const srv = await mockCronServer([job], { status, error: status === 409 ? 'Wait for this run' : 'Bot routines require the Go scheduler' });
        try {
            await expect(run(srv.url, 'edit', job.id, '--bot', 'designer', '--prompt', 'New', '--json')).rejects.toMatchObject({
                code: 1,
                stdout: '',
                stderr: expect.stringContaining(`HTTP ${status}`),
            });
            expect(srv.calls.filter(c => c.method === 'PUT')).toHaveLength(1);
            expect(srv.calls.at(-1)?.body).toMatchObject({ payload: { botId: 'bot_d', agentTurn: 'New' } });
        } finally {
            await srv.close();
        }
    });

    it('documents --bot and --json on add, update and edit before talking to a server', async () => {
        const srv = await mockCronServer();
        try {
            for (const command of ['add', 'update', 'edit']) {
                const help = (await run(srv.url, command, '--help')).stdout;
                expect(help).toContain('--bot SLUG|alma');
                expect(help).toContain('[--json]');
            }
            expect(srv.calls).toHaveLength(0);
        } finally {
            await srv.close();
        }
    });
});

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
