import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../headless/electron-shim', () => ({ app: { getPath: () => path.join(os.tmpdir(), 'alma-weixin-ref-test') } }));

import { WeixinBot } from './weixin-bot';
import { RecentTextStore, parseWeixinJson, quoteContext } from './weixin-ref';

describe('quoteContext', () => {
    it('uses the inline quoted text when present', () => {
        expect(quoteContext({ title: 'Alma', message_item: { type: 1, text_item: { text: '你好' } } }, new RecentTextStore())).toBe('[引用: Alma | 你好]');
    });

    it('restores a quote that carries only svrid from remembered messages', () => {
        const store = new RecentTextStore();
        store.remember(['7301'], '明天下午三点开会');
        expect(quoteContext({ svrid: 7301 }, store)).toBe('[引用: 明天下午三点开会]');
        expect(quoteContext({ svrid: '7301' }, store)).toBe('[引用: 明天下午三点开会]');
    });

    it('says plainly when the quote cannot be restored instead of dropping it', () => {
        const ctx = quoteContext({ svrid: '999' }, new RecentTextStore());
        expect(ctx).toContain('无法还原');
        expect(ctx).toContain('999');
        expect(quoteContext({}, new RecentTextStore())).toContain('无法还原');
        expect(quoteContext(undefined, new RecentTextStore())).toBeNull();
    });

    it('keeps the store bounded', () => {
        const store = new RecentTextStore(2);
        store.remember(['a'], '1');
        store.remember(['b'], '2');
        store.remember(['c'], '3');
        expect(store.lookup(['a'])).toBeUndefined();
        expect(store.lookup(['c'])).toBe('3');
    });
});

describe('message ids (Discord: zixiangcode)', () => {
    it('keeps uint64 ids exact, so a remembered message matches the quote', () => {
        const raw =
            '{"msgs":[{"message_id":7301234567890123456,"item_list":[{"type":1,"msg_id": 7301234567890123457,"text_item":{"text":"say \\"message_id\\":1"}}]}],"ret":0}';
        const j = parseWeixinJson(raw);
        expect(j.msgs[0].message_id).toBe('7301234567890123456');
        expect(j.msgs[0].item_list[0].msg_id).toBe('7301234567890123457');
        expect(j.msgs[0].item_list[0].text_item.text).toBe('say "message_id":1');
        expect(j.msgs[0].item_list[0].type).toBe(1);
        expect(j.ret).toBe(0);
        // JSON.parse alone would have rounded it away from the quote's svr_id.
        expect(String(JSON.parse(raw).msgs[0].message_id)).not.toBe('7301234567890123456');
    });

    it('remembers across restarts', () => {
        const file = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'wx-recent-')), 'recent-texts.json');
        const a = new RecentTextStore(10, file);
        a.remember(['7301234567890123456'], '周五交报告');
        a.flush();
        expect(new RecentTextStore(10, file).lookup(['7301234567890123456'])).toBe('周五交报告');
    });
});

describe('WeixinBot quote replies', () => {
    let fetchMock: ReturnType<typeof vi.fn>;

    beforeEach(() => {
        fetchMock = vi.fn(async () => new Response(JSON.stringify({ ret: 0 })));
        vi.stubGlobal('fetch', fetchMock);
    });
    afterEach(() => vi.unstubAllGlobals());

    const msg = (id: number, items: unknown[]) => ({
        seq: id,
        message_id: id,
        message_type: 1,
        from_user_id: 'u1',
        to_user_id: 'bot',
        client_id: `c${id}`,
        create_time_ms: 0,
        item_list: items,
        context_token: 'ctx',
    });

    it('passes a quoted earlier message to the model when the quote has only svrid', async () => {
        const onMessage = vi.fn<ConstructorParameters<typeof WeixinBot>[0]>(async () => ({ text: '' }));
        const bot = new WeixinBot(onMessage);
        const b = bot as unknown as {
            credentials: unknown;
            rememberInbound(m: unknown): void;
            processMessages(u: string, m: unknown[]): Promise<void>;
            startTypingLoop(): () => void;
        };
        b.credentials = { bot_token: 't', base_url: 'https://weixin.fixture', bot_id: 'b', user_id: 'u' };
        b.startTypingLoop = () => () => {};

        const first = msg(41, [{ type: 1, text_item: { text: '帮我记一下：周五交报告' } }]);
        b.rememberInbound(first);
        const reply = msg(42, [{ type: 1, text_item: { text: '这个改到周六' }, ref_msg: { svrid: 41 } }]);
        await b.processMessages('u1', [reply]);
        expect(onMessage.mock.calls[0][1]).toBe('[引用: 帮我记一下：周五交报告]\n这个改到周六');

        const lost = msg(43, [{ type: 1, text_item: { text: '这个呢' }, ref_msg: { svrid: '123456' } }]);
        await b.processMessages('u1', [lost]);
        expect(onMessage.mock.calls[1][1]).toMatch(/^\[引用了一条消息（编号 123456），但无法还原其内容.*\]\n这个呢$/);
    });

    it("restores a quote of Alma's own reply by the id the send used", async () => {
        const bot = new WeixinBot(vi.fn());
        const b = bot as unknown as { credentials: unknown; recentTexts: RecentTextStore };
        b.credentials = { bot_token: 't', base_url: 'https://weixin.fixture', bot_id: 'b', user_id: 'u' };
        await bot.sendTextMessage('u1', '好的，已经记下了');
        const sent = JSON.parse((fetchMock.mock.calls[0][1] as { body: string }).body);
        expect(b.recentTexts.lookup([sent.msg.client_id])).toBe('好的，已经记下了');
    });
});
