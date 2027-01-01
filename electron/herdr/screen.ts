// One pane's screen, pushed to the phone as it changes. The phone used to
// ask for it every second over the relay; here the Mac reads herdr's local
// socket a few times a second and sends only what is new.

import type { HerdrClient } from './client';
import { terminalDisplay, type TerminalDisplay } from './terminal-display';

export const SCREEN_POLL_MS = 280;
/** The pane's size changes rarely; it is read once every this many ticks. */
const LAYOUT_EVERY = 8;

export interface HerdrScreenMessage {
    type: 'screen';
    /** Counts pushes from 1, so the phone can tell a fresh screen from a replay. */
    seq: number;
    /** What `pane.read` returns under `result`: `{ read: { text, revision, … } }`. */
    read: unknown;
    /** The pane's terminal size in cells, when herdr reports its layout. */
    cols?: number;
    rows?: number;
    /**
     * Where the terminal's cursor is, rows from the top of the screen, when
     * the pane's herdr says (herdr-core does; it is in `read.cursor` too).
     */
    cursor?: { row: number; col: number; visible: boolean };
}

/** After input, the screen is read again this soon (ms), to show the echo without waiting for a tick. */
export const NUDGE_DELAYS_MS = [20, 70, 160];

/** After a resize, the screen is read again this soon (ms): the program redraws once it hears of it. */
export const RESIZE_NUDGE_DELAYS_MS = [40, 150, 400];

/**
 * The grid a viewer asks the pane to have, from a message it sent on the
 * screen socket: `{"type":"size","cols":C,"rows":R}`; null for anything else.
 * `"typing":true` marks a phone's ask while its keyboard is up: the pane is
 * that tall only while the phone types, and gets its size back after
 * (`{"type":"release"}`, or the socket closing). Orz_C on X: with the pane
 * at the Mac's height, the agent drew its model list under the keyboard.
 */
export function screenSizeRequest(message: string): { cols: number; rows: number; typing?: boolean; display?: TerminalDisplay } | null {
    let m: { type?: unknown; cols?: unknown; rows?: unknown; typing?: unknown; display?: unknown };
    try {
        m = JSON.parse(message);
    } catch {
        return null;
    }
    if (!m || m.type !== 'size') return null;
    const ok = (n: unknown): n is number => typeof n === 'number' && Number.isInteger(n) && n >= 2 && n <= 1000;
    if (!ok(m.cols) || !ok(m.rows)) return null;
    const display = terminalDisplay(m.display);
    return { cols: m.cols, rows: m.rows, ...(m.typing === true ? { typing: true } : {}), ...(display ? { display } : {}) };
}

/** A theme change at the same size must not claim the grid. */
export function screenDisplayRequest(message: string): TerminalDisplay | undefined {
    try {
        const m = JSON.parse(message);
        if (m?.type === 'display') return terminalDisplay(m.display);
    } catch {
        return;
    }
}

/** Whether a viewer let go of the size it asked for while typing. */
export function screenReleaseRequest(message: string): boolean {
    try {
        return (JSON.parse(message) as { type?: unknown } | null)?.type === 'release';
    } catch {
        return false;
    }
}

export type HerdrScreenEnd = { type: 'closed'; reason: string };

interface PaneRect {
    width?: number;
    height?: number;
}

/**
 * Reads one pane every `intervalMs` and calls `send` when its text or size
 * changed (or the last frame was dropped). Reads never overlap: a slow herdr just makes the ticks further
 * apart. `onEnd` runs once when the pane is gone.
 */
export class HerdrScreenStream {
    private seq = 0;
    private lastText: string | null = null;
    private lastCursor = '';
    /** A nudge came while a read was out: read again when it is back. */
    private again = false;
    private nudges: ReturnType<typeof setTimeout>[] = [];
    private cols: number | undefined;
    private rows: number | undefined;
    private tick = 0;
    /** The size changed (a viewer resized the pane): read it on the next read, not in eight ticks. */
    private sizeDue = false;
    private busy = false;
    private stopped = false;
    private timer: ReturnType<typeof setInterval> | null = null;

    constructor(
        private readonly client: Pick<HerdrClient, 'call'>,
        private readonly paneId: string,
        /** Returns false when the frame was dropped (a slow phone). */
        private readonly send: (message: HerdrScreenMessage) => boolean | void,
        private readonly onEnd: (end: HerdrScreenEnd) => void,
        private readonly intervalMs = SCREEN_POLL_MS
    ) {}

    start(): void {
        if (this.timer) return;
        void this.poll();
        this.timer = setInterval(() => void this.poll(), this.intervalMs);
    }

    stop(): void {
        this.stopped = true;
        if (this.timer) clearInterval(this.timer);
        this.timer = null;
        this.nudges.forEach(clearTimeout);
        this.nudges = [];
    }

    /**
     * Input just went to the pane: read it a few times soon, so what was typed
     * shows in tens of milliseconds rather than at the next tick.
     */
    nudge(delays: readonly number[] = NUDGE_DELAYS_MS): void {
        if (this.stopped) return;
        this.nudges.forEach(clearTimeout);
        this.nudges = delays.map(ms =>
            setTimeout(() => {
                if (this.busy) this.again = true;
                else void this.poll();
            }, ms)
        );
    }

    /**
     * The pane was just resized: read its size with the next read, and read
     * a few times while the program redraws at the new size.
     */
    resized(): void {
        this.sizeDue = true;
        this.nudge(RESIZE_NUDGE_DELAYS_MS);
    }

    /** One read (another after it when a nudge came meanwhile); exposed for tests. */
    async poll(): Promise<void> {
        if (this.busy || this.stopped) return;
        this.busy = true;
        try {
            do {
                this.again = false;
                await this.read();
            } while (this.again && !this.stopped);
        } finally {
            this.busy = false;
        }
    }

    private async read(): Promise<void> {
        try {
            let sizeChanged = false;
            if (this.tick++ % LAYOUT_EVERY === 0 || this.sizeDue) {
                this.sizeDue = false;
                sizeChanged = await this.readSize();
            }
            // `cursor`: a herdr that knows it says where the cursor is; others pass it by.
            const result = (await this.client.call('pane.read', { pane_id: this.paneId, source: 'visible', format: 'ansi', cursor: true }, 5_000)) as {
                read?: { text?: unknown; cursor?: unknown };
            } | null;
            if (this.stopped) return;
            const text = typeof result?.read?.text === 'string' ? result.read.text : '';
            const cursor = cursorOf(result?.read?.cursor);
            const mouse = (result?.read as { mouse?: { tracking?: unknown; sgr?: unknown } } | undefined)?.mouse;
            // The app turning the mouse on or off is a change too, with the text the same.
            const alt = (result?.read as { alt?: unknown } | undefined)?.alt === true;
            const cursorKey = `${cursor ? `${cursor.row},${cursor.col},${cursor.visible}` : ''}|${mouse ? `${String(mouse.tracking)},${String(mouse.sgr)}` : ''}|${alt ? 'alt' : ''}`;
            if (text === this.lastText && cursorKey === this.lastCursor && !sizeChanged) return;
            const sent = this.send({
                type: 'screen',
                seq: this.seq + 1,
                read: result?.read ?? null,
                cols: this.cols,
                rows: this.rows,
                ...(cursor ? { cursor } : {}),
            });
            // A frame the socket could not take is sent again next tick.
            if (sent === false) return;
            this.seq += 1;
            this.lastText = text;
            this.lastCursor = cursorKey;
        } catch (err) {
            const code = (err as { code?: unknown })?.code;
            if (code === 'pane_not_found' || code === 'not_found') {
                this.stop();
                this.onEnd({ type: 'closed', reason: String(code) });
            }
            // Anything else (herdr restarting, a timeout) is retried next tick.
        }
    }

    private async readSize(): Promise<boolean> {
        try {
            const res = (await this.client.call('pane.layout', { pane_id: this.paneId }, 3_000)) as {
                layout?: { panes?: { pane_id?: string; rect?: PaneRect }[] };
            } | null;
            const rect = res?.layout?.panes?.find(p => p.pane_id === this.paneId)?.rect;
            if (!rect?.width || !rect.height) return false;
            const changed = rect.width !== this.cols || rect.height !== this.rows;
            this.cols = rect.width;
            this.rows = rect.height;
            return changed;
        } catch {
            return false;
        }
    }
}

function cursorOf(v: unknown): { row: number; col: number; visible: boolean } | null {
    const c = v as { row?: unknown; col?: unknown; visible?: unknown } | null | undefined;
    if (!c || typeof c.row !== 'number' || typeof c.col !== 'number') return null;
    return { row: c.row, col: c.col, visible: c.visible !== false };
}
