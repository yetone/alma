import { describe, expect, it, vi } from 'vitest';
import {
    rememberedInScope,
    backgroundWorkspaceMatches,
    backgroundTurnSettings,
    applicableTurnSettings,
    captureInteractiveTurnSettings,
    inheritTurnSettings,
    interactiveTurnSettingsUpdate,
} from './turnSettingsInheritance';

const interactive = { toolKeys: ['Bash', 'Read', 'Edit'], enabledMCPServerIds: ['github'], reasoningEffort: 'xhigh' as const, fastMode: false };

describe('captureInteractiveTurnSettings', () => {
    it('remembers what a renderer-submitted turn carried', () => {
        expect(captureInteractiveTurnSettings({ ...interactive, source: 'app' })).toEqual(interactive);
    });

    it('does not capture or fill a delegated thread send', () => {
        const delegated = { source: 'thread-send', toolKeys: [], enabledMCPServerIds: [] };
        expect(captureInteractiveTurnSettings(delegated)).toBeNull();
        expect(inheritTurnSettings(delegated, interactive)).toBe(delegated);
    });

    it('ignores cron, bot, plugin and channel selections', () => {
        for (const source of ['cron', 'dispatch', 'telegram', 'heartbeat', 'bot-room', 'scheduled-send', 'plugin']) {
            expect(captureInteractiveTurnSettings({ ...interactive, source })).toBeNull();
        }
    });

    it('synchronizes a restriction from a read-only or no-tools client turn as empty settings', () => {
        const empty = { toolKeys: [], enabledMCPServerIds: [] };
        expect(interactiveTurnSettingsUpdate({ ...interactive, source: 'app', readOnly: true })).toEqual(empty);
        expect(interactiveTurnSettingsUpdate({ ...interactive, source: 'app', noTools: true })).toEqual(empty);
        expect(interactiveTurnSettingsUpdate({ ...interactive, source: 'thread-send', noTools: true })).toBeNull();
    });

    it('ignores turns without a tool selection, no-tools turns and automated turns', () => {
        expect(captureInteractiveTurnSettings({ reasoningEffort: 'high' })).toBeNull();
        expect(captureInteractiveTurnSettings({ ...interactive, noTools: true })).toBeNull();
        expect(captureInteractiveTurnSettings({ ...interactive, source: 'background-resume' })).toBeNull();
        expect(captureInteractiveTurnSettings(undefined)).toBeNull();
    });
});

describe('inheritTurnSettings', () => {
    it('gives a background-resume turn the same tools and effort as the turn before it', () => {
        const out = inheritTurnSettings({ source: 'background-resume', userMessageMetadata: { automated: true } }, interactive);
        expect(out).toMatchObject({ ...interactive, source: 'background-resume', userMessageMetadata: { automated: true } });
    });

    it('covers steering follow-ups, loop, goal, restart-recovery and personal follow-up turns too', () => {
        for (const source of ['steering-followup', 'loop', 'goal', 'recovery', 'personal-followup']) {
            expect(inheritTurnSettings({ source }, interactive)?.toolKeys).toEqual(interactive.toolKeys);
        }
    });

    it('keeps whatever the automated caller set itself', () => {
        const out = inheritTurnSettings({ source: 'loop', toolKeys: ['WebSearch'], reasoningEffort: 'low' as const }, interactive);
        expect(out?.toolKeys).toEqual(['WebSearch']);
        expect(out?.reasoningEffort).toBe('low');
        expect(out?.enabledMCPServerIds).toEqual(['github']);
    });

    it('leaves interactive, channel and no-tools turns alone', () => {
        const app = { source: 'app', toolKeys: ['Read'] };
        expect(inheritTurnSettings(app, interactive)).toBe(app);
        const discord = { source: 'discord' };
        expect(inheritTurnSettings(discord, interactive)).toBe(discord);
        const noTools = { source: 'background-resume', noTools: true };
        expect(inheritTurnSettings(noTools, interactive)).toBe(noTools);
    });

    it('leaves a read-only background turn restricted', () => {
        const opts = { source: 'background-resume', readOnly: true };
        expect(captureInteractiveTurnSettings({ ...opts, toolKeys: ['Read'] })).toBeNull();
        expect(inheritTurnSettings(opts, interactive)).toBe(opts);
    });

    it('is a no-op when nothing was remembered', () => {
        const opts = { source: 'background-resume' };
        expect(inheritTurnSettings(opts, null)).toBe(opts);
    });
});

describe('applicableTurnSettings', () => {
    const policy = { workspaceId: 'test-project', workspaceHostId: '', savedTools: null, defaultSelection: 'auto' };
    const cached = { settings: { toolKeys: ['__auto__'], enabledMCPServerIds: [] }, policy, capturedAt: 1 };
    const incoming = { ...cached, threadId: 'target', capturedAt: 2 };

    it('accepts the resolved Auto handoff for the claim target and keeps an empty MCP selection', () => {
        expect(applicableTurnSettings('target', policy, null, incoming)).toEqual(cached.settings);
        expect(applicableTurnSettings('other-thread', policy, null, incoming)).toBeNull();
    });

    it('does not apply an old handoff to a different workspace or a newer tool choice', () => {
        expect(applicableTurnSettings('target', { ...policy, workspaceId: 'other' }, cached, incoming)).toBeNull();
        expect(applicableTurnSettings('target', { ...policy, workspaceHostId: 'remote-host' }, cached, incoming)).toBeNull();
        expect(applicableTurnSettings('target', { ...policy, savedTools: [] }, cached, incoming)).toEqual({ toolKeys: [] });
        expect(applicableTurnSettings('target', { ...policy, defaultSelection: 'none' }, cached, incoming)).toEqual({ toolKeys: [] });
    });

    it('cannot bind an older Auto selection to a newly restricted saved picker', () => {
        for (const tools of [[], ['Read']]) {
            const restricted = { ...policy, savedTools: tools };
            expect(applicableTurnSettings('target', restricted, null, { ...incoming, policy: restricted })).toEqual({
                toolKeys: tools,
                enabledMCPServerIds: [],
            });
        }
    });

    it('uses a newer interactive choice in Node before an older Go choice', () => {
        const remembered = { settings: { toolKeys: [] }, policy, capturedAt: 3 };
        expect(applicableTurnSettings('target', policy, remembered, incoming)).toEqual(remembered.settings);
    });

    it('keeps caller restrictions when the handoff carried wider settings', () => {
        const fallback = applicableTurnSettings('target', policy, null, {
            ...incoming,
            settings: { toolKeys: ['__auto__'], enabledMCPServerIds: ['other-server'] },
        });
        const explicit = { source: 'background-resume', toolKeys: ['Read'], enabledMCPServerIds: [] };
        expect(inheritTurnSettings(explicit, fallback)).toMatchObject(explicit);
        const empty = { ...explicit, toolKeys: [] };
        expect(inheritTurnSettings(empty, fallback)).toMatchObject(empty);
    });

    it('recovers persisted Auto without guessing when the thread had no saved selection', () => {
        expect(applicableTurnSettings('target', { ...policy, savedTools: '__auto__' })).toEqual({ toolKeys: ['__auto__'] });
        expect(applicableTurnSettings('target', policy)).toBeNull();
    });
});

describe('backgroundTurnSettings', () => {
    const policy = { workspaceId: 'w', workspaceHostId: 'h', savedTools: null, defaultSelection: 'auto' };
    const auto = { threadId: 't', policy, capturedAt: 10, settings: { toolKeys: ['__auto__'], enabledMCPServerIds: ['p'] } };
    const closed = { toolKeys: [], enabledMCPServerIds: [] };
    it('accepts a scoped current selection, including a newer explicit revocation', () => {
        expect(backgroundTurnSettings('t', policy, auto)).toEqual(auto.settings);
        expect(backgroundTurnSettings('t', policy, { ...auto, settings: closed, capturedAt: 11 }, auto)).toEqual(closed);
    });
    it('does not inherit MCP tools from a manual picker when the foreground chose Auto', () => {
        const savedTools = [
            'Bash',
            'plugin--example--look__up',
            'server-a__read',
            'server-b__write',
            'server__b__write',
            'ToolSearch',
            'run_script',
            'mcp_list_resources',
            'mcp_read_resource',
        ];
        const manual = { ...policy, savedTools };
        const incoming = { ...auto, policy: manual, settings: { ...auto.settings, enabledMCPServerIds: ['server__a'] } };
        const expected = { toolKeys: ['Bash', 'plugin--example--look__up'], enabledMCPServerIds: [] };
        expect(backgroundTurnSettings('t', manual, incoming)).toEqual(expected);
        expect(applicableTurnSettings('t', manual, incoming)).toEqual(expected);
        expect(incoming.settings).toEqual({ toolKeys: ['__auto__'], enabledMCPServerIds: ['server__a'] });

        const explicit = { toolKeys: ['server-a__read'], enabledMCPServerIds: ['server__a'] };
        expect(backgroundTurnSettings('t', manual, { ...incoming, settings: explicit })).toEqual(explicit);
    });

    it('rejects stale or conflicting settings and does not revive old local tools on failure', () => {
        expect(backgroundTurnSettings('t', policy, null, auto)).toEqual(closed);
        for (const capturedAt of [10, 11]) {
            expect(backgroundTurnSettings('t', policy, auto, { ...auto, settings: closed, capturedAt })).toEqual(closed);
        }
        expect(backgroundTurnSettings('t', policy, { ...auto, capturedAt: NaN })).toEqual(closed);
    });
    it('rechecks thread, workspace, host, picker and default after reading from Go', () => {
        expect(backgroundTurnSettings('other', policy, auto)).toEqual(closed);
        expect(backgroundTurnSettings('t', null, auto)).toEqual(closed);
        for (const change of [{ workspaceId: 'different' }, { workspaceHostId: 'local' }, { savedTools: [] }, { defaultSelection: 'none' }]) {
            expect(backgroundTurnSettings('t', { ...policy, ...change }, auto)).toEqual(closed);
        }
        const read = { ...policy, savedTools: ['Read'] };
        expect(backgroundTurnSettings('t', read, { ...auto, policy: read })).toEqual({ toolKeys: ['Read'], enabledMCPServerIds: [] });
    });
});

it('requires the same execution binding on both sides of the private bridge read', () => {
    const a = { workspaceId: 'a', workspaceHostId: 'remote', savedTools: null, defaultSelection: 'auto' };
    const b = { ...a, workspaceId: 'b' };
    const check = (before: typeof a, after: typeof a) => backgroundWorkspaceMatches(before, after, 'a', 'remote', '/work', '/work');
    expect(check(a, a)).toBe(true);
    expect(check(a, b)).toBe(false);
    expect(check(b, b)).toBe(false);
    expect(check(a, { ...a, workspaceHostId: 'other' })).toBe(false);
    expect(backgroundWorkspaceMatches(a, a, 'a', 'remote', '/work', '/moved')).toBe(false);
    expect(backgroundWorkspaceMatches(a, a, 'a', null, '/work', '/work')).toBe(false);
});

it.each([{ savedTools: ['Read'] }, { defaultSelection: 'none' }])('continues a background resume in its workspace after a tool policy change %j', change => {
    const before = { workspaceId: 'w', workspaceHostId: 'host', savedTools: null, defaultSelection: 'auto' };
    const after = { ...before, ...change };
    const previous = {
        threadId: 't',
        policy: before,
        capturedAt: 1,
        settings: { toolKeys: ['__auto__'], enabledMCPServerIds: ['old-server'] },
    };
    expect(backgroundWorkspaceMatches(before, after, 'w', 'host', '/work', '/work')).toBe(true);
    expect(backgroundTurnSettings('t', after, previous)).toEqual({ toolKeys: [], enabledMCPServerIds: [] });
});

it('forgets a wider local choice after a background resume sees a different policy', () => {
    const policy = { workspaceId: 'w', workspaceHostId: '', defaultSelection: 'auto', savedTools: null };
    const cache = new Map([['t', { policy, capturedAt: 10, settings: interactive }]]);
    expect(rememberedInScope(cache, 't', policy)?.settings).toEqual(interactive);
    expect(rememberedInScope(cache, 't', { ...policy, savedTools: [] })).toBeUndefined();
    const restored = applicableTurnSettings('t', policy, rememberedInScope(cache, 't', policy));
    expect(restored).toBeNull();
    expect(inheritTurnSettings({ source: 'goal' }, restored)).toEqual({ source: 'goal' });
});

it('keeps a verified empty decision across a later Node goal, without promoting cold or foreign data', () => {
    const policy = { workspaceId: 'w', workspaceHostId: '', defaultSelection: 'auto', savedTools: '__auto__' };
    const old = { policy, capturedAt: 1, settings: interactive };
    const revocation = { threadId: 't', policy, capturedAt: 2, settings: { toolKeys: [], enabledMCPServerIds: [] } };
    const remember = vi.fn();
    backgroundTurnSettings('t', policy, { ...revocation, capturedAt: 0 }, undefined, remember);
    backgroundTurnSettings('other', policy, revocation, undefined, remember);
    backgroundTurnSettings('t', policy, revocation, { ...old, capturedAt: 3 }, remember);
    expect(remember).not.toHaveBeenCalled();
    for (const local of [old, undefined]) {
        remember.mockClear();
        backgroundTurnSettings('t', policy, revocation, local, remember);
        expect(remember).toHaveBeenCalledTimes(1);
        const next = applicableTurnSettings('t', policy, remember.mock.calls[0][0]);
        expect(inheritTurnSettings({ source: 'goal' }, next)).toMatchObject(revocation.settings);
    }
});
