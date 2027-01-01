import { mkdtempSync, rmSync, writeFileSync } from 'fs';
import os from 'os';
import path from 'path';
import { describe, expect, it } from 'vitest';
import { coreAgentOf, type CoreTerminal } from './core-snapshot';
import { agentsOnPath, parseShellProbe, shellProbeScript } from './installed-agents';
import { applyPermissionMode, permissionModeFromArgs } from './permission-mode';
import { keptFlags } from './restart';

// Dim Alpha is herdr's "dim" and runs as `dima` (GitHub: #998, #1704).
describe('Dim', () => {
    it('is recognized from its status and its programs', () => {
        for (const t of [{ status: { app: 'dim' } }, ...[['dima'], ['dimcode'], ['npx', 'dimcode-alpha@latest']].map(argv => ({ foreground: { argv } }))]) {
            expect(coreAgentOf({ address: 't1', ...t } as unknown as CoreTerminal)).toBe('dim');
        }
    });

    it.skipIf(process.platform === 'win32')('is installed when dima is on PATH', () => {
        const dir = mkdtempSync(path.join(os.tmpdir(), 'dim-'));
        try {
            writeFileSync(path.join(dir, 'dim'), '', { mode: 0o755 });
            expect(agentsOnPath(dir, 'linux').has('dim')).toBe(false);
            writeFileSync(path.join(dir, 'dima'), '', { mode: 0o755 });
            expect(agentsOnPath(dir, 'linux').has('dim')).toBe(true);
        } finally {
            rmSync(dir, { recursive: true, force: true });
        }
        expect(shellProbeScript()).toContain(' dima;');
        expect([...parseShellProbe('@@alma-agent:dima\n@@alma-agent:codex\n')].sort()).toEqual(['codex', 'dim']);
    });

    it('takes its permission presets', () => {
        const mode = (s: string) => permissionModeFromArgs('dim', s.split(' ').filter(Boolean));
        expect([mode(''), mode('--permission read-only'), mode('--permission auto-review'), mode('--permission=full-access')]).toEqual(['ask', 'ask', 'auto', 'bypass']);
        expect(applyPermissionMode('dim', ['--permission', 'full-access', '--model', 'm'], 'ask')).toEqual(['--permission', 'workspace-write', '--model', 'm']);
        expect(applyPermissionMode('dim', ['--model', 'm'], 'bypass')).toEqual(['--permission', 'full-access', '--model', 'm']);
        expect(applyPermissionMode('dim', ['--permission', 'read-only'], 'ask')).toEqual(['--permission', 'read-only']);
    });

    it('starts again with the flags it had', () => {
        expect(keptFlags('dim', ['node', '/opt/bin/dima', '--model', 'm', '--worktree', '-p', 'hello', '--resume', 'old'])).toEqual(['--model', 'm']);
    });
});
