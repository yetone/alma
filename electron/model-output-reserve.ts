/**
 * The max_tokens a model's turn sends explicitly, as a reserve out of its
 * context window.
 *
 * A model's capability maxOutputTokens is not necessarily sent: only a
 * provider that requires max_tokens (Anthropic, Claude subscription, the
 * Anthropic-format plans) or the user's Max Output Tokens override makes the
 * request carry it, and only then does the provider count it against the
 * window. This resolves that same decision for callers that only have a model
 * string (the context gauge, subagents).
 */

import { databaseService } from './database-sqlite';
import { getOpenCodeGoModelApiFormat } from './opencode-go-provider';
import { providerRegistry } from './plugins/providerRegistry';
import { parseModelString } from './model-utils';
import { computeTurnMaxOutputTokens, type TurnMaxOutputTokensRequest } from './turn-max-output-tokens';

export interface ModelOutputReserve {
    /** The maxOutputTokens the request sends explicitly (0 when none is sent). */
    reserve: number;
    /** Whether the request sends it as max_tokens. */
    explicit: boolean;
}

export function resolveModelOutputReserve(modelString: string | null | undefined, capsMaxOutputTokens: number | undefined): ModelOutputReserve {
    const parsed = parseModelString(modelString ?? '');
    if (!parsed) return { reserve: 0, explicit: false };
    const { providerId, modelId } = parsed;
    let req: TurnMaxOutputTokensRequest;
    if (providerRegistry.isPluginProvider(providerId)) {
        req = {
            modelId,
            hasProvider: false,
            providerType: null,
            effectiveProviderType: providerRegistry.getSDKType(providerId) ?? '',
            // prepareTurnRequest's overrideSet reads the DB model row, which a
            // plugin provider does not have: its turn sends no max_tokens here.
            overrideSet: false,
            capsMaxOutputTokens,
        };
    } else {
        const provider = databaseService.getProviderByIdFromDatabaseOnly(providerId);
        if (!provider) return { reserve: 0, explicit: false };
        let effectiveProviderType = provider.type ?? '';
        if (provider.type === 'opencode-go') {
            effectiveProviderType = getOpenCodeGoModelApiFormat(modelId, provider.availableModels as never) === 'anthropic' ? 'anthropic' : 'custom';
        } else if (provider.type === 'kimi-coding-plan') {
            effectiveProviderType = 'anthropic';
        }
        const model = ((provider.availableModels ?? []) as Array<{ id?: string; capabilityOverrides?: { maxOutputTokens?: number } }>).find(
            m => m?.id === modelId
        );
        req = {
            modelId,
            hasProvider: true,
            providerType: provider.type ?? null,
            effectiveProviderType,
            overrideSet: model?.capabilityOverrides?.maxOutputTokens !== undefined,
            capsMaxOutputTokens,
        };
    }
    const { maxOutputTokens, explicit } = computeTurnMaxOutputTokens(req);
    const reserve =
        explicit && typeof maxOutputTokens === 'number' && Number.isFinite(maxOutputTokens) && maxOutputTokens > 0 ? Math.floor(maxOutputTokens) : 0;
    return { reserve, explicit: reserve > 0 };
}
