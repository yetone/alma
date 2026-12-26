import { describe, expect, it } from 'vitest';
import { APICallError } from '@ai-sdk/provider';
import { MockLanguageModelV3 } from 'ai/test';
import {
    buildRetryClearPayload,
    buildRetryStatusPayload,
    computeSdkRetryDelayMs,
    extractRetryErrorInfo,
    hasStreamingOutputForRetryClear,
    sanitizeRetryMessage,
    withStreamRetryObserver,
    type StreamRetryObservation,
} from './retry-status';

describe('retry-status', () => {
    it('redacts secrets, strips retry wrappers, and condenses HTML error pages', () => {
        const raw =
            'AI_RetryError: Failed after 3 attempts. Last error: AI_APICallError: gateway failed Bearer eyJhbGciOiJIUzI1NiJ9.payload key=sk-secret123456789012';
        const clean = sanitizeRetryMessage(raw);
        expect(clean).not.toContain('eyJhbGciOiJIUzI1NiJ9');
        expect(clean).not.toContain('sk-secret123456789012');
        expect(clean).not.toContain('Failed after 3 attempts');
        expect(clean).not.toContain('AI_APICallError');

        const html = '<!DOCTYPE html><html><head><title>502 Bad Gateway</title></head><body><h1>502 Bad Gateway</h1></body></html>';
        expect(sanitizeRetryMessage(html)).toBe('502 Bad Gateway');
    });

    it('extracts statusCode and concise provider message across wrapped errors, 499, 500, timeout, and empty stream', () => {
        const err499 = Object.assign(new Error('Failed after 3 attempts. Last error: Client Closed Request'), {
            lastError: Object.assign(new Error('Client Closed Request'), {
                statusCode: 499,
                responseBody: JSON.stringify({ error: { message: 'upstream aborted' } }),
            }),
        });
        expect(extractRetryErrorInfo(err499)).toEqual({ statusCode: 499, message: 'upstream aborted' });

        const err500 = new APICallError({
            message: 'Internal Server Error',
            url: 'https://example.com/v1/chat/completions',
            requestBodyValues: {},
            statusCode: 500,
            responseBody: JSON.stringify({ error: { message: 'backend overloaded' } }),
            isRetryable: true,
        });
        expect(extractRetryErrorInfo(err500)).toEqual({ statusCode: 500, message: 'backend overloaded' });

        expect(extractRetryErrorInfo(new Error('LLM_EMPTY_STREAM'))).toEqual({ message: 'Empty response' });
        expect(extractRetryErrorInfo(new Error('STREAM_INACTIVITY_TIMEOUT'), { describeTimeout: () => 'no data for 60s' })).toEqual({
            message: 'Stream timed out (no data for 60s)',
        });
    });

    it('computes SDK retry delays respecting exponential backoff and Retry-After headers', () => {
        expect(computeSdkRetryDelayMs({}, 1)).toBe(2000);
        expect(computeSdkRetryDelayMs({}, 2)).toBe(4000);
        expect(computeSdkRetryDelayMs({ responseHeaders: { 'retry-after-ms': '750' } }, 1)).toBe(750);
        expect(computeSdkRetryDelayMs({ responseHeaders: { 'retry-after': '5' } }, 1)).toBe(5000);
    });

    it('observes inner SDK doStream retries immediately before backoff and resets after success', async () => {
        const observed: StreamRetryObservation[] = [];
        let calls = 0;
        const fakeModel = {
            specificationVersion: 'v3',
            provider: 'test',
            modelId: 'm1',
            doStream: async () => {
                calls++;
                if (calls === 1) {
                    throw new APICallError({
                        message: 'Internal Server Error',
                        url: 'https://example.com',
                        requestBodyValues: {},
                        statusCode: 500,
                        isRetryable: true,
                    });
                }
                if (calls === 2) {
                    throw new APICallError({
                        message: 'Too Many Requests',
                        url: 'https://example.com',
                        requestBodyValues: {},
                        statusCode: 429,
                        responseHeaders: { 'retry-after': '3' },
                        isRetryable: true,
                    });
                }
                return { stream: {} };
            },
        } as any;

        const wrapped = withStreamRetryObserver(fakeModel, {
            maxRetries: 2,
            onRetry: obs => observed.push(obs),
        });

        await expect(wrapped.doStream({})).rejects.toThrow('Internal Server Error');
        await expect(wrapped.doStream({})).rejects.toThrow('Too Many Requests');
        await expect(wrapped.doStream({})).resolves.toEqual({ stream: {} });

        expect(observed).toHaveLength(2);
        expect(observed[0]).toMatchObject({ attempt: 2, maxAttempts: 3, statusCode: 500, retryInMs: 2000 });
        expect(observed[1]).toMatchObject({ attempt: 3, maxAttempts: 3, statusCode: 429, retryInMs: 3000 });

        // After success, failure count resets for the next step.
        calls = 0;
        await expect(wrapped.doStream({})).rejects.toThrow('Internal Server Error');
        expect(observed).toHaveLength(3);
        expect(observed[2]).toMatchObject({ attempt: 2, maxAttempts: 3, statusCode: 500, retryInMs: 2000 });
    });

    it.each([0, 2])('rechecks the route after a tool even with maxRetries=%i', async maxRetries => {
        let enabled = true;
        let requests = 0;
        const model = new MockLanguageModelV3({
            doStream: async () => {
                requests++;
                throw new Error('request reached provider');
            },
        });
        const observed = withStreamRetryObserver(model, { maxRetries, canStream: () => enabled, onRetry: () => {} });
        await expect(observed.doStream({ prompt: [] })).rejects.toThrow('request reached provider');
        enabled = false;
        await expect(observed.doStream({ prompt: [] })).rejects.toThrow('Provider changed or disabled');
        expect(requests).toBe(1);
    });

    it('parks only an SDK retry and never starts a request on its own', async () => {
        const events: string[] = [];
        const failure = Object.assign(new Error('offline'), { isRetryable: true, statusCode: 503 });
        const model = new MockLanguageModelV3({
            doStream: async () => {
                events.push('request');
                throw failure;
            },
        });
        const observed = withStreamRetryObserver(model, {
            maxRetries: 1,
            beforeRetry: async (error, index) => {
                expect(error).toBe(failure);
                await Promise.resolve();
                events.push('gate ' + index);
            },
            onRetry: () => events.push('retry'),
        });
        await expect(observed.doStream({ prompt: [] })).rejects.toBe(failure);
        await expect(observed.doStream({ prompt: [] })).rejects.toBe(failure);
        expect(events).toEqual(['request', 'gate 1', 'retry', 'request']);
    });

    it('builds wire payloads matching Go schema and detects output that clears retry state', () => {
        const p = buildRetryStatusPayload({
            threadId: 't1',
            attempt: 2,
            maxAttempts: 3,
            statusCode: 499,
            message: 'upstream closed',
            retryInMs: 2500,
            layer: 'request',
            now: 1_700_000_000_000,
        });
        expect(p).toEqual({
            threadId: 't1',
            attempt: 2,
            maxAttempts: 3,
            statusCode: 499,
            message: 'upstream closed',
            retryInMs: 2500,
            retryAtMs: 1_700_000_002_500,
            layer: 'request',
        });
        expect(buildRetryClearPayload('t1')).toEqual({ threadId: 't1', clear: true });

        expect(hasStreamingOutputForRetryClear([])).toBe(false);
        expect(hasStreamingOutputForRetryClear([{ type: 'text', text: '   ' }])).toBe(false);
        expect(hasStreamingOutputForRetryClear([{ type: 'text', text: 'hi' }])).toBe(true);
        expect(hasStreamingOutputForRetryClear([{ type: 'reasoning', text: 'thinking' }])).toBe(true);
        expect(hasStreamingOutputForRetryClear([{ type: 'tool-Bash' }])).toBe(true);
    });
});
