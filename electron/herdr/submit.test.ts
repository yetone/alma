import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { HerdrService } from './index';
import { grokComposer } from './core-status';
import { SUBMIT_TRIES, breaksLine, clearDraftBytes, composerDraft, composerHolds, consoleLines, consolePastes, dimPaste, dimPastes, ensureSubmitted } from './submit';

// X: @Lemo369 — "in Alma's Herdr window a message sometimes fails with no
// reaction, as if it was never sent, and has to be sent again". The Enter
// pressed after the paste was lost and the message sat in the agent's input
// box while herdr said it was sent: the chat showed it for 20 s, then
// dropped it.

const box = (held: string) => ['❯ earlier message', '⏺ Done.', '──────────────────', `❯ ${held}`, '──────────────────', '  Opus 5.5 │ ◑ thinking'].join('\n');

describe('composerHolds', () => {
    it('sees the message, wrapped or with the newline Enter became', () => {
        expect(composerHolds(box('fix the build'), 'fix the build')).toBe(true);
        expect(composerHolds(box('fix the build on\n  Windows please\n  '), 'fix the build on Windows please')).toBe(true);
        expect(composerHolds(box('看一下这个函数为什么\n  会失败'), '看一下这个函数为什么会失败')).toBe(true);
        // The paste Claude folded, and image paths it is still reading.
        expect(composerHolds(box('[Pasted text #1 +40 lines]'), 'a\n'.repeat(40))).toBe(true);
        expect(composerHolds(box('[Image #1] [Image #2]'), '/u/a.png /u/b.png')).toBe(true);
    });

    it('is false once the box let go of it', () => {
        expect(composerHolds(box(''), 'fix the build')).toBe(false);
        expect(composerHolds(box('Try "refactor <filepath>"'), 'fix the build')).toBe(false);
        // The talk above repeats it after a ❯, outside the box.
        expect(composerHolds(['❯ fix the build', '⏺ On it.', '────', '❯ ', '────'].join('\n'), 'fix the build')).toBe(false);
        // Not Claude's screen.
        expect(composerHolds('$ fix the build', 'fix the build')).toBe(false);
    });

    it('is false for something else typed there', () => {
        expect(composerHolds(box('half a thought'), 'fix the build')).toBe(false);
    });
});

// Discord: arche — on Android, a long message to a Codex chat sat in
// Codex's input box until Send was pressed in its terminal: Codex folded
// the paste into `[Pasted Content 1288 chars]` and the Enter after it was
// lost (seen in codex-cli 0.172 under tmux).
const codex = (held: string) =>
    [
        '› fix the build',
        '',
        '• On it.',
        '',
        '  Worked for 1s • 3:08 PM',
        '',
        '',
        `› ${held}`,
        '',
        '  GPT-5.6-Luna high · ~/project',
        '  ← for agents · ? for shortcuts',
    ].join('\n');

describe('composerHolds, Codex', () => {
    it('sees the paste Codex folded, and a message wrapped in its box', () => {
        expect(composerHolds(codex('[Pasted Content 1288 chars]'), '第1行\n'.repeat(40))).toBe(true);
        expect(composerHolds(codex('看一下这个函数为什么\n  会失败'), '看一下这个函数为什么会失败')).toBe(true);
    });

    it('is false once the box let go of it', () => {
        expect(composerHolds(codex('Ask Codex to do anything'), 'fix the build')).toBe(false);
        // The talk above repeats it after a ›, with Codex's answer under it.
        expect(composerHolds(['› fix the build', '', '• On it.'].join('\n'), 'fix the build')).toBe(false);
    });
});

/** Grok Build's screen, its rounded input box holding `text`. */
const grok = (text: string) =>
    [
        '     ❯ earlier message',
        '',
        '  ╭──────────────────────────────╮',
        ...text.split('\n').map((l, i) => `  │ ${i ? ' ' : '❯'} ${l.padEnd(26)} │`),
        '  ╰─────────── Grok 4.7 (max) ─╯',
        '  Enter:send  │  Opt+Enter:newline  │  Shift+Tab:mode',
    ].join('\n');

describe('Grok Build (X: @lingran7031)', () => {
    it('reads its input box, lines and all', () => {
        expect(grokComposer(grok('alpha\nbeta'))).toBe('alpha\nbeta');
        expect(grokComposer(grok(''))).toBe('');
        // A sent message in the talk above has no box.
        expect(grokComposer('     ❯ alpha\n       beta\n')).toBeNull();
        expect(grokComposer('╭──╮\n│ hi │\n╰──╯')).toBeNull();
    });

    it('sees a message of several lines still in its box, and not once it went', () => {
        expect(composerHolds(grok('alpha\nbeta'), 'alpha\nbeta')).toBe(true);
        expect(composerHolds(grok(''), 'alpha\nbeta')).toBe(false);
    });

    it('types line breaks as Alt+Enter for a Windows console', () => {
        expect(consoleLines('alpha\nbeta')).toBe('alpha\x1b\rbeta');
        expect(consoleLines('a\r\nb\rc\x1b[1m')).toBe('a\x1b\rb\x1b\rc[1m');
        expect(breaksLine('one line')).toBe(false);
        expect(breaksLine('two\nlines')).toBe(true);
        expect(consolePastes('\x1b[200~alpha\nbeta\x1b[201~')).toBe('alpha\x1b\rbeta');
        expect(consolePastes('\x1b[200~one line\x1b[201~x')).toBe('\x1b[200~one line\x1b[201~x');
        expect(consolePastes('a\nb')).toBe('a\nb');
    });

    it('pastes a long text into Dim in parts short enough to stay text', () => {
        expect(dimPaste('hi')).toBe('\x1b[200~hi\x1b[201~');
        expect(dimPaste('a\nb\nc\nd')).toBe('\x1b[200~a\nb\nc\x1b[201~\x1b[200~\nd\x1b[201~');
        const long = `${'字'.repeat(450)}\n- one\n- two\n\n${'x y '.repeat(120)}\nend`;
        const parts = [...dimPaste(long).matchAll(/\x1b\[200~([\s\S]*?)\x1b\[201~/g)].map((m) => m[1]);
        expect(parts.join('')).toBe(long);
        expect(parts.every((p) => [...p].length <= 200 && p.split('\n').length <= 3)).toBe(true);
        expect(dimPastes('\x1b[200~a\nb\nc\nd\x1b[201~\r')).toBe('\x1b[200~a\nb\nc\x1b[201~\x1b[200~\nd\x1b[201~\r');
        expect(dimPastes('\x1b[200~one line\x1b[201~x')).toBe('\x1b[200~one line\x1b[201~x');
    });
});

/** An agent screen whose input box empties after the nth Enter (never, for Infinity). */
function agent(text: string, goesAfter: number) {
    let enters = 0;
    let reads = 0;
    const io = {
        read: async () => {
            reads++;
            return box(enters >= goesAfter ? '' : text);
        },
        enter: async () => {
            enters++;
        },
        sleep: async () => {},
    };
    return { io, enters: () => enters, reads: () => reads };
}

/** The end of a Codex 0.180 screen: its box between two rules, its footer right under it. */
const ruled = (held: string, over = '') => {
    const rule = '─'.repeat(100);
    return `• Working (5s • esc to interrupt)\n\n${over}${rule}\n› ${held}\n${rule}\n  GPT-6 Sol default fast · /w · first task\n  ← for agents · ? for shortcuts\n`;
};

describe('a Codex at work (alma-releases#1168)', () => {
    it('reads its box between the rules, not the footer under it', () => {
        expect(composerHolds(ruled('Ask Codex to do anything'), 'first task')).toBe(false);
        expect(composerHolds(ruled('Ask Codex to do anything'), 'Codex')).toBe(false);
        expect(composerHolds(ruled('second task'), 'second task')).toBe(true);
    });

    it('presses Enter when its box keeps the message, drawn a moment late', async () => {
        let enters = 0;
        let n = 0;
        const screens = ['', ruled('Ask Codex to do anything'), ruled('second task')];
        const io = {
            busy: true,
            read: async () => (enters ? ruled('Ask Codex to do anything') : screens[Math.min(n++, 2)]),
            enter: async () => {
                enters++;
            },
            sleep: async () => {},
        };
        expect(await ensureSubmitted(io, 'second task', 1_500)).toBe(true);
        expect(enters).toBe(1);
        n = 1;
        enters = 0;
        screens[2] = screens[1];
        expect(await ensureSubmitted(io, 'second task', 1_500)).toBe(false);
        expect(enters).toBe(0);
    });
});

describe('ensureSubmitted', () => {
    it('leaves a message that went alone', async () => {
        const a = agent('fix the build', 0);
        expect(await ensureSubmitted(a.io, 'fix the build')).toBe(false);
        expect(a.enters()).toBe(0);
    });

    it('presses Enter again while the box holds the message', async () => {
        const a = agent('fix the build', 2);
        expect(await ensureSubmitted(a.io, 'fix the build')).toBe(true);
        expect(a.enters()).toBe(2);
    });

    it('fails when Enter never sends it, so the client keeps the message', async () => {
        const a = agent('fix the build', Infinity);
        await expect(ensureSubmitted(a.io, 'fix the build')).rejects.toMatchObject({ code: 'not_submitted' });
        expect(a.enters()).toBe(SUBMIT_TRIES);
    });

    it('gives the box time to let go by itself before pressing', async () => {
        let reads = 0;
        const io = { read: async () => box(++reads > 3 ? '' : 'fix the build'), enter: async () => expect.fail('pressed Enter'), sleep: async () => {} };
        expect(await ensureSubmitted(io, 'fix the build', 1_500)).toBe(false);
    });

    it('leaves a slash command alone: its Enter may have opened a menu', async () => {
        const a = agent('/model', Infinity);
        expect(await ensureSubmitted(a.io, '/model')).toBe(false);
        expect(a.reads()).toBe(0);
        const b = agent('/compact keep the tests', Infinity);
        expect(await ensureSubmitted(b.io, '/compact keep the tests')).toBe(false);
        expect(b.reads()).toBe(0);
    });

    it('still checks a message that starts with a path', async () => {
        const a = agent('/u/a.png what is this', 1);
        expect(await ensureSubmitted(a.io, '/u/a.png what is this')).toBe(true);
        expect(a.enters()).toBe(1);
    });

    it('treats a screen it cannot read as gone', async () => {
        const io = { read: async () => Promise.reject(new Error('gone')), enter: async () => expect.fail('pressed Enter'), sleep: async () => {} };
        expect(await ensureSubmitted(io, 'fix the build')).toBe(false);
    });
});

describe('HerdrService: a prompt to the old herdr', () => {
    const dirs: string[] = [];
    afterEach(() => {
        for (const d of dirs.splice(0)) fs.rmSync(d, { recursive: true, force: true });
    });

    function fake(agentName: string, goesAfter: number, screen: (held: string) => string = box) {
        const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-herdr-submit-'));
        dirs.push(dataDir);
        const svc = new HerdrService({ dataDir });
        const s = svc as unknown as {
            core: unknown;
            client: { call: (m: string) => Promise<unknown> };
            callDirect: (m: string, p: Record<string, unknown>) => Promise<unknown>;
        };
        const calls: string[] = [];
        let enters = 0;
        s.core = null;
        s.client = {
            call: async (m: string) => {
                calls.push(m);
                if (m === 'agent.prompt') return { type: 'agent_prompted', agent: { pane_id: 'w1:p1', agent: agentName, agent_status: 'idle' } };
                if (m === 'pane.read') return { read: { text: screen(enters >= goesAfter ? '' : String('fix the build')) } };
                if (m === 'pane.send_keys') enters++;
                return {};
            },
        };
        return { s, calls, enters: () => enters };
    }

    it('presses Enter again in a Claude whose box still holds the message', async () => {
        const { s, calls, enters } = fake('claude', 1);
        await s.callDirect('agent.prompt', { target: 'w1:p1', text: 'fix the build' });
        expect(enters()).toBe(1);
        expect(calls.filter(m => m === 'pane.send_keys')).toHaveLength(1);
    }, 15_000);

    it('fails the prompt when it never goes', async () => {
        const { s, enters } = fake('claude', Infinity);
        await expect(s.callDirect('agent.prompt', { target: 'w1:p1', text: 'fix the build' })).rejects.toMatchObject({ code: 'not_submitted' });
        expect(enters()).toBe(SUBMIT_TRIES);
    }, 20_000);

    it('presses Enter again in a Codex whose box still holds the message (Discord: arche)', async () => {
        const { s, enters } = fake('codex', 1, codex);
        await s.callDirect('agent.prompt', { target: 'w1:p1', text: 'fix the build' });
        expect(enters()).toBe(1);
    }, 15_000);

    it("doesn't read the screen of an agent whose box it can't read", async () => {
        const { s, calls } = fake('opencode', Infinity);
        await s.callDirect('agent.prompt', { target: 'w1:p1', text: 'fix the build' });
        expect(calls).toEqual(['agent.prompt']);
    });
});

describe('composerDraft and clearDraftBytes (Discord: inaction)', () => {
    const codexBox = (held: string) => ['• Ready', '', `› ${held}`, '', '  gpt-5.4 · 90% left · ~/app'].join('\n');
    const piBox = (held: string) => ['──────────', held, '──────────', '~/app'].join('\n');

    it('detects user-typed drafts and ignores placeholders and dialogs', () => {
        expect(composerDraft('claude', box('half typed'))).toBe('half typed');
        expect(composerDraft('claude', box('Try "refactor <filepath>"'))).toBeNull();
        expect(composerDraft('codex', codexBox('partial note'))).toBe('partial note');
        expect(composerDraft('codex', codexBox('Ask Codex to do anything'))).toBeNull();
        expect(composerDraft('pi', piBox('/model'))).toBe('/model');
        expect(composerDraft('pi', piBox('>'))).toBeNull();
        expect(composerDraft('claude', 'Do you want to proceed?\n ❯ 1. Yes\n   2. No\n Esc to cancel')).toBeNull();
    });

    it('produces control bytes for single-line, multi-line, and pi slash drafts', () => {
        expect(clearDraftBytes('one line', false)).toBe('\x15\x0b');
        expect(clearDraftBytes('/model', true)).toBe('\x1b\x15\x0b');
        expect(clearDraftBytes('line1\nline2', false)).toBe('\x15\x0b\x7f\x0b\x15\x0b');
    });
});
