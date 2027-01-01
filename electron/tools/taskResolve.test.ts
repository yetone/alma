import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, describe, expect, it, vi } from 'vitest';

const local = vi.hoisted(() => ({
    subagents: true,
    profile: null as null | { id: string; name: string; executionMode: string; model?: string; reasoningEffort?: string },
    boundary: null as string | null,
    model: null as object | null,
}));

vi.mock('./managedAgents', () => ({
    subagentsEnabled: () => local.subagents,
    resolveManagedAgentProfile: () => local.profile,
}));
vi.mock('../projectCard', () => ({
    checkAgentAgainstBoundary: () => local.boundary,
    checkModelAgainstBoundary: () => null,
}));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getProviderByIdFromDatabaseOnly: (id: string) =>
            id === 'agy' ? { type: 'acp', enabled: true } : id === 'agyoff' ? { type: 'acp', enabled: false } : null,
        getSettings: () => null,
    },
}));
vi.mock('../ai-model', () => ({ getAIModelByProviderId: async () => local.model }));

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
    Object.assign(local, { subagents: true, profile: null, boundary: null, model: null });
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
