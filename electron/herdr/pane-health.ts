/**
 * Pane health detection for abnormal coding-agent states in Herdr panes
 * (Discord: Taichi94; mirrors server-go/internal/herdr/pane_health.go):
 *
 *  1. Usage limit reached — provider/plan quota exhausted (Codex, Claude Code,
 *     pi, omp, etc.) so the pane is NOT reported as "done".
 *  2. Disconnected / exited agent — the agent exited to a bare shell after
 *     printing a reconnect/resume command (Codex "Disconnected from this task.
 *     To reconnect, run: codex resume <id>" above "PS ...>", Claude
 *     "claude --resume <id>", etc.) so the pane is NOT reported as "idle".
 */
import { claudeComposer, codexBox, codexComposer, piComposer, pickerOpen, waitsOnPerson } from './core-status';
import { inputBoxShows } from '../../shared/lib/herdr/prompt';
import { looksLikeShellPrompt, permissionPrompt } from './prompt';

export type UsageLimitWindowKind = '5h' | 'session' | 'daily' | 'weekly' | 'monthly';

export interface UsageLimitInfo {
    message: string;
    reset_text?: string;
    reset_at?: number;
    window_kind?: UsageLimitWindowKind;
}

export interface DisconnectedInfo {
    agent: string;
    session_id?: string;
    command?: string;
    reason?: string;
}

// eslint-disable-next-line no-control-regex
const ANSI_RE = /\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])/g;

const USAGE_LIMIT_STRONG =
    /(?:^|[\s■⚠✕✗•·│:(])(?:you['’]ve hit your (?:(?:monthly|weekly|daily|\d+-hour|session)\s+)?(?:usage\s+)?limit\b|you have hit your (?:(?:monthly|weekly|daily|\d+-hour|session)\s+)?(?:usage\s+)?limit\b|(?:claude\s+|codex\s+)?(?:\d+-hour\s+)?usage limit reached\b|\d+-hour limit reached\b|(?:monthly|weekly|daily) limit reached\b|usage_limit_reached\b|out of (?:its|your) allowance\b)/i;
const USAGE_LIMIT_ERROR =
    /(?:usage_limit_reached|rate_limit_exceeded|rate_limit_error|usage limit reached|hit your (?:(?:monthly|weekly|daily|\d+-hour|session)\s+)?(?:usage\s+)?limit|(?:monthly|weekly|daily) limit reached|out of (?:its|your) allowance|quota exceeded|insufficient_quota|too many requests|429\b.*(?:rate|limit|quota|rejected|too many|allowance))/i;
const SCREEN_LIMIT_MARK =
    /^(?:[■⚠✕✗!]\s*|(?:api\s+)?error:\s*)(?:.*(?:rate limit|usage limit|quota exceeded|too many requests|out of (?:its|your) allowance|429\b|hit your (?:(?:monthly|weekly|daily|\d+-hour|session)\s+)?(?:usage\s+)?limit).*)/i;
const BILLING_QUOTA =
    /(?:insufficient[_\s]quota|out of credits|credit balance is too low|insufficient (?:balance|credits?)|billing hard limit|check your (?:plan and )?billing)/i;

const WINDOW_MONTHLY = /\b(?:monthly|30[- ]?days?\s+(?:usage\s+|rate\s+)?(?:limit|quota|allowance|window)|per[- ]?month)\b/i;
const WINDOW_WEEKLY = /\b(?:weekly|7[- ]?days?\s+(?:usage\s+|rate\s+)?(?:limit|quota|allowance|window)|per[- ]?week)\b/i;
const WINDOW_DAILY = /\b(?:daily|24[- ]?(?:hours?|hrs?)\s+(?:usage\s+|rate\s+)?(?:limit|quota|allowance|window)|per[- ]?day)\b/i;
const WINDOW_5H = /\b(?:5[- ]?(?:hours?|hrs?)|5h\s+(?:usage\s+|rate\s+)?(?:limit|quota|allowance|window))\b/i;
const WINDOW_SESSION = /\b(?:session\s+(?:usage\s+|rate\s+)?(?:limit|quota|allowance|window)|\d+[- ]?(?:hours?|hrs?)\s+(?:usage\s+|rate\s+)?(?:limit|quota|allowance|window))\b/i;

const RETRY_AFTER_HTTP = /\bretry[-_\s]?after\s*[:=]\s*([A-Z][a-z]{2},\s+\d{1,2}\s+[A-Z][a-z]{2}\s+\d{4}\s+\d{2}:\d{2}:\d{2}\s+GMT)/gi;
const RETRY_AFTER_DUR = /\bretry[-_\s]?after\s*[:=]\s*(\d+(?:\.\d+)?)\s*(ms|s|sec|secs|seconds?|m|min|mins|minutes?|h|hr|hrs|hours?|d|days?)?\b/gi;
const JSON_RESETS_AT = /"resets_?at"\s*:\s*(\d{9,13})\b/gi;
const JSON_RESETS_AT_ISO = /"resets_?at"\s*:\s*"([^"]+)"/gi;
const JSON_RESETS_IN_SEC = /"(?:resets_in_seconds|retry_after_seconds)"\s*:\s*(\d+(?:\.\d+)?)\b/gi;
const RESET_IN =
    /\b(?:try again|resets?)\s+in\s+(?:(\d+)\s*(?:days?|d)\b(?:\s*(?:,\s*and\b|,|\band\b)\s*|\s+)?)?(?:(\d+)\s*(?:hours?|hrs?|h)\b(?:\s*(?:,\s*and\b|,|\band\b)\s*|\s+)?)?(?:(\d+)\s*(?:minutes?|mins?|m)\b(?:\s*(?:,\s*and\b|,|\band\b)\s*|\s+)?)?(?:(\d+)\s*(?:seconds?|secs?|s)\b)?/gi;
const RESET_AT =
    /\b(?:try again\s+(?:at|on|before|after)|not asked again\s+(?:before|until|after|at)|available again\s+(?:at|on|after|before)|resets?(?:\s+(?:at|on))?)\s+(\d{4}-\d{2}-\d{2}[T ]\d{1,2}:\d{2}(?::\d{2})?(?:\.\d+)?(?:[+-]\d{2}:?\d{2})?|[A-Za-z]{3,9}\s+\d{1,2}(?:st|nd|rd|th)?(?:,\s*\d{4})?(?:,?\s+at)?,?\s+(?:\d{1,2}:\d{2}(?:\s*(?:am|pm))?|\d{1,2}\s*(?:am|pm))|\d{1,2}(?::\d{2})?\s*(?:am|pm)|\d{1,2}:\d{2})(?:\s*(?:\(([^)]+)\)|((?:UTC|GMT)(?:[+-]\d{1,2}(?::?\d{2})?)?|Z)\b))?/gi;
const FIXED_ZONE = /^(?:UTC|GMT)(?:\s*([+-])\s*(\d{1,2})(?::?(\d{2}))?)?$/i;
const MODEL_SWITCH_ROW = /^(?:(?:default\s+|session-only\s+)?model:\s+\S|model\s+changed\s+to\b|set\s+model\s+to\b)/i;
const WIN_SHELL_PROMPT = /^(?:PS\s+[A-Za-z]:\\[^>]*>|PS\s+[^>]*>|[A-Za-z]:\\[^>]*>)$/;
const STRICT_SHELL_END = /[%$#>❯➜λ»→]$/u;
const STRICT_SHELL_HEAD = /^[➜❯λ]\s/u;
const AGENT_FOOTER_NOTICE =
    /(?:\?\s*for shortcuts|shift\+tab\s+to\s+cycle|\besc(?:ape)?\s+to\s+cancel\b|\benter\s+to\s+(?:confirm|select|submit)\b|\bpress enter to confirm\b)/i;
const CODEX_BANNER = /^[\s│|╭╰>_]*(?:openai codex\b|(?:started )?new session\b)/i;
const CODEX_FULL_CONTEXT = /\b100%\s+(?:context\s+)?left\b/i;
const CODEX_TURN_ROW = /^(?:[•●⏺]\s|›\s+\S|Worked for\b)/;
export const CODEX_DISCONNECTED = /disconnected from this task\b[^\n]*/i;
const CODEX_RESUME_CMD = /\b(?:to reconnect,\s*run:|to continue this session,\s*run:?)\s*(codex(?:\.exe)?\s+resume\s+([A-Za-z0-9._-]+))/i;
const CLAUDE_RESUME_CMD = /\b(?:resume this session with:?|to continue,\s*run:?)\s*(claude(?:\.exe)?\s+(?:--resume|-r)\s+([A-Za-z0-9._-]+))/i;
const PI_RESUME_CMD = /\b((?:pi|omp)(?:\.exe)?\s+(?:--session|--resume)\s+([A-Za-z0-9._:/\\-]+))/i;
const DISCONNECTED_HINT = /(?:disconnected from this task|connection (?:closed|lost)|session disconnected|exited unexpectedly|to reconnect,\s*run:)/i;

const LIVE_PROMPT_ROW = /^[>❯›]\s*$/;
const SENT_PROMPT_ROW = /^[>❯›]\s+\S/;

function stripAnsi(s: string): string {
    return s.replace(ANSI_RE, '');
}

function isRule(s: string): boolean {
    return s.length >= 4 && /^[─━═\-_╭╮╰╯┌┐└┘│]+$/.test(s);
}

const SHORT_MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

function formatClock(ms: number): string {
    const d = new Date(ms);
    let h = d.getHours();
    const m = String(d.getMinutes()).padStart(2, '0');
    const ap = h >= 12 ? 'PM' : 'AM';
    h = h % 12 || 12;
    return `${h}:${m} ${ap}`;
}

function formatResetTarget(targetMs: number, nowMs: number): string {
    const t = new Date(targetMs);
    const n = new Date(nowMs);
    if (t.getFullYear() === n.getFullYear() && t.getMonth() === n.getMonth() && t.getDate() === n.getDate()) {
        return formatClock(targetMs);
    }
    return `${SHORT_MONTHS[t.getMonth()]} ${t.getDate()} ${formatClock(targetMs)}`;
}

const MONTHS: Record<string, number> = {
    jan: 1,
    january: 1,
    feb: 2,
    february: 2,
    mar: 3,
    march: 3,
    apr: 4,
    april: 4,
    may: 5,
    jun: 6,
    june: 6,
    jul: 7,
    july: 7,
    aug: 8,
    august: 8,
    sep: 9,
    sept: 9,
    september: 9,
    oct: 10,
    october: 10,
    nov: 11,
    november: 11,
    dec: 12,
    december: 12,
};

function parseFixedOffsetMinutes(tz: string): number | null {
    const trimmed = tz.trim();
    if (!trimmed) return null;
    if (/^z$/i.test(trimmed)) return 0;
    const m = FIXED_ZONE.exec(trimmed);
    if (!m) return null;
    if (!m[1]) return 0;
    const h = Number(m[2]);
    const min = m[3] ? Number(m[3]) : 0;
    const total = h * 60 + min;
    return m[1] === '-' ? -total : total;
}

function tzWallParts(epochMs: number, tz: string): { year: number; month: number; day: number; hour: number; minute: number; second: number } | null {
    const fixed = parseFixedOffsetMinutes(tz);
    if (fixed !== null) {
        const d = new Date(epochMs + fixed * 60_000);
        return {
            year: d.getUTCFullYear(),
            month: d.getUTCMonth() + 1,
            day: d.getUTCDate(),
            hour: d.getUTCHours(),
            minute: d.getUTCMinutes(),
            second: d.getUTCSeconds(),
        };
    }
    try {
        const parts = new Intl.DateTimeFormat('en-US', {
            timeZone: tz,
            year: 'numeric',
            month: '2-digit',
            day: '2-digit',
            hour: '2-digit',
            minute: '2-digit',
            second: '2-digit',
            hourCycle: 'h23',
        }).formatToParts(new Date(epochMs));
        const get = (t: string) => Number(parts.find(p => p.type === t)?.value ?? NaN);
        const year = get('year');
        const month = get('month');
        const day = get('day');
        const hour = get('hour');
        const minute = get('minute');
        const second = get('second');
        if ([year, month, day, hour, minute, second].some(n => !Number.isFinite(n))) return null;
        return { year, month, day, hour, minute, second };
    } catch {
        return null;
    }
}

function zonedWallToEpochMs(year: number, month: number, day: number, hour: number, minute: number, second: number, tz: string | undefined): number | null {
    if (!tz) {
        return new Date(year, month - 1, day, hour, minute, second, 0).getTime();
    }
    const fixed = parseFixedOffsetMinutes(tz);
    if (fixed !== null) {
        return Date.UTC(year, month - 1, day, hour, minute, second, 0) - fixed * 60_000;
    }
    let guess = Date.UTC(year, month - 1, day, hour, minute, second, 0);
    const want = guess;
    for (let i = 0; i < 2; i++) {
        const p = tzWallParts(guess, tz);
        if (!p) return null;
        const got = Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute, p.second, 0);
        const diff = want - got;
        if (diff === 0) break;
        guess += diff;
    }
    return guess;
}

const MONTH_DAY_PAST_WINDOW_MS = 45 * 24 * 3_600_000;
const MONTH_DAY_FUTURE_WINDOW_MS = 180 * 24 * 3_600_000;

export function normalizeWindowKind(raw: string | undefined | null): UsageLimitWindowKind | undefined {
    const k = (raw ?? '').trim().toLowerCase();
    if (!k) return undefined;
    if (k === '5h' || k === 'five_hour' || k === 'fivehour' || k === 'five-hour' || k === '5-hour') return '5h';
    if (k === 'session') return 'session';
    if (k === 'daily' || k === 'one_day' || k === 'oneday' || k === '1d' || k === '24h' || k === 'day') return 'daily';
    if (k === 'weekly' || k === 'seven_day' || k === 'sevenday' || k === '7d' || k === 'week') return 'weekly';
    if (k === 'monthly' || k === 'thirty_day' || k === 'thirtyday' || k === '30d' || k === 'month') return 'monthly';
    if (k.includes('monthly') || k.includes('thirty_day') || k.includes('30_day')) return 'monthly';
    if (k.includes('weekly') || k.includes('seven_day') || k.includes('7_day')) return 'weekly';
    if (k.includes('daily') || k.includes('one_day') || k.includes('24_hour')) return 'daily';
    if (k.includes('five_hour') || k.includes('5_hour')) return '5h';
    if (k.includes('session')) return 'session';
    return undefined;
}

function windowKindFromMinutes(mins: number): UsageLimitWindowKind | undefined {
    if (!Number.isFinite(mins) || mins <= 0) return undefined;
    if (mins >= 25 * 1440) return 'monthly';
    if (mins >= 5 * 1440) return 'weekly';
    if (mins >= 1440) return 'daily';
    if (mins >= 240 && mins <= 360) return '5h';
    return 'session';
}

function windowKindRank(kind: UsageLimitWindowKind | undefined): number {
    switch (kind) {
        case 'monthly':
            return 5;
        case 'weekly':
            return 4;
        case 'daily':
            return 3;
        case '5h':
            return 2;
        case 'session':
            return 1;
        default:
            return 0;
    }
}

export function parseUsageLimitWindowKind(text: string): UsageLimitWindowKind | undefined {
    if (!text) return undefined;
    if (WINDOW_MONTHLY.test(text)) return 'monthly';
    if (WINDOW_WEEKLY.test(text)) return 'weekly';
    if (WINDOW_DAILY.test(text)) return 'daily';
    if (WINDOW_5H.test(text)) return '5h';
    if (WINDOW_SESSION.test(text)) return 'session';
    return undefined;
}

export function resumeBackoffSchedule(windowKind?: UsageLimitWindowKind | string): number[] {
    switch (normalizeWindowKind(windowKind)) {
        case 'monthly':
            return [6 * 3_600_000, 12 * 3_600_000, 24 * 3_600_000];
        case 'weekly':
            return [2 * 3_600_000, 6 * 3_600_000, 12 * 3_600_000];
        case 'daily':
            return [30 * 60_000, 2 * 3_600_000, 6 * 3_600_000];
        default:
            return [5 * 60_000, 15 * 60_000, 45 * 60_000];
    }
}

function parseResetAtMatch(atM: RegExpMatchArray, nowMs: number): { resetText?: string; resetAt?: number } {
    const raw = atM[1].trim();
    const tz = (atM[2] ?? atM[3])?.trim();
    const validTz = tz && tzWallParts(nowMs, tz) ? tz : undefined;
    const resetText = validTz ? `${raw} (${tz})` : raw;
    const cleaned = raw
        .replace(/(\d+)(?:st|nd|rd|th)\b/gi, '$1')
        .replace(/,?\s+at\s+/gi, ' ')
        .replace(/\s+/g, ' ');
    const ref = validTz
        ? tzWallParts(nowMs, validTz)!
        : (() => {
              const d = new Date(nowMs);
              return { year: d.getFullYear(), month: d.getMonth() + 1, day: d.getDate(), hour: d.getHours(), minute: d.getMinutes(), second: d.getSeconds() };
          })();

    // RFC3339 with embedded numeric offset (e.g. "2026-12-19T15:00:00-08:00").
    if (/^\d{4}-\d{2}-\d{2}[T ]\d{1,2}:\d{2}(?::\d{2})?(?:\.\d+)?[+-]\d{2}:?\d{2}$/.test(cleaned)) {
        const ms = Date.parse(cleaned.replace(' ', 'T'));
        if (Number.isFinite(ms)) return { resetText, resetAt: ms };
    }

    // ISO-like date+time: "2026-12-16 11:30", "2026-12-16T11:30:00"
    const iso = /^(\d{4})-(\d{2})-(\d{2})[T ](\d{1,2}):(\d{2})(?::(\d{2}))?(?:\.\d+)?$/.exec(cleaned);
    if (iso) {
        const ms = zonedWallToEpochMs(Number(iso[1]), Number(iso[2]), Number(iso[3]), Number(iso[4]), Number(iso[5]), Number(iso[6] ?? 0), validTz);
        if (ms !== null && Number.isFinite(ms)) return { resetText, resetAt: ms };
    }

    // Month Day [, Year] [,] H[:MM] [AM|PM]
    const md = /^([A-Za-z]{3,9})\s+(\d{1,2})(?:,?\s+(\d{4}))?,?\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$/i.exec(cleaned);
    if (md && (md[5] || md[6])) {
        const month = MONTHS[md[1].toLowerCase()];
        const day = Number(md[2]);
        const hasYear = Boolean(md[3]);
        const year = hasYear ? Number(md[3]) : ref.year;
        let h = Number(md[4]);
        const min = md[5] ? Number(md[5]) : 0;
        const ap = md[6]?.toLowerCase();
        if (ap === 'pm' && h < 12) h += 12;
        if (ap === 'am' && h === 12) h = 0;
        if (month && day >= 1 && day <= 31 && h >= 0 && h <= 23 && min >= 0 && min <= 59) {
            let cand = zonedWallToEpochMs(year, month, day, h, min, 0, validTz);
            if (cand !== null && !hasYear) {
                if (cand < nowMs - MONTH_DAY_PAST_WINDOW_MS) {
                    cand = zonedWallToEpochMs(year + 1, month, day, h, min, 0, validTz);
                } else if (cand > nowMs + MONTH_DAY_FUTURE_WINDOW_MS) {
                    cand = zonedWallToEpochMs(year - 1, month, day, h, min, 0, validTz);
                }
            }
            if (cand !== null && Number.isFinite(cand)) return { resetText, resetAt: cand };
        }
    }

    // Clock-only: "3:06 PM", "11:30am", "5am", "15:06"
    const clock = /^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$/i.exec(cleaned);
    if (clock && (clock[2] || clock[3])) {
        let h = Number(clock[1]);
        const min = clock[2] ? Number(clock[2]) : 0;
        const ap = clock[3]?.toLowerCase();
        if (ap === 'pm' && h < 12) h += 12;
        if (ap === 'am' && h === 12) h = 0;
        if (h >= 0 && h <= 23 && min >= 0 && min <= 59) {
            let cand = zonedWallToEpochMs(ref.year, ref.month, ref.day, h, min, 0, validTz);
            if (cand !== null && cand <= nowMs - 120_000) {
                const nextDay = new Date(Date.UTC(ref.year, ref.month - 1, ref.day + 1));
                cand = zonedWallToEpochMs(nextDay.getUTCFullYear(), nextDay.getUTCMonth() + 1, nextDay.getUTCDate(), h, min, 0, validTz);
            }
            if (cand !== null && Number.isFinite(cand)) return { resetText, resetAt: cand };
        }
    }
    return { resetText };
}

export function parseResetTime(text: string, nowMs = Date.now()): { resetText?: string; resetAt?: number } {
    let bestText: string | undefined;
    let bestAt = 0;
    let fallbackText: string | undefined;
    const consider = (resetText: string | undefined, resetAt: number | undefined) => {
        if (resetAt && Number.isFinite(resetAt) && resetAt > 0) {
            if (resetAt > bestAt) {
                bestAt = resetAt;
                bestText = resetText;
            }
            return;
        }
        if (!fallbackText && resetText) fallbackText = resetText;
    };

    let hasExactJSONAt = false;
    for (const m of text.matchAll(JSON_RESETS_AT)) {
        const raw = Number(m[1]);
        if (Number.isFinite(raw) && raw > 0) {
            const ms = raw >= 1e12 ? Math.round(raw) : Math.round(raw * 1000);
            consider(formatResetTarget(ms, nowMs), ms);
            hasExactJSONAt = true;
        }
    }
    for (const m of text.matchAll(JSON_RESETS_AT_ISO)) {
        const ms = Date.parse(m[1].trim());
        if (Number.isFinite(ms) && ms > 0) {
            consider(formatResetTarget(ms, nowMs), ms);
            hasExactJSONAt = true;
        }
    }
    if (!hasExactJSONAt) {
        for (const m of text.matchAll(JSON_RESETS_IN_SEC)) {
            const sec = Number(m[1]);
            if (Number.isFinite(sec) && sec > 0) {
                const target = nowMs + Math.round(sec * 1000);
                consider(formatResetTarget(target, nowMs), target);
            }
        }
    }
    for (const m of text.matchAll(RETRY_AFTER_HTTP)) {
        const ms = Date.parse(m[1].trim());
        if (Number.isFinite(ms) && ms > 0) {
            consider(formatResetTarget(ms, nowMs), ms);
        }
    }
    for (const m of text.matchAll(RETRY_AFTER_DUR)) {
        const n = Number(m[1]);
        if (Number.isFinite(n) && n > 0) {
            const unit = (m[2] ?? '').toLowerCase();
            let ms = Math.round(n * 1_000);
            if (unit === 'ms') ms = Math.round(n);
            else if (unit.startsWith('d')) ms = Math.round(n * 86_400_000);
            else if (unit.startsWith('h')) ms = Math.round(n * 3_600_000);
            else if (unit.startsWith('m')) ms = Math.round(n * 60_000);
            if (ms > 0) {
                const target = nowMs + ms;
                consider(formatResetTarget(target, nowMs), target);
            }
        }
    }
    for (const m of text.matchAll(RESET_IN)) {
        if (!m[1] && !m[2] && !m[3] && !m[4]) continue;
        const ms =
            (m[1] ? Number(m[1]) * 86_400_000 : 0) +
            (m[2] ? Number(m[2]) * 3_600_000 : 0) +
            (m[3] ? Number(m[3]) * 60_000 : 0) +
            (m[4] ? Number(m[4]) * 1_000 : 0);
        if (ms > 0) {
            const target = nowMs + ms;
            consider(formatResetTarget(target, nowMs), target);
        }
    }
    for (const m of text.matchAll(RESET_AT)) {
        const parsed = parseResetAtMatch(m, nowMs);
        consider(parsed.resetText, parsed.resetAt);
    }
    if (bestAt > 0) return { ...(bestText ? { resetText: bestText } : {}), resetAt: bestAt };
    return fallbackText ? { resetText: fallbackText } : {};
}

export function isBillingQuotaWithoutReset(u: UsageLimitInfo | null | undefined): boolean {
    return !!u && !(u.reset_at && u.reset_at > 0) && BILLING_QUOTA.test(u.message);
}

export function usageLimitIncidentKey(u: UsageLimitInfo | null | undefined): string {
    if (!u) return '';
    if (u.reset_at && u.reset_at > 0) return `at:${Math.floor(u.reset_at / 60_000)}`;
    const t = (u.reset_text ?? '').trim().replace(/\s+/g, ' ').toLowerCase();
    if (t) return `txt:${t}`;
    const m = (u.message ?? '').trim().replace(/\s+/g, ' ').toLowerCase();
    return m ? `msg:${m}` : '';
}

export function parseUsageLimitText(text: string, nowMs = Date.now(), knownError = false): UsageLimitInfo | null {
    const clean = stripAnsi(text).trim();
    if (!clean) return null;
    if (knownError) {
        if (!USAGE_LIMIT_ERROR.test(clean) && !USAGE_LIMIT_STRONG.test(clean)) return null;
    } else {
        if (!USAGE_LIMIT_STRONG.test(clean)) return null;
    }
    const message = clean.length > 280 ? `${clean.slice(0, 280).trim()}…` : clean;
    const { resetText, resetAt } = parseResetTime(clean, nowMs);
    const windowKind = parseUsageLimitWindowKind(clean);
    return {
        message,
        ...(resetText ? { reset_text: resetText } : {}),
        ...(resetAt ? { reset_at: resetAt } : {}),
        ...(windowKind ? { window_kind: windowKind } : {}),
    };
}

export function parseScreenUsageLimit(screen: string, nowMs = Date.now()): UsageLimitInfo | null {
    if (!screen) return null;
    const lines = stripAnsi(screen)
        .split(/\r?\n/)
        .map(l => l.trim());
    let end = lines.length;
    for (let i = lines.length - 1; i >= Math.max(0, lines.length - 10); i--) {
        if (LIVE_PROMPT_ROW.test(lines[i])) {
            end = i;
            break;
        }
    }
    const tail: string[] = [];
    for (let i = end - 1; i >= 0 && tail.length < 12; i--) {
        const l = lines[i];
        if (!l || isRule(l)) continue;
        if (SENT_PROMPT_ROW.test(l) || MODEL_SWITCH_ROW.test(l)) break;
        tail.push(l);
    }
    tail.reverse();
    for (let i = tail.length - 1; i >= 0; i--) {
        const line = tail[i];
        const marked = SCREEN_LIMIT_MARK.test(line);
        if (!USAGE_LIMIT_STRONG.test(line) && !marked) continue;
        const parts = [line.replace(/^[■⚠✕✗•·│\s]+/, '')];
        for (let j = i + 1; j < tail.length && j <= i + 3; j++) {
            const next = tail[j];
            if (SENT_PROMPT_ROW.test(next) || next.startsWith('Tip:')) break;
            parts.push(next);
        }
        const info = parseUsageLimitText(parts.join(' ').trim(), nowMs, marked);
        if (info) return info;
    }
    return null;
}

function looksLikeAnyShellPrompt(screen: string): boolean {
    if (looksLikeShellPrompt(screen)) return true;
    const lines = screen.split(/\r?\n/).map(l => l.trim());
    for (let i = lines.length - 1; i >= 0; i--) {
        if (lines[i]) return WIN_SHELL_PROMPT.test(lines[i]);
    }
    return false;
}

/**
 * Whether `screen` ends at a bare shell prompt (such as `>`, `❯`, `PS C:\...>`,
 * `user@host ~ %`) with no agent composer, footer, picker, or permission/question
 * dialog on screen. Used to clear stale "blocked" status when a Herdr agent
 * exited/disconnected back to a shell without a reconnect banner (Discord: jym).
 */
export function isBareShellScreen(screen: string): boolean {
    if (!screen) return false;
    const clean = stripAnsi(screen);
    const rawLines = clean.split(/\r?\n/);
    let last = '';
    for (let i = rawLines.length - 1; i >= 0; i--) {
        const t = rawLines[i].trim();
        if (t) {
            last = t;
            break;
        }
    }
    if (!last) return false;
    if (!WIN_SHELL_PROMPT.test(last)) {
        if (!STRICT_SHELL_END.test(last) && !STRICT_SHELL_HEAD.test(last)) return false;
        // Reject XML/HTML closing tags like "</tag>" that end with ">".
        if (last.endsWith('>') && last.includes('<')) return false;
    }
    if (waitsOnPerson(clean) || pickerOpen(clean) || inputBoxShows(clean) || permissionPrompt(clean) !== null) return false;
    if (claudeComposer(clean) !== null || codexComposer(clean) !== null || piComposer(clean) !== null) return false;
    for (let i = rawLines.length - 1, seen = 0; i >= 0 && seen < 6; i--) {
        const t = rawLines[i].trim();
        if (!t) continue;
        seen++;
        if (AGENT_FOOTER_NOTICE.test(t)) return false;
    }
    return true;
}

/**
 * Whether a Codex TUI screen shows a freshly started empty session (after `/new`
 * or `/clear`) with no conversation turns above its composer (Discord: xy).
 */
export function codexScreenShowsNewSession(screen: string): boolean {
    if (!screen) return false;
    const clean = stripAnsi(screen);
    if (waitsOnPerson(clean) || pickerOpen(clean)) return false;
    const rows = clean.split(/\r?\n/).map(l => l.replace(/\s+$/, ''));
    const composerIdx = codexBox(rows)?.from ?? -1;
    if (composerIdx < 0) return false;
    // The banner is a row of its own: "new session" inside an answer whose
    // first row has scrolled away is not one. With no banner, only an empty
    // screen above the composer is a fresh one, not the tail of an answer a
    // short session still reads "100% left" under (Discord: lingran).
    let hasBanner = false;
    let other = false;
    for (let i = 0; i < composerIdx; i++) {
        const trimmed = rows[i].trim();
        if (!trimmed) continue;
        if (CODEX_TURN_ROW.test(trimmed)) return false;
        if (CODEX_BANNER.test(trimmed)) hasBanner = true;
        else other = true;
    }
    if (hasBanner) return true;
    if (other) return false;
    for (let i = composerIdx + 1; i < rows.length; i++) {
        if (CODEX_FULL_CONTEXT.test(rows[i])) return true;
    }
    return false;
}

export function parseScreenDisconnected(screen: string): DisconnectedInfo | null {
    if (!screen) return null;
    const clean = stripAnsi(screen);
    if (!looksLikeAnyShellPrompt(clean)) return null;
    const raw = clean.split(/\r?\n/);
    const tail: string[] = [];
    let seenPrompt = false;
    for (let i = raw.length - 1; i >= 0 && tail.length < 14; i--) {
        const l = raw[i].trim();
        if (!l) continue;
        if (!seenPrompt) {
            seenPrompt = true;
            continue;
        }
        tail.push(l);
    }
    if (!tail.length) return null;
    tail.reverse();
    const block = tail.join('\n');

    const codexM = CODEX_RESUME_CMD.exec(block);
    if (codexM) {
        const reason = CODEX_DISCONNECTED.exec(block)?.[0].trim() || 'Disconnected from task';
        return { agent: 'codex', session_id: codexM[2], command: codexM[1].trim(), reason };
    }
    const claudeM = CLAUDE_RESUME_CMD.exec(block);
    if (claudeM) {
        const reason = DISCONNECTED_HINT.exec(block)?.[0].trim() || 'Session exited';
        return { agent: 'claude', session_id: claudeM[2], command: claudeM[1].trim(), reason };
    }
    const hintM = DISCONNECTED_HINT.exec(block);
    if (hintM) {
        const piM = PI_RESUME_CMD.exec(block);
        if (piM) {
            const cmd = piM[1].trim();
            const agent = cmd.toLowerCase().startsWith('omp') ? 'omp' : 'pi';
            return { agent, session_id: piM[2], command: cmd, reason: hintM[0].trim() };
        }
    }
    return null;
}

function parseJsonLine(line: string): Record<string, unknown> | null {
    try {
        const v = JSON.parse(line);
        return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
    } catch {
        return null;
    }
}

function parseCreditBalance(raw: unknown): number | null {
    if (typeof raw === 'number') return Number.isFinite(raw) ? raw : null;
    if (typeof raw === 'string') {
        const cleaned = raw.trim().replace(/^\$/, '').replace(/,/g, '');
        if (!cleaned) return null;
        const n = Number(cleaned);
        return Number.isFinite(n) ? n : null;
    }
    return null;
}

function epochToMs(raw: unknown): number {
    if (typeof raw !== 'number' || !Number.isFinite(raw) || raw <= 0) return 0;
    return raw > 1e12 ? Math.round(raw) : Math.round(raw * 1000);
}

function extractClaudeQuotaLimit(j: Record<string, unknown>): { resetAt: number; windowKind?: UsageLimitWindowKind } {
    let bestReset = 0;
    let bestWinMin = 0;
    let bestWK: UsageLimitWindowKind | undefined;
    let hasBest = false;

    const consider = (b: Record<string, unknown>, slot: string) => {
        const status = typeof b.status === 'string' ? b.status.trim().toLowerCase() : '';
        if (status === 'allowed' || status === 'ok' || status === 'active') return;
        const pct = typeof b.used_percent === 'number' ? b.used_percent : typeof b.usedPercent === 'number' ? b.usedPercent : undefined;
        if (pct !== undefined && pct < 100 && status !== 'rejected' && status !== 'limited' && status !== 'exhausted') return;

        let resetMs = epochToMs(b.resetsAt) || epochToMs(b.resets_at);
        if (!resetMs) {
            const rawIso = typeof b.resetsAt === 'string' ? b.resetsAt : typeof b.resets_at === 'string' ? b.resets_at : '';
            if (rawIso.trim()) {
                const parsed = Date.parse(rawIso.trim());
                if (Number.isFinite(parsed) && parsed > 0) resetMs = parsed;
            }
        }
        const winMin =
            typeof b.windowMinutes === 'number' && b.windowMinutes > 0
                ? b.windowMinutes
                : typeof b.window_minutes === 'number' && b.window_minutes > 0
                  ? b.window_minutes
                  : 0;
        let wk = windowKindFromMinutes(winMin);
        if (!wk) {
            for (const f of ['rateLimitType', 'rate_limit_type', 'windowKind', 'window_kind', 'window', 'type'] as const) {
                if (typeof b[f] === 'string') {
                    wk = normalizeWindowKind(b[f] as string);
                    if (wk) break;
                }
            }
        }
        if (!wk && slot) wk = normalizeWindowKind(slot);
        if (!resetMs && !wk) return;
        if (
            !hasBest ||
            resetMs > bestReset ||
            (resetMs === bestReset && winMin > bestWinMin) ||
            (resetMs === bestReset && winMin === bestWinMin && windowKindRank(wk) > windowKindRank(bestWK))
        ) {
            hasBest = true;
            bestReset = resetMs;
            bestWinMin = winMin;
            bestWK = wk;
        }
    };

    const walk = (v: unknown, slot: string, depth: number) => {
        if (!v || depth > 3) return;
        if (Array.isArray(v)) {
            for (const el of v) walk(el, slot, depth + 1);
            return;
        }
        if (typeof v !== 'object') return;
        const o = v as Record<string, unknown>;
        consider(o, slot);
        for (const [k, child] of Object.entries(o)) {
            if (child && typeof child === 'object') walk(child, k, depth + 1);
        }
    };

    walk(j.quotaLimits, '', 0);
    const ep = j.apiErrorParams && typeof j.apiErrorParams === 'object' ? (j.apiErrorParams as Record<string, unknown>) : null;
    if (ep?.rate_limit_info) walk(ep.rate_limit_info, '', 0);
    return { resetAt: bestReset, ...(bestWK ? { windowKind: bestWK } : {}) };
}

function selectCodexExhaustedWindow(rl: Record<string, unknown>, nowMs: number): UsageLimitInfo | null {
    let bestReset = 0;
    let bestWinMin = 0;
    let bestWK: UsageLimitWindowKind | undefined;
    let hasBest = false;

    for (const [slot, val] of Object.entries(rl)) {
        if (slot === 'credits' || !val || typeof val !== 'object' || Array.isArray(val)) continue;
        const b = val as Record<string, unknown>;
        if (typeof b.used_percent !== 'number' || b.used_percent < 100) continue;
        const resetMs = epochToMs(b.resets_at);
        const winMin = typeof b.window_minutes === 'number' && b.window_minutes > 0 ? b.window_minutes : 0;
        const wk = windowKindFromMinutes(winMin) ?? normalizeWindowKind(slot);
        if (
            !hasBest ||
            resetMs > bestReset ||
            (resetMs === bestReset && winMin > bestWinMin) ||
            (resetMs === bestReset && winMin === bestWinMin && windowKindRank(wk) > windowKindRank(bestWK))
        ) {
            hasBest = true;
            bestReset = resetMs;
            bestWinMin = winMin;
            bestWK = wk;
        }
    }
    if (!hasBest) return null;
    const info: UsageLimitInfo = {
        message: "You've hit your usage limit.",
        ...(bestWK ? { window_kind: bestWK } : {}),
    };
    if (bestReset > 0) {
        info.reset_at = bestReset;
        info.reset_text = formatResetTarget(bestReset, nowMs);
    }
    return info;
}

/**
 * Whether a Codex `rate_limits` snapshot shows usable credits (unlimited or
 * positive balance), meaning primary/secondary subscription windows at 100% do
 * not block requests (Discord: wawaa).
 */
function codexHasAvailableCredits(rl: Record<string, unknown> | undefined): boolean {
    if (!rl) return false;
    const credits = rl.credits && typeof rl.credits === 'object' ? (rl.credits as Record<string, unknown>) : null;
    if (!credits) return false;
    if (credits.unlimited === true) return true;
    if (credits.has_credits !== true) return false;
    const bal = parseCreditBalance(credits.balance);
    return bal === null || bal > 0;
}

export function transcriptUsageLimit(agent: string, lines: string[], nowMs = Date.now()): UsageLimitInfo | null {
    if (agent === 'claude') {
        for (let i = lines.length - 1; i >= 0; i--) {
            const j = parseJsonLine(lines[i]);
            if (!j || j.isSidechain === true) continue;
            if (j.type === 'system') continue;
            if (j.type === 'user') {
                if (j.isMeta === true || j.isCompactSummary === true) continue;
                return null;
            }
            if (j.type === 'assistant') {
                const msg = (j.message && typeof j.message === 'object' ? j.message : {}) as Record<string, unknown>;
                const blocks = Array.isArray(msg.content) ? msg.content : [];
                const body = blocks
                    .filter((b): b is { type?: string; text?: string } => !!b && typeof b === 'object')
                    .filter(b => b.type === 'text' && typeof b.text === 'string')
                    .map(b => b.text)
                    .join(' ')
                    .trim();
                const limitFlag =
                    j.isApiErrorMessage === true &&
                    (j.apiError === 'usage_limit_reached' || j.error === 'rate_limit' || j.apiErrorType === 'rate_limit_error' || j.apiErrorStatus === 429);
                const synthetic = msg.model === '<synthetic>';
                if (!limitFlag && !synthetic) return null;
                let info = parseUsageLimitText(body, nowMs, limitFlag);
                if (!info && limitFlag) info = { message: 'Usage limit reached' };
                if (!info) return null;
                const struct = extractClaudeQuotaLimit(j);
                if (struct.resetAt > 0) {
                    info.reset_at = struct.resetAt;
                    if (!info.reset_text) info.reset_text = formatResetTarget(struct.resetAt, nowMs);
                }
                if (struct.windowKind) {
                    info.window_kind = struct.windowKind;
                }
                return info;
            }
        }
        return null;
    }
    if (agent === 'codex') {
        let sawAborted = false;
        let sawComplete = false;
        let sawAssistant = false;
        let pendingTokenLimit: UsageLimitInfo | null = null;
        for (let i = lines.length - 1; i >= 0; i--) {
            const j = parseJsonLine(lines[i]);
            if (!j) continue;
            const p = (j.payload && typeof j.payload === 'object' ? j.payload : {}) as Record<string, unknown>;
            const typ = typeof p.type === 'string' ? p.type : '';
            if (j.type === 'event_msg') {
                if (typ === 'error') {
                    return parseUsageLimitText(String(p.message ?? ''), nowMs, true);
                }
                if (typ === 'turn_aborted') {
                    const reason = String(p.reason ?? '');
                    const info = parseUsageLimitText(`${String(p.message ?? '')} ${reason}`, nowMs, true);
                    if (info) return info;
                    if (reason.trim().toLowerCase() === 'interrupted') return null;
                    sawAborted = true;
                } else if (typ === 'task_complete') {
                    sawComplete = true;
                    if (typeof p.last_agent_message === 'string' && p.last_agent_message.trim() !== '') {
                        sawAssistant = true;
                    }
                } else if (typ === 'task_started' || typ === 'user_message') {
                    return sawAssistant ? null : pendingTokenLimit;
                } else if (typ === 'agent_message') {
                    sawAssistant = true;
                    if (!sawAborted) return null;
                } else if (typ === 'item_completed') {
                    const item = p.item && typeof p.item === 'object' ? (p.item as Record<string, unknown>) : null;
                    if (item?.type === 'AgentMessage') {
                        sawAssistant = true;
                        if (!sawAborted) return null;
                    }
                } else if (typ === 'token_count' && (sawAborted || sawComplete)) {
                    const rl = p.rate_limits && typeof p.rate_limits === 'object' ? (p.rate_limits as Record<string, unknown>) : undefined;
                    if (!rl) continue;
                    const reachedType = typeof rl.rate_limit_reached_type === 'string' ? rl.rate_limit_reached_type.trim() : '';
                    const explicitReached = reachedType !== '' || rl.spend_control_reached === true;
                    if (!explicitReached && codexHasAvailableCredits(rl)) continue;
                    const info = selectCodexExhaustedWindow(rl, nowMs);
                    if (info) {
                        if (explicitReached || sawAborted) return info;
                        if (!pendingTokenLimit && !sawAssistant) pendingTokenLimit = info;
                    }
                }
            } else if (j.type === 'response_item' && typ === 'message' && p.role === 'assistant') {
                sawAssistant = true;
                if (!sawAborted) return null;
            }
        }
        return sawAssistant ? null : pendingTokenLimit;
    }
    if (agent === 'pi' || agent === 'omp') {
        for (let i = lines.length - 1; i >= 0; i--) {
            const j = parseJsonLine(lines[i]);
            if (!j) continue;
            if (j.type === 'model_change') return null;
            if (j.type !== 'message') continue;
            const m = (j.message && typeof j.message === 'object' ? j.message : {}) as Record<string, unknown>;
            if (m.role === 'user' || m.role === 'toolResult') return null;
            if (m.role === 'assistant') {
                if (m.stopReason !== 'error') return null;
                let errMsg = typeof m.errorMessage === 'string' ? m.errorMessage : '';
                if (!errMsg && Array.isArray(m.content)) {
                    errMsg = m.content
                        .filter((b): b is { type?: string; text?: string } => !!b && typeof b === 'object')
                        .filter(b => b.type === 'text' && typeof b.text === 'string')
                        .map(b => b.text)
                        .join(' ');
                }
                return parseUsageLimitText(errMsg, nowMs, true);
            }
        }
    }
    return null;
}

export function sameUsageLimit(a: UsageLimitInfo | null | undefined, b: UsageLimitInfo | null | undefined): boolean {
    if (!a && !b) return true;
    if (!a || !b) return false;
    return (
        a.message === b.message &&
        (a.reset_text ?? '') === (b.reset_text ?? '') &&
        (a.reset_at ?? 0) === (b.reset_at ?? 0) &&
        (a.window_kind ?? '') === (b.window_kind ?? '')
    );
}

export function sameDisconnected(a: DisconnectedInfo | null | undefined, b: DisconnectedInfo | null | undefined): boolean {
    if (!a && !b) return true;
    if (!a || !b) return false;
    return (
        a.agent === b.agent && (a.session_id ?? '') === (b.session_id ?? '') && (a.command ?? '') === (b.command ?? '') && (a.reason ?? '') === (b.reason ?? '')
    );
}
