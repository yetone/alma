/**
 * `alma board show b_0s7wqr --json` looked up a board named "b_0s7wqr --json",
 * and `alma board show c_fa1gcb` (a card id) only said "no board"
 * (Discord: pseudoyu). --json now prints the server's answer, any other option
 * is an error, and a card id given to show shows that card.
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

const board = { id: 'b_0s7wqr', name: 'Alma', counts: { todo: 1, doing: 0, review: 0, done: 0, needsYou: 0 }, workspace: 'alma', parallel: 0 };
const card = { id: 'c_fa1gcb', boardId: board.id, title: 'Fix it', column: 'todo', history: [] };

const synced = { ...board, issues: { provider: 'github', host: 'github.com', repo: 'acme/app', label: 'alma' } };
const project = {
    id: 'b_proj01',
    name: 'Ship',
    counts: board.counts,
    cwd: '/src/app',
    parallel: 0,
    projectSync: { provider: 'github', host: 'github.com', owner: 'acme', number: 5, title: 'Roadmap' },
};
const unscoped = { ...project, projectSyncError: '`gh` may not use GitHub Projects yet: run `gh auth refresh -s project`' };
const linked = {
    ...card,
    issue: { provider: 'github', host: 'github.com', repo: 'acme/app', number: 9, url: 'https://github.com/acme/app/issues/9', sig: 's' },
};

/** A server with one board and one card; records the paths asked for, and the bodies sent. */
async function fakeAlma(reply?: Record<string, unknown> | ((path: string) => Record<string, unknown>)) {
    const paths: string[] = [];
    const bodies: Record<string, unknown>[] = [];
    const methods: string[] = [];
    server = createServer(async (req, res) => {
        const p = decodeURIComponent(new URL(req.url ?? '/', 'http://x').pathname);
        paths.push(p);
        methods.push(req.method ?? '');
        let raw = '';
        for await (const chunk of req) raw += chunk;
        if (raw) bodies.push(JSON.parse(raw));
        res.setHeader('Content-Type', 'application/json');
        if (reply) return res.end(JSON.stringify(typeof reply === 'function' ? reply(p) : reply));
        if (p === `/api/boards/${project.id}`) return res.end(JSON.stringify(req.method === 'PATCH' ? { board: project } : { board: project, cards: [] }));
        if (p === `/api/boards/${project.id}/project/sync`) return res.end(JSON.stringify({ board: unscoped }));
        if (p === `/api/boards/${project.id}/projects`)
            return res.end(JSON.stringify({ projects: [{ owner: 'acme', number: 5, title: 'Roadmap', url: 'https://github.com/orgs/acme/projects/5' }] }));
        if (p === `/api/boards/cards/${card.id}/item`) return res.end(JSON.stringify({ card: { ...card, item: { id: 'PVTI_1', status: 'Todo' } } }));
        if (p === `/api/boards/${board.id}/issues/sync`) return res.end(JSON.stringify({ board: synced }));
        if (p === `/api/boards/cards/${card.id}/issue`) return res.end(JSON.stringify({ card: linked }));
        if (req.method === 'PATCH' && p === `/api/boards/${board.id}`) return res.end(JSON.stringify({ board: synced }));
        if (p === '/api/boards') return res.end(JSON.stringify({ boards: [board] }));
        if (p === `/api/boards/${board.id}` || p === '/api/boards/Alma') return res.end(JSON.stringify({ board, cards: [card] }));
        if (p === `/api/boards/cards/${card.id}`) return res.end(JSON.stringify({ card, board }));
        if (p === '/api/boards/overview')
            return res.end(
                JSON.stringify({ boards: [board], activeCards: [], needsYouCards: [], runs: [], counts: { doing: 0, needsYou: 0, review: 0, activeRuns: 1 } })
            );
        if (p === `/api/boards/${board.id}/runs`)
            return res.end(
                JSON.stringify({
                    boardId: board.id,
                    activeRuns: 1,
                    totalAttempts: 3,
                    totalKept: 1,
                    runs: [{ runId: 'run_1', cardId: card.id, cardTitle: card.title, status: 'running', keptCount: 1, totalAttempts: 3, undoneCount: 2 }],
                })
            );
        if (p === `/api/boards/cards/${card.id}/run/start`) return res.end(JSON.stringify({ run: { id: 'run_1', tracks: [{ id: 't1' }] } }));
        if (p === `/api/boards/cards/${card.id}/run`) return res.end(JSON.stringify({ card }));
        if (p === `/api/boards/cards/${card.id}/run/check`)
            return res.end(JSON.stringify({ attempt: { id: 'att_0001', seq: 1, status: 'kept', reason: 'All tests passed' } }));
        if (p === `/api/boards/cards/${card.id}/run/queue`)
            return res.end(JSON.stringify({ run: { id: 'run_1', nextQueue: [{ id: 'q_1', text: 'Try caching' }] } }));
        if (p === `/api/boards/cards/${card.id}/run/land`)
            return res.end(JSON.stringify({ ok: true, branch: 'alma/c_fa1gcb-t1', strategy: 'merge', result: 'abc1234' }));
        res.statusCode = 404;
        res.end(JSON.stringify({ error: { code: 'not_found', message: `no board "${p.split('/').pop()}"` } }));
    });
    await new Promise<void>(resolve => server!.listen(0, '127.0.0.1', resolve));
    const a = server.address();
    if (!a || typeof a === 'string') throw new Error('no port');
    return { url: `http://127.0.0.1:${a.port}`, paths, bodies, methods };
}

async function run(url: string, ...args: string[]) {
    return runAs(url, {}, ...args);
}

async function runAs(url: string, context: Record<string, string>, ...args: string[]) {
    const env: NodeJS.ProcessEnv = { ...process.env, ALMA_API_URL: url };
    for (const key of ['HERDR_PANE_ID', 'HC_TERMINAL_ID', 'ALMA_THREAD_ID', 'ALMA_ROOM_ID', 'ALMA_TURN_FILE']) delete env[key];
    Object.assign(env, context);
    try {
        const { stdout, stderr } = await execFileAsync(process.execPath, [cliPath, 'board', ...args], { env });
        return { code: 0, stdout, stderr };
    } catch (err) {
        const e = err as { code?: number; stderr?: string; stdout?: string };
        return { code: e.code ?? 1, stdout: e.stdout ?? '', stderr: e.stderr ?? '' };
    }
}

describe('alma board options', () => {
    it('show --json prints the board and its cards as JSON', async () => {
        const alma = await fakeAlma();
        const r = await run(alma.url, 'show', board.id, '--json');
        expect(r.code).toBe(0);
        expect(JSON.parse(r.stdout)).toEqual({ board, cards: [card] });
        expect(alma.paths).not.toContain(`/api/boards/${board.id} --json`);
    });

    it('list and card take --json too', async () => {
        const alma = await fakeAlma();
        expect(JSON.parse((await run(alma.url, '--json')).stdout)).toEqual({ boards: [board] });
        expect(JSON.parse((await run(alma.url, 'ls', '--json')).stdout)).toEqual({ boards: [board] });
        expect(JSON.parse((await run(alma.url, 'card', card.id, '--json')).stdout)).toEqual({ card, board });
    });

    it('an unknown option is an error, not part of the board name', async () => {
        const alma = await fakeAlma();
        const r = await run(alma.url, 'show', board.id, '--jsno');
        expect(r.code).not.toBe(0);
        expect(r.stderr).toContain('unknown option --jsno');
        expect(alma.paths).toEqual([]);
    });

    it('show with a card id shows that card', async () => {
        const alma = await fakeAlma();
        const r = await run(alma.url, 'show', card.id);
        expect(r.code).toBe(0);
        expect(r.stdout).toContain(`Card:  ${card.id} "Fix it"`);
        expect(alma.paths).toContain(`/api/boards/cards/${card.id}`);
    });

    it('a board name still works', async () => {
        const alma = await fakeAlma();
        const r = await run(alma.url, 'show', 'Alma');
        expect(r.code).toBe(0);
        expect(r.stdout).toContain('b_0s7wqr  "Alma"');
    });
});

describe('alma board executors', () => {
    const squad = {
        ...card,
        title: '重构登录系统',
        executor: { kind: 'squad', id: 'sq_1', name: '研发' },
        execution: { kind: 'squad', operationId: 'op_1', threadId: 'lead_1', status: 'review', result: 'All checks passed' },
        column: 'review',
    };

    it('keeps the board setting and the card executor separate', async () => {
        const alma = await fakeAlma({ board, card: squad });
        expect(JSON.parse((await run(alma.url, 'new', 'Alma', '--squad', 'sq_1', '--agent', 'pi', '--json')).stdout)).toEqual({ board });
        expect(JSON.parse((await run(alma.url, 'set', board.id, '--squad', 'sq_2', '--json')).stdout)).toEqual({ board });
        const result = await run(alma.url, 'add', board.id, squad.title, '--squad', 'sq_1', '--run', '--json');
        expect(JSON.parse(result.stdout).card).toEqual(squad);
        expect(alma.bodies).toEqual([
            { name: 'Alma', squadId: 'sq_1', agent: 'pi' },
            { squadId: 'sq_2' },
            { title: squad.title, executor: { kind: 'squad', id: 'sq_1' }, column: 'doing' },
        ]);
        expect(alma.methods).toEqual(['POST', 'PATCH', 'POST']);
        expect(alma.paths).toEqual(['/api/boards', `/api/boards/${board.id}`, `/api/boards/${board.id}/cards/dispatch`]);
    });

    it('holds bot work, changes executor, and can restore a coding agent', async () => {
        const alma = await fakeAlma({ card });
        const body = 'Investigate competitors\nInclude prices.';
        await runAs(alma.url, { ALMA_THREAD_ID: 'main' }, 'add', board.id, 'Research', '--bot', 'researcher', '--hold', '--body', body);
        await run(alma.url, 'edit', card.id, '--room', 'room_1', '--hold', 'off');
        await run(alma.url, 'edit', card.id, '--agent', 'pi', '--cwd', '/tmp/my app', '--model', 'm');
        expect(alma.bodies).toEqual([
            { title: 'Research', body, thread_id: 'main', executor: { kind: 'bot', id: 'researcher' }, column: 'todo', hold: true },
            { executor: { kind: 'room', id: 'room_1' }, hold: false },
            { executor: { kind: 'agent' }, agent: 'pi', cwd: '/tmp/my app', model: 'm' },
        ]);
        expect(alma.methods).toEqual(['POST', 'PATCH', 'PATCH']);
        expect(alma.paths.slice(1)).toEqual([`/api/boards/cards/${card.id}/dispatch`, `/api/boards/cards/${card.id}`]);
    });

    it('keeps the executor after a bare --hold and sends an explicit off as a boolean', async () => {
        const alma = await fakeAlma({ card });
        expect((await run(alma.url, 'add', board.id, 'Plan', '--hold', '--squad', 's')).code).toBe(0);
        expect((await run(alma.url, 'edit', '--hold', 'NO', card.id)).code).toBe(0);
        expect(alma.bodies).toEqual([
            { title: 'Plan', executor: { kind: 'squad', id: 's' }, column: 'todo', hold: true },
            { hold: false },
        ]);
    });

    it('keeps legacy coding agent requests and parses bare Autopilot switches without eating the next flag', async () => {
        const alma = await fakeAlma({ card });
        await run(alma.url, 'add', board.id, 'Fix it', '--agent', 'pi', '--model', 'm', '--autopilot', '--keep-or-revert', '--tracks', '2', '--run');
        await run(alma.url, 'add', board.id, 'Default');
        await run(alma.url, 'edit', card.id, '--autopilot', 'off');
        expect(alma.bodies).toEqual([
            {
                title: 'Fix it',
                agent: 'pi',
                model: 'm',
                column: 'doing',
                autopilot: { enabled: true, keepOrRevert: true, tracks: [{ id: 't1' }, { id: 't2' }] },
            },
            { title: 'Default', column: 'todo' },
            { autopilot: { enabled: false } },
        ]);
        expect(alma.paths).toEqual([`/api/boards/${board.id}/cards`, `/api/boards/${board.id}/cards`, `/api/boards/cards/${card.id}`]);
    });

    it('links exactly one native reference and starts nothing on an auto-run board', async () => {
        const alma = await fakeAlma({ card: squad });
        const refs = { operation: 'operationId', 'bot-run': 'runId', thread: 'threadId', room: 'roomId', goal: 'goalId', task: 'taskId', pane: 'paneId' };
        for (const [option, key] of Object.entries(refs)) {
            const r = await run(alma.url, 'link', card.id, '--' + option, 'native-id', '--json');
            expect(JSON.parse(r.stdout)).toEqual({ card: squad });
            expect(alma.bodies.at(-1)).toEqual({ [key]: 'native-id' });
        }
        expect(alma.paths).toEqual(Array(Object.keys(refs).length).fill(`/api/boards/cards/${card.id}/link`));
        await run(alma.url, 'link', card.id, '--operation', 'op_1', '--title', 'Updated', '--body', 'Include tests');
        expect(alma.bodies.at(-1)).toEqual({ operationId: 'op_1', title: 'Updated', body: 'Include tests' });
        await run(alma.url, 'link', card.id, '--pane', 'herdr:w1:p1');
        await run(alma.url, 'link', card.id, '--thread', 'alma:native-chat');
        expect(alma.bodies.slice(-2)).toEqual([{ paneId: 'w1:p1' }, { threadId: 'native-chat' }]);
        await run(alma.url, 'add', board.id, '--operation', 'op_1');
        await run(alma.url, 'add', board.id, 'Discussion', '--room-thread', 'room_1');
        expect(alma.bodies.slice(-2)).toEqual([{ link: { operationId: 'op_1' } }, { title: 'Discussion', link: { roomId: 'room_1' } }]);
        expect(alma.paths.slice(-2)).toEqual(Array(2).fill(`/api/boards/${board.id}/cards/dispatch`));
        expect(alma.methods.every(m => m === 'POST')).toBe(true);
    });

    it('fails closed on older servers that have no executor route', async () => {
        const alma = await fakeAlma();
        const r = await run(alma.url, 'add', board.id, 'Discuss', '--room', 'room_1');
        expect(r.code).not.toBe(0);
        expect(alma.bodies).toEqual([{ title: 'Discuss', column: 'todo', executor: { kind: 'room', id: 'room_1' } }]);
        expect(alma.paths).toEqual([`/api/boards/${board.id}/cards/dispatch`]);
    });

    it('rejects missing, duplicate, conflicting and unknown flags before uploading or starting anything', async () => {
        const alma = await fakeAlma();
        for (const args of [
            ['add', board.id, 'A', '--agent', 'pi', '--bot', 'x'],
            ['add', board.id, 'A', '--bot', 'x', '--bot', 'y'],
            ['add', board.id, 'A', '--bot'],
            ['add', board.id, 'A', '--body', '--bot=researcher'],
            ['add', board.id, 'A', '--squad', '  '],
            ['add', board.id, 'A', '--bot', 'x', '--autopilot', '--attach', 'package.json'],
            ['add', board.id, 'A', '--autopilot', '--room', 'r'],
            ['add', board.id, 'A', '--operation', 'op', '--autopilot'],
            ['add', board.id, 'A', '--room', 'r', '--cwd', '/tmp'],
            ['add', board.id, 'A', '--squad', 's', '--model', 'm'],
            ['add', board.id, 'A', '--sqaud', 's'],
            ['add', board.id, 'A', '--run', '--hold'],
            ['add', board.id, 'A', '--run', '--hold', 'off'],
            ['add', board.id, 'A', '--run', '--operation', 'op'],
            ['add', board.id, 'A', '--agent', 'pi', '--operation', 'op'],
            ['edit', card.id, '--squad', 's', '--room', 'r'],
            ['link', card.id, '--operation', 'op', '--goal', 'g'],
            ['link', card.id, '--operation'],
            ['link', card.id],
            ['run', card.id, '--squad', 's'],
        ]) {
            const r = await run(alma.url, ...args);
            expect(r.code, args.join(' ')).not.toBe(0);
            expect(r.stderr).toMatch(/Error:|Usage:/);
        }
        expect(alma.paths).toEqual([]);
    });

    it('shows native progress and results, and resolves a linked pane or thread when the id is omitted', async () => {
        const alma = await fakeAlma({ card: squad, board, cards: [squad] });
        const text = await run(alma.url, 'card', card.id);
        expect(text.stdout).toContain('Legion 研发 (sq_1)');
        expect(text.stdout).toContain('operation op_1');
        expect(text.stdout).toContain('All checks passed');
        expect(text.stdout).not.toContain('Chat:  not started');
        const show = await run(alma.url, 'show', board.id);
        expect(show.stdout).toContain('operation op_1');
        const t = await runAs(alma.url, { ALMA_THREAD_ID: 'lead_1' }, 'card', '--json');
        expect(JSON.parse(t.stdout)).toEqual({ card: squad, board });
        await runAs(alma.url, { HERDR_PANE_ID: 'w1:p1', ALMA_THREAD_ID: 'other' }, 'card', '--json');
        expect(alma.paths.slice(-2)).toEqual(['/api/boards/by-thread/lead_1', '/api/boards/by-pane/w1:p1']);
    });

    it('prompts to select a local executor on imported cards', async () => {
        const alma = await fakeAlma({ card: { ...card, executor: { kind: 'bot' }, hold: true } });
        const text = (await run(alma.url, 'card', card.id)).stdout;
        expect(text).toContain('Bot · choose on this computer');
        expect(text).toContain('alma board edit');
        expect(text).not.toContain('alma board run');
        expect(text).not.toContain('undefined');
    });

    it('looks up the worker before its room and includes both conversation ids', async () => {
        const executor = { kind: 'room', id: 'room_1' };
        const execution = { ...executor, taskId: 'task_1', threadId: 'room_1', runThreadId: 'worker_1', status: 'running' };
        const reply = { card: { ...card, column: 'doing', executor, execution } };
        const alma = await fakeAlma(p => (p.endsWith('/other_worker') ? { card: null, board: null } : reply));
        const text = (await runAs(alma.url, { ALMA_THREAD_ID: 'worker_1', ALMA_ROOM_ID: 'room_1' }, 'card')).stdout;
        expect(text).toContain('thread room_1');
        expect(text).toContain('worker thread worker_1');
        expect(alma.paths).toEqual(['/api/boards/by-thread/worker_1']);
        const r = await runAs(alma.url, { ALMA_THREAD_ID: 'other_worker', ALMA_ROOM_ID: 'room_1' }, 'card', '--json');
        expect(JSON.parse(r.stdout).card).toEqual(reply.card);
        expect(alma.paths.slice(-2)).toEqual(['/api/boards/by-thread/other_worker', '/api/boards/by-thread/room_1']);
    });

    it('waits for linked room tasks without suggesting a second start', async () => {
        const executor = { kind: 'room', id: 'room_1' };
        const alma = await fakeAlma({ card: { ...card, executor, execution: { ...executor, taskId: 'task_1', status: 'todo' } } });
        const text = (await run(alma.url, 'card', card.id)).stdout;
        expect(text).toContain('task task_1');
        expect(text).not.toContain('alma board run');
    });

    it('returns the saved card and a failing exit code on a failed start, with no implicit retry', async () => {
        const failure = { card: { ...card, error: 'bot disabled' }, error: 'bot disabled' };
        const alma = await fakeAlma(failure);
        const runCard = await run(alma.url, 'run', card.id, '--json');
        expect(runCard.code).not.toBe(0);
        expect(JSON.parse(runCard.stdout)).toEqual(failure);
        expect(alma.paths).toEqual([`/api/boards/cards/${card.id}/run`]);
    });

    it('lists executor and link options in help without contacting the server', async () => {
        const alma = await fakeAlma();
        expect((await run(alma.url, 'help')).stdout).toContain('alma board link');
        const add = await run(alma.url, 'add', '--help');
        expect(add.stdout).toContain('--agent A | --bot SLUG | --room ID | --squad ID');
        const link = await run(alma.url, 'link', '--help');
        expect(link.stdout).toContain('--operation ID');
        expect(alma.paths).toEqual([]);
    });
});

describe('alma board and issues', () => {
    it('set --issues sends the sync, its label and whether Done closes', async () => {
        const alma = await fakeAlma();
        let r = await run(alma.url, 'set', board.id, '--issues', 'on', '--issue-label', 'alma');
        expect(r.code).toBe(0);
        expect(r.stdout).toContain('syncs issues of acme/app labelled alma');
        r = await run(alma.url, 'set', board.id, '--close-issues', 'off');
        r = await run(alma.url, 'set', board.id, '--issues', 'off');
        expect(alma.bodies.map(b => b.issues)).toEqual([{ label: 'alma' }, { close: false }, false]);
    });

    it('sync and issue call the board and the card', async () => {
        const alma = await fakeAlma();
        const s = await run(alma.url, 'sync', board.id);
        expect(s.code).toBe(0);
        expect(alma.paths).toContain(`/api/boards/${board.id}/issues/sync`);
        const i = await run(alma.url, 'issue', card.id);
        expect(i.code).toBe(0);
        expect(i.stdout).toContain('is issue #9: https://github.com/acme/app/issues/9');
    });
});

describe('alma board and projects', () => {
    it('set --sync-project links, then sends the field and map on the link', async () => {
        const alma = await fakeAlma();
        const r = await run(alma.url, 'set', project.id, '--sync-project', 'acme/5', '--project-map', 'todo=Backlog,done=Shipped,review=');
        expect(r.code).toBe(0);
        expect(r.stdout).toContain('syncs with project acme/5 "Roadmap"');
        await run(alma.url, 'set', project.id, '--project-field', 'Stage');
        await run(alma.url, 'set', project.id, '--sync-project', 'off');
        expect(alma.bodies.map(b => b.projectSync)).toEqual(['acme/5', { map: { todo: 'Backlog', done: 'Shipped', review: null } }, { field: 'Stage' }, false]);
        // Only the project changed: no other PATCH went out.
        expect(alma.bodies).toHaveLength(4);
    });

    it('sync syncs the project of a linked board and shows what went wrong', async () => {
        const alma = await fakeAlma();
        const r = await run(alma.url, 'sync', project.id);
        expect(r.code).not.toBe(0);
        expect(alma.paths).toContain(`/api/boards/${project.id}/project/sync`);
        expect(alma.paths).not.toContain(`/api/boards/${project.id}/issues/sync`);
        expect(r.stdout).toContain('project: `gh` may not use GitHub Projects yet: run `gh auth refresh -s project`');
    });

    it('projects lists, item adds a card', async () => {
        const alma = await fakeAlma();
        const l = await run(alma.url, 'projects', project.id);
        expect(l.stdout).toContain('acme/5  Roadmap  https://github.com/orgs/acme/projects/5');
        const i = await run(alma.url, 'item', card.id);
        expect(i.code).toBe(0);
        expect(i.stdout).toContain('is in the project as Todo (a draft)');
    });
});

describe('alma board autopilot commands', () => {
    it('supports overview, runs, check, queue, and land subcommands', async () => {
        const alma = await fakeAlma();
        const ov = await run(alma.url, 'overview');
        expect(ov.code).toBe(0);
        expect(ov.stdout).toContain('1 active autopilot runs');

        const rs = await run(alma.url, 'runs', board.id);
        expect(rs.code).toBe(0);
        expect(rs.stdout).toContain('1/3 kept');

        const ck = await run(alma.url, 'check', card.id, '--hypothesis', 'Cache query results', '--tag', 'perf');
        expect(ck.code).toBe(0);
        expect(ck.stdout).toContain('Attempt #1 [kept]');
        expect(alma.bodies.at(-1)).toMatchObject({ hypothesis: 'Cache query results', tag: 'perf' });

        const q = await run(alma.url, 'queue', card.id, 'Try caching');
        expect(q.code).toBe(0);
        expect(q.stdout).toContain('1 in queue');

        const l = await run(alma.url, 'land', card.id, '--strategy', 'merge', '--done');
        expect(l.code).toBe(0);
        expect(l.stdout).toContain('Landed alma/c_fa1gcb-t1 via merge');
        expect(alma.bodies.at(-1)).toMatchObject({ strategy: 'merge', markDone: true });
    });

    // `--autopilot` is a switch: bare it means on, and the word after it is
    // never its value (#1744).
    it('takes --autopilot bare as on, wherever it stands', async () => {
        const alma = await fakeAlma();
        const start = `/api/boards/cards/${card.id}/run/start`;
        const command = 'findstr /C:"all done" "my report.txt"';
        for (const [args, sent] of [
            [[card.id, '--autopilot'], { autopilot: { enabled: true } }],
            [['--autopilot', card.id], { autopilot: { enabled: true } }],
            [[card.id, '--autopilot', 'on'], { autopilot: { enabled: true } }],
            [[card.id, '--autopilot', '--verify', command], { autopilot: { enabled: true }, verify: { command } }],
            [[card.id, '--autopilot', '--max-attempts', '5'], { autopilot: { enabled: true, maxAttempts: 5 } }],
            [[card.id, '--keep-or-revert', '--max-cost', '2'], { autopilot: { enabled: true, keepOrRevert: true, maxCostUsd: 2 } }],
        ] as [string[], Record<string, unknown>][]) {
            const r = await run(alma.url, 'run', ...args);
            expect(r, args.join(' ')).toMatchObject({ code: 0 });
            expect(r.stdout).toContain('Autopilot started');
            expect(alma.paths.at(-1)).toBe(start);
            expect(alma.bodies.at(-1)).toEqual(sent);
        }
        expect((await run(alma.url, 'run', card.id)).stdout).not.toContain('Autopilot');
        expect(alma.paths.at(-1)).toBe(`/api/boards/cards/${card.id}/run`);
    });

    it('board set takes its switches bare too, and "no" as off', async () => {
        const alma = await fakeAlma();
        expect((await run(alma.url, 'set', board.id, '--autopilot', 'no')).code).toBe(0);
        expect(alma.bodies.at(-1)).toMatchObject({ autopilot: { enabled: false } });
        expect((await run(alma.url, 'set', '--worktrees', board.id, '--follow')).code).toBe(0);
        expect(alma.bodies.at(-1)).toMatchObject({ worktrees: true, follow: true });
    });
});
