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
 * skills picked so far, the tasks still open and the cards of the objects
 * mentioned. In the system prompt each new one changed text that sits in front
 * of the whole history, and a provider that caches by common prefix billed all
 * of it again (Discord: xinmm).
 */
import type { ModelMessage, UserModelMessage } from 'ai';
import { NO_TASKS_BLOCK } from './active-tasks';

/** A disappearing catalog is news only after a visible one. */
const EMPTY_OTHER_SKILLS_BLOCK = '<other_skills>\n(empty)\n</other_skills>';

// The scope stays in the persisted once block and is never shown to the
// model. Scope changes may cut the prefix to withhold the old catalog.
const SCOPED_CATALOG_TAG = /^<other_skills:((?:acp:)?[a-f0-9]{64})>\n/;
const SAVED_CATALOG = /\n\n<other_skills:((?:acp:)?[a-f0-9]{64})>\n([\s\S]*?)\n<\/other_skills>/g;

export function otherSkillsOnceBlock(catalog: string, scope: string): string {
    return (catalog || EMPTY_OTHER_SKILLS_BLOCK).replace('<other_skills>', `<other_skills:${scope}>`);
}

function catalogKeys(block: string): string[] {
    return block
        .split('\n')
        .filter(line => line.startsWith('- '))
        .map(line => /^- "([^"]+)"/.exec(line)?.[1].toLowerCase() ?? '');
}

function scopeCatalogContext(context: TurnContext, scope: string, visibleKeys?: ReadonlySet<string>): TurnContext {
    const dynamic = context.dynamic.replace(SAVED_CATALOG, (block, blockScope: string, body: string) => {
        if (blockScope !== scope) return '';
        if (!visibleKeys) return block;
        if (body !== '(empty)' && (visibleKeys.size === 0 || catalogKeys(body).some(key => !visibleKeys.has(key)))) return '';
        return `\n\n<other_skills>\n${body}\n</other_skills>`;
    });
    return dynamic === context.dynamic ? context : { ...context, dynamic };
}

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
 * a block, it comes back by itself. That no task is left is only news to a
 * history that names some.
 */
export function newOnceBlocks(once: readonly string[], earlier: readonly TurnContext[]): string[] {
    return once.filter(block => {
        const tag = SCOPED_CATALOG_TAG.test(block) ? '<other_skills:' : block.slice(0, block.indexOf('>') + 1);
        for (let i = earlier.length - 1; i >= 0; i--) {
            if (earlier[i].dynamic.includes(`\n\n${tag}`)) return !earlier[i].dynamic.includes(`\n\n${block}`);
        }
        if (block.replace(SCOPED_CATALOG_TAG, '<other_skills>\n') === EMPTY_OTHER_SKILLS_BLOCK) return false;
        return block !== NO_TASKS_BLOCK || earlier.some(c => c.dynamic.includes(INLINE_TASKS_HEAD));
    });
}

/** Starts the task list as a turn's context carried it before it was a `once` block. */
const INLINE_TASKS_HEAD = '\n\nACTIVE TASKS — ';

/** How the file memory starts in a turn's context (persona-context.ts, turn-prompt.ts plainMemory). */
const FILE_MEMORY_HEADS = ['\n\nFILE-BASED MEMORY — ', '\n\nMEMORY — What you remember from earlier conversations:'];
/** What can stand right behind it there. */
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
 * Whether the last file memory the history carries is this one, whole. An
 * older copy does not count: a note changed and changed back is what the model
 * must hear again.
 */
export function fileMemoryStands(fileMemory: string, earlier: readonly TurnContext[]): boolean {
    const head = FILE_MEMORY_HEADS.find(h => fileMemory.startsWith(h));
    if (!head) return false;
    for (let i = earlier.length - 1; i >= 0; i--) {
        const { dynamic } = earlier[i];
        const at = dynamic.indexOf(head);
        if (at < 0) continue;
        if (!dynamic.startsWith(fileMemory, at)) return false;
        const rest = dynamic.slice(at + fileMemory.length);
        return rest === '' || AFTER_FILE_MEMORY.some(s => rest.startsWith(s));
    }
    return false;
}

/**
 * Apply the saved contexts to the earlier user messages and decide the current
 * one: its saved context when it has one (a continuation or a retry), else the
 * fresh one, minus the file memory when it is still the last one in the
 * history and the retrieved memories when an earlier turn already carries the
 * same text, plus the `once` blocks it does not carry yet. Returns the current
 * turn's context and whether it is new and should be saved.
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

    const catalog = fresh.once.find(block => SCOPED_CATALOG_TAG.test(block));
    const scope = catalog?.match(SCOPED_CATALOG_TAG)?.[1] ?? '';
    // An ACP session can receive just the last user message. A fresh
    // session can also drop older messages when bounding its replay.
    const acp = scope.startsWith('acp:');
    const visibleKeys = new Set(catalogKeys(catalog ?? '').filter(Boolean));
    const earlier: TurnContext[] = [];
    if (userModelMessages.length === userMessageIds.length) {
        for (let i = 0; i < userModelMessages.length - 1; i++) {
            const stored = saved.get(userMessageIds[i]);
            if (!stored) continue;
            // Keep the saved block for the once comparison even when a
            // revoked skill makes that snapshot ineligible for the model.
            applyTurnContext(userModelMessages[i], scopeCatalogContext(stored, acp ? '' : scope, visibleKeys));
            earlier.push(stored);
        }
    }

    const kept = saved.get(currentId);
    let context: TurnContext;
    if (kept) {
        context = scopeCatalogContext(kept, scope);
        // A retry keeps the original context except when the discovery
        // catalog changed or its earlier carrier was compacted away.
        if (catalog && newOnceBlocks([catalog], [...earlier, kept]).length > 0) {
            context = { ...context, dynamic: context.dynamic.replace(SAVED_CATALOG, '') + `\n\n${catalog}` };
        }
    } else {
        let { memory, dynamic } = fresh;
        if (fileMemoryStands(fresh.fileMemory, earlier)) dynamic = dynamic.replace(fresh.fileMemory, '');
        if (memory && earlier.some(c => c.memory === memory)) memory = '';
        for (const block of newOnceBlocks(fresh.once, earlier)) dynamic += `\n\n${block}`;
        context = { memory, dynamic };
    }
    // Keep the saved once history small. Only ACP needs a transient copy
    // on the newest message when the current catalog was already announced.
    const current = acp && catalog && !context.dynamic.includes(catalog) ? { ...context, dynamic: context.dynamic + `\n\n${catalog}` } : context;
    applyTurnContext(last, scopeCatalogContext(current, scope, visibleKeys));
    return { context, isNew: !kept };
}
