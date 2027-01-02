import type { UIMessage } from 'ai';
import { describe, expect, it } from 'vitest';
import { applyWillSendContent } from './willSendContent';

const text = (value: string) => ({ type: 'text' as const, text: value });
const file = { type: 'file' as const, mediaType: 'image/png', url: 'fixture.png', filename: 'sample.png' };
const rewrite = (parts: UIMessage['parts'], content?: string) => {
    const texts = parts.filter(p => p.type === 'text');
    return applyWillSendContent(parts, texts.map(p => p.text).join('\n'), content);
};

describe('chat.message.willSend content', () => {
    it('keeps missing, empty and unchanged output and file-only input', () => {
        const parts = [text('a'), file, text('b')];
        for (const result of [undefined, '', 'a\nb']) expect(rewrite(parts, result)).toBe(parts);
        expect(rewrite([file], 'unused')).toEqual([file]);
    });

    it('replaces a single text part without dropping its metadata', () => {
        const part = { ...text('before'), state: 'done' as const };
        expect(rewrite([file, part], 'after')).toEqual([file, { ...part, text: 'after' }]);
    });

    it.each([
        ['prefix ', ''],
        ['', ' suffix'],
        ['prefix ', ' suffix'],
    ])('places additions on the original sides of attachments (%s, %s)', (prefix, suffix) => {
        const first = { ...text('repeat'), state: 'done' as const };
        const last = { ...text('repeat'), providerMetadata: { sample: { label: 'last' } } };
        const parts = [file, first, file, text('middle'), file, last, file];
        const result = rewrite(parts, `${prefix}repeat\nmiddle\nrepeat${suffix}`);
        expect(result).toEqual([file, { ...first, text: `${prefix}repeat` }, file, text('middle'), file, { ...last, text: `repeat${suffix}` }, file]);
        expect(result[2]).toBe(file);
        expect(parts[1]).toBe(first);
        expect(first.text).toBe('repeat');
    });

    it('emits a full replacement once, retaining attachment slots and removing superseded text', () => {
        const parts = [file, text('old-a'), file, text('old-b'), file];
        expect(rewrite(parts, 'new')).toEqual([file, text('new'), file, text(''), file]);
    });

    it('keeps repetitions explicitly requested by the hook', () => {
        const parts = [text('a'), file, text('b')];
        const result = rewrite(parts, 'a\nb\na\nb');
        expect(result).toEqual([text('a\nb\na\nb'), file, text('')]);
    });
});
