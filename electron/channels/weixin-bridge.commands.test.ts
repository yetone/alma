/* eslint-disable @typescript-eslint/no-explicit-any */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
    messages: vi.fn(),
    settings: { current: {} as Record<string, any> },
    threads: new Map<string, { id: string; title: string; model?: string }>(),
    mappings: [] as Array<{ threadId: string; isActive: boolean }>,
    getOrCreateMapping: vi.fn(),
    setActiveThread: vi.fn(),
    providers: vi.fn(),
}));

vi.mock('./weixin-bot', () => ({ WeixinBot: class {} }));
vi.mock('./model-picker-providers', () => ({ listModelPickerProviders: mocks.providers }));
vi.mock('./channel-mapping', () => ({
    channelMappingService: {
        getOrCreateMapping: mocks.getOrCreateMapping,
        setActiveThread: mocks.setActiveThread,
        getActiveMapping: () => mocks.mappings.find(m => m.isActive),
        getUserMappings: () => mocks.mappings,
    },
    getWorkspaceIdForChannel: vi.fn(),
}));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getMessagesByThreadId: mocks.messages,
        getSettings: () => ({ settingsData: JSON.stringify(mocks.settings.current) }),
        saveSettings: (data: string) => (mocks.settings.current = JSON.parse(data)),
        getThreadById: (id: string) => mocks.threads.get(id),
        updateThread: (id: string, patch: Record<string, unknown>) => Object.assign(mocks.threads.get(id) ?? {}, patch),
        createThread: (title: string) => {
            const thread = { id: `t${mocks.threads.size + 1}`, title };
            mocks.threads.set(thread.id, thread);
            return thread;
        },
    },
}));

import { WebSocket } from 'ws';
import type { MediaAttachment } from './weixin-bot';
import { WeixinBridge, parseWeixinCommand, weixinThreadTitle } from './weixin-bridge';

function fixture() {
    const bridge = new WeixinBridge({ enabled: false } as never, 1);
    const bot = { sendReply: vi.fn(async () => {}), sendTextMessage: vi.fn(async () => {}) };
    const ws = { send: vi.fn(), readyState: WebSocket.OPEN };
    (bridge as any).bot = bot;
    (bridge as any).ws = ws;
    const send = (text: string, media?: MediaAttachment[]) => (bridge as any).handleMessage('wx-user', text, '', media) as Promise<{ text?: string }>;
    const sent = () => ws.send.mock.calls.map(([raw]) => JSON.parse(raw as string));
    return { bridge, bot, ws, send, sent };
}

describe('parseWeixinCommand', () => {
    it('recognises the bridge commands and their arguments', () => {
        expect(parseWeixinCommand('/new 旅行计划')).toEqual({ command: 'new', args: '旅行计划' });
        expect(parseWeixinCommand(' /THREADS ')).toEqual({ command: 'threads', args: '' });
        expect(parseWeixinCommand('/thread 2')).toEqual({ command: 'thread', args: '2' });
        expect(parseWeixinCommand('/continue 2')).toEqual({ command: 'continue', args: '2' });
    });

    it('leaves paths and unknown slashes to the model', () => {
        expect(parseWeixinCommand('/Users/me/a.txt 是什么')).toBeNull();
        expect(parseWeixinCommand('/tmp')).toBeNull();
        expect(parseWeixinCommand('hello /stop')).toBeNull();
    });
});

describe('weixinThreadTitle', () => {
    it('names the thread after the first message, not the openid', () => {
        expect(weixinThreadTitle('帮我写一首诗')).toBe('WeChat: 帮我写一首诗');
        expect(weixinThreadTitle('[引用: 旧消息]\n这是什么意思')).toBe('WeChat: 这是什么意思');
        expect(weixinThreadTitle('x'.repeat(60))).toBe(`WeChat: ${'x'.repeat(40)}…`);
        expect(weixinThreadTitle('', [{ type: 'image' }])).toBe('WeChat: [图片]');
    });
});

describe('WeixinBridge commands', () => {
    beforeEach(() => {
        vi.useFakeTimers();
        mocks.messages.mockReturnValue([]);
        mocks.settings.current = { chat: { defaultModel: 'p:base' } };
        mocks.threads.clear();
        mocks.mappings.length = 0;
        mocks.getOrCreateMapping.mockReset();
        mocks.setActiveThread.mockReset();
        mocks.providers.mockResolvedValue([{ id: 'p', name: 'P', enabledModels: ['base', 'fast'] }]);
    });
    afterEach(() => vi.useRealTimers());

    it('/new starts a thread linked to the current one and makes it active', async () => {
        const { send, sent } = fixture();
        mocks.threads.set('t0', { id: 't0', title: 'WeChat: old' });
        mocks.mappings.push({ threadId: 't0', isActive: true });
        const reply = await send('/new 旅行');
        expect(reply.text).toContain('旅行');
        expect(mocks.setActiveThread).toHaveBeenCalledWith('weixin', 'wx-user', 'wx-user', 't2');
        expect(sent()).toHaveLength(0);
    });

    it('/threads lists conversations and /thread <n> switches', async () => {
        const { send } = fixture();
        mocks.threads.set('a', { id: 'a', title: 'First' });
        mocks.threads.set('b', { id: 'b', title: 'Second' });
        mocks.mappings.push({ threadId: 'a', isActive: true }, { threadId: 'b', isActive: false });
        const list = await send('/threads');
        expect(list.text).toContain('1. First ✅');
        expect(list.text).toContain('2. Second');
        expect((await send('/thread 2')).text).toContain('Second');
        expect(mocks.setActiveThread).toHaveBeenCalledWith('weixin', 'wx-user', 'wx-user', 'b');
        expect((await send('/thread 9')).text).toContain('9');
    });

    it('/model lists numbered models and /model <n> switches weixin.defaultModel', async () => {
        const { send } = fixture();
        const list = await send('/model');
        expect(list.text).toContain('p:base');
        expect(list.text).toContain('2. p:fast');
        expect((await send('/model 2')).text).toContain('p:fast');
        expect(mocks.settings.current.weixin.defaultModel).toBe('p:fast');
        await send('/model base');
        expect(mocks.settings.current.weixin.defaultModel).toBe('p:base');
    });

    it('/stop stops the running generation and releases its handler', async () => {
        const { bridge, send, sent } = fixture();
        const first = (bridge as any).generateAndWait('t1', 'wx-user', 'p:base', 'hi') as Promise<{ text?: string }>;
        expect((await send('/stop')).text).toContain('停止');
        expect(sent().some(m => m.type === 'stop_generation' && m.data.threadId === 't1')).toBe(true);
        await expect(first).resolves.toEqual({});
        expect((await send('/stop')).text).toContain('没有');
    });

    it('/help lists every command', async () => {
        const { send } = fixture();
        const help = (await send('/help')).text ?? '';
        for (const c of ['/new', '/threads', '/thread', '/stop', '/model']) expect(help).toContain(c);
    });
});

describe('WeixinBridge messages while generating', () => {
    beforeEach(() => {
        vi.useFakeTimers();
        mocks.messages.mockReturnValue([]);
        mocks.settings.current = { chat: { defaultModel: 'p:base' } };
        mocks.threads.clear();
        mocks.threads.set('t1', { id: 't1', title: 'WeChat: hi' });
        mocks.getOrCreateMapping.mockReset();
        mocks.getOrCreateMapping.mockResolvedValue({ threadId: 't1', isNew: false });
    });
    afterEach(() => vi.useRealTimers());

    const assistant = (id: string, text: string) => ({ id, message: { role: 'assistant', parts: [{ type: 'text', text }] } });
    const user = (id: string, text: string) => ({ id, message: { role: 'user', parts: [{ type: 'text', text }] } });
    const complete = async (bridge: WeixinBridge, assistantMessageId: string) => {
        (bridge as any).handleWsMessage({ type: 'generation_completed', data: { threadId: 't1', assistantMessageId } });
        await vi.advanceTimersByTimeAsync(0);
    };

    it('keeps photos captionless on new and running turns and preserves a question the sender actually typed', async () => {
        const { bridge, send, sent } = fixture();
        const image: MediaAttachment = { type: 'image', mimeType: 'image/jpeg', buffer: Buffer.from('IMG') };
        const file = { type: 'file', mediaType: 'image/jpeg', url: 'data:image/jpeg;base64,SU1H' };
        const caption = 'What is in this image?';
        const first = send('', [image]);
        await vi.advanceTimersByTimeAsync(0);
        await send('  ', [image, image]);
        await send(caption, [image]);
        expect(sent().map(m => m.type)).toEqual(['generate_response', 'steer_generation', 'steer_generation']);
        expect(sent().map(m => m.data.userMessage.parts)).toEqual([[file], [file, file], [{ type: 'text', text: caption }, file]]);
        mocks.messages.mockReturnValue([assistant('a1', 'done')]);
        await complete(bridge, 'a1');
        await expect(first).resolves.toMatchObject({ text: 'done' });
    });

    it('steers the running turn instead of starting a second one, and both handlers settle', async () => {
        const { bridge, bot, send, sent } = fixture();
        const first = send('first');
        await vi.advanceTimersByTimeAsync(0);
        const second = await send('also this');
        expect(second).toEqual({});
        expect(sent().map(m => m.type)).toEqual(['generate_response', 'steer_generation']);

        // Folded: the steer row sits before the answer; one reply covers both.
        mocks.messages.mockReturnValue([user('u1', 'first'), user('user-steer-1', 'also this'), assistant('a1', 'both done')]);
        await complete(bridge, 'a1');
        await expect(first).resolves.toMatchObject({ text: 'both done' });
        expect((bridge as any).steeredThreads.size).toBe(0);
        await complete(bridge, 'a1');
        expect(bot.sendReply).not.toHaveBeenCalled();
    });

    it('delivers the fallback turn when the steer raced the end of the running one', async () => {
        const { bridge, bot, send } = fixture();
        const first = send('first');
        await vi.advanceTimersByTimeAsync(0);
        await send('late follow-up');

        mocks.messages.mockReturnValue([user('u1', 'first'), assistant('a1', 'answer one')]);
        await complete(bridge, 'a1');
        await expect(first).resolves.toMatchObject({ text: 'answer one' });

        mocks.messages.mockReturnValue([user('u1', 'first'), assistant('a1', 'answer one'), user('u2', 'late follow-up'), assistant('a2', 'answer two')]);
        await complete(bridge, 'a2');
        expect(bot.sendReply).toHaveBeenCalledWith('wx-user', expect.objectContaining({ text: 'answer two' }));
    });
});
