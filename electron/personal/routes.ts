/**
 * HTTP surface of the personal agent (`alma personal …`, the phone, the
 * desktop Settings page). Everything goes through PersonalAgent.
 */

import type { Application, Response } from 'express';
import type { PersonalAgent, RunKind } from './personalAgent';
import { PersonalError } from './personalAgent';
import { appendAttachmentPaths, type SavedAttachment } from '../services/turnAttachments';
import { blockedHerdrRows, buildToday, enrichToday, isLive, parseTodayRange, type TodayMessage } from './today';

/** A herdr chat the personal agent follows (electron/herdr/watch.ts FollowedHerdrChat). */
export interface PersonalHerdrChat {
    paneId: string;
    status: string;
}

export function registerPersonalRoutes(
    app: Application,
    agent: () => PersonalAgent | null,
    /** The herdr chats it follows, listed beside its runs: work handed to herdr shows while it runs, not only once reported. */
    herdrChats: () => PersonalHerdrChat[] = () => [],
    /** The files the user sent in the dispatching turn, saved on this Mac; their paths go into the task. */
    turnAttachments?: (threadId: string, messageId?: string) => Promise<SavedAttachment[]>,
    /** The main conversation's messages created in [from, to) (ISO), for /api/personal/today. */
    todayMessages?: (threadId: string, from: string, to: string) => TodayMessage[],
    /** Resolve message IDs to their owning threadId across all threads, for /api/personal/today. */
    messageThreads?: (messageIds: string[]) => Map<string, string>
): void {
    const fail = (res: Response, err: unknown) => {
        if (err instanceof PersonalError) return res.status(err.status).json({ error: err.message });
        console.error('[Personal] request failed:', err);
        return res.status(500).json({ error: err instanceof Error ? err.message : 'Personal agent request failed' });
    };
    const need = (): PersonalAgent => {
        const a = agent();
        if (!a) throw new PersonalError(503, 'Personal agent is not ready');
        return a;
    };

    app.get('/api/personal', (_req, res) => {
        try {
            res.json(need().overview());
        } catch (err) {
            fail(res, err);
        }
    });

    app.put('/api/personal/main', (req, res) => {
        try {
            const threadId = typeof req.body?.threadId === 'string' ? req.body.threadId : '';
            if (!threadId) throw new PersonalError(400, 'threadId is required');
            need().setMainThread(threadId);
            res.json(need().overview());
        } catch (err) {
            fail(res, err);
        }
    });

    // The conversations that were the main one before (a new main conversation keeps them reachable).
    app.get('/api/personal/past', (_req, res) => {
        try {
            res.json({ threads: need().pastMainThreads() });
        } catch (err) {
            fail(res, err);
        }
    });

    app.put('/api/personal/settings', (req, res) => {
        try {
            const body = req.body && typeof req.body === 'object' ? req.body : {};
            need().updateSettings(body);
            res.json(need().overview());
        } catch (err) {
            fail(res, err);
        }
    });

    app.get('/api/personal/runs', (req, res) => {
        try {
            const limit = Number(req.query.limit) || 50;
            const kind =
                typeof req.query.kind === 'string' && ['routine', 'dispatch', 'inbound'].includes(req.query.kind) ? (req.query.kind as RunKind) : undefined;
            const runs = need().listRuns(limit, kind);
            let chats: PersonalHerdrChat[] = [];
            if (!kind) {
                try {
                    chats = herdrChats();
                } catch {
                    /* herdr down: the runs alone */
                }
            }
            res.json({ runs, approvals: need().pendingApprovals(), herdrChats: chats });
        } catch (err) {
            fail(res, err);
        }
    });

    app.get('/api/personal/runs/:id', (req, res) => {
        try {
            const run = need().getRun(req.params.id);
            if (!run) throw new PersonalError(404, 'No such run');
            res.json(run);
        } catch (err) {
            fail(res, err);
        }
    });

    // A day's output, one row a run (today.ts).
    app.get('/api/personal/today', (req, res) => {
        try {
            const tz = typeof req.query.tz === 'string' && req.query.tz !== '' ? Number(req.query.tz) : undefined;
            const rg = parseTodayRange(
                typeof req.query.date === 'string' ? req.query.date : undefined,
                Number(req.query.days) || 1,
                tz !== undefined && Number.isFinite(tz) && Math.abs(tz) <= 14 * 60 ? Math.trunc(tz) : undefined
            );
            if (!rg) throw new PersonalError(400, 'date must be YYYY-MM-DD');
            const a = need();
            const result = buildToday(a.listRuns(500), a.pendingApprovals(), rg);
            if (isLive(rg)) {
                try {
                    result.attention.push(...blockedHerdrRows(herdrChats() as any));
                    result.attention.sort((x, y) => (Date.parse(y.at) || 0) - (Date.parse(x.at) || 0));
                } catch {
                    /* herdr down */
                }
            }
            const main = a.settings().threadId || '';
            if (todayMessages) {
                const hour = 3600_000;
                const fromISO = new Date(rg.from.getTime() - hour).toISOString();
                const toISO = new Date(rg.to.getTime() + hour).toISOString();
                const loaded = new Set<string>();
                if (main) {
                    loaded.add(main);
                    enrichToday(todayMessages(main, fromISO, toISO), main, result);
                }
                const allRows = [...result.attention, ...result.items, ...result.quiet];
                const unresolvedIds = [...new Set(allRows.filter(r => !r.threadId && r.messageId).map(r => r.messageId!))];
                if (unresolvedIds.length > 0 && messageThreads) {
                    const resolved = messageThreads(unresolvedIds);
                    for (const tid of new Set(resolved.values())) {
                        if (!tid || loaded.has(tid)) continue;
                        loaded.add(tid);
                        enrichToday(todayMessages(tid, fromISO, toISO), tid, result, { allowSpokeIn: false });
                    }
                    for (const row of allRows) {
                        if (!row.threadId && row.messageId) {
                            const tid = resolved.get(row.messageId);
                            if (tid) row.threadId = tid;
                        }
                    }
                }
                const stillUnresolved = allRows.some(r => !r.threadId && (r.messageId || (r.kind === 'routine' && r.runThreadId)));
                if (stillUnresolved) {
                    for (const p of a.pastMainThreads()) {
                        if (!p.threadId || loaded.has(p.threadId)) continue;
                        loaded.add(p.threadId);
                        enrichToday(todayMessages(p.threadId, fromISO, toISO), p.threadId, result);
                    }
                }
            }
            const days = Math.min(31, Math.max(1, Math.floor(Number(req.query.days) || 1)));
            const last = new Date(rg.to.getTime() - 1);
            const offset = tz !== undefined && Number.isFinite(tz) ? tz : -last.getTimezoneOffset();
            const date = new Date(last.getTime() + offset * 60_000).toISOString().slice(0, 10);
            res.json({
                date,
                days,
                from: rg.from.toISOString(),
                to: rg.to.toISOString(),
                ...(main ? { threadId: main } : {}),
                running: result.running,
                attention: result.attention,
                items: result.items,
                quiet: result.quiet,
            });
        } catch (err) {
            fail(res, err);
        }
    });

    app.get('/api/personal/approvals', (_req, res) => {
        try {
            res.json({ approvals: need().pendingApprovals() });
        } catch (err) {
            fail(res, err);
        }
    });

    app.post('/api/personal/approvals/:id', async (req, res) => {
        try {
            const decision = req.body?.decision;
            if (decision !== 'approve' && decision !== 'deny') throw new PersonalError(400, 'decision must be "approve" or "deny"');
            const approval = await need().decideApproval(req.params.id, decision === 'approve');
            res.json(approval);
        } catch (err) {
            fail(res, err);
        }
    });

    app.post('/api/personal/dispatch', async (req, res) => {
        try {
            const b = req.body ?? {};
            // A run handed images it is never told about cannot use them.
            let task = typeof b.task === 'string' ? b.task : '';
            if (task.trim() && typeof b.sourceThreadId === 'string' && turnAttachments) {
                try {
                    task = appendAttachmentPaths(
                        task,
                        await turnAttachments(b.sourceThreadId, typeof b.sourceMessageId === 'string' ? b.sourceMessageId : undefined)
                    );
                } catch (err) {
                    console.warn('[Personal] dispatch attachments:', err instanceof Error ? err.message : err);
                }
            }
            const reasoningEffort = typeof b.reasoningEffort === 'string' ? b.reasoningEffort : typeof b.effort === 'string' ? b.effort : undefined;
            const run = await need().dispatch({
                title: typeof b.title === 'string' ? b.title : undefined,
                task,
                model: typeof b.model === 'string' ? b.model : undefined,
                reasoningEffort,
                sourceThreadId: typeof b.sourceThreadId === 'string' ? b.sourceThreadId : undefined,
                // The turn that dispatched it, so its result quotes what the user asked.
                sourceMessageId: typeof b.sourceMessageId === 'string' ? b.sourceMessageId : undefined,
            });
            res.json(run);
        } catch (err) {
            fail(res, err);
        }
    });

    // The main conversation adding to or changing a job it handed off (`alma personal send`).
    app.post('/api/personal/send', async (req, res) => {
        try {
            const b = req.body ?? {};
            const reasoningEffort = typeof b.reasoningEffort === 'string' ? b.reasoningEffort : typeof b.effort === 'string' ? b.effort : undefined;
            res.json(
                await need().send({
                    runId: typeof b.runId === 'string' ? b.runId : '',
                    text: typeof b.text === 'string' ? b.text : '',
                    reasoningEffort,
                    sourceThreadId: typeof b.sourceThreadId === 'string' ? b.sourceThreadId : undefined,
                    sourceMessageId: typeof b.sourceMessageId === 'string' ? b.sourceMessageId : undefined,
                })
            );
        } catch (err) {
            fail(res, err);
        }
    });

    // Stopping a job, or every running one (`alma personal stop`).
    app.post('/api/personal/stop', (req, res) => {
        try {
            const b = req.body ?? {};
            const all = b.all === true;
            const runId = typeof b.runId === 'string' ? b.runId : '';
            if (!all && !runId.trim()) {
                res.status(400).json({ error: 'runId or all is required' });
                return;
            }
            res.json(need().stop({ runId, all }));
        } catch (err) {
            fail(res, err);
        }
    });

    // A background run's own milestone (`alma personal progress`, from inside the run's thread).
    app.post('/api/personal/progress', (req, res) => {
        try {
            const b = req.body ?? {};
            const threadId = typeof b.threadId === 'string' ? b.threadId : '';
            if (!threadId) return res.status(400).json({ error: 'threadId is required (run this inside a background run)' });
            res.json(need().reportProgress(threadId, typeof b.text === 'string' ? b.text : ''));
        } catch (err) {
            fail(res, err);
        }
    });

    app.post('/api/personal/inbound', async (req, res) => {
        try {
            const b = req.body ?? {};
            const str = (v: unknown) => (typeof v === 'string' && v.trim() ? v.trim() : undefined);
            const out = await need().inbound({
                source: str(b.source) ?? 'external',
                from: str(b.from),
                subject: str(b.subject),
                text: typeof b.text === 'string' ? b.text : '',
                url: str(b.url),
                threadKey: str(b.threadKey),
            });
            res.json(out);
        } catch (err) {
            fail(res, err);
        }
    });
}
