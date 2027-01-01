/**
 * A conversation's herdr chats go with it: archiving or deleting the
 * conversation takes the chats it handed out — the ones still followed for
 * it, and the ones its follow-up threads looked at (finished follows are
 * found nowhere else) — to Past chats or gone, the way a person would take
 * them along. Only under followFromAnyThread (the caller decides that).
 *
 * A chat that is open is somebody's chat right now: it goes only when this
 * conversation still follows it (a watch of ours, working included). One
 * opened by hand since, or followed by another conversation, is left alone
 * and counted (postmortem/356: never close a chat that is in use). The
 * auto-archive sweep only ever takes closed chats.
 */
export interface CascadeSource {
    /** Chats still followed for the conversation. */
    watchedPanes(threadId: string): string[];
    /** Panes its follow-up threads looked at. */
    followUpPanes(threadId: string): string[];
    /** The threads that looked at its handouts; they go with it too. */
    followUpThreads(threadId: string): string[];
    /** Whether the chat is still open (long-closed ones are forgotten, not an error). */
    chatOpen(paneId: string): boolean;
    /** Who watches the chat now (null when nobody does): an open chat follows for someone. */
    watchOwner?(paneId: string): string | null | undefined;
    archiveChat(paneId: string): Promise<void>;
    /** Without the session record: the agent's own session stays, so the chat can be reopened. */
    deleteChat(paneId: string, opts: { sessionRecord: boolean }): Promise<void>;
    unwatch(paneId: string): void;
    archiveThread(threadId: string): Promise<void> | void;
    deleteThread(threadId: string): Promise<void> | void;
}

export interface HerdrCascadeOptions {
    /** The auto-archive sweep: open chats stay, whatever follows them. */
    onlyClosed?: boolean;
}

export interface CascadeResult {
    /** Chats really archived or deleted. */
    taken: number;
    /** Open chats left alone (the notice names the count). */
    leftOpen: number;
}

export function cascadeHerdrChats(threadId: string, mode: 'archive' | 'delete', src: CascadeSource, opts?: HerdrCascadeOptions): Promise<CascadeResult> {
    // A follow-up thread's pane may since have been handed out by (and watched
    // for) another conversation: watches overwrite per chat, and that live
    // follow is not ours to close.
    const panes = [...new Set([...src.watchedPanes(threadId), ...src.followUpPanes(threadId)])];
    let taken = 0;
    let leftOpen = 0;
    const work = async (): Promise<CascadeResult> => {
        for (const pane of panes) {
            let open = false;
            try {
                open = src.chatOpen(pane);
            } catch {
                open = false;
            }
            const owner = src.watchOwner?.(pane) ?? null;
            if (open && (opts?.onlyClosed || !owner || owner !== threadId)) {
                // Open and not ours to close: the sweep never touches open
                // chats, one opened by hand may be the user's own now, and a
                // live follow of another conversation is theirs.
                leftOpen++;
                continue;
            }
            src.unwatch(pane);
            if (!open) continue; // long closed: the records go, nothing to close
            try {
                if (mode === 'archive') await src.archiveChat(pane);
                else await src.deleteChat(pane, { sessionRecord: false });
                taken++;
            } catch (err) {
                console.warn(`[HerdrCascade] ${pane} ${mode} failed:`, err instanceof Error ? err.message : err);
            }
        }
        for (const t of src.followUpThreads(threadId)) {
            try {
                if (mode === 'archive') await src.archiveThread(t);
                else await src.deleteThread(t);
            } catch (err) {
                console.warn(`[HerdrCascade] follow-up ${t} ${mode} failed:`, err instanceof Error ? err.message : err);
            }
        }
        return { taken, leftOpen };
    };
    return work();
}

export interface HerdrCascadePlan {
    /** Takes the captured handouts along; the caller runs it only after its own operation succeeded. */
    run(): Promise<CascadeResult>;
}

/**
 * Captures nothing but the closure: every watch, liveness and handout read
 * happens through `src`, so planning never touches a chat. Null when the
 * setting is off — no path plans a cascade it must not run.
 */
export function planHerdrCascade(threadId: string, mode: 'archive' | 'delete', src: CascadeSource, enabled: boolean, opts?: HerdrCascadeOptions): HerdrCascadePlan | null {
    if (!enabled) return null;
    return { run: () => cascadeHerdrChats(threadId, mode, src, opts) };
}

export interface FollowUpRow {
    id: string;
    metadata?: unknown;
}

export interface FollowUpHandouts {
    threads: string[];
    panes: string[];
}

/**
 * The follow-up threads one conversation's handouts were looked at in, and
 * the chats they were about: personalRun.herdrFollowUp naming it as the
 * parent. The pane comes from the thread's metadata (herdrPaneId, kept at
 * dispatch), else from the run it belonged to.
 */
export function followUpHandoutsOf(rows: FollowUpRow[], threadId: string, paneOfRun?: (runId: string) => string | null | undefined): FollowUpHandouts {
    const out: FollowUpHandouts = { threads: [], panes: [] };
    for (const row of rows) {
        const run = (row.metadata as { personalRun?: { herdrFollowUp?: unknown; parentThreadId?: string | null; herdrPaneId?: string; runId?: string } } | null | undefined)
            ?.personalRun;
        if (!run?.herdrFollowUp || (run.parentThreadId ?? null) !== threadId) continue;
        out.threads.push(row.id);
        const pane = run.herdrPaneId ?? (run.runId ? paneOfRun?.(run.runId) : null) ?? null;
        if (pane) out.panes.push(pane);
    }
    return out;
}
