import fsSync from 'node:fs';
import os from 'node:os';
import path from 'node:path';

export function botWorkspacesRoot(): string {
    const raw = process.env.ALMA_BOT_WORKSPACES_ROOT?.trim();
    return raw ? path.resolve(raw) : '';
}

export function isBotIsolatedRoot(root: string): { isoRoot: string; ok: boolean } {
    const isoRoot = botWorkspacesRoot();
    if (!isoRoot || !root) return { isoRoot: '', ok: false };
    const cleanRoot = path.resolve(root);
    if (cleanRoot === isoRoot || path.dirname(cleanRoot) !== isoRoot || path.basename(cleanRoot) === '.deleted') {
        return { isoRoot: '', ok: false };
    }
    return { isoRoot, ok: true };
}

function pathWithin(root: string, target: string): boolean {
    if (target === root) return true;
    const prefix = root.endsWith(path.sep) ? root : root + path.sep;
    return target.startsWith(prefix);
}

function realishPath(targetPath: string): string {
    let cur = path.resolve(targetPath);
    const tail: string[] = [];
    while (true) {
        try {
            const real = fsSync.realpathSync(cur);
            return tail.length > 0 ? path.join(real, ...tail.reverse()) : real;
        } catch (err: any) {
            if (err?.code !== 'ENOENT' && err?.code !== 'ENOTDIR') {
                throw err;
            }
            const parent = path.dirname(cur);
            if (parent === cur) throw err;
            tail.push(path.basename(cur));
            cur = parent;
        }
    }
}

export function botConfigDirForId(botId?: string): string {
    const id = (botId ?? '').trim();
    if (!id || id === 'alma' || id === '.' || id === '..' || id.includes('/') || id.includes('\\')) {
        return '';
    }
    const base = process.env.ALMA_USER_DATA_DIR?.trim() || path.join(os.homedir(), '.config', 'alma');
    return path.join(path.resolve(base), 'bots', id);
}

export function assertBotPathAllowed(root: string, resolved: string, botId?: string): void {
    if (!isBotIsolatedRoot(root).ok) return;
    const cleanRoot = path.resolve(root);
    const cleanTarget = path.resolve(resolved);
    let realRoot = cleanRoot;
    try {
        realRoot = realishPath(cleanRoot);
    } catch {
        realRoot = cleanRoot;
    }
    let realTarget: string;
    try {
        realTarget = realishPath(cleanTarget);
    } catch {
        throw new Error(`Access denied: this bot is isolated to its own workspace folder (${cleanRoot})`);
    }
    if (pathWithin(cleanRoot, cleanTarget) && pathWithin(realRoot, realTarget)) {
        return;
    }
    const botDir = botConfigDirForId(botId);
    if (botDir) {
        const cleanBot = path.resolve(botDir);
        let realBot = cleanBot;
        try {
            realBot = realishPath(cleanBot);
        } catch {
            realBot = cleanBot;
        }
        if (pathWithin(cleanBot, cleanTarget) && pathWithin(realBot, realTarget)) {
            return;
        }
    }
    throw new Error(`Access denied: this bot is isolated to its own workspace folder (${cleanRoot})`);
}

export function globPatternEscapes(pattern: string): boolean {
    if (pattern.startsWith('/') || pattern.startsWith('~')) return true;
    return pattern.replace(/\\/g, '/').split('/').includes('..');
}

export function wrapShellSpawnWithBwrap<T extends { file: string; args: string[]; cwd: string; env: NodeJS.ProcessEnv; label: string }>(
    plan: T,
    root: string,
    env: NodeJS.ProcessEnv
): T {
    const { isoRoot, ok } = isBotIsolatedRoot(root);
    if (!ok || process.env.ALMA_BOT_BWRAP === '0') return plan;
    const bwrapPath = '/usr/bin/bwrap';
    if (!fsSync.existsSync(bwrapPath)) return plan;
    const cwd = plan.cwd && path.dirname(path.resolve(plan.cwd)) === isoRoot ? path.resolve(plan.cwd) : path.resolve(root);
    if (path.dirname(cwd) !== isoRoot) return plan;
    try {
        fsSync.mkdirSync(cwd, { recursive: true });
    } catch {
        return plan;
    }
    const homeDir = env.HOME || os.homedir();
    const botId = (env.ALMA_BOT_ID || '').trim();
    const args: string[] = [
        '--die-with-parent',
        '--unshare-user',
        '--ro-bind', '/', '/',
        '--dev', '/dev',
        '--tmpfs', '/tmp',
        '--tmpfs', isoRoot,
        '--bind', cwd, cwd,
    ];
    if (homeDir) {
        const dataDir = path.join(homeDir, '.local', 'share', 'alma');
        if (fsSync.existsSync(dataDir)) {
            args.push('--tmpfs', dataDir);
        }
        const botsRoot = path.join(homeDir, '.config', 'alma', 'bots');
        if (fsSync.existsSync(botsRoot)) {
            args.push('--tmpfs', botsRoot);
            if (botId && botId !== 'alma' && botId !== '.' && botId !== '..' && !botId.includes('/') && !botId.includes('\\')) {
                const botDir = path.join(botsRoot, botId);
                if (fsSync.existsSync(botDir)) {
                    args.push('--bind', botDir, botDir);
                }
            }
        }
    }
    args.push('--chdir', cwd, '--', plan.file, ...plan.args);
    env.ALMA_BOT_WORKSPACE = cwd;
    env.TMPDIR = '/tmp';
    return {
        ...plan,
        file: bwrapPath,
        args,
        cwd,
        env,
        label: `bwrap (${plan.label})`,
    };
}
