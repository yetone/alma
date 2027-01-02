import type { UIMessage } from 'ai';
import { busyDispatchNote } from './compaction-view';

/**
 * A generation retry has to resume from what the dead attempt already did.
 *
 * The in-progress assistant message is persisted mid-stream and a retryable
 * error (STREAM_INACTIVITY_TIMEOUT, a 429, a provider 5xx) does not roll it
 * back -- only LLM_EMPTY_STREAM discards it. What was missing was the read:
 * the prompt array is built once, before the generation closure is defined, so
 * every retry re-sent the bare user message. A timeout forty minutes into a
 * turn threw away every tool call made so far and restarted cold, from `ls`,
 * on whatever budget was left.
 *
 * These two helpers are the pure half of that fix.
 */

/**
 * Rows in the active path up to (not including) the message being retried.
 *
 * A retry-of-message replaces that message, so it and anything after it must
 * never re-enter the prompt. Index 0 is left alone deliberately: a "retry" of
 * the first row would otherwise slice the thread down to nothing.
 */
export function sliceBeforeRetriedMessage<T extends { id: string }>(rows: T[], retryOfMessageId?: string | null): T[] {
    if (!retryOfMessageId) return rows;
    const retryIndex = rows.findIndex(row => row.id === retryOfMessageId);
    return retryIndex > 0 ? rows.slice(0, retryIndex) : rows;
}

/**
 * The messages that appeared since the prompt array was last built.
 *
 * Folding these in is deliberately additive rather than a rebuild: the live
 * array carries edits that exist nowhere in the database -- stripped channel
 * context, the screen snippet prepended to the last user message -- and
 * rebuilding it would silently drop them.
 */
export function messagesToFoldInOnRetry(known: ReadonlySet<string>, effective: UIMessage[]): UIMessage[] {
    return effective.filter(message => {
        if (known.has(message.id)) return false;
        // An assistant row with no parts is not context, and an empty content
        // block is exactly what strict providers reject.
        return hasParts(message);
    });
}

/**
 * Whether messages hold a tool call that ran to its output: the retry
 * budget's proof that a failed attempt moved the task on. A half-written
 * reply alone is not -- a model that timed out before every Write was folded
 * back in each time and reset the streak, 41 timeouts in one turn (Discord:
 * Jerry). Mirrored by server-go/internal/turns hasFinishedStep.
 */
export function hasFinishedToolStep(messages: readonly UIMessage[]): boolean {
    return messages.some(message =>
        (message.parts ?? []).some(part => {
            const p = part as { type?: string; state?: string };
            const isTool = p.type === 'dynamic-tool' || (typeof p.type === 'string' && p.type.startsWith('tool-'));
            return isTool && (p.state === 'output-available' || p.state === 'output-error');
        })
    );
}

function hasParts(message: UIMessage): boolean {
    return Array.isArray(message.parts) && message.parts.length > 0;
}

function partOffsetOf(message: UIMessage | undefined): number {
    const raw = (message?.metadata as { compactedPartsBefore?: unknown } | undefined)?.compactedPartsBefore;
    return typeof raw === 'number' && Number.isFinite(raw) && raw > 0 ? Math.floor(raw) : 0;
}

function isCompactionSummaryMessage(message: UIMessage): boolean {
    return (message.metadata as { isCompactionSummary?: unknown } | undefined)?.isCompactionSummary === true;
}

/** A follow-up can prepend context to the sent-at part while the side reply is pending. */
function withoutPendingSideReply(prior: UIMessage, live: UIMessage): UIMessage {
    const [head, note] = prior.parts;
    const [stamp, ...body] = live.parts;
    const sentAt = (live.metadata as { sentAt?: string } | undefined)?.sentAt;
    if (!sentAt || (prior.metadata as { sentAt?: string } | undefined)?.sentAt !== sentAt) return prior;
    if (head?.type !== 'text' || stamp?.type !== 'text' || !(head.text === stamp.text || head.text.endsWith(`\n\n${stamp.text}`))) return prior;
    if (note?.type !== 'text' || note.text !== busyDispatchNote({ personalBusy: true })) return prior;
    // pushRow generates a bare { type, text } part. Never remove a part with user or provider metadata.
    if (Object.keys(note).some(key => key !== 'type' && key !== 'text')) return prior;
    // The user may have quoted the exact note. Require the entire released
    // text (including any reply quote) to still follow it before removing it.
    const intact = body.every((part, i) => {
        const kept = prior.parts[i + 2];
        return part.type === 'text' && kept?.type === 'text' && part.text === kept.text;
    });
    return intact && body.length ? { ...prior, parts: [head, ...prior.parts.slice(2)] } : prior;
}

/**
 * The prompt a retry starts from, given what the failed attempt persisted.
 *
 * The failed attempt may have COMPACTED the thread: pre-send auto-compaction
 * (or a mid-turn one that persisted) marked rows `isCompacted`, moved a part
 * boundary and appended an indicator carrying the summary. That rewrite lived
 * only in the attempt's own locals, while the retry restarted from the array
 * read before the turn began -- the full, uncompacted history. So every retry
 * re-ran the same compaction over the same rows (three "11 messages
 * summarized" dividers in a row, one per empty-stream retry, and the turn
 * never continued), and a retry that skipped re-compaction sent the whole
 * history again, with the new summary folded in at the end on top of it.
 *
 * When the database says the history was compacted since `current` was built,
 * rebase on the fresh effective view: the database decides which rows are
 * live and where the summary sits. The only thing `current` carries that the
 * database does not is edits to USER messages (stripped channel context, the
 * screen snippet / ephemeral context on the latest ask), so a user message
 * still live in the fresh view keeps its in-memory version. Without a
 * compaction this is the additive fold-in it always was.
 */
export function retryPromptAfterFailedAttempt(
    current: UIMessage[],
    freshRows: ReadonlyArray<{ id?: string; message: UIMessage; metadata?: { isCompacted?: unknown; steering?: boolean; personalBusy?: boolean } | null }>,
    fresh: UIMessage[]
): { messages: UIMessage[]; added: number; rebased: boolean; progressed: boolean } {
    const currentById = new Map(current.map(message => [message.id, message]));
    const compactedIds = new Set(freshRows.filter(row => row.metadata?.isCompacted).map(row => row.message.id));

    const compactedSinceRead =
        // A row the current prompt still carries that is now folded into a summary.
        current.some(message => compactedIds.has(message.id)) ||
        // A summary the current prompt has never carried (a new indicator).
        fresh.some(message => isCompactionSummaryMessage(message) && !currentById.has(message.id)) ||
        // A part boundary that moved inside a row both views carry.
        fresh.some(message => currentById.has(message.id) && partOffsetOf(message) !== partOffsetOf(currentById.get(message.id)));

    // answerBusyMainTurn and Go's busyRequeue release a text-only steer by
    // storage id. Its UI id may already be in current from an earlier retry.
    // Never discard a storage id that also names an independent UI row.
    const aliases = new Map<string, string>();
    const candidates = freshRows.filter(row => row.id && row.metadata?.steering === true && row.metadata.personalBusy === false && currentById.has(row.id));
    if (candidates.length) {
        const uiIds = new Set(freshRows.map(row => row.message.id));
        const effective = new Map(fresh.map(m => [m.id, m]));
        for (const { id, message } of candidates) {
            if (!id || uiIds.has(id) || message.role !== 'user') continue;
            const queued = currentById.get(id);
            const live = effective.get(message.id);
            if (queued?.role !== 'user' || !queued.parts.every(p => p.type === 'text') || live?.role !== 'user' || !hasParts(live)) continue;
            aliases.set(id, message.id);
            const prior = currentById.get(message.id);
            if (prior?.role === 'user' && partOffsetOf(prior) === partOffsetOf(live)) {
                currentById.set(message.id, withoutPendingSideReply(prior, live));
            }
        }
    }

    if (!compactedSinceRead) {
        // The retry budget counts newly read rows, before reconciling aliases.
        const added = messagesToFoldInOnRetry(new Set(currentById.keys()), fresh);
        let messages = current;
        if (aliases.size) {
            // Emit each persisted step once in path order, retaining in-memory
            // edits and inline attachments. Unlinked messages stay in the prompt.
            const path = fresh.filter(hasParts);
            const position = new Map(path.map((m, i) => [m.id, i]));
            messages = [];
            let cursor = 0;
            const emitThrough = (end: number) => {
                while (cursor <= end) {
                    const m = path[cursor++];
                    messages.push(currentById.get(m.id) ?? m);
                }
            };
            for (const m of current) {
                const uiId = aliases.get(m.id);
                if (uiId && currentById.has(uiId)) continue;
                const at = position.get(uiId ?? m.id);
                if (at === undefined) messages.push(m);
                else emitThrough(at);
            }
            emitThrough(path.length - 1);
        } else if (added.length) {
            messages = [...current, ...added];
        }
        return {
            messages: added.length ? withoutUnfinishedReplyTail(messages, currentById) : messages,
            added: added.length,
            rebased: false,
            progressed: hasFinishedToolStep(added),
        };
    }

    const newMessages: UIMessage[] = [];
    const messages = fresh.filter(hasParts).map(message => {
        const mine = currentById.get(message.id);
        if (!mine) {
            newMessages.push(message);
            return message;
        }
        // Whole user rows keep their in-memory version (edits that never
        // reached the database). A row whose boundary moved is the database's.
        if (message.role === 'user' && mine.role === 'user' && !isCompactionSummaryMessage(message) && partOffsetOf(message) === partOffsetOf(mine))
            return mine;
        return message;
    });
    return {
        messages: withoutUnfinishedReplyTail(messages, currentById),
        added: newMessages.length,
        rebased: true,
        progressed: hasFinishedToolStep(newMessages),
    };
}

const isToolPart = (part: unknown): boolean => {
    const t = (part as { type?: unknown }).type;
    return t === 'dynamic-tool' || (typeof t === 'string' && t.startsWith('tool-'));
};

const isSettledOrRunningToolPart = (part: unknown): boolean => {
    if (!isToolPart(part)) return false;
    const state = (part as { state?: unknown }).state;
    return state !== 'input-streaming';
};

/**
 * Whether a failed attempt's assistant message has no executed/finished tool
 * steps and no generated files (only preamble text, reasoning, step markers,
 * or incomplete `input-streaming` tool arguments that never executed), so it
 * can be safely discarded before retrying instead of stacking duplicate
 * preamble bubbles. Must be evaluated BEFORE `fixMessageStuckToolStates`
 * rewrites `input-streaming` parts to `output-error`.
 */
export function isDiscardablePartialReply(message: UIMessage | null | undefined): boolean {
    if (!message || message.role !== 'assistant') return false;
    for (const part of message.parts ?? []) {
        const p = part as { type?: unknown; state?: unknown };
        if (p.type === 'file') return false;
        if (isToolPart(part) && typeof p.state === 'string' && p.state !== '' && p.state !== 'input-streaming') {
            return false;
        }
    }
    return true;
}

/**
 * The failed attempt's reply, cut back to its last tool step.
 *
 * Prose the attempt was writing when it died (after its last tool call, or
 * with no tool call at all) went to the retry as the prompt's last message:
 * an assistant turn for the model to continue. Claude takes that as a
 * prefill; Gemini through OpenRouter and other models without prefill answer
 * HTTP 400, so a stream timeout turned into a dead turn with a different
 * error (Discord: Ian). The tool steps stay -- they are the progress a retry
 * resumes from -- and the half-written text (or incomplete input-streaming
 * tool args) is written again.
 */
export function withoutUnfinishedReplyTail(messages: UIMessage[], known: ReadonlyMap<string, UIMessage>): UIMessage[] {
    const last = messages[messages.length - 1];
    if (!last || last.role !== 'assistant' || known.has(last.id) || isCompactionSummaryMessage(last)) return messages;
    const parts = last.parts ?? [];
    let end = parts.length;
    while (end > 0 && !isSettledOrRunningToolPart(parts[end - 1])) end--;
    if (end === parts.length) return messages;
    if (end === 0) return messages.slice(0, -1);
    return [...messages.slice(0, -1), { ...last, parts: parts.slice(0, end) }];
}

/**
 * Whether a retry names the user message the thread ends on.
 *
 * A turn that fails before writing its reply leaves the active path on the
 * user's message, and older clients' Retry named that message (desktop) or
 * the reply before it. Taken as a retry, a user target cut the question out
 * of the prompt and put the new reply in its slot. It is a regenerate from
 * the end: the question stays and is answered again.
 */
export function retryNamesTrailingUserMessage(
    target: { id: string; message?: { role?: string } | null } | null | undefined,
    activePath: readonly string[]
): boolean {
    if (!target || target.message?.role !== 'user') return false;
    return activePath.length > 0 && activePath[activePath.length - 1] === target.id;
}

/**
 * Which row a "regenerate from the end of the conversation" should replace.
 *
 * That request names no message (the thread ends on the user's turn), so it
 * never tripped the edit/retry supersede guard: clicking Regenerate again
 * after a network error, while the first retry was still streaming, started
 * a second and a third turn beside it (Discord: three parallel runs, three
 * final replies). While a turn is live, the regenerate is a retry of that
 * turn's in-flight assistant row -- the superseded turn stops and its row is
 * replaced instead of a new reply stacking after it. Null means nothing to
 * replace: an idle thread, or a live turn that has not written its row yet.
 */
export function regenerateRetryTarget(opts: {
    regenerate?: boolean;
    retryOfMessageId?: string | null;
    replaceMessageId?: string | null;
    generating: boolean;
    inflightMessageStorageId?: string | null;
}): string | null {
    if (!opts.regenerate || !opts.generating) return null;
    if (opts.retryOfMessageId || opts.replaceMessageId) return null;
    return opts.inflightMessageStorageId || null;
}

/**
 * Whether a turn's late `isGenerating: true` + model write may still go out.
 * prepareTurnRequest writes it again after its awaits (pre-send compaction,
 * history conversion, image preprocessing), which can take many seconds. A
 * turn that was stopped, or superseded by a resend with another model, in that
 * time no longer owns the thread: its write put the thread's model back to the
 * one it was started with, over the turn that replaced it, and turned a stopped
 * composer back into a spinner (X: Xezn_w). `takenOver` is only asked when the
 * turn was not aborted. Go's runner has the same guard (presendGenerating).
 */
export function turnMayMarkGenerating(signal: AbortSignal, takenOver: () => boolean): boolean {
    return !signal.aborted && !takenOver();
}
