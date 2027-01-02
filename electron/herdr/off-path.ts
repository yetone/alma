/**
 * An agent its tab's shell says it has no such program for, though this
 * computer has it. A tab's shell can know less than the one Alma looked in:
 * Herdr Core was started without $SHELL and its tabs run /bin/sh, which reads
 * no ~/.bashrc; or the agent's installer wrote its PATH line after Core had
 * started, in a file only a login shell reads (X: @reatlat).
 * Go's twin is server-go/internal/herdr/offpath.go.
 */
import { execFile } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { augmentedAcpPath } from '../acp-launch';
import { loginShell } from '../user-shell';

const NO_ENV_PREFIX = new Set(['pwsh', 'powershell', 'cmd', 'nu', 'nushell', 'xonsh', 'elvish']);
const MARK = '__ALMA_PATH__';

const quoted = (s: string) => (/^[\w@%+=:,./-]+$/.test(s) ? s : `'${s.replace(/'/g, `'\\''`)}'`);

/** `line` with the folders `program` is in put before that shell's PATH; null when this computer doesn't have it either. */
export async function offPathLine(shell: string, program: string, line: string, lookedIn: () => Promise<string> = lookedInPath): Promise<string | null> {
    if (NO_ENV_PREFIX.has(shell)) return null;
    const dirs = programFolders(program, await lookedIn());
    return dirs.length ? `env PATH=${quoted(dirs.join(':'))}:"$PATH" ${line}` : null;
}

/** Every folder Alma finds this computer's agents in: the login shell's PATH and the ones their installers use. */
async function lookedInPath(): Promise<string> {
    const own = await new Promise<string>(resolve => {
        // detached: see installed-agents.ts.
        const opts = { timeout: 10_000, cwd: os.homedir(), env: { ...process.env, TERM: 'dumb' }, detached: true };
        execFile(loginShell(), ['-ilc', `echo ${MARK}; /usr/bin/env`], opts, (_err, stdout) => {
            const said = String(stdout ?? '').split(`${MARK}\n`)[1] ?? '';
            resolve(said.match(/^PATH=(.*)$/m)?.[1] ?? '');
        });
    });
    return `${own}:${augmentedAcpPath().value}`;
}

const find = (program: string, pathValue: string): string | undefined =>
    pathValue
        .split(':')
        .filter(d => path.isAbsolute(d))
        .map(d => path.join(d, program))
        .find(f => {
            try {
                fs.accessSync(f, fs.constants.X_OK);
                return fs.statSync(f).isFile();
            } catch {
                return false;
            }
        });

/**
 * The folder that has `program`, and the one that has what runs it: npm's
 * agents are `#!/usr/bin/env node` scripts, and a shell without the one often
 * lacks the other.
 */
export function programFolders(program: string, pathValue: string): string[] {
    const file = find(program, pathValue);
    if (!file) return [];
    const dir = path.dirname(file);
    const by = envInterpreter(file);
    const runner = by && find(by, `${dir}:${pathValue}`);
    return runner && path.dirname(runner) !== dir ? [dir, path.dirname(runner)] : [dir];
}

/** The program a script's `#!/usr/bin/env` line names. */
function envInterpreter(file: string): string | undefined {
    const head = Buffer.alloc(256);
    try {
        const fd = fs.openSync(file, 'r');
        try {
            fs.readSync(fd, head, 0, head.length, 0);
        } finally {
            fs.closeSync(fd);
        }
    } catch {
        return undefined;
    }
    const first = head.toString('latin1').split('\n')[0];
    const [env, ...words] = first.startsWith('#!') ? first.slice(2).trim().split(/\s+/) : [''];
    return path.basename(env) === 'env' ? words.find(w => !w.startsWith('-') && !w.includes('=')) : undefined;
}
