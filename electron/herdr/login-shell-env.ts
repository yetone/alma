import { spawn } from 'node:child_process';
import path from 'node:path';

const NAMES = ['XDG_CONFIG_HOME', 'HERDR_SESSION', 'HERDR_SOCKET_PATH', 'HC_SOCKET', 'HC_SESSION', 'XDG_STATE_HOME', 'XDG_RUNTIME_DIR'];
const MARKER = '__ALMA_ENV__';

/** A bounded, detached login-shell read; unavailable shells are optional. */
export function readHerdrLoginShellEnv(shell: string): Promise<NodeJS.ProcessEnv | null> {
    return new Promise<NodeJS.ProcessEnv | null>(resolve => {
        const script = NAMES.map(n => `printf '%s=%s\\n' ${n} "$${n}"`).join('; ');
        // execFile does not forward `detached` to spawn: an interactive
        // shell could otherwise be stopped by its controlling terminal.
        const child = spawn(shell, ['-ilc', `echo ${MARKER}; ${script}`], {
            timeout: 15_000,
            killSignal: 'SIGKILL',
            detached: true,
            stdio: ['ignore', 'pipe', 'ignore'],
        });
        let stdout = '';
        let oversized = false;
        // A shell's child can keep stdout open after the shell exits. Bound
        // the promise itself as well as the spawned process's lifetime.
        const deadline = setTimeout(() => {
            child.kill('SIGKILL');
            finish(null);
        }, 15_000);
        deadline.unref();
        const finish = (env: NodeJS.ProcessEnv | null) => {
            clearTimeout(deadline);
            resolve(env);
        };
        child.stdout.setEncoding('utf8');
        child.stdout.on('data', (chunk: string) => {
            if (oversized) return;
            stdout += chunk;
            if (stdout.length > 1024 * 1024) {
                oversized = true;
                child.kill('SIGKILL');
            }
        });
        child.on('error', () => finish(null));
        child.on('close', code => {
            if (code !== 0 || oversized || !stdout.includes(MARKER)) return finish(null);
            const env: NodeJS.ProcessEnv = {};
            for (const line of stdout.slice(stdout.lastIndexOf(MARKER) + MARKER.length).split('\n')) {
                const eq = line.indexOf('=');
                const name = line.slice(0, eq);
                const value = line.slice(eq + 1).trim();
                if (!NAMES.includes(name) || !value) continue;
                if (name === 'HERDR_SESSION' || name === 'HC_SESSION' ? /^[\w.-]+$/.test(value) : path.isAbsolute(value)) env[name] = value;
            }
            finish(Object.keys(env).length ? env : null);
        });
    }).catch(() => null);
}
