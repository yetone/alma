/** The shortest limit a command can be given. */
export const BASH_MIN_TIMEOUT_MS = 1_000;

export const BASH_MIN_TIMEOUT_MESSAGE = 'Too small: timeout_ms is in milliseconds and at least 1000 (one second); 120 seconds is 120000';

export function bashInput(input: unknown): unknown {
    if (!input || typeof input !== 'object' || Array.isArray(input)) return input;
    const rec = input as Record<string, unknown>;
    if (!('timeout' in rec) && !('timeoutSeconds' in rec) && !('timeout_seconds' in rec)) return input;
    const { timeout, timeoutSeconds, timeout_seconds, ...rest } = rec;
    if ('timeout_ms' in rest) return rest;
    const explicit = timeoutSeconds ?? timeout_seconds;
    const raw = explicit ?? timeout;
    if (raw === null || raw === undefined) return rest;
    const n = typeof raw === 'string' && /^\d+(\.\d+)?$/.test(raw) ? Number(raw) : raw;
    const ms = typeof n === 'number' && Number.isFinite(n) && n > 0 && (explicit != null || n < 1_000) ? Math.round(n * 1_000) : n;
    return { ...rest, timeout_ms: explicit == null && typeof ms === 'number' && typeof n === 'number' && n < 1_000 ? Math.min(ms, 600_000) : ms };
}
