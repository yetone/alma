import { describe, expect, it } from 'vitest';
import type { ModelMessage } from 'ai';
import { applyTurnContext, placeTurnContexts, type TurnContext } from './turnContext';

const user = (text: string): ModelMessage => ({ role: 'user', content: [{ type: 'text', text }] });
const assistant = (text: string): ModelMessage => ({ role: 'assistant', content: [{ type: 'text', text }] });

describe('applyTurnContext', () => {
    it('puts the context block in front of the memory part, as the first request did', () => {
        const message = user('hi') as Extract<ModelMessage, { role: 'user' }>;
        applyTurnContext(message, { memory: 'MEM', dynamic: 'DYN' });
        expect(message.content).toEqual([
            { type: 'text', text: '[Context: DYN]\n\nMEM' },
            { type: 'text', text: 'hi' },
        ]);
    });
});

describe('placeTurnContexts', () => {
    const fresh = { memory: 'MEM2', dynamic: 'date2 FILE', fileMemory: 'FILE', once: [] };

    it('replays the saved context of earlier turns so the history stays byte-identical', () => {
        const saved = new Map<string, TurnContext>([['u1', { memory: 'MEM1', dynamic: 'date1' }]]);
        const firstTurn = [user('one')];
        placeTurnContexts(firstTurn, ['u1'], saved, fresh);
        const secondTurn = [user('one'), assistant('ok'), user('two')];
        const placed = placeTurnContexts(secondTurn, ['u1', 'u2'], saved, fresh);
        expect(secondTurn[0]).toEqual(firstTurn[0]);
        expect(placed).toEqual({ context: { memory: 'MEM2', dynamic: 'date2 FILE' }, isNew: true });
    });

    it('keeps a continuing turn on its saved context', () => {
        const saved = new Map<string, TurnContext>([['u1', { memory: 'MEM1', dynamic: 'date1' }]]);
        const messages = [user('one'), assistant('calling a tool')];
        expect(placeTurnContexts(messages, ['u1'], saved, fresh)).toEqual({ context: saved.get('u1'), isNew: false });
        expect((messages[0].content as { text: string }[])[0].text).toBe('[Context: date1]\n\nMEM1');
    });

    it('does not repeat file memory or memories an earlier turn already carries', () => {
        const saved = new Map<string, TurnContext>([['u1', { memory: 'MEM2', dynamic: 'date1 FILE' }]]);
        const placed = placeTurnContexts([user('one'), assistant('ok'), user('two')], ['u1', 'u2'], saved, fresh);
        expect(placed?.context).toEqual({ memory: '', dynamic: 'date2 ' });
    });

    it.each([
        ['AAB', 'A-B'],
        ['ABA', 'ABA'],
        ['AABA', 'A-BA'],
        ['ABBA', 'AB-A'],
        ['AAA', 'A--'],
        ['AXA', 'AXA'],
        ['AYA', 'AYA'],
    ])('replays the latest visible file memory for %s', (sequence, expected) => {
        const saved = new Map<string, TurnContext>();
        const ids: string[] = [];
        const replay: ModelMessage[] = [];
        for (const [i, value] of [...sequence].entries()) {
            const id = String(i);
            const messages = [...ids.flatMap(() => [user('q'), assistant('ok')]), user('q')];
            ids.push(id);
            const values: Record<string, string> = { X: 'AB', Y: "A\n\n## Today's Notes (2026-12-28)\nextra" };
            const fileMemory = '\n\nFILE-BASED MEMORY — test\n\nLanguage = ' + (values[value] ?? value);
            const tail = '\n\nTHREAD ID - fixture';
            const fresh = { memory: '', dynamic: id + fileMemory + tail, fileMemory, once: [] };
            const placed = placeTurnContexts(messages, ids, saved, fresh)!;
            const dynamic = id + (expected[i] === '-' ? '' : fileMemory) + tail;
            expect(placed.context.dynamic).toBe(dynamic);
            replay.push(user('[Context: ' + dynamic + ']\n\nq'));
            expect(messages.filter(m => m.role === 'user')).toEqual(replay);
            saved.set(id, placed.context);
        }
    });

    it('restores file memory when only a deduplicated turn remains visible', () => {
        const fileMemory = '\n\nFILE-BASED MEMORY — test\n\nLanguage = A';
        const saved = new Map([
            ['u1', { memory: '', dynamic: 'date1' + fileMemory }],
            ['u2', { memory: '', dynamic: 'date2' }],
        ]);
        const fresh = { memory: '', dynamic: 'date3' + fileMemory, fileMemory, once: [] };
        const placed = placeTurnContexts([user('two'), user('three')], ['u2', 'u3'], saved, fresh);
        expect(placed?.context.dynamic).toBe(fresh.dynamic);
    });

    it('only touches the last user message when the pairing is unknown', () => {
        const saved = new Map<string, TurnContext>([['u1', { memory: '', dynamic: 'date1' }]]);
        const messages = [user('one'), assistant('ok'), user('two')];
        placeTurnContexts(messages, ['u0', 'u1', 'u2'], saved, fresh);
        expect(messages[0]).toEqual(user('one'));
    });

    it('says a once block again only when it changes or the message that said it is gone', () => {
        const [a, a2, r] = ['<a>\n1\n</a>', '<a>\n1\n2\n</a>', '<r>\nrules\n</r>'];
        const saved = new Map<string, TurnContext>();
        const ask = (id: string, earlier: string[], once: string[]): string => {
            const messages = [...earlier.flatMap(() => [user('q'), assistant('ok')]), user('q')];
            const placed = placeTurnContexts(messages, [...earlier, id], saved, { memory: '', dynamic: 'date', fileMemory: '', once });
            saved.set(id, placed!.context);
            return placed!.context.dynamic;
        };
        expect(ask('u1', [], [a, r])).toBe(`date\n\n${a}\n\n${r}`);
        expect(ask('u2', ['u1'], [a, r])).toBe('date');
        expect(ask('u3', ['u1', 'u2'], [a2, r])).toBe(`date\n\n${a2}`);
        // Back to an older one: the newer one is what stands.
        expect(ask('u4', ['u1', 'u2', 'u3'], [a, r])).toBe(`date\n\n${a}`);
        // Compacted away: u1, which carried the rules, is gone.
        expect(ask('u5', ['u4'], [a, r])).toBe(`date\n\n${r}`);
    });
});
