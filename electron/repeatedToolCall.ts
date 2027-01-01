// A model can get stuck issuing one tool call over and over: the same Bash
// command, each time with a new call ID and the same successful result, for
// hundreds of steps and across every auto-continue (Discord: Jerry, a single
// rm run 290 times in a row). The guard stops the turn once the same call
// with the same result has finished REPEATED_CALL_MAX times in a row.
// Polling that sees its target change (a different output) is a new call, so
// it is left alone. One guard spans the whole turn, auto-continue included.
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
    return `${toolOf(p)}\0${JSON.stringify(p.input ?? null)}\0${p.state}\0${out}`;
}

/**
 * A completed call with empty input ({} / null / undefined) and missing output
 * (null / undefined / '') gives the guard no evidence that consecutive calls
 * ran the same command with the same result — e.g. an ACP adapter such as
 * pi-acp omitting rawInput and rawOutput on bash calls (GitHub: #1244).
 */
function hasInsufficientEvidence(p: PartLike): boolean {
    if (p.state !== 'output-available') return false;
    const emptyInput =
        p.input == null || (typeof p.input === 'object' && !Array.isArray(p.input) && Object.keys(p.input as Record<string, unknown>).length === 0);
    if (!emptyInput) return false;
    return p.output == null || p.output === '';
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
                if (hasInsufficientEvidence(p)) {
                    last = '';
                    run = 0;
                    continue;
                }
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
