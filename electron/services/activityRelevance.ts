import { tokenizeForSearch } from '../tokenizer';

// Which past activity a message is about (postmortem/873). The embedding
// score alone cannot tell: multilingual-e5-small puts any two texts at
// 0.72–0.90, so "over 0.75" was nearly everything. A frame now counts when
// its score is very high, or when it stands out from this message's usual
// score AND shows the words the message is about. The Go twin is
// server-go/internal/activity/relevantwords.go, and the stop words are its
// relevant_stop.txt.

const SURE = 0.9;
const ABOVE = 0.02;
const FAR = 0.05;
const USUAL = 0.84;
const USUAL_FROM = 30;
const USUAL_MIN = 0.82;
const SHARE = 1 / 3;
const SHARE_FAR = 1 / 6;
const WORD_SUM = 0.5;
const WORD_FLOOR = 0.3;
/** Best frames whose text is read. */
export const RELEVANCE_READ = 400;
/** Frames the words' rarity is counted in. */
export const RELEVANCE_SAMPLE = 300;

export const RELEVANCE_STOP_WORDS = `
什么 怎么 怎么样 怎么办 怎样 为什么 如何 多少 哪里 哪个 哪些 哪儿 这个 那个 这些 那些 这里 那里 这样 那样 这么 那么 这段 那段 这次 那次 这种 那种 一个 一下 一些 一点 一种 一直 一起 一次 我们 你们 他们 她们 它们 自己 大家 别人 可以 可能 应该 需要 能够 如果 因为 所以 但是 而且 或者 还是 还有 以及 然后 之前 之后 以前 以后 现在 刚才 刚刚 最近 最后 今天 昨天 明天 时候 已经 正在 继续 开始 完成 是不是 有没有 能不能 好像 觉得 知道 看看 看下 帮忙 帮我 我查 不了 没有 不是 就是 只是 都是 还是 问题 事情 东西 功能 使用 关于 比较 非常 特别 直接 重新 总是 谢谢 麻烦 你好 好的 可以吗 好了吗 简单 处理 检查 判断 解释 解释一下 意思 告诉 推荐
提交 推送 代码 文件 项目 测试 运行 修复 修改 添加 删除 更新 优化 实现 翻译 总结 回答
什麼 怎麼 怎麼樣 怎麼辦 怎樣 為什麼 哪裡 哪個 這個 那個 這些 這裡 那裡 這樣 那樣 這麼 那麼 一個 一點 一種 我們 你們 他們 應該 能夠 因為 所以 還是 還有 以後 現在 剛才 剛剛 最後 時候 已經 繼續 開始 沒有 問題 東西 關於 非常 總是 謝謝 處理 檢查 解釋 告訴 推薦 程式碼 檔案 專案 測試 執行 修復 刪除 更新 優化 實現 翻譯 總結
the and for are was were been you your yours can could would should will what how why when where which who whom whose this that these those with from into onto about have has had not but all any both each some more most other such please help let lets make made use used using just now then than there here its our ours out get got does did done doing want need like also only very too yes okay thanks thank hello continue still again
commit push code file files project test tests testing run running fix fixed add remove delete update change write read check review refactor show tell explain translate summarize
что как это эта этот для или если когда где почему чтобы только ещё еще уже есть был была было быть меня мне тебя тебе нужно можно надо
어떻게 무엇 무엇을 이것 그것 지금 아까 그리고 하지만 해주세요 해줘
için nasıl neden niye bir ama veya gibi daha çok var yok
không như thế nào này kia của cho với được là gì
`;

const stop = new Set(RELEVANCE_STOP_WORDS.split(/\s+/).filter(Boolean));
const CJK = /[\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7af]/;
const LETTER = /[\p{L}\p{N}]/u;

/** The words a message is about, lower case, each once. */
export function relevanceWords(text: string): string[] {
    const out = new Set<string>();
    for (const raw of tokenizeForSearch(text)
        .toLowerCase()
        .split(/[^\p{L}\p{N}\p{M}_.-]+/u)) {
        const w = raw.replace(/^[._-]+|[._-]+$/g, '');
        if ([...w].length < (CJK.test(w.charAt(0)) ? 2 : 3) || stop.has(w)) continue;
        if (/^[\u3040-\u309f]+$/.test(w)) continue; // only hiragana: grammar
        out.add(w);
    }
    return [...out];
}

/** A screen's text (lower case) has the word: CJK anywhere, other scripts as a whole word. */
export function relevanceShows(text: string, word: string): boolean {
    if (CJK.test(word.charAt(0))) return text.includes(word);
    const inWord = (ch: string) => ch !== '' && LETTER.test(ch) && !CJK.test(ch);
    for (let at = text.indexOf(word); at >= 0; at = text.indexOf(word, at + word.length)) {
        if (!inWord(text.charAt(at - 1)) && !inWord(text.charAt(at + word.length))) return true;
    }
    return false;
}

/** 1 for a word on none of the sampled screens, less the more of them show it. */
export function relevanceWeights(words: string[], sample: string[]): number[] {
    const n = sample.length + 51;
    return words.map(w => {
        const d = 1 + sample.filter(t => relevanceShows(t, w)).length;
        return Math.max(WORD_FLOOR, Math.log(n / d) / Math.log(n));
    });
}

/** The middle of this message's scores. */
export function relevanceUsualScore(scores: number[]): number {
    if (scores.length < USUAL_FROM) return USUAL;
    return Math.max([...scores].sort((a, b) => a - b)[Math.floor(scores.length / 2)], USUAL_MIN);
}

/** Keeps the frames the message is about. `texts` and `sample` are any case. */
export function pickRelevant<T extends { score: number; text: string }>(message: string, frames: T[], scores: number[], sample: () => string[]): T[] {
    const words = relevanceWords(message);
    const usual = relevanceUsualScore(scores);
    const some = words.length > 0 && frames.some(f => f.score - usual >= ABOVE);
    const weights = some
        ? relevanceWeights(
              words,
              sample().map(t => t.toLowerCase())
          )
        : null;
    return frames.filter(f => {
        if (f.score >= SURE) return true;
        const above = f.score - usual;
        if (!weights || above < ABOVE) return false;
        const text = f.text.toLowerCase();
        let sum = 0;
        let all = 0;
        words.forEach((w, i) => {
            all += weights[i];
            if (relevanceShows(text, w)) sum += weights[i];
        });
        return sum >= WORD_SUM && sum >= all * (above >= FAR ? SHARE_FAR : SHARE);
    });
}
