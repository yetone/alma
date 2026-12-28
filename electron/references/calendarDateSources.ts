import { app } from '../headless/electron-shim';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { access, mkdtemp, readFile, rm, stat } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { z } from 'zod';
import type { DateReferenceRange } from '../../shared/lib/references/dateRange';
import { calendarRangeArguments } from './scheduledDateSources';

const run = promisify(execFile);
const eventsSchema = z.object({
    status: z.literal('ok'),
    hasMore: z.boolean().optional(),
    events: z.array(
        z.object({
            title: z.string(),
            startDate: z.string().datetime({ offset: true }),
            endDate: z.string().datetime({ offset: true }),
            startDay: z.string().optional(),
            endDay: z.string().optional(),
            calendar: z.string().optional(),
            notes: z.string().optional(),
            recurrent: z.boolean().optional(),
            isAllDay: z.boolean(),
            identifier: z.string().optional(),
        })
    ),
});

/** Invoked only by an explicit read action, never from @ searches/automatic card resolution. */
export async function readCalendarDateSources(range: DateReferenceRange) {
    const duration = Date.parse(range.endAt) - Date.parse(range.startAt);
    if (!Number.isFinite(duration) || duration <= 0 || duration > 366 * 86400000) throw new Error('Read valid calendar ranges of at most one year at a time');
    if (process.platform !== 'darwin')
        return { status: 'unsupported', events: [], error: 'Connect a calendar plugin on this host; native Calendar is macOS-only.' };
    const helper = app.isPackaged ? path.join(process.resourcesPath ?? '', 'CalTool.app') : path.join(app.getAppPath(), 'caltool', 'CalTool.app');
    await access(helper);
    const dir = await mkdtemp(path.join(tmpdir(), 'alma-date-calendar-'));
    try {
        const stdout = path.join(dir, 'stdout');
        const stderr = path.join(dir, 'stderr');
        // A concurrently running CalTool must not consume/ignore this invocation's
        // arguments. Each explicit read owns its process and output files.
        let launchFailed = false;
        try {
            await run('/usr/bin/open', ['-n', '-W', helper, '--stdout', stdout, '--stderr', stderr, '--args', ...calendarRangeArguments(range)], {
                timeout: 20000,
                maxBuffer: 1024 * 1024,
            });
        } catch {
            // Non-zero helper exits may still contain an actionable JSON
            // permission error. Do not replace it with a generic open error.
            launchFailed = true;
        }
        let outputSize: number;
        try {
            outputSize = (await stat(stdout)).size;
        } catch {
            throw new Error('Calendar helper did not return a result. Check Calendar permissions and retry; no results were read.');
        }
        if (outputSize === 0) throw new Error('Calendar helper did not return a result. Check Calendar permissions and retry; no results were read.');
        if (outputSize > 2 * 1024 * 1024) throw new Error('Calendar result is too large; narrow the date range');
        const output = JSON.parse(await readFile(stdout, 'utf8'));
        if (output.status !== 'ok') throw new Error(typeof output.error === 'string' ? output.error : 'Calendar access failed');
        if (launchFailed) throw new Error('Calendar helper exited unsuccessfully; results are not confirmed. Retry the read.');
        const parsed = eventsSchema.parse(output);
        const events = parsed.events.filter(
            event => Date.parse(event.startDate) < Date.parse(range.endAt) && Date.parse(event.endDate) > Date.parse(range.startAt)
        );
        return { status: 'ok', events, hasMore: parsed.hasMore || false, range, coverage: 'host-eventkit-calendars', schedulingAuthorized: false };
    } finally {
        await rm(dir, { recursive: true, force: true });
    }
}
