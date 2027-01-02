// Deliberately no 'aborted': an AbortError while the controller is still
// registered is one of our own aborts (steering, compaction restart), not a
// transport failure.
const STREAM_TERMINATION_MESSAGES = ['terminated', 'other side closed', 'socket hang up', 'premature close'];
// A cut body by Go's name (io.ErrUnexpectedEOF: the Go server, a relay or a
// gateway written in Go that passes its own error on) and OpenSSL's
// ("unexpected eof while reading"). A parser says the same words about a
// document that stops short, and that is no transport failure.
const UNEXPECTED_EOF = /\bunexpected eof\b/;
const PARSER_ERROR = /syntax ?error|json|xml|yaml|pars(?:e|ing)/;
const STREAM_TERMINATION_CODES = new Set(['UND_ERR_SOCKET', 'ECONNRESET', 'EPIPE', 'ERR_STREAM_PREMATURE_CLOSE']);

/**
 * True when a fetch body died underneath us (undici "terminated" and the
 * socket errors it wraps as `cause`). Walks the cause chain so the bare
 * TypeError at the top does not hide the ECONNRESET three levels down.
 */
export function isStreamTerminationError(error: unknown, depth = 0): boolean {
    if (!(error instanceof Error) || depth > 4) return false;
    const lower = (error.message || '').toLowerCase().trim();
    if (STREAM_TERMINATION_MESSAGES.some(m => lower.includes(m))) return true;
    if (UNEXPECTED_EOF.test(lower) && !PARSER_ERROR.test(lower)) return true;
    const code = (error as { code?: unknown }).code;
    if (typeof code === 'string' && STREAM_TERMINATION_CODES.has(code)) return true;
    return isStreamTerminationError((error as { cause?: unknown }).cause, depth + 1);
}
