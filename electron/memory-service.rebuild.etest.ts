import Database from 'better-sqlite3';
import { expect, it, vi } from 'vitest';
import { MemoryService, type RebuildProgress } from './memory-service';
import { networkFetch } from './network';

vi.mock('./network', () => ({ networkFetch: vi.fn() }));

it('reports a skipped embedding, keeps the other vectors and clears the error on retry', async () => {
    const sqlite = new Database(':memory:');
    try {
        sqlite.exec('CREATE TABLE chat_threads (id TEXT PRIMARY KEY)');
        const service = new MemoryService();
        await service.initialize(sqlite);
        const insert = sqlite.prepare("INSERT INTO memories (id, content, metadata, created_at, updated_at) VALUES (?, ?, '{}', 'c', 'u')");
        for (const id of ['a', 'b', 'c', 'd']) insert.run(id, id);

        const ok = () => Response.json({ data: [{ embedding: [1, 2] }] });
        vi.mocked(networkFetch)
            .mockResolvedValueOnce(ok())
            .mockResolvedValueOnce(new Response('bad input', { status: 400 }))
            .mockImplementation(async () => ok());
        const provider = { type: 'openai', model: 'test-model' } as const;
        const progress: RebuildProgress[] = [];
        const result = await service.rebuildEmbeddings(provider, step => progress.push({ ...step }));
        const error = 'Embedding rebuild incomplete: 1 of 4 memories failed';
        const vectors = () => sqlite.prepare('SELECT memory_id FROM memory_embeddings ORDER BY memory_id').pluck().all();
        expect(vectors()).toEqual(['a', 'c', 'd']);
        expect(service.getStoredEmbeddingModel()).toBe(provider.model);
        expect(result).toEqual({ success: false, error });
        expect(service.getRebuildProgress()).toEqual({ status: 'error', total: 4, current: 4, error });
        expect(progress.at(-1)).toEqual(service.getRebuildProgress());

        expect(await service.rebuildEmbeddings(provider)).toEqual({ success: true });
        expect(vectors()).toEqual(['a', 'b', 'c', 'd']);
        expect(service.getRebuildProgress()).toEqual({ status: 'completed', total: 4, current: 4 });
    } finally {
        sqlite.close();
    }
});
