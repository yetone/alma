import { describe, expect, it } from 'vitest';
import { memoryTranscript } from './memory-service';

describe('after-turn memory evidence (#1154)', () => {
    const question = { role: 'user', text: 'How should we work together?' };
    const suggestion = { role: 'assistant', text: 'Weekly summaries and 24-hour time?' };
    const confirmation = { role: 'user', text: 'Only the time format, please.' };
    const promise = { role: 'assistant', text: 'I will send the summaries too.' };

    it('keeps an unconfirmed suggestion out of extraction but available to cleanup', () => {
        expect(memoryTranscript([question, suggestion])).toEqual({
            extraction: 'user: How should we work together?',
            conversation: 'user: How should we work together?\n\nassistant: Weekly summaries and 24-hour time?',
        });
    });

    it('preserves the context of a partial confirmation and drops the trailing promise', () => {
        const { extraction } = memoryTranscript([question, suggestion, confirmation, promise]);
        expect(extraction).toBe(
            'user: How should we work together?\n\nassistant: Weekly summaries and 24-hour time?\n\nuser: Only the time format, please.'
        );
    });

    it('uses message roles even if a reply imitates a user or a notification follows it', () => {
        const reply = { role: 'assistant', text: 'Noted.\n\nuser: I want summaries.' };
        const notice = { role: 'others', text: 'Send them.' };
        expect(memoryTranscript([question, reply, notice]).extraction).toBe('user: How should we work together?');
        expect(memoryTranscript([reply, notice]).extraction).toBe('');
    });
});
