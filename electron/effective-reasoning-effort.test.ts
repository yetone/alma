import { describe, expect, it } from 'vitest';
import { resolveReasoningEffort } from './effective-reasoning-effort';

describe('resolveReasoningEffort', () => {
    it("an automated turn with no effort uses the thread's chosen level", () => {
        expect(resolveReasoningEffort({ supportsReasoning: true, threadEffort: 'high', projectDefault: 'low' })).toBe('high');
    });
    it('an explicit request wins over the thread level', () => {
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'low', threadEffort: 'high' })).toBe('low');
    });
    it('falls back to project default, then medium', () => {
        expect(resolveReasoningEffort({ supportsReasoning: true, projectDefault: 'xhigh' })).toBe('xhigh');
        expect(resolveReasoningEffort({ supportsReasoning: true })).toBe('medium');
    });
    it('snaps an unlisted level to the nearest listed one, higher on a tie (GLM: low/high/max)', () => {
        expect(resolveReasoningEffort({ supportsReasoning: true, levels: ['low', 'high', 'max'] })).toBe('high');
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'xhigh', levels: ['low', 'high', 'max'] })).toBe('max');
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'high', levels: ['low', 'high', 'max'] })).toBe('high');
    });
    it('keeps off, and returns off for non-reasoning models', () => {
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'off', levels: ['low', 'high'] })).toBe('off');
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'none', levels: ['low', 'high'] })).toBe('none');
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'low', levels: ['none', 'high'] })).toBe('none');
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'medium', levels: ['none', 'high'] })).toBe('high');
        expect(resolveReasoningEffort({ supportsReasoning: false, threadEffort: 'high' })).toBe('off');
    });
    it('keeps persistent when supported and snaps to highest level otherwise', () => {
        expect(
            resolveReasoningEffort({
                supportsReasoning: true,
                requested: 'persistent',
                levels: ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'],
            })
        ).toBe('persistent');
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'persistent', levels: ['low', 'medium', 'high', 'xhigh', 'max'] })).toBe('max');
        expect(resolveReasoningEffort({ supportsReasoning: true, requested: 'persistent', levels: ['low', 'medium', 'high', 'xhigh'] })).toBe('xhigh');
    });
});
