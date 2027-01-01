import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { TEMPORARY_MEMORY_CLEANUP_PROMPT as prompt } from './memory-service';

describe('temporary memory cleanup', () => {
    it('requires evidence about the same matter when the conversation moves on', () => {
        expect(prompt).not.toContain('moved on to different topics/projects');
        expect(prompt).toContain('clear evidence about that same matter');
        expect(prompt).toContain('does not end a series');
    });

    it('does not date a delayed extraction from its storage time', () => {
        expect(prompt).toContain('original message time');
        expect(prompt).toContain('never from the memory creation time');
    });

    it('keeps the generated Go prompt in sync', () => {
        const source = readFileSync(join(__dirname, '../server-go/internal/memories/extractprompts.go'), 'utf8');
        const literal = source.match(/^const temporaryMemoryCleanupPrompt = (.+)$/m);
        expect(literal).not.toBeNull();
        expect(JSON.parse(literal![1])).toBe(prompt);
    });
});
