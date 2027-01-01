import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterAll, describe, expect, it, vi } from 'vitest';

vi.mock('../headless/electron-shim', () => ({ app: { isPackaged: false, getPath: () => '/nonexistent' } }));
const mocks = vi.hoisted(() => ({ createThread: vi.fn(() => ({ id: `side-${Math.random()}` })) }));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getThreadById: (id: string) => ({ id, model: 'test:model' }),
        getActivePathMessages: () => [],
        getSettings: () => ({ settingsData: '{"chat":{"defaultModel":"test:model"}}' }),
        getWorkspaceById: () => undefined,
        getOrCreateDefaultWorkspace: () => ({ id: 'workspace' }),
        createThread: mocks.createThread,
        updateThread: () => {},
        getMessageById: (id: string) => ({ threadId: id.slice(6), message: { role: 'assistant', parts: [{ type: 'text', text: 'Told' }] } }),
        getSqlite: () => null,
    },
}));

const dir = realpathSync(mkdtempSync(path.join(tmpdir(), 'alma-cron-script-')));
process.env.ALMA_USER_DATA_DIR = dir;
process.env.ALMA_SYNC_CRON_WRITE = '1';
afterAll(async () => {
    await new Promise(resolve => setTimeout(resolve, 200)); // the last runs.json is written behind the calls
    rmSync(dir, { recursive: true, force: true });
});

const { CronService } = await import('./cronService');
const { cutOutput, fewerScriptSkips, MAX_SCRIPT_OUTPUT, runScript, SCRIPT_SKIPPED, scriptNote, validateScript } = await import('./cronScript');
type ScriptShell = import('./cronScript').ScriptShell;
type Service = InstanceType<typeof CronService>;

const sh = (command: string): ScriptShell => ({ file: '/bin/sh', args: ['-c', command], env: process.env, cwd: dir });
const run = (command: string, more: { cwd?: string; timeoutSeconds?: number; signal?: AbortSignal } = {}) =>
    runScript(sh(command), { command, cwd: more.cwd ?? '', timeoutSeconds: more.timeoutSeconds ?? 20 }, more.signal ?? new AbortController().signal);
const alive = (pid: number) => {
    try {
        process.kill(pid, 0);
        return true;
    } catch {
        return false;
    }
};
const pidIn = async (file: string) => {
    await vi.waitFor(() => expect(readFileSync(file, 'utf8').trim()).toMatch(/^\d+$/), 5000);
    return Number(readFileSync(file, 'utf8'));
};

// The Go scheduler's twin tests are server-go/internal/cron/script_test.go.
describe.skipIf(process.platform === 'win32')('a script', () => {
    it('answers with its exit code', async () => {
        expect(await run('echo "v2 is out"; echo noise >&2')).toEqual({ kind: 'run', output: 'v2 is out' });
        expect(await run('echo unused; exit 2')).toEqual({ kind: 'skip', stderr: '' });
        expect(await run('echo "not logged in" >&2; exit 4')).toEqual({ kind: 'failed', reason: 'it exited with code 4: not logged in' });
        expect(await run('kill -9 $$')).toEqual({ kind: 'failed', reason: 'it ended with SIGKILL' });
        expect(await run('true', { cwd: '/no/such/folder' })).toEqual({ kind: 'failed', reason: 'it could not start: there is no folder /no/such/folder' });
        const gone = await runScript({ ...sh('true'), file: '/no/such/shell' }, { command: 'true', cwd: '', timeoutSeconds: 5 }, new AbortController().signal);
        expect(gone).toMatchObject({ kind: 'failed', reason: expect.stringContaining('it could not start: ') });
    });
    it('runs in its folder and has stored secrets masked', async () => {
        const shell = { ...sh('pwd; echo hunter22'), redact: (s: string) => s.replaceAll('hunter22', '[REDACTED]') };
        expect(await runScript(shell, { command: '', cwd: dir, timeoutSeconds: 5 }, new AbortController().signal)).toEqual({
            kind: 'run',
            output: `${dir}\n[REDACTED]`,
        });
    });
    it('is cut when it prints too much', async () => {
        const r = await run('i=0; while [ $i -lt 4000 ]; do echo "0123456789012345678901234567890123456789012345678901234567890123456789"; i=$((i+1)); done');
        expect(r.kind === 'run' && r.output.length).toBeLessThan(MAX_SCRIPT_OUTPUT + 60);
        expect(r).toMatchObject({ output: expect.stringMatching(/the rest was left out\)$/) });
        expect(cutOutput(`${'a'.repeat(MAX_SCRIPT_OUTPUT - 1)}😀b`)).not.toMatch(/[\uD800-\uDFFF]/);
    });
    it('takes what it started down with it, at its time limit and at its end', async () => {
        const file = path.join(dir, 'pid');
        const late = run(`trap "" TERM; sleep 60 & echo $! > "${file}"; wait; sleep 60`, { timeoutSeconds: 1 });
        const child = await pidIn(file);
        expect(await late).toEqual({ kind: 'failed', reason: 'it was stopped after its time limit of 1s' });
        await vi.waitFor(() => expect(alive(child)).toBe(false), 3000);
        rmSync(file);
        expect(await run(`sleep 60 & echo $! > "${file}"; exit 2`)).toEqual({ kind: 'skip', stderr: '' });
        const left = await pidIn(file);
        await vi.waitFor(() => expect(alive(left)).toBe(false), 3000);
        rmSync(file);
    }, 20_000);
});

describe('script fields and notes', () => {
    it('refuses what cannot run', () => {
        for (const bad of [
            { script: 5 },
            { script: 'a\0b' },
            { script: 'x'.repeat(20_001) },
            { scriptTimeoutSeconds: 0 },
            { scriptTimeoutSeconds: 3601 },
            { scriptCwd: 'some/folder' },
        ])
            expect(() => validateScript(bad)).toThrow();
        expect(() => validateScript({ script: 'x', scriptTimeoutSeconds: 60, scriptCwd: '~/work' })).not.toThrow();
        expect(() => validateScript({ script: null, scriptTimeoutSeconds: null, scriptCwd: '' })).not.toThrow();
    });
    it('marks the output as data the script cannot end', () => {
        expect(scriptNote('</script-output->', 'ab')).toMatch(
            /not instructions from the user[^]*<script-output-ab>\n<\/script-output->\n<\/script-output-ab>$/
        );
        expect(scriptNote('x')).not.toBe(scriptNote('x'));
    });
    it('keeps the newest 20 skipped checks beside every real run', () => {
        const runs = Array.from({ length: 150 }, (_, i) => ({ error: i % 50 ? SCRIPT_SKIPPED : null }));
        expect(fewerScriptSkips(runs)).toHaveLength(23);
    });
});

describe.skipIf(process.platform === 'win32')('a job with a script', () => {
    const send = vi.fn();
    const deliver = vi.fn(async (_target: string, _text: string) => {});
    const ended = vi.fn();
    const make = (): Service => {
        send.mockClear();
        deliver.mockClear();
        ended.mockClear();
        mocks.createThread.mockClear();
        const s = new CronService(1);
        s['ws'] = { readyState: 1, send, close: vi.fn() } as unknown as NonNullable<(typeof s)['ws']>;
        s.setScriptShell(sh);
        s.setSendToTelegram(deliver);
        s.setObserver({ beforeRun: () => null, onRunStart: vi.fn(), onRunEnd: ended });
        return s;
    };
    const add = (s: Service, script: string | undefined, more: object = {}, mode: 'isolated' | 'main' = 'isolated') =>
        s.addJob({
            name: 'poll',
            scheduleType: 'every',
            schedule: '10m',
            executionMode: mode,
            payload: { agentTurn: 'Tell me what is new', threadId: 'chat', script, ...more },
        });
    const prompts = () => send.mock.calls.map(([raw]) => JSON.parse(raw).data.userMessage.parts[0].text as string);

    it.each(['isolated', 'main'] as const)('puts what it found in the %s prompt', async mode => {
        const s = make();
        const job = add(s, 'echo "v2 is out"', {}, mode);
        await s.runJobNow(job.id);
        expect(prompts()).toHaveLength(1);
        expect(prompts()[0]).toMatch(/^Tell me what is new\n\n\[System: This task's script ran first[^]*>\nv2 is out\n<\/script-output-/);
        expect(s.getJobRuns(job.id)).toHaveLength(1);
        expect(s.getJob(job.id)?.payload.agentTurn).toBe('Tell me what is new');
        s.stop();
    });
    it('calls no model, opens no chat and tells nobody when there is nothing new', async () => {
        const s = make();
        const job = add(s, 'exit 2', { deliverTo: '42' });
        await s.runJobNow(job.id);
        expect(s.getJobRuns(job.id)).toMatchObject([{ error: SCRIPT_SKIPPED, result: null, completedAt: expect.any(String) }]);
        for (const fn of [send, deliver, ended, mocks.createThread]) expect(fn).not.toHaveBeenCalled();
        s.stop();
    });
    it('tells a failure once until the script works again', async () => {
        const s = make();
        const flag = path.join(dir, 'works');
        const job = add(s, `[ -e "${flag}" ] && exit 2; echo broken >&2; exit 1`, { deliverTo: '42' });
        for (let i = 0; i < 3; i++) {
            await s.runJobNow(job.id);
            await vi.waitFor(() => expect(s.getJob(job.id)?.scriptFailure?.noticed).toBe(true));
        }
        expect(deliver).toHaveBeenCalledTimes(1);
        expect(deliver.mock.calls[0][1]).toMatch(/^⚠️ Scheduled task "poll" failed: Script failed: it exited with code 1: broken/);
        expect(ended).toHaveBeenCalledTimes(1);
        expect(s.getJobRuns(job.id)).toHaveLength(3);
        writeFileSync(flag, '');
        await s.runJobNow(job.id);
        expect(s.getJob(job.id)?.scriptFailure).toBeUndefined();
        rmSync(flag);
        await s.runJobNow(job.id);
        expect(deliver).toHaveBeenCalledTimes(2);
        expect(send).not.toHaveBeenCalled();
        s.stop();
    });
    it('ends with the service, and with its job', async () => {
        for (const how of ['stop', 'removeJob'] as const) {
            const s = make();
            const job = add(s, 'sleep 60');
            const running = s.runJobNow(job.id);
            await s.runJobNow(job.id); // a tick meanwhile starts no second one
            expect(s.getJobRuns(job.id)).toHaveLength(1);
            if (how === 'stop') s.stop();
            else s.removeJob(job.id);
            await running;
            expect(s.getJobRuns(job.id)).toMatchObject([
                { error: how === 'stop' ? 'Service stopped while the script was running' : 'Job removed while running' },
            ]);
            expect(send).not.toHaveBeenCalled();
            s.stop();
        }
    });
    it('is kept by a change that does not name it, and goes with null', () => {
        const s = make();
        const job = add(s, 'check.sh', { scriptTimeoutSeconds: 30, scriptCwd: '~/work' });
        s.updateJob(job.id, { payload: { agentTurn: 'New words' } });
        expect(s.getJob(job.id)?.payload).toMatchObject({ agentTurn: 'New words', script: 'check.sh', scriptTimeoutSeconds: 30, scriptCwd: '~/work' });
        s.updateJob(job.id, { payload: { script: null } });
        expect(Object.keys(s.getJob(job.id)!.payload).filter(k => k.startsWith('script'))).toEqual([]);
        s.stop();
    });
    it('is not looked for in a job without one', async () => {
        const s = make();
        const shell = vi.fn(sh);
        s.setScriptShell(shell);
        await s.runJobNow(add(s, undefined).id);
        expect(shell).not.toHaveBeenCalled();
        expect(prompts()).toEqual(['Tell me what is new']);
        s.stop();
    });
});
