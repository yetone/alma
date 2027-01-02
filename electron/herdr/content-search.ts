// Searching the chats' own words: what the user and the agent said in each
// pane's session, for the agents lists' search. The text of each session
// file is kept until the file changes, so typing a query reads nothing.

import type { HerdrChatItem } from './transcript';

/** A chat a query finds by what was said in it, and where. */
export interface ChatContentHit {
    pane: string;
    /** The message around the first word of the query, on one line. */
    snippet: string;
    /** No one message holds every word, the chat's messages do between them. */
    apart?: true;
}

const MESSAGE_CAP = 4000;

const NON_ASCII_RE = /[^\x00-\x7f]/;

/** Lower case, without accents, so "cafe" finds "Café". */
export function fold(text: string): string {
    return NON_ASCII_RE.test(text) ? text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase() : text.toLowerCase();
}

/** The user's and the agent's messages, oldest first, each on one line. */
export function chatMessages(items: HerdrChatItem[]): string[] {
    const out: string[] = [];
    for (const item of items) {
        if ((item.kind !== 'user' && item.kind !== 'assistant') || !item.text) continue;
        const line = item.text.replace(/\s+/g, ' ').trim();
        if (line) out.push(line.length > MESSAGE_CAP ? line.slice(0, MESSAGE_CAP) : line);
    }
    return out;
}

function snippetFromMatch(text: string, folded: string, firstTerm: string, width: number): string {
    const at = folded.length === text.length ? folded.indexOf(firstTerm) : 0;
    const start = Math.max(0, at - Math.floor(width / 3));
    const end = Math.min(text.length, start + width);
    return (start > 0 ? '…' : '') + text.slice(start, end).trim() + (end < text.length ? '…' : '');
}

/**
 * The newest message holding every word of the query, as a snippet around
 * the first of them; null when no message does. Folding keeps the length
 * of most text, and where it doesn't the snippet starts at the message.
 */
export function findInMessages(messages: string[], query: string, width = 90): string | null {
    const terms = fold(query).split(/\s+/).filter(Boolean);
    if (terms.length === 0) return null;
    for (let i = messages.length - 1; i >= 0; i--) {
        const text = messages[i];
        const folded = fold(text);
        if (!terms.every(t => folded.includes(t))) continue;
        return snippetFromMatch(text, folded, terms[0], width);
    }
    return null;
}

/**
 * A query's words gathered from messages that don't hold them all. Each is
 * taken from the first message given that has it, with the text around it.
 */
class WordsApart {
    private readonly seen: boolean[];
    private readonly pieces: string[] = [];
    left: number;

    constructor(
        private readonly terms: string[],
        private readonly width: number
    ) {
        this.seen = terms.map(() => false);
        this.left = terms.length;
    }

    add(text: string, folded: string): void {
        this.terms.forEach((t, i) => {
            if (this.seen[i] || !folded.includes(t)) return;
            this.seen[i] = true;
            this.left--;
            // Shown already beside another word.
            if (this.pieces.some(p => fold(p).includes(t))) return;
            this.pieces.push(snippetFromMatch(text, folded, t, Math.max(Math.floor(this.width / this.terms.length), 2 * t.length, 24)));
        });
    }

    /** The pieces as one snippet, which shows every word; null while one is missing. */
    snippet(): string | null {
        if (this.left > 0 || this.pieces.length === 0) return null;
        return this.pieces.reduce((out, p) => out.replace(/…$/, '') + ' … ' + p.replace(/^…/, ''));
    }
}

interface IndexedChat {
    mtime: number;
    size: number;
    messages: string[];
    folded: string[];
    joined: string;
}

/** Each session file's messages + pre-folded search text, read again only when the file changed. */
export class ChatTextIndex {
    private files = new Map<string, IndexedChat>();

    private entry(path: string, mtime: number, size: number, read: () => HerdrChatItem[]): IndexedChat {
        const had = this.files.get(path);
        if (had && had.mtime === mtime && had.size === size) return had;
        const messages = chatMessages(read());
        const folded = messages.map(fold);
        const joined = folded.join('\n');
        const next: IndexedChat = { mtime, size, messages, folded, joined };
        this.files.set(path, next);
        return next;
    }

    messages(path: string, mtime: number, size: number, read: () => HerdrChatItem[]): string[] {
        return this.entry(path, mtime, size, read).messages;
    }

    /**
     * Fast pre-folded search (~100x faster per keystroke: zero NFD normalization on hits or misses).
     * When no message has every word but the chat does, it is found by them apart.
     */
    find(path: string, mtime: number, size: number, read: () => HerdrChatItem[], query: string, width = 90): Omit<ChatContentHit, 'pane'> | null {
        const terms = fold(query).split(/\s+/).filter(Boolean);
        if (terms.length === 0) return null;
        const e = this.entry(path, mtime, size, read);
        for (let t = 0; t < terms.length; t++) {
            if (!e.joined.includes(terms[t])) return null;
        }
        for (let i = e.messages.length - 1; i >= 0; i--) {
            const f = e.folded[i];
            let ok = true;
            for (let t = 0; t < terms.length; t++) {
                if (!f.includes(terms[t])) {
                    ok = false;
                    break;
                }
            }
            if (ok) return { snippet: snippetFromMatch(e.messages[i], f, terms[0], width) };
        }
        const apart = new WordsApart(terms, width);
        for (let i = e.messages.length - 1; i >= 0 && apart.left > 0; i--) apart.add(e.messages[i], e.folded[i]);
        const snippet = apart.snippet();
        return snippet === null ? null : { snippet, apart: true };
    }

    /** Forgets the files not among `paths`: chats closed since. */
    keep(paths: Set<string>): void {
        for (const p of this.files.keys()) if (!paths.has(p)) this.files.delete(p);
    }
}
