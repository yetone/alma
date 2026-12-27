import { unquoteTitle } from './title-quotes';

export const MAX_ACP_SESSION_TITLE_LENGTH = 100;

function normalizeTitleWhitespace(raw: string): string {
    return raw.replace(/[\r\n\t]+/g, ' ').trim();
}

/**
 * Normalizes a raw ACP session title (collapsing line/tab breaks, stripping
 * outer wrapper quotes, and enforcing the 100 UTF-16 code-unit ceiling shared
 * with tool-model title generation).
 */
export function cleanAcpSessionTitle(raw: string): string | null {
    const cleaned = normalizeTitleWhitespace(unquoteTitle(normalizeTitleWhitespace(raw)));
    if (!cleaned || cleaned.length > MAX_ACP_SESSION_TITLE_LENGTH) return null;
    return cleaned;
}

/**
 * Extracts and normalizes the `title` field from an ACP `session_info_update`
 * notification update payload.
 */
export function acpSessionTitleFromUpdate(update: unknown): string | null {
    const u = update as { sessionUpdate?: unknown; title?: unknown } | null | undefined;
    if (!u || typeof u !== 'object' || u.sessionUpdate !== 'session_info_update') return null;
    if (typeof u.title !== 'string') return null;
    return cleanAcpSessionTitle(u.title);
}

export interface AcpSessionTitlePrecheckInput {
    currentTitle: string | null | undefined;
    metadata: Record<string, unknown> | null | undefined;
    incomingTitle: string;
    titleFollowsConversation: boolean;
    isGenericTitle?: (title: string) => boolean;
}

export interface AcpSessionTitleDecisionInput extends AcpSessionTitlePrecheckInput {
    userTurns: number;
}

export type AcpSessionTitleDecision =
    | { apply: false }
    | {
          apply: true;
          title: string;
          skipUpdatedAt: boolean;
          metadata: Record<string, unknown>;
      };

/**
 * Lightweight thread-row eligibility check before querying `chat_messages` or
 * opening a write transaction. Returns the normalized title when the thread
 * row and settings permit an ACP title update, or null when the update is a
 * guaranteed no-op (`titleByUser`, custom non-auto title, `followOn` off after
 * initial title, duplicate title, or generic filler).
 */
export function precheckAcpSessionTitleUpdate(input: AcpSessionTitlePrecheckInput): string | null {
    const title = cleanAcpSessionTitle(input.incomingTitle);
    if (!title) return null;

    const meta = input.metadata && typeof input.metadata === 'object' ? input.metadata : {};
    if (meta.titleByUser === true) return null;

    const curTitle = typeof input.currentTitle === 'string' ? input.currentTitle : '';
    const isDefault = curTitle.trim() === '' || curTitle === 'New Chat';
    const isAuto = typeof meta.autoTitle === 'string' && meta.autoTitle === curTitle;
    const isFallback = isAuto && meta.autoTitleFallback === true;

    if (!isDefault && !isAuto) return null;

    const isInitial = isDefault || isFallback;
    if (!isInitial) {
        if (!input.titleFollowsConversation) return null;
        if (title.trim() === curTitle.trim()) return null;
        if (input.isGenericTitle?.(title)) return null;
    } else if (!isFallback && title.trim() === curTitle.trim()) {
        return null;
    }

    return title;
}

/**
 * Decides whether an ACP `session_info_update` title should update a thread:
 * - Never overwrites a user-renamed title (`metadata.titleByUser === true`)
 *   or an explicit custom non-default title not matching `metadata.autoTitle`.
 * - Replaces `New Chat`, empty titles, and deterministic first-message
 *   fallbacks (`metadata.autoTitleFallback === true`) once by default.
 * - Updates subsequent auto-titles only when `chat.titleFollowsConversation`
 *   is enabled, the title changed, it is not a generic continuation filler,
 *   and it does not clobber a direct tool-model title generated on the same turn.
 */
export function decideAcpSessionTitleUpdate(input: AcpSessionTitleDecisionInput): AcpSessionTitleDecision {
    const title = precheckAcpSessionTitleUpdate(input);
    if (!title) return { apply: false };

    const meta = input.metadata && typeof input.metadata === 'object' ? input.metadata : {};
    const curTitle = typeof input.currentTitle === 'string' ? input.currentTitle : '';
    const isDefault = curTitle.trim() === '' || curTitle === 'New Chat';
    const isAuto = typeof meta.autoTitle === 'string' && meta.autoTitle === curTitle;
    const isFallback = isAuto && meta.autoTitleFallback === true;

    const turns = Math.max(1, Math.floor(input.userTurns || 0));
    const isInitial = isDefault || isFallback;

    if (!isInitial && meta.autoTitleByACP !== true) {
        const seen = typeof meta.autoTitleTurns === 'number' ? meta.autoTitleTurns : 1;
        if (turns <= seen) return { apply: false };
    }

    const nextMeta: Record<string, unknown> = {
        autoTitle: title,
        autoTitleTurns: turns,
        autoTitleByACP: true,
    };
    if ('autoTitleFallback' in meta) {
        nextMeta.autoTitleFallback = false;
    }

    return {
        apply: true,
        title,
        skipUpdatedAt: !isInitial,
        metadata: nextMeta,
    };
}
