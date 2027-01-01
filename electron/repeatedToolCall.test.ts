import { describe, expect, it } from 'vitest';
import { REPEATED_CALL_MAX, createRepeatedToolCallGuard } from './repeatedToolCall';

const bash = (id: string, command: string, stdout = '', durationMs = 1) => ({
    type: 'tool-Bash',
    toolCallId: id,
    state: 'output-available',
    input: { command },
    output: { stdout, exitCode: 0, durationMs },
});

describe('createRepeatedToolCallGuard (Discord: Jerry)', () => {
    it('stops the same call with the same result, counting across auto-continue', () => {
        const g = createRepeatedToolCallGuard();
        const parts = [];
        for (let i = 0; i < REPEATED_CALL_MAX - 1; i++) {
            parts.push(bash(`c${i}`, 'rm -f out.txt', '', 10 + i));
            expect(g.check(parts)).toBeNull();
        }
        expect(g.check(parts)).toBeNull(); // a later snapshot of the same parts
        const err = g.check([bash('next', 'rm -f out.txt', '', 3)]); // a new stream after auto-continue
        expect(err?.name).toBe('RepeatedToolCallError');
        expect(err?.message).toContain('same Bash call');
        expect(err?.message).not.toMatch(/\d/);
    });

    it('leaves polling whose result moves on, unfinished calls and interleaved calls alone', () => {
        const g = createRepeatedToolCallGuard();
        const parts: unknown[] = [];
        for (let i = 0; i < REPEATED_CALL_MAX * 2; i++) {
            parts.push(bash(`p${i}`, 'gh run view', `step ${i}`));
            parts.push({ type: 'tool-Bash', toolCallId: `s${i}`, state: 'input-available', input: { command: 'ls' } });
        }
        expect(g.check(parts)).toBeNull();
        const h = createRepeatedToolCallGuard();
        const mixed = [];
        for (let i = 0; i < REPEATED_CALL_MAX * 2; i++) mixed.push(bash(`r${i}`, i % (REPEATED_CALL_MAX - 1) === 0 ? 'ls' : 'rm -f out.txt'));
        expect(h.check(mixed)).toBeNull();
    });

    // A model re-wording the description between identical commands is the same
    // call. Observed: one grep ran 73 times in a turn, each with a fresh
    // description, and the run never got past 1.
    it('counts a re-worded description as the same call', () => {
        const g = createRepeatedToolCallGuard();
        const stdout = 'grep: notes.txt: No such file or directory';
        const part = (id: string, description: string) => ({
            type: 'tool-Bash',
            toolCallId: id,
            state: 'output-available',
            input: { command: 'grep -n target notes.txt', description, run_in_background: false },
            output: { stdout, exitCode: 0, durationMs: 3 },
        });
        const parts: unknown[] = [];
        for (let i = 0; i < REPEATED_CALL_MAX - 1; i++) {
            parts.push(part(`d${i}`, `look for target, attempt ${i}`));
            expect(g.check(parts)).toBeNull();
        }
        // The same input with its keys in another order is still the same call.
        const reordered = {
            type: 'tool-Bash',
            toolCallId: 'd-last',
            state: 'output-available',
            input: { description: 'find the target again', run_in_background: false, command: 'grep -n target notes.txt' },
            output: { stdout, exitCode: 0, durationMs: 9 },
        };
        const err = g.check([reordered]);
        expect(err?.name).toBe('RepeatedToolCallError');
        expect(err?.message).toContain('same Bash call');

        // The description is the only thing ignored: a different command under
        // one description is still a different call.
        const h = createRepeatedToolCallGuard();
        const varied: unknown[] = [];
        for (let i = 0; i < REPEATED_CALL_MAX * 2; i++) {
            varied.push({ ...part(`x${i}`, 'read a note'), input: { command: `cat note-${i}.txt`, description: 'read a note' } });
        }
        expect(h.check(varied)).toBeNull();
    });
});
