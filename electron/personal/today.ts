/**
 * GET /api/personal/today: one day's (or a few days') output of everything
 * that ran on the user's behalf — routines, dispatched jobs, routed
 * messages, herdr follow-ups — one row per run, not per message, so a phone
 * reads "what happened today" in one request instead of scrolling the main
 * conversation back for hundreds of screens.
 *
 *   - attention: what waits for the user (a pending approval, a failed or
 *     waiting run, a followed herdr chat that needs input);
 *   - items: what came of the runs that had something to say;
 *   - quiet: the runs that ended with nothing to report (HEARTBEAT_OK,
 *     "(no output)", skipped), folded away by the clients.
 *
 * Mirrored by server-go/internal/personal/today.go (the server in front).
 */

import { isQuietRunReply } from '../services/heartbeatReply';
import { CATEGORY_LABELS, clip } from './policy';
import type { Approval, BackgroundRun } from './personalAgent';

export interface TodayRange {
    from: Date;
    to: Date;
    now: Date;
}

export interface TodayFile {
    path: string;
    title?: string;
    description?: string;
}

export interface TodayRow {
    id: string;
    kind: string;
    title: string;
    status: string;
    summary: string;
    at: string;
    startedAt?: string;
    messageId?: string;
    threadId?: string;
    runThreadId?: string;
    runId?: string;
    jobId?: string;
    approvalId?: string;
    herdrPaneId?: string;
    herdrWorkspaceId?: string;
    /** A failed run: quota | rateLimit | auth | network | overloaded, absent when it can't tell. */
    failure?: string;
    retries?: number;
    files?: TodayFile[];
}

export interface TodayResult {
    attention: TodayRow[];
    items: TodayRow[];
    quiet: TodayRow[];
    running: number;
}

/** A message of the main conversation, as the rows need it. */
export interface TodayMessage {
    id: string;
    role: string;
    at: string;
    text: boolean;
    files: unknown[];
}

export const isLive = (rg: TodayRange) => rg.now >= rg.from && rg.now < rg.to;

/** ?date=YYYY-MM-DD&days=N&tz=<minutes east of UTC>: days whole days ending with date. */
export function parseTodayRange(date: string | undefined, days: number, tz: number | undefined, now = new Date()): TodayRange | null {
    const n = Math.min(31, Math.max(1, Math.floor(days) || 1));
    // Work in the client's wall clock: shift by its offset, read UTC fields.
    const offset = tz ?? -now.getTimezoneOffset();
    const shift = offset * 60_000;
    let y: number, m: number, d: number;
    if (date) {
        const p = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date);
        if (!p) return null;
        [y, m, d] = [Number(p[1]), Number(p[2]) - 1, Number(p[3])];
    } else {
        const local = new Date(now.getTime() + shift);
        [y, m, d] = [local.getUTCFullYear(), local.getUTCMonth(), local.getUTCDate()];
    }
    const from = new Date(Date.UTC(y, m, d - n + 1) - shift);
    const to = new Date(Date.UTC(y, m, d + 1) - shift);
    return { from, to, now };
}

const MD_LINK = /!?\[([^\]]*)\]\([^)]*\)/g;
const MD_LEAD = /^(?:#{1,6}\s+|>\s*|[-*+•]\s+|\d+[.)]\s+|\[[ xX]\]\s+)+/;
const MD_EMPHASIS = /\*\*|__|`/g;
const MD_RULE = /^(?:-{3,}|\*{3,}|_{3,}|```.*)$/;
const MD_TABLE_SPLIT = /^\|?[\s:|-]+\|?$/;

/**
 * A row's summary: the first line with words in it, its markdown taken off
 * (headings, quotes, bullets, emphasis, link targets), clipped at the end —
 * never in the middle.
 */
export function firstLine(text: string | undefined | null, max = 200, skip = ''): string {
    const l = summaryLines(text, skip, 1)[0];
    return l ? clip(l, max) : '';
}

/** text's lines with words in them, their markdown taken off, past any that only repeat skip; at most n. */
function summaryLines(text: string | undefined | null, skip: string, n: number): string[] {
    const out: string[] = [];
    for (const line of (text ?? '').replace(/\r/g, '').split('\n')) {
        let l = line.trim();
        if (!l || MD_RULE.test(l) || MD_TABLE_SPLIT.test(l)) continue;
        l = l.replace(MD_LEAD, '').replace(MD_LINK, '$1').replace(MD_EMPHASIS, '');
        l = l
            .replace(/\s+/g, ' ')
            .trim()
            .replace(/^\|+|\|+$/g, '')
            .trim();
        // A report that opens with its routine's name as a heading says something after it.
        if (!l || (skip && l.toLowerCase() === skip.toLowerCase())) continue;
        out.push(l);
        if (out.length === n) break;
    }
    return out;
}

// A Today row's line reads as one written sentence, not a slice of whatever
// the run said first: a lead-in gives way to the first thing it introduces,
// a spoken opener ("有条新的：", "Heads up:") goes, a correction said on the
// fly ("昨天...不对，今天") keeps only the corrected words, and a trailing
// "..." or colon is taken off. Mirrored by server-go/internal/personal/today_gist.go.
const GIST_LEAD_IN = /[:：]$/;
const GIST_FILLER =
    /^(?:有(?:一)?[条个件]?新的?(?:消息|邮件|动态|情况)?|新消息|好的|嗯+|收到|简单(?:说|讲)|总结(?:一下)?|汇报(?:一下)?|先说结论|结论|heads[ -]up|quick update|update|fyi|note|ok(?:ay)?|sure|alright)[ \t]*[:：,，][ \t]*/i;
const GIST_CORRECTION = /[^ \t，,。.、；;：:（(]{0,8}(?:\.{2,}|…+|——?|[，,])[ \t]*(?:不对|哦不|噢不|更正一下|更正|no wait|i mean)[ \t]*[，,、:：]?[ \t]*/gi;

/** A run's report as one clean line, clipped at the end. */
export function gist(text: string | undefined | null, skip = '', max = 200): string {
    const lines = summaryLines(text, skip, 2);
    if (!lines.length) return '';
    const l = GIST_LEAD_IN.test(lines[0]) && lines.length > 1 ? lines[1] : lines[0];
    return clip(tidyGist(l), max);
}

function tidyGist(l: string): string {
    for (let i = 0; i < 2; i++) {
        const rest = l.replace(GIST_FILLER, '');
        if (rest === l || !rest.trim()) break;
        l = rest;
    }
    l = l
        .replace(GIST_CORRECTION, '')
        .replace(/\.{3,}/g, '…')
        .replace(/[ \t]{2,}/g, ' ')
        .replace(/[\s…:：,，;；、]+$/, '')
        .trim();
    return l.replace(/ ，/g, '，').replace(/ 。/g, '。');
}

const FAIL_RETRIES = /^\[Failed after (\d+) retries\][ \t]*/;
const FAIL_ATTEMPTS = /(?:AI_RetryError:[ \t]*)?Failed after (\d+) attempts(?: with non-retryable error)?[.:]?[ \t]*(?:Last error:[ \t]*)?/i;
const FAIL_ERR_NAME = /^(?:AI_[A-Za-z]+|[A-Z][A-Za-z]*Error):[ \t]*/;
const FAIL_KINDS: [string, RegExp][] = [
    ['quota', /quota|insufficient[_ ]|billing|credit balance|exceeded your current/i],
    ['rateLimit', /\b429\b|rate.?limit|too many requests|throttl/i],
    ['auth', /\b40[13]\b|unauthori[sz]ed|forbidden|authenticat|invalid.{0,12}(?:api.?key|token)|(?:api.?key|token).{0,12}(?:invalid|expired)/i],
    ['network', /timed? ?out|ETIMEDOUT|ECONNRESET|ECONNREFUSED|ENOTFOUND|EAI_AGAIN|fetch failed|network|socket hang up|getaddrinfo/i],
    ['overloaded', /overloaded|\b50[0234]\b|server.?error|service unavailable|bad gateway|capacity|busy/i],
];

/**
 * A failed run's error read: what kind of failure it was ('' when it can't
 * tell), how often it was retried, and its own words without the retry
 * wrappers — the client says it in the reader's language.
 */
export function readFailure(e: string | undefined | null): { kind: string; retries: number; reason: string } {
    let l = firstLine(e, 1000);
    const first = l;
    let retries = 0;
    let m = FAIL_RETRIES.exec(l);
    if (m) {
        retries = Number(m[1]);
        l = l.slice(m[0].length);
    }
    m = FAIL_ATTEMPTS.exec(l);
    if (m) {
        if (!retries) retries = Number(m[1]);
        l = l.slice(m.index + m[0].length);
    }
    for (;;) {
        const rest = l.replace(FAIL_ERR_NAME, '');
        if (rest === l) break;
        l = rest;
    }
    const kind = FAIL_KINDS.find(([, re]) => re.test(first))?.[0] ?? '';
    return { kind, retries, reason: l.trim() };
}

function inRange(iso: string | undefined, rg: TodayRange): boolean {
    const t = iso ? Date.parse(iso) : NaN;
    return Number.isFinite(t) && t >= rg.from.getTime() && t < rg.to.getTime();
}

const newest = (a: TodayRow, b: TodayRow) => (Date.parse(b.at) || 0) - (Date.parse(a.at) || 0);

/** Whether a run ended because the user stopped it (POST /api/personal/stop or a pre-fix generation_stopped event). */
export function isStoppedRun(r: BackgroundRun): boolean {
    if (r.stopped === true) return true;
    return r.status === 'failed' && r.error === 'Stopped' && r.reportStatus === 'skipped' && r.reportSkipReason === 'suppressed';
}

/**
 * What a deleted non-main thread means for a run: keep when its thread is
 * absent/main/present, detach when a finished run already delivered its report
 * to the main conversation, or drop.
 */
export function orphanAction(r: BackgroundRun, mainId: string, threadExists?: (id: string) => boolean): 'keep' | 'detach' | 'drop' {
    if (!threadExists) return 'keep';
    const tid = r.threadId;
    if (!tid || tid === mainId || threadExists(tid)) return 'keep';
    if (r.status === 'done' && r.reportMessageId) return 'detach';
    return 'drop';
}

/**
 * Removes pending approvals whose non-main thread, or whose referenced run's
 * non-main thread (across all kinds), no longer exists.
 */
export function filterPendingApprovals(allRuns: BackgroundRun[], approvals: Approval[], mainId: string, threadExists?: (id: string) => boolean): Approval[] {
    if (!approvals.length || !threadExists) return approvals;
    const runIds = new Set<string>();
    for (const a of approvals) if (a.runId) runIds.add(a.runId);
    const byId = new Map<string, BackgroundRun>();
    if (runIds.size > 0) {
        for (const r of allRuns) if (runIds.has(r.id)) byId.set(r.id, r);
    }
    return approvals.filter(a => {
        if (a.threadId && a.threadId !== mainId && !threadExists(a.threadId)) return false;
        if (a.runId) {
            const r = byId.get(a.runId);
            if (r && orphanAction(r, mainId, threadExists) === 'drop') return false;
        }
        return true;
    });
}

/**
 * Walks allRuns newest-first, applies match before checking thread existence,
 * detaches threadId from completed reported runs whose work thread was deleted,
 * drops other orphaned runs, and stops once limit live runs are collected
 * (when limit > 0).
 */
export function selectLiveRuns(
    allRuns: BackgroundRun[],
    mainId: string,
    threadExists: ((id: string) => boolean) | undefined,
    limit: number,
    match?: (r: BackgroundRun) => boolean
): BackgroundRun[] {
    const out: BackgroundRun[] = [];
    for (let i = allRuns.length - 1; i >= 0; i--) {
        if (limit > 0 && out.length >= limit) break;
        const r = allRuns[i];
        if (match && !match(r)) continue;
        if (threadExists) {
            const action = orphanAction(r, mainId, threadExists);
            if (action === 'drop') continue;
            if (action === 'detach') {
                const copy = { ...r };
                delete copy.threadId;
                out.push(copy);
                continue;
            }
        }
        out.push(r);
    }
    return out;
}

/**
 * Removes runs and pending approvals whose linked non-main thread no longer
 * exists, and detaches threadId from completed runs that already reported to
 * the main conversation, preserving run order.
 */
export function filterOrphanedRuns(
    runs: BackgroundRun[],
    approvals: Approval[],
    mainId: string,
    threadExists?: (id: string) => boolean
): { runs: BackgroundRun[]; approvals: Approval[] } {
    if (!threadExists) return { runs, approvals };
    const keptApprovals = filterPendingApprovals(runs, approvals, mainId, threadExists);
    const keptRuns = selectLiveRuns(runs, mainId, threadExists, 0).reverse();
    return { runs: keptRuns, approvals: keptApprovals };
}

/** Runs and approvals sorted into the window's rows. */
export function buildToday(runs: BackgroundRun[], approvals: Approval[], rg: TodayRange): TodayResult {
    const res: TodayResult = { attention: [], items: [], quiet: [], running: 0 };
    const live = isLive(rg);
    const titles = new Map(runs.map(r => [r.id, r.title]));
    const waitingOn = new Set<string>();
    if (live) {
        for (const ap of approvals) {
            if (ap.status !== 'pending') continue;
            if (ap.runId) waitingOn.add(ap.runId);
            res.attention.push(
                strip({
                    id: `approval:${ap.id}`,
                    kind: 'approval',
                    title: (ap.runId && titles.get(ap.runId)) || CATEGORY_LABELS[ap.category] || String(ap.category),
                    status: 'pending',
                    summary: firstLine(ap.summary || ap.action),
                    at: ap.createdAt,
                    approvalId: ap.id,
                    messageId: ap.messageId,
                    runId: ap.runId,
                    runThreadId: ap.threadId,
                })
            );
        }
    }
    for (const r of runs) {
        if (r.status === 'running') {
            if (live) res.running++;
            continue;
        }
        const at = r.completedAt || r.startedAt;
        if (!inRange(at, rg)) continue;
        const row: TodayRow = strip({
            id: r.id,
            kind: r.kind,
            title: r.title,
            status: r.status,
            summary: '',
            at,
            startedAt: r.startedAt,
            messageId: r.reportMessageId,
            runThreadId: r.threadId,
            jobId: r.jobId,
            herdrPaneId: r.herdr?.paneId,
            herdrWorkspaceId: r.herdr?.workspaceId,
        });
        if (isStoppedRun(r)) {
            row.status = 'stopped';
            row.summary = gist(r.summary, r.title);
            res.quiet.push(row);
        } else if (r.status === 'failed') {
            // The error in the reader's words is the client's to say:
            // failure and retries say what it was, summary keeps its own.
            const f = readFailure(r.error || r.summary);
            if (f.kind) row.failure = f.kind;
            if (f.retries) row.retries = f.retries;
            row.summary = firstLine(f.reason, 200, r.title);
            res.attention.push(row);
        } else if (r.status === 'waiting') {
            if (waitingOn.has(r.id)) continue; // its approval is the row
            row.summary = gist(r.milestone || r.lastStep, r.title);
            res.attention.push(row);
        } else if (r.status === 'skipped' || isQuietRunReply(r.summary) || r.inbound?.action === 'ignore') {
            row.summary = gist(r.summary, r.title);
            res.quiet.push(row);
        } else {
            row.summary = gist(r.summary, r.title);
            res.items.push(row);
        }
    }
    res.attention.sort(newest);
    res.items.sort(newest);
    res.quiet.sort(newest);
    return res;
}

/** The followed herdr chats that wait for the user's input, as attention rows. */
export function blockedHerdrRows(chats: { paneId: string; status: string; [k: string]: unknown }[]): TodayRow[] {
    const s = (v: unknown) => (typeof v === 'string' ? v : '');
    return chats
        .filter(c => c.status === 'blocked')
        .map(c =>
            strip({
                id: `herdr:${c.paneId}`,
                kind: 'herdr',
                title: s(c.workspace) ? `herdr · ${s(c.workspace)}` : 'herdr',
                status: 'blocked',
                summary: firstLine(s(c.title) || s(c.task)),
                at: s(c.activeAt) || s(c.startedAt),
                herdrPaneId: c.paneId,
                herdrWorkspaceId: s(c.workspaceId),
            })
        );
}

/**
 * Point the rows at the main conversation: a routine that spoke there itself
 * gets the message it said, and every row gets the files that came with its
 * message (its endResources and those of the file-only assistant messages
 * right after it).
 */
export function enrichToday(msgs: TodayMessage[], mainId: string, res: TodayResult): void {
    if (!mainId || !msgs.length) return;
    const index = new Map(msgs.map((m, i) => [m.id, i]));
    for (const row of [...res.attention, ...res.items, ...res.quiet]) {
        let id = row.messageId;
        if (!id && row.runThreadId === mainId && row.kind === 'routine') {
            id = spokeIn(msgs, row.startedAt, row.at);
            if (id) row.messageId = id;
        }
        const i = id ? index.get(id) : undefined;
        if (i === undefined) continue;
        row.threadId = mainId;
        const files: unknown[] = [...msgs[i].files];
        for (let j = i + 1; j < msgs.length && msgs[j].role === 'assistant' && !msgs[j].text && msgs[j].files.length; j++) files.push(...msgs[j].files);
        const out = todayFiles(files);
        if (out.length) row.files = out;
    }
}

function spokeIn(msgs: TodayMessage[], start: string | undefined, end: string): string | undefined {
    const s = start ? Date.parse(start) : NaN;
    const e = Date.parse(end);
    if (!Number.isFinite(s) || !Number.isFinite(e)) return undefined;
    const lo = new Date(s - 1000).toISOString();
    const hi = new Date(e + 15_000).toISOString();
    let id: string | undefined;
    for (const m of msgs) if (m.role === 'assistant' && m.text && m.at >= lo && m.at <= hi) id = m.id;
    return id;
}

function todayFiles(files: unknown[]): TodayFile[] {
    const out: TodayFile[] = [];
    const seen = new Set<string>();
    for (const f of files) {
        const o = (f && typeof f === 'object' ? f : {}) as Record<string, unknown>;
        const p = typeof o.path === 'string' ? o.path : '';
        if (!p || seen.has(p)) continue;
        seen.add(p);
        out.push(strip({ path: p, title: o.title as string | undefined, description: o.description as string | undefined }));
        if (out.length === 6) break;
    }
    return out;
}

/** A row read from chat_messages (message and metadata as stored, parsed or not). */
export function todayMessageOf(row: { id: string; message: unknown; metadata: unknown; createdAt: string }): TodayMessage {
    const parse = (v: unknown): Record<string, unknown> | null => {
        if (typeof v === 'string') {
            try {
                v = JSON.parse(v);
            } catch {
                return null;
            }
        }
        return v && typeof v === 'object' ? (v as Record<string, unknown>) : null;
    };
    const msg = parse(row.message);
    const meta = parse(row.metadata);
    const parts: unknown[] = Array.isArray(msg?.parts) ? msg.parts : [];
    return {
        id: row.id,
        role: typeof msg?.role === 'string' ? msg.role : '',
        at: row.createdAt,
        text: parts.some(part => {
            const p = part !== null && typeof part === 'object' ? (part as Record<string, unknown>) : undefined;
            return p?.type === 'text' && typeof p.text === 'string' && p.text.trim();
        }),
        files: Array.isArray(meta?.endResources) ? meta.endResources : [],
    };
}

/** Drops the undefined and empty-string fields (Go's setStr). */
function strip<T extends object>(o: T): T {
    for (const k of Object.keys(o) as (keyof T)[]) if (o[k] === undefined || o[k] === '') delete o[k];
    return o;
}
