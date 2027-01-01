import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
    enabledProviders: [] as Array<Record<string, unknown>>,
    providerById: new Map<string, Record<string, unknown>>(),
}));

vi.mock('../database-sqlite', () => ({
    databaseService: {
        getEnabledProviders: () => mocks.enabledProviders,
        getProviderByIdFromDatabaseOnly: (id: string) => mocks.providerById.get(id),
        getSettings: () => null,
    },
}));

vi.mock('../plugins/providerRegistry', () => ({
    providerRegistry: {
        isPluginProvider: () => false,
        getProviderInfo: vi.fn(async () => null),
        getAllProvidersInfo: vi.fn(async () => []),
    },
}));

import { getModelPickerProvider, listModelPickerProviders } from './model-picker-providers';

describe('model-picker-providers Magpie image filtering', () => {
    beforeEach(() => {
        mocks.enabledProviders = [];
        mocks.providerById.clear();
    });

    it('keeps Magpie chat models with capabilityOverrides.imageOutput=true while hiding image-only drawers', async () => {
        const magpie = {
            id: 'magpie',
            name: 'Magpie',
            type: 'custom',
            models: JSON.stringify([
                'codex/gpt-6.3-astra',
                'custom/qwen4-max',
                'siliconflow/Qwen/Qwen-Image',
                'siliconflow/Qwen/Qwen-Image-Edit',
                'custom/doubao-seedream-5.5',
                'custom/doubao-seedream-4',
            ]),
            availableModels: [
                {
                    id: 'codex/gpt-6.3-astra',
                    capabilities: { vision: true, imageOutput: false, functionCalling: true },
                    capabilityOverrides: { imageOutput: true },
                },
                {
                    id: 'custom/qwen4-max',
                    capabilityOverrides: { imageOutput: true },
                },
                {
                    id: 'siliconflow/Qwen/Qwen-Image',
                    capabilities: { imageOutput: true },
                },
                {
                    id: 'siliconflow/Qwen/Qwen-Image-Edit',
                    capabilities: { imageOutput: true },
                    capabilityOverrides: { imageOutput: true },
                },
                {
                    id: 'custom/doubao-seedream-5.5',
                    capabilityOverrides: { imageOutput: true },
                },
                {
                    id: 'custom/doubao-seedream-4',
                    capabilities: { imageOutput: true },
                    capabilityOverrides: { imageOutput: false },
                },
            ],
        };
        mocks.enabledProviders = [magpie];
        mocks.providerById.set('magpie', magpie);

        const listed = await listModelPickerProviders();
        expect(listed).toHaveLength(1);
        expect(listed[0].enabledModels).toEqual(['codex/gpt-6.3-astra', 'custom/qwen4-max', 'custom/doubao-seedream-4']);

        const single = await getModelPickerProvider('magpie');
        expect(single?.enabledModels).toEqual(['codex/gpt-6.3-astra', 'custom/qwen4-max', 'custom/doubao-seedream-4']);
    });

    it('keeps image models on non-Magpie providers', async () => {
        const openai = {
            id: 'openai',
            name: 'OpenAI',
            type: 'openai',
            models: ['gpt-image-2'],
            availableModels: [{ id: 'gpt-image-2', capabilityOverrides: { imageOutput: true } }],
        };
        mocks.enabledProviders = [openai];

        const listed = await listModelPickerProviders();
        expect(listed[0].enabledModels).toEqual(['gpt-image-2']);
    });
});
