/* eslint-disable @typescript-eslint/no-explicit-any */
import { EventEmitter } from 'events';
import { describe, expect, it, vi } from 'vitest';
import { DiscordBot, parseInteractionCustomIdPrefixes, shouldIgnoreInteractionCustomId } from './discord-bot';

function makeInteractionBot(opts: {
    prefixes?: unknown;
    onComponentInteraction?: (channelId: string, userId: string, customId: string) => Promise<{ content: string; components?: any[] } | null>;
}) {
    const client = new EventEmitter();
    const bot = Object.create(DiscordBot.prototype) as DiscordBot;
    Object.assign(bot, {
        client,
        ignoreInteractionCustomIdPrefixes: parseInteractionCustomIdPrefixes(opts.prefixes),
        onComponentInteraction: opts.onComponentInteraction,
    });
    (bot as any).setupEventHandlers();

    const emitInteraction = async (interaction: Record<string, unknown>) => {
        const listeners = client.listeners('interactionCreate') as Array<(i: any) => Promise<void>>;
        expect(listeners).toHaveLength(1);
        await listeners[0](interaction);
    };

    return { emitInteraction };
}

function buttonInteraction(customId: unknown) {
    return {
        isButton: () => true,
        isStringSelectMenu: () => false,
        customId,
        channelId: 'ch-1',
        user: { id: 'u-1' },
        update: vi.fn(async () => {}),
        deferUpdate: vi.fn(async () => {}),
    };
}

function selectInteraction(customId: unknown, values: string[]) {
    return {
        isButton: () => false,
        isStringSelectMenu: () => true,
        customId,
        values,
        channelId: 'ch-1',
        user: { id: 'u-1' },
        update: vi.fn(async () => {}),
        deferUpdate: vi.fn(async () => {}),
    };
}

describe('parseInteractionCustomIdPrefixes', () => {
    it('accepts valid arrays, trims whitespace, and deduplicates while preserving order', () => {
        expect(parseInteractionCustomIdPrefixes(['ext:', ' partner_ ', 'ext:', 'partner_'])).toEqual(['ext:', 'partner_']);
    });

    it('accepts a JSON-encoded string array', () => {
        expect(parseInteractionCustomIdPrefixes('["ext:"," partner_ ","","  ",123,null]')).toEqual(['ext:', 'partner_']);
    });

    it('drops invalid types, blank entries, and malformed JSON safely', () => {
        expect(parseInteractionCustomIdPrefixes(undefined)).toEqual([]);
        expect(parseInteractionCustomIdPrefixes(null)).toEqual([]);
        expect(parseInteractionCustomIdPrefixes(42)).toEqual([]);
        expect(parseInteractionCustomIdPrefixes(true)).toEqual([]);
        expect(parseInteractionCustomIdPrefixes({ prefix: 'ext:' })).toEqual([]);
        expect(parseInteractionCustomIdPrefixes('not json')).toEqual([]);
        expect(parseInteractionCustomIdPrefixes('{"a":1}')).toEqual([]);
        expect(parseInteractionCustomIdPrefixes('123')).toEqual([]);
        expect(parseInteractionCustomIdPrefixes(['', '   ', '\t\n', 1, false, null, undefined, {}])).toEqual([]);
    });
});

describe('shouldIgnoreInteractionCustomId', () => {
    it('matches exact case-sensitive prefixes only', () => {
        expect(shouldIgnoreInteractionCustomId('ext:approve', ['ext:'])).toBe(true);
        expect(shouldIgnoreInteractionCustomId('EXT:approve', ['ext:'])).toBe(false);
        expect(shouldIgnoreInteractionCustomId('other:ext:approve', ['ext:'])).toBe(false);
    });

    it('returns false for empty inputs or unnormalized empty prefixes', () => {
        expect(shouldIgnoreInteractionCustomId('', ['ext:'])).toBe(false);
        expect(shouldIgnoreInteractionCustomId(undefined, ['ext:'])).toBe(false);
        expect(shouldIgnoreInteractionCustomId('ext:approve', [])).toBe(false);
        expect(shouldIgnoreInteractionCustomId('ext:approve', [''])).toBe(false);
    });
});

describe('DiscordBot interactionCreate prefix filtering', () => {
    it('preserves default ACK behavior for unknown buttons when no prefixes are configured', async () => {
        const onComponentInteraction = vi.fn(async () => null);
        const { emitInteraction } = makeInteractionBot({ onComponentInteraction });
        const interaction = buttonInteraction('ct_other_button');

        await emitInteraction(interaction);

        expect(onComponentInteraction).toHaveBeenCalledWith('ch-1', 'u-1', 'ct_other_button');
        expect(interaction.update).not.toHaveBeenCalled();
        expect(interaction.deferUpdate).toHaveBeenCalledTimes(1);
    });

    it('skips handling and ACK for buttons whose customId matches a configured prefix', async () => {
        const onComponentInteraction = vi.fn(async () => ({ content: 'updated' }));
        const { emitInteraction } = makeInteractionBot({
            prefixes: ['ext:', 'partner_'],
            onComponentInteraction,
        });
        const matched = buttonInteraction('ext:approve');
        const unmatched = buttonInteraction('ct_other_button');

        await emitInteraction(matched);
        await emitInteraction(unmatched);

        expect(matched.update).not.toHaveBeenCalled();
        expect(matched.deferUpdate).not.toHaveBeenCalled();
        expect(onComponentInteraction).toHaveBeenCalledTimes(1);
        expect(onComponentInteraction).toHaveBeenCalledWith('ch-1', 'u-1', 'ct_other_button');
        expect(unmatched.update).toHaveBeenCalledWith({ content: 'updated' });
        expect(unmatched.deferUpdate).not.toHaveBeenCalled();
    });

    it('skips deferUpdate for matching prefixes even when onComponentInteraction is unset', async () => {
        const { emitInteraction } = makeInteractionBot({ prefixes: ['ext:'] });
        const matched = buttonInteraction('ext:confirm');
        const unmatched = buttonInteraction('ct_other_button');

        await emitInteraction(matched);
        await emitInteraction(unmatched);

        expect(matched.deferUpdate).not.toHaveBeenCalled();
        expect(unmatched.deferUpdate).toHaveBeenCalledTimes(1);
    });

    it('matches select menus by raw customId rather than selected values[0]', async () => {
        const onComponentInteraction = vi.fn(async () => ({ content: 'picked' }));
        const { emitInteraction } = makeInteractionBot({
            prefixes: ['ext:'],
            onComponentInteraction,
        });

        // Raw customId matches prefix, value does not -> must skip without ACK
        const ignoredSelect = selectInteraction('ext:menu', ['plain_value']);
        await emitInteraction(ignoredSelect);
        expect(onComponentInteraction).not.toHaveBeenCalled();
        expect(ignoredSelect.update).not.toHaveBeenCalled();
        expect(ignoredSelect.deferUpdate).not.toHaveBeenCalled();

        // Raw customId does not match prefix, value starts with prefix -> must still handle
        const handledSelect = selectInteraction('model_select', ['ext:value_payload']);
        await emitInteraction(handledSelect);
        expect(onComponentInteraction).toHaveBeenCalledWith('ch-1', 'u-1', 'ext:value_payload');
        expect(handledSelect.update).toHaveBeenCalledWith({ content: 'picked' });
        expect(handledSelect.deferUpdate).not.toHaveBeenCalled();
    });

    it('falls back to default ACK behavior for invalid prefix configurations', async () => {
        for (const invalidConfig of [null, 123, 'not-json', '{}', ['', '   ', 42, null, {}]]) {
            const onComponentInteraction = vi.fn(async () => null);
            const { emitInteraction } = makeInteractionBot({
                prefixes: invalidConfig,
                onComponentInteraction,
            });
            const interaction = buttonInteraction('ext:approve');

            await emitInteraction(interaction);

            expect(onComponentInteraction).toHaveBeenCalledTimes(1);
            expect(interaction.deferUpdate).toHaveBeenCalledTimes(1);
        }
    });
});
