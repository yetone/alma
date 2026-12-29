/**
 * Utility functions for parsing model strings in the format "providerId:modelId"
 *
 * Important: Model IDs themselves can contain colons (e.g., "openai:gpt-4:latest"),
 * so we only split on the FIRST colon to get the provider ID.
 */

export interface ParsedModel {
    providerId: string;
    modelId: string;
}

/**
 * Parse a model string in the format "providerId:modelId" into its components.
 * Only splits on the first colon, preserving any colons in the model ID.
 *
 * Special handling for plugin providers which have format "plugin:pluginId:providerLocalId:modelId".
 * For plugin providers, the providerId is "plugin:pluginId:providerLocalId" and modelId is the rest.
 *
 * @example
 * parseModelString("openai:gpt-4") => { providerId: "openai", modelId: "gpt-4" }
 * parseModelString("custom:my-model:v2") => { providerId: "custom", modelId: "my-model:v2" }
 * parseModelString("plugin:openai-codex-auth:openai-codex:gpt-5.2") => { providerId: "plugin:openai-codex-auth:openai-codex", modelId: "gpt-5.2" }
 * parseModelString("invalid") => null
 *
 * @param modelString - The model string to parse
 * @returns ParsedModel object or null if invalid format
 */
export function parseModelString(modelString: string): ParsedModel | null {
    if (!modelString) {
        return null;
    }

    // Special handling for plugin providers: plugin:pluginId:providerLocalId:modelId
    // The providerId is "plugin:pluginId:providerLocalId" (3 parts), modelId is the rest
    if (modelString.startsWith('plugin:')) {
        const parts = modelString.split(':');
        // Need at least 4 parts: plugin, pluginId, providerLocalId, modelId
        if (parts.length >= 4) {
            const providerId = parts.slice(0, 3).join(':');
            const modelId = parts.slice(3).join(':');
            if (providerId && modelId) {
                return { providerId, modelId };
            }
        }
        return null;
    }

    const colonIndex = modelString.indexOf(':');
    if (colonIndex === -1) {
        return null;
    }

    const providerId = modelString.substring(0, colonIndex);
    const modelId = modelString.substring(colonIndex + 1);

    if (!providerId || !modelId) {
        return null;
    }

    return { providerId, modelId };
}

/**
 * Extract just the model ID from a model string, handling colons in the model name.
 *
 * @example
 * extractModelId("openai:gpt-4") => "gpt-4"
 * extractModelId("custom:my-model:v2") => "my-model:v2"
 * extractModelId("plugin:openai-codex-auth:openai-codex:gpt-5.2") => "gpt-5.2"
 * extractModelId("invalid") => "invalid" (returns as-is if no colon)
 *
 * @param modelString - The model string to extract from
 * @returns The model ID portion, or the original string if no colon found
 */
export function extractModelId(modelString: string): string {
    if (!modelString) {
        return modelString;
    }

    // Special handling for plugin providers
    if (modelString.startsWith('plugin:')) {
        const parts = modelString.split(':');
        if (parts.length >= 4) {
            return parts.slice(3).join(':');
        }
        return modelString;
    }

    const colonIndex = modelString.indexOf(':');
    if (colonIndex === -1) {
        return modelString;
    }

    return modelString.substring(colonIndex + 1) || modelString;
}

/**
 * Extract just the provider ID from a model string.
 *
 * @example
 * extractProviderId("openai:gpt-4") => "openai"
 * extractProviderId("custom:my-model:v2") => "custom"
 * extractProviderId("plugin:openai-codex-auth:openai-codex:gpt-5.2") => "plugin:openai-codex-auth:openai-codex"
 * extractProviderId("invalid") => null
 *
 * @param modelString - The model string to extract from
 * @returns The provider ID portion, or null if no colon found
 */
export function extractProviderId(modelString: string): string | null {
    if (!modelString) {
        return null;
    }

    // Special handling for plugin providers
    if (modelString.startsWith('plugin:')) {
        const parts = modelString.split(':');
        if (parts.length >= 4) {
            return parts.slice(0, 3).join(':');
        }
        return null;
    }

    const colonIndex = modelString.indexOf(':');
    if (colonIndex === -1) {
        return null;
    }

    const providerId = modelString.substring(0, colonIndex);
    return providerId || null;
}

/**
 * Create a model string from provider ID and model ID components.
 *
 * @param providerId - The provider ID
 * @param modelId - The model ID (can contain colons)
 * @returns Combined model string in "providerId:modelId" format
 */
export function createModelString(providerId: string, modelId: string): string {
    return `${providerId}:${modelId}`;
}

/**
 * Format a canonical "providerId:modelId" string for reply metadata, returning
 * undefined when either part is missing or blank.
 */
export function formatReplyModel(providerId: string | null | undefined, modelId: string | null | undefined): string | undefined {
    const p = typeof providerId === 'string' ? providerId.trim() : '';
    const m = typeof modelId === 'string' ? modelId.trim() : '';
    return p && m ? `${p}:${m}` : undefined;
}
