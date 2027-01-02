import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { HerdrRpcError } from './client';
import type { HerdrCoreClient } from './core-client';
import { machineOf } from './core-machine';
import { coreId, type CoreTerminal } from './core-snapshot';

const run = promisify(execFile);

async function shellCtx(pid: number): Promise<{ ppid: number; sess: number } | null> {
    const out = await run('/bin/ps', ['-p', String(pid), '-o', 'ppid=', '-o', 'sess='], { timeout: 2_000 }).catch(() => null);
    const fields = out?.stdout.trim().split(/\s+/) ?? [];
    const ppid = Number(fields[0]);
    const sess = Number(fields[1]);
    if (!Number.isSafeInteger(ppid) || ppid <= 1 || !Number.isSafeInteger(sess)) return null;
    return { ppid, sess };
}

// The audit session id the current holder runs in, from launchd, in the same
// domain as a shell's `ps -o sess` value.
async function holderSess(): Promise<number | null> {
    const info = await run('/bin/launchctl', ['print', 'gui/' + process.getuid()], { timeout: 2_000 }).catch(() => null);
    const m = info?.stdout.match(/^\s*asid = (\d+)/m);
    return m ? Number(m[1]) : null;
}

interface Holder {
    current: boolean;
    pid: number;
}

interface Handoff {
    client: Pick<HerdrCoreClient, 'call' | 'type'>;
    shell: (t: CoreTerminal) => boolean;
    waitForPrompt: () => Promise<void>;
    ctxOf?: typeof shellCtx;
    sess?: typeof holderSess;
}

// server.restart leaves existing programs in a holder from a login session
// that is no longer the current one: an sshd Background session, or the
// session of a GUI login that was later reset by logout or a WindowServer
// restart — RepairLostSession's two cases. A kept terminal, even one
// restored from sleep, is still in that stale session and agents started in
// it keep failing to reach the macOS Keychain. Compare launchd audit session
// ids: a mismatch means the shell's login session differs from the current
// holder's regardless of why, while matching ids mean the old holder only
// lost an upgrade handover and its terminals are healthy. See server-go/
// internal/herdr/corehandoff.go.
export async function handoffShell(pane: string, t: CoreTerminal, { client, shell, waitForPrompt, ctxOf = shellCtx, sess = holderSess }: Handoff): Promise<CoreTerminal> {
    const pid = t.pid;
    if (machineOf(pane) || !t.keep || t.state !== 'live' || !pid || pid <= 1 || !Number.isSafeInteger(pid) || t.foreground?.pid !== pid || !shell(t)) return t;
    const status = () => client.call('server.status', {}, 2_000).catch(() => null) as Promise<{ holder?: Holder; holders?: Holder[] } | null>;
    // The shell must sit under the retired holder, or the handoff line would
    // be typed into a terminal owned by some other holder.
    const old = await ctxOf(pid);
    const retired = old && (await status())?.holders?.find(h => h.current === false && h.pid === old.ppid);
    if (!old || !retired) return t;
    const hello = (await client.call('hello', {}, 2_000).catch(() => null)) as { login_session?: { gui?: boolean } } | null;
    if (hello?.login_session?.gui !== true) return t;
    // A matching session id means the shell is healthy in the current login
    // session and this holder only lost an upgrade handover.
    const asid = await sess();
    if (asid === null || old.sess === asid) return t;

    const unavailable = new HerdrRpcError('invalid_state', 'pane ' + coreId(pane) + ' is not an available shell: waiting for a macOS desktop terminal');
    const get = () => client.call('terminal.get', { terminal: pane }, 5_000) as Promise<CoreTerminal>;
    const now = await get();
    if (!now.keep || now.pid !== pid || now.foreground?.pid !== pid || !shell(now)) throw unavailable;
    const name = (now.foreground.argv?.[0] || now.foreground.name || '').split('/').pop()?.replace(/^-/, '');
    // Only the idle root shell can replace itself, and only while its own
    // audit session still differs from the current holder's, re-checking the
    // precondition at type time, so an upgrade handover that raced this
    // decision is left alone. hc keep then brings the same address back
    // under the GUI holder. Never signal a PID from RPC.
    let line: string;
    if (name === 'fish') {
        line = ` test "$fish_pid" = ${pid}; and test (/bin/ps -o sess= -p $fish_pid) -ne ${asid}; and not jobs -q; and exec /bin/sh -c 'kill -HUP $$'`;
    } else if (name && ['sh', 'bash', 'dash', 'zsh', 'ksh'].includes(name)) {
        line = ` [ "$$" = ${pid} ] && [ "$(/bin/ps -o sess= -p $$ 2>/dev/null)" -ne ${asid} ] && [ -z "$(jobs -p)" ] && exec /bin/sh -c 'kill -HUP $$'`;
    } else throw unavailable;
    await client.type(pane, line + '\r', { cols: now.cols ?? 80, rows: now.rows ?? 24 });
    const until = Date.now() + 12_000;
    while (Date.now() < until) {
        await new Promise(resolve => setTimeout(resolve, 250));
        const next = await get().catch(() => null);
        if (!next?.pid || next.pid === pid || next.foreground?.pid !== next.pid) continue;
        // The replacement must sit under the current holder, in the current
        // holder's login session, not under any other holder.
        const moved = await ctxOf(next.pid);
        const holder = (await status())?.holder;
        if (!moved || moved.ppid !== holder?.pid || moved.sess !== asid || !shell(next)) throw unavailable;
        await waitForPrompt();
        const ready = await get();
        if (ready.foreground?.pid !== next.pid || !shell(ready)) throw unavailable;
        return ready;
    }
    throw unavailable;
}
