import { generateText } from 'ai';
import { expect, it, vi } from 'vitest';
import { getAIModel } from './ai-model';

const send = vi.hoisted(() => vi.fn());
vi.mock('./network', async importOriginal => ({
    ...(await importOriginal<typeof import('./network')>()),
    networkFetch: send,
}));
vi.mock('./database-sqlite', () => ({ databaseService: { getSettings: () => null } }));
vi.mock('./plugins/providerRegistry', () => ({ providerRegistry: {} }));
vi.mock('./copilot-service', () => ({ copilotService: {}, COPILOT_REQUEST_HEADERS: {}, createCopilotFetch: vi.fn() }));
vi.mock('./claude-subscription-service', () => ({ claudeSubscriptionService: {} }));

it('uses Responses for a custom auxiliary model without dropping its prefix or overrides', async () => {
    const id = 'auto/deepseek-v4.1-flash';
    const model = await getAIModel(
        {
            type: 'custom',
            name: 'fixture',
            apiKey: 'fake',
            baseURL: 'http://127.0.0.1:1/v1',
            apiFormat: 'openai-responses',
            availableModels: [{ id, extraBody: '{"extra":true}' }],
        } as Parameters<typeof getAIModel>[0],
        id
    );
    send.mockResolvedValueOnce(
        Response.json({
            id: 'r',
            created_at: 1,
            model: id,
            output: [{ type: 'message', id: 'msg', role: 'assistant', content: [{ type: 'output_text', text: 'title', annotations: [] }] }],
            usage: { input_tokens: 4, output_tokens: 1 },
        })
    );
    const result = await generateText({ model, prompt: 'synthetic', maxRetries: 0 });
    expect(result.text).toBe('title');
    const [url, init] = send.mock.calls[0];
    expect(String(url)).toBe('http://127.0.0.1:1/v1/responses');
    expect(JSON.parse(init.body)).toMatchObject({ model: id, extra: true, input: expect.any(Array) });
});
