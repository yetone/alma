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

    it('does not trip when completed calls have empty input and missing output (GitHub: #1244)', () => {
        const cases = [
            { type: 'tool-bash', input: {}, output: null },
            { type: 'tool-Bash', input: {}, output: undefined },
            { type: 'tool-bash', input: {}, output: '' },
            { type: 'tool-bash', input: null, output: null },
            { type: 'dynamic-tool', toolName: 'bash', input: {}, output: null },
            { type: 'dynamic-tool', toolName: 'Bash', input: {}, output: null },
        ];
        for (const c of cases) {
            const g = createRepeatedToolCallGuard();
            const parts = Array.from({ length: REPEATED_CALL_MAX + 10 }, (_, i) => ({
                ...c,
                toolCallId: `e${i}`,
                state: 'output-available',
            }));
            expect(g.check(parts)).toBeNull();
        }
    });

    it('breaks a streak across an unobservable empty call while still catching real loops', () => {
        const g = createRepeatedToolCallGuard();
        const parts: unknown[] = [];
        for (let i = 0; i < REPEATED_CALL_MAX - 1; i++) parts.push(bash(`a${i}`, 'rm -f out.txt'));
        parts.push({ type: 'tool-bash', toolCallId: 'empty', state: 'output-available', input: {}, output: null });
        for (let i = 0; i < REPEATED_CALL_MAX - 1; i++) parts.push(bash(`b${i}`, 'rm -f out.txt'));
        expect(g.check(parts)).toBeNull();

        // Real repeated calls with explicit input (even with null output) still trip at REPEATED_CALL_MAX.
        const withInput = createRepeatedToolCallGuard();
        const withInputParts = Array.from({ length: REPEATED_CALL_MAX }, (_, i) => ({
            type: 'tool-bash',
            toolCallId: `i${i}`,
            state: 'output-available',
            input: { command: 'printf same' },
            output: null,
        }));
        expect(withInput.check(withInputParts)?.name).toBe('RepeatedToolCallError');

        // Zero-arg calls that repeat the same non-empty output still trip.
        const withOutput = createRepeatedToolCallGuard();
        const withOutputParts = Array.from({ length: REPEATED_CALL_MAX }, (_, i) => ({
            type: 'tool-status',
            toolCallId: `o${i}`,
            state: 'output-available',
            input: {},
            output: { ok: true },
        }));
        expect(withOutput.check(withOutputParts)?.name).toBe('RepeatedToolCallError');

        // Repeated errors with empty input still trip.
        const errors = createRepeatedToolCallGuard();
        const errorParts = Array.from({ length: REPEATED_CALL_MAX }, (_, i) => ({
            type: 'tool-bash',
            toolCallId: `err${i}`,
            state: 'output-error',
            input: {},
            errorText: 'command failed',
        }));
        expect(errors.check(errorParts)?.name).toBe('RepeatedToolCallError');
    });
});
