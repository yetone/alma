import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebSocket } from 'ws';

const mocks = vi.hoisted(() => ({ sqlite: vi.fn(), thread: vi.fn(), mappings: vi.fn(), create: vi.fn(), remap: vi.fn(), addMessage: vi.fn() }));
vi.mock('../headless/electron-shim', () => ({ BrowserWindow: class {}, ipcMain: {} }));
vi.mock('fs', () => ({ default: {}, appendFileSync: vi.fn() }));
vi.mock('./telegram-bot', () => ({ TelegramBot: class {} }));
vi.mock('../whisper-service', () => ({ whisperService: {} }));
vi.mock('../network', () => ({ networkFetch: vi.fn() }));
vi.mock('../tools/setReaction', () => ({ setPendingReactionCallback: vi.fn() }));
vi.mock('../tools/sendVoice', () => ({ setPendingSendVoiceCallback: vi.fn() }));
vi.mock('../tools/createThread', () => ({ setPendingSwitchCallback: vi.fn() }));
vi.mock('./channel-mapping', () => ({ channelMappingService: {}, getWorkspaceIdForChannel: vi.fn() }));
vi.mock('./model-picker-providers', () => ({ listModelPickerProviders: vi.fn(), getModelPickerProvider: vi.fn() }));
vi.mock('./tts-utils', () => ({ shouldSendVoiceSmart: vi.fn() }));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getSqlite: mocks.sqlite,
        getThreadById: mocks.thread,
        getMessagesByThreadId: vi.fn(() => []),
        getChannelMappingsByThreadId: mocks.mappings,
        createThread: mocks.create,
        setActiveChannelMapping: mocks.remap,
        addMessage: mocks.addMessage,
    },
}));
import { MessageBridge } from './message-bridge';

beforeEach(() => vi.resetAllMocks());
function fixture() {
    const bridge = new MessageBridge({ enabled: false, botToken: 'fixture' }, 1);
    const generation = {
        chatId: -100123,
        threadId: 'owned',
        accumulatedText: '',
        toolStatus: [],
        completed: false,
        stopTyping: vi.fn(),
        userMessageText: 'fixture request',
    };
    bridge['activeGenerations'].set('owned', generation);
    return { bridge, generation };
}

describe('Telegram bridge event ownership and recovery', () => {
    it('keeps delegated media and sends on the originating Telegram account', () => {
        const main = MessageBridge.headless({ enabled: true, botToken: 'first' }, 1);
        const trader = MessageBridge.headless({ enabled: true, botToken: 'second' }, 1, undefined, 'go-telegram:trader');
        expect(main['goBrainId']).toBe('go-telegram');
        expect(trader['goBrainId']).toBe('go-telegram:trader');
        expect(trader.botToken).toBe('second');
        expect(trader['bot']).not.toBe(main['bot']);
    });
    it('ignores malformed envelopes without clearing or changing a live generation', () => {
        const { bridge, generation } = fixture();
        for (const value of [null, [], {}, { type: 'message_delta', data: null }, { type: 'generation_completed', data: { threadId: 42 } }]) {
            expect(() => bridge['handleWsMessage'](value)).not.toThrow();
        }
        expect(bridge['activeGenerations'].get('owned')).toBe(generation);
        expect(generation.stopTyping).not.toHaveBeenCalled();
    });
    it('accumulates exact text for the owning thread, not another thread or malformed text', () => {
        const { bridge, generation } = fixture();
        bridge['handleWsMessage']({
            type: 'message_delta',
            data: { threadId: 'other', messageId: 'other-message', deltas: [{ type: 'text_append', partType: 'text', text: 'wrong' }] },
        });
        bridge['handleWsMessage']({
            type: 'message_delta',
            data: {
                threadId: 'owned',
                messageId: 'owned-message',
                deltas: [
                    { type: 'part_add', part: { type: 'text', text: ' 第一字' } },
                    { type: 'text_append', partType: 'text', text: '\n"原文" 🙂' },
                    { type: 'text_append', partType: 'text', text: { invalid: 'not text' } },
                ],
            },
        });
        expect(generation.accumulatedText).toBe(' 第一字\n"原文" 🙂');
    });
    it('builds the reply from the first row and the deltas after it', () => {
        const { bridge, generation } = fixture();
        const bot = { sendMessage: vi.fn(async () => 1), setReaction: vi.fn(async () => {}) };
        bridge['bot'] = bot as never;
        const row = { id: 'a1', threadId: 'owned', message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'Short ', state: 'streaming' }] } };
        bridge['handleWsMessage']({ type: 'message_added', data: row });
        bridge['handleWsMessage']({ type: 'message_added', data: { ...row, threadId: 'other' } });
        bridge['handleWsMessage']({
            type: 'message_delta',
            data: { threadId: 'owned', messageId: 'a1', deltas: [{ type: 'text_append', partType: 'text', text: 'answer from the mock.' }] },
        });
        expect(generation.accumulatedText).toBe('Short answer from the mock.');
        // The first tool call sends the text so far, whole.
        bridge['handleWsMessage']({
            type: 'message_delta',
            data: { threadId: 'owned', messageId: 'a1', deltas: [{ type: 'part_add', part: { type: 'tool-Bash' } }] },
        });
        expect(bot.sendMessage).toHaveBeenCalledWith(-100123, 'Short answer from the mock.', undefined, undefined, undefined);
    });
    it('sends nothing for NO_REPLY', async () => {
        const { bridge, generation } = fixture();
        const send = vi.fn(async () => {});
        Object.assign(bridge, { bot: { sendMessage: vi.fn(async () => {}) }, sendReply: send });
        const deliver = (accumulatedText: string) => bridge['deliverResponse']({ ...generation, accumulatedText } as never, 'owned');
        await deliver('NO_REPLY');
        await deliver('**NO_REPLY**');
        expect(send).not.toHaveBeenCalled();
        await deliver('NO_REPLY is the word it uses.');
        expect(send).toHaveBeenCalledTimes(1);
    });

    it('does not delete a live thread when another thread in the same chat completes', async () => {
        const { bridge, generation } = fixture();
        mocks.sqlite.mockReturnValue({ prepare: () => ({ get: () => ({ external_chat_id: '-100123' }) }) });
        mocks.thread.mockReturnValue(undefined);
        await bridge['handleGenerationCompleted']({ threadId: 'different-thread' });
        expect(bridge['activeGenerations'].get('owned')).toBe(generation);
        expect(generation.stopTyping).not.toHaveBeenCalled();
    });
    it('does not recover by remapping an inactive or different-platform mapping', async () => {
        const { bridge } = fixture();
        mocks.mappings.mockReturnValue([
            { platform: 'discord', isActive: true, externalChatId: '-100123' },
            { platform: 'telegram', isActive: false, externalChatId: '-100123' },
            { platform: 'telegram', isActive: true, externalChatId: '-999' },
        ]);
        const reply = vi.fn().mockResolvedValue(undefined);
        bridge['sendReply'] = reply;
        await bridge['handleGenerationError']({ threadId: 'owned', error: 'string too long' });
        expect(mocks.create).not.toHaveBeenCalled();
        expect(mocks.remap).not.toHaveBeenCalled();
        expect(reply).toHaveBeenCalled();
        expect(bridge['activeGenerations'].has('owned')).toBe(false);
    });
    it('moves recovery tracking and the generation request to the same new thread', async () => {
        const { bridge } = fixture();
        mocks.mappings.mockReturnValue([{ platform: 'telegram', isActive: true, externalChatId: '-100123', externalUserId: 'fixture-user' }]);
        mocks.thread.mockReturnValue({ title: 'fixture title', model: 'fixture:model' });
        mocks.create.mockReturnValue({ id: 'recovered' });
        const send = vi.fn();
        bridge['ws'] = { readyState: 1, send } as unknown as WebSocket;
        await bridge['handleGenerationError']({ threadId: 'owned', error: 'string too long' });
        expect(bridge['activeGenerations'].has('owned')).toBe(false);
        expect(bridge['activeGenerations'].get('recovered')?.threadId).toBe('recovered');
        expect(mocks.remap).toHaveBeenCalledWith('telegram', '-100123', 'fixture-user', 'recovered');
        expect(JSON.parse(send.mock.calls[0][0])).toEqual({
            type: 'generate_response',
            data: { threadId: 'recovered', model: 'fixture:model', userMessage: null, source: 'telegram-group' },
        });
    });
    it('refreshes lastActivity on subagent_message_delta for the parent thread', () => {
        const { bridge, generation } = fixture();
        const gen = generation as Record<string, unknown>;
        gen.generationTimer = {};
        gen.lastActivity = 1000;
        bridge['handleWsMessage']({
            type: 'subagent_message_delta',
            data: { context: { threadId: 'owned', parentToolCallId: 'tc_1' }, deltas: [] },
        });
        expect(Number(gen.lastActivity)).toBeGreaterThan(1000);
    });
});
