import { describe, expect, it } from 'vitest';
import { findSlidingWindowExactDuplicate, formatExtractionPrompt } from './memory-extraction-helpers';

describe('formatExtractionPrompt', () => {
    it('keeps the plain format when there is only one turn (<= 2 messages)', () => {
        const out = formatExtractionPrompt(['user: Hi, I use Go', 'assistant: Nice!']);
        expect(out).toBe('Extract memories from this conversation:\n\nuser: Hi, I use Go\n\nassistant: Nice!');
    });

    it('separates prior context from the latest turn when window spans > 2 messages', () => {
        const out = formatExtractionPrompt([
            'user: I like Go',
            'assistant: Noted',
            'user: And I live in Tokyo',
            'assistant: Got it',
        ]);
        expect(out).toBe(
            'Extract memories from this conversation.\n\n' +
                '## Prior Context (for reference only — already processed in an earlier turn; do not re-extract facts stated only here)\n\n' +
                'user: I like Go\n\n' +
                'assistant: Noted\n\n' +
                '## Latest Turn (extract new memories or delete requests only from this turn)\n\n' +
                'user: And I live in Tokyo\n\n' +
                'assistant: Got it'
        );
    });

    it('handles 3-message windows by keeping the last 2 messages as latest turn', () => {
        const out = formatExtractionPrompt(['assistant: Earlier reply', 'user: Yes, that one', 'assistant: Done']);
        expect(out).toContain('## Prior Context');
        expect(out).toContain('assistant: Earlier reply\n\n## Latest Turn');
        expect(out).toContain('user: Yes, that one\n\nassistant: Done');
    });
});

describe('findSlidingWindowExactDuplicate', () => {
    const anchorU1 = { messageId: 'msg-U1', sentAt: '2026-09-01T02:00:00.000Z', timeZone: 'Asia/Shanghai' };
    const anchorU2 = { messageId: 'msg-U2', sentAt: '2026-09-01T02:05:00.000Z', timeZone: 'Asia/Shanghai' };
    const anchorOther = { messageId: 'msg-U99', sentAt: '2026-10-01T02:00:00.000Z', timeZone: 'Asia/Shanghai' };

    it('matches normalized identical content that shares an origin anchor', () => {
        const candidates = [
            { id: 'm1', content: 'User likes coffee', metadata: { originAnchors: [anchorU1] } },
            { id: 'm2', content: 'User   likes\tGo\n', metadata: { originAnchors: [anchorU1] } },
        ];
        const hit = findSlidingWindowExactDuplicate('User likes Go', { originAnchors: [anchorU1, anchorU2] }, candidates);
        expect(hit).toEqual({ candidate: candidates[1], index: 1 });
    });

    it('matches NFC-equivalent Unicode content sharing an origin anchor', () => {
        const precomposed = 'User likes caf\u00e9';
        const decomposed = 'User likes cafe\u0301';
        const candidates = [{ id: 'm1', content: decomposed, metadata: { originAnchors: [anchorU1] } }];
        const hit = findSlidingWindowExactDuplicate(precomposed, { originAnchors: [anchorU1, anchorU2] }, candidates);
        expect(hit?.index).toBe(0);
    });

    it('does NOT match identical text from disjoint conversations/dates (preserves chronology)', () => {
        const candidates = [{ id: 'm1', content: 'User has a meeting tomorrow', metadata: { originAnchors: [anchorU1] } }];
        const hit = findSlidingWindowExactDuplicate('User has a meeting tomorrow', { originAnchors: [anchorOther] }, candidates);
        expect(hit).toBeNull();
    });

    it('does NOT match when originAnchors are absent (e.g. activity or manual memories)', () => {
        const candidates = [{ id: 'm1', content: 'Fact again', metadata: { source: 'auto' } }];
        expect(findSlidingWindowExactDuplicate('Fact again', { source: 'auto' }, candidates)).toBeNull();
        expect(findSlidingWindowExactDuplicate('Fact again', { originAnchors: [anchorU1] }, candidates)).toBeNull();
    });

    it('does NOT match when wording differs even with shared anchors', () => {
        const candidates = [{ id: 'm1', content: 'User likes TEA', metadata: { originAnchors: [anchorU1] } }];
        const hit = findSlidingWindowExactDuplicate('User really likes TEA', { originAnchors: [anchorU1, anchorU2] }, candidates);
        expect(hit).toBeNull();
    });

    it('handles null or non-object metadata safely', () => {
        const candidates = [{ id: 'm1', content: 'User likes Go', metadata: null }];
        expect(findSlidingWindowExactDuplicate('User likes Go', null, candidates)).toBeNull();
        expect(findSlidingWindowExactDuplicate('User likes Go', { originAnchors: [anchorU1] }, candidates)).toBeNull();
    });
});
