import Database from 'better-sqlite3';
import { describe, expect, it } from 'vitest';
import { cacheKey, createLiveTranslator, detectLiveLang, parseTranslations, shouldTranslate } from './live-translate';

function rig(answer: (blocks: string[]) => (string | null)[] | 'throw') {
    const sqlite = new Database(':memory:');
    const calls: string[][] = [];
    const lines: string[] = [];
    const t = createLiveTranslator({
        sqlite: () => sqlite,
        settings: () => ({ mode: 'bilingual', target: 'zh-Hans', model: 'p:cheap' }),
        generate: async (_model, _system, prompt) => {
            const blocks = JSON.parse(prompt) as string[];
            calls.push(blocks);
            const a = answer(blocks);
            if (a === 'throw') throw new Error('provider down');
            return { text: JSON.stringify(a), model: 'p:cheap' };
        },
        log: line => lines.push(line),
    });
    return { t, calls, lines, sqlite };
}

describe('live translation', () => {
    it('asks the model once per block and answers the second time from the cache', async () => {
        const r = rig(blocks => blocks.map(b => `译:${b}`));
        const first = await r.t.translate(['Hello there.', '## Plan', 'Hello there.']);
        expect(first.translations).toEqual(['译:Hello there.', '译:## Plan', '译:Hello there.']);
        expect(first.hits).toBe(0);
        expect(r.calls).toEqual([['Hello there.', '## Plan']]);

        const again = await r.t.translate(['## Plan', 'Hello there.']);
        expect(again.translations).toEqual(['译:## Plan', '译:Hello there.']);
        expect(again.hits).toBe(2);
        expect(r.calls).toHaveLength(1);
        expect(r.lines.at(-1)).toMatch(/2 block\(s\) auto → zh-Hans: 0 not to translate, 2 cache hit\(s\), 0 translated/);
    });

    it('shares a call already running for the same block', async () => {
        let release!: () => void;
        const gate = new Promise<void>(res => (release = res));
        const sqlite = new Database(':memory:');
        let calls = 0;
        const t = createLiveTranslator({
            sqlite: () => sqlite,
            settings: () => ({}),
            generate: async (_m, _s, prompt) => {
                calls++;
                await gate;
                return { text: JSON.stringify((JSON.parse(prompt) as string[]).map(b => `T ${b}`)), model: null };
            },
            log: () => {},
        });
        const a = t.translate(['One block.']);
        const b = t.translate(['One block.']);
        release();
        expect((await a).translations).toEqual(['T One block.']);
        expect((await b).translations).toEqual(['T One block.']);
        expect(calls).toBe(1);
    });

    it('answers null when the model fails, and caches nothing', async () => {
        let fail = true;
        const r = rig(blocks => (fail ? 'throw' : blocks.map(b => `ok ${b}`)));
        expect((await r.t.translate(['Some prose.'])).translations).toEqual([null]);
        fail = false;
        expect((await r.t.translate(['Some prose.'])).translations).toEqual(['ok Some prose.']);
        expect(r.calls).toHaveLength(2);
    });

    it('drops an answer whose length does not match', async () => {
        const r = rig(() => ['only one']);
        expect((await r.t.translate(['First.', 'Second.'])).translations).toEqual([null, null]);
        const n = r.sqlite.prepare('SELECT COUNT(*) AS n FROM live_translations').get() as { n: number };
        expect(n.n).toBe(0);
    });

    it('keys the cache by target and trimmed text', () => {
        expect(cacheKey('zh-Hans', ' Hi. ')).toBe(cacheKey('zh-Hans', 'Hi.'));
        expect(cacheKey('ja', 'Hi.')).not.toBe(cacheKey('zh-Hans', 'Hi.'));
    });

    it('parses fenced and chatty JSON answers strictly', () => {
        expect(parseTranslations('```json\n["a","b"]\n```', 2)).toEqual(['a', 'b']);
        expect(parseTranslations('Here you go: ["a","b"]', 2)).toEqual(['a', 'b']);
        expect(parseTranslations('["a"]', 2)).toBeNull();
        expect(parseTranslations('["a", ""]', 2)).toEqual(['a', null]);
    });

    it('never sends a block that is already Chinese, and marks it skipped', async () => {
        const r = rig(blocks => blocks.map(b => `译:${b}`));
        const got = await r.t.translate(['I fixed the flaky test.', '我已经修好了这个测试，原因是菜单动画还没结束。', '```ts\nfoo()\n```']);
        expect(got.translations).toEqual(['译:I fixed the flaky test.', null, null]);
        expect(got.skipped).toEqual([false, true, true]);
        expect(r.calls).toEqual([['I fixed the flaky test.']]);
        expect(r.lines.at(-1)).toMatch(/3 block\(s\) auto → zh-Hans: 2 not to translate, 0 cache hit\(s\), 1 translated/);
    });

    it('translates only the chosen source language, and nothing when source = target', async () => {
        const r = rig(blocks => blocks.map(b => `訳:${b}`));
        const mixed = ['The menu animates in for a quarter second.', '这一段是中文说明。', 'La prueba falla porque el menú no está listo.'];
        const en = await r.t.translate(mixed, { source: 'en', target: 'ja' });
        expect(en.skipped).toEqual([false, true, true]);
        expect(r.calls).toEqual([['The menu animates in for a quarter second.']]);

        const same = await r.t.translate(mixed, { source: 'zh-Hans', target: 'zh-Hans' });
        expect(same.skipped).toEqual([true, true, true]);
        expect(r.calls).toHaveLength(1);
    });
});

describe('live translation language detection', () => {
    const cases: [string, ReturnType<typeof detectLiveLang>][] = [
        // English
        ['I traced the flicker to the reset broadcast.', 'en'],
        ['## What I changed', 'en'],
        ['- **Fix:** wait for the button itself with `waitForExistence(timeout: 2)` before tapping it.', 'en'],
        ['Plan', 'en'],
        // Chinese
        ['我把闪烁的原因追到了重置广播上。', 'zh-Hans'],
        ['我把閃爍的原因追到了重置廣播上，這個問題已經修好。', 'zh-Hant'],
        ['修复在 `src/lib/threadStateLedger.ts` 里，React 组件不再重排。', 'zh-Hans'],
        ['- **原因：** 菜单动画 0.25 s，测试太早点了 `Settings`。', 'zh-Hans'],
        ['好的', 'zh'],
        // Japanese and Korean
        ['メニューが開く前にテストが設定をタップしています。', 'ja'],
        ['修正は `src/lib/x.ts` にあります。', 'ja'],
        ['메뉴가 열리기 전에 테스트가 설정을 누릅니다.', 'ko'],
        // Other Latin languages
        ['La prueba falla porque el menú no está listo para los usuarios.', 'es'],
        ['Le test échoue parce que le menu ne est pas prêt pour les clics.', 'fr'],
        ['Der Test schlägt fehl, weil das Menü noch nicht bereit ist und die Animation läuft.', 'de'],
        // Nothing to translate: code, commands, URLs, paths, identifiers, errors
        ['```ts\nif (!generating) onTurnDone(threadId);\n```', 'none'],
        ['`pnpm exec vitest run src/lib/threadStateLedger.test.ts`', 'none'],
        ['pnpm exec vitest run src/lib/threadStateLedger.test.ts', 'none'],
        ['https://github.com/yetone/alma/pull/123', 'none'],
        ['<https://alma.now/docs>', 'none'],
        ['src/lib/threadStateLedger.ts', 'none'],
        ['- `electron/live-translate.ts`', 'none'],
        ['threadStateLedger.reconcileSnapshot()', 'none'],
        ['MAX_SEGMENTS', 'none'],
        ['MenuUITests', 'none'],
        ['Error: expected 3 messages, got 1 (thread t_42 vanished after reset)', 'none'],
        ['TypeError: Cannot read properties of undefined', 'none'],
        ['v0.4.1263', 'none'],
        // Mixed: whichever carries the sentence
        ['The `设置` label in `zh.json` was wrong, so I fixed it.', 'en'],
        ['这里的 commit message 和 PR title 都用英文写。', 'zh-Hans'],
    ];
    it.each(cases)('%s → %s', (block, want) => {
        expect(detectLiveLang(block)).toBe(want);
    });

    it('decides what to send for each source and target', () => {
        const en = 'The test taps Settings too early.';
        const zh = '测试点设置点得太早了。';
        const code = '`go test ./...`';
        // auto → zh-Hans: English yes, Chinese (either script) and code no
        expect([en, zh, '測試點設定點得太早了。', code].map(b => shouldTranslate(b, 'auto', 'zh-Hans'))).toEqual([true, false, false, false]);
        // auto → en: the Chinese is translated, the English is not
        expect([en, zh].map(b => shouldTranslate(b, 'auto', 'en'))).toEqual([false, true]);
        // en → ja: only English
        expect([en, zh, 'メニューが開く前です。'].map(b => shouldTranslate(b, 'en', 'ja'))).toEqual([true, false, false]);
        // zh-Hant → zh-Hans: Traditional and undecided Chinese, not Simplified
        expect(['這個問題已經修好。', '好的', '这个问题已经修好。'].map(b => shouldTranslate(b, 'zh-Hant', 'zh-Hans'))).toEqual([true, true, false]);
        // source = target: nothing
        expect([en, zh].map(b => shouldTranslate(b, 'en', 'en'))).toEqual([false, false]);
    });

    it('supports explicit per-request model override, fresh cache bypass, and force mode', async () => {
        const sqlite = new Database(':memory:');
        const usedModels: (string | null)[] = [];
        const t = createLiveTranslator({
            sqlite: () => sqlite,
            settings: () => ({ mode: 'bilingual', target: 'zh-Hans', model: 'p:default' }),
            generate: async (model, _system, prompt) => {
                usedModels.push(model);
                const blocks = JSON.parse(prompt) as string[];
                return { text: JSON.stringify(blocks.map(b => `[${model}] ${b}`)), model };
            },
            log: () => {},
        });

        const first = await t.translate(['Hello world.']);
        expect(first.translations).toEqual(['[p:default] Hello world.']);
        expect(first.hits).toBe(0);

        // Explicit model override bypasses default cache and translates with the requested model.
        const second = await t.translate(['Hello world.'], { model: 'p:fast', fresh: true });
        expect(second.translations).toEqual(['[p:fast] Hello world.']);
        expect(second.hits).toBe(0);
        expect(second.model).toBe('p:fast');

        // force: true translates code/identifier snippets instead of skipping them.
        const forced = await t.translate(['needs_extension_load: false'], { model: 'p:fast', fresh: true, force: true });
        expect(forced.skipped).toEqual([false]);
        expect(forced.translations).toEqual(['[p:fast] needs_extension_load: false']);

        // Default cache was not polluted by the explicit model override.
        const cachedDefault = await t.translate(['Hello world.']);
        expect(cachedDefault.hits).toBe(1);
        expect(cachedDefault.translations).toEqual(['[p:default] Hello world.']);
        expect(usedModels).toEqual(['p:default', 'p:fast', 'p:fast']);
    });
});
