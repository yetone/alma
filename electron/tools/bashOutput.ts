import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { tagNativeTool } from './nativeTool';
import { waitForShellSnapshot, listBackgroundShells, markShellOutputRead, readGoShell } from './shellManager';
import { notifyBackgroundTaskConsumed } from '../services/backgroundTaskResume';
import { OUTPUT_LIMIT } from './shellManager';
import { bufferOverflowNotice, clipOutputForModel } from './outputBudget';
import { recordUpstreamSpills, type SpillResult } from './overflowStore';
import { runPromotable } from './foregroundTaskPromotion';
import { toolHooksContext } from './toolHooks';

export const BASH_OUTPUT_STEERED_MESSAGE =
    "The user sent a new message while you were waiting for this shell, so the wait ended early. The command is still running in the background. Read the user's new message and respond to it now; call BashOutput again later if you still need its output, or KillShell to stop it.";

const bashOutputInputSchema = z.object({
    bash_id: z.string(),
    filter: z.string().optional(),
    block: z
        .boolean()
        .optional()
        .describe('Wait for actual process completion (default true). Use false only to inspect current progress while doing other work.'),
    timeout: z
        .number()
        .int()
        .min(0)
        .max(60_000)
        .optional()
        .describe('Maximum observation wait in milliseconds (default 30000, maximum 60000); never kills the background command.'),
});

const bashOutputSchema = z.object({
    bash_id: z.string(),
    stdout: z.string(),
    stderr: z.string(),
    stdoutTruncated: z.boolean(),
    stderrTruncated: z.boolean(),
    running: z.boolean(),
    exitCode: z.number().nullable(),
    signal: z.string().nullable(),
    startedAt: z.string(),
    finishedAt: z.string().nullable(),
    timedOut: z.boolean(),
    steered: z.boolean().optional(),
    notice: z.string().optional(),
});

const applyFilter = (text: string, filter?: string): string => {
    if (!filter) return text;
    let regex: RegExp;
    try {
        regex = new RegExp(filter, 'i');
    } catch (error) {
        throw new Error(`Invalid filter expression: ${(error as Error).message}`);
    }
    return text
        .split('\n')
        .filter(line => regex.test(line))
        .join('\n');
};

/**
 * Everything the model is about to read from one stream: the shell's buffer may
 * already have dropped the head, the filter narrows it, and what survives still
 * has to fit one tool result's budget. Each loss is reported where it happened.
 */
const prepareStream = (
    raw: string,
    overflowed: boolean,
    stream: 'stdout' | 'stderr',
    filter?: string
): { text: string; complete: boolean; spill?: SpillResult | null } => {
    const filtered = applyFilter(raw, filter);
    const clipped = clipOutputForModel(filtered, undefined, overflowed ? undefined : { toolName: 'BashOutput', fieldKey: stream });
    const prefix = overflowed ? bufferOverflowNotice(stream, OUTPUT_LIMIT) : '';
    return { text: prefix + clipped.text, complete: !overflowed && clipped.elided === 0, spill: clipped.spill };
};

export const bashOutputTool = tagNativeTool(
    tool({
        description:
            'Retrieve stdout/stderr from a background Bash shell using its bash_id (not TaskOutput). By default wait asynchronously for completion for up to 30 seconds; timeout only ends this read, not the shell. Use block=false for a progress snapshot. When waiting for results use blocking reads, not rapid polling or sleep commands. A running result is not completion; if no other work remains you can end the turn and the shell completion will resume it.',
        inputSchema: zodSchema(bashOutputInputSchema),
        outputSchema: zodSchema(bashOutputSchema),
        execute: async ({ bash_id, filter, block = true, timeout = 30_000 }, options) => {
            const abortSignal = options?.abortSignal;
            const wait = block ? timeout : 0;
            let steered = false;
            // A shell a Go turn started lives in the Go server: a Node turn (the
            // background resume above all) reads it there rather than telling the
            // model its finished task does not exist — which made it run the
            // whole command again (X: @JonahFu). Go records the read watermark.
            const readNow = (w: number) => waitForShellSnapshot(bash_id, w, abortSignal).then(s => s ?? readGoShell(bash_id, w, abortSignal));
            let snapshot;
            if (wait > 0) {
                const hooks = toolHooksContext.getContext();
                const nested = hooks?.sessionId?.startsWith('subagent:') === true;
                const threadId = nested ? undefined : hooks?.threadId;
                const callId = (options as { toolCallId?: string } | undefined)?.toolCallId ?? '';
                const outcome = await runPromotable(threadId, `BashOutput:${bash_id}:${callId}`, readNow(wait), () => true);
                if (outcome.promoted) {
                    steered = true;
                    snapshot = await readNow(0);
                } else {
                    snapshot = outcome.value;
                }
            } else {
                snapshot = await readNow(0);
            }
            if (!snapshot) {
                // Give a helpful hint for long-running commands that were auto-backgrounded
                const shells = listBackgroundShells();
                const hint = shells
                    .slice(-10)
                    .map(s => `${s.id} ${s.command}`)
                    .join('\n');
                throw new Error(`Background shell ${bash_id} not found. Recent shells:\n${hint}`);
            }
            // Invalid filters must not mark a final result consumed when no output
            // can actually be returned to the model.
            const stdout = prepareStream(snapshot.stdout, snapshot.stdoutTruncated, 'stdout', filter);
            const stderr = prepareStream(snapshot.stderr, snapshot.stderrTruncated, 'stderr', filter);
            // Record the read watermark: if the shell later exits successfully without
            // printing anything further, its completion carries no news and the resume
            // bridge suppresses the redundant "task finished" wake-up.
            markShellOutputRead(bash_id);
            // Shell has finished: the model has seen its final output in-turn, so tell the
            // resume bridge not to wake the thread again for a completion already surfaced.
            if (!snapshot.running) {
                notifyBackgroundTaskConsumed(bash_id);
            }
            const out = {
                bash_id,
                stdout: stdout.text,
                stderr: stderr.text,
                // True whenever what the model just read is not the whole stream --
                // whether the shell buffer dropped the head or the budget clipped
                // the middle. Both mean "do not treat this as the complete log".
                stdoutTruncated: !stdout.complete,
                stderrTruncated: !stderr.complete,
                running: snapshot.running,
                exitCode: typeof snapshot.exitCode === 'number' ? snapshot.exitCode : null,
                signal: snapshot.signal ?? null,
                startedAt: snapshot.startedAt,
                finishedAt: snapshot.finishedAt ?? null,
                timedOut: snapshot.timedOut,
                ...(steered && snapshot.running ? { steered: true, notice: BASH_OUTPUT_STEERED_MESSAGE } : {}),
            };
            recordUpstreamSpills(out, {
                ...(stdout.spill ? { stdout: stdout.spill } : {}),
                ...(stderr.spill ? { stderr: stderr.spill } : {}),
            });
            return out;
        },
    }),
    'BashOutput'
); // go-bridge(turns): native_bash.go (shells the Go turn started)
