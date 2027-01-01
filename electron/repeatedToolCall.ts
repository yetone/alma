// A model can get stuck issuing one tool call over and over: the same Bash
// command, each time with a new call ID and the same successful result, for
// hundreds of steps and across every auto-continue (Discord: Jerry, a single
// rm run 290 times in a row). The guard stops the turn once the same call
// with the same result has finished REPEATED_CALL_MAX times in a row.
// Polling that sees its target change (a different output) is a new call, so
// it is left alone. One guard spans the whole turn, auto-continue included.
//
// A call is "the same" by what it does, not by how it is labelled: a model
// re-wording Bash's `description` between identical commands is still one
// call (one grep ran 73 times in a turn, each with a fresh description, and
// the run never got past 1). inputOf drops that field.
// Mirrors server-go/internal/turns/repeatcall.go.

export const REPEATED_CALL_MAX = 20;

/** No digits or network words, so retry classification never takes it for a transient error. */
export class RepeatedToolCallError extends Error {
    constructor(tool: string) {
        super(
            `The model kept making the same ${tool} call with the same result without moving on, so the reply was stopped. Tell it what to do differently, or pick another model.`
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

/**
 * The call's input without the fields that do not affect what it does: Bash's
 * `description` only labels the call in the UI, so a model re-wording it between
 * identical commands is still one call. Keys are sorted, so the same input
 * written with its keys in another order is the same call too.
 */
function inputOf(p: PartLike): string {
    const input = p.input;
    if (input && typeof input === 'object' && !Array.isArray(input)) {
        const kept: Record<string, unknown> = {};
        for (const [k, v] of Object.entries(input as Record<string, unknown>)) {
            if (k !== 'description') kept[k] = v;
        }
        return JSON.stringify(kept, Object.keys(kept).sort());
    }
    return JSON.stringify(input ?? null);
}

/** The call's tool, input and result, without the result's timings (Bash's durationMs, a finishedAt). */
function keyOf(p: PartLike): string {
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
    return `${toolOf(p)}\0${inputOf(p)}\0${p.state}\0${out}`;
}

/** One turn's guard: check(parts) returns the error once one call has repeated REPEATED_CALL_MAX times in a row. */
export function createRepeatedToolCallGuard(): { check(parts: readonly unknown[] | undefined): RepeatedToolCallError | null } {
    const seen = new Set<string>();
    let last = '';
    let run = 0;
    return {
        check(parts) {
            if (!parts) return null;
            for (const raw of parts) {
                const p = raw as PartLike;
                if (!isToolType(p?.type) || !p.toolCallId || (p.state !== 'output-available' && p.state !== 'output-error')) continue;
                if (seen.has(p.toolCallId)) continue;
                seen.add(p.toolCallId);
                const key = keyOf(p);
                if (key === last) run++;
                else {
                    last = key;
                    run = 1;
                }
                if (run >= REPEATED_CALL_MAX) return new RepeatedToolCallError(toolOf(p));
            }
            return null;
        },
    };
}
