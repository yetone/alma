/**
 * A provider's customHeaders column stores a JSON string, and every reader
 * JSON.parse()s it. The settings UI sends that string, but API callers
 * naturally send an object (`{"x-opencode-session": "..."}`) — bound as-is
 * into the text column, that crashed the write with better-sqlite3's
 * "Too few parameter values were provided" and POST /api/providers 500'd.
 * Normalize at the write boundary: objects become their JSON string,
 * strings and null pass through, anything else is rejected clearly.
 */
export function normalizeProviderCustomHeaders(value: unknown): string | null {
    if (value === null || value === undefined) return null;
    if (typeof value === 'string') return value;
    if (typeof value === 'object' && !Array.isArray(value)) {
        const headers: Record<string, string> = {};
        for (const [key, headerValue] of Object.entries(value as Record<string, unknown>)) {
            if (typeof headerValue !== 'string') {
                throw new Error(`customHeaders["${key}"] must be a string`);
            }
            headers[key] = headerValue;
        }
        return JSON.stringify(headers);
    }
    throw new Error('customHeaders must be a JSON string or an object of header name/value strings');
}
