/**
 * Provider type constants for the renderer process.
 * These mirror the constants in electron/database-schema.ts for use in frontend components.
 */

/**
 * Provider types stored in the database.
 */
export const DATABASE_PROVIDER_TYPES = [
    'openai',
    'anthropic',
    'google',
    'aihubmix',
    'openrouter',
    'deepseek',
    'copilot',
    'azure',
    'moonshot',
    'custom',
    'acp',
    'claude-subscription',
    'zai-coding-plan',
    'kimi-coding-plan',
    'opencode-go',
    'cloudflare-ai-gateway',
    'ollama',
    'volcengine',
    'gemini-web',
] as const;

export type DatabaseProviderType = (typeof DATABASE_PROVIDER_TYPES)[number];

/**
 * All supported provider types including plugin providers.
 */
export const PROVIDER_TYPES = [...DATABASE_PROVIDER_TYPES, 'plugin'] as const;

export type ProviderType = (typeof PROVIDER_TYPES)[number];

/**
 * Provider types that support embedding models.
 */
export const EMBEDDING_CAPABLE_PROVIDER_TYPES = [
    'openai',
    'google',
    'aihubmix',
    'openrouter',
    'deepseek',
    'azure',
    'moonshot',
    'volcengine',
    'custom',
    'ollama',
] as const;

export type EmbeddingCapableProviderType = (typeof EMBEDDING_CAPABLE_PROVIDER_TYPES)[number];

/**
 * Check if a provider type supports embedding models.
 */
export function isEmbeddingCapableProvider(type: string): type is EmbeddingCapableProviderType {
    return (EMBEDDING_CAPABLE_PROVIDER_TYPES as readonly string[]).includes(type);
}

/**
 * Check if a plugin provider supports embeddings based on its SDK type.
 */
export function isPluginEmbeddingCapable(sdkType: string | null | undefined): boolean {
    if (!sdkType) return false;
    return sdkType === 'openai' || sdkType === 'google';
}

/**
 * Map a provider type to its embedding SDK type.
 */
export function getEmbeddingSdkType(type: string): 'openai' | 'google' | 'custom' {
    if (
        type === 'openai' ||
        type === 'aihubmix' ||
        type === 'openrouter' ||
        type === 'deepseek' ||
        type === 'azure' ||
        type === 'moonshot' ||
        type === 'volcengine' ||
        type === 'ollama'
    ) {
        return 'openai';
    }
    if (type === 'google') {
        return 'google';
    }
    return 'custom';
}

/**
 * Whether a provider can serve a request right now, as the model pickers
 * (tool / vision / channel / agent) see it. The composer lists every enabled
 * provider's enabled models without looking at credentials, and a picker must
 * not be stricter than the composer — a model the user chats with should be
 * selectable as a tool model too. So: plugin providers count once
 * authenticated; custom OpenAI-compatible endpoints count once they have a
 * base URL, because local proxies commonly take no key; everything else needs
 * an API key.
 */
export function isProviderReady(provider: {
    enabled: boolean;
    type: string;
    apiKey?: string | null;
    baseURL?: string | null;
    isAuthenticated?: boolean;
}): boolean {
    if (!provider.enabled) return false;
    if (provider.type === 'gemini-web' || provider.type === 'ollama') return true;
    if (provider.type === 'plugin') return !!provider.isAuthenticated;
    if (provider.apiKey) return true;
    return provider.type === 'custom' && !!provider.baseURL;
}
