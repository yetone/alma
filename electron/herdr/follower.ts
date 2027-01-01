/**
 * Who follows a herdr chat handed out by a conversation (the `followerOf`
 * gate server.ts wires into the herdr routes), extracted so the rules are
 * testable without a server.
 *
 * The main conversation follows its own handouts and the work it dispatched;
 * with `followFromAnyThread` on, every conversation follows the chats it
 * handed out itself, its dispatched work included. Follow-up and cron
 * threads never follow (a follow must not nest a follow), and a thread that
 * is not there follows nothing.
 */
import { isHerdrFollowUpThread } from '../personal/herdrFollowUp';

export interface FollowerThread {
    title?: string;
    metadata?: unknown;
}

export interface FollowerHost {
    /** Settings → followFromAnyThread. */
    followFromAnyThread: boolean;
    /** The personal agent's main conversation; null when there is none. */
    mainThreadId: string | null;
    /** The thread row, or null when there is none (never created, deleted). */
    getThread(threadId: string): FollowerThread | null | undefined;
}

/** Cron and follow-up threads handing a task out would nest a follow in a follow. */
function hiddenFromFollow(t: FollowerThread | null | undefined): boolean {
    if (!t) return true;
    const title = t.title ?? '';
    const meta = (t.metadata ?? {}) as Record<string, unknown>;
    if (meta.isCron || title.startsWith('⏰ Cron:')) return true;
    // Old follow-up threads predate the flag and are told by their title — a
    // thread named like one is hidden whether it carries run metadata or not.
    if (title === 'herdr' || title.startsWith('herdr · ')) return true;
    return isHerdrFollowUpThread({ title, metadata: t.metadata });
}

export function followerFor(threadId: string, host: FollowerHost): string | null {
    const main = host.mainThreadId;
    if (!main) return null;
    if (threadId === main) return main;
    const t = host.getThread(threadId);
    const run = (t?.metadata as { personalRun?: { parentThreadId?: string | null } } | undefined)?.personalRun;
    // The main conversation's dispatched work keeps reporting to main, whatever the setting says.
    if (run && (run.parentThreadId ?? main) === main) {
        return !host.followFromAnyThread || !hiddenFromFollow(t) ? main : null;
    }
    if (!host.followFromAnyThread) return null;
    if (!t || hiddenFromFollow(t)) return null;
    // A work thread hands its own chats out for the conversation that
    // dispatched it, the way the main conversation's work does for main —
    // otherwise its reports sink into a run thread hidden from the chat lists.
    if (run) {
        let owner: string | null = run.parentThreadId ?? null;
        for (let depth = 0; depth < 10 && owner; depth++) {
            const t2 = host.getThread(owner);
            if (!t2) return main; // the conversation chain is gone: reports fall back to main, as run reports do
            const r2 = (t2.metadata as { personalRun?: { parentThreadId?: string | null } } | undefined)?.personalRun;
            if (!r2) return owner; // a real conversation: it follows, it reads
            if (hiddenFromFollow(t2)) return null; // a hidden run thread chain: nobody reads it there
            owner = r2.parentThreadId ?? null;
        }
        return main; // a pathological parent chain: the universal inbox
    }
    return threadId;
}
