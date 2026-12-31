/** The shortest limit a command can be given. */
export const BASH_MIN_TIMEOUT_MS = 1_000;

export const BASH_MIN_TIMEOUT_MESSAGE =
    'Too small: timeout_ms is in milliseconds and at least 1000 (one second); 120 seconds is 120000';

/**
 * Bash's input with cross-harness timeout aliases (`timeout`, `timeoutSeconds`,
 * `timeout_seconds`) normalized to `timeout_ms`.
 * - `timeout` says no unit, so under 1000 is seconds (clamped to 600000), the rest ms.
 * - `timeoutSeconds` / `timeout_seconds` explicitly name seconds, so positive finite
 *   numbers are converted via `Math.round(n * 1000)` without silently clamping invalid
 *   ranges (Zod validates 1000..600000 loudly).
 * Non-numeric values pass through to `timeout_ms` so the schema refuses them loudly.
 * Mirrors Go's bashInput (bash_input.go).
 */
export function bashInput(input: unknown): unknown {
    if (!input || typeof input !== 'object' || Array.isArray(input)) return input;
    const rec = input as Record<string, unknown>;
    const hasTimeout = 'timeout' in rec;
    const hasTimeoutSeconds = 'timeoutSeconds' in rec;
    const hasTimeoutSecondsSnake = 'timeout_seconds' in rec;
    if (!hasTimeout && !hasTimeoutSeconds && !hasTimeoutSecondsSnake) return input;

    const { timeout, timeoutSeconds, timeout_seconds, ...rest } = rec;
    if ('timeout_ms' in rest) return rest;

    // Prefer explicit seconds-unit aliases when non-nullish; otherwise fall back to `timeout`.
    const explicitSec = timeoutSeconds !== null && timeoutSeconds !== undefined ? timeoutSeconds : timeout_seconds;
    if (explicitSec !== null && explicitSec !== undefined) {
        const n = typeof explicitSec === 'string' && /^\d+(\.\d+)?$/.test(explicitSec) ? Number(explicitSec) : explicitSec;
        return { ...rest, timeout_ms: typeof n === 'number' && Number.isFinite(n) && n > 0 ? Math.round(n * 1_000) : n };
    }

    if (timeout === null || timeout === undefined) return rest;
    const n = typeof timeout === 'string' && /^\d+(\.\d+)?$/.test(timeout) ? Number(timeout) : timeout;
    return { ...rest, timeout_ms: typeof n === 'number' && n > 0 && n < 1_000 ? Math.min(Math.round(n * 1_000), 600_000) : n };
}
