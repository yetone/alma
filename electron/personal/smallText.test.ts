import { beforeEach, describe, expect, it, vi } from 'vitest';
import { getAIModelByProviderId } from '../ai-model';
import { getEffectiveToolModel, getMemoryToolModel } from '../tool-model';
import { personalSmallText } from './smallText';

const db = vi.hoisted(() => ({ getSettings: vi.fn(), getAllProviders: vi.fn() }));
vi.mock('../database-sqlite', () => ({ databaseService: db }));
vi.mock('../plugins/providerRegistry', () => ({ providerRegistry: { list: () => [] } }));
vi.mock('../ai-model', () => ({ getAIModelByProviderId: vi.fn(async () => ({})) }));
vi.mock('../network', () => ({ toolModelTimeoutMs: (ms: number) => ms }));
vi.mock('ai', () => ({ generateText: async () => ({ text: ' CHAT hello ' }) }));

describe('busy main chat model', () => {
    beforeEach(() => vi.clearAllMocks());

    const set = (quickReplyModel?: unknown) => {
        db.getSettings.mockReturnValue({
            settingsData: JSON.stringify({ toolModel: { model: 'p:tool', thinking: 'medium' }, quickReplyModel }),
        });
    };

    it.each([undefined, {}, { model: '', thinking: 'high' }, { model: '  ', thinking: 'model' }])(
        'inherits both tool settings without a model (%j)',
        async quick => {
            set(quick);
            expect(await personalSmallText('s', 'p', undefined, true)).toBe('CHAT hello');
            expect(getAIModelByProviderId).toHaveBeenCalledWith('p', 'tool', { auxThinking: 'medium' });
        }
    );

    it('retains automatic selection on an old installation', async () => {
        db.getSettings.mockReturnValue(undefined);
        db.getAllProviders.mockReturnValue([{ id: 'auto', type: 'openai', enabled: true, apiKey: 'test' }]);
        await personalSmallText('s', 'p', undefined, true);
        expect(getAIModelByProviderId).toHaveBeenCalledWith('auto', 'gpt-4o-mini', { auxThinking: undefined });
    });

    it('isolates plugin replies from other completions, titles, memory and the main retry', async () => {
        set({ model: 'plugin:local:provider:fast:v2', thinking: 'high' });
        await personalSmallText('s', 'busy', undefined, true);
        await personalSmallText('s', 'triage');
        await personalSmallText('s', 'retry', 'p:main');
        expect(vi.mocked(getAIModelByProviderId).mock.calls).toEqual([
            ['plugin:local:provider', 'fast:v2', { auxThinking: 'high' }],
            ['p', 'tool', { auxThinking: undefined }],
            ['p', 'main', { auxThinking: undefined }],
        ]);
        expect((await getEffectiveToolModel()).model).toBe('p:tool');
        expect((await getMemoryToolModel()).model).toBe('p:tool');
    });

    it('uses independent thinking even on the same model', async () => {
        set({ model: 'p:tool' });
        await personalSmallText('s', 'p', undefined, true);
        expect(getAIModelByProviderId).toHaveBeenLastCalledWith('p', 'tool', { auxThinking: 'least' });
        set({ model: 'p:tool', thinking: 'model' });
        await personalSmallText('s', 'p', undefined, true);
        expect(getAIModelByProviderId).toHaveBeenLastCalledWith('p', 'tool', { auxThinking: 'model' });
    });
});
