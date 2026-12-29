import { execFile } from 'node:child_process';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import path from 'node:path';
import { promisify } from 'node:util';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve(process.cwd(), 'bin/alma');

let server: Server;
let apiUrl = '';
let settings: Record<string, unknown> = {};
let writes: Record<string, unknown>[] = [];

beforeAll(async () => {
    server = createServer((req, res) => {
        let body = '';
        req.on('data', chunk => (body += chunk));
        req.on('end', () => {
            if (req.method === 'GET' && req.url === '/api/settings') {
                res.writeHead(200, { 'Content-Type': 'application/json' });
                res.end(JSON.stringify(settings));
                return;
            }
            if (req.method === 'PUT' && req.url === '/api/settings') {
                settings = JSON.parse(body);
                writes.push(settings);
                res.writeHead(200, { 'Content-Type': 'application/json' });
                res.end(JSON.stringify(settings));
                return;
            }
            res.writeHead(404, { 'Content-Type': 'application/json' });
            res.end('{}');
        });
    });
    await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
    apiUrl = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});

afterAll(async () => {
    await new Promise<void>(resolve => server.close(() => resolve()));
});

async function run(...args: string[]) {
    try {
        const { stdout, stderr } = await execFileAsync(process.execPath, [cliPath, 'skill', 'agents', ...args], {
            env: { ...process.env, ALMA_API_URL: apiUrl },
        });
        return { code: 0, stdout, stderr };
    } catch (err) {
        const e = err as { code?: number | string; stdout?: string; stderr?: string };
        return { code: e.code ?? -1, stdout: e.stdout ?? '', stderr: e.stderr ?? '' };
    }
}

describe('alma skill agents', () => {
    it('lists and changes the per-skill coding-agent sync setting', async () => {
        settings = { general: { installAgentSkills: true, agentSkillsOff: ['alma-legion'] } };
        writes = [];

        const listed = await run();
        expect(listed.code, listed.stderr).toBe(0);
        expect(listed.stdout).toContain('Coding-agent skill sync: on');
        expect(listed.stdout).toContain('alma-swarm  on');
        expect(listed.stdout).toContain('alma-legion  off');

        const off = await run('alma-swarm', 'off');
        expect(off.code, off.stderr).toBe(0);
        expect(off.stdout).toContain('alma-swarm coding-agent sync: off');
        expect((writes.at(-1) as { general?: { agentSkillsOff?: string[] } }).general?.agentSkillsOff).toEqual(['alma-legion', 'alma-swarm']);

        const on = await run('alma-legion', 'on');
        expect(on.code, on.stderr).toBe(0);
        expect((writes.at(-1) as { general?: { agentSkillsOff?: string[] } }).general?.agentSkillsOff).toEqual(['alma-swarm']);
    });

    it('rejects an unknown managed skill without writing settings', async () => {
        settings = { general: {} };
        writes = [];
        const bad = await run('not-a-skill', 'off');
        expect(bad.code).not.toBe(0);
        expect(bad.stderr).toContain('Usage: alma skill agents');
        expect(writes).toHaveLength(0);
    });
});
