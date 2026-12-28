import { beforeEach, describe, expect, it, vi } from 'vitest';

beforeEach(() => vi.resetModules());

describe('headless display geometry', () => {
    it('returns a complete fallback display without inventing a cursor location', async () => {
        const { screen } = await import('./electron-shim');
        const display = screen.getPrimaryDisplay();
        expect(screen.getAllDisplays()).toEqual([display]);
        expect(display.size).toEqual({ width: 1920, height: 1080 });
        expect(display.workArea).toEqual(display.bounds);
        expect(screen.getDisplayNearestPoint({ x: -20, y: -20 })).toEqual(display);
        expect(() => screen.getCursorScreenPoint()).toThrow('native computer-use host');
    });

    it('selects the nearest fed display and the display with the greatest overlap', async () => {
        const { screen, powerMonitor } = await import('./electron-shim');
        expect(
            powerMonitor.nativeUpdate({
                displays: [
                    { id: 1, primary: true, label: 'Built-in', bounds: { x: 0, y: 0, width: 1000, height: 800 }, scaleFactor: 2 },
                    { id: 2, label: 'External', bounds: { x: -1200, y: 0, width: 1200, height: 900 }, scaleFactor: 1 },
                ],
            })
        ).toBeNull();
        expect(screen.getPrimaryDisplay().id).toBe(1);
        expect(screen.getAllDisplays().map(d => d.id)).toEqual([1, 2]);
        expect(screen.getDisplayNearestPoint({ x: -1400, y: 300 }).id).toBe(2);
        expect(screen.getDisplayMatching({ x: -600, y: 100, width: 800, height: 500 }).id).toBe(2);
        expect(screen.getDisplayMatching({ x: 3000, y: 100, width: 100, height: 100 }).id).toBe(1);
    });
});
