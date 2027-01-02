import { describe, expect, it } from 'vitest';
import { isStreamTerminationError } from './stream-termination';

describe('isStreamTerminationError', () => {
    it('matches the bare undici body termination', () => {
        expect(isStreamTerminationError(new TypeError('terminated'))).toBe(true);
    });

    it('finds the socket error buried in the cause chain', () => {
        const socket = Object.assign(new Error('other side closed'), { code: 'UND_ERR_SOCKET' });
        const outer = new TypeError('fetch body failed');
        (outer as { cause?: unknown }).cause = new Error('wrapped', { cause: socket });
        expect(isStreamTerminationError(outer)).toBe(true);
    });

    it('matches by code when the message says nothing', () => {
        expect(isStreamTerminationError(Object.assign(new Error('read'), { code: 'ECONNRESET' }))).toBe(true);
    });

    it("matches a cut body by Go's and OpenSSL's names", () => {
        expect(isStreamTerminationError(new Error('unexpected EOF'))).toBe(true);
        expect(isStreamTerminationError(new Error('read response body: unexpected EOF'))).toBe(true);
        expect(isStreamTerminationError(new Error('error:0A000126:SSL routines::unexpected eof while reading'))).toBe(true);
        expect(isStreamTerminationError(new Error('wrapped', { cause: new Error('unexpected EOF') }))).toBe(true);
    });

    it('leaves a document that stops short to its parser', () => {
        for (const message of [
            'unexpected end of JSON input',
            'Unexpected end of JSON input',
            'invalid JSON in tool input: unexpected EOF',
            'XML syntax error on line 1: unexpected EOF',
            'SyntaxError: unexpected EOF while parsing',
            'EOF',
        ]) {
            expect(isStreamTerminationError(new Error(message)), message).toBe(false);
        }
    });

    it('leaves aborts, model errors and non-errors alone', () => {
        expect(isStreamTerminationError(new DOMException('This operation was aborted', 'AbortError'))).toBe(false);
        expect(isStreamTerminationError(new Error('Invalid request: messages[0] is empty'))).toBe(false);
        expect(isStreamTerminationError('terminated')).toBe(false);
        expect(isStreamTerminationError(null)).toBe(false);
    });

    it('stops walking a cyclic cause chain', () => {
        const e = new Error('boom');
        (e as { cause?: unknown }).cause = e;
        expect(isStreamTerminationError(e)).toBe(false);
    });
});
