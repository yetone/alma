import { describe, expect, it, vi } from 'vitest';
import { handoffShell } from './core-handoff';
import type { CoreTerminal } from './core-snapshot';

const terminal = (pid: number): CoreTerminal => ({ address: 't4g', state: 'live', keep: true, pid, foreground: { pid, name: 'zsh' } });

function fixture() {
    const old = terminal(42);
    const next = terminal(43);
    const status = { holder: { pid: 102, current: true }, holders: [{ pid: 101, current: false }] };
    const hello = { login_session: { gui: true } };
    const type = vi.fn(async () => {});
    // The kept shell 42 sits under retired holder 101 in login session 555
    // while the current holder 102 runs in 777; its replacement 43 must land
    // under 102 in 777.
    const ctxOf = vi.fn(async (pid: number) => (pid === 42 ? { ppid: 101, sess: 555 } : { ppid: 102, sess: 777 }));
    const sess = vi.fn(async () => 777);
    const call = vi.fn(async (method: string) => {
        if (method === 'server.status') return status;
        if (method === 'hello') return hello;
        if (method === 'terminal.get') return type.mock.calls.length ? next : old;
        throw new Error(method);
    });
    const deps = { client: { call, type }, ctxOf, sess, shell: (t: CoreTerminal) => t.foreground?.name === 'zsh', waitForPrompt: vi.fn(async () => {}) };
    return { old, next, hello, status, deps };
}

describe('macOS kept terminal in a retired login session', () => {
    it('waits for the new holder and its prompt before resuming', async () => {
        const { old, next, deps } = fixture();
        expect(await handoffShell('t4g', old, deps)).toBe(next);
        expect(deps.client.type).toHaveBeenCalledTimes(1);
        expect(deps.client.type).toHaveBeenCalledWith('t4g', expect.stringContaining('"$$" = 42'), { cols: 80, rows: 24 });
        expect(deps.client.type).toHaveBeenCalledWith('t4g', expect.stringContaining('-ne 777'), { cols: 80, rows: 24 });
        expect(deps.waitForPrompt).toHaveBeenCalledOnce();
    });

    it('migrates a kept shell stranded by a GUI login-session reset', async () => {
        const { old, next, deps } = fixture();
        expect(await handoffShell('t4g', old, deps)).toBe(next);
        expect(deps.client.type).toHaveBeenCalledTimes(1);
    });

    it('leaves upgrades, headless, busy, nested, unkept, remote and healthy-session terminals alone', async () => {
        for (const scenario of ['upgrade', 'headless', 'busy', 'nested', 'unkept', 'remote', 'current', 'old session', 'probe down']) {
            const { old, hello, status, deps } = fixture();
            if (scenario === 'upgrade') deps.ctxOf.mockResolvedValue({ ppid: 101, sess: 777 });
            if (scenario === 'headless') hello.login_session.gui = false;
            if (scenario === 'busy') old.foreground!.name = 'claude';
            if (scenario === 'nested') old.foreground!.pid = 55;
            if (scenario === 'unkept') old.keep = false;
            if (scenario === 'current') status.holders[0].current = true;
            if (scenario === 'old session') deps.ctxOf.mockResolvedValue({ ppid: 102, sess: 555 });
            if (scenario === 'probe down') deps.ctxOf.mockResolvedValue(null);
            expect(await handoffShell(scenario === 'remote' ? 'lab/t4g' : 't4g', old, deps)).toBe(old);
            expect(deps.client.type).not.toHaveBeenCalled();
        }
    });

    it('never hands the agent command to a different holder or session', async () => {
        const { old, deps, status } = fixture();
        status.holder.pid = 103;
        await expect(handoffShell('t4g', old, deps)).rejects.toThrow(/not an available shell/);
        expect(deps.waitForPrompt).not.toHaveBeenCalled();
    });
});
