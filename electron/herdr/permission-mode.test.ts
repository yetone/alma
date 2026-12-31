import { describe, expect, it } from 'vitest';
import fs from 'fs';
import os from 'os';
import path from 'path';
import {
    applyPermissionMode,
    claudePermissionModeFromRaw,
    claudeSettingsPermissionMode,
    hasExplicitPermissionFlag,
    parseObservedPermissionMode,
    parsePermissionMode,
    permissionModeFromArgs,
    permissionModeFromArgv,
    readPiPermissionMode,
    supportsPermissionMode,
    writePiPermissionMode,
} from './permission-mode';
import { withSkipPermissions } from './task';
import { HerdrSleep } from './sleep';
import { restartAgent, type RestartDeps } from './restart';
import { HerdrLaunches, launchRequest } from './launch';

describe('permission-mode', () => {
    it('detects ask vs bypass across all 10 supported coding agents', () => {
        for (const agent of ['claude', 'codex', 'agy', 'pi', 'omp', 'opencode', 'gemini', 'grok', 'devin', 'amp']) {
            expect(supportsPermissionMode(agent)).toBe(true);
        }
        expect(supportsPermissionMode('bash')).toBe(false);
        expect(supportsPermissionMode('')).toBe(false);
        expect(parsePermissionMode('BYPASS')).toBe('bypass');
        expect(parsePermissionMode('ask')).toBe('ask');
        expect(parsePermissionMode('other')).toBeUndefined();

        expect(permissionModeFromArgv('claude', ['/path/claude', '--model', 'opus'])).toBe('ask');
        expect(permissionModeFromArgv('claude', ['/path/claude', '--dangerously-skip-permissions'])).toBe('bypass');
        expect(permissionModeFromArgv('claude', ['claude', '--permission-mode', 'bypassPermissions'])).toBe('bypass');
        expect(permissionModeFromArgv('claude', ['claude', '--permission-mode=dontAsk'])).toBe('bypass');
        expect(permissionModeFromArgv('claude', ['claude', '--permission-mode', 'auto'])).toBe('auto');
        expect(permissionModeFromArgv('claude', ['claude', '--permission-mode=auto'])).toBe('auto');
        expect(permissionModeFromArgv('claude', ['claude', '--permission-mode', 'plan'])).toBe('ask');
        expect(parsePermissionMode('auto')).toBeUndefined();
        expect(parseObservedPermissionMode('AUTO')).toBe('auto');
        expect(claudePermissionModeFromRaw('auto')).toBe('auto');
        expect(claudePermissionModeFromRaw('bypassPermissions')).toBe('bypass');
        expect(claudePermissionModeFromRaw('default')).toBe('ask');

        expect(permissionModeFromArgv('codex', ['codex', '-m', 'gpt-5'])).toBe('ask');
        expect(permissionModeFromArgv('codex', ['codex', '--dangerously-bypass-approvals-and-sandbox'])).toBe('bypass');
        expect(permissionModeFromArgv('codex', ['codex', '--yolo'])).toBe('bypass');
        expect(permissionModeFromArgv('codex', ['codex', '-a', 'never'])).toBe('bypass');
        expect(permissionModeFromArgv('codex', ['codex', '-c', 'approval_policy="never"'])).toBe('bypass');
        expect(permissionModeFromArgv('codex', ['codex', '--config=approval_policy=never'])).toBe('bypass');
        expect(permissionModeFromArgv('codex', ['codex', '-c', 'approval_policy=auto'])).toBe('ask');
        expect(permissionModeFromArgv('codex', ['codex', '--approve-for-me'])).toBe('auto');
        expect(permissionModeFromArgv('codex', ['codex', '-c', 'approvals_reviewer=auto_review'])).toBe('auto');
        expect(permissionModeFromArgv('codex', ['codex', '--config=approvals_reviewer=guardian_subagent'])).toBe('auto');
        expect(permissionModeFromArgv('codex', ['codex', '--approve-for-me', '--yolo'])).toBe('bypass');
        expect(permissionModeFromArgv('codex', ['codex', '--', '--approve-for-me'])).toBe('ask');

        expect(permissionModeFromArgv('agy', ['agy', '--model', 'gemini-4-neon'])).toBe('ask');
        expect(permissionModeFromArgv('agy', ['agy', '--dangerously-skip-permissions'])).toBe('bypass');
        expect(permissionModeFromArgv('agy', ['agy', '--mode', 'auto'])).toBe('bypass');
        expect(permissionModeFromArgv('agy', ['agy', '--mode=plan'])).toBe('ask');

        expect(permissionModeFromArgv('omp', ['omp', '--model', 'opus'])).toBe('bypass');
        expect(permissionModeFromArgv('omp', ['omp', '--auto-approve'])).toBe('bypass');
        expect(permissionModeFromArgv('omp', ['omp', '--approval-mode', 'always-ask'])).toBe('ask');
        expect(permissionModeFromArgv('omp', ['omp', '--approval-mode=write'])).toBe('ask');

        expect(permissionModeFromArgv('pi', ['pi', '--model', 'opus'])).toBe('ask');
        expect(permissionModeFromArgv('pi', ['pi', '--approve', '--model', 'opus'])).toBe('bypass');
        expect(permissionModeFromArgv('pi', ['pi', '--no-approve'])).toBe('ask');

        expect(permissionModeFromArgv('opencode', ['opencode', '--standalone'])).toBe('ask');
        expect(permissionModeFromArgv('opencode', ['opencode', '--auto'])).toBe('bypass');

        expect(permissionModeFromArgv('grok', ['grok', '-m', 'grok-4.7'])).toBe('ask');
        expect(permissionModeFromArgv('grok', ['grok', '--always-approve'])).toBe('bypass');
        expect(permissionModeFromArgv('grok', ['grok', '--permission-mode', 'bypassPermissions'])).toBe('bypass');

        expect(permissionModeFromArgv('devin', ['devin', '--model', 'opus'])).toBe('ask');
        expect(permissionModeFromArgv('devin', ['devin', '--permission-mode', 'dangerous'])).toBe('bypass');
        expect(permissionModeFromArgv('devin', ['devin', '--permission-mode=auto'])).toBe('ask');

        expect(permissionModeFromArgv('amp', ['amp', '-m', 'high'])).toBe('ask');
        expect(permissionModeFromArgv('amp', ['amp', '--dangerously-allow-all'])).toBe('bypass');

        expect(permissionModeFromArgv('gemini', ['gemini', '-m', 'gemini-3-pro'])).toBe('ask');
        expect(permissionModeFromArgv('gemini', ['gemini', '--yolo'])).toBe('bypass');
        expect(permissionModeFromArgv('gemini', ['gemini', '--approval-mode=yolo'])).toBe('bypass');
        expect(permissionModeFromArgs('bash', ['--model', 'opus'])).toBeUndefined();
    });

    it('rewrites flags cleanly when toggling ask <-> bypass for every agent', () => {
        expect(applyPermissionMode('claude', ['--model', 'opus'], 'bypass')).toEqual(['--dangerously-skip-permissions', '--model', 'opus']);
        expect(applyPermissionMode('claude', ['--dangerously-skip-permissions', '--model', 'opus', '--permission-mode', 'bypassPermissions'], 'ask')).toEqual([
            '--model',
            'opus',
        ]);
        expect(applyPermissionMode('claude', ['--permission-mode', 'auto', '--model', 'opus'], 'ask')).toEqual(['--model', 'opus']);
        expect(applyPermissionMode('claude', ['--permission-mode=auto', '--model', 'opus'], 'bypass')).toEqual([
            '--dangerously-skip-permissions',
            '--model',
            'opus',
        ]);
        expect(applyPermissionMode('codex', ['-m', 'gpt-5', '--full-auto', '--approve-for-me', '-a', 'on-request', '-s', 'workspace-write'], 'bypass')).toEqual([
            '--dangerously-bypass-approvals-and-sandbox',
            '-m',
            'gpt-5',
        ]);
        expect(
            applyPermissionMode(
                'codex',
                ['-m', 'gpt-5', '-c', 'approval_policy=auto', '--config=sandbox_mode=workspace-write', '-c', 'features.guardian_approval=true', '-c', 'model=o3'],
                'bypass'
            )
        ).toEqual(['--dangerously-bypass-approvals-and-sandbox', '-m', 'gpt-5', '-c', 'model=o3']);
        expect(
            applyPermissionMode(
                'codex',
                ['-c=approval_policy=auto', '--config', 'sandbox_mode=read-only', '-c=features.guardian_approval=true', '--config=model=gpt-5'],
                'bypass'
            )
        ).toEqual(['--dangerously-bypass-approvals-and-sandbox', '--config=model=gpt-5']);
        expect(
            applyPermissionMode('codex', ['--dangerously-bypass-approvals-and-sandbox', '--yolo', '-a', 'never', '-c', 'approval_policy=never', '-c', 'model=o3', '-m', 'gpt-5'], 'ask')
        ).toEqual(['-c', 'model=o3', '-m', 'gpt-5']);
        expect(
            applyPermissionMode(
                'codex',
                ['--approve-for-me', '-c', 'approvals_reviewer=auto_review', '-c', 'sandbox_mode=workspace-write', '-c', 'model=o3', '-m', 'gpt-5'],
                'ask'
            )
        ).toEqual(['-c', 'sandbox_mode=workspace-write', '-c', 'model=o3', '-m', 'gpt-5']);
        expect(applyPermissionMode('codex', ['-c', 'approvals_reviewer=auto_review', '-c', 'model=o3'], 'bypass')).toEqual([
            '--dangerously-bypass-approvals-and-sandbox',
            '-c',
            'model=o3',
        ]);
        expect(applyPermissionMode('agy', ['--model', 'm1', '--mode', 'plan'], 'bypass')).toEqual(['--dangerously-skip-permissions', '--model', 'm1']);
        expect(applyPermissionMode('agy', ['--dangerously-skip-permissions', '--mode', 'auto', '--model', 'm1'], 'ask')).toEqual(['--model', 'm1']);
        expect(applyPermissionMode('omp', ['--model', 'opus', '--approval-mode', 'always-ask'], 'bypass')).toEqual(['--auto-approve', '--model', 'opus']);
        expect(applyPermissionMode('omp', ['--auto-approve', '--yolo', '--model', 'opus'], 'ask')).toEqual(['--approval-mode', 'always-ask', '--model', 'opus']);
        expect(applyPermissionMode('pi', ['--model', 'opus'], 'bypass')).toEqual(['--approve', '--model', 'opus']);
        expect(applyPermissionMode('pi', ['--approve', '--model', 'opus'], 'ask')).toEqual(['--model', 'opus']);
        expect(applyPermissionMode('opencode', ['--standalone'], 'bypass')).toEqual(['--auto', '--standalone']);
        expect(applyPermissionMode('opencode', ['--auto', '--standalone'], 'ask')).toEqual(['--standalone']);
        expect(applyPermissionMode('grok', ['-m', 'grok-4.7', '--permission-mode', 'default'], 'bypass')).toEqual(['--always-approve', '-m', 'grok-4.7']);
        expect(applyPermissionMode('grok', ['--always-approve', '--permission-mode=bypassPermissions', '-m', 'grok-4.7'], 'ask')).toEqual(['-m', 'grok-4.7']);
        expect(applyPermissionMode('devin', ['--model', 'opus', '--permission-mode', 'auto'], 'bypass')).toEqual(['--permission-mode', 'dangerous', '--model', 'opus']);
        expect(applyPermissionMode('devin', ['--permission-mode', 'dangerous', '--model', 'opus'], 'ask')).toEqual(['--permission-mode', 'auto', '--model', 'opus']);
        expect(applyPermissionMode('amp', ['-m', 'high'], 'bypass')).toEqual(['--dangerously-allow-all', '-m', 'high']);
        expect(applyPermissionMode('amp', ['--dangerously-allow-all', '-m', 'high'], 'ask')).toEqual(['-m', 'high']);
        expect(applyPermissionMode('gemini', ['-m', 'g3', '--approval-mode', 'default'], 'bypass')).toEqual(['--yolo', '-m', 'g3']);
        expect(applyPermissionMode('gemini', ['-y', '--yolo', '--approval-mode=yolo', '-m', 'g3'], 'ask')).toEqual(['-m', 'g3']);
    });

    it('recognizes codex -c/--config permission overrides and --approve-for-me as explicit flags', () => {
        for (const args of [
            ['-c', 'approval_policy=auto'],
            ['-c=approval_policy=on-request'],
            ['--config', 'sandbox_mode=workspace-write'],
            ['--config=sandbox_mode=workspace-write'],
            ['-c', 'features.guardian_approval=true'],
            ['--config=features.guardian_approval=true'],
            ['-c', 'approvals_reviewer=auto_review'],
            ['--config=approvals_reviewer=guardian_subagent'],
            ['-c', '  APPROVAL_POLICY = auto '],
            ['--approve-for-me'],
        ]) {
            expect(hasExplicitPermissionFlag('codex', args)).toBe(true);
            expect(withSkipPermissions('codex', args)).toEqual(args);
        }
        for (const args of [
            ['-c', 'model=o3'],
            ['--config=model_reasoning_effort=high'],
            ['--', '-c', 'approval_policy=auto'],
            ['--', '--approve-for-me'],
        ]) {
            expect(hasExplicitPermissionFlag('codex', args)).toBe(false);
            expect(withSkipPermissions('codex', args)).toEqual(['--dangerously-bypass-approvals-and-sandbox', ...args]);
        }
    });

    it('persists local pi permission state without touching remote addresses', () => {
        const home = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-pi-perm-'));
        try {
            writePiPermissionMode('hc:t12', 'ask', home);
            expect(readPiPermissionMode('hc:t12', home)).toBe('ask');
            expect(readPiPermissionMode('t12', home)).toBe('ask');
            writePiPermissionMode('hc:t12', 'bypass', home);
            expect(readPiPermissionMode('hc:t12', home)).toBe('bypass');
            writePiPermissionMode('hc:box/t1', 'ask', home);
            expect(readPiPermissionMode('hc:box/t1', home)).toBeUndefined();
        } finally {
            fs.rmSync(home, { recursive: true, force: true });
        }
    });

    it('updates sleeping pane stored args and permission_mode in-place for claude, agy, pi, and omp', () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-perm-'));
        try {
            const sl = new HerdrSleep(path.join(dir, 'sleeping.json'));
            for (const [pane, agent] of [
                ['hc:t1', 'claude'],
                ['hc:t2', 'agy'],
                ['hc:t3', 'pi'],
                ['hc:t4', 'omp'],
            ] as const) {
                sl.add({
                    pane_id: pane,
                    tab_id: `hc:tab-${pane}`,
                    workspace_id: 'hc:ws1',
                    agent,
                    agent_session: { agent, kind: 'id', value: `s-${agent}` },
                    args: ['--model', 'opus'],
                    cwd: '/tmp',
                    terminal_title: 'Test',
                    slept_at: 1000,
                    asleep: true,
                });
            }
            expect(sl.permissionMode('hc:t1')).toBe('ask');
            expect(sl.permissionMode('hc:t2')).toBe('ask');
            expect(sl.permissionMode('hc:t3')).toBe('bypass');
            expect(sl.permissionMode('hc:t4')).toBe('bypass');

            sl.add({
                pane_id: 'hc:t5',
                tab_id: 'hc:tab-hc:t5',
                workspace_id: 'hc:ws1',
                agent: 'codex',
                agent_session: { agent: 'codex', kind: 'id', value: 's-codex' },
                args: ['--approve-for-me', '--model', 'gpt-5'],
                cwd: '/tmp',
                terminal_title: 'Codex auto',
                slept_at: 1000,
                asleep: true,
            });
            expect(sl.permissionMode('hc:t5')).toBe('auto');

            expect(sl.setPermissionMode('hc:t1', 'bypass')).toBe(true);
            expect(sl.permissionMode('hc:t1')).toBe('bypass');
            expect(sl.get('hc:t1')?.args).toEqual(['--dangerously-skip-permissions', '--model', 'opus']);
            expect(sl.setPermissionMode('hc:t1', 'ask')).toBe(true);
            expect(sl.get('hc:t1')?.args).toEqual(['--model', 'opus']);

            expect(sl.setPermissionMode('hc:t3', 'ask')).toBe(true);
            expect(sl.permissionMode('hc:t3')).toBe('ask');
            expect(sl.get('hc:t3')?.permission_mode).toBe('ask');

            expect(sl.setPermissionMode('hc:t4', 'ask')).toBe(true);
            expect(sl.permissionMode('hc:t4')).toBe('ask');
            expect(sl.get('hc:t4')?.args).toEqual(['--approval-mode', 'always-ask', '--model', 'opus']);

            expect(sl.setPermissionMode('hc:t5', 'ask')).toBe(true);
            expect(sl.permissionMode('hc:t5')).toBe('ask');
            expect(sl.get('hc:t5')?.args).toEqual(['--model', 'gpt-5']);
        } finally {
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });

    it('restarts live panes with updated permissionMode and preserves session resume for all agents', async () => {
        const cases: Array<{ agent: string; session?: string; argv: string[]; mode: 'ask' | 'bypass'; wantArgs: string[] }> = [
            { agent: 'claude', argv: ['claude', '--model', 'opus'], mode: 'bypass', wantArgs: ['--dangerously-skip-permissions', '--model', 'opus'] },
            {
                agent: 'codex',
                session: 'codex-auto',
                argv: ['codex', '--approve-for-me', '-c', 'approvals_reviewer=auto_review', '--model', 'gpt-5'],
                mode: 'ask',
                wantArgs: ['--model', 'gpt-5', 'resume', 'codex-auto'],
            },
            { agent: 'agy', session: 'agy-1', argv: ['agy', '--model', 'm1'], mode: 'bypass', wantArgs: ['--dangerously-skip-permissions', '--model', 'm1', '--resume', 'agy-1'] },
            { agent: 'pi', session: 'pi-1', argv: ['pi', '--approve', '--model', 'opus'], mode: 'ask', wantArgs: ['--model', 'opus', '--session', 'pi-1'] },
            { agent: 'omp', session: 'omp-1', argv: ['omp', '--auto-approve', '--model', 'opus'], mode: 'ask', wantArgs: ['--approval-mode', 'always-ask', '--model', 'opus', '--resume', 'omp-1'] },
            { agent: 'opencode', session: 'oc-1', argv: ['opencode', '--standalone'], mode: 'bypass', wantArgs: ['--auto', '--standalone', '--session', 'oc-1'] },
            { agent: 'grok', session: 'grok-1', argv: ['grok', '-m', 'grok-4.7'], mode: 'bypass', wantArgs: ['--always-approve', '-m', 'grok-4.7', '--resume', 'grok-1'] },
            { agent: 'devin', argv: ['devin', '--model', 'opus'], mode: 'bypass', wantArgs: ['--permission-mode', 'dangerous', '--model', 'opus'] },
            { agent: 'amp', argv: ['amp', '-m', 'high'], mode: 'bypass', wantArgs: ['--dangerously-allow-all', '-m', 'high'] },
            { agent: 'gemini', session: 'gem-1', argv: ['gemini', '-m', 'g3'], mode: 'bypass', wantArgs: ['--yolo', '-m', 'g3', '--resume', 'gem-1'] },
        ];
        for (const tc of cases) {
            const calls: { method: string; params: Record<string, unknown> }[] = [];
            const deps: RestartDeps = {
                async call(method, params) {
                    calls.push({ method, params: params as Record<string, unknown> });
                    if (method === 'pane.get') {
                        return {
                            pane: {
                                pane_id: 'hc:t2',
                                agent: tc.agent,
                                ...(tc.session && tc.agent !== 'opencode' ? { agent_session: { agent: tc.agent, kind: 'id', value: tc.session } } : {}),
                                foreground_cwd: '/tmp',
                            },
                        };
                    }
                    if (method === 'pane.process_info') {
                        return {
                            process_info: {
                                shell_pid: 10,
                                foreground_process_group_id: 10,
                                foreground_processes: [{ pid: 10, argv: tc.argv, cwd: '/tmp' }],
                            },
                        };
                    }
                    return { ok: true };
                },
                kill() {},
                async sleep() {},
            };
            await restartAgent(deps, 'hc:t2', undefined, {
                ...(tc.agent === 'opencode' && tc.session ? { sessionId: tc.session } : {}),
                permissionMode: tc.mode,
            });
            const start = calls.find(c => c.method === 'agent.start');
            expect(start?.params).toMatchObject({ kind: tc.agent, args: tc.wantArgs, permission_mode: tc.mode });
        }
    });

    it('applies explicit permission_mode override in launchRequest & HerdrLaunches', async () => {
        const req = launchRequest({ id: 'L1', workspace_id: 'w1', agent: 'omp', args: ['--model', 'opus'], permission_mode: 'ask', prompt: 'hi' });
        expect(typeof req).toBe('object');
        const started: Record<string, unknown>[] = [];
        const launches = new HerdrLaunches({
            async call(method, params) {
                if (method === 'tab.create') return { result: { pane_id: 'hc:t9' } };
                if (method === 'agent.start') started.push(params);
                return { result: { ok: true } };
            },
            notify() {},
            async sleep() {},
            randHex: () => 'abcd1234',
            now: () => 1000,
            // Even when global skipPermissions is ON, explicit permission_mode: 'ask' wins.
            skipPermissions: () => true,
        });
        await launches.ask(req as Exclude<typeof req, string>);
        expect(started[0]?.args).toEqual(['--approval-mode', 'always-ask', '--model', 'opus']);
        expect(started[0]?.permission_mode).toBe('ask');
    });

    it('detects Claude auto mode from settings layers, sleeping panes, and overrides settings default on ask switch', async () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-claude-auto-'));
        try {
            const cfg = path.join(dir, 'claude');
            const proj = path.join(dir, 'proj');
            fs.mkdirSync(cfg, { recursive: true });
            fs.mkdirSync(path.join(proj, '.claude'), { recursive: true });
            fs.writeFileSync(path.join(cfg, 'settings.json'), JSON.stringify({ permissions: { defaultMode: 'auto' } }));
            expect(claudeSettingsPermissionMode(cfg, proj, null)).toBe('auto');

            fs.writeFileSync(path.join(proj, '.claude', 'settings.json'), JSON.stringify({ permissions: { defaultMode: 'default' } }));
            expect(claudeSettingsPermissionMode(cfg, proj, null)).toBe('ask');

            fs.writeFileSync(path.join(proj, '.claude', 'settings.local.json'), JSON.stringify({ permissions: { defaultMode: 'bypassPermissions' } }));
            expect(claudeSettingsPermissionMode(cfg, proj, null)).toBe('bypass');

            const sl = new HerdrSleep(path.join(dir, 'sleep.json'));
            sl.add({
                pane_id: 'hc:t-auto',
                tab_id: 't-auto',
                workspace_id: 'w1',
                agent: 'claude',
                agent_session: { agent: 'claude', kind: 'id', value: 's-auto' },
                args: ['--permission-mode', 'auto', '--model', 'opus'],
                cwd: proj,
                terminal_title: 'Auto chat',
                slept_at: 1000,
                asleep: true,
            });
            expect(sl.permissionMode('hc:t-auto')).toBe('auto');
            expect(sl.setPermissionMode('hc:t-auto', 'ask')).toBe(true);
            expect(sl.permissionMode('hc:t-auto')).toBe('ask');
            expect(sl.get('hc:t-auto')?.args).toEqual(['--model', 'opus']);

            // Restarting a Claude pane to 'ask' when settings.json defaults to 'auto' passes --permission-mode default.
            const calls: { method: string; params: Record<string, unknown> }[] = [];
            const deps: RestartDeps = {
                async call(method, params) {
                    calls.push({ method, params: params as Record<string, unknown> });
                    if (method === 'pane.get') {
                        return {
                            pane: {
                                pane_id: 'hc:t-auto-live',
                                agent: 'claude',
                                agent_session: { agent: 'claude', kind: 'id', value: 'c-1' },
                                foreground_cwd: proj,
                            },
                        };
                    }
                    if (method === 'pane.process_info') {
                        return {
                            process_info: {
                                shell_pid: 10,
                                foreground_process_group_id: 10,
                                foreground_processes: [{ pid: 10, argv: ['claude', '--model', 'opus'], cwd: proj }],
                            },
                        };
                    }
                    return { ok: true };
                },
                kill() {},
                async sleep() {},
                claudeSettingsPerm: () => 'auto',
            };
            await restartAgent(deps, 'hc:t-auto-live', undefined, { permissionMode: 'ask' });
            const start = calls.find(c => c.method === 'agent.start');
            expect(start?.params).toMatchObject({
                kind: 'claude',
                args: ['--permission-mode', 'default', '--model', 'opus', '--resume', 'c-1'],
                permission_mode: 'ask',
            });
        } finally {
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });
});
