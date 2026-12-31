import { afterEach, describe, expect, it } from 'vitest';
import { getShellSnapshot, killShell, runForegroundCommand, startBackgroundCommand } from './shellManager';
import { setBackgroundResumeHandler, type BackgroundCompletion } from '../services/backgroundTaskResume';

// Regression tests for the 0.4.13 background-shell report:
// 1. a background shell WITHOUT an explicit timeout must never be marked
//    timedOut (the old code inherited the 120s foreground default);
// 2. KillShell must still act when a signal was already sent but the process
//    survived (old code returned killed:false and did nothing);
// 3. an explicit timeout still kills and marks the shell timedOut.

const started: string[] = [];

async function waitFor(pred: () => boolean, ms = 8000): Promise<void> {
    const deadline = Date.now() + ms;
    while (!pred()) {
        if (Date.now() > deadline) throw new Error('timed out waiting for condition');
        await new Promise(r => setTimeout(r, 50));
    }
}

afterEach(() => {
    for (const id of started.splice(0)) {
        try {
            killShell(id);
        } catch {
            /* already gone */
        }
    }
});

describe('background shell timeout & kill semantics', () => {
    it('a shell with no timeout finishes normally and is never marked timedOut', async () => {
        const snap = await startBackgroundCommand('sleep 0.3; echo DONE');
        started.push(snap.id);
        await waitFor(() => getShellSnapshot(snap.id)?.running === false);
        const final = getShellSnapshot(snap.id)!;
        expect(final.timedOut).toBe(false);
        expect(final.exitCode).toBe(0);
        expect(final.stdout).toContain('DONE');
    });

    it('an explicit timeout kills the shell and marks it timedOut', async () => {
        const snap = await startBackgroundCommand('sleep 5; echo NEVER', undefined, 300);
        started.push(snap.id);
        await waitFor(() => getShellSnapshot(snap.id)?.running === false);
        const final = getShellSnapshot(snap.id)!;
        expect(final.timedOut).toBe(true);
        expect(final.stdout).not.toContain('NEVER');
    });

    it('killShell acts (escalates) even when a signal was already sent', async () => {
        // A shell that ignores SIGTERM: the first kill "succeeds" at the Node level
        // (process.killed=true) but the process lives on — the second call must
        // escalate instead of refusing.
        const snap = await startBackgroundCommand("trap '' TERM; sleep 20");
        started.push(snap.id);
        // Give the trap a moment to install.
        await new Promise(r => setTimeout(r, 300));
        const first = killShell(snap.id);
        expect(first.killed).toBe(true);
        expect(first.signal).toBe('SIGTERM');
        await new Promise(r => setTimeout(r, 200));
        if (getShellSnapshot(snap.id)?.running) {
            const second = killShell(snap.id);
            expect(second.killed).toBe(true);
            expect(second.signal).toBe('SIGKILL');
        }
        await waitFor(() => getShellSnapshot(snap.id)?.running === false, 10_000);
    });

    it('a shell the model killed via KillShell does not resume its thread; a natural exit still does', async () => {
        // Discord (SSNQ): a deliberately killed background shell woke the idle
        // thread with a "background task finished" resume turn.
        const completions: BackgroundCompletion[] = [];
        setBackgroundResumeHandler(c => completions.push(c));
        try {
            const killed = await startBackgroundCommand('sleep 20', undefined, undefined, 'thread-1');
            started.push(killed.id);
            await new Promise(r => setTimeout(r, 200));
            expect(killShell(killed.id).killed).toBe(true);
            await waitFor(() => getShellSnapshot(killed.id)?.running === false);

            const natural = await startBackgroundCommand('echo DONE', undefined, undefined, 'thread-1');
            started.push(natural.id);
            await waitFor(() => getShellSnapshot(natural.id)?.running === false);

            expect(completions.map(c => c.id)).toEqual([natural.id]);
        } finally {
            setBackgroundResumeHandler(null);
        }
    });

    it('foreground timeout appends an explicit timeout notice to stderr', async () => {
        const res = await runForegroundCommand('sleep 5', 300, undefined, { disableStallGuard: true });
        expect('promoted' in res).toBe(false);
        if (!('promoted' in res)) {
            expect(res.timedOut).toBe(true);
            expect(res.exitCode).toBe(124);
            expect(res.stderr).toContain('[alma] Command timed out after 300ms (timeout_ms=300)');
        }
    });
});
