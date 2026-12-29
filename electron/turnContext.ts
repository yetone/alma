/**
 * The per-turn context Alma puts in front of a user message (retrieved
 * memories, and the `[Context: …]` block with the date, MEMORY.md, the daily
 * notes, activity) is part of what the model saw for that turn, so it is kept
 * and replayed byte for byte on every later request.
 *
 * Injecting it only into the newest user message and rebuilding older ones
 * from the database without it changed the history on every turn: the cached
 * prefix ended at the previous user message, and after a long tool loop the
 * provider's lookback could not reach an earlier cache point, so a long thread
 * paid for its whole history again each turn (Discord: Margma).
 *
 * What grows as the thread goes on comes here too, as `once` blocks: the
 * skills picked so far and the cards of the objects mentioned. In the system
 * prompt each new one changed text that sits in front of the whole history,
 * and a provider that caches by common prefix billed all of it again (Discord:
 * xinmm).
 */
import type { ModelMessage, UserModelMessage } from 'ai';

export interface TurnContext {
    /** Retrieved memories, a text part of its own. */
    memory: string;
    /** The body of the `[Context: …]` block. */
    dynamic: string;
}

/** Put a turn's context into its user message, in the layout the model first saw. */
export function applyTurnContext(message: UserModelMessage, context: TurnContext): void {
    if (context.memory) {
        if (typeof message.content === 'string') {
            message.content = `${context.memory}\n\n${message.content}`;
        } else if (Array.isArray(message.content)) {
            message.content = [{ type: 'text' as const, text: context.memory }, ...message.content];
        }
    }
    if (!context.dynamic) return;
    const contextBlock = `[Context: ${context.dynamic}]\n\n`;
    if (typeof message.content === 'string') {
        message.content = `${contextBlock}${message.content}`;
    } else if (Array.isArray(message.content)) {
        const firstTextIdx = message.content.findIndex(p => p?.type === 'text' && typeof p.text === 'string');
        if (firstTextIdx >= 0) {
            const part = message.content[firstTextIdx] as { type: 'text'; text: string };
            message.content = [
                ...message.content.slice(0, firstTextIdx),
                { ...part, text: `${contextBlock}${part.text}` },
                ...message.content.slice(firstTextIdx + 1),
            ];
        } else {
            message.content = [{ type: 'text', text: contextBlock.trimEnd() }, ...message.content];
        }
    }
}

/**
 * The `once` blocks (each `<tag>…</tag>`) the current turn adds: those the
 * history does not already say. Only the last block of a kind counts, since a
 * newer one replaces it. After a compaction dropped the message that carried
 * a block, it comes back by itself.
 */
export function newOnceBlocks(once: readonly string[], earlier: readonly TurnContext[]): string[] {
    return once.filter(block => {
        const tag = block.slice(0, block.indexOf('>') + 1);
        for (let i = earlier.length - 1; i >= 0; i--) {
            if (earlier[i].dynamic.includes(`\n\n${tag}`)) return !earlier[i].dynamic.includes(`\n\n${block}`);
        }
        return true;
    });
}

/**
 * The dynamic-context sections that can follow the file-memory block. The
 * block has no closing tag, so this tells where it ended in an earlier turn.
 */
const AFTER_FILE_MEMORY = [
    '\n\nTHREAD ID - ',
    '\n\nPARENT THREAD — ',
    '\n\nTELEGRAM GROUPS — ',
    '\n\nACTIVE DISCORD CHANNELS — ',
    '\n\nTELEGRAM GROUPS DIRECTORY:',
    '\n\n## Recent activity context',
    '\n\n## Relevant past activity (matched to your message)',
    '\n\n<',
];

/**
 * The headers that identify a file-memory block in a dynamic context (the
 * default agent's, a bot's own, and plain chat's).
 */
const FILE_MEMORY_HEADERS = ['\n\nFILE-BASED MEMORY — ', '\n\nMEMORY — What you remember from earlier conversations:'];

/**
 * The source marker of a file-memory block without a known header (tests and
 * future formats): the first sentence of its first line. The date and path
 * after it may change from day to day or bot to bot.
 */
function fileMemorySource(fileMemory: string): string {
    const body = fileMemory.startsWith('\n\n') ? fileMemory.slice(2) : fileMemory;
    const nl = body.indexOf('\n');
    const line = nl >= 0 ? body.slice(0, nl) : body;
    const stop = line.indexOf('. ');
    return stop >= 0 ? line.slice(0, stop + 1) : line;
}

/** Where the file-memory block starts in `dynamic`, or -1 when it carries none. */
function fileMemoryBlockStart(dynamic: string, fileMemory: string): number {
    for (const header of FILE_MEMORY_HEADERS) {
        const at = dynamic.indexOf(header);
        if (at >= 0) return at;
    }
    const source = fileMemorySource(fileMemory);
    if (!source) return -1;
    const at = dynamic.indexOf(source);
    if (at < 0) return -1;
    return fileMemory.startsWith('\n\n') && at >= 2 && dynamic.slice(at - 2, at) === '\n\n' ? at - 2 : at;
}

/**
 * Whether the most recent file-memory block in the visible history is exactly
 * `fileMemory`. Turns that carried no block (it was unchanged) are skipped; a
 * block that was compacted away, came from another source, or changed means
 * the current block is sent again.
 */
function earlierFileMemoryMatches(fileMemory: string, earlier: readonly TurnContext[]): boolean {
    for (let i = earlier.length - 1; i >= 0; i--) {
        const dynamic = earlier[i].dynamic;
        const start = fileMemoryBlockStart(dynamic, fileMemory);
        if (start < 0) continue;
        if (!dynamic.startsWith(fileMemory, start)) return false;
        const rest = dynamic.slice(start + fileMemory.length);
        return rest === '' || AFTER_FILE_MEMORY.some(prefix => rest.startsWith(prefix));
    }
    return false;
}

/**
 * Apply the saved contexts to the earlier user messages and decide the current
 * one: its saved context when it has one (a continuation or a retry), else the
 * fresh one, minus the file memory when the last visible file-memory block is
 * identical, and retrieved memories when an earlier turn in the history
 * already carries the same text, plus the `once` blocks it does not carry
 * yet. Returns the current turn's context and whether it is new and
 * should be saved.
 *
 * User UI messages and user model messages pair up by order; when their counts
 * differ the pairing is unknown, and only the last user message gets context.
 */
export function placeTurnContexts(
    modelMessages: ModelMessage[],
    userMessageIds: string[],
    saved: ReadonlyMap<string, TurnContext>,
    fresh: TurnContext & { fileMemory: string; once: readonly string[] }
): { context: TurnContext; isNew: boolean } | null {
    const userModelMessages = modelMessages.filter((m): m is UserModelMessage => m.role === 'user');
    const last = userModelMessages.at(-1);
    const currentId = userMessageIds.at(-1);
    if (!last || !currentId) return null;

    const earlier: TurnContext[] = [];
    if (userModelMessages.length === userMessageIds.length) {
        for (let i = 0; i < userModelMessages.length - 1; i++) {
            const context = saved.get(userMessageIds[i]);
            if (!context) continue;
            applyTurnContext(userModelMessages[i], context);
            earlier.push(context);
        }
    }

    const kept = saved.get(currentId);
    let context: TurnContext;
    if (kept) {
        context = kept;
    } else {
        let { memory, dynamic } = fresh;
        if (fresh.fileMemory && earlierFileMemoryMatches(fresh.fileMemory, earlier)) {
            dynamic = dynamic.replace(fresh.fileMemory, '');
        }
        if (memory && earlier.some(c => c.memory === memory)) memory = '';
        for (const block of newOnceBlocks(fresh.once, earlier)) dynamic += `\n\n${block}`;
        context = { memory, dynamic };
    }
    applyTurnContext(last, context);
    return { context, isNew: !kept };
}
