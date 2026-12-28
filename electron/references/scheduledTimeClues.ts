import type { DateReferenceRange } from '../../shared/lib/references/dateRange';
import { formatReferenceUri } from '../../shared/lib/references/core';
import { scheduledDateSources, type ScheduledDateJob } from './scheduledDateSources';

export interface ScheduledTimeClue {
    /** Stable per job — a one-shot has exactly one due time. */
    id: string;
    jobId: string;
    uri: string;
    name: string;
    dueAt: string;
    /** Local calendar day and clock of the due time, in the range's timezone. */
    date: string;
    endDate: null;
    time: string;
    /** The one-shot already fired (consumed, kept disabled with its run receipts). */
    fired: boolean;
    threadId: string | null;
    threadTitle: string | null;
    threadUri: string | null;
}

export interface ScheduledTimeClueThread {
    title: string;
    isIncognito?: boolean | null;
}

const clockParts = (timeZone: string) =>
    new Intl.DateTimeFormat('en-CA', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

/**
 * One-shot jobs due inside the range, for the time clues dialog. Recurring
 * jobs stay out: a daily 9:00 check is a rule, not something that happens
 * on a day. Read from the live job list on every call, so an edited due time
 * moves the row and a cancelled or removed job drops it — nothing to
 * invalidate. The conversation link is the one the job was created from
 * (`sourceThreadId`, stamped by `alma cron add`), else the main-mode target.
 */
export function scheduledTimeClues(
    jobs: ScheduledDateJob[],
    range: DateReferenceRange,
    lookupThread: (id: string) => ScheduledTimeClueThread | undefined
): ScheduledTimeClue[] {
    const byId = new Map(jobs.map(job => [job.id, job]));
    const format = clockParts(range.timeZone);
    const { occurrences } = scheduledDateSources(
        jobs.filter(job => job.scheduleType === 'at'),
        range
    );
    const clues: ScheduledTimeClue[] = [];
    for (const due of occurrences) {
        if (due.recurring) continue;
        const job = byId.get(due.id);
        if (!job) continue;
        const source = job.payload?.sourceThreadId;
        const threadId = typeof source === 'string' && source ? source : due.threadId;
        const thread = threadId ? lookupThread(threadId) : undefined;
        const linked = thread && !thread.isIncognito ? threadId : null;
        const fields = Object.fromEntries(format.formatToParts(new Date(due.dueAt)).map(p => [p.type, p.value]));
        clues.push({
            id: `cron:${job.id}`,
            jobId: job.id,
            uri: formatReferenceUri('cron', job.id),
            name: job.name,
            dueAt: due.dueAt,
            date: `${fields.year}-${fields.month}-${fields.day}`,
            endDate: null,
            time: `${fields.hour}:${fields.minute}`,
            fired: Boolean(due.previouslyRun),
            threadId: linked,
            threadTitle: linked ? thread!.title : null,
            threadUri: linked ? formatReferenceUri('thread', linked) : null,
        });
    }
    return clues;
}
