import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { goTaskOp } from '../go-task-bridge';
import { resolveTaskInputs, useGoTaskResolve, type TaskResolveInput } from './taskResolve';

const fixture = vi.hoisted(() => ({
    callerThread: 'caller-thread',
    executionThread: 'execution-thread',
    pin: undefined as string | undefined,
    models: undefined as string[] | undefined,
    agents: ['reviewer'] as string[],
}));

vi.mock('./managedAgents', () => ({
    subagentsEnabled: () => true,
    resolveManagedAgentProfile: (id: string) =>
        id === 'reviewer' ? { id, name: 'Reviewer', executionMode: 'general-purpose', model: fixture.pin } : null,
}));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getThreadById: (id: string) => (id === fixture.callerThread ? { workspaceId: 'project' } : null),
        getWorkspaceById: (id: string) =>
            id === 'project'
                ? { id, name: 'Synthetic', projectConfig: JSON.stringify({ restricted: { models: fixture.models, agents: fixture.agents } }) }
                : null,
        getProviderByIdFromDatabaseOnly: () => null,
    },
}));
vi.mock('../ai-model', () => ({
    getAIModelByProviderId: async (provider: string, model: string) =>
        provider === 'test' && ['allowed', 'other'].includes(model) ? {} : null,
}));
vi.mock('./fileSubagents', () => ({ findBuiltinSubagent: () => null, findFileSubagent: () => null }));
vi.mock('../agentsMd', () => ({}));
vi.mock('../references/registry', () => ({}));
vi.mock('../projectFolders', () => ({}));
vi.mock('./toolHooks', () => ({ toolHooksContext: { getContext: () => ({ threadId: fixture.callerThread }) } }));
vi.mock('./subagentContext', () => ({ getSubagentExecutionInfo: () => ({ threadId: fixture.executionThread }) }));
vi.mock('./agentCrewService', () => ({ getParentAgentTaskIdFromContext: () => undefined }));
vi.mock('./utils', () => ({ getWorkspaceRoot: () => '/synthetic' }));
vi.mock('./taskManager', () => ({}));
vi.mock('./agentExecutor', () => ({}));
vi.mock('../go-task-run', () => ({}));
vi.mock('./foregroundTaskPromotion', () => ({}));

const allowed = 'test:allowed';
const other = 'test:other';
const modelError = (model: string) => `Project "Synthetic" only allows these models: ${allowed}. Requested: ${model}.`;
const fetchReply = vi.fn<typeof fetch>();

beforeEach(() => {
    fixture.pin = undefined;
    fixture.models = [allowed];
    fixture.agents = ['reviewer'];
    fetchReply.mockReset().mockRejectedValue(new Error('Unexpected fetch in synthetic test'));
    vi.stubGlobal('fetch', fetchReply);
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'warn').mockImplementation(() => {});
});

afterEach(() => {
    useGoTaskResolve('', '');
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
});

describe.each(['Node Task', 'Node Go-begin resolver', 'Node with Go result'] as const)('%s project model boundary', route => {
    async function resolve(input: TaskResolveInput, model: string | null, fromCaller: boolean) {
        if (route === 'Node Go-begin resolver') {
            const result = await goTaskOp('begin', { input, resolve: true });
            if (result.error) throw new Error(String(result.error));
            return result.resolved;
        }
        if (route === 'Node with Go result') {
            fetchReply.mockResolvedValueOnce(new Response(JSON.stringify({
                result: {
                    subagentType: 'general-purpose', model, fromCaller,
                    managedAgent: input.agent_id
                        ? { id: input.agent_id, name: 'Reviewer', executionMode: 'general-purpose', reasoningEffort: null }
                        : null,
                },
            })));
            useGoTaskResolve('http://synthetic.invalid', 'fixture');
        }
        return resolveTaskInputs({ ...input, threadId: fixture.callerThread });
    }

    it('rejects a disallowed caller model for an allowed named agent', async () => {
        await expect(resolve({ agent_id: 'reviewer', model: ` ${other} ` }, other, true)).rejects.toThrow(modelError(other));
    });

    it('rejects the disallowed role pin even when the caller requests an allowed model', async () => {
        fixture.pin = other;
        await expect(resolve({ agent_id: 'reviewer', model: allowed }, other, false)).rejects.toThrow(modelError(other));
    });

    it('accepts the allowed role pin when it takes precedence over the caller model', async () => {
        fixture.pin = allowed;
        await expect(resolve({ agent_id: 'reviewer', model: other }, allowed, false)).resolves.toMatchObject({ model: allowed, fromCaller: false });
    });

    it('accepts an allowed caller model for an unpinned role', async () => {
        await expect(resolve({ agent_id: 'reviewer', model: allowed }, allowed, true)).resolves.toMatchObject({ model: allowed, fromCaller: true });
    });

    it.each([
        { label: 'no model restriction', models: undefined },
        { label: 'an empty model list', models: [] },
    ])('keeps model selection open with $label', async ({ models }) => {
        fixture.models = models;
        await expect(resolve({ agent_id: 'reviewer', model: other }, other, true)).resolves.toMatchObject({ model: other, fromCaller: true });
    });

    it.each(['invalid', 'test:unavailable'])('inherits for an invalid or unavailable caller model (%s)', async model => {
        const result = await resolve({ agent_id: 'reviewer', model }, null, false);
        expect(result).toMatchObject({ fromCaller: false });
        expect((result as { model?: string }).model).toBeUndefined();
    });

    it('rejects a disallowed caller model for a Task without agent_id', async () => {
        await expect(resolve({ subagent_type: 'general-purpose', model: other }, other, true)).rejects.toThrow(modelError(other));
    });

    it('accepts an allowed caller model for a Task without agent_id', async () => {
        await expect(resolve({ subagent_type: 'general-purpose', model: allowed }, allowed, true)).resolves.toMatchObject({ model: allowed, fromCaller: true });
    });
});

it('preserves disallowed agent_id refusal in both Node resolvers', async () => {
    fixture.agents = ['another-agent'];
    const input = { agent_id: 'reviewer', model: allowed };
    const error = 'Project "Synthetic" only allows delegation to: another-agent.';
    await expect(resolveTaskInputs({ ...input, threadId: fixture.callerThread })).rejects.toThrow(error);
    const result = await goTaskOp('begin', { input, resolve: true });
    expect(result.error).toContain(error);
});
