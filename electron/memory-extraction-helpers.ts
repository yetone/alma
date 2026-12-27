// Pure helpers for after-turn memory extraction and sliding-window dedup.
// Kept dependency-free so unit tests don't need better-sqlite3 / electron.

import { validatedMemoryAnchors } from './memory-chronology';
import { normalizeMemoryContent } from './memory-sleep-helpers';

/**
 * Formats the recent conversation lines for after-turn memory extraction.
 *
 * When the sliding window includes messages from an earlier turn (> 2 messages),
 * those earlier lines are explicitly separated as read-only reference context so
 * the tool model does not re-extract facts that were already processed on the
 * previous turn.
 */
export function formatExtractionPrompt(lines: string[]): string {
    if (lines.length <= 2) {
        return `Extract memories from this conversation:\n\n${lines.join('\n\n')}`;
    }
    const split = lines.length - 2;
    return [
        'Extract memories from this conversation.',
        '## Prior Context (for reference only — already processed in an earlier turn; do not re-extract facts stated only here)',
        lines.slice(0, split).join('\n\n'),
        '## Latest Turn (extract new memories or delete requests only from this turn)',
        lines.slice(split).join('\n\n'),
    ].join('\n\n');
}

/**
 * Returns the first candidate whose normalized content matches `content` and
 * that shares at least one validated `originAnchors` messageId with `metadata`.
 *
 * Sharing a source messageId means both memories came from overlapping messages
 * in the sliding extraction window, so an exact text match is guaranteed to be
 * the same fact without needing a dedup LLM round-trip, while memories from
 * different conversations/dates still go through LLM temporal mediation.
 */
export function findSlidingWindowExactDuplicate<T extends { content: string; metadata: unknown }>(
    content: string,
    metadata: unknown,
    candidates: T[]
): { candidate: T; index: number } | null {
    const normalizedNew = normalizeMemoryContent(content);
    if (!normalizedNew || !metadata || typeof metadata !== 'object') {
        return null;
    }
    const newAnchors = validatedMemoryAnchors((metadata as Record<string, unknown>).originAnchors);
    if (newAnchors.length === 0) {
        return null;
    }
    const newAnchorIds = new Set(newAnchors.map(a => a.messageId));
    for (let i = 0; i < candidates.length; i++) {
        const candidate = candidates[i];
        if (normalizeMemoryContent(candidate.content) !== normalizedNew) {
            continue;
        }
        const candMeta = candidate.metadata && typeof candidate.metadata === 'object' ? (candidate.metadata as Record<string, unknown>) : null;
        if (!candMeta) {
            continue;
        }
        const candAnchors = validatedMemoryAnchors(candMeta.originAnchors);
        if (candAnchors.some(a => newAnchorIds.has(a.messageId))) {
            return { candidate, index: i };
        }
    }
    return null;
}
