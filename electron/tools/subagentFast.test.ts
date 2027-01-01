import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const local = vi.hoisted(() => ({
    settings: { subagentFastMode: 'inherit', profiles: [] as { id: string; fastMode?: string }[] },
    threadFast: null as boolean | null,
    models: [] as object[],
    pluginModels: [] as object[],
}));

vi.mock('./managedAgents', async importOriginal => ({
    ...(await importOriginal<object>()),
    getManagedAgentsSettings: () => local.settings,
}));

import { databaseService } from '../database-sqlite';
import { providerRegistry } from '../plugins/providerRegistry';
import { resolveSubagentServiceTierHeader } from './agentExecutor';

const PRIORITY = { 'x-alma-service-tier': 'priority' };
const DEFAULT = { 'x-alma-service-tier': 'default' };
const tiers = ['default', 'priority'];

beforeEach(() => {
    Object.assign(local, { settings: { subagentFastMode: 'inherit', profiles: [] }, threadFast: null, models: [], pluginModels: [] });
    vi.spyOn(databaseService, 'getThreadById').mockImplementation((() => ({ id: 'th', fastMode: local.threadFast })) as never);
    vi.spyOn(databaseService, 'getProviderByIdFromDatabaseOnly').mockImplementation(((id: string) => (id === 'gw' ? { availableModels: local.models } : null)) as never);
    vi.spyOn(providerRegistry, 'isPluginProvider').mockImplementation(id => id.startsWith('plugin'));
    vi.spyOn(providerRegistry, 'getModels').mockImplementation((async () => local.pluginModels) as never);
});
afterEach(() => vi.restoreAllMocks());

describe("a subagent's Fast on a gateway or custom provider's model (X: @zyh6036)", () => {
    it("follows the chat's choice", async () => {
        local.models = [{ id: 'm', capabilities: { serviceTiers: tiers } }];
        await expect(resolveSubagentServiceTierHeader('gw:m', 'th', undefined)).resolves.toEqual({});
        local.threadFast = true;
        await expect(resolveSubagentServiceTierHeader('gw:m', 'th', undefined)).resolves.toEqual(PRIORITY);
        local.threadFast = false;
        await expect(resolveSubagentServiceTierHeader('gw:m', 'th', undefined)).resolves.toEqual(DEFAULT);
    });

    it("lets the Settings pin and the profile's own pin win, in that order", async () => {
        local.models = [{ id: 'm', capabilities: { serviceTiers: tiers } }];
        local.settings = { subagentFastMode: 'on', profiles: [{ id: 'slow', fastMode: 'off' }, { id: 'plain' }] };
        await expect(resolveSubagentServiceTierHeader('gw:m', 'th', undefined)).resolves.toEqual(PRIORITY);
        await expect(resolveSubagentServiceTierHeader('gw:m', 'th', 'plain')).resolves.toEqual(PRIORITY);
        await expect(resolveSubagentServiceTierHeader('gw:m', 'th', 'slow')).resolves.toEqual(DEFAULT);
        local.settings.subagentFastMode = 'off';
        local.threadFast = true;
        await expect(resolveSubagentServiceTierHeader('gw:m', 'th', undefined)).resolves.toEqual(DEFAULT);
    });

    it('asks for nothing where the model has no priority tier', async () => {
        local.threadFast = true;
        local.models = [
            { id: 'none', capabilities: {} },
            { id: 'flex', capabilities: { serviceTiers: ['flex'] } },
            { id: 'off', capabilities: { serviceTiers: tiers }, capabilityOverrides: { serviceTiers: [] } },
            { id: 'set', capabilities: {}, capabilityOverrides: { serviceTiers: tiers } },
        ];
        for (const id of ['none', 'flex', 'off', 'missing']) await expect(resolveSubagentServiceTierHeader(`gw:${id}`, 'th', undefined)).resolves.toEqual({});
        await expect(resolveSubagentServiceTierHeader('gone:m', 'th', undefined)).resolves.toEqual({});
        await expect(resolveSubagentServiceTierHeader(null, 'th', undefined)).resolves.toEqual({});
        await expect(resolveSubagentServiceTierHeader('gw:set', 'th', undefined)).resolves.toEqual(PRIORITY);
    });

    it("still reads a plugin's own model list", async () => {
        local.threadFast = true;
        local.pluginModels = [{ id: 'm', capabilities: { serviceTiers: tiers } }];
        await expect(resolveSubagentServiceTierHeader('plugin-x:m', 'th', undefined)).resolves.toEqual(PRIORITY);
    });
});
