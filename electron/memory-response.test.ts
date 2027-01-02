import { describe, expect, it } from 'vitest';
import { parseMemoryResponse } from './memory-service';

describe('parseMemoryResponse', () => {
    it('distinguishes a valid empty response from an unreadable one', () => {
        for (const text of ['NO_MEMORY', '["NO_MEMORY"]', '[]', '[{"content":"NO_MEMORY"}]']) {
            expect(parseMemoryResponse(text)).toEqual([]);
        }
    });

    it('accepts a fenced array, legacy entries and explicit operations', () => {
        const input = ['tea', { content: 'coffee' }, { content: 'train', operation: 'add', durability: 'temporary' }, { content: 'old', operation: 'delete' }];
        expect(parseMemoryResponse('```json\n' + JSON.stringify(input) + '\n```')).toEqual([
            { content: 'tea', operation: 'add', durability: 'permanent' },
            { content: 'coffee', operation: 'add', durability: 'permanent' },
            { content: 'train', operation: 'add', durability: 'temporary' },
            { content: 'old', operation: 'delete', durability: 'permanent' },
        ]);
    });

    it('preserves the labeled explicit plan used in G5', () => {
        expect(parseMemoryResponse('Sure: [{"operation":"delete","content":"old"}]')).toEqual([
            { content: 'old', operation: 'delete', durability: 'permanent' },
        ]);
    });

    it.each([
        'I cannot determine any stable preference.',
        'Example: ["tea"]',
        '{"examples":["tea"]}',
        'Example: [{"content":"tea"}]',
        'Example: [{"operation":"add","content":"Violet"}]',
        'Do not perform this: [{"operation":"delete","content":"Violet"}]',
        'Sure: [{"content":"tea"}]',
        '[{"operation":"delete","content":"tea"}] is an example',
        '{"content":"not an array"}',
        '["unfinished"',
        '[{"content":"tea"},]',
        '[{"content":"tea","operation":"skip"}]',
        '[{"content":"tea","durability":"unknown"}]',
        '[{"content":"tea","operation":null}]',
        '[{"content":"tea","durability":false}]',
        '[{"content":7}]',
        '[null]',
        '[" "]',
        '[{"content":"old","operation":"delete"},{"content":"new","operation":"skip"}]',
    ])('rejects the whole invalid plan %s', text => {
        expect(parseMemoryResponse(text)).toBeNull();
    });
});
