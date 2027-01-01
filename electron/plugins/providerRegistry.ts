/**
 * Provider Registry
 *
 * Manages providers registered by plugins. This enables plugins to add
 * new AI model providers (e.g., OpenAI Codex via OAuth) without modifying
 * the core Alma codebase.
 */

import type { ProviderDefinition, ProviderModelInfo, ProviderSDKConfig, RegisteredProvider, ProviderInitContext, ProviderAccountInfo } from './context';
import type { Disposable } from './types';
import { runSignIn } from './remoteSignIn';
import { withSessionHeaders } from '../custom-session-headers';

// ============================================================================
// Provider Registry
// ============================================================================

// Cache entry for provider info
interface ProviderInfoCache {
    info: {
        id: string;
        name: string;
        icon?: string;
        description?: string;
        authType: string;
        isAuthenticated: boolean;
        pluginId: string;
        supportsMultiAccount: boolean;
        accounts: ProviderAccountInfo[];
        sdkType: 'openai' | 'openai-compatible' | 'google' | 'anthropic';
    };
    cachedAt: number;
}

class ProviderRegistry {
    private providers: Map<string, RegisteredProvider> = new Map();
    private initContexts: Map<string, ProviderInitContext> = new Map();
    private providerInfoCache: Map<string, ProviderInfoCache> = new Map();
    private authCache: Map<string, { isAuth: boolean; cachedAt: number }> = new Map();
    private static readonly PROVIDER_INFO_CACHE_TTL_MS = 30 * 1000; // 30 seconds
    private static readonly AUTH_CACHE_TTL_MS = 30 * 1000; // 30 seconds

    /**
     * Register a new provider from a plugin.
     *
     * @param pluginId - ID of the plugin registering the provider
     * @param definition - The provider definition
     * @param initContext - Context for provider initialization (secrets, logger, storage)
     * @returns Disposable to unregister the provider
     */
    async register(pluginId: string, definition: ProviderDefinition, initContext: ProviderInitContext): Promise<Disposable> {
        const providerId = `plugin:${pluginId}:${definition.id}`;

        // Check for duplicate
        if (this.providers.has(providerId)) {
            throw new Error(`Provider '${providerId}' is already registered`);
        }

        // Store init context for later use
        this.initContexts.set(providerId, initContext);

        // Initialize the provider if it has an initialize method
        if (definition.initialize) {
            try {
                await definition.initialize(initContext);
                initContext.logger.info(`Provider '${definition.name}' initialized`);
            } catch (error) {
                initContext.logger.error(`Failed to initialize provider '${definition.name}':`, error);
                throw error;
            }
        }

        // Register the provider
        const registered: RegisteredProvider = {
            definition,
            pluginId,
            registeredAt: new Date(),
        };

        this.providers.set(providerId, registered);
        initContext.logger.info(`Provider '${definition.name}' registered with ID '${providerId}'`);

        // Notify listeners (for UI refresh, etc.)
        this.notifyProvidersChanged();

        return {
            dispose: async () => {
                await this.unregister(providerId);
            },
        };
    }

    /**
     * Unregister a provider.
     */
    async unregister(providerId: string): Promise<void> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            return;
        }

        // Call dispose if available
        if (registered.definition.dispose) {
            try {
                await registered.definition.dispose();
            } catch (error) {
                console.error(`Error disposing provider '${providerId}':`, error);
            }
        }

        this.providers.delete(providerId);
        this.initContexts.delete(providerId);
        this.providerInfoCache.delete(providerId);
        this.authCache.delete(providerId);

        // Notify listeners
        this.notifyProvidersChanged();
    }

    /**
     * Get a registered provider by its full ID.
     */
    get(providerId: string): RegisteredProvider | undefined {
        return this.providers.get(providerId);
    }

    /**
     * Get a registered provider by plugin ID and provider ID.
     */
    getByPluginAndProviderId(pluginId: string, providerLocalId: string): RegisteredProvider | undefined {
        const fullId = `plugin:${pluginId}:${providerLocalId}`;
        return this.providers.get(fullId);
    }

    /**
     * List all registered providers.
     */
    list(): RegisteredProvider[] {
        return Array.from(this.providers.values());
    }

    /**
     * Check if a provider ID is a plugin-registered provider.
     */
    isPluginProvider(providerId: string): boolean {
        return providerId.startsWith('plugin:');
    }

    /**
     * Get models from a plugin provider (may return cached data).
     */
    async getModels(providerId: string): Promise<ProviderModelInfo[]> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            throw new Error(`Provider '${providerId}' not found`);
        }

        return registered.definition.getModels();
    }

    /**
     * Fetch fresh models from a plugin provider's backend API.
     * Falls back to getModels() if fetchModels is not implemented.
     */
    async fetchModels(providerId: string): Promise<ProviderModelInfo[]> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            throw new Error(`Provider '${providerId}' not found`);
        }

        // Use fetchModels if available, otherwise fall back to getModels
        if (registered.definition.fetchModels) {
            return registered.definition.fetchModels();
        }
        return registered.definition.getModels();
    }

    /**
     * Check if a provider is authenticated.
     */
    async isAuthenticated(providerId: string): Promise<boolean> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            return false;
        }

        // Check auth cache first to avoid expensive keychain lookups
        const now = Date.now();
        const cached = this.authCache.get(providerId);
        if (cached && now - cached.cachedAt < ProviderRegistry.AUTH_CACHE_TTL_MS) {
            return cached.isAuth;
        }

        const isAuth = await registered.definition.isAuthenticated();
        this.authCache.set(providerId, { isAuth, cachedAt: now });
        return isAuth;
    }

    /**
     * Start authentication flow for a provider.
     */
    async authenticate(providerId: string): Promise<{ success: boolean; error?: string }> {
        console.log('[ProviderRegistry] authenticate called with providerId:', providerId);
        console.log('[ProviderRegistry] Registered providers:', Array.from(this.providers.keys()));

        const registered = this.providers.get(providerId);
        if (!registered) {
            console.log('[ProviderRegistry] Provider not found:', providerId);
            return { success: false, error: `Provider '${providerId}' not found` };
        }

        if (!registered.definition.authenticate) {
            console.log('[ProviderRegistry] Provider does not support authentication');
            return { success: false, error: 'Provider does not support authentication' };
        }

        console.log('[ProviderRegistry] Calling provider.authenticate()');
        const definition = registered.definition;
        const result = await runSignIn(
            registered.pluginId,
            () => definition.authenticate!(),
            () => ({
                success: false,
                error: 'Sign-in cancelled',
                cancelled: true,
            })
        );

        // Clear caches and notify listeners that provider state changed after authentication
        if (result.success) {
            this.authCache.delete(providerId);
            this.clearProviderInfoCache(providerId);
            this.notifyProvidersChanged();
        }

        return result;
    }

    /**
     * Logout from a provider.
     */
    async logout(providerId: string): Promise<void> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            return;
        }

        if (registered.definition.logout) {
            await registered.definition.logout();
            // Clear caches and notify listeners that provider state changed after logout
            this.authCache.delete(providerId);
            this.clearProviderInfoCache(providerId);
            this.notifyProvidersChanged();
        }
    }

    /**
     * Get SDK configuration from a plugin provider.
     * This returns { apiKey, baseURL, fetch } that can be passed to createOpenAI() etc.
     */
    async getSDKConfig(providerId: string, sessionId?: string): Promise<ProviderSDKConfig> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            throw new Error(`Provider '${providerId}' not found`);
        }

        // Check authentication
        const isAuth = await registered.definition.isAuthenticated();
        if (!isAuth) {
            throw new Error(`Provider '${providerId}' is not authenticated. Please authenticate first.`);
        }

        const config = await registered.definition.getSDKConfig();
        // Only expand headers the plugin supplies. URL-based defaults belong to custom providers.
        const headers = withSessionHeaders(config.headers, undefined, sessionId);
        return headers === config.headers ? config : { ...config, headers };
    }

    /**
     * Get SDK type for a plugin provider.
     * This determines which AI SDK to use (OpenAI, Google, Anthropic).
     * Defaults to 'openai' if not specified.
     */
    getSDKType(providerId: string): 'openai' | 'openai-compatible' | 'google' | 'anthropic' {
        const registered = this.providers.get(providerId);
        if (!registered) {
            throw new Error(`Provider '${providerId}' not found`);
        }

        return registered.definition.sdkType ?? 'openai';
    }

    /**
     * How the user signs in to a plugin provider. `oauth` means a login to a
     * subscription account (ChatGPT/Codex, Cursor, SuperGrok, Antigravity…),
     * which bills nothing per token — the usage page must not price those
     * tokens at the vendor's API list price.
     */
    getAuthType(providerId: string): 'none' | 'api-key' | 'oauth' | undefined {
        return this.providers.get(providerId)?.definition.authType;
    }

    // =========================================================================
    // Multi-Account Support
    // =========================================================================

    /**
     * Check if a provider supports multiple accounts.
     */
    supportsMultiAccount(providerId: string): boolean {
        const registered = this.providers.get(providerId);
        if (!registered) {
            return false;
        }
        return registered.definition.supportsMultiAccount === true;
    }

    /**
     * Get accounts for a multi-account provider.
     */
    async getAccounts(providerId: string): Promise<ProviderAccountInfo[]> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            throw new Error(`Provider '${providerId}' not found`);
        }

        if (!registered.definition.supportsMultiAccount || !registered.definition.getAccounts) {
            return [];
        }

        return registered.definition.getAccounts();
    }

    /**
     * Remove a specific account from a multi-account provider.
     */
    async removeAccount(providerId: string, accountId: string): Promise<void> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            throw new Error(`Provider '${providerId}' not found`);
        }

        if (!registered.definition.supportsMultiAccount || !registered.definition.removeAccount) {
            throw new Error(`Provider '${providerId}' does not support account removal`);
        }

        await registered.definition.removeAccount(accountId);

        // Clear caches and notify listeners that provider state changed
        this.authCache.delete(providerId);
        this.clearProviderInfoCache(providerId);
        this.notifyProvidersChanged();
    }

    /**
     * Refresh quotas for a multi-account provider.
     */
    async refreshQuotas(providerId: string): Promise<void> {
        const registered = this.providers.get(providerId);
        if (!registered) {
            throw new Error(`Provider '${providerId}' not found`);
        }

        if (!registered.definition.supportsMultiAccount || !registered.definition.refreshQuotas) {
            throw new Error(`Provider '${providerId}' does not support quota refresh`);
        }

        await registered.definition.refreshQuotas();

        // Clear cache and notify listeners that provider state changed
        this.clearProviderInfoCache(providerId);
        this.notifyProvidersChanged();
    }

    // =========================================================================
    // Event System
    // =========================================================================

    private changeListeners: Array<() => void> = [];
    private changeGeneration = 0;

    /**
     * The registry's state for the Go server's plugin list shortcut: how
     * many providers there are, and a counter every change bumps.
     */
    snapshot(): { gen: number; count: number } {
        return { gen: this.changeGeneration, count: this.providers.size };
    }

    /**
     * Subscribe to provider list changes.
     */
    onProvidersChanged(listener: () => void): Disposable {
        this.changeListeners.push(listener);
        return {
            dispose: () => {
                const index = this.changeListeners.indexOf(listener);
                if (index !== -1) {
                    this.changeListeners.splice(index, 1);
                }
            },
        };
    }

    private notifyProvidersChanged(): void {
        this.changeGeneration++;
        for (const listener of this.changeListeners) {
            try {
                listener();
            } catch (error) {
                console.error('Error in provider change listener:', error);
            }
        }
    }

    // =========================================================================
    // Serialization for API
    // =========================================================================

    /**
     * Get provider info suitable for API responses (with caching).
     */
    async getProviderInfo(providerId: string): Promise<{
        id: string;
        name: string;
        icon?: string;
        description?: string;
        authType: string;
        isAuthenticated: boolean;
        pluginId: string;
        supportsMultiAccount: boolean;
        accounts: ProviderAccountInfo[];
        sdkType: 'openai' | 'openai-compatible' | 'google' | 'anthropic';
    } | null> {
        // Check cache first
        const now = Date.now();
        const cached = this.providerInfoCache.get(providerId);
        if (cached && now - cached.cachedAt < ProviderRegistry.PROVIDER_INFO_CACHE_TTL_MS) {
            return cached.info;
        }

        const registered = this.providers.get(providerId);
        if (!registered) {
            return null;
        }

        const { definition, pluginId } = registered;
        const isAuth = await definition.isAuthenticated();
        const supportsMulti = definition.supportsMultiAccount === true;

        let accounts: ProviderAccountInfo[] = [];
        if (supportsMulti && definition.getAccounts) {
            accounts = await definition.getAccounts();
        }

        const sdkType = definition.sdkType || 'openai';

        const info = {
            id: providerId,
            name: definition.name,
            icon: definition.icon,
            description: definition.description,
            authType: definition.authType,
            isAuthenticated: isAuth,
            pluginId,
            supportsMultiAccount: supportsMulti,
            accounts,
            sdkType,
        };

        // Cache the result
        this.providerInfoCache.set(providerId, { info, cachedAt: now });

        return info;
    }

    /**
     * Clear provider info cache for a specific provider or all providers.
     * Call this after authentication state changes.
     */
    clearProviderInfoCache(providerId?: string): void {
        if (providerId) {
            this.providerInfoCache.delete(providerId);
            this.authCache.delete(providerId);
        } else {
            this.providerInfoCache.clear();
            this.authCache.clear();
        }
    }

    /**
     * Get all providers info for API responses.
     * Uses Promise.all for parallel execution to improve performance.
     */
    async getAllProvidersInfo(): Promise<
        Array<{
            id: string;
            name: string;
            icon?: string;
            description?: string;
            authType: string;
            isAuthenticated: boolean;
            pluginId: string;
            supportsMultiAccount: boolean;
            accounts: ProviderAccountInfo[];
            sdkType: 'openai' | 'openai-compatible' | 'google' | 'anthropic';
        }>
    > {
        const providerIds = Array.from(this.providers.keys());
        const results = await Promise.all(providerIds.map(providerId => this.getProviderInfo(providerId)));
        return results.filter((info): info is NonNullable<typeof info> => info !== null);
    }
}

// Global singleton instance
export const providerRegistry = new ProviderRegistry();

// Export types
export type { RegisteredProvider };
