import { beforeEach, describe, expect, it, vi } from 'vitest';

const env = vi.hoisted(() => ({
    memory: {} as Record<string, unknown>,
    getMemoryToolModel: vi.fn(async () => ({ model: 'p:mem' })),
    getAIModelByProviderId: vi.fn(async () => null),
}));
vi.mock('./memory-service', () => ({ memoryService: {} }));
vi.mock('./database-sqlite', () => ({
    databaseService: { getSettings: () => ({ settingsData: JSON.stringify({ memory: env.memory }) }) },
}));
vi.mock('./tool-model', () => ({ getMemoryToolModel: env.getMemoryToolModel }));
vi.mock('./ai-model', () => ({ getAIModelByProviderId: env.getAIModelByProviderId }));
vi.mock('./tools/recall', () => ({ getEmbeddingProvider: vi.fn() }));
vi.mock('./headless/electron-shim', () => ({ app: { isPackaged: false, getAppPath: () => process.cwd() } }));

import { MemorySleepService } from './memory-sleep-service';

const merge = () => (new MemorySleepService() as unknown as { runLayer3Merge: (c: unknown[], run: string) => Promise<number> }).runLayer3Merge([], 'run');

describe("Memory Sleep's model", () => {
    beforeEach(() => vi.clearAllMocks());

    it('is its own when one is picked, with no need of a tool model', async () => {
        env.memory = { toolModel: 'p:mem', sleep: { model: 'q:strong:thinking' } };
        await merge();
        expect(env.getAIModelByProviderId).toHaveBeenCalledWith('q', 'strong:thinking');
        expect(env.getMemoryToolModel).not.toHaveBeenCalled();
    });

    it('keeps a plugin provider id intact when picked', async () => {
        env.memory = { toolModel: 'p:mem', sleep: { model: 'plugin:auth:codex:gpt-5.4' } };
        await merge();
        expect(env.getAIModelByProviderId).toHaveBeenCalledWith('plugin:auth:codex', 'gpt-5.4');
        expect(env.getMemoryToolModel).not.toHaveBeenCalled();
    });

    it.each([
        ['never picked', { llmEnabled: true }],
        ['cleared', { model: '' }],
    ])('is the memory tool model when %s', async (_, sleep) => {
        env.memory = { toolModel: 'p:mem', sleep };
        await merge();
        expect(env.getAIModelByProviderId).toHaveBeenCalledWith('p', 'mem');
    });
});
