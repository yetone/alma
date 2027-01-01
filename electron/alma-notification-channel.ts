// Inline hidden channel the model uses to hand us a one-line task overview for
// the desktop notification. The model is instructed (see <notification_protocol>
// in the system prompt) to end every reply with a single
// `<alma_notification>…</alma_notification>` block; we strip it from everything
// the user sees / we persist and surface its content as the notification body.
// Literal tags inside JSON strings are data, not the hidden channel.
export const ALMA_NOTIFICATION_OPEN = '<alma_notification>';
export const ALMA_NOTIFICATION_CLOSE = '</alma_notification>';

// A notification body is one or two sentences. An opening tag whose closing
// tag is not within this many characters is the tag's name written in the
// reply, not the channel, and stays as text. The rule only looks at the text
// itself, so the visible output still never shrinks while it streams: the part
// after an open tag is held back until the close arrives (stripped) or this
// many characters pass without one (shown), and neither can change later.
const ALMA_NOTIFICATION_MAX_BODY = 1000;

// "`<alma_notification>`": the tag's name quoted in the reply, never the
// channel, which the model writes as a bare block.
function isQuotedAlmaTag(text: string, openIdx: number): boolean {
    return openIdx > 0 && text[openIdx - 1] === '`';
}

// Track double-quoted JSON strings without needing the whole document to be
// valid yet: streaming passes cumulative prefixes to this module. A quote
// starts a JSON string only at a JSON string boundary (the start of the reply
// or after `{`, `[`, `,`, `:`), so ordinary prose quotes such as `5"` cannot
// swallow a real trailing notification.
interface JsonStringState {
    inString: boolean;
    escaped: boolean;
    prevNonWhitespace: string;
}

function isJsonStringStart(prevNonWhitespace: string): boolean {
    return prevNonWhitespace === '' || prevNonWhitespace === '{' || prevNonWhitespace === '[' || prevNonWhitespace === ',' || prevNonWhitespace === ':';
}

function isJsonWhitespace(ch: string): boolean {
    return ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r';
}

function advanceJsonStringState(state: JsonStringState, text: string, start: number, end: number): void {
    for (let i = start; i < end; i++) {
        const ch = text[i];
        if (state.inString) {
            if (state.escaped) {
                state.escaped = false;
            } else if (ch === '\\') {
                state.escaped = true;
            } else if (ch === '"') {
                state.inString = false;
                state.prevNonWhitespace = ch;
            }
            continue;
        }
        if (ch === '"' && isJsonStringStart(state.prevNonWhitespace)) {
            state.inString = true;
            state.escaped = false;
            continue;
        }
        if (!isJsonWhitespace(ch)) state.prevNonWhitespace = ch;
    }
}

/**
 * Drop the longest suffix of `text[from:]` that is a *proper prefix* of the
 * opening tag, so a partially-arrived "<alma_no" never flashes on screen during
 * streaming. A literal "<" that never grows into the tag is revealed on the
 * next tick once it diverges from the opening tag. Partial tags inside quoted /
 * JSON string data stay as written.
 */
function withholdPartialAlmaTagSuffix(text: string, from: number, state: JsonStringState): string {
    const maxLen = Math.min(text.length - from, ALMA_NOTIFICATION_OPEN.length - 1);
    for (let n = maxLen; n > 0; n--) {
        const suffixStart = text.length - n;
        if (!ALMA_NOTIFICATION_OPEN.startsWith(text.slice(suffixStart))) continue;
        advanceJsonStringState(state, text, from, suffixStart);
        if (state.inString || isQuotedAlmaTag(text, suffixStart)) {
            return text.slice(from);
        }
        return text.slice(from, suffixStart);
    }
    return text.slice(from);
}

/**
 * Streaming-safe stripper for the `<alma_notification>…</alma_notification>`
 * channel. Runs on the FULL cumulative text each streaming tick (UI parts carry
 * the whole text-so-far), so it is built to be:
 *  - monotonic: the visible output never shrinks between ticks (no flicker, and
 *    the length-diff delta tracker never sees a negative slice), and
 *  - partial-safe: a half-arrived opening tag is withheld until it either
 *    completes (then hidden) or diverges (then revealed); a half-arrived body /
 *    closing tag stays hidden because we hide everything past an unclosed open,
 *    except inside JSON strings, where the tag is literal data.
 * Returns the cleaned text plus the last fully-closed notification body found.
 */
export function stripAlmaNotification(text: string): { text: string; notification?: string } {
    const firstOpen = text.indexOf(ALMA_NOTIFICATION_OPEN);
    const state: JsonStringState = { inString: false, escaped: false, prevNonWhitespace: '' };
    if (firstOpen === -1) {
        // No complete opening tag anywhere. Only cost is withholding a possible
        // partial tag forming at the very tail — cheap, touches the last chars.
        const withheld = withholdPartialAlmaTagSuffix(text, 0, state);
        return withheld === text ? { text } : { text: withheld };
    }

    let out = '';
    let notification: string | undefined;
    let i = 0;
    let from = 0;
    for (;;) {
        const openIdx = text.indexOf(ALMA_NOTIFICATION_OPEN, from);
        if (openIdx === -1) {
            out += withholdPartialAlmaTagSuffix(text, i, state);
            break;
        }
        advanceJsonStringState(state, text, from, openIdx);
        const contentStart = openIdx + ALMA_NOTIFICATION_OPEN.length;
        if (state.inString || isQuotedAlmaTag(text, openIdx)) {
            advanceJsonStringState(state, text, openIdx, contentStart);
            from = contentStart;
            continue;
        }
        const closeIdx = text.indexOf(ALMA_NOTIFICATION_CLOSE, contentStart);
        if (closeIdx === -1 || closeIdx - contentStart > ALMA_NOTIFICATION_MAX_BODY) {
            if (text.length - contentStart > ALMA_NOTIFICATION_MAX_BODY) {
                // No close nearby: the name written in the reply (Discord: Ian).
                advanceJsonStringState(state, text, openIdx, contentStart);
                from = contentStart;
                continue;
            }
            // Opening tag arrived but body/close still streaming — hide the rest.
            out += text.slice(i, openIdx);
            break;
        }
        out += text.slice(i, openIdx);
        const body = text.slice(contentStart, closeIdx).trim();
        if (body) notification = body;
        i = from = closeIdx + ALMA_NOTIFICATION_CLOSE.length;
    }
    return notification ? { text: out, notification } : { text: out };
}

/**
 * Apply {@link stripAlmaNotification} across a message's text parts (and the
 * AttemptCompletion result). Other tool /
 * reasoning / other parts pass through by reference (so in-place mutations like
 * tool-duration annotation downstream still land); only changed text parts get
 * fresh objects. Returns the original `parts` reference when nothing changed so
 * callers can cheaply detect the common no-tag case.
 */
export function stripAlmaNotificationFromParts<T extends { type?: string; text?: unknown }>(
    parts: T[] | undefined
): { parts: T[] | undefined; notification?: string } {
    if (!Array.isArray(parts) || parts.length === 0) return { parts };
    let notification: string | undefined;
    let changed = false;
    const out = parts.map(part => {
        if (part?.type === 'text' && typeof part.text === 'string') {
            const res = stripAlmaNotification(part.text);
            if (res.notification) notification = res.notification;
            if (res.text !== part.text) {
                changed = true;
                return { ...part, text: res.text } as T;
            }
        } else if (part?.type === 'tool-AttemptCompletion') {
            // A turn that ends with AttemptCompletion often puts the tag inside
            // `result`, which every channel bridge sends as the reply. Cleaned in
            // place so the stored part stays the same object (see above).
            for (const key of ['input', 'output'] as const) {
                const holder = (part as Record<string, unknown>)[key] as { result?: unknown } | undefined;
                if (holder && typeof holder.result === 'string') {
                    const res = stripAlmaNotification(holder.result);
                    if (res.notification) notification = res.notification;
                    if (res.text !== holder.result) holder.result = res.text.trimEnd();
                }
            }
        }
        return part;
    });
    return { parts: changed ? out : parts, notification };
}
