import { describe, expect, it, vi } from 'vitest';

import { HerdrRpcError } from './client';
import { HerdrCoreSource } from './core-source';
import { keptFlags, restartAgent, resumeArgs, sleepAgent, startSession, type RestartDeps } from './restart';

describe('keptFlags', () => {
    it('keeps Claude flags and drops the session and the first prompt', () => {
        expect(
            keptFlags('claude', ['claude', '--dangerously-skip-permissions', '--model', 'opus', '--resume', 'abc', 'fix the bug'])
        ).toEqual(['--dangerously-skip-permissions', '--model', 'opus']);
        expect(keptFlags('claude', ['/usr/local/bin/claude', '-c', '--add-dir', '/a', '/b', '--verbose', 'hi'])).toEqual([
            '--add-dir',
            '/a',
            '/b',
            '--verbose',
        ]);
        expect(keptFlags('claude', ['claude', '--session-id', 'x', '--model=sonnet', '-r'])).toEqual(['--model=sonnet']);
    });

    it('drops codex resume and its words', () => {
        expect(keptFlags('codex', ['codex', '-m', 'gpt-5', '--yolo', 'resume', 'abc-123'])).toEqual(['-m', 'gpt-5', '--yolo']);
        expect(keptFlags('codex', ['codex', '-c', 'model="o3"', 'write tests'])).toEqual(['-c', 'model="o3"']);
    });

    it('starts after the agent when it runs under node', () => {
        expect(keptFlags('pi', ['node', '/opt/pi/bin/pi', '--provider', 'anthropic', '--session', '/s.jsonl', 'go'])).toEqual([
            '--provider',
            'anthropic',
        ]);
        expect(keptFlags('pi', [])).toEqual([]);
    });

    it('stops at --', () => {
        expect(keptFlags('claude', ['claude', '--verbose', '--', '--model', 'x'])).toEqual(['--verbose']);
    });
});

describe('resumeArgs', () => {
    // `codex --no-daemon resume <id>` woke as `resume resume <id>` (X: @Xiao_mig).
    it('opens a codex session once, also with the flags an earlier Alma saved', () => {
        const kept = keptFlags('codex', ['codex', '--no-daemon', 'resume', 'abc']);
        expect(kept).toEqual(['--no-daemon']);
        expect(resumeArgs('codex', kept, 's1')).toEqual(['--no-daemon', 'resume', 's1']);
        expect(resumeArgs('codex', ['--no-daemon', 'resume'], 's1')).toEqual(['--no-daemon', 'resume', 's1']);
        expect(resumeArgs('codex', ['--brand-new', 'fork'], 's1')).toEqual(['--brand-new', 'resume', 's1']);
    });

    it('opens the session the way each agent does', () => {
        expect(resumeArgs('claude', ['--verbose'], 'id1')).toEqual(['--verbose', '--resume', 'id1']);
        expect(resumeArgs('codex', [], 'id2')).toEqual(['resume', 'id2']);
        expect(resumeArgs('pi', [], '/s.jsonl')).toEqual(['--session', '/s.jsonl']);
        expect(resumeArgs('omp', [], '/s.jsonl')).toEqual(['--resume', '/s.jsonl']);
    });
});

describe('omp', () => {
    it('keeps its flags from under bun, without the session or a prompt', () => {
        expect(
            keptFlags('omp', ['bun', '/Users/me/.bun/bin/omp', '--model', 'opus', '--auto-approve', '--resume=abc', '--restore', '/s.jsonl', '-c', 'fix it'])
        ).toEqual(['--model', 'opus', '--auto-approve']);
    });

    it('reopens an omp session, also when it went out as pi', async () => {
        const { deps, calls } = fakePane({ agent: 'omp', sessionAgent: 'pi', session: '/s.jsonl', argv: ['bun', '/x/omp', '--thinking', 'high'] });
        await restartAgent(deps, 'p1');
        expect(calls.find(c => c.method === 'agent.start')?.params).toMatchObject({ kind: 'omp', args: ['--thinking', 'high', '--resume', '/s.jsonl'] });
    });
});

/** A pane whose agent quits after `quitAfter` key presses (Infinity: only a signal kills it). */
function fakePane(
    opts: { agent?: string; sessionAgent?: string; session?: string; argv?: string[]; quitAfter?: number; dieOn?: NodeJS.Signals; cwd?: string } = {}
) {
    const calls: { method: string; params: any }[] = [];
    const kills: [number, NodeJS.Signals][] = [];
    let alive = true;
    let presses = 0;
    let shellCwd = opts.cwd ?? '/proj';
    const deps: RestartDeps = {
        async call(method, params: any) {
            calls.push({ method, params });
            switch (method) {
                case 'pane.get':
                    return {
                        pane: {
                            pane_id: 'p1',
                            agent: alive ? (opts.agent ?? 'claude') : undefined,
                            agent_session:
                                opts.session === '' ? null : { agent: opts.sessionAgent ?? opts.agent ?? 'claude', kind: 'id', value: opts.session ?? 's1' },
                            foreground_cwd: alive ? '/proj' : shellCwd,
                        },
                    };
                case 'pane.process_info':
                    return {
                        process_info: {
                            shell_pid: 10,
                            foreground_process_group_id: alive ? 20 : 10,
                            foreground_processes: alive ? [{ pid: 20, argv: opts.argv ?? ['claude', '--verbose', 'hello'], cwd: '/proj' }] : [],
                        },
                    };
                case 'pane.send_keys':
                    if (params.keys.includes('ctrl+c') && ++presses >= (opts.quitAfter ?? 2)) alive = false;
                    return {};
                case 'pane.send_text':
                    shellCwd = '/proj';
                    return {};
                default:
                    return {};
            }
        },
        kill(pid, signal) {
            kills.push([pid, signal]);
            if (signal === (opts.dieOn ?? 'SIGTERM')) alive = false;
        },
        async sleep() {},
    };
    return { deps, calls, kills, setShellCwd: (c: string) => (shellCwd = c) };
}

describe('restartAgent', () => {
    it('quits with Ctrl-C, starts the session again and sends the prompt', async () => {
        const { deps, calls, kills } = fakePane();
        await restartAgent(deps, 'p1', '继续');
        expect(kills).toEqual([]);
        const start = calls.find(c => c.method === 'agent.start')!;
        expect(start.params).toMatchObject({ kind: 'claude', pane_id: 'p1', args: ['--verbose', '--resume', 's1'] });
        expect(start.params.name).toMatch(/^claude-[0-9a-f]+$/);
        expect(calls.find(c => c.method === 'agent.prompt')?.params).toEqual({ target: start.params.name, text: '继续' });
    });

    it('kills the job when Ctrl-C does nothing', async () => {
        const { deps, kills } = fakePane({ quitAfter: Infinity, dieOn: 'SIGKILL' });
        await restartAgent(deps, 'p1');
        expect(kills).toEqual([
            [-20, 'SIGTERM'],
            [-20, 'SIGKILL'],
        ]);
    });

    it('gives up when nothing kills it', async () => {
        const { deps } = fakePane({ quitAfter: Infinity, dieOn: 'SIGHUP' });
        await expect(restartAgent(deps, 'p1')).rejects.toMatchObject({ code: 'quit_timeout' });
    });

    it('goes back to the folder the agent ran in', async () => {
        const { deps, calls } = fakePane({ cwd: '/elsewhere' });
        await restartAgent(deps, 'p1');
        expect(calls.find(c => c.method === 'pane.send_text')?.params.text).toBe("cd -- '/proj'");
    });

    it('refuses agents it cannot reopen', async () => {
        await expect(restartAgent(fakePane({ agent: 'gemini' }).deps, 'p1')).rejects.toMatchObject({ code: 'unsupported_agent' });
        await expect(restartAgent(fakePane({ session: '' }).deps, 'p1')).rejects.toMatchObject({ code: 'no_agent_session' });
    });

    it('tries again while herdr has not seen the shell yet', async () => {
        const { deps, calls } = fakePane();
        const call = deps.call;
        let refusals = 2;
        deps.call = async (m, p) => {
            if (m === 'agent.start' && refusals-- > 0) throw new HerdrRpcError('error', 'agent target pane p1 is not an available shell');
            return call(m, p);
        };
        await restartAgent(deps, 'p1');
        expect(calls.filter(c => c.method === 'agent.start')).toHaveLength(1);
        expect(refusals).toBe(-1);
    });

    it('reports a start that fails', async () => {
        const { deps } = fakePane();
        const call = deps.call;
        deps.call = async (m, p) => {
            if (m === 'agent.start') throw new HerdrRpcError('timeout', 'agent.start timed out');
            return call(m, p);
        };
        await expect(restartAgent(deps, 'p1')).rejects.toMatchObject({ code: 'start_failed' });
    });
});

describe('sleepAgent / startSession', () => {
    it('quits the agent, keeps what opens it again, and opens it in the same pane later', async () => {
        const { deps, calls } = fakePane({ argv: ['claude', '--model', 'opus', 'hi'] });
        let seen: unknown;
        const launch = await sleepAgent(deps, 'p1', l => (seen = l));
        expect(launch).toEqual({ agent: 'claude', session: 's1', flags: ['--model', 'opus'], cwd: '/proj' });
        expect(seen).toMatchObject({ agent_session: { agent: 'claude', kind: 'id', value: 's1' } });
        expect(calls.some(c => c.method === 'agent.start')).toBe(false);
        const { name } = await startSession(deps, 'p1', launch);
        expect(calls.find(c => c.method === 'agent.start')?.params).toMatchObject({ name, kind: 'claude', pane_id: 'p1', args: ['--model', 'opus', '--resume', 's1'] });
    });

    it('leaves a terminal without an enclosing shell running', async () => {
        const { deps, calls } = fakePane();
        const call = deps.call;
        deps.call = async (method, params, timeout) => {
            const result = await call(method, params, timeout);
            if (method === 'pane.process_info') return { process_info: { ...(result as { process_info: object }).process_info, terminal_has_shell: false } };
            return result;
        };
        const before = vi.fn();
        await expect(sleepAgent(deps, 'hc:t1', before)).rejects.toMatchObject({ code: 'busy' });
        expect(before).not.toHaveBeenCalled();
        expect(calls.some(c => c.method === 'pane.send_keys')).toBe(false);
    });

    it('refuses sleep from hc shell command input before saving or sending keys', async () => {
        const terminal = { address: 't1', pid: 10, argv: ['/bin/bash', '-lc', 'claude'], foreground: { name: 'claude', pid: 20, argv: ['claude'] } };
        const hcCall = vi.fn(async (method: string) => {
            if (method === 'terminal.get') return terminal;
            throw new Error(`unexpected hc call ${method}`);
        });
        const src = new HerdrCoreSource({ call: hcCall } as never, { home: '/nonexistent', claudeConfigDirs: () => [] });
        const { deps, calls } = fakePane();
        const call = deps.call;
        deps.call = (method, params, timeout) => method === 'pane.process_info'
            ? src.call(method, params as never, timeout)
            : call(method, params, timeout);
        const before = vi.fn();
        await expect(sleepAgent(deps, 'hc:t1', before)).rejects.toMatchObject({ code: 'busy' });
        expect(hcCall).toHaveBeenCalledWith('terminal.get', expect.anything(), expect.any(Number));
        expect(before).not.toHaveBeenCalled();
        expect(calls.some(c => c.method === 'pane.send_keys')).toBe(false);
    });

    it('allows sleep for an interactive login shell reported by hc', async () => {
        const terminal = { address: 't1', pid: 10, argv: ['/bin/bash', '-il'], foreground: { name: 'claude', pid: 20, argv: ['claude'] } };
        const src = new HerdrCoreSource({ call: async () => terminal } as never, { home: '/nonexistent', claudeConfigDirs: () => [] });
        const { deps, calls } = fakePane();
        const call = deps.call;
        let first = true;
        deps.call = (method, params, timeout) => {
            if (method === 'pane.process_info' && first) {
                first = false;
                return src.call(method, params as never, timeout);
            }
            return call(method, params, timeout);
        };
        const before = vi.fn();
        await expect(sleepAgent(deps, 'hc:t1', before)).resolves.toMatchObject({ agent: 'claude', session: 's1' });
        expect(before).toHaveBeenCalledOnce();
        expect(calls.some(c => c.method === 'pane.send_keys')).toBe(true);
    });

    it('refuses a pane without a session', async () => {
        const { deps } = fakePane({ session: '' });
        await expect(sleepAgent(deps, 'p1')).rejects.toMatchObject({ code: 'no_agent_session' });
    });
});

describe('agy (#901)', () => {
    it('keeps its flags without the conversation or a first prompt', () => {
        expect(keptFlags('agy', ['/Users/x/.local/bin/agy', '--model', 'gemini-3-pro', '--add-dir', '/a', '/b', '-r', 'old', '-i', 'hi', '--dangerously-skip-permissions'])).toEqual([
            '--model',
            'gemini-3-pro',
            '--add-dir',
            '/a',
            '/b',
            '--dangerously-skip-permissions',
        ]);
        expect(keptFlags('agy', ['antigravity-cli', '--effort', 'high', '--conversation', 'c1', '-c'])).toEqual(['--effort', 'high']);
        expect(resumeArgs('agy', ['--effort', 'high'], 'c2')).toEqual(['--effort', 'high', '--resume', 'c2']);
    });

    it("sleeps on the conversation agy's lock names, not herdr's stale one", async () => {
        const { deps, calls } = fakePane({ agent: 'agy', session: 'stale', argv: ['agy', '--model', 'm'] });
        deps.sessionOf = (id, agent) => (id === 'p1' && agent === 'agy' ? 'live' : undefined);
        let seen: unknown;
        const launch = await sleepAgent(deps, 'p1', l => (seen = l));
        expect(launch).toEqual({ agent: 'agy', session: 'live', flags: ['--model', 'm'], cwd: '/proj' });
        expect(seen).toMatchObject({ agent_session: { agent: 'agy', kind: 'id', value: 'live' } });
        await startSession(deps, 'p1', launch);
        expect(calls.find(c => c.method === 'agent.start')?.params).toMatchObject({ kind: 'agy', args: ['--model', 'm', '--resume', 'live'] });
    });

    it('sleeps an agy that herdr knows no session of', async () => {
        const { deps } = fakePane({ agent: 'agy', session: '', argv: ['agy'] });
        deps.sessionOf = () => 'c9';
        expect((await sleepAgent(deps, 'p1')).session).toBe('c9');
    });
});
