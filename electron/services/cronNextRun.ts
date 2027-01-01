import { Cron } from 'croner';
import { readLiveIntervalPhase, type LiveIntervalPhase } from './liveIntervalPhases';

interface NextRunJob {
    id: string;
    enabled: boolean;
    scheduleType: string;
    schedule: unknown;
    payload?: { timezone?: unknown };
}

export function scheduleString(type: string, schedule: unknown): string {
    if (typeof schedule === 'string') return schedule;
    // Older jobs could store a single cron pattern in an array.
    if (type === 'cron' && Array.isArray(schedule)) {
        return schedule.length === 1 && typeof schedule[0] === 'string' ? schedule[0] : '';
    }
    const s = schedule as Record<string, unknown> | null;
    const v = type === 'at' ? (s?.at ?? s?.every ?? s?.cron) : s?.[type];
    return typeof v === 'string' ? v : '';
}

/**
 * When a job runs next, as an ISO time, or null when it won't (paused, a
 * one-shot already due, an interval whose live phase isn't known yet).
 * Read-only: a cron pattern is parsed paused, never armed.
 */
export function cronNextRunAt(
    job: NextRunJob,
    now = Date.now(),
    readPhase: (id: string) => LiveIntervalPhase | null = readLiveIntervalPhase
): string | null {
    if (!job.enabled) return null;
    const schedule = scheduleString(job.scheduleType, job.schedule);
    try {
        switch (job.scheduleType) {
            case 'at': {
                const t = Date.parse(schedule);
                return Number.isFinite(t) && t > now ? new Date(t).toISOString() : null;
            }
            case 'cron': {
                const tz = typeof job.payload?.timezone === 'string' ? job.payload.timezone : undefined;
                const cron = new Cron(schedule, { paused: true, ...(tz ? { timezone: tz } : {}) });
                try {
                    return cron.nextRun(new Date(now))?.toISOString() ?? null;
                } finally {
                    cron.stop();
                }
            }
            case 'every': {
                const phase = readPhase(job.id);
                if (!phase || phase.schedule !== schedule || !(phase.intervalMs > 0)) return null;
                let t = phase.nextTickAt;
                if (t < now) t += Math.ceil((now - t) / phase.intervalMs) * phase.intervalMs;
                return new Date(t).toISOString();
            }
        }
    } catch {
        /* a bad pattern has no next run */
    }
    return null;
}
