import { readUIMessageStream, streamText, toUIMessageStream } from 'ai';
import { describe, expect, it } from 'vitest';
import { createOpenaiCompatible } from './copilot-provider';

// A gateway that serializes an empty `"tool_calls": []` on every streaming
// delta passes `delta.tool_calls != null`, so the old check ended the
// reasoning block on every token and the thinking panel rendered one word per
// line. (GitHub: #851)
function sseOf(chunks: unknown[]): string {
    return chunks.map(c => `data: ${JSON.stringify(c)}\n\n`).join('') + 'data: [DONE]\n\n';
}

function gateway(chunks: unknown[]) {
    const sse = sseOf(chunks);
    const fetchImpl = (async () => new Response(sse, { headers: { 'content-type': 'text/event-stream' } })) as unknown as typeof fetch;
    return createOpenaiCompatible({ apiKey: 'test-key', baseURL: 'https://api.example.test/v1', fetch: fetchImpl });
}

const chunk = (delta: Record<string, unknown>) => ({
    id: 'c1',
    created: 1700000000,
    model: 'gpt-test',
    choices: [{ index: 0, delta, finish_reason: null }],
});

describe('copilot-sdk empty tool_calls array', () => {
    it('keeps one reasoning block when every delta carries tool_calls: []', async () => {
        const model = gateway([
            chunk({ role: 'assistant', tool_calls: [], reasoning_text: 'The' }),
            chunk({ tool_calls: [], reasoning_text: ' user' }),
            chunk({ tool_calls: [], reasoning_text: ' is' }),
            chunk({ tool_calls: [], content: 'Sure.' }),
            { id: 'c1', created: 1700000000, model: 'gpt-test', choices: [{ index: 0, delta: {}, finish_reason: 'stop' }] },
        ]).chat('gpt-test');

        const result = streamText({ model, prompt: 'hi', maxRetries: 0 });
        let reasoningParts = 0;
        let reasoning = '';
        for await (const message of readUIMessageStream({ stream: toUIMessageStream({ stream: result.fullStream }) })) {
            reasoningParts = message.parts.filter(p => p.type === 'reasoning').length;
            reasoning = message.parts.map(p => (p.type === 'reasoning' ? p.text : '')).join('');
        }
        expect(reasoningParts).toBe(1);
        expect(reasoning).toBe('The user is');
    });
});
