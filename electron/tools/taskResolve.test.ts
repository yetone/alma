import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, describe, expect, it, vi } from 'vitest';

const local = vi.hoisted(() => ({
    subagents: true,
    profile: null as null | { id: string; name: string; executionMode: string; model?: string; reasoningEffort?: string },
    boundary: null as string | null,
    model: null as object | null,
    roleModels: undefined as undefined | Record<string, { model: string; enabled: boolean; provider: string }>,
    provider: null as null | Record<string, unknown>,
    modelBoundary: null as string | null,
}));

vi.mock('./managedAgents', () => ({
    subagentsEnabled: () => local.subagents,
    resolveManagedAgentProfile: () => local.profile,
    getManagedAgentsSettings: () => ({ ...createDefaultManagedAgentsSettings(), subagents: local.subagents, roleModels: local.roleModels }),
}));
vi.mock('../projectCard', () => ({
    checkAgentAgainstBoundary: () => local.boundary,
    checkModelAgainstBoundary: () => local.modelBoundary,
}));
vi.mock('../plugins/providerRegistry', () => ({ providerRegistry: { isPluginProvider: () => false } }));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getProviderByIdFromDatabaseOnly: (id: string) =>
            id === 'role' ? local.provider : id === 'agy' ? { type: 'acp', enabled: true } : id === 'agyoff' ? { type: 'acp', enabled: false } : null,
        getSettings: () => null,
    },
}));
vi.mock('../ai-model', () => ({ getAIModelByProviderId: async () => local.model }));

import { createDefaultManagedAgentsSettings } from '../../shared/lib/managedAgents';
import { checkRoleResume, checkRoleTask, roleProviderDigest } from './roleModels';
import { resolveTaskInputs, useGoTaskResolve } from './taskResolve';

function answer(body: unknown, status = 200) {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify(body), { status }));
    vi.stubGlobal('fetch', fetchMock);
    useGoTaskResolve('http://go', 's3cret');
    return fetchMock;
}

afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    useGoTaskResolve('', '');
    Object.assign(local, { subagents: true, profile: null, boundary: null, model: null, roleModels: undefined, provider: null, modelBoundary: null });
});

describe('resolveTaskInputs', () => {
    it('resolves locally without the Go bridge', async () => {
        local.model = {};
        await expect(resolveTaskInputs({ subagent_type: 'Explore', model: ' a:b ' })).resolves.toEqual({
            managedAgent: null,
            subagentType: 'Explore',
            model: 'a:b',
            fromCaller: true,
        });
        await expect(resolveTaskInputs({ agent_id: 'nope' })).rejects.toThrow('Managed agent "nope" is unavailable or disabled.');
        // A model the caller made up runs on the conversation's model (Discord: Lifesign).
        await expect(resolveTaskInputs({ model: 'gpt' })).resolves.toEqual({
            managedAgent: null,
            subagentType: undefined,
            model: undefined,
            fromCaller: false,
        });
    });

    it('keeps an enabled ACP agent asked for by name (Discord: watsonldac)', async () => {
        await expect(resolveTaskInputs({ model: 'agy:gemini-helium' })).resolves.toMatchObject({
            model: 'agy:gemini-helium',
            fromCaller: true,
        });
        await expect(resolveTaskInputs({ model: 'agyoff:gemini-helium' })).resolves.toMatchObject({ model: undefined, fromCaller: false });
    });

    it("throws Go's error text and sends the call's inputs", async () => {
        const fetchMock = answer({ error: 'Managed agent "x" is unavailable or disabled.' });
        await expect(resolveTaskInputs({ agent_id: 'x', model: 'm', threadId: 't' })).rejects.toThrow('Managed agent "x" is unavailable or disabled.');
        const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
        expect(url).toBe('http://go/__alma_go/task/resolve');
        expect((init.headers as Record<string, string>)['X-Alma-Go-Secret']).toBe('s3cret');
        expect(JSON.parse(init.body as string)).toEqual({ agentId: 'x', model: 'm', threadId: 't' });
    });

    it("maps Go's result and logs an ignored model", async () => {
        const log = vi.spyOn(console, 'log').mockImplementation(() => {});
        answer({
            result: {
                subagentType: 'coder',
                model: 'p:q',
                fromCaller: false,
                managedAgent: { id: 'dev', name: 'Dev', executionMode: 'coder', reasoningEffort: null },
            },
        });
        await expect(resolveTaskInputs({ agent_id: 'dev', model: 'a:b' })).resolves.toEqual({
            managedAgent: { id: 'dev', name: 'Dev', executionMode: 'coder', reasoningEffort: undefined },
            subagentType: 'coder',
            model: 'p:q',
            fromCaller: false,
        });
        expect(log).toHaveBeenCalledWith('[Task] Agent "dev" is pinned to "p:q"; ignoring requested model "a:b"');
    });

    it('falls back to Node on a fallback answer or a failed request', async () => {
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        local.subagents = false;
        answer({ fallback: 'taskresolve: node' });
        await expect(resolveTaskInputs({})).rejects.toThrow('Sub-agents are turned off');
        answer({}, 500);
        await expect(resolveTaskInputs({})).rejects.toThrow('Sub-agents are turned off');
    });

    it('takes a built-in subagent type passed as agent_id as subagent_type', async () => {
        await expect(resolveTaskInputs({ agent_id: 'alma-guide' })).resolves.toEqual({
            managedAgent: null,
            subagentType: 'alma-guide',
            model: undefined,
            fromCaller: false,
        });
        const fetchMock = answer({ result: { subagentType: 'Explore', model: null, fromCaller: false, managedAgent: null } });
        await resolveTaskInputs({ agent_id: 'Explore', threadId: 't' });
        const sent = JSON.parse((fetchMock.mock.calls[0] as unknown as [string, RequestInit])[1].body as string);
        expect(sent.agentId).toBeUndefined();
        expect(sent.subagentType).toBe('Explore');
    });

    it('resolves a built-in subagent type case-insensitively and resolves user file-based subagents', async () => {
        await expect(resolveTaskInputs({ agent_id: 'explore' })).resolves.toEqual({
            managedAgent: null,
            subagentType: 'Explore',
            model: undefined,
            fromCaller: false,
        });

        const home = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-taskresolve-home-'));
        const prevHome = process.env.HOME;
        const prevCfg = process.env.CLAUDE_CONFIG_DIR;
        try {
            process.env.HOME = home;
            process.env.CLAUDE_CONFIG_DIR = '';
            const agentsDir = path.join(home, '.claude', 'agents');
            fs.mkdirSync(agentsDir, { recursive: true });
            fs.writeFileSync(path.join(agentsDir, 'auditor.md'), '---\nname: sec-auditor\ndescription: Audits auth\n---\nAudit tokens.\n');
            await expect(resolveTaskInputs({ agent_id: 'sec-auditor' })).resolves.toEqual({
                managedAgent: { id: 'sec-auditor', name: 'sec-auditor', executionMode: 'general-purpose', reasoningEffort: undefined, model: undefined },
                subagentType: 'general-purpose',
                model: undefined,
                fromCaller: false,
            });
        } finally {
            if (prevHome === undefined) delete process.env.HOME;
            else process.env.HOME = prevHome;
            if (prevCfg === undefined) delete process.env.CLAUDE_CONFIG_DIR;
            else process.env.CLAUDE_CONFIG_DIR = prevCfg;
            fs.rmSync(home, { recursive: true, force: true });
        }
    });
});

describe('role models', () => {
    const provider = {
        name: 'Role',
        type: 'custom',
        baseURL: 'https://example.test/v1',
        apiFormat: 'openai-chat',
        enabled: true,
        models: ['m'],
        availableModels: [],
    };
    const bind = (role: string, over = {}) => {
        local.provider = provider;
        local.model = {};
        local.roleModels = { [role]: { model: 'role:m', enabled: true, provider: roleProviderDigest(provider), ...over } };
    };
    const developer = { id: 'developer', name: 'Developer', executionMode: 'coder' };

    // The same vector is in desktop-native/internal/app/settings_agents_roles_test.go.
    it('digests a provider as the desktop app does', () => {
        expect(roleProviderDigest({ type: 'custom', baseURL: ' https://example.test/v1// ', apiFormat: 'openai-chat' })).toBe(
            '11ec6b83789dd0b40d860f652f3c22449de50b6d1a4045d4d34c60d7019df4e3'
        );
        expect(roleProviderDigest(provider)).toBe(roleProviderDigest({ ...provider, baseURL: 'https://example.test/v1/' }));
    });

    it("runs the role's model without asking Go, whatever the call asked for", async () => {
        const go = answer({ error: 'Go was asked' });
        vi.spyOn(console, 'log').mockImplementation(() => {});
        local.profile = developer;
        bind('implement');
        await expect(resolveTaskInputs({ agent_id: 'developer', model: 'agy:other' })).resolves.toMatchObject({
            role: 'implement',
            subagentType: 'coder',
            model: 'role:m',
            fromCaller: false,
        });
        bind('advise');
        await expect(resolveTaskInputs({ agent_id: 'independent-advisor' })).resolves.toMatchObject({
            role: 'advise',
            subagentType: 'advisor',
            model: 'role:m',
        });
        expect(go).not.toHaveBeenCalled();
    });

    it('refuses what it cannot run as confirmed', async () => {
        local.profile = developer;
        const run = () => resolveTaskInputs({ agent_id: 'developer' });
        bind('implement', { model: 'role:gone' });
        await expect(run()).rejects.toThrow('is not enabled for its provider');
        // Still in the provider's catalogue, but never enabled or switched off since.
        bind('implement');
        local.provider = { ...provider, models: [], availableModels: [{ id: 'm', name: 'M' }] };
        await expect(run()).rejects.toThrow('is not enabled for its provider');
        bind('implement', { provider: '' });
        await expect(run()).rejects.toThrow('confirmed again');
        bind('implement');
        local.provider = { ...provider, baseURL: 'https://elsewhere.test/v1' };
        await expect(run()).rejects.toThrow('confirmed again');
        local.provider = { ...provider, enabled: false };
        await expect(run()).rejects.toThrow('is disabled');
        local.provider = null;
        await expect(run()).rejects.toThrow('no longer exists');
        bind('implement', { model: 'agy:gemini-helium' });
        await expect(run()).rejects.toThrow('ACP agent');
        bind('implement');
        local.model = null;
        await expect(run()).rejects.toThrow('signed out');
        bind('implement');
        local.modelBoundary = 'Project says no.';
        await expect(run()).rejects.toThrow('Project says no.');
        local.modelBoundary = null;
        local.boundary = 'outside the project boundary';
        await expect(run()).rejects.toThrow('outside the project boundary');
        local.boundary = null;
        local.subagents = false;
        await expect(run()).rejects.toThrow();
    });

    it('takes an enabled model whose id holds a colon', async () => {
        local.profile = developer;
        bind('implement', { model: 'role:vendor/m:free' });
        local.provider = { ...provider, models: ['vendor/m:free'] };
        await expect(resolveTaskInputs({ agent_id: 'developer' })).resolves.toMatchObject({ model: 'role:vendor/m:free' });
    });

    it('refuses an Extra Body that could change more than tuning', async () => {
        local.profile = developer;
        const run = (role: 'implement' | 'advise', extraBody: unknown) => {
            bind(role);
            local.provider = { ...provider, availableModels: [{ id: 'm', name: 'M', extraBody: JSON.stringify(extraBody) }] };
            return resolveTaskInputs({ agent_id: role === 'advise' ? 'independent-advisor' : 'developer' });
        };
        const refused: Array<[unknown, string]> = [
            [{ model: 'other' }, 'model'],
            [{ tools: [] }, 'tools'],
            [{ tool_choice: 'auto' }, 'tool_choice'],
            [{ messages: [] }, 'messages'],
            [{ temperature: 0.2, instructions: 'x' }, 'instructions'],
            [{ reasoning: { model: 'other' } }, 'reasoning.model'],
        ];
        const tuning = { temperature: 0.2, top_p: 0.9, reasoning: { effort: 'low' }, chat_template_kwargs: { enable_thinking: false } };
        for (const role of ['implement', 'advise'] as const) {
            for (const [extraBody, field] of refused) await expect(run(role, extraBody)).rejects.toThrow(`sets "${field}"`);
            await expect(run(role, tuning)).resolves.toMatchObject({ role, model: 'role:m' });
        }
        // An output limit is harmless for an agent, but would lift the advisor's cap.
        await expect(run('implement', { max_tokens: 9000 })).resolves.toMatchObject({ model: 'role:m' });
        await expect(run('advise', { max_tokens: 9000 })).rejects.toThrow('sets "max_tokens"');
    });

    it('checks a task again before it runs or resumes', async () => {
        const task = { agentRole: 'implement' as const, agentProfileId: 'developer', model: 'role:m', subagentType: 'coder' as const };
        bind('implement');
        await expect(checkRoleTask(task)).resolves.toBeUndefined();
        await expect(checkRoleResume(task)).resolves.toBeUndefined();
        await expect(checkRoleTask({ ...task, model: 'role:old' })).rejects.toThrow('changed since');
        await expect(checkRoleTask({ ...task, subagentType: 'advisor' })).rejects.toThrow('does not match');
        await expect(checkRoleResume({ ...task, agentRole: undefined })).rejects.toThrow('not started under this role');
        await expect(checkRoleResume(task, { agentId: 'designer' })).rejects.toThrow('not started under this role');
        bind('implement', { enabled: false });
        await expect(checkRoleTask(task)).rejects.toThrow('switched off');
        await expect(checkRoleTask({ ...task, agentRole: undefined, subagentType: 'advisor' })).rejects.toThrow('only runs through its role');
        await expect(checkRoleTask({ ...task, agentRole: undefined })).resolves.toBeUndefined();
    });
});
