/**
 * Which shell this user's terminals, agents and probes run: one answer for
 * all of them. A server started by Docker or by some service managers has no
 * $SHELL, and every place used to guess by itself: the probe asked bash and
 * found OpenCode, Herdr Core's tabs ran /bin/sh, which never read the line
 * that puts it on the PATH (X: @reatlat).
 * Go's twin is server-go/internal/usershell.
 */
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const NOBODY_SIGNS_IN = new Set(['nologin', 'false', 'true']);

const usable = (sh: string): boolean => path.posix.isAbsolute(sh) && !NOBODY_SIGNS_IN.has(path.posix.basename(sh));

function runs(file: string): boolean {
    try {
        fs.accessSync(file, fs.constants.X_OK);
        return fs.statSync(file).isFile();
    } catch {
        return false;
    }
}

function accountShell(): string {
    try {
        return os.userInfo().shell ?? '';
    } catch {
        return '';
    }
}

export function pickShell(env: string | undefined, platform: NodeJS.Platform, account: () => string, canRun: (file: string) => boolean): string {
    for (const ask of [() => (env ?? '').trim(), account]) {
        const sh = ask();
        if (usable(sh) && canRun(sh)) return sh;
    }
    const usual = [...(platform === 'darwin' ? ['/bin/zsh'] : []), '/bin/bash', '/usr/bin/bash', '/usr/local/bin/bash'];
    return usual.find(canRun) ?? '/bin/sh';
}

/** The shell $SHELL names when a person can use it, else the account's, else the system's usual one. */
export const loginShell = (env: string | undefined = process.env.SHELL): string => pickShell(env, process.platform, accountShell, runs);

/** Gives this process, and all it starts, a $SHELL when it has none that works. Windows has no such thing. */
export function repairShell(): void {
    if (process.platform !== 'win32') process.env.SHELL = loginShell();
}
