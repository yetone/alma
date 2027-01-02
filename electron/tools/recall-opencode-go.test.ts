import { assert, describe, expect, it, vi } from 'vitest';
import { isEmbeddingCapableProvider as sharedCanEmbed } from '../../shared/lib/provider-constants';
import { isEmbeddingCapableProvider } from '../database-schema';
import { memoryService } from '../memory-service';
import { getEmbeddingProvider } from './recall';

const { getAllProviders, networkFetch } = vi.hoisted(() => ({ getAllProviders: vi.fn(), networkFetch: vi.fn() }));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getAllProviders,
        getSettings: () => ({ settingsData: JSON.stringify({ memory: { embeddingModel: 'go1:gemini-embedding-2' } }) }),
    },
}));
vi.mock('../network', () => ({ networkFetch }));

describe('OpenCode Go memory embeddings', () => {
    it('is available to both the server and the shared provider catalog', () => {
        expect(isEmbeddingCapableProvider('opencode-go')).toBe(true);
        expect(sharedCanEmbed('opencode-go')).toBe(true);
    });

    const endpoint = 'https://opencode.ai/inference/go/openai/v1';
    it.each([
        [undefined, endpoint],
        ['https://opencode.ai/inference/go/v1/', endpoint],
        ['https://opencode.ai/zen/go/v1', endpoint],
        ['https://proxy.example/v1/', 'https://proxy.example/v1'],
    ])('embeds with the selected model and base %s', async (baseURL, expected) => {
        getAllProviders.mockReturnValue([{ id: 'go1', type: 'opencode-go', enabled: true, apiKey: 'test', baseURL }]);
        const provider = getEmbeddingProvider();
        assert.isNotNull(provider);
        expect(provider.type).toBe('openai');
        networkFetch.mockResolvedValueOnce(Response.json({ data: [{ embedding: [0.25] }] }));
        expect(await memoryService.generateEmbedding('hello', provider)).toEqual([0.25]);
        expect(networkFetch).toHaveBeenLastCalledWith(`${expected}/embeddings`, {
            method: 'POST',
            headers: expect.objectContaining({ Authorization: 'Bearer test' }),
            body: JSON.stringify({ input: 'hello', model: 'gemini-embedding-2' }),
        });
    });
});
