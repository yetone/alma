import type { HerdrCoreHold } from './core-client';
import type { TerminalDisplay } from './terminal-display';

/**
 * The holds of terminal views that closed, kept by pane. herdr-core sizes a
 * terminal no viewer holds to its headless 200×120, so a desktop view that
 * closed sent its pane back to 200 columns: Ghostty joined the rows Claude
 * Code had drawn at the view's width, and on the phone each wrapped row ran
 * on into the next, a box's edge after the text (tangcuyu, a Linux computer
 * with no Herdr.app attached to keep the size). A parked hold keeps the pane
 * at the size it was last shown at, as a terminal window left open does,
 * until a view takes it again or the terminal ends. Another viewer (Herdr.app)
 * still takes the size back as soon as it is focused or typed in.
 */
export class ParkedHolds {
    private held = new Map<string, HerdrCoreHold>();

    constructor(private readonly max = 32) {}

    /** The pane's parked hold, for a view opening on it; null when none is still held. */
    take(pane: string): HerdrCoreHold | null {
        const hold = this.held.get(pane);
        this.held.delete(pane);
        return hold && !hold.ended ? hold : null;
    }

    /** Keeps a closed view's hold; the pane's older one, and the oldest past `max`, let go. */
    park(pane: string, hold: HerdrCoreHold): void {
        const old = this.held.get(pane);
        this.held.delete(pane);
        if (old && old !== hold) old.close();
        if (hold.ended) return;
        this.held.set(pane, hold);
        for (const [p, h] of this.held) if (h.ended) this.held.delete(p);
        for (const [p, h] of this.held) {
            if (this.held.size <= this.max) break;
            h.close();
            this.held.delete(p);
        }
    }

    get size(): number {
        return this.held.size;
    }
}

/** A hold a view took: the parked one it took over and the size that one had, or a new one. */
export interface TakenHold {
    hold: HerdrCoreHold;
    before: { cols: number; rows: number } | null;
}

/**
 * The size one screen socket asks for. A desktop's terminal view holds the
 * pane at its grid, and the hold is parked when the view closes. A phone
 * asks only while its keyboard is up (`typing`), for the rows above the
 * keyboard, so the agent draws its lists where the phone can see them; when
 * the keyboard goes, or the phone leaves, the pane gets its size back: the
 * parked hold it took over goes back to its size and is parked again, and a
 * hold of its own lets go, so the viewer before has the size again.
 */
export class ViewHold {
    private hold: HerdrCoreHold | null = null;
    private before: { cols: number; rows: number } | null = null;
    private typing = false;

    constructor(
        private readonly take: (cols: number, rows: number) => TakenHold | null,
        private readonly park: (hold: HerdrCoreHold) => void
    ) {}

    /** Holds the pane at `cols`×`rows`; false when it can't be held (an old herdr's pane). */
    ask(cols: number, rows: number, typing = false): boolean {
        if (this.hold && !this.hold.ended) this.hold.resize(cols, rows);
        else {
            const taken = this.take(cols, rows);
            this.hold = taken?.hold ?? null;
            this.before = taken?.before ?? null;
        }
        this.typing = typing;
        return this.hold !== null;
    }

    setDisplay(display: TerminalDisplay): void {
        this.hold?.setDisplay(display);
    }

    /** The view let go: the keyboard went away, or the socket closed. */
    release(): void {
        const hold = this.hold;
        this.hold = null;
        if (!hold) return;
        if (!this.typing) this.park(hold);
        else if (this.before && !hold.ended) {
            hold.resize(this.before.cols, this.before.rows);
            this.park(hold);
        } else hold.close();
        this.before = null;
        this.typing = false;
    }
}
