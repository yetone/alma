import { describe, expect, it } from 'vitest';


const { toolPicksOrFallback, AUTO_TOOL_FALLBACK } = await import('./tool-analysis');

describe('toolPicksOrFallback', () => {
    it('keeps what the model picked, empty included', () => {
        const picked = { tools: ['Read' as const], mcpTools: [], reasoning: 'read a file' };
        expect(toolPicksOrFallback(picked)).toBe(picked);
        const none = { tools: [], mcpTools: [], reasoning: 'just chatting' };
        expect(toolPicksOrFallback(none)).toBe(none);
    });

    it('gives the everyday tools when the analysis got no answer', () => {
        for (const r of [
            null,
            { tools: [], mcpTools: [], reasoning: 'No tool model configured' },
            { tools: [], mcpTools: [], reasoning: 'Tool model provider not available' },
            { tools: [], mcpTools: [], reasoning: 'Analysis failed', error: 'Tool model request failed: 529' },
            { tools: [], mcpTools: [], reasoning: 'Failed to parse response', error: 'Could not parse' },
        ]) {
            const out = toolPicksOrFallback(r as any);
            expect(out.tools).toEqual(AUTO_TOOL_FALLBACK);
            expect(out.tools).toContain('Bash');
        }
    });
});
