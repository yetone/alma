/**
 * Every path that archives or deletes a conversation — the routes, the AI
 * tool, worktree cleanup — takes its herdr handouts along through here
 * (followFromAnyThread): plan first, capturing the title and the handouts
 * while the row is still there; run only once the operation succeeded. A
 * failed deletion leaves the conversation and its chats alone.
 */
import { databaseService } from './database-sqlite';
import { herdrThreadOps } from './herdr';
import { getPersonalAgent } from './personal/personalAgent';
import { normalizedGtdStatus } from './lead-status-cascade';
import { followUpHandoutsOf, planHerdrCascade, type CascadeSource } from './herdr/cascade';

export interface HerdrDisposalOptions {
    /** The auto-archive sweep: open chats stay, whatever follows them. */
    onlyClosed?: boolean;
    /** Thread sync broadcast (server passes its own); absent, updates are only in the DB. */
    broadcast?: (type: string, data: unknown) => void;
    /** How a follow-up thread goes with the source (server passes deleteThreadCore); default the plain trash delete. */
    disposeThread?: (id: string) => boolean;
}

export interface HerdrDisposalCascade {
    run(): Promise<void>;
}

export function planHerdrDisposalCascade(id: string, mode: 'archive' | 'delete', opts?: HerdrDisposalOptions): HerdrDisposalCascade | null {
    const agent = getPersonalAgent();
    if (!agent?.settings().followFromAnyThread) return null;
    const title = databaseService.getThreadById(id)?.title ?? null;
    const ops = herdrThreadOps();
    const runs = agent as { getRun?: (id: string) => { herdr?: { paneId?: string } | null } | null } | null;
    let handouts = { threads: [] as string[], panes: [] as string[] };
    try {
        handouts = followUpHandoutsOf(databaseService.getAllThreads(), id, runId => runs?.getRun?.(runId)?.herdr?.paneId ?? null);
    } catch {
        /* the handouts are a courtesy: an unreadable DB still deletes the thread */
    }
    const src: CascadeSource = {
        watchedPanes: t => (ops ? ops.watches().filter(w => w.threadId === t).map(w => w.paneId) : []),
        followUpPanes: () => handouts.panes,
        followUpThreads: () => handouts.threads,
        chatOpen: pane => (ops ? ops.chatOpen(pane) : false),
        watchOwner: pane => ops?.watches().find(w => w.paneId === pane)?.threadId ?? null,
        archiveChat: pane => {
            if (!ops) throw new Error('herdr is not running');
            return ops.archiveChat(pane).then(() => undefined);
        },
        deleteChat: (pane, o) => {
            if (!ops) throw new Error('herdr is not running');
            void o.sessionRecord; // always false: herdrThreadOps.deleteChat keeps the agent's session
            return ops.deleteChat(pane).then(() => undefined);
        },
        unwatch: pane => ops?.unwatch(pane),
        archiveThread: async t => {
            const row = databaseService.getThreadById(t);
            if (!row) return;
            const meta = { ...((row.metadata ?? {}) as Record<string, unknown>) };
            const prev = normalizedGtdStatus(meta);
            if (prev === 'archived') return;
            const updated = databaseService.updateThread(t, {
                metadata: { ...meta, gtdStatus: 'archived', ...(prev !== 'inbox' ? { archivedFrom: prev } : {}), herdrCascadeOf: id },
            });
            if (updated) opts?.broadcast?.('thread_updated', updated);
        },
        deleteThread: t => {
            const gone = opts?.disposeThread ? opts.disposeThread(t) : databaseService.deleteThread(t);
            if (gone) opts?.broadcast?.('thread_deleted', { id: t });
        },
    };
    const plan = planHerdrCascade(id, mode, src, true, opts);
    if (!plan) return null;
    return {
        run: () =>
            plan
                .run()
                .then(({ taken, leftOpen }) => agent.notifyHerdrCascade?.(id, mode === 'archive' ? 'archived' : 'deleted', taken, title ?? undefined, leftOpen))
                .catch(err => console.warn(`[HerdrCascade] ${mode} ${id} failed:`, err instanceof Error ? err.message : err)),
    };
}
