/**
 * Live retry visibility (Discord: xiaoyumuxi): shared wire payloads and
 * inner-SDK retry observer for `generation_retry` broadcasts so Desktop, iOS
 * and Android replace "Thinking..." immediately when upstream returns HTTP
 * 499/500/502/503/504/429 or drops the stream.
 */
import type { LanguageModel } from 'ai';
import { APICallError } from '@ai-sdk/provider';
import { condenseErrorResponseBody, toPublicGenerationError } from './generation-error';

export type RetryLayer = 'request' | 'turn';

export interface GenerationRetryPayload {
    threadId: string;
    attempt: number;
    maxAttempts: number;
    statusCode?: number;
    message?: string;
    retryInMs: number;
    retryAtMs: number;
    layer: RetryLayer;
}

export interface GenerationRetryClearPayload {
    threadId: string;
    clear: true;
}

export interface StreamRetryObservation {
    attempt: number;
    maxAttempts: number;
    retryInMs: number;
    statusCode?: number;
    message?: string;
    error: unknown;
}

const MAX_RETRY_MSG_CHARS = 120;
const WRAP_PREFIX_RE = /^(?:(?:AI_RetryError|RetryError):\s*)?Failed after \d+ attempts(?: with non-retryable error)?\.?\s*(?:Last error:\s*)?/i;
const ERR_PREFIX_RE = /^(?:AI_APICallError|APICallError|Error):\s*/;
const HTML_TITLE_RE = /<title[^>]*>([^<]*)<\/title>/i;
const REDACT_BEARER_RE = /\bbearer\s+[A-Za-z0-9._\-/+]{8,}/gi;
const REDACT_KEY_RE = /\bsk-[A-Za-z0-9_-]{12,}/g;
const REDACT_ASSIGN_RE = /(["']?(?:api[_-]?key|token|secret)["']?\s*[:=]\s*["']?)[^\s,"'}]+(["']?)/gi;
const STATUS_CODE_TEXT_RE =
    /\b(?:http|status(?:\s+code)?)\s*:?\s*(408|409|429|499|5\d{2})\b|\b(408|409|429|499|500|502|503|504|529)\s+(?:client\s+closed|canceled|cancelled|internal\s+server|bad\s+gateway|service\s+unavailable|gateway\s+time|too\s+many\s+requests|overloaded|request\s+timeout)/i;

export const HTTP_499_MESSAGE_RE = /\b(?:http|status(?:\s+code)?)\s*:?\s*499\b|\b499\s+(?:client\s+closed|canceled|cancelled)/i;

export function sanitizeRetryMessage(raw: string | undefined): string {
    if (!raw) return '';
    let s = raw.trim();
    if (!s) return '';
    for (let i = 0; i < 3; i++) {
        const next = s.replace(WRAP_PREFIX_RE, '').trim().replace(ERR_PREFIX_RE, '').trim();
        if (next === s) break;
        s = next;
    }
    const lower = s.toLowerCase();
    if (lower.startsWith('<!doctype html') || lower.startsWith('<html') || (lower.includes('<html') && lower.includes('</html>'))) {
        const title = HTML_TITLE_RE.exec(s)?.[1]?.trim();
        s = title || condenseErrorResponseBody(s, 120);
    }
    s = s
        .replace(REDACT_BEARER_RE, 'Bearer [REDACTED]')
        .replace(REDACT_KEY_RE, '[REDACTED]')
        .replace(REDACT_ASSIGN_RE, '$1[REDACTED]$2')
        .replace(/\s+/g, ' ')
        .trim();
    if (!s) return '';
    const chars = Array.from(s);
    if (chars.length > MAX_RETRY_MSG_CHARS) {
        return `${chars.slice(0, MAX_RETRY_MSG_CHARS - 1).join('').trimEnd()}…`;
    }
    return s;
}

export function statusCodeFromRetryText(text: string | undefined): number | undefined {
    if (!text) return undefined;
    const m = STATUS_CODE_TEXT_RE.exec(text);
    const hit = m?.[1] ?? m?.[2];
    if (!hit) return undefined;
    const n = Number(hit);
    return Number.isFinite(n) && n > 0 ? n : undefined;
}

export function extractRetryErrorInfo(
    error: unknown,
    opts?: { kind?: 'empty' | 'retryable'; describeTimeout?: (err: unknown) => string }
): { statusCode?: number; message?: string } {
    if (opts?.kind === 'empty') {
        return { message: 'Empty response' };
    }
    if (error instanceof Error && error.message === 'LLM_EMPTY_STREAM') {
        return { message: 'Empty response' };
    }
    if (error instanceof Error && error.message === 'STREAM_INACTIVITY_TIMEOUT') {
        const desc = opts?.describeTimeout ? opts.describeTimeout(error) : 'the provider stopped sending data';
        return { message: sanitizeRetryMessage(`Stream timed out (${desc})`) };
    }
    const pub = toPublicGenerationError(error);
    const rawMsg = pub.message && pub.message !== 'Generation failed' ? pub.message : error instanceof Error ? error.message : String(error ?? '');
    const message = sanitizeRetryMessage(rawMsg);
    const statusCode = pub.statusCode ?? statusCodeFromRetryText(message) ?? (error instanceof Error ? statusCodeFromRetryText(error.message) : undefined);
    return {
        ...(statusCode && statusCode > 0 ? { statusCode } : {}),
        ...(message ? { message } : {}),
    };
}

export function buildRetryStatusPayload(params: {
    threadId: string;
    attempt: number;
    maxAttempts: number;
    statusCode?: number;
    message?: string;
    retryInMs: number;
    layer: RetryLayer;
    now?: number;
}): GenerationRetryPayload {
    const retryInMs = Math.max(0, Math.round(params.retryInMs));
    const now = params.now ?? Date.now();
    const message = sanitizeRetryMessage(params.message);
    return {
        threadId: params.threadId,
        attempt: params.attempt,
        maxAttempts: params.maxAttempts,
        ...(params.statusCode && params.statusCode > 0 ? { statusCode: params.statusCode } : {}),
        ...(message ? { message } : {}),
        retryInMs,
        retryAtMs: now + retryInMs,
        layer: params.layer,
    };
}

export function buildRetryClearPayload(threadId: string): GenerationRetryClearPayload {
    return { threadId, clear: true };
}

function headerValue(headers: unknown, name: string): string | undefined {
    if (!headers || typeof headers !== 'object') return undefined;
    const h = headers as { get?: (k: string) => string | null } & Record<string, unknown>;
    if (typeof h.get === 'function') {
        const v = h.get(name);
        return typeof v === 'string' && v.trim() ? v.trim() : undefined;
    }
    for (const [k, v] of Object.entries(h)) {
        if (k.toLowerCase() === name && typeof v === 'string' && v.trim()) return v.trim();
    }
    return undefined;
}

/**
 * Mirrors Vercel AI SDK's `getRetryDelayInMs` (initial 2s, factor 2, honoring
 * `retry-after-ms` and `retry-after` when < 60s or < backoff).
 */
export function computeSdkRetryDelayMs(error: unknown, failureCount: number, now = Date.now(), initialDelayMs = 2000, backoffFactor = 2): number {
    const backoff = Math.round(initialDelayMs * backoffFactor ** Math.max(0, failureCount - 1));
    const rec = error && typeof error === 'object' ? (error as Record<string, unknown>) : undefined;
    const headers = rec?.responseHeaders ?? (rec?.cause && typeof rec.cause === 'object' ? (rec.cause as Record<string, unknown>).responseHeaders : undefined);
    let ms: number | undefined;
    const rawMs = headerValue(headers, 'retry-after-ms');
    if (rawMs !== undefined) {
        const n = Number(rawMs);
        if (Number.isFinite(n)) ms = n;
    }
    const rawSec = headerValue(headers, 'retry-after');
    if (ms === undefined && rawSec !== undefined) {
        const n = Number(rawSec);
        if (Number.isFinite(n)) {
            ms = n * 1000;
        } else {
            const at = Date.parse(rawSec);
            if (Number.isFinite(at)) ms = at - now;
        }
    }
    if (ms !== undefined && Number.isFinite(ms) && ms >= 0 && (ms < 60_000 || ms < backoff)) {
        return Math.round(ms);
    }
    return backoff;
}

function isAbortLike(error: unknown): boolean {
    if (!error || typeof error !== 'object') return false;
    const name = (error as { name?: unknown }).name;
    return name === 'AbortError' || name === 'ResponseAborted' || name === 'TimeoutError';
}

function isSdkRetryableError(error: unknown): boolean {
    if (!(error instanceof Error)) return false;
    if (APICallError.isInstance(error)) return error.isRetryable === true;
    const rec = error as unknown as Record<string, unknown>;
    return rec.isRetryable === true;
}

/**
 * Wraps a LanguageModel's `doStream` so Vercel AI SDK's internal retry loop
 * (`maxRetries`, default 2) notifies `onRetry` IMMEDIATELY before the SDK
 * sleeps through its exponential backoff delay.
 */
export function withStreamRetryObserver<T extends LanguageModel>(
    model: T,
    opts: {
        maxRetries?: number;
        onRetry: (obs: StreamRetryObservation) => void;
        /** Recheck the provider even on the next step after a long-running tool. */
        canStream?: () => boolean;
        /** Optional, cancellable wait before returning a retryable failure to the SDK. */
        beforeRetry?: (error: unknown, consecutiveFailures: number) => Promise<void>;
        now?: () => number;
    }
): T {
    if (!model || typeof model !== 'object' || typeof (model as { doStream?: unknown }).doStream !== 'function') {
        return model;
    }
    const maxRetries = opts.maxRetries ?? 2;
    if (maxRetries <= 0 && !opts.canStream) return model;
    const nowFn = opts.now ?? Date.now;
    let consecutiveFailures = 0;

    return new Proxy(model as object, {
        get(target, prop, receiver) {
            if (prop === 'doStream') {
                return async (...args: unknown[]) => {
                    if (opts.canStream && !opts.canStream()) throw new Error('Provider changed or disabled during turn');
                    const callOpts = args[0] as { abortSignal?: AbortSignal } | undefined;
                    try {
                        const res = await (target as { doStream: (...a: unknown[]) => Promise<unknown> }).doStream(...args);
                        consecutiveFailures = 0;
                        return res;
                    } catch (error) {
                        if (callOpts?.abortSignal?.aborted || isAbortLike(error)) {
                            consecutiveFailures = 0;
                            throw error;
                        }
                        if (isSdkRetryableError(error) && consecutiveFailures < maxRetries) {
                            consecutiveFailures++;
                            if (opts.beforeRetry) await opts.beforeRetry(error, consecutiveFailures);
                            const retryInMs = computeSdkRetryDelayMs(error, consecutiveFailures, nowFn());
                            const info = extractRetryErrorInfo(error);
                            try {
                                opts.onRetry({
                                    attempt: consecutiveFailures + 1,
                                    maxAttempts: maxRetries + 1,
                                    retryInMs,
                                    statusCode: info.statusCode,
                                    message: info.message,
                                    error,
                                });
                            } catch {
                                // Never let observer failure mask the upstream error.
                            }
                        } else {
                            consecutiveFailures = 0;
                        }
                        throw error;
                    }
                };
            }
            const value = Reflect.get(target, prop, receiver);
            return typeof value === 'function' ? value.bind(target) : value;
        },
    }) as T;
}

export function hasStreamingOutputForRetryClear(parts: ReadonlyArray<{ type?: string; text?: string }> | undefined): boolean {
    if (!Array.isArray(parts)) return false;
    for (const p of parts) {
        const t = p?.type ?? '';
        if (t === 'text' || t === 'output_text' || t === 'reasoning') {
            if (typeof p.text === 'string' && p.text.trim() !== '') return true;
        } else if (t.startsWith('tool-') || t === 'dynamic-tool' || t === 'file' || t === 'image' || t === 'output_image') {
            return true;
        }
    }
    return false;
}
