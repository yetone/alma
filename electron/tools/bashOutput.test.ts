import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({ wait: vi.fn(), goRead: vi.fn(), read: vi.fn(), consumed: vi.fn(), list: vi.fn(() => []) }));
vi.mock('./shellManager', () => ({
    waitForShellSnapshot: mocks.wait,
    readGoShell: mocks.goRead,
    markShellOutputRead: mocks.read,
    listBackgroundShells: mocks.list,
    OUTPUT_LIMIT: 200_000,
}));
vi.mock('../services/backgroundTaskResume', () => ({ notifyBackgroundTaskConsumed: mocks.consumed }));
import { bashOutputTool } from './bashOutput';
import { fullOutputOf } from './outputBudget';

const snapshot = {
    id: 'shell-fixture',
    stdout: 'ready\n',
    stderr: '',
    stdoutTruncated: false,
    stderrTruncated: false,
    running: true,
    startedAt: '2026-09-13T00:00:00.000Z',
    timedOut: false,
};
const options = { toolCallId: 'fixture-call', messages: [], context: {} };

beforeEach(() => {
    vi.clearAllMocks();
    mocks.wait.mockResolvedValue(snapshot);
    mocks.goRead.mockResolvedValue(undefined);
});

describe('BashOutput observation contract', () => {
    it('defaults to a bounded blocking read and does not mark running output consumed', async () => {
        const result = await bashOutputTool.execute!({ bash_id: snapshot.id }, options);
        expect(mocks.wait).toHaveBeenCalledWith(snapshot.id, 30_000, undefined);
        expect(result).toMatchObject({ running: true, exitCode: null, finishedAt: null });
        expect(mocks.read).toHaveBeenCalledWith(snapshot.id);
        expect(mocks.consumed).not.toHaveBeenCalled();
    });

    it('supports explicit instant progress and explicit bounded waits', async () => {
        await bashOutputTool.execute!({ bash_id: snapshot.id, block: false, timeout: 60_000 }, options);
        expect(mocks.wait).toHaveBeenLastCalledWith(snapshot.id, 0, undefined);
        await bashOutputTool.execute!({ bash_id: snapshot.id, timeout: 1234 }, options);
        expect(mocks.wait).toHaveBeenLastCalledWith(snapshot.id, 1234, undefined);
    });

    it('passes the exact turn signal to observation and cancelled reads do not consume output', async () => {
        const controller = new AbortController();
        const reason = new Error('turn stopped');
        mocks.wait.mockRejectedValue(reason);
        await expect(bashOutputTool.execute!({ bash_id: snapshot.id }, { ...options, abortSignal: controller.signal })).rejects.toBe(reason);
        expect(mocks.wait).toHaveBeenCalledWith(snapshot.id, 30_000, controller.signal);
        expect(mocks.read).not.toHaveBeenCalled();
        expect(mocks.consumed).not.toHaveBeenCalled();
    });

    it('returns exact final receipts and suppresses redundant completion only after reading final output', async () => {
        mocks.wait.mockResolvedValue({ ...snapshot, stdout: 'finished\n', running: false, exitCode: 7, finishedAt: '2026-09-13T00:01:00.000Z' });
        const result = await bashOutputTool.execute!({ bash_id: snapshot.id }, options);
        expect(result).toMatchObject({ running: false, exitCode: 7, stdout: 'finished\n', finishedAt: '2026-09-13T00:01:00.000Z' });
        expect(mocks.consumed).toHaveBeenCalledExactlyOnceWith(snapshot.id);
    });

    it('preserves filtering and output budgets during a blocking read', async () => {
        mocks.wait.mockResolvedValue({ ...snapshot, stdout: `drop\n${'keep '.repeat(10_000)}`, stderrTruncated: true });
        const result = await bashOutputTool.execute!({ bash_id: snapshot.id, filter: 'keep' }, options);
        if (!('stdout' in result)) throw new Error('Expected a final tool result, not a streaming iterator');
        expect(result).toMatchObject({ stdoutTruncated: true, stderrTruncated: true });
        expect(result.stdout).not.toContain('drop');
        expect(result.stdout.length).toBeLessThan(31_000);
    });

    it('keeps what it clipped for the archive: the filtered text, with the notice of what the shell dropped (#1629)', async () => {
        mocks.wait.mockResolvedValue({ ...snapshot, stdout: `drop\n${'keep it\n'.repeat(10_000)}`, stdoutTruncated: true });
        const result = (await bashOutputTool.execute!({ bash_id: snapshot.id, filter: 'keep' }, options)) as { stdout: string };
        const full = fullOutputOf(result, 'stdout')!;
        expect(full.elided).toBe(0);
        expect(full.text).toContain('dropped by the shell buffer');
        expect(full.text.match(/keep it/g)).toHaveLength(10_000);
        expect(full.text).not.toContain('drop\n');
    });

    it('unknown shells fail honestly rather than claiming completion', async () => {
        mocks.wait.mockResolvedValue(undefined);
        await expect(bashOutputTool.execute!({ bash_id: snapshot.id }, options)).rejects.toThrow('not found');
        expect(mocks.consumed).not.toHaveBeenCalled();
    });

    it('a shell a Go turn started is read from Go with the same wait, not reported missing (X: @JonahFu)', async () => {
        mocks.wait.mockResolvedValue(undefined);
        mocks.goRead.mockResolvedValue({ ...snapshot, stdout: 'built\n', running: false, exitCode: 0, finishedAt: '2026-09-13T00:01:00.000Z' });
        const result = await bashOutputTool.execute!({ bash_id: snapshot.id, timeout: 1234 }, options);
        expect(mocks.goRead).toHaveBeenCalledWith(snapshot.id, 1234, undefined);
        expect(result).toMatchObject({ running: false, exitCode: 0, stdout: 'built\n' });
        expect(mocks.consumed).toHaveBeenCalledExactlyOnceWith(snapshot.id);
    });

    it('an invalid filter cannot suppress the unread final result', async () => {
        mocks.wait.mockResolvedValue({ ...snapshot, running: false, exitCode: 0 });
        await expect(bashOutputTool.execute!({ bash_id: snapshot.id, filter: '[' }, options)).rejects.toThrow('Invalid filter');
        expect(mocks.read).not.toHaveBeenCalled();
        expect(mocks.consumed).not.toHaveBeenCalled();
    });
});
