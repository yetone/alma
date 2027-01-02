import { beforeEach, describe, expect, it, vi } from 'vitest';

const state = vi.hoisted(() => ({ answer: '' }));
const memory = vi.hoisted(() => ({
    generateEmbedding: vi.fn(async () => [1, 0]),
    addMemory: vi.fn(async (_content: string) => ({ id: 's1' })),
    deleteMemory: vi.fn(() => true),
    archiveMemories: vi.fn((ids: string[]) => ids.length),
}));
vi.mock('./memory-service', () => ({ memoryService: memory }));
vi.mock('./database-sqlite', () => ({ databaseService: {} }));
vi.mock('./tool-model', () => ({ getMemoryToolModel: vi.fn(async () => ({ model: 'p:m' })) }));
vi.mock('./ai-model', () => ({ getAIModelByProviderId: vi.fn(async () => ({})) }));
vi.mock('./tools/recall', () => ({ getEmbeddingProvider: vi.fn(() => ({ id: 'p' })) }));
vi.mock('./headless/electron-shim', () => ({ app: { isPackaged: false, getAppPath: () => process.cwd() } }));
vi.mock('ai', async original => ({
    ...(await original<typeof import('ai')>()),
    generateText: vi.fn(async () => ({ text: state.answer })),
}));

import { MemorySleepService } from './memory-sleep-service';

describe('memory sleep merges that add no useful memory (#1719)', () => {
    beforeEach(() => {
        vi.clearAllMocks();
        let n = 0;
        memory.addMemory.mockImplementation(async () => ({ id: 's' + ++n }));
    });

    it.each([
        { name: 'no originals archived', del: [], synth: ['combined'], added: [], archived: [], into: undefined },
        { name: 'more syntheses than repeated deletes', del: ['a', 'a'], synth: ['one', 'two'], added: [], archived: [], into: undefined },
        { name: 'repeats a remaining memory', del: ['a', 'c'], synth: ['content   b'], added: [], archived: ['a', 'c'], into: 'b' },
        { name: 'repeats within synthesis', del: ['a', 'c'], synth: ['combined', 'combined' + String.fromCharCode(10)], added: ['combined'], archived: ['a', 'c'], into: 's1' },
        { name: 'valid merge', del: ['a', 'c', 'c'], synth: ['combined'], added: ['combined'], archived: ['a', 'c'], into: 's1' },
        { name: 'delete only', del: ['a'], synth: [], added: [], archived: ['a'], into: 'b' },
    ])('$name', async tc => {
        const cluster = ['a', 'b', 'c'].map(id => ({ id, content: 'content ' + id, metadata: {}, createdAt: '2026-05-01T00:00:00.000Z', updatedAt: '2026-05-01T00:00:00.000Z' }));
        state.answer = JSON.stringify({ delete: tc.del, synthesize: tc.synth.map(content => ({ content, durability: 'permanent' })) });
        const result = await (new MemorySleepService() as unknown as { runLayer3Merge: (c: unknown[], run: string) => Promise<number> }).runLayer3Merge(cluster, 'run');
        expect(memory.addMemory.mock.calls.map(c => c[0])).toEqual(tc.added);
        expect(result).toBe(tc.archived.length);
        if (tc.archived.length) expect(memory.archiveMemories).toHaveBeenCalledWith(tc.archived, 'llm_merge', 'run', tc.into);
        else expect(memory.archiveMemories).not.toHaveBeenCalled();
    });
});
