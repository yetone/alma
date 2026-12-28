import { EventEmitter } from 'node:events';
import { PassThrough } from 'node:stream';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { readHerdrLoginShellEnv } from './login-shell-env';

const mock = vi.hoisted(() => ({ spawn: vi.fn() }));
vi.mock('node:child_process', () => ({ spawn: mock.spawn }));

function shell() {
    const child = Object.assign(new EventEmitter(), { stdout: new PassThrough(), kill: vi.fn() });
    mock.spawn.mockReturnValue(child);
    return child;
}
beforeEach(() => mock.spawn.mockReset());
afterEach(() => vi.useRealTimers());

describe('Herdr login shell environment', () => {
    it('settles at the deadline even if a descendant keeps stdout open', async () => {
        vi.useFakeTimers();
        const child = shell();
        const read = readHerdrLoginShellEnv('/fixture/shell');
        await vi.advanceTimersByTimeAsync(15_000);
        expect(await read).toBeNull();
        expect(child.kill).toHaveBeenCalledWith('SIGKILL');
    });
    it('detaches the shell and accepts only known, valid variables after the marker', async () => {
        const child = shell();
        const read = readHerdrLoginShellEnv('/fixture/shell');
        child.stdout.write(
            'banner\nHC_SESSION=wrong\n__ALMA_ENV__\nHC_SOCKET=/tmp/h.sock\nHC_SESSION=work-1\nXDG_CONFIG_HOME=relative\nPATH=/injected\nHERDR_SESSION=bad name\n'
        );
        child.emit('close', 0);
        expect(await read).toEqual({ HC_SOCKET: '/tmp/h.sock', HC_SESSION: 'work-1' });
        expect(mock.spawn).toHaveBeenCalledWith('/fixture/shell', ['-ilc', expect.stringContaining('echo __ALMA_ENV__')], {
            timeout: 15_000,
            killSignal: 'SIGKILL',
            detached: true,
            stdio: ['ignore', 'pipe', 'ignore'],
        });
    });

    it('ignores output from a failed shell or without a marker', async () => {
        for (const [output, code] of [
            ['__ALMA_ENV__\nHC_SOCKET=/tmp/h.sock', 1],
            ['HC_SOCKET=/tmp/h.sock', 0],
        ] as const) {
            const child = shell();
            const read = readHerdrLoginShellEnv('/fixture/shell');
            child.stdout.write(output);
            child.emit('close', code);
            expect(await read).toBeNull();
        }
    });

    it('handles a missing executable and bounds shell output', async () => {
        mock.spawn.mockImplementationOnce(() => {
            throw new Error('invalid shell');
        });
        expect(await readHerdrLoginShellEnv('/invalid')).toBeNull();
        const missing = shell();
        const failed = readHerdrLoginShellEnv('/missing');
        missing.emit('error', new Error('ENOENT'));
        expect(await failed).toBeNull();
        const child = shell();
        const read = readHerdrLoginShellEnv('/fixture/shell');
        child.stdout.write('x'.repeat(1024 * 1024 + 1));
        expect(child.kill).toHaveBeenCalledWith('SIGKILL');
        child.emit('close', 0);
        expect(await read).toBeNull();
    });
});
