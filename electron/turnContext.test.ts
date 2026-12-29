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

    describe('file memory', () => {
        const block = (preference: string): string =>
            `\n\nFILE-BASED MEMORY — Your persistent memory across sessions. Read these to remember context. Write to ~/.config/alma/memory/2026-12-29.md for today's notes, and update ~/.config/alma/MEMORY.md for long-term memories.\n\n## Long-term Memory (/home/u/.config/alma/MEMORY.md)\nLanguage = ${preference}`;
        const plain = (preference: string): string =>
            `\n\nMEMORY — What you remember from earlier conversations:\n\n## Long-term Memory (/home/u/.config/alma/MEMORY.md)\nLanguage = ${preference}`;
        const ask = (saved: Map<string, TurnContext>, ids: string[], nextId: string, fileMemory: string) => {
            const messages = [...ids.flatMap(() => [user('q'), assistant('ok')]), user('q')];
            const placed = placeTurnContexts(messages, [...ids, nextId], saved, {
                memory: '',
                dynamic: `<reminder>date</reminder>${fileMemory}`,
                fileMemory,
                once: [],
            });
            saved.set(nextId, placed!.context);
            return { dynamic: placed!.context.dynamic, messages };
        };

        it('omits consecutive identical blocks and sends a changed one (A → A → B)', () => {
            const saved = new Map<string, TurnContext>();
            expect(ask(saved, [], 'u1', block('A')).dynamic).toContain('Language = A');
            expect(ask(saved, ['u1'], 'u2', block('A')).dynamic).not.toContain('FILE-BASED MEMORY');
            expect(ask(saved, ['u1', 'u2'], 'u3', block('B')).dynamic).toContain('Language = B');
        });

        it('sends the block again when it changes back (A → B → A)', () => {
            const saved = new Map<string, TurnContext>();
            ask(saved, [], 'u1', block('A'));
            ask(saved, ['u1'], 'u2', block('B'));
            const third = ask(saved, ['u1', 'u2'], 'u3', block('A'));
            expect(third.dynamic).toContain('Language = A');
            expect(third.dynamic).not.toContain('Language = B');
            const texts = third.messages.map(m => (m.content as { text: string }[])[0].text);
            expect(texts[0]).toContain('Language = A');
            expect(texts[2]).toContain('Language = B');
            expect(texts[4]).toContain('Language = A');
        });

        it('skips deduped turns when finding the last explicit block (A → A → B → A)', () => {
            const saved = new Map<string, TurnContext>();
            expect(ask(saved, [], 'u1', block('A')).dynamic).toContain('Language = A');
            expect(ask(saved, ['u1'], 'u2', block('A')).dynamic).not.toContain('FILE-BASED MEMORY');
            expect(ask(saved, ['u1', 'u2'], 'u3', block('B')).dynamic).toContain('Language = B');
            expect(ask(saved, ['u1', 'u2', 'u3'], 'u4', block('A')).dynamic).toContain('Language = A');
        });

        it('sends the block again when compaction dropped every visible copy', () => {
            const saved = new Map<string, TurnContext>();
            ask(saved, [], 'u1', block('A'));
            ask(saved, ['u1'], 'u2', block('A'));
            // Only u2 (which carried no block) is visible.
            expect(ask(saved, ['u2'], 'u3', block('A')).dynamic).toContain('Language = A');
        });

        it('sends the block again when its header changed (a new day)', () => {
            const saved = new Map<string, TurnContext>();
            ask(saved, [], 'u1', block('A').replace('2026-12-29', '2026-12-28'));
            expect(ask(saved, ['u1'], 'u2', block('A')).dynamic).toContain('2026-12-29');
        });

        it('does not treat a shorter block as the same as a longer one that contains it', () => {
            const saved = new Map<string, TurnContext>();
            ask(saved, [], 'u1', `${block('A')}\nExtra line`);
            expect(ask(saved, ['u1'], 'u2', block('A')).dynamic).toContain('FILE-BASED MEMORY');
        });

        it('sends the block again when another source came after it', () => {
            const saved = new Map<string, TurnContext>();
            ask(saved, [], 'u1', block('A'));
            ask(saved, ['u1'], 'u2', plain('B'));
            expect(ask(saved, ['u1', 'u2'], 'u3', block('A')).dynamic).toContain('FILE-BASED MEMORY');
        });

        it('recognizes a block followed by thread, activity and once sections', () => {
            const saved = new Map<string, TurnContext>();
            const fm = block('A');
            const dynamic = `<reminder>date</reminder>${fm}\n\nTHREAD ID - Your current thread ID is: t1.\n\n## Recent activity context\n- x\n\n<emotion_rules>\nR\n</emotion_rules>`;
            const first = placeTurnContexts([user('q')], ['u1'], saved, { memory: '', dynamic, fileMemory: fm, once: [] });
            saved.set('u1', first!.context);
            expect(ask(saved, ['u1'], 'u2', fm).dynamic).not.toContain('FILE-BASED MEMORY');
        });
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
