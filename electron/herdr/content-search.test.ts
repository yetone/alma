import { describe, expect, it } from 'vitest';

import { ChatTextIndex, chatMessages, findInMessages } from './content-search';
import type { HerdrChatItem } from './transcript';

const item = (kind: HerdrChatItem['kind'], text: string, id = text): HerdrChatItem => ({ id, kind, text });

describe('chat content search', () => {
    it("keeps the user's and the agent's words, not tools or thinking", () => {
        const items = [item('user', 'fix the\n  login bug'), item('thinking', 'hmm'), item('tool', 'ls'), item('assistant', 'Done.')];
        expect(chatMessages(items)).toEqual(['fix the login bug', 'Done.']);
    });

    it('finds the newest message holding every word, any case or accent', () => {
        const messages = ['the Café menu is broken', 'later: the cafe MENU works now'];
        expect(findInMessages(messages, 'cafe menu')).toBe('later: the cafe MENU works now');
        expect(findInMessages(messages, 'café broken')).toBe('the Café menu is broken');
        expect(findInMessages(messages, 'menu pizza')).toBeNull();
        expect(findInMessages(messages, '   ')).toBeNull();
    });

    it('cuts a long message down to the words around the match', () => {
        const long = 'a'.repeat(200) + ' needle ' + 'b'.repeat(200);
        const s = findInMessages([long], 'needle', 60) ?? '';
        expect(s.startsWith('…')).toBe(true);
        expect(s.endsWith('…')).toBe(true);
        expect(s).toContain('needle');
        expect(s.length).toBeLessThanOrEqual(62);
    });

    it('finds a chat whose messages hold the words between them', () => {
        const index = new ChatTextIndex();
        const items = [item('user', 'Größe  one'), item('assistant', 'two\nWörter'), item('tool', 'four'), item('user', 'three')];
        const find = (q: string) => index.find('/a', 1, 1, () => items, q);
        // One message with them all wins, and isn't marked.
        expect(find('worter two')).toEqual({ snippet: 'two Wörter' });
        expect(find('one two')).toEqual({ snippet: 'two Wörter … Größe one', apart: true });
        expect(find('größe one three')).toEqual({ snippet: 'three … Größe one', apart: true });
        expect(find('one four')).toBeNull();
        expect(find('  ')).toBeNull();
    });

    it('shows every word of a match apart, however long the messages', () => {
        const pad = 'hay '.repeat(100);
        const items = [item('user', `${pad}the thread`), item('assistant', `${pad}a pin ${pad}`), item('user', `${pad}a needle ${pad}`)];
        const { snippet, apart } = new ChatTextIndex().find('/a', 1, 1, () => items, 'needle thread pin') ?? { snippet: '' };
        expect(apart).toBe(true);
        for (const w of ['needle', 'thread', 'pin']) expect(snippet).toContain(w);
        expect(snippet.length).toBeLessThanOrEqual(110);
    });

    it('reads a session file again only once it changed', () => {
        const index = new ChatTextIndex();
        let reads = 0;
        const read = () => {
            reads++;
            return [item('user', `read ${reads}`)];
        };
        expect(index.messages('/a', 1, 10, read)).toEqual(['read 1']);
        expect(index.messages('/a', 1, 10, read)).toEqual(['read 1']);
        expect(index.messages('/a', 2, 12, read)).toEqual(['read 2']);
        index.keep(new Set());
        expect(index.messages('/a', 2, 12, read)).toEqual(['read 3']);
    });
});
