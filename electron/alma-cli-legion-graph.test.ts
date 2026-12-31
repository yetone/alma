import { execFile } from 'node:child_process';
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest';

const cli = path.resolve('bin/alma');
const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'alma-legion-graph-')));
const graph = {
    nodes: [
        { id: 'api', unitId: 'u_b', title: 'API', task: '修复登录', deliverable: '测试报告', agent: 'codex', swarm: true, x: 1, y: 2 },
        { id: '审核', unitId: 'u_c', title: 'Audit' },
    ],
    edges: [{ from: 'api', to: '审核' }],
};
const saved = { squad: 'sq_1', formation: 'graph', updatedAt: 123, valid: true, graph, levels: [['api'], ['审核']] };
const result = { summary: '登录已修复', tests: ['expired token', 'retry'] };
const run = {
    op: 'op_1',
    graph: {
        nodes: [
            { ...graph.nodes[0], callsign: 'bravo', state: 'approved', attempt: 2, result },
            { ...graph.nodes[1], callsign: 'charlie', state: 'ready', attempt: 0 },
        ],
        edges: graph.edges,
    },
    phase: 'battle',
    state: 'active',
    complete: false,
    paused: false,
    ready: ['审核'],
};

const requests: unknown[] = [];
const replies: { body: unknown; status: number }[] = [];
function reply(body: unknown, status = 200) {
    replies.push({ body, status });
}
const server = createServer(async (req, res) => {
    let raw = '';
    for await (const chunk of req) raw += chunk;
    const url = new URL(req.url!, 'http://localhost');
    requests.push([req.method, url.pathname, raw ? JSON.parse(raw) : Object.fromEntries(url.searchParams)]);
    const next = replies.shift() ?? { status: 500, body: { error: 'unexpected request' } };
    res.writeHead(next.status, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(next.body));
});

beforeAll(() => new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve)));
beforeEach(() => {
    requests.length = replies.length = 0;
});
afterAll(async () => {
    await new Promise<void>(resolve => server.close(() => resolve()));
    rmSync(cwd, { recursive: true, force: true });
});

function legion(args: string[], env: Record<string, string> = {}, stdin = '') {
    const { port } = server.address() as { port: number };
    const p = promisify(execFile)(process.execPath, [cli, 'legion', ...args], {
        cwd,
        env: {
            ...process.env,
            ALMA_API_URL: `http://127.0.0.1:${port}`,
            ALMA_TURN_FILE: '',
            ALMA_THREAD_ID: '',
            HERDR_PANE_ID: '',
            HC_TERMINAL_ID: '',
            ...env,
        },
    });
    p.child.stdin?.end(stdin);
    return p;
}

describe('alma legion graph', () => {
    it('offers graph help even on a destructive subcommand without sending it', async () => {
        expect((await legion(['help'])).stdout).toContain('graph show');
        const { stdout } = await legion(['graph', 'rework', 'api', '--why', 'tests', '--op', 'op_1', '--help']);
        expect(stdout).toContain('Usage: alma legion graph');
        expect(stdout).toContain('--attempt');
        expect(requests).toEqual([]);
    });

    it('round-trips the saved graph and its version, resolving the project if --squad is omitted', async () => {
        reply(saved);
        const shown = await legion(['graph', 'show', '--squad', '研发 & QA', '--json']);
        expect(JSON.parse(shown.stdout)).toEqual(saved);
        writeFileSync(path.join(cwd, '图 1.json'), '\uFEFF' + shown.stdout);
        reply({ id: 'sq_1' });
        reply(saved);
        const set = await legion(['graph', 'set', '--file', '图 1.json']);
        expect(set.stdout).toContain('Graph saved and selected');
        expect(set.stdout).toContain('← api');
        expect(requests).toEqual([
            ['GET', '/api/legion/graph', { squad: '研发 & QA' }],
            ['GET', '/api/legion/squad', { cwd }],
            ['POST', '/api/legion/graph/set', { squad: 'sq_1', graph, updatedAt: 123 }],
        ]);
    });

    it('validates a draft from stdin or the saved formation without a write', async () => {
        reply(saved);
        const draft = await legion(['graph', 'validate', '--file', '-', '--squad', 'sq_1'], {}, '\uFEFF' + JSON.stringify(graph));
        expect(draft.stdout).toContain('api → 审核');
        reply(saved);
        await legion(['graph', 'validate', '--squad', 'sq_1']);
        expect(requests).toEqual([
            ['POST', '/api/legion/graph/validate', { squad: 'sq_1', graph }],
            ['POST', '/api/legion/graph/validate', { squad: 'sq_1' }],
        ]);
    });

    it('can inspect a saved graph after a unit has left and explains how to create a missing graph', async () => {
        reply({ ...saved, valid: false, problem: 'missing unit', levels: [] });
        expect((await legion(['graph', 'show', '--squad', 'sq_1'])).stdout).toContain('missing unit');
        reply({ ...saved, valid: false, graph: null, levels: [] });
        expect((await legion(['graph', 'show', '--squad', 'sq_1'])).stdout).toContain('graph set --file');
    });

    it('keeps a saved graph when changing formations and checks it before selecting it again', async () => {
        reply({ id: 'sq_1', name: 'web', formation: 'relay' });
        expect((await legion(['formation', 'relay', '--squad', 'sq_1'])).stdout).toContain('formation: relay');
        reply(saved);
        reply({ id: 'sq_1', name: 'web', formation: 'graph' });
        await legion(['formation', 'graph', '--squad', 'sq_1']);
        expect(requests).toEqual([
            ['POST', '/api/legion/squad/update', { squad: 'sq_1', formation: 'relay' }],
            ['POST', '/api/legion/graph/validate', { squad: 'sq_1' }],
            ['POST', '/api/legion/squad/update', { squad: 'sq_1', formation: 'graph' }],
        ]);
    });

    it('reads results in the caller’s operation and shows only eligible nodes for ready', async () => {
        reply(run);
        const status = await legion(['graph', 'status'], { ALMA_THREAD_ID: 't1', HERDR_PANE_ID: 'p2' });
        expect(status.stdout).toContain('登录已修复');
        expect(status.stdout).toContain('attempt 2');
        reply(run);
        const ready = await legion(['graph', 'ready', '--op', 'op_1'], { HERDR_PANE_ID: 'p2' });
        expect(ready.stdout).toContain('审核');
        expect(ready.stdout).not.toContain('登录已修复');
        expect(requests).toEqual([
            ['GET', '/api/legion/graph/status', { ref: 'alma:t1' }],
            ['GET', '/api/legion/graph/ready', { op: 'op_1' }],
        ]);
    });

    it('explains why an approved member cannot take another assignment yet', async () => {
        const first = { ...run.graph.nodes[0], finishing: true };
        const next = { ...run.graph.nodes[1], unitId: first.unitId, callsign: first.callsign, state: 'blocked' };
        reply({ ...run, graph: { ...run.graph, nodes: [first, next] }, ready: [] });
        const { stdout } = await legion(['graph', 'status', '--op', run.op]);
        expect(stdout).toContain('api  approved');
        expect(stdout).toContain('finish the current turn');
        expect(stdout).toContain('审核  blocked');
    });

    it('preserves the member identity even with --op, plus the attempt, typed result and reason', async () => {
        reply(run);
        const args = ['graph', 'submit', 'api', '--file', '-', '--attempt', '2', '--op', 'op_1', '--json'];
        const submitted = await legion(args, { HC_TERMINAL_ID: 't7' }, JSON.stringify(result));
        expect(JSON.parse(submitted.stdout)).toEqual(run);
        reply(run);
        await legion(['graph', 'approve', 'api', '--attempt', '2'], { HERDR_PANE_ID: 'p2' });
        reply(run);
        await legion(['graph', 'rework', 'api', '--op', 'op_1', '--why', '缺少异常测试']);
        expect(requests).toEqual([
            ['POST', '/api/legion/graph/submit', { node: 'api', op: 'op_1', ref: 'herdr:hc:t7', attempt: 2, result }],
            ['POST', '/api/legion/graph/approve', { node: 'api', ref: 'herdr:p2', lead: 'herdr:p2', attempt: 2 }],
            ['POST', '/api/legion/graph/rework', { node: 'api', op: 'op_1', why: '缺少异常测试' }],
        ]);
    });

    it('reads a JSON result from disk in a member conversation and sends the exact node ID', async () => {
        writeFileSync(path.join(cwd, 'result.json'), JSON.stringify(result));
        reply(run);
        await legion(['graph', 'submit', '审核', '--file', 'result.json'], { ALMA_THREAD_ID: 'member' });
        expect(requests).toEqual([['POST', '/api/legion/graph/submit', { node: '审核', lead: 'alma:member', ref: 'alma:member', result }]]);
    });

    it('refuses an empty handoff even when it parses as JSON', async () => {
        await expect(legion(['graph', 'submit', 'api', '--file', '-', '--op', 'op_1'], {}, '{}')).rejects.toMatchObject({
            code: 1,
            stderr: expect.stringContaining('nonempty result'),
        });
        expect(requests).toEqual([]);
    });

    it('returns a usable deployment ID and never follows a graph deployment with round or spawn calls', async () => {
        const deployment = { op: { id: 'op_1', graph: run.graph }, lead: 'alma:lead', brief: 'Graph orders' };
        reply(deployment);
        expect(JSON.parse((await legion(['deploy', '--new', '--squad', 'web', '登录', '--json'])).stdout)).toEqual(deployment);
        reply(deployment);
        const go = await legion(['go', '--task', '登录', '--squad', 'web'], { ALMA_THREAD_ID: 't1' });
        expect(go.stdout).toContain('Graph orders');
        expect(requests).toEqual([
            ['POST', '/api/legion/deploy', { squad: 'web', cwd, task: '登录' }],
            ['POST', '/api/legion/deploy', { squad: 'web', cwd, task: '登录', lead: 'alma:t1', self: true }],
        ]);
    });

    it('keeps the original go command for squads using rounds', async () => {
        reply({ op: { id: 'op_2' }, lead: 'alma:t1', brief: 'Relay orders' });
        reply({ round: 1, title: 'Build', tasks: [{ callsign: 'bravo', what: 'Fix login' }] });
        reply({ n: 1, ref: 'herdr:p1' });
        reply({ op: { id: 'op_2', round: 1, rounds: [{ title: 'Build' }] }, squad: { name: 'web' } });
        const { stdout } = await legion(['go', '--task', 'Login'], { ALMA_THREAD_ID: 't1' });
        expect(stdout).toContain('round 1/1');
        expect(stdout).not.toContain('graph status');
        expect(requests).toEqual([
            ['POST', '/api/legion/deploy', { cwd, task: 'Login', lead: 'alma:t1', self: true }],
            ['POST', '/api/legion/round', { op: 'op_2' }],
            ['POST', '/api/legion/spawn', { op: 'op_2', callsign: 'bravo', text: 'Fix login' }],
            ['GET', '/api/legion/op', { op: 'op_2' }],
        ]);
    });

    it('preserves Legion conflict exit codes and server validation details', async () => {
        reply({ error: 'attempt changed' }, 409);
        await expect(legion(['graph', 'approve', 'api', '--op', 'op_1'])).rejects.toMatchObject({
            code: 3,
            stderr: expect.stringContaining('attempt changed'),
        });
        reply({ error: 'graph dependencies form a cycle' }, 400);
        await expect(legion(['graph', 'validate', '--squad', 'web'])).rejects.toMatchObject({ code: 1, stderr: expect.stringContaining('cycle') });
    });

    it('keeps a member’s identity on commander actions that name the operation', async () => {
        const self = { HERDR_PANE_ID: 'p2' };
        for (const args of [['pause'], ['stop'], ['ask', 'me', 'Ready?'], ['debrief', '--end', 'Cancel']]) {
            reply({ error: 'graph members cannot command an operation' }, 403);
            await expect(legion([...args, '--op', 'op_1'], self)).rejects.toMatchObject({ code: 1, stderr: expect.stringContaining('graph members') });
        }
        expect(requests).toEqual([
            ['POST', '/api/legion/pause', { op: 'op_1', ref: 'herdr:p2', self: 'herdr:p2', paused: true }],
            ['POST', '/api/legion/stop', { op: 'op_1', ref: 'herdr:p2', self: 'herdr:p2' }],
            ['POST', '/api/legion/ask', { op: 'op_1', ref: 'herdr:p2', callsign: 'me', text: 'Ready?', options: [] }],
            ['POST', '/api/legion/debrief', { op: 'op_1', lead: 'herdr:p2', end: 'Cancel', rework: [], signoff: false }],
        ]);
        reply({ ask: 'question' });
        await legion(['ask', '--op', 'op_1', 'me', 'Ready?'], { ALMA_THREAD_ID: 'lead' });
        expect(requests.at(-1)).toEqual(['POST', '/api/legion/ask', { op: 'op_1', ref: 'alma:lead', callsign: 'me', text: 'Ready?', options: [] }]);
    });

    it('reports a retrospective without counting it as graph rework', async () => {
        const args = ['lesson', 'bravo', 'Check expired sessions', '--op', 'op_1'];
        reply({ op: { id: 'op_1', state: 'won', graph: run.graph, reworks: {} } });
        const recorded = await legion(args);
        expect(recorded.stdout.trim()).toBe('Recorded a lesson for Bravo.');
        expect(requests).toEqual([['POST', '/api/legion/lesson', { callsign: 'bravo', op: 'op_1', text: 'Check expired sessions' }]]);
        reply({ op: { id: 'op_1', state: 'active', reworks: { bravo: 2 } } });
        expect((await legion(args)).stdout).toContain('sent back 2 time(s)');
    });

    it('never falls back to the current project or operation on an incomplete target', async () => {
        for (const args of [
            ['deploy', '--new', 'Login', '--squad'],
            ['deploy', '--squad', '--new', 'Login', 'flow'],
            ['deploy', '--squad=web', 'Login'],
            ['deploy', '--squad', 'web', '--squad', 'api', 'Login'],
            ['orders', '--squad', ' ', '--budget', '10'],
            ['debrief', '--end', 'Cancel', '--op'],
            ['debrief', '--end', '--op', 'op_1'],
            ['debrief', '--end', 'Cancel', '--op=op_1'],
            ['stop', '--op', 'op_1', '--op', 'op_2'],
            ['resume', '--op', '--json'],
        ]) {
            await expect(legion(args, { ALMA_THREAD_ID: 'commander' })).rejects.toMatchObject({ code: 1, stderr: expect.stringMatching(/--op|--squad/) });
        }
        expect(requests).toEqual([]);
    });

    it.each([
        ['status', '--op'],
        ['rework api --op op_1', '--why'],
        ['approve api --op op_1 --attempt 0', '--attempt'],
        ['approve api --op', '--op'],
        ['approve --op op_1', 'node ID'],
        ['approve api --op op_1 --op op_2', '--op'],
        ['submit api --op op_1 --file -', 'invalid JSON'],
        ['set --squad web', '--file'],
        ['set --squad --file -', '--squad'],
        ['validate --squd web', '--squd'],
    ])('rejects “graph %s” before any request', async (words, error) => {
        await expect(legion(['graph', ...words.split(' ')], {}, '{')).rejects.toMatchObject({ code: 1, stderr: expect.stringContaining(error) });
        expect(requests).toEqual([]);
    });
});
