/**
 * Debug logging for the Anthropic, Responses and Google LLM proxies.
 *
 * Request bodies hold the user's prompts and inline images, so by default the
 * proxies log only one cheap metadata line per request (model, stream, item
 * count) and never serialize the body. Set ALMA_PROXY_DEBUG=1 to also print
 * the body previews. The env var is read per call so tests can toggle it.
 */

export function proxyDebugEnabled(): boolean {
    return process.env.ALMA_PROXY_DEBUG === '1';
}

/** A one-line summary of a proxy request body; never serializes the body. */
export function proxyRequestSummary(body: unknown): string {
    const b = body as { model?: unknown; stream?: unknown; messages?: unknown; input?: unknown } | null | undefined;
    const parts = [`model=${typeof b?.model === 'string' && b.model ? b.model : '?'}`];
    if (typeof b?.stream === 'boolean') parts.push(`stream=${b.stream}`);
    if (Array.isArray(b?.messages)) parts.push(`messages=${b.messages.length}`);
    if (Array.isArray(b?.input)) parts.push(`input=${b.input.length}`);
    else if (typeof b?.input === 'string') parts.push('input=1');
    return parts.join(' ');
}

/** Log a body preview only when ALMA_PROXY_DEBUG=1. */
export function logProxyBody(tag: string, body: unknown, label = 'Request body', preview = 2000, pretty = false): void {
    if (!proxyDebugEnabled()) return;
    console.log(`[${tag}] ${label}:`, JSON.stringify(body, null, pretty ? 2 : undefined).slice(0, preview));
}
