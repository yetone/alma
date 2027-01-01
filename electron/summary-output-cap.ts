import { wrapLanguageModel } from 'ai';
import { buildAuxReasoningProviderOptions, withAuxReasoning } from './aux-reasoning';
import { resolveReasoningProviderContext, type ReasoningProviderContext } from './reasoning-provider-options';

/** The most a compaction summary call may write, its analysis pass included. */
export const SUMMARY_OUTPUT_CAP = 16_384;

/**
 * The summary call's maxOutputTokens: SUMMARY_OUTPUT_CAP, or the summary
 * model's own output limit when that is lower (some providers reject a value
 * above the model's limit). Unknown limit: none, as before.
 */
export function summaryOutputLimit(modelMax: number | null | undefined): number | undefined {
    if (typeof modelMax !== 'number' || !Number.isFinite(modelMax) || modelMax <= 0) return undefined;
    return Math.min(SUMMARY_OUTPUT_CAP, Math.floor(modelMax));
}

/**
 * The summary model with its output capped: without a cap a slow reasoning
 * model could write until the 5-minute summary timeout ended the call, and
 * the compaction was lost (Discord: Wakkana). A call that sets its own
 * maxOutputTokens keeps it.
 */
export function withSummaryOutputCap<T>(model: T, modelMax: number | null | undefined): T {
    const limit = summaryOutputLimit(modelMax);
    if (!limit || !model || typeof model !== 'object') return model;
    const { specificationVersion } = model as { specificationVersion?: string };
    if (specificationVersion !== 'v3' && specificationVersion !== 'v4') return model;
    const transformParams = async ({ params }: { params: { maxOutputTokens?: number } }) =>
        params.maxOutputTokens === undefined ? { ...params, maxOutputTokens: limit } : params;
    return wrapLanguageModel({ model: model as never, middleware: { specificationVersion, transformParams } as never }) as unknown as T;
}

/** Scope the limits to the summary model, including its retry and gap pass. */
export function withSummaryLimits<T>(model: T, ctx: ReasoningProviderContext): T {
    const capped = withSummaryOutputCap(model, ctx.maxOutputTokens);
    if (!ctx.modelSupportsReasoning) return capped;
    // A compatible gateway may reject unknown fields. Only ask for low when
    // its catalog advertises it, using the same SDK key as an ordinary turn.
    const compatible = ctx.providerType === 'custom' || ctx.pluginSdkType === 'openai-compatible';
    if (compatible && !ctx.reasoningLevels?.includes('low')) return capped;
    return withAuxReasoning(capped, buildAuxReasoningProviderOptions(ctx));
}

export async function prepareSummaryModel<T>(model: T, modelString: string | null | undefined): Promise<T> {
    const ctx = await resolveReasoningProviderContext(modelString);
    return ctx ? withSummaryLimits(model, ctx) : model;
}
