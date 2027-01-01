import { describe, expect, it } from 'vitest';
import type { HerdrCoreHold } from './core-client';
import { ParkedHolds, ViewHold } from './hold-park';

function fakeHold(): HerdrCoreHold & { closed: number; sizes: [number, number][]; end(): void } {
    let over = false;
    const h = {
        closed: 0,
        setDisplay() {},
        sizes: [] as [number, number][],
        resize(cols: number, rows: number) {
            h.sizes.push([cols, rows]);
        },
        close() {
            h.closed += 1;
            over = true;
        },
        end() {
            over = true;
        },
        get ended() {
            return over;
        },
        get size() {
            const last = h.sizes[h.sizes.length - 1] ?? [80, 24];
            return { cols: last[0], rows: last[1] };
        },
    };
    return h;
}

describe('ParkedHolds', () => {
    it('keeps a closed view’s hold until the next view of the pane takes it', () => {
        const parked = new ParkedHolds();
        const hold = fakeHold();
        parked.park('p1', hold);
        expect(hold.closed).toBe(0);
        expect(parked.take('p2')).toBeNull();
        expect(parked.take('p1')).toBe(hold);
        expect(parked.take('p1')).toBeNull();
        expect(hold.closed).toBe(0);
    });

    it('lets go of the older hold when a second view of the pane closes', () => {
        const parked = new ParkedHolds();
        const a = fakeHold();
        const b = fakeHold();
        parked.park('p1', a);
        parked.park('p1', b);
        expect(a.closed).toBe(1);
        expect(b.closed).toBe(0);
        expect(parked.take('p1')).toBe(b);
    });

    it('drops a hold whose terminal ended', () => {
        const parked = new ParkedHolds();
        const hold = fakeHold();
        parked.park('p1', hold);
        hold.end();
        expect(parked.take('p1')).toBeNull();
        const gone = fakeHold();
        gone.end();
        parked.park('p2', gone);
        expect(parked.size).toBe(0);
    });

    it('lets go of the oldest past its limit', () => {
        const parked = new ParkedHolds(2);
        const holds = [fakeHold(), fakeHold(), fakeHold()];
        holds.forEach((h, i) => parked.park(`p${i}`, h));
        expect(holds.map(h => h.closed)).toEqual([1, 0, 0]);
        expect(parked.size).toBe(2);
        expect(parked.take('p0')).toBeNull();
    });
});

describe('ViewHold', () => {
    it("parks a desktop view's hold when it closes", () => {
        const h = fakeHold();
        const parked: unknown[] = [];
        const v = new ViewHold(() => ({ hold: h, before: null }), x => parked.push(x));
        expect(v.ask(120, 40)).toBe(true);
        v.release();
        expect(parked).toEqual([h]);
        expect(h.closed).toBe(0);
    });

    it("lets go of a typing phone's own hold, so the viewer before has the size again", () => {
        const h = fakeHold();
        const parked: unknown[] = [];
        const v = new ViewHold(() => ({ hold: h, before: null }), x => parked.push(x));
        v.ask(120, 18, true);
        v.ask(120, 16, true);
        expect(h.sizes).toEqual([[120, 16]]);
        v.release();
        expect(h.closed).toBe(1);
        expect(parked).toEqual([]);
    });

    it('puts a parked hold a typing phone took back to its size, and parks it again', () => {
        const h = fakeHold();
        h.resize(120, 40);
        const parked: unknown[] = [];
        const v = new ViewHold(() => {
            const before = h.size;
            h.resize(120, 18);
            return { hold: h, before };
        }, x => parked.push(x));
        v.ask(120, 18, true);
        v.release();
        expect(h.sizes.at(-1)).toEqual([120, 40]);
        expect(parked).toEqual([h]);
        expect(h.closed).toBe(0);
        // Released twice (the keyboard went, then the socket closed): once.
        v.release();
        expect(parked).toEqual([h]);
    });

    it('holds nothing for a pane the old herdr sizes', () => {
        const v = new ViewHold(() => null, () => {});
        expect(v.ask(120, 18, true)).toBe(false);
        v.release();
    });
});
