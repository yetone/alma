import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Memory } from './database-schema';
import { MemorySleepService } from './memory-sleep-service';

const { generateText, generateEmbedding, addMemory, archiveMemories } = vi.hoisted(() => ({
    generateText: vi.fn(),
    generateEmbedding: vi.fn(),
    addMemory: vi.fn(),
    archiveMemories: vi.fn(),
}));
vi.mock('ai', () => ({ generateText }));
vi.mock('./memory-service', () => ({ memoryService: { generateEmbedding, addMemory, archiveMemories } }));
vi.mock('./database-sqlite', () => ({ databaseService: {} }));
vi.mock('./tool-model', () => ({ getMemoryToolModel: () => ({ model: 'test:merge' }) }));
vi.mock('./ai-model', () => ({ getAIModelByProviderId: () => ({}) }));
vi.mock('./tools/recall', () => ({ getEmbeddingProvider: () => ({ model: 'test-embedding' }) }));

const cluster: Memory[] = ['a', 'b'].map(id => ({
    id,
    content: `Synthetic fact ${id}`,
    metadata: {},
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    threadId: null,
    messageId: null,
    userId: null,
}));

function propose(deleteIds: string[], contents: string[]) {
    generateText.mockResolvedValue({
        text: JSON.stringify({ delete: deleteIds, synthesize: contents.map(content => ({ content, durability: 'permanent' })) }),
    });
}

describe('MemorySleepService Layer 3 archive', () => {
    beforeEach(() => {
        vi.resetAllMocks();
        propose(['a', 'b'], ['Combined fact']);
        generateEmbedding.mockResolvedValue([1, 0]);
        addMemory.mockResolvedValue({ id: 'combined' });
        archiveMemories.mockImplementation((ids: string[]) => ids.length);
    });

    it('keeps all originals when the only synthesis cannot be embedded', async () => {
        generateEmbedding.mockRejectedValueOnce(new Error('embedding unavailable'));
        const count = await new MemorySleepService()['runLayer3Merge'](cluster, 'run');
        expect(generateEmbedding).toHaveBeenCalledWith('Combined fact', { model: 'test-embedding' });
        expect(addMemory).not.toHaveBeenCalled();
        expect(archiveMemories).not.toHaveBeenCalled();
        expect(count).toBe(0);
    });

    it('archives into the successfully written synthesis', async () => {
        expect(await new MemorySleepService()['runLayer3Merge'](cluster, 'run')).toBe(2);
        expect(archiveMemories).toHaveBeenCalledWith(['a', 'b'], 'llm_merge', 'run', 'combined');
    });

    it('uses a successful synthesis even if another synthesis fails', async () => {
        propose(['a', 'b'], ['First synthesis', 'Second synthesis']);
        generateEmbedding.mockRejectedValueOnce(new Error('embedding unavailable'));
        expect(await new MemorySleepService()['runLayer3Merge'](cluster, 'run')).toBe(2);
        expect(addMemory).toHaveBeenCalledTimes(1);
        expect(archiveMemories).toHaveBeenCalledWith(['a', 'b'], 'llm_merge', 'run', 'combined');
    });

    it('archives a duplicate into the remaining original', async () => {
        propose(['b'], []);
        expect(await new MemorySleepService()['runLayer3Merge'](cluster, 'run')).toBe(1);
        expect(archiveMemories).toHaveBeenCalledWith(['b'], 'llm_merge', 'run', 'a');
    });

    it('previews the proposed archives without writing or embedding a synthesis', async () => {
        const service = new MemorySleepService();
        service['dryRunReport'] = { archiveProposed: [], synthesisProposed: [], examined: 0, inputTokens: 0, outputTokens: 0 };
        expect(await service['runLayer3Merge'](cluster, 'run')).toBe(2);
        expect(service['dryRunReport'].archiveProposed.map(({ id, mergedInto }) => [id, mergedInto])).toEqual([
            ['a', 'preview-1'],
            ['b', 'preview-1'],
        ]);
        expect(generateEmbedding).not.toHaveBeenCalled();
        expect(addMemory).not.toHaveBeenCalled();
        expect(archiveMemories).not.toHaveBeenCalled();
    });
});
