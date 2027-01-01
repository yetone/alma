/**
 * Errors a turn must not retry: nothing about them changes in the seconds a
 * backoff waits. Discord (Sloan): a refused connection, a 401 and a spent
 * usage limit ("try again before 18:00 UTC+8") were each retried the full
 * budget, the user watching a spinner for minutes before the error that was
 * already certain on the first attempt.
 *
 * - The endpoint is not there: ECONNREFUSED, ENOTFOUND (a dead local proxy,
 *   a mistyped base URL).
 * - The provider refused the caller, not the load: 4xx other than 408 / 409
 *   / 429.
 * - A usage limit or a quota is spent: it lifts in hours, or when the user
 *   pays — a 429 that says so is not a rate limit.
 */

import { isStreamTerminationError } from './stream-termination';

type Rec = Record<string, unknown>;

function rec(v: unknown): Rec | undefined {
    return v !== null && typeof v === 'object' ? (v as Rec) : undefined;
}

/** The error and everything it wraps (lastError, cause, errors[]), once each. */
function chain(error: unknown): Rec[] {
    const out: Rec[] = [];
    const seen = new Set<unknown>();
    const queue: unknown[] = [error];
    while (queue.length && out.length < 16) {
        const r = rec(queue.shift());
        if (!r || seen.has(r)) continue;
        seen.add(r);
        out.push(r);
        queue.push(r.lastError, r.cause, r.originalError);
        if (Array.isArray(r.errors)) queue.push(...r.errors);
    }
    return out;
}

const UNREACHABLE = new Set(['ECONNREFUSED', 'ENOTFOUND']);
const USAGE_LIMIT =
    /usage limit|usage_limit|hit your (?:(?:weekly|daily|\d+-hour|session)\s+)?(?:usage\s+)?limit|\d+-hour limit\b|weekly limit\b|insufficient_quota|exceeded your current quota|quota (?:has been )?exceeded|out of credits|credit balance is too low|insufficient (?:balance|credits?)|billing hard limit|余额不足|额度已用完|用量已达上限/i;

export type FatalReason = 'unreachable' | 'client' | 'usage-limit';

// The connection can go silent without a socket error. Only accept the
// transport's timers, not a tool deadline or a caller's AbortError.
export function modelTransportTimeout(error: unknown): boolean {
    return chain(error).some(
        link =>
            link.message === 'STREAM_INACTIVITY_TIMEOUT' ||
            (typeof link.message === 'string' && /^Request timeout: no response headers within \d+s\b/.test(link.message)) ||
            link.code === 'UND_ERR_HEADERS_TIMEOUT' ||
            link.code === 'UND_ERR_BODY_TIMEOUT'
    );
}

// A narrowly opted-in turn can wait for a known endpoint to come back. A
// transient status in an inner error must never win over a caller rejection,
// cancellation, billing limit or explicit cooldown elsewhere in the chain.
export function canWaitForNetwork(error: unknown): boolean {
    if (!(error instanceof Error) || retryAfterExceedsCap(error)) return false;
    let transport = false;
    let gateway = false;
    for (const link of chain(error)) {
        const text = [link.code, link.message, link.responseBody].filter(v => typeof v === 'string').join('\n');
        if (
            link.name === 'AbortError' ||
            link.name === 'ResponseAborted' ||
            USAGE_LIMIT.test(text) ||
            /aborted|cancelled|canceled|certificate|unauthenticated|unauthorized|invalid.api.key|permission denied|forbidden|payment required|rate.limit|quota|billing|insufficient.funds|content.policy|safety.filter|余额|额度|欠费|\b(?:401|402|403|429)\b/i.test(
                text
            )
        )
            return false;
        for (const status of [link.status, link.statusCode]) {
            if (typeof status !== 'number' || status < 400) continue;
            if (status === 500) continue; // Only with independent transport evidence.
            if (![502, 503, 504].includes(status)) return false;
            gateway = true;
        }
        if (
            /\b(?:ENOTFOUND|EAI_AGAIN|ENETUNREACH|EHOSTUNREACH|ENETDOWN|ECONNREFUSED|ECONNRESET|ETIMEDOUT|UND_ERR_SOCKET|UND_ERR_CONNECT_TIMEOUT)\b|: no such host\b|connect: connection refused|network is (?:down|unreachable)|other side closed|socket hang up|cannot connect to api: [^\n]*\bEOF\b/i.test(
                text
            )
        )
            transport = true;
    }
    return transport || gateway || isStreamTerminationError(error) || modelTransportTimeout(error);
}

/** Why retrying this error cannot help, or null when it might. */
export function fatalProviderError(error: unknown): FatalReason | null {
    const links = chain(error);
    let text = '';
    for (const r of links) {
        if (typeof r.code === 'string' && UNREACHABLE.has(r.code)) return 'unreachable';
        const errno = rec(r.cause)?.code;
        if (typeof errno === 'string' && UNREACHABLE.has(errno)) return 'unreachable';
        if (typeof r.message === 'string') text += r.message + '\n';
        if (typeof r.responseBody === 'string') text += r.responseBody + '\n';
    }
    // Go's wording too (Go-run turns): "dial tcp 127.0.0.1:7777: connect: connection refused".
    if (/\bECONNREFUSED\b|\bENOTFOUND\b|connect: connection refused|: no such host\b/i.test(text)) return 'unreachable';
    if (USAGE_LIMIT.test(text)) return 'usage-limit';
    // A provider fault mislabelled as a 400 (Fireworks' NaN): isRetryableError retries it.
    if (/floating point nan|not-a-number/i.test(text)) return null;
    for (const r of links) {
        const s = typeof r.statusCode === 'number' ? r.statusCode : typeof r.status === 'number' ? r.status : undefined;
        if (s !== undefined && s >= 400 && s < 500 && s !== 408 && s !== 409 && s !== 429 && s !== 499) return 'client';
    }
    return null;
}

export const RETRY_AFTER_CAP_MS = 60_000;

function headerValue(headers: unknown, lowerName: string): string | null {
    if (!headers || typeof headers !== 'object') return null;
    const h = headers as { get?: (k: string) => unknown } & Record<string, unknown>;
    const normalize = (v: unknown): string | null => {
        if (typeof v === 'number' && Number.isFinite(v)) return String(v);
        if (typeof v === 'string') {
            const t = v.trim();
            return t !== '' ? t : null;
        }
        return null;
    };
    if (typeof h.get === 'function') return normalize(h.get(lowerName));
    for (const [k, v] of Object.entries(h)) {
        if (k.toLowerCase() !== lowerName) continue;
        const val = normalize(v);
        if (val !== null) return val;
    }
    return null;
}

/**
 * Extract a Retry-After delay (ms) from an API error's response headers, walking
 * wrapped errors (lastError, cause, originalError, errors[]). Honors both
 * `retry-after-ms` and `retry-after` (numeric seconds and HTTP-date). Returns
 * null when absent, blank, or unparseable.
 */
export function getRetryAfterMs(error: unknown, now = Date.now()): number | null {
    for (const r of chain(error)) {
        const headers = r.responseHeaders ?? r.headers ?? rec(r.response)?.headers;
        if (!headers) continue;
        const rawMs = headerValue(headers, 'retry-after-ms');
        if (rawMs !== null) {
            const ms = Number(rawMs);
            if (Number.isFinite(ms)) return Math.max(0, ms);
        }
        const raw = headerValue(headers, 'retry-after');
        if (raw !== null) {
            const secs = Number(raw);
            if (Number.isFinite(secs)) return Math.max(0, secs * 1000);
            const dateMs = Date.parse(raw);
            if (Number.isFinite(dateMs)) return Math.max(0, dateMs - now);
        }
    }
    return null;
}

/**
 * True when the provider explicitly asked for a cooldown longer than our outer
 * retry cap (60s). Retrying inside that window only hammers the endpoint during
 * cooldown; failing immediately lets generation_error carry details.resetAt.
 */
export function retryAfterExceedsCap(error: unknown, now = Date.now()): boolean {
    const ms = getRetryAfterMs(error, now);
    return ms !== null && ms > RETRY_AFTER_CAP_MS;
}

const MS_MIN = 60_000;

function wallPartsInTz(epochMs: number, tz: string): { year: number; month: number; day: number; hour: number; minute: number; second: number } | null {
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

function zonedClockToMs(year: number, month: number, day: number, hour: number, minute: number, tz: string): number | null {
    let guess = Date.UTC(year, month - 1, day, hour, minute, 0, 0);
    const want = guess;
    for (let i = 0; i < 2; i++) {
        const p = wallPartsInTz(guess, tz);
        if (!p) return null;
        const got = Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute, p.second, 0);
        const diff = want - got;
        if (diff === 0) break;
        guess += diff;
    }
    return guess;
}

/**
 * When a usage limit written into the message lifts: "try again before 18:00
 * UTC+8", "resets 11:30am (America/Los_Angeles)", "resets in 2h 15m",
 * "retry-after: 120", "after 2026-11-22 18:00 UTC". Clock times are the next
 * such time after `now`. Undefined when none is written.
 */
export function usageLimitResetFromText(text: string, now = Date.now()): string | undefined {
    const ra = /\bretry[-_\s]?after\s*[:=]\s*(\d+(?:\.\d+)?)\s*(ms|s|sec|secs|seconds?|m|min|mins|minutes?|h|hr|hrs|hours?)?\b/i.exec(text);
    if (ra) {
        const n = Number(ra[1]);
        if (Number.isFinite(n) && n > 0) {
            const u = (ra[2] ?? '').toLowerCase();
            let ms = n * 1000;
            if (u === 'ms') ms = n;
            else if (u.startsWith('h')) ms = n * 3_600_000;
            else if (u.startsWith('m')) ms = n * 60_000;
            return new Date(now + ms).toISOString();
        }
    }
    const rel =
        /\b(?:try again|resets?)\s+in\s+(?:(\d+)\s*(?:hours?|hrs?|h)(?:\s*(?:,|and)\s*|\s+)?)?(?:(\d+)\s*(?:minutes?|mins?|m)(?:\s*(?:,|and)\s*|\s+)?)?(?:(\d+)\s*(?:seconds?|secs?|s))?/i.exec(
            text
        );
    if (rel && (rel[1] || rel[2] || rel[3])) {
        const ms = (rel[1] ? Number(rel[1]) * 3_600_000 : 0) + (rel[2] ? Number(rel[2]) * 60_000 : 0) + (rel[3] ? Number(rel[3]) * 1000 : 0);
        if (ms > 0) return new Date(now + ms).toISOString();
    }
    const iso = /(?:before|after|until|at|resets?(?: at)?)\s+(\d{4}-\d{2}-\d{2}[T ]\d{1,2}:\d{2}(?::\d{2})?)\s*(?:\(?\s*(?:UTC|GMT)\s*([+-]\d{1,2})?(?::?(\d{2}))?\s*\)?|Z)?/i.exec(text);
    if (iso) {
        const off = iso[2] ? Number(iso[2]) * 60 + Math.sign(Number(iso[2]) || 1) * Number(iso[3] ?? 0) : 0;
        const base = Date.parse(iso[1].replace(' ', 'T') + 'Z');
        if (Number.isFinite(base)) return new Date(base - off * MS_MIN).toISOString();
    }
    const iana = /(?:before|after|until|try again\s+at|resets?(?:\s+at)?)\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*\(([A-Za-z_]+(?:\/[A-Za-z0-9_+-]+)+)\)/i.exec(text);
    if (iana && (iana[2] || iana[3])) {
        let h = Number(iana[1]);
        const m = iana[2] ? Number(iana[2]) : 0;
        const ap = iana[3]?.toLowerCase();
        if (ap === 'pm' && h < 12) h += 12;
        if (ap === 'am' && h === 12) h = 0;
        const tz = iana[4].trim();
        const ref = h <= 23 && m <= 59 ? wallPartsInTz(now, tz) : null;
        if (ref) {
            let cand = zonedClockToMs(ref.year, ref.month, ref.day, h, m, tz);
            if (cand !== null && cand <= now) {
                const nextDay = new Date(Date.UTC(ref.year, ref.month - 1, ref.day + 1));
                cand = zonedClockToMs(nextDay.getUTCFullYear(), nextDay.getUTCMonth() + 1, nextDay.getUTCDate(), h, m, tz);
            }
            if (cand !== null && Number.isFinite(cand)) return new Date(cand).toISOString();
        }
    }
    const clock = /(?:before|after|until|at|resets?(?: at)?)\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*\(?\s*(?:UTC|GMT)\s*([+-]\d{1,2})?(?::?(\d{2}))?/i.exec(text);
    if (!clock || (!clock[2] && !clock[3])) return undefined;
    let h = Number(clock[1]);
    const m = clock[2] ? Number(clock[2]) : 0;
    const ap = clock[3]?.toLowerCase();
    if (ap === 'pm' && h < 12) h += 12;
    if (ap === 'am' && h === 12) h = 0;
    if (h > 23 || m > 59) return undefined;
    const offH = clock[4] ? Number(clock[4]) : 0;
    const offMin = offH * 60 + Math.sign(offH || 1) * Number(clock[5] ?? 0);
    const d = new Date(now);
    let at = Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate(), h, m) - offMin * MS_MIN;
    while (at <= now) at += 24 * 60 * MS_MIN;
    while (at - now > 24 * 60 * MS_MIN) at -= 24 * 60 * MS_MIN;
    return new Date(at).toISOString();
}
