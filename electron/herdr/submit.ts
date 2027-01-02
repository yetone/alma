import { HerdrRpcError } from './client';
import { claudeComposer, codexComposer, grokComposer, piComposer, pickerOpen, waitsOnPerson } from './core-status';

/**
 * A message from the chat is pasted into the agent and Enter pressed a
 * moment later. When the paste is still being taken in (a long one, image
 * paths Claude turns into `[Image #N]`, an `@` that opened completions, a
 * slow ConPTY), that Enter is lost or lands inside it as a newline: the
 * message sits in the agent's input box, herdr says it was sent, and the
 * chat shows it a while and then drops it, as if it was never sent
 * (X: @Lemo369). So after a prompt the input box is looked at: while it
 * still holds the message, Enter is pressed again, a few times, and if it
 * never goes the send fails, so the client keeps the message and says so.
 */

/**
 * How long the box is given to let go of the message by itself before
 * Enter is pressed again, when nothing said whether the agent started.
 */
export const SUBMIT_SETTLE_MS = 1_500;
/** How many more times Enter is pressed. */
export const SUBMIT_TRIES = 3;
/** How long each Enter is given to send the message. */
const SUBMIT_WATCH_MS = 1_200;
const POLL_MS = 150;
/**
 * How long the box of an agent at work must be seen without the message
 * before it counts as sent, when it was never seen with it: it may not be
 * drawn there yet.
 */
const GONE_MS = 600;

// Claude's `[Pasted text #1 …]` and `[Image #1]`; Codex's
// `[Pasted Content 1288 chars]`.
const PASTE_PLACEHOLDER = /\[(?:(?:Image|Pasted text) #\d+|Pasted Content \d+ chars\])/;
const CLAUDE_PLACEHOLDER = /^(?:try\s+["'“]|press up to edit queued messages)/i;
const CODEX_PLACEHOLDER =
    /^(?:ask codex to do anything|explain this codebase|find and fix a bug in @|summarize recent commits|implement \{feature\}|write tests for @|improve documentation in @|use \/skills to\b)/i;

/** All whitespace out: the box wraps lines (and CJK text has no spaces to wrap at). */
function compact(s: string): string {
    return s.replace(/<\/?pasted_content[^>]*>/g, '').replace(/\s+/g, '');
}

/** Whether `screen` shows an input box composerHolds can read. */
function composerShown(screen: string): boolean {
    return (claudeComposer(screen) ?? codexComposer(screen) ?? grokComposer(screen)) !== null;
}

/**
 * Whether the agent's input box (Claude's `❯` box at the bottom of its
 * screen, Codex's `›` row over its footer, or Grok Build's rounded `❯`
 * box) still holds `text`, or the placeholder it turned the paste into.
 */
export function composerHolds(screen: string, text: string): boolean {
    const box = claudeComposer(screen) ?? codexComposer(screen) ?? grokComposer(screen);
    if (!box) return false;
    if (PASTE_PLACEHOLDER.test(box)) return true;
    // The hint in an empty box is no message: "Codex" is in "Ask Codex to do
    // anything".
    if ([CLAUDE_PLACEHOLDER, CODEX_PLACEHOLDER].some(hint => hint.test(box) && !hint.test(text.trim()))) return false;
    const held = compact(box);
    const sent = compact(text);
    if (!held || !sent) return false;
    // Its start, or (a box scrolled to its end) a good part of it.
    return held.includes(sent.slice(0, 40)) || (held.length >= Math.min(sent.length, 12) && sent.includes(held));
}

export interface SubmitIo {
    /** The agent's screen now, as text; null when it can't be read. */
    read(): Promise<string | null>;
    /** Presses Enter in the agent's terminal. */
    enter(): Promise<void>;
    sleep(ms: number): Promise<void>;
    /**
     * Whether the agent was at work already: that it works says nothing of
     * the message, only its input box does.
     */
    busy?: boolean;
}

/**
 * Whether `text` is a one-line slash command, to be typed into the agent
 * rather than pasted: Claude Code takes a bracketed paste as pasted text
 * and wraps it in <pasted_content>, so a pasted `/skill …` reached the model
 * as words instead of running the skill (Discord: humorce).
 */
/** The pause between a typed slash command and its Enter, so the Enter isn't read as part of a paste. */
export const TYPED_SLASH_GAP_MS = 200;

/**
 * Whether pi's input box still holds `text` (for example a slash command with
 * arguments whose Enter was swallowed by autocomplete).
 */
export function piComposerHolds(screen: string, text: string): boolean {
    const box = piComposer(screen);
    if (!box) return false;
    const held = compact(box);
    const sent = compact(text);
    if (!held || !sent) return false;
    return held.includes(sent.slice(0, 40)) || (held.length >= Math.min(sent.length, 12) && sent.includes(held));
}

/**
 * Returns any partial user-typed draft sitting in the agent's CLI input box,
 * or null when the box is empty, shows a dimmed placeholder, or a dialog/picker
 * is on screen. Used before GUI sends so CLI draft text is not concatenated
 * with the incoming GUI message (Discord: inaction).
 */
export function composerDraft(agent: string | null | undefined, screen: string): string | null {
    if (!screen || waitsOnPerson(screen) || pickerOpen(screen)) return null;
    if (agent === 'claude') {
        const box = claudeComposer(screen);
        return box && !CLAUDE_PLACEHOLDER.test(box) ? box : null;
    }
    if (agent === 'codex') {
        const box = codexComposer(screen);
        return box && !CODEX_PLACEHOLDER.test(box) ? box : null;
    }
    if (agent === 'pi' || agent === 'omp') {
        const box = piComposer(screen);
        return box && box !== '>' && box !== '❯' && box !== '›' ? box : null;
    }
    return null;
}

/**
 * Returns the terminal control bytes to clear an existing CLI draft without
 * sending Esc (unless `piSlash` is true to dismiss pi's slash autocomplete)
 * or Ctrl+C (which would interrupt a running turn).
 */
export function clearDraftBytes(draft: string, piSlash = false): string {
    const lines = Math.min(12, draft.split('\n').length);
    const prefix = piSlash ? '\x1b' : '';
    if (lines <= 1) return `${prefix}\x15\x0b`;
    return `${prefix}${'\x15\x0b\x7f\x0b'.repeat(lines - 1)}\x15\x0b`;
}

/**
 * Grok Build on a Windows console reads keys, not a terminal's bytes: a
 * paste, bracketed or not, reaches it as key presses, each line break an
 * Enter, so a message of several lines went in as one message per line
 * (X: @lingran7031). Its own line break is Alt+Enter (ESC CR, which
 * ConPTY hands it as Enter with Alt held, as a terminal does): the text
 * is typed with that between its lines, and Enter pressed after.
 */
export function consoleLines(text: string): string {
    return text.replace(/\x1b/g, '').replace(/\r\n?/g, '\n').split('\n').join('\x1b\r');
}

/** Whether `text` breaks a line, so Grok Build on a Windows console must have it typed (consoleLines). */
export function breaksLine(text: string): boolean {
    return /[\r\n]/.test(text);
}

/**
 * `data` for Grok Build on a Windows console: each bracketed paste in it
 * that breaks a line typed as consoleLines instead (the chat's fallback
 * pastes and a terminal view's paste); anything else as it is.
 */
export function consolePastes(data: string): string {
    return data.replace(/\x1b\[200~([\s\S]*?)\x1b\[201~/g, (whole, inner: string) => (breaksLine(inner) ? consoleLines(inner) : whole));
}

/**
 * Dim keeps a paste as the text it is only while it is short: one of 201
 * characters or of four lines becomes a file, and its model is told
 * "[Pasted text: …/paste.txt (N lines)]" in place of the words.
 */
const DIM_PASTE_CHARS = 200;
const DIM_PASTE_LINES = 3;
/** Past this a file is the better way, and what Dim does is left alone. */
const DIM_PASTE_MOST = 20000;

/** Whether Dim takes `text` as it is in one paste. */
export function dimKeepsPaste(text: string): boolean {
    const n = [...text].length;
    return n > DIM_PASTE_MOST || (n <= DIM_PASTE_CHARS && text.split('\n').length <= DIM_PASTE_LINES);
}

/** `text` for Dim's input, in as many pastes as it takes for each to stay text; they join up in the box. */
export function dimPaste(text: string): string {
    const plain = text.replace(/\r\n?/g, '\n').replace(/\x1b/g, '');
    const put = (part: string): string => `\x1b[200~${part}\x1b[201~`;
    if (dimKeepsPaste(plain)) return put(plain);
    let out = '';
    let part = '';
    let chars = 0;
    let breaks = 0;
    for (const c of plain) {
        if (chars === DIM_PASTE_CHARS || (c === '\n' && breaks === DIM_PASTE_LINES - 1)) {
            out += put(part);
            part = '';
            chars = 0;
            breaks = 0;
        }
        part += c;
        chars++;
        if (c === '\n') breaks++;
    }
    return out + put(part);
}

/** `data` for Dim's terminal: each bracketed paste in it that Dim would make a file sent as dimPaste instead. */
export function dimPastes(data: string): string {
    return data.replace(/\x1b\[200~([\s\S]*?)\x1b\[201~/g, (whole, inner: string) => (dimKeepsPaste(inner.replace(/\r\n?/g, '\n')) ? whole : dimPaste(inner)));
}

/**
 * Whether `text` is a one-line slash command carrying a non-empty argument
 * (e.g. `/model foo`, `/thinking high`), as opposed to a bare `/model` that
 * opens an interactive selector.
 */
export function hasSlashArg(text: string): boolean {
    if (!typedSlashCommand(text)) return false;
    const t = text.trim();
    const m = /^\/[\w:-]+/.exec(t);
    return !!m && t.slice(m[0].length).trim().length > 0;
}

export function typedSlashCommand(text: string): boolean {
    return text.length <= 500 && !/[\r\n]/.test(text) && /^\/[\w:-]+(?:\s|$)/.test(text.trimStart());
}

/**
 * Makes sure the Enter after `text` went: waits up to `settleMs` for the
 * input box to let go of it on its own, then presses Enter while it still
 * holds it, up to SUBMIT_TRIES times. True when Enter was pressed again
 * and the message went. Throws `not_submitted` when it never did. A
 * slash command is left alone: its Enter may have opened a menu, which
 * another Enter would answer.
 *
 * While the agent is at work, a read that shows no input box says nothing:
 * it is read again, and only a screen that never shows one counts as one
 * without the message.
 */
export async function ensureSubmitted(io: SubmitIo, text: string, settleMs = 0): Promise<boolean> {
    // `/model`, `/compact keep the tests`; not a path like `/u/a.png`.
    if (!text.trim() || /^\/[\w:-]+(?:\s|$)/.test(text.trimStart())) return false;
    const sure = io.busy ? GONE_MS : 0;
    let seen = false; // the box was seen with the message in it
    /** Whether the box let go of the message within ms. */
    const goes = async (ms: number) => {
        let free = -1; // since when the box is without it
        for (let waited = 0; ; waited += POLL_MS) {
            const screen = (await io.read().catch(() => null)) ?? '';
            const holds = composerHolds(screen, text);
            if (holds) {
                seen = true;
                free = -1;
            } else if (!io.busy || composerShown(screen)) {
                if (free < 0) free = waited;
                if (seen || waited - free >= sure) return true;
            }
            if (waited >= Math.max(ms, GONE_MS) || (holds && waited >= ms)) return !holds;
            await io.sleep(POLL_MS);
        }
    };
    if (await goes(settleMs)) return false;
    for (let attempt = 0; attempt < SUBMIT_TRIES; attempt++) {
        await io.enter();
        await io.sleep(POLL_MS);
        if (await goes(SUBMIT_WATCH_MS)) return true;
    }
    throw new HerdrRpcError(
        'not_submitted',
        "The message reached the agent's input box, but Enter didn't send it. It is still there: press Enter in the agent's terminal to send it."
    );
}
