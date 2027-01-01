/**
 * A large widget's HTML left out of the replayed history.
 *
 * widgetRenderer's input is the page itself, so every later request of the
 * thread carried it again as the call's arguments. `alma send widget` takes a
 * file of up to 2 MB: one card of 1.1 million characters was over the
 * 1,048,576 a provider takes in one string (HTTP 400
 * string_above_max_length), and no later message in the thread got an answer.
 *
 * In what the model reads (buildEffectiveMessages), such a call keeps its
 * title, description, card id and version, and its result; the HTML reads as
 * a note that says where the stored one is. The stored message, which the
 * clients draw, is not touched. The rule looks at the call alone, so every
 * request sends the same bytes and the prompt cache holds.
 *
 * Mirrored in server-go/internal/compaction/widgethistory.go.
 */
import type { UIMessage } from 'ai';

/** The longest arguments a replayed widget keeps whole, in characters as sent (JSON, escapes included). */
export const WIDGET_INPUT_MAX_CHARS = 64 * 1024;

export function omittedWidgetHtmlNote(chars: number, toolCallId: string): string {
    return `[Widget HTML left out of the history to save context: ${chars} chars. The user still sees the widget in full. To read or change it, take the HTML of tool call ${toolCallId} from \`alma thread messages "$ALMA_THREAD_ID" --json\` (add a limit and --offset for older messages), saved to a file. Never send this note as a widget's html.]`;
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any
function withoutLargeHtml(part: any): any {
    if (part?.type !== 'tool-widgetRenderer' && !(part?.type === 'dynamic-tool' && part.toolName === 'widgetRenderer')) return part;
    let out = part;
    // A call that failed validation has its input in rawInput.
    for (const key of ['input', 'rawInput']) {
        const input = part[key];
        if (!input || typeof input !== 'object' || typeof input.html !== 'string') continue;
        if (JSON.stringify(input).length <= WIDGET_INPUT_MAX_CHARS) continue;
        out = { ...out, [key]: { ...input, html: omittedWidgetHtmlNote(input.html.length, String(part.toolCallId ?? '')) } };
    }
    return out;
}

/** The messages with each large widget's HTML as a note; a message without one is the same object. */
export function withoutLargeWidgetHtml(messages: UIMessage[]): UIMessage[] {
    return messages.map(m => {
        if (m.role !== 'assistant' || !Array.isArray(m.parts)) return m;
        const parts = m.parts.map(withoutLargeHtml);
        return parts.some((p, i) => p !== m.parts[i]) ? { ...m, parts } : m;
    });
}
