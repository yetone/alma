/**
 * Thin cold-start handoff for an ACP agent runtime that owns its context (DSH).
 *
 * A fresh ACP session receives the whole thread flattened into one prompt
 * (acp-replay-budget.ts). That replays every earlier turn to an agent that
 * keeps its own session, and when the replayed history is long it duplicates
 * context and delays the first token. Instead, a fresh DSH session gets a
 * small deterministic handoff: thread goal, last conclusion, recent turns,
 * key paths and the current user message with its attachments/references.
 * A resumed session (session/resume or session/load) already holds the
 * conversation and keeps only the current user message.
 *
 * go-bridge(thin-handoff): server-go/internal/acpsession/thinhandoff.go is
 * the Go twin; keep the text format in sync.
 */
import type { ModelMessage } from 'ai';
import { isAgyCommand } from './acp-launch';
import { acpReplayBudgetBytes, acpReplayBudgetTokens, boundAcpReplayMessages } from './acp-replay-budget';
import type { AcpSessionTurnState } from './acp-session-manager';
import { MAX_THIN_HANDOFF_CP, clipCodePoints, codePointLength } from './acp-thin-envelope';
import { agentCapabilityProfileFor } from './agent-capability-profile';

export interface ThinHandoffOptions {
    threadTitle?: string | null;
    /** Max Unicode code points of any one excerpt. */
    clip?: number;
    /** Hard Unicode code-point cap for the entire `<handoff>...</handoff>` block (defaults to 2400). */
    maxCodePoints?: number;
}

const DEFAULT_CLIP = 600;

function clipText(text: string, n: number): string {
    const t = text.replace(/\s+/g, ' ').trim();
    return clipCodePoints(t, n);
}

/** Extract ONLY plain text parts from user/assistant messages; never serialize tool calls or tool results JSON. */
function contentText(content: unknown): string {
    if (typeof content === 'string') return content;
    if (!Array.isArray(content)) return '';
    const parts: string[] = [];
    for (const part of content) {
        if (part && typeof part === 'object' && (part as { type?: unknown }).type === 'text' && typeof (part as { text?: unknown }).text === 'string') {
            parts.push((part as { text: string }).text);
        }
    }
    return parts.join('\n');
}

function keyPaths(text: string): string[] {
    const out: string[] = [];
    const re = /(?:~)?\/[A-Za-z0-9._@%+\-/]+|[A-Za-z]:\\[A-Za-z0-9._@%+\\\-]+/g;
    for (const m of text.matchAll(re)) {
        const p = m[0].replace(/[.,;:)]+$/, '');
        if (p.length < 4 || out.includes(p)) continue;
        out.push(clipCodePoints(p, 160));
    }
    return out.slice(-6);
}

function assembleBoundedHandoff(
    header: string[],
    goal: string,
    conclusion: string,
    recent: string[],
    paths: string[],
    footer: string[],
    maxCp: number
): string {
    const build = (g: string, c: string, r: string[], p: string[]) => {
        const lines = [...header];
        if (g) lines.push(`Goal: ${g}`);
        if (c) lines.push(`Last conclusion: ${c}`);
        if (r.length) lines.push('Recent turns (bounded):', ...r);
        if (p.length) lines.push('Key paths:', ...p.map(x => `- ${x}`));
        lines.push(...footer);
        return lines.join('\n');
    };

    let curRecent = [...recent];
    let curPaths = [...paths];
    let curConclusion = conclusion;
    let curGoal = goal;

    let out = build(curGoal, curConclusion, curRecent, curPaths);
    if (codePointLength(out) <= maxCp) return out;

    // 1) Drop oldest recent turns first.
    while (curRecent.length > 0 && codePointLength(out) > maxCp) {
        curRecent.shift();
        out = build(curGoal, curConclusion, curRecent, curPaths);
    }
    // 2) Drop oldest key paths.
    while (curPaths.length > 0 && codePointLength(out) > maxCp) {
        curPaths.shift();
        out = build(curGoal, curConclusion, curRecent, curPaths);
    }
    // 3) Trim conclusion to fit remaining budget.
    if (curConclusion && codePointLength(out) > maxCp) {
        const overhead = codePointLength(build(curGoal, '', [], [])) + codePointLength('Last conclusion: \n');
        const avail = maxCp - overhead;
        curConclusion = avail >= 16 ? clipCodePoints(curConclusion, avail) : '';
        out = build(curGoal, curConclusion, [], []);
    }
    // 4) Trim goal if still over budget.
    if (curGoal && codePointLength(out) > maxCp) {
        const overhead = codePointLength(build('', '', [], [])) + codePointLength('Goal: \n');
        const avail = maxCp - overhead;
        curGoal = avail >= 16 ? clipCodePoints(curGoal, avail) : '';
        out = build(curGoal, '', [], []);
    }
    if (codePointLength(out) <= maxCp) return out;
    // Extreme fallback when caller passes a tiny custom maxCodePoints.
    const closing = '\n</handoff>';
    const bodyBudget = Math.max(1, maxCp - codePointLength(closing));
    return `${clipCodePoints(out, bodyBudget)}${closing}`;
}

/** The deterministic handoff text for the history before the latest user message (strictly <= 2400 code points, zero tool JSON). */
export function thinHandoffText(messages: readonly ModelMessage[], options: ThinHandoffOptions = {}): string {
    const clip = options.clip ?? DEFAULT_CLIP;
    const maxCp = options.maxCodePoints ?? MAX_THIN_HANDOFF_CP;
    const latestUser = [...messages].reverse().findIndex(m => m.role === 'user');
    const end = latestUser >= 0 ? messages.length - 1 - latestUser : messages.length;
    // Exclude tool-role messages completely so historical tool args/results JSON never leaks into handoff.
    const prior = messages.slice(0, Math.max(0, end)).filter(m => m.role === 'user' || m.role === 'assistant');
    const users = prior.filter(m => m.role === 'user');
    const assistants = prior.filter(m => m.role === 'assistant');
    const goal = clipText(options.threadTitle?.trim() || (users.length ? contentText(users[users.length - 1].content) : ''), 160);
    const conclusion = assistants.length ? clipText(contentText(assistants[assistants.length - 1].content), clip) : '';
    const recent: string[] = [];
    for (const m of prior.slice(-6)) {
        const text = clipText(contentText(m.content), Math.min(240, clip));
        if (text) recent.push(`- ${m.role}: ${text}`);
    }
    const joined = prior.map(m => contentText(m.content)).join('\n');
    const paths = keyPaths(joined);
    const header = [
        '<handoff>',
        'A fresh agent session starts on this Alma thread.',
        'Continue from the current user message below; your own session keeps the context from here.',
    ];
    const footer = [
        'Constraints: stay within the task and its scope; use your own skills, MCP tools and memory discovery; ask the user only for decisions that are theirs; when done, report what you ran and what showed.',
        '</handoff>',
    ];
    return assembleBoundedHandoff(header, goal, conclusion, recent, paths, footer, maxCp);
}

/** Keep ONLY the current (latest) user turn with its original text and attachments verbatim (0 historical replay). */
export function currentUserTurnModelMessages(messages: readonly ModelMessage[]): ModelMessage[] {
    for (let i = messages.length - 1; i >= 0; i--) {
        if (messages[i].role === 'user') return [messages[i]];
    }
    return messages.length > 0 ? [messages[messages.length - 1]] : [];
}

/** Replace the flattened history with the thin handoff + the latest user message. */
export function thinHandoffModelMessages(messages: readonly ModelMessage[], options: ThinHandoffOptions = {}): ModelMessage[] {
    const leading: ModelMessage[] = [];
    for (const m of messages) {
        if (m.role === 'system' && leading.length === messages.indexOf(m)) leading.push(m);
        else break;
    }
    const lastUserIndex = [...messages].reverse().findIndex(m => m.role === 'user');
    if (lastUserIndex < 0) {
        const fallback = messages.slice(-1);
        return fallback.length ? fallback : messages.slice(0, 0);
    }
    const index = messages.length - 1 - lastUserIndex;
    const latest = messages[index];
    const handoff = thinHandoffText(messages, options);
    const content = latest.content;
    let combined: ModelMessage['content'];
    if (typeof content === 'string') combined = `${handoff}\n\n--- Current user message ---\n${content}`;
    else if (Array.isArray(content)) combined = [{ type: 'text', text: handoff }, ...content] as ModelMessage['content'];
    else combined = handoff;
    const result: ModelMessage[] = [...leading, { role: 'user', content: combined } as ModelMessage];
    // Non-system leading content (rare): keep the current user message only.
    return result;
}

export interface AcpTurnReplayOptions {
    acpCommand?: string | null;
    sessionState: AcpSessionTurnState;
    streamCallIndex?: number;
    threadTitle?: string | null;
    contextWindow?: number;
    systemPrompt?: string;
    /** Feature flag `chat.dshThinPrompt` (defaults to true for DSH; false reverts to legacy bounded replay). */
    dshThinEnabled?: boolean;
}

export interface AcpTurnReplaySelection {
    messages: ModelMessage[];
    mode: 'thin-handoff' | 'current-turn-only' | 'bounded' | 'passthrough';
    omittedMessages: number;
    clippedParts: number;
}

/**
 * Choose the message list handed to an ACP provider for this turn.
 *
 * For a thin-handoff runtime (DSH) when `dshThinEnabled !== false`:
 * - Cold start or resume->fresh fallback on the first stream call
 *   (`sessionState === 'fresh'` and `streamCallIndex === 0`): send 1 bounded
 *   thin handoff (<= 2400 code points, zero historical tool JSON) + current
 *   user message with all attachments intact.
 * - Normal resumed or reused session (or continuation calls): send ONLY the
 *   current user turn (0 historical messages replayed, never `<handoff>`).
 * For legacy ACP runtimes (or when `dshThinEnabled === false`), bound the
 * replay history to the context/byte budget as before.
 */
export function selectAcpTurnMessages(messages: readonly ModelMessage[], options: AcpTurnReplayOptions): AcpTurnReplaySelection {
    const profile = agentCapabilityProfileFor({
        command: options.acpCommand,
        acpCommand: options.acpCommand,
    });
    const isFirstCall = (options.streamCallIndex ?? 0) === 0;
    if (profile.replay === 'thin-handoff' && options.dshThinEnabled !== false) {
        if (isFirstCall && options.sessionState === 'fresh') {
            return {
                messages: thinHandoffModelMessages(messages, { threadTitle: options.threadTitle }),
                mode: 'thin-handoff',
                omittedMessages: 0,
                clippedParts: 0,
            };
        }
        return {
            messages: currentUserTurnModelMessages(messages),
            mode: 'current-turn-only',
            omittedMessages: 0,
            clippedParts: 0,
        };
    }

    const replay = boundAcpReplayMessages(messages as ModelMessage[], {
        maxTokens: acpReplayBudgetTokens(options.contextWindow),
        maxBytes: acpReplayBudgetBytes(isAgyCommand(options.acpCommand), options.systemPrompt),
    });
    return {
        messages: replay.messages,
        mode: replay.messages !== messages ? 'bounded' : 'passthrough',
        omittedMessages: replay.omittedMessages,
        clippedParts: replay.clippedParts,
    };
}
