import { mkdtempSync, writeFileSync, chmodSync, rmSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { BUILTIN_ACP_AGENTS, acpAgentKeyEnv, buildAcpEnv, clearAcpProbeCaches, resolveAcpLaunch } from './acp-launch';
import { acpPermissionToolName } from './acp-permission-tool-name';

// CodeBuddy Code serves ACP itself: `codebuddy --acp` (X: @wsyfree).
describe('CodeBuddy ACP launch', () => {
    const savedPath = process.env.PATH;
    afterEach(() => {
        process.env.PATH = savedPath;
        clearAcpProbeCaches();
    });

    it.skipIf(process.platform === 'win32')('runs the newest @tencent-ai/codebuddy-code through npx when it is not installed', () => {
        process.env.PATH = mkdtempSync(path.join(os.tmpdir(), 'acp-empty-'));
        clearAcpProbeCaches();
        const launch = resolveAcpLaunch('codebuddy');
        expect(launch.launcher).toBe('npx');
        expect(launch.args).toEqual(['-y', '@tencent-ai/codebuddy-code@latest', '--acp']);
        expect(BUILTIN_ACP_AGENTS.codebuddy.installHint).toBe('npm install -g @tencent-ai/codebuddy-code');
    });

    it.skipIf(process.platform === 'win32')('runs the installed codebuddy with --acp', () => {
        const dir = mkdtempSync(path.join(os.tmpdir(), 'acp-codebuddy-'));
        const bin = path.join(dir, 'codebuddy');
        writeFileSync(bin, '#!/bin/sh\n');
        chmodSync(bin, 0o755);
        process.env.PATH = dir;
        clearAcpProbeCaches();
        const launch = resolveAcpLaunch('codebuddy', ['--acp']);
        expect(launch.launcher).toBe('local');
        expect(launch.args).toEqual(['--acp']);
    });

    it.skipIf(process.platform === 'win32')('falls back to npx when the installed binary goes away, and finds it again when reinstalled', () => {
        const dir = mkdtempSync(path.join(os.tmpdir(), 'acp-codebuddy-stale-'));
        const bin = path.join(dir, 'codebuddy');
        writeFileSync(bin, '#!/bin/sh\n');
        chmodSync(bin, 0o755);
        process.env.PATH = dir;
        clearAcpProbeCaches();
        expect(resolveAcpLaunch('codebuddy', ['--acp']).source).toBe('path');
        rmSync(bin);
        const gone = resolveAcpLaunch('codebuddy', ['--acp']);
        expect(gone.launcher).toBe('npx');
        expect(gone.source).toBe('npx:@tencent-ai/codebuddy-code');
        expect(gone.args).toEqual(['-y', '@tencent-ai/codebuddy-code@latest', '--acp']);
        writeFileSync(bin, '#!/bin/sh\n');
        chmodSync(bin, 0o755);
        expect(resolveAcpLaunch('codebuddy', ['--acp']).source).toBe('path');
    });

    it.runIf(process.platform === 'win32')('resolves a Windows .cmd shim through cmd.exe and falls back when it goes away', () => {
        const dir = mkdtempSync(path.join(os.tmpdir(), 'acp-codebuddy-win-'));
        const shim = path.join(dir, 'codebuddy.cmd');
        writeFileSync(shim, '@echo off\r\n');
        process.env.PATH = dir;
        process.env.PATHEXT = '.EXE;.CMD;.BAT;.COM';
        clearAcpProbeCaches();
        const launch = resolveAcpLaunch('codebuddy', ['--acp']);
        expect(launch.source).toBe('path');
        expect(launch.command.toLowerCase()).toBe('cmd.exe');
        expect(launch.args.map(a => a.toLowerCase())).toContain(shim.toLowerCase());
        rmSync(shim);
        expect(resolveAcpLaunch('codebuddy', ['--acp']).launcher).toBe('npx');
    });

    it('passes a key pasted on the provider as CODEBUDDY_API_KEY', () => {
        expect(acpAgentKeyEnv('codebuddy', ' ck-1 ')).toEqual({ CODEBUDDY_API_KEY: 'ck-1' });
        expect(buildAcpEnv('/usr/local/bin/codebuddy', acpAgentKeyEnv('codebuddy', 'ck-1'), ['--acp']).CODEBUDDY_API_KEY).toBe('ck-1');
        expect(acpAgentKeyEnv('codebuddy', '')).toBeUndefined();
        // What the app stores when no key was typed (GitHub: mindydora8023-prog).
        for (const cmd of ['codebuddy', 'commandcode', 'dsh', 'cursor-agent', 'agent']) expect(acpAgentKeyEnv(cmd, 'acp-provider')).toBeUndefined();
    });
});

describe('the name a permission card gives a tool', () => {
    it('is the title, else CodeBuddy\'s own name, else the kind', () => {
        expect(acpPermissionToolName({ title: 'Bash', kind: 'execute' })).toBe('Bash');
        expect(acpPermissionToolName({ _meta: { 'codebuddy.ai/toolName': 'Write' } })).toBe('Write');
        expect(acpPermissionToolName({ kind: 'edit', _meta: { 'codebuddy.ai/toolName': 3 } })).toBe('edit');
        expect(acpPermissionToolName({ _meta: null })).toBe('Unknown Tool');
    });
});
