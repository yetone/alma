import { outputTokenReserve } from './token-counter';
import type { JSONObject } from '@ai-sdk/provider';

export interface NativeContextManagementConfig {
    providerType?: string;
    modelId: string;
    baseURL?: string | null;
    isPluginProvider: boolean;
    enabled: boolean;
    contextWindow?: number;
    thresholdPercent: number;
    maxOutputTokens?: number;
    /** maxOutputTokens is sent as max_tokens (the provider counts it against the window). */
    maxOutputTokensExplicit?: boolean;
}

export interface NativeContextManagementOptions {
    providerKey: 'openai' | 'anthropic';
    thresholdTokens: number;
    options: JSONObject;
}

function thresholdTokens(config: NativeContextManagementConfig): number | null {
    if (!config.enabled || !config.contextWindow || config.contextWindow <= 0) return null;
    const percent = Math.max(1, Math.min(config.thresholdPercent || 80, 95));
    const outputReserve = outputTokenReserve(config.maxOutputTokens, config.maxOutputTokensExplicit === true);
    return Math.max(1, Math.floor(Math.min(config.contextWindow * (percent / 100), config.contextWindow - outputReserve)));
}

/**
 * Return AI SDK provider options only for endpoints that explicitly implement
 * native mid-turn compaction. API-shape compatibility is not capability
 * equivalence: for example, DeepSeek's Responses API currently documents
 * `context_management` as unsupported and silently ignores the field.
 */
export function resolveNativeContextManagement(config: NativeContextManagementConfig): NativeContextManagementOptions | null {
    const threshold = thresholdTokens(config);
    if (!threshold || config.isPluginProvider) return null;

    if (config.providerType === 'openai') {
        const officialEndpoint = !config.baseURL || config.baseURL.includes('api.openai.com');
        const supportedModel = /^(?:gpt-(?:[6-9]|5\.(?:[2-9]|\d{2,}))(?:\b|-)|o[5-9](?:\b|-))/i.test(config.modelId);
        if (officialEndpoint && supportedModel) {
            return {
                providerKey: 'openai',
                thresholdTokens: threshold,
                options: {
                    contextManagement: [{ type: 'compaction', compactThreshold: threshold }],
                },
            };
        }
    }

    if (config.providerType === 'anthropic') {
        const officialEndpoint = !config.baseURL || config.baseURL.includes('api.anthropic.com');
        const supportedModel = /claude-(?:fable|mythos)-5|claude-(?:opus|sonnet)-(?:4[-.]6|4[-.]7|4[-.]8|5)(?:\b|-)/i.test(config.modelId);
        if (officialEndpoint && supportedModel) {
            return {
                providerKey: 'anthropic',
                thresholdTokens: threshold,
                options: {
                    contextManagement: {
                        edits: [
                            {
                                type: 'compact_20260112',
                                trigger: { type: 'input_tokens', value: threshold },
                                pauseAfterCompaction: false,
                                instructions:
                                    'Preserve the current user objective, completed work, tool results needed to continue, exact files, errors, decisions, and remaining steps.',
                            },
                        ],
                    },
                },
            };
        }
    }

    return null;
}
