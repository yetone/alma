/**
 * Native prompt optimization (POST /api/prompt/optimize): rewrites a draft
 * prompt in the composer to improve clarity, structure, specificity, and
 * actionability while preserving intent, language, and Alma inline tokens.
 */

export const PROMPT_OPTIMIZE_MAX_CHARS = 24_000;
export const PROMPT_OPTIMIZE_TIMEOUT_MS = 45_000;
export const PROMPT_OPTIMIZE_NO_MODEL = 'No model configured. Please configure a model in settings.';
export const PROMPT_OPTIMIZE_TIMEOUT_MESSAGE = 'The operation was aborted due to timeout';

const MAX_CONTEXT_TURNS = 4;
const MAX_CONTEXT_TURN_CHARS = 450;
const MAX_CONTEXT_TOTAL_CHARS = 1600;
const MAX_ATTACHMENTS = 12;
const MAX_ATTACHMENT_CHARS = 160;
const MAX_META_FIELD_CHARS = 120;

export type PromptOptimizeMode = 'chat' | 'herdr';

export interface PromptOptimizeInput {
    prompt: string;
    model?: string;
    threadId?: string;
    mode: PromptOptimizeMode;
    attachments?: string[];
    workspace?: string;
    agent?: string;
    stream?: boolean;
}

export interface PromptOptimizeTurn {
    role: 'user' | 'assistant';
    text: string;
}

const PROMPT_OPTIMIZE_BASE_INSTRUCTIONS = `You are a prompt optimizer. Rewrite the user's draft prompt so an AI assistant can execute it accurately with minimal ambiguity, while faithfully preserving the user's original intent, scope, and constraints.

Rules:
- Always output in the EXACT SAME LANGUAGE and register as the user's draft (Chinese in → Chinese out, English in → English out; preserve natural mixed-language phrasing).
- Match the user's tone and brevity: keep short, casual, or conversational drafts crisp and direct. NEVER pad with corporate or assistant filler, throat-clearing, or fake politeness (e.g., "please keep this carefully in mind as you work on it", "make sure to thoroughly consider").
- For complex or multi-part engineering, research, or analysis drafts, organize cleanly (e.g., goal, key constraints, expected deliverable, verification) ONLY when it improves clarity — NEVER invent unstated requirements, add speculative scope, or drop any user constraint.
- Preserve ALL special tokens, chips, references, commands, code, and literals VERBATIM — never alter, translate, drop, or escape:
  - Alma skill chips: <skill-name>
  - Alma inline reference tokens: @[label](alma://...)
  - Mentions and skills: @file, @path, @agent, $skill
  - Slash commands: /command and their arguments
  - File paths, URLs, code blocks, inline code, CLI flags, numbers, error messages, and symbol names
- When background context blocks (<conversation_context>, <attachments>, <workspace_context>) are provided alongside <draft_prompt>, use them ONLY to resolve ambiguous references/pronouns and match conversation tone. Rewrite ONLY the draft inside <draft_prompt> — NEVER answer or continue the conversation, and NEVER parrot background context that is already clear.
- Do NOT answer, fulfill, or converse with the prompt — only rewrite the prompt itself.
- Output ONLY the optimized prompt text — no preamble ("Sure, here is..."), no meta-commentary, no XML wrapper tags (<draft_prompt>, etc.), no added wrapping quotes, and no outer markdown code fence unless the original draft itself starts with one.`;

const PROMPT_OPTIMIZE_HERDR_SUFFIX = `
- Target context: this prompt will be sent to a coding agent working in a repository workspace; keep instructions direct, concrete, and engineering-focused.`;

export function promptOptimizeInstructions(mode: PromptOptimizeMode = 'chat'): string {
    return mode === 'herdr' ? PROMPT_OPTIMIZE_BASE_INSTRUCTIONS + PROMPT_OPTIMIZE_HERDR_SUFFIX : PROMPT_OPTIMIZE_BASE_INSTRUCTIONS;
}

function clipCodePoints(s: string, maxChars: number): string {
    if (maxChars <= 0) return '';
    const chars = Array.from(s);
    if (chars.length <= maxChars) return s;
    if (maxChars === 1) return '…';
    return chars.slice(0, maxChars - 1).join('').trim() + '…';
}

function cleanSingleLine(s: string, maxChars: number): string {
    const collapsed = s.trim().replace(/\s+/g, ' ');
    if (!collapsed) return '';
    return clipCodePoints(collapsed, maxChars);
}

/** Validates and normalizes POST /api/prompt/optimize request body; null when prompt is missing or blank. */
export function promptOptimizeInput(body: unknown): PromptOptimizeInput | null {
    if (!body || typeof body !== 'object' || Array.isArray(body)) return null;
    const raw = body as {
        prompt?: unknown;
        model?: unknown;
        threadId?: unknown;
        mode?: unknown;
        attachments?: unknown;
        workspace?: unknown;
        agent?: unknown;
        stream?: unknown;
    };
    if (typeof raw.prompt !== 'string') return null;
    const trimmed = raw.prompt.trim();
    if (!trimmed) return null;
    const prompt = trimmed.length > PROMPT_OPTIMIZE_MAX_CHARS ? trimmed.slice(0, PROMPT_OPTIMIZE_MAX_CHARS) : trimmed;
    const model = typeof raw.model === 'string' && raw.model.trim() ? raw.model.trim() : undefined;
    const threadId = typeof raw.threadId === 'string' && raw.threadId.trim() ? raw.threadId.trim() : undefined;
    const mode: PromptOptimizeMode = raw.mode === 'herdr' ? 'herdr' : 'chat';

    let attachments: string[] | undefined;
    if (Array.isArray(raw.attachments) && raw.attachments.length > 0) {
        const parsed: string[] = [];
        for (const item of raw.attachments) {
            if (typeof item !== 'string') continue;
            const cleaned = cleanSingleLine(item, MAX_ATTACHMENT_CHARS);
            if (!cleaned) continue;
            parsed.push(cleaned);
            if (parsed.length >= MAX_ATTACHMENTS) break;
        }
        if (parsed.length > 0) attachments = parsed;
    }

    const workspace = typeof raw.workspace === 'string' ? cleanSingleLine(raw.workspace, MAX_META_FIELD_CHARS) || undefined : undefined;
    const agent = typeof raw.agent === 'string' ? cleanSingleLine(raw.agent, MAX_META_FIELD_CHARS) || undefined : undefined;
    const stream = raw.stream === true ? true : undefined;

    const out: PromptOptimizeInput = { prompt, model, threadId, mode };
    if (attachments) out.attachments = attachments;
    if (workspace) out.workspace = workspace;
    if (agent) out.agent = agent;
    if (stream) out.stream = stream;
    return out;
}

const HIDDEN_CTX_BLOCKS =
    /<appshot\b[^>]*>[\s\S]*?<\/appshot>|<picked-element\b[^>]*>[\s\S]*?<\/picked-element>|<system-reminder\b[^>]*>[\s\S]*?<\/system-reminder>/gi;
const REASONING_TAG_TOKEN = /<(\/?)(?:think|thought|reasoning)\b[^>]*>/gi;
const DATA_URL_PATTERN = /\bdata:[a-z0-9.+/-]*(?:;[a-z0-9.=_-]+)*,[^\s<>)"'`]+/gi;
const PRIVATE_KEY_BLOCK = /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----/g;
const INLINE_SECRET_PATTERN =
    /\b(?:sk-(?:proj-|ant-)?[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16})\b|\bBearer\s+[A-Za-z0-9._~+/=-]{20,}/gi;
const MULTI_BLANK_LINES = /\n{3,}/g;

/**
 * Mirrors desktop-native's mzAttachedPath (mz_user.go) plus ~/ paths so
 * standalone non-image attachment paths (including paths with spaces, Windows
 * forward-slash paths, and UNC paths) never leak into optimizer context.
 */
function isStandaloneAttachmentPath(s: string): boolean {
    const t = s.trim();
    if (!t || /[\n\r\t<>"*?|`]|(?::\/\/)/.test(t)) return false;
    let rest = '';
    if (t.startsWith('\\\\')) {
        rest = t.slice(2);
    } else if (t.startsWith('~/')) {
        rest = t.slice(2);
    } else if (t.startsWith('/')) {
        rest = t.slice(1);
    } else if (t.length > 3 && /^[A-Za-z]:[\\/]/.test(t)) {
        rest = t.slice(3);
    } else {
        return false;
    }
    if (!/[\\/]/.test(rest) || t.endsWith('/') || t.endsWith('\\')) return false;
    const lastSep = Math.max(t.lastIndexOf('/'), t.lastIndexOf('\\'));
    if (lastSep < 0 || lastSep === t.length - 1) return false;
    const name = t.slice(lastSep + 1);
    if (!name || name.trim() !== name) return false;
    if (t.includes(' ')) {
        const dot = name.lastIndexOf('.');
        if (dot <= 0 || dot === name.length - 1 || name.slice(dot).includes(' ')) return false;
    }
    return true;
}

/** Removes <think>/<thought>/<reasoning> blocks including nested/unclosed blocks and stray closing tags. */
function stripReasoningTags(s: string): string {
    REASONING_TAG_TOKEN.lastIndex = 0;
    let depth = 0;
    let last = 0;
    let out = '';
    let m: RegExpExecArray | null;
    while ((m = REASONING_TAG_TOKEN.exec(s)) !== null) {
        if (depth === 0 && m.index > last) {
            out += s.slice(last, m.index);
        }
        if (m[1] === '/') {
            if (depth > 0) depth--;
        } else {
            depth++;
        }
        last = REASONING_TAG_TOKEN.lastIndex;
    }
    if (depth === 0 && last < s.length) {
        out += s.slice(last);
    }
    return out;
}

function cleanTurnText(raw: string): string {
    return stripReasoningTags(raw.replace(/\r\n/g, '\n').replace(HIDDEN_CTX_BLOCKS, ''))
        .replace(PRIVATE_KEY_BLOCK, '[REDACTED]')
        .replace(DATA_URL_PATTERN, '[data-url]')
        .replace(INLINE_SECRET_PATTERN, '[REDACTED]')
        .replace(MULTI_BLANK_LINES, '\n\n')
        .trim();
}

function sanitizeContextTag(s: string, tag: string): string {
    const needle = `</${tag}>`;
    if (!s.toLowerCase().includes(needle)) return s;
    const re = new RegExp(`</${tag}>`, 'gi');
    return s.replace(re, `</ ${tag}>`);
}

export interface StoredMessageLike {
    message?: unknown;
    metadata?: unknown;
}

/**
 * Extracts up to the last 4 user/assistant text turns from stored thread messages,
 * stripping reasoning/thinking and tool-call parts.
 */
export function extractPromptOptimizeTurns(rows: readonly StoredMessageLike[]): PromptOptimizeTurn[] {
    const turns: PromptOptimizeTurn[] = [];
    for (const row of rows) {
        if (!row) continue;
        const meta = row.metadata as { personalDuplicateOf?: unknown } | undefined;
        if (meta && meta.personalDuplicateOf) continue;
        const msg = row.message as { role?: unknown; parts?: unknown; content?: unknown } | undefined;
        if (!msg || typeof msg !== 'object') continue;
        const role = msg.role;
        if (role !== 'user' && role !== 'assistant') continue;

        let text = '';
        if (Array.isArray(msg.parts) && msg.parts.length > 0) {
            const chunks: string[] = [];
            for (const part of msg.parts) {
                if (!part || typeof part !== 'object') continue;
                const p = part as { type?: unknown; text?: unknown };
                if (p.type !== 'text' || typeof p.text !== 'string') continue;
                if (p.text.trim() && !isStandaloneAttachmentPath(p.text)) chunks.push(p.text);
            }
            text = chunks.join('\n');
        } else if (typeof msg.content === 'string' && !isStandaloneAttachmentPath(msg.content)) {
            text = msg.content;
        }

        const cleaned = cleanTurnText(text);
        if (!cleaned) continue;
        turns.push({ role, text: cleaned });
    }
    return turns.length > MAX_CONTEXT_TURNS ? turns.slice(-MAX_CONTEXT_TURNS) : turns;
}

/**
 * Formats up to the last 4 turns within the ~1,600-char budget, prioritizing
 * the most recent turns.
 */
export function formatPromptOptimizeConversationContext(turns: readonly PromptOptimizeTurn[]): string {
    if (!turns || turns.length === 0) return '';
    const filtered: PromptOptimizeTurn[] = [];
    for (const t of turns) {
        if (t.role !== 'user' && t.role !== 'assistant') continue;
        const txt = cleanTurnText(t.text);
        if (!txt) continue;
        filtered.push({ role: t.role, text: txt });
    }
    if (filtered.length === 0) return '';
    const recent = filtered.length > MAX_CONTEXT_TURNS ? filtered.slice(-MAX_CONTEXT_TURNS) : filtered;

    const lines: string[] = [];
    let used = 0;
    for (let i = recent.length - 1; i >= 0; i--) {
        const prefix = recent[i].role === 'assistant' ? 'Assistant: ' : 'User: ';
        const sepLen = lines.length > 0 ? 1 : 0;
        const remaining = MAX_CONTEXT_TOTAL_CHARS - used - sepLen - prefix.length;
        if (remaining < 24) break;
        const capChars = Math.min(MAX_CONTEXT_TURN_CHARS, remaining);
        const body = clipCodePoints(recent[i].text, capChars);
        const line = prefix + body;
        lines.push(line);
        used += sepLen + Array.from(line).length;
    }
    if (lines.length === 0) return '';
    lines.reverse();
    return sanitizeContextTag(lines.join('\n'), 'conversation_context');
}

/**
 * Constructs the user message sent to the optimizer LLM. When no background
 * context is present, returns input.prompt verbatim.
 */
export function buildPromptOptimizeUserMessage(
    input: Pick<PromptOptimizeInput, 'prompt' | 'attachments' | 'workspace' | 'agent'>,
    recentTurns: readonly PromptOptimizeTurn[] = []
): string {
    const sections: string[] = [];

    const conv = formatPromptOptimizeConversationContext(recentTurns);
    if (conv) {
        sections.push(`<conversation_context>\n${conv}\n</conversation_context>`);
    }
    if (input.attachments && input.attachments.length > 0) {
        const lines = input.attachments.map(att => `- ${sanitizeContextTag(att, 'attachments')}`);
        sections.push(`<attachments>\n${lines.join('\n')}\n</attachments>`);
    }
    if (input.workspace || input.agent) {
        const wsLines: string[] = [];
        if (input.workspace) wsLines.push(`Workspace: ${sanitizeContextTag(input.workspace, 'workspace_context')}`);
        if (input.agent) wsLines.push(`Agent: ${sanitizeContextTag(input.agent, 'workspace_context')}`);
        sections.push(`<workspace_context>\n${wsLines.join('\n')}\n</workspace_context>`);
    }

    if (sections.length === 0) {
        return input.prompt;
    }

    return [
        'Background context (use ONLY to disambiguate references/pronouns and match tone — do NOT answer, continue, or repeat this context):',
        '',
        ...sections.flatMap(sec => [sec, '']),
        '<draft_prompt>',
        input.prompt,
        '</draft_prompt>',
    ].join('\n');
}

const OUTER_FENCE_OPEN = /^```(?:markdown|md|text|txt|prompt)?[ \t]*\r?\n/i;
const OUTER_FENCE_CLOSE = /\r?\n```[ \t]*$/;
const INNER_FENCE_LINE = /(?:^|\r?\n)```/;
const PROMPT_WRAP_TAGS = ['draft_prompt', 'optimized_prompt'] as const;

function unwrapOuterPromptTag(text: string, origTrimmed: string): string {
    const lower = text.toLowerCase();
    const origLower = origTrimmed.toLowerCase();
    for (const tag of PROMPT_WRAP_TAGS) {
        const openTag = `<${tag}>`;
        const closeTag = `</${tag}>`;
        if (lower.startsWith(openTag) && lower.endsWith(closeTag) && !origLower.startsWith(openTag)) {
            const inner = text.slice(openTag.length, text.length - closeTag.length);
            if (!inner.toLowerCase().includes(closeTag)) {
                return inner.trim();
            }
        }
    }
    return text;
}

/** Cleans model output into field text: strips unwanted outer fence/tags/quotes, falls back to original if empty. */
export function promptOptimizeOutput(answer: string, original: string): string {
    let text = answer.trim();
    const origTrimmed = original.trim();

    // Only unwrap an outer markdown code fence when the original prompt did not
    // start with a fence AND the inner body has no fence markers (so prompts
    // containing multiple code blocks are never corrupted).
    if (!origTrimmed.startsWith('```')) {
        const openMatch = OUTER_FENCE_OPEN.exec(text);
        const closeMatch = OUTER_FENCE_CLOSE.exec(text);
        if (openMatch && closeMatch && openMatch[0].length <= closeMatch.index) {
            const inner = text.slice(openMatch[0].length, closeMatch.index);
            if (!INNER_FENCE_LINE.test(inner)) {
                text = inner.trim();
            }
        }
    }

    text = unwrapOuterPromptTag(text, origTrimmed);

    for (const [open, close] of [
        ['"', '"'],
        ['“', '”'],
        ['「', '」'],
        ["'", "'"],
    ]) {
        if (text.length >= 2 && text.startsWith(open) && text.endsWith(close) && !origTrimmed.startsWith(open)) {
            const inner = text.slice(open.length, text.length - close.length);
            if (!inner.includes(close)) {
                text = inner.trim();
            }
        }
    }

    return text || original;
}

export type PromptOptimizeStreamEvent =
    | { delta: string }
    | { done: true; prompt: string; model: string }
    | { error: string };

export interface PromptOptimizeStreamPartLike {
    type: string;
    text?: string;
    delta?: string;
    error?: unknown;
}

/**
 * Consumes an AI SDK fullStream iterable and emits PromptOptimizeStreamEvent
 * payloads (incremental deltas, cleaned final prompt, or error), stopping
 * immediately when aborted.
 */
export async function consumePromptOptimizeStream(opts: {
    fullStream: AsyncIterable<PromptOptimizeStreamPartLike>;
    originalPrompt: string;
    modelString: string;
    isAborted: () => boolean;
    isTimedOut: () => boolean;
    emit: (event: PromptOptimizeStreamEvent) => void;
}): Promise<void> {
    let rawText = '';
    let streamErr: unknown = null;
    for await (const part of opts.fullStream) {
        if (opts.isAborted()) return;
        if (part.type === 'text-delta') {
            const delta = part.text ?? part.delta ?? '';
            if (delta) {
                rawText += delta;
                opts.emit({ delta });
            }
        } else if (part.type === 'error' && streamErr === null) {
            streamErr = part.error;
        }
    }
    if (opts.isAborted()) return;
    if (opts.isTimedOut()) {
        opts.emit({ error: PROMPT_OPTIMIZE_TIMEOUT_MESSAGE });
        return;
    }
    if (streamErr !== null) {
        const errMsg = (streamErr as { message?: string })?.message || String(streamErr) || 'Failed to optimize prompt';
        opts.emit({ error: errMsg });
        return;
    }
    opts.emit({
        done: true,
        prompt: promptOptimizeOutput(rawText, opts.originalPrompt),
        model: opts.modelString,
    });
}

export interface ResolvePromptOptimizeModelDeps<M> {
    requestedModel?: string;
    threadId?: string;
    getToolModel: () => Promise<string | null | undefined>;
    getFallbackModel: (threadId: string, preferred?: string) => Promise<string | null | undefined>;
    loadModel: (providerId: string, modelId: string) => Promise<M | null>;
    parseModel: (raw: string) => { providerId: string; modelId: string } | null;
}

/**
 * Resolves the model for prompt optimization:
 * 1. Effective tool model (configured or auto-detected)
 * 2. Request's `model` (if valid providerId:modelId)
 * 3. Automated turn fallback chain (preferred / thread model / defaultModel / recent / first enabled)
 */
export async function resolvePromptOptimizeModel<M>(
    deps: ResolvePromptOptimizeModelDeps<M>
): Promise<{ model: M; modelString: string } | null> {
    const tried = new Set<string>();
    const tryCandidate = async (raw: string | null | undefined): Promise<{ model: M; modelString: string } | null> => {
        const candidate = typeof raw === 'string' ? raw.trim() : '';
        if (!candidate || tried.has(candidate)) return null;
        tried.add(candidate);
        const parsed = deps.parseModel(candidate);
        if (!parsed) return null;
        const model = await deps.loadModel(parsed.providerId, parsed.modelId);
        if (!model) return null;
        return { model, modelString: `${parsed.providerId}:${parsed.modelId}` };
    };

    const toolModel = await tryCandidate(await deps.getToolModel());
    if (toolModel) return toolModel;

    const requested = await tryCandidate(deps.requestedModel);
    if (requested) return requested;

    const fallback = await tryCandidate(await deps.getFallbackModel(deps.threadId ?? '', deps.requestedModel));
    if (fallback) return fallback;

    return null;
}
