/**
 * Thinking levels a model offers when its provider does not say.
 *
 * Plugin catalogs (Codex, Cursor) list levels per model and DeepSeek folds to
 * low/high/max; every other provider falls back to the composer's standard
 * low…xhigh scale. That hid Max for gpt-5.6-* / gpt-6-* served through the
 * OpenAI API, a relay or a custom OpenAI-compatible endpoint, although the
 * backend accepts `reasoning_effort: "max"` for them (the Codex catalog lists
 * max for every one of them). Ultra is deliberately NOT inferred: it is a
 * Codex client preset, not a wire value, and a plain endpoint rejects it — the
 * Codex plugin de-sugars it to max itself.
 */

import { GLM_VERSION_RE } from './thinking-off';

const MAX_EFFORT_LEVELS = ['low', 'medium', 'high', 'xhigh', 'max'] as const;

/** gpt-5.6, gpt-5.6-terra, openai/gpt-5.6-sol, gpt-6-astra, gpt-6.1 … (a vendor prefix is allowed). */
const MAX_EFFORT_MODEL_PATTERN = /(?:^|\/)gpt-(?:5\.(?:[6-9]|\d{2,})|[6-9]|\d{2,})(?:[.\-_]|$)/i;

export function isMaxEffortModelId(modelId: string): boolean {
    return MAX_EFFORT_MODEL_PATTERN.test(modelId.trim());
}

const KIMI_VERSION_RE = /(?:^|[^a-z0-9])kimi-?k(\d+)(?:[.\-_p](\d{1,2}))?(?:$|[^\d.])/i;

/**
 * The levels Kimi K3 and GLM-5.2 and later document for `reasoning_effort`.
 * Older ones take no level at all, and the standard scale offered levels
 * these refuse ("use low, high or max"). Their own APIs are sent a level only
 * for a model listed here (typedProviderReasoning).
 */
export function vendorReasoningLevels(modelId: string): string[] | undefined {
    const kimi = KIMI_VERSION_RE.exec(modelId);
    if (kimi && Number(kimi[1]) >= 3) {
        const full = /flash/i.test(modelId) && Number(kimi[1]) * 100 + Number(kimi[2] ?? 0) >= 302;
        return full ? [...MAX_EFFORT_LEVELS] : ['low', 'high', 'max'];
    }
    const glm = GLM_VERSION_RE.exec(modelId);
    const version = glm ? Number(glm[1]) * 100 + Number(glm[2] ?? 0) : 0;
    if (version >= 503) return ['low', 'high', 'max'];
    return version === 502 ? ['high', 'max'] : undefined;
}

export function inferReasoningLevels(modelId: string | null | undefined): string[] | undefined {
    if (!modelId) return undefined;
    return isMaxEffortModelId(modelId) ? [...MAX_EFFORT_LEVELS] : vendorReasoningLevels(modelId);
}

/** Spread helper: `{ reasoningLevels }` when inferred, `{}` otherwise. */
export function withInferredReasoningLevels(modelId: string | null | undefined): { reasoningLevels?: string[] } {
    const reasoningLevels = inferReasoningLevels(modelId);
    return reasoningLevels ? { reasoningLevels } : {};
}
