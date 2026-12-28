import * as fs from 'node:fs';
import * as path from 'node:path';
import * as os from 'node:os';

export interface ShellInfo {
    path: string;
    args: string[];
    type: 'bash' | 'powershell' | 'cmd';
}

/** Basename of the niubash executable (unixwin/niubash). */
const NIU_EXE = 'niu.exe';
/** Basename of the PowerShell 7+ (PowerShell Core) executable. */
const PWSH_EXE = 'pwsh.exe';
/** Windows PowerShell 5.1 — always present, always the last resort. */
const LEGACY_POWERSHELL_EXE = 'powershell.exe';

let cachedShellInfo: ShellInfo | null = null;

export type WindowsShellPreference = 'auto' | 'gitbash' | 'powershell' | 'niubash';
let windowsShellPreference: WindowsShellPreference = 'auto';

/**
 * Set the user's Windows shell preference (settings general.windowsShell).
 * 'auto' keeps the historical behavior: Git Bash when installed, then
 * niubash, then PowerShell. Resets the cached resolution so changes apply
 * to the next spawn.
 */
export function configureWindowsShellPreference(pref: unknown): void {
    const next: WindowsShellPreference = pref === 'powershell' || pref === 'gitbash' || pref === 'niubash' ? pref : 'auto';
    if (next !== windowsShellPreference) {
        windowsShellPreference = next;
        cachedShellInfo = null;
    }
}

/**
 * Get Git Bash path by inferring from PATH without synchronously spawning
 * `where.exe` in Electron's main process.
 */
function getGitBashFromPath(): string | null {
    for (const directory of (process.env.PATH || '').split(path.delimiter).filter(Boolean)) {
        for (const name of ['git.exe', 'git.cmd']) {
            const gitPath = path.join(directory, name);
            if (!fs.existsSync(gitPath)) continue;
            // gitPath: C:\Program Files\Git\cmd\git.exe
            // bashPath: C:\Program Files\Git\bin\bash.exe
            const gitDir = path.dirname(path.dirname(gitPath));
            const bashPath = path.join(gitDir, 'bin', 'bash.exe');
            if (fs.existsSync(bashPath)) return bashPath;
        }
    }
    return null;
}

/**
 * Get Git Bash path by checking common installation locations
 */
function getGitBashFromCommonPaths(): string | null {
    const possiblePaths = [
        path.join(process.env.ProgramFiles || 'C:\\Program Files', 'Git', 'bin', 'bash.exe'),
        path.join(process.env['ProgramFiles(x86)'] || 'C:\\Program Files (x86)', 'Git', 'bin', 'bash.exe'),
        path.join(process.env.LOCALAPPDATA || '', 'Programs', 'Git', 'bin', 'bash.exe'),
        'C:\\Program Files\\Git\\bin\\bash.exe',
        'C:\\Program Files (x86)\\Git\\bin\\bash.exe',
    ];

    for (const p of possiblePaths) {
        if (p && fs.existsSync(p)) return p;
    }

    return null;
}

/**
 * Get Git Bash path on Windows
 * Priority: PATH inference > Common paths
 */
export function getWindowsGitBashPath(): string | null {
    return getGitBashFromPath() || getGitBashFromCommonPaths();
}

/**
 * Get the niubash path on Windows: `niu.exe` as found on PATH first (the
 * setup.exe and winget installers put the install directory on PATH, and
 * Scoop's shim lives on PATH too), then the installers' usual locations.
 * niubash resolves the winuxcmd tools it bundles relative to its own
 * executable, so the bare `niu.exe` is all a spawn needs — no PATH entry
 * for the bundled tree is required.
 *
 * `env` and `exists` are injectable so the resolution order is testable off
 * Windows; production callers use the defaults.
 */
export function getWindowsNiubashPath(
    env: Record<string, string | undefined> = process.env,
    exists: (file: string) => boolean = fs.existsSync
): string | null {
    for (const directory of (env.PATH || '').split(path.delimiter).filter(Boolean)) {
        const candidate = path.join(directory, NIU_EXE);
        if (exists(candidate)) return candidate;
    }
    const commonPaths = [
        path.join(env.LOCALAPPDATA || '', 'Programs', 'Niubash', NIU_EXE),
        path.join(env.ProgramFiles || 'C:\\Program Files', 'Niubash', NIU_EXE),
        path.join(env['ProgramFiles(x86)'] || 'C:\\Program Files (x86)', 'Niubash', NIU_EXE),
    ];
    for (const p of commonPaths) {
        if (p && exists(p)) return p;
    }
    return null;
}

/**
 * Resolve the PowerShell executable on Windows. PowerShell 7 (`pwsh.exe`) is
 * a separate install that never replaces the built-in Windows PowerShell 5.1
 * (`powershell.exe`), so spawning `powershell.exe` by name silently ignores a
 * user's PowerShell 7 even when it is on PATH. Prefer `pwsh.exe` — first as
 * found on PATH (honours the user's own choice, including the MSIX/Store
 * alias under WindowsApps), then the MSI/winget default locations — and fall
 * back to `powershell.exe`, which every supported Windows ships with.
 *
 * `env` and `exists` are injectable so the resolution order is testable off
 * Windows; production callers use the defaults.
 */
export function getWindowsPowerShellPath(env: NodeJS.ProcessEnv = process.env, exists: (file: string) => boolean = fs.existsSync): string {
    for (const directory of (env.PATH || '').split(path.delimiter).filter(Boolean)) {
        const candidate = path.join(directory, PWSH_EXE);
        if (exists(candidate)) return candidate;
    }
    const commonPaths = [
        path.join(env.ProgramFiles || 'C:\\Program Files', 'PowerShell', '7', PWSH_EXE),
        path.join(env.ProgramFiles || 'C:\\Program Files', 'PowerShell', '7-preview', PWSH_EXE),
        path.join(env['ProgramFiles(x86)'] || 'C:\\Program Files (x86)', 'PowerShell', '7', PWSH_EXE),
        path.join(env.LOCALAPPDATA || '', 'Microsoft', 'WindowsApps', PWSH_EXE),
    ];
    for (const p of commonPaths) {
        if (p && exists(p)) return p;
    }
    return LEGACY_POWERSHELL_EXE;
}

/**
 * Whether a resolved shell path is PowerShell 7+ (`pwsh`) rather than the
 * built-in Windows PowerShell 5.1. Drives the syntax guidance in the system
 * prompt (`&&` / `||` chaining only exists in 7+).
 */
export function isPwsh(shellPath: string): boolean {
    return path.basename(shellPath).toLowerCase() === PWSH_EXE;
}

/**
 * Check if Git Bash is available on Windows
 */
export function isGitBashAvailable(): boolean {
    if (process.platform !== 'win32') return false;
    return getWindowsGitBashPath() !== null;
}

/**
 * Get the appropriate shell for the current platform
 * - macOS/Linux: Uses system bash or user's default shell
 * - Windows: Prefers Git Bash, then niubash, and falls back to PowerShell
 *   (pwsh 7+ when installed, otherwise Windows PowerShell 5.1)
 */
export function getShellInfo(): ShellInfo {
    if (cachedShellInfo) return cachedShellInfo;

    if (process.platform === 'win32') {
        const powershell: ShellInfo = {
            path: getWindowsPowerShellPath(),
            // Load the user's profile, like bash's `-l`: fnm/volta/conda and
            // similar tools put themselves on PATH from it.
            args: ['-Command'],
            type: 'powershell',
        };
        if (windowsShellPreference === 'powershell') {
            cachedShellInfo = powershell;
            return cachedShellInfo;
        }
        if (windowsShellPreference === 'niubash') {
            const niuPath = getWindowsNiubashPath();
            if (niuPath) {
                cachedShellInfo = {
                    path: niuPath,
                    args: ['-l', '-c'], // login shell, command
                    type: 'bash',
                };
                return cachedShellInfo;
            }
            // niubash preferred but not installed — resolve as 'auto' below.
        }
        const gitBashPath = getWindowsGitBashPath();
        if (gitBashPath) {
            cachedShellInfo = {
                path: gitBashPath,
                args: ['-l', '-c'], // login shell, command
                type: 'bash',
            };
        } else if (windowsShellPreference === 'auto') {
            // 'auto' prefers a bash-family shell over PowerShell: niubash
            // when Git Bash is absent. An explicit 'gitbash' preference
            // keeps its historical PowerShell fallback.
            const niuPath = getWindowsNiubashPath();
            cachedShellInfo = niuPath
                ? {
                      path: niuPath,
                      args: ['-l', '-c'], // login shell, command
                      type: 'bash',
                  }
                : powershell;
        } else {
            // Git Bash unavailable (or 'gitbash' preferred but missing) —
            // PowerShell is the dependable fallback.
            cachedShellInfo = powershell;
        }
    } else {
        // macOS or Linux
        cachedShellInfo = {
            path: getPosixShell(),
            args: ['-l', '-c'], // login shell, command
            type: 'bash',
        };
    }

    return cachedShellInfo;
}

/**
 * Get the shell path for interactive terminal sessions
 * - macOS/Linux: User's default shell
 * - Windows: the same choice as tool commands (settings general.windowsShell)
 */
export function getInteractiveShell(): string {
    if (process.platform === 'win32') {
        return getShellInfo().path;
    }
    return getPosixShell();
}

/** Shells that take the sh/bash syntax the model writes (`a && b`, `$(…)`, `VAR=x cmd`, `2>&1`). */
const POSIX_SHELLS = new Set(['bash', 'zsh', 'sh', 'dash', 'ksh', 'mksh', 'oksh', 'ash', 'yash', 'posh']);

/**
 * The shell tool commands and the agent's exec sessions run on macOS/Linux:
 * $SHELL when it speaks sh syntax, else bash. A fish, nu, xonsh or elvish
 * login shell (Discord: tangcuyu) parsed every command first and failed on
 * valid bash; those users get bash (or sh where there is no bash), and
 * terminal.shell still picks what their own terminal tabs run.
 */
export function getPosixShell(
    env: Record<string, string | undefined> = process.env,
    exists: (file: string) => boolean = fs.existsSync
): string {
    const sh = (env.SHELL || '').trim();
    if (sh && POSIX_SHELLS.has(path.posix.basename(sh).replace(/^-/, ''))) return sh;
    for (const p of ['/bin/bash', '/usr/bin/bash', '/usr/local/bin/bash', '/opt/homebrew/bin/bash']) {
        if (exists(p)) return p;
    }
    return '/bin/sh';
}

/**
 * The shell a terminal tab a person opens runs with no terminal.shell: their
 * own login shell, fish or nu included ($SHELL, else the account's), not
 * getPosixShell's sh-syntax pick for the agent's commands, which gave a fish
 * user macOS's bash 3.2 (Discord: littlepoint).
 */
export function getUserShell(
    env: Record<string, string | undefined> = process.env,
    isExec: (file: string) => boolean = file => isExecutableFile(file, process.platform),
    accountShell: () => string | undefined = () => os.userInfo().shell ?? undefined
): string {
    const sh = (env.SHELL || '').trim();
    if (sh && path.posix.isAbsolute(sh) && isExec(sh)) return sh;
    try {
        const a = accountShell();
        if (a && path.posix.isAbsolute(a) && isExec(a)) return a;
    } catch {
        /* no account entry */
    }
    return getPosixShell(env);
}

/** settings terminal.shell: the program a new terminal tab runs, '' for the default. */
let terminalShellPreference = '';

/**
 * Set the user's interactive shell (settings terminal.shell). Only the
 * terminal tabs a person opens use it; tool commands and the agent's own
 * exec sessions keep the detected shell, whose syntax they rely on.
 */
export function configureTerminalShell(pref: unknown): void {
    terminalShellPreference = typeof pref === 'string' ? pref.trim() : '';
}

const isExecutableFile = (file: string, platform: NodeJS.Platform): boolean => {
    try {
        if (!fs.statSync(file).isFile()) return false;
        if (platform !== 'win32') fs.accessSync(file, fs.constants.X_OK);
        return true;
    } catch {
        return false;
    }
};

/**
 * Where a configured shell is: an absolute (or ~) path that is an
 * executable file, or a bare name (pwsh, cmd, fish) found on PATH, with
 * PATHEXT on Windows. null when it is not there, so the caller falls back.
 * The desktop app's Settings → Terminal note checks the same way.
 */
export function resolveTerminalShell(
    pref: string,
    env: NodeJS.ProcessEnv = process.env,
    platform: NodeJS.Platform = process.platform,
    isExec: (file: string) => boolean = file => isExecutableFile(file, platform)
): string | null {
    let p = pref.trim().replace(/^(["'])(.*)\1$/, '$2');
    if (!p) return null;
    const p2 = platform === 'win32' ? path.win32 : path.posix;
    const home = env.HOME || env.USERPROFILE || '';
    if (home && (p === '~' || p.startsWith('~/') || p.startsWith('~\\'))) p = home + p.slice(1);
    const exts =
        platform === 'win32' && !p2.extname(p)
            ? [
                  '',
                  ...(env.PATHEXT || '.COM;.EXE;.BAT;.CMD')
                      .split(';')
                      .filter(Boolean)
                      .map(e => e.toLowerCase()),
              ]
            : [''];
    const tryFile = (file: string) => {
        for (const ext of exts) if (isExec(file + ext)) return file + ext;
        return null;
    };
    if (p2.isAbsolute(p) || p.includes('/') || (platform === 'win32' && p.includes('\\'))) {
        return p2.isAbsolute(p) ? tryFile(p) : null;
    }
    const pathVar = env.PATH ?? env.Path ?? '';
    for (const dir of pathVar.split(platform === 'win32' ? ';' : ':').filter(Boolean)) {
        const hit = tryFile(p2.join(dir, p));
        if (hit) return hit;
    }
    return null;
}

let warnedShell = '';

/**
 * The shell a terminal tab the user opens runs: settings terminal.shell
 * when it resolves, else the default (getUserShell; Windows: getInteractiveShell), with a warning
 * once per bad value.
 */
export function getTerminalShell(): string {
    const pref = terminalShellPreference;
    if (pref) {
        const hit = resolveTerminalShell(pref);
        if (hit) return hit;
        if (warnedShell !== pref) {
            warnedShell = pref;
            console.warn(`[Terminal] terminal.shell "${pref}" was not found or is not executable; using the default shell`);
        }
    }
    return process.platform === 'win32' ? getInteractiveShell() : getUserShell();
}

/**
 * Clear the cached shell info (useful for testing or after installing Git)
 */
export function clearShellCache(): void {
    cachedShellInfo = null;
}
