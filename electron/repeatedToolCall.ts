// A model can get stuck issuing one tool call over and over: the same Bash
// command, each time with a new call ID and the same successful result, for
// hundreds of steps and across every auto-continue (Discord: Jerry, a single
// rm run 290 times in a row). It can also repeat a short multi-tool cycle.
// The guard keeps exact repeats, same-tool drift, and stable-result cycles
// separate so changing polling output and normal multi-tool work stay live.
// One guard spans the whole turn, auto-continue included.
// Mirrors server-go/internal/turns/repeatcall.go.

import { createHash } from 'node:crypto';

export const REPEATED_CALL_MAX = 20;

// A model can avoid the exact-call guard by changing a command or its
// arguments on every iteration. Keep this backstop loose enough for a real
// multi-step task, while still stopping a turn that spends an entire budget
// on one tool without making progress.
export const SAME_TOOL_CALL_MAX = 100;
// The hard backstop needs repeated-result evidence too. This lets a normal
// exploration read many distinct files without stopping only because it used
// one tool for a long time.
export const SAME_TOOL_REPEATED_RESULT_MIN = 64;

// A short cycle such as Bash -> Read -> Bash -> Read can evade the exact-call
// guard. Exact cycles are strong evidence after three repetitions. When the
// inputs drift but each cycle returns the same results, require eight cycles so
// ordinary polling and repeated multi-step work have room to progress.
export const CROSS_TOOL_CYCLE_MAX = 8;
export const CROSS_TOOL_CYCLE_REPEATS = 3;
export const CROSS_TOOL_STABLE_RESULT_REPEATS = 8;
const CROSS_TOOL_HISTORY_MAX = CROSS_TOOL_CYCLE_MAX * CROSS_TOOL_STABLE_RESULT_REPEATS * 2;

/** No digits or network words, so retry classification never takes it for a transient error. */
export class RepeatedToolCallError extends Error {
    constructor(tool: string, reason: 'same-call' | 'same-tool' | 'cross-tool' = 'same-call') {
        super(
            reason === 'cross-tool'
                ? 'The model kept repeating a multi-tool sequence without making progress, so the reply was stopped. Tell it what to do differently, or pick another model.'
                : reason === 'same-tool'
                  ? `The model kept making ${tool} calls without making progress, so the reply was stopped. Tell it what to do differently, or pick another model.`
                  : `The model kept making the same ${tool} call with the same result without moving on, so the reply was stopped. Tell it what to do differently, or pick another model.`
        );
        this.name = 'RepeatedToolCallError';
    }
}

type PartLike = { type?: string; state?: string; toolCallId?: string; toolName?: string; input?: unknown; output?: unknown; errorText?: string };

function isToolType(type: string | undefined): boolean {
    return type === 'dynamic-tool' || (typeof type === 'string' && type.startsWith('tool-'));
}

function toolOf(p: PartLike): string {
    if (p.type === 'dynamic-tool' && p.toolName) return p.toolName;
    return (p.type ?? '').replace(/^tool-/, '');
}

/** The call's result, without timings (Bash's durationMs, a finishedAt). */
function resultKeyOf(p: PartLike): string {
    let out: string;
    if (p.state === 'output-error') {
        out = p.errorText ?? '';
    } else if (p.output && typeof p.output === 'object' && !Array.isArray(p.output)) {
        const kept: Record<string, unknown> = {};
        for (const [k, v] of Object.entries(p.output as Record<string, unknown>)) {
            if (!k.endsWith('Ms') && !k.endsWith('At')) kept[k] = v;
        }
        out = JSON.stringify(kept, Object.keys(kept).sort());
    } else {
        out = JSON.stringify(p.output ?? null);
    }
    return `${p.state}\0${out}`;
}

type FinishedCall = { tool: string; keyHash: string; resultHash: string };

function hashKey(value: string): string {
    return createHash('sha256').update(value).digest('hex');
}

function hasDistinctTools(calls: readonly FinishedCall[]): boolean {
    return new Set(calls.map(call => call.tool)).size > 1;
}

/** Detect a repeated multi-tool cycle at the end of a turn's finished calls. */
function hasCrossToolCycle(calls: readonly FinishedCall[]): boolean {
    for (const repeats of [CROSS_TOOL_CYCLE_REPEATS, CROSS_TOOL_STABLE_RESULT_REPEATS]) {
        const exact = repeats === CROSS_TOOL_CYCLE_REPEATS;
        const maxPeriod = Math.min(CROSS_TOOL_CYCLE_MAX, Math.floor(calls.length / repeats));
        for (let period = 2; period <= maxPeriod; period++) {
            const start = calls.length - period * repeats;
            const base = calls.slice(start, start + period);
            if (!hasDistinctTools(base)) continue;
            let matches = true;
            for (let repetition = 1; repetition < repeats && matches; repetition++) {
                for (let offset = 0; offset < period; offset++) {
                    const current = calls[start + repetition * period + offset];
                    const expected = base[offset];
                    if (current.tool !== expected.tool || (exact ? current.keyHash !== expected.keyHash : current.resultHash !== expected.resultHash)) {
                        matches = false;
                        break;
                    }
                }
            }
            if (matches) return true;
        }
    }
    return false;
}

/** One turn's guard: exact repeats, same-tool drift, and multi-tool cycles. */
export function createRepeatedToolCallGuard(): { check(parts: readonly unknown[] | undefined): RepeatedToolCallError | null } {
    const seen = new Set<string>();
    const finishedCalls: FinishedCall[] = [];
    let lastKeyHash = '';
    let run = 0;
    let lastTool = '';
    let sameToolRun = 0;
    let sameToolResultHashes = new Set<string>();
    let sameToolRepeatedResults = 0;
    return {
        check(parts) {
            if (!parts) return null;
            for (const raw of parts) {
                const p = raw as PartLike;
                if (!isToolType(p?.type) || !p.toolCallId || (p.state !== 'output-available' && p.state !== 'output-error')) continue;
                if (seen.has(p.toolCallId)) continue;
                seen.add(p.toolCallId);
                const tool = toolOf(p);
                const input = JSON.stringify(p.input ?? null);
                const result = resultKeyOf(p);
                const inputHash = hashKey(input);
                const resultHash = hashKey(result);
                // Compose the call key from fixed-size summaries so a large
                // output never needs to be retained or joined into another key.
                const keyHash = hashKey(`${tool}\0${inputHash}\0${resultHash}`);
                finishedCalls.push({ tool, keyHash, resultHash });
                if (finishedCalls.length > CROSS_TOOL_HISTORY_MAX) finishedCalls.shift();
                if (keyHash === lastKeyHash) run++;
                else {
                    lastKeyHash = keyHash;
                    run = 1;
                }
                if (tool === lastTool) {
                    sameToolRun++;
                    if (sameToolResultHashes.has(resultHash)) sameToolRepeatedResults++;
                    else sameToolResultHashes.add(resultHash);
                } else {
                    lastTool = tool;
                    sameToolRun = 1;
                    sameToolResultHashes = new Set([resultHash]);
                    sameToolRepeatedResults = 0;
                }
                if (run >= REPEATED_CALL_MAX) return new RepeatedToolCallError(toolOf(p));
                if (sameToolRun >= SAME_TOOL_CALL_MAX && sameToolRepeatedResults >= SAME_TOOL_REPEATED_RESULT_MIN) {
                    return new RepeatedToolCallError(tool, 'same-tool');
                }
                if (hasCrossToolCycle(finishedCalls)) return new RepeatedToolCallError(tool, 'cross-tool');
            }
            return null;
        },
    };
}
