import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { pickRelevant, RELEVANCE_STOP_WORDS, relevanceWords } from './activityRelevance';

const go = join(__dirname, '../../server-go/internal/activity');
const fx = JSON.parse(readFileSync(join(go, 'testdata/relevance.json'), 'utf8')) as {
    words: { text: string; want: string[] }[];
    picks: { why: string; message: string; usual: number; frames: [string, number, string][]; want: string[] }[];
};

describe('which past activity a message is about (the Go twin reads the same file)', () => {
    it('has the same stop words as Go', () => {
        expect(RELEVANCE_STOP_WORDS.trim()).toBe(readFileSync(join(go, 'relevant_stop.txt'), 'utf8').trim());
    });
    it.each(fx.words)('words of $text', ({ text, want }) => {
        expect(relevanceWords(text)).toEqual(want);
    });
    it.each(fx.picks)('$why', ({ message, usual, frames, want }) => {
        const all = [
            ...frames.map(([id, score, text]) => ({ id, score, text })),
            ...Array.from({ length: 40 }, () => ({ id: 'usual', score: usual, text: 'File Edit View 菜单 窗口 帮助' })),
        ];
        const got = pickRelevant(
            message,
            all,
            all.map(f => f.score),
            () => all.map(f => f.text)
        );
        expect(got.map(f => f.id)).toEqual(want);
    });
});
