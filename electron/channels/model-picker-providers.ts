/**
 * Shared provider/model enumeration for channel /model pickers (Telegram, Discord).
 *
 * Channel bridges historically listed only database providers, so dynamically
 * injected plugin providers (e.g. OpenAI Codex Auth) never appeared in /model
 * even though their models were fully usable. This mirrors GET /api/models:
 * enabled database providers, plus plugin providers that are authenticated
 * (or need no auth) and have at least one enabled model.
 */

import { databaseService } from '../database-sqlite';
import { isMagpieProvider } from '../gateway-model-hints';
import { isImageModelForPicker } from '../image-model-selection';
import { providerRegistry } from '../plugins/providerRegistry';
export interface ModelPickerProvider {
    id: string;
    name: string;
    /** Database provider type (e.g. 'openai'), or 'plugin' for plugin providers */
    type: string;
    isPlugin: boolean;
    /** Enabled model IDs for this provider */
    enabledModels: string[];
}

function parseDbProviderModels(provider: {
    id?: string;
    apiKey?: string | null;
    baseURL?: string | null;
    models?: unknown;
    availableModels?: unknown;
}): string[] {
    let ids: string[] = [];
    try {
        if (typeof provider.models === 'string') ids = JSON.parse(provider.models);
        else if (Array.isArray(provider.models)) ids = provider.models;
    } catch {
        return [];
    }
    if (!isMagpieProvider(provider)) return ids;
    const byId = new Map<
        string,
        {
            capabilities?: { imageOutput?: boolean };
            capabilityOverrides?: { imageOutput?: boolean };
        }
    >();
    if (Array.isArray(provider.availableModels)) {
        for (const item of provider.availableModels as Array<{
            id?: string;
            capabilities?: { imageOutput?: boolean };
            capabilityOverrides?: { imageOutput?: boolean };
        }>) {
            if (item?.id) byId.set(item.id, item);
        }
    }
    return ids.filter(id => {
        const item = byId.get(id);
        if (item?.capabilityOverrides?.imageOutput === false) return true;
        return item?.capabilities?.imageOutput !== true && !isImageModelForPicker(id);
    });
}

/**
 * Enabled model IDs for a plugin provider, read from app settings — the same
 * `plugin-provider-models:<id>` storage GET /api/models reads.
 */
export function getPluginProviderEnabledModels(providerId: string): string[] {
    try {
        const settings = databaseService.getSettings();
        if (!settings?.settingsData) return [];
        const parsed = JSON.parse(settings.settingsData);
        const stored = parsed[`plugin-provider-models:${providerId}`];
        if (!Array.isArray(stored)) return [];
        // Old format stored [{ id, name, ... }]; new format stores string ids.
        return stored
            .map((item: unknown) => {
                if (typeof item === 'string') return item;
                if (item && typeof item === 'object' && 'id' in item) {
                    const id = (item as { id: unknown }).id;
                    return typeof id === 'string' ? id : String(id);
                }
                return '';
            })
            .filter(id => id.length > 0);
    } catch (error) {
        console.error(`[ModelPicker] Failed to read enabled models for plugin provider ${providerId}:`, error);
        return [];
    }
}

/**
 * Look up a single provider for the /model picker by ID (database or plugin).
 * Returns null for unknown providers and for plugin providers that are not
 * authenticated.
 */
export async function getModelPickerProvider(providerId: string): Promise<ModelPickerProvider | null> {
    if (providerRegistry.isPluginProvider(providerId)) {
        const info = await providerRegistry.getProviderInfo(providerId);
        if (!info || (!info.isAuthenticated && info.authType !== 'none')) return null;
        return {
            id: info.id,
            name: info.name,
            type: 'plugin',
            isPlugin: true,
            enabledModels: getPluginProviderEnabledModels(providerId),
        };
    }
    const provider = databaseService.getProviderByIdFromDatabaseOnly(providerId);
    if (!provider) return null;
    return {
        id: provider.id,
        name: provider.name,
        type: provider.type,
        isPlugin: false,
        enabledModels: parseDbProviderModels(provider),
    };
}

/** All providers that should appear in a channel /model picker. */
export async function listModelPickerProviders(): Promise<ModelPickerProvider[]> {
    const result: ModelPickerProvider[] = [];

    for (const provider of databaseService.getEnabledProviders()) {
        result.push({
            id: provider.id,
            name: provider.name,
            type: provider.type,
            isPlugin: false,
            enabledModels: parseDbProviderModels(provider),
        });
    }

    try {
        const pluginInfos = await providerRegistry.getAllProvidersInfo();
        for (const info of pluginInfos) {
            if (!info.isAuthenticated && info.authType !== 'none') continue;
            const enabledModels = getPluginProviderEnabledModels(info.id);
            if (enabledModels.length === 0) continue;
            result.push({ id: info.id, name: info.name, type: 'plugin', isPlugin: true, enabledModels });
        }
    } catch (error) {
        console.error('[ModelPicker] Failed to enumerate plugin providers:', error);
    }

    return result;
}
