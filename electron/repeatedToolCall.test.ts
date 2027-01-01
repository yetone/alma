import { describe, expect, it } from 'vitest';
import {
    CROSS_TOOL_CYCLE_REPEATS,
    CROSS_TOOL_STABLE_RESULT_REPEATS,
    REPEATED_CALL_MAX,
    SAME_TOOL_CALL_MAX,
    createRepeatedToolCallGuard,
} from './repeatedToolCall';

const bash = (id: string, command: string, stdout = '', durationMs = 1) => ({
    type: 'tool-Bash',
    toolCallId: id,
    state: 'output-available',
    input: { command },
    output: { stdout, exitCode: 0, durationMs },
});

const read = (id: string, path: string, content = '') => ({
    type: 'tool-Read',
    toolCallId: id,
    state: 'output-available',
    input: { path },
    output: { content },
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

    it('leaves a same-tool workflow with changing results alone', () => {
        const g = createRepeatedToolCallGuard();
        for (let i = 0; i < SAME_TOOL_CALL_MAX * 2; i++) {
            expect(g.check([bash(`drift-${i}`, `echo ${i}`, `result ${i}`)])).toBeNull();
        }
    });

    it('stops a same-tool loop when inputs drift but results repeat', () => {
        const g = createRepeatedToolCallGuard();
        for (let i = 0; i < SAME_TOOL_CALL_MAX - 1; i++) {
            expect(g.check([bash(`stable-${i}`, `echo ${i}`, `same ${i % 5}`)])).toBeNull();
        }
        const err = g.check([bash('stable-last', 'echo final', 'same 0')]);
        expect(err?.name).toBe('RepeatedToolCallError');
        expect(err?.message).toContain('making Bash calls without making progress');
    });

    it('allows a long Read exploration when each result is different', () => {
        const g = createRepeatedToolCallGuard();
        for (let i = 0; i < SAME_TOOL_CALL_MAX * 2; i++) {
            expect(
                g.check([
                    {
                        type: 'tool-Read',
                        toolCallId: `read-${i}`,
                        state: 'output-available',
                        input: { path: `file-${i}.ts` },
                        output: { content: `content ${i}` },
                    },
                ])
            ).toBeNull();
        }
    });

    it('resets the same-tool budget after another tool finishes', () => {
        const g = createRepeatedToolCallGuard();
        for (let i = 0; i < SAME_TOOL_CALL_MAX - 1; i++) {
            expect(g.check([bash(`before-${i}`, `echo ${i}`, `result ${i}`)])).toBeNull();
        }
        expect(g.check([{ type: 'tool-Write', toolCallId: 'write', state: 'output-available', input: { path: 'out.txt' }, output: {} }])).toBeNull();
        for (let i = 0; i < SAME_TOOL_CALL_MAX - 1; i++) {
            expect(g.check([bash(`after-${i}`, `echo ${i}`, `result ${i}`)])).toBeNull();
        }
    });

    it('stops an exact cross-tool cycle after three repetitions', () => {
        const g = createRepeatedToolCallGuard();
        for (let i = 0; i < CROSS_TOOL_CYCLE_REPEATS - 1; i++) {
            expect(g.check([bash(`cycle-bash-${i}`, 'git status --short', 'clean'), read(`cycle-read-${i}`, 'README.md', 'title')])).toBeNull();
        }
        const err = g.check([bash('cycle-bash-last', 'git status --short', 'clean'), read('cycle-read-last', 'README.md', 'title')]);
        expect(err?.name).toBe('RepeatedToolCallError');
        expect(err?.message).toContain('multi-tool sequence');
        expect(err?.message).not.toMatch(/\d/);
    });

    it('stops a cross-tool cycle when inputs drift but results stay unchanged', () => {
        const g = createRepeatedToolCallGuard();
        for (let i = 0; i < CROSS_TOOL_STABLE_RESULT_REPEATS - 1; i++) {
            expect(g.check([bash(`stable-bash-${i}`, `git status --path ${i}`, 'clean'), read(`stable-read-${i}`, `file-${i}`, 'same')])).toBeNull();
        }
        const err = g.check([bash('stable-bash-last', 'git status --path final', 'clean'), read('stable-read-last', 'file-final', 'same')]);
        expect(err?.message).toContain('multi-tool sequence');
    });

    it('leaves a normal multi-tool workflow alone while results progress', () => {
        const g = createRepeatedToolCallGuard();
        for (let i = 0; i < 610; i++) {
            expect(
                g.check([bash(`normal-bash-${i}`, `git status --path ${i}`, `changed ${i}`), read(`normal-read-${i}`, `file-${i}`, `line ${i}`)])
            ).toBeNull();
        }
    });
});
